# Textured top-down preview of a converted level, read back from the files
# the converter wrote (.wldclnt + .global.wldmsh, the materials' diffuse
# textures from <out>/Game or the F.E.A.R. Online archives). Checks the
# written vertices, UVs, material list and textures end to end.
# usage: texpreview.py <out folder> <name> <png> [size]
import os
import struct
import sys

import numpy as np

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import ltar  # noqa: E402
import ltmi  # noqa: E402
import preview  # noqa: E402
import texconv  # noqa: E402

BS = chr(92)
FEAR_ONLINE = r'C:/Program Files (x86)/Steam/steamapps/common/FEAR Online/FEAR_Online'


def lt_strings(d, o, n):
    out = []
    for _ in range(n):
        ln = struct.unpack_from('<H', d, o)[0]
        out.append(d[o + 2:o + 2 + ln].decode('latin1'))
        o += 2 + ln
    return out, o


def read_client(path):
    d = open(path, 'rb').read()
    assert d[:4] == b'WLDC'
    count = struct.unpack_from('<11I', d, 4)[3]
    o = 4 + 44 + 8
    (mesh,), o = lt_strings(d, o, 1)
    o += 4
    mats, o = lt_strings(d, o, count)
    return mesh, mats


def read_mesh(path):
    d = open(path, 'rb').read()
    assert d[:4] == b'MESH'
    count, vb, ib = struct.unpack_from('<3I', d, 32)
    o = 44
    v = np.frombuffer(d, np.float32, vb // 4, o).reshape(-1, 15)
    o += vb
    idx = np.frombuffer(d, np.uint16, ib // 2, o)
    o += ib + 8 + 24 + 4
    secs = [struct.unpack_from('<9I', d, o + 36 * i) for i in range(count)]
    return v, idx, secs


def load_texture(game, path):
    d = game.read(path)
    assert d[:4] == b'TEXR'
    d = d[12:]
    h, w = struct.unpack_from('<2I', d, 12)
    flags, fourcc, bits = struct.unpack_from('<I4sI', d, 80)
    if flags & 4:
        mode = fourcc
    elif bits == 32:
        mode = b'8888'
    else:
        mode = b'\0\0L8'
    return texconv.decode(mode, w, h, d[128:])


def main():
    out, name, png_path = sys.argv[1:4]
    size = int(sys.argv[4]) if len(sys.argv) > 4 else 1400
    game = ltar.Game(FEAR_ONLINE)
    local = os.path.join(out, 'Game')
    orig_read = game.read

    def read(p):
        f = os.path.join(local, *p.lower().split(BS))
        if os.path.isfile(f):
            return open(f, 'rb').read()
        hit = [os.path.join(local, *p.split(BS))]
        for h in hit:
            if os.path.isfile(h):
                return open(h, 'rb').read()
        return orig_read(p)
    game.read = read
    mesh_path, mats = read_client(os.path.join(out, name + '.wldclnt'))
    v, idx, secs = read_mesh(os.path.join(out, name + '.global.wldmsh'))
    pos, nrm, uv = v[:, 0:3], v[:, 3:6], v[:, 7:9]
    lo, hi = pos.min(0), pos.max(0)
    srv = os.path.join(out, name + '.wldsrvr')
    if os.path.exists(srv):  # frame the playable area: the start points plus a margin
        d = open(srv, 'rb').read()
        n = struct.unpack_from('<I', d, 8)[0]
        o, pts = 12, []
        for _ in range(n):
            (cls, _nm), o = lt_strings(d, o, 2)
            p = struct.unpack_from('<I3f', d, o)[1:]
            o += 28
            if cls == 'GameStartPoint':
                pts.append(p)
        if pts:
            p = np.array(pts, np.float32)
            margin = float(os.environ.get('MARGIN', '4000'))
            lo = np.maximum(lo, p.min(0) - margin)
            hi = np.minimum(hi, p.max(0) + margin)
    scale = (size - 1) / max(hi[0] - lo[0], hi[2] - lo[2])
    w, h = int((hi[0] - lo[0]) * scale) + 1, int((hi[2] - lo[2]) * scale) + 1
    img = np.zeros((h, w, 3), np.float32)
    zbuf = np.full((h, w), -1e30, np.float32)
    cache = {}
    light = np.array([0.35, 0.85, 0.4])
    light /= np.linalg.norm(light)
    missing = set()
    for (_, nv, first_i, first_v, ntri, mi, *_) in secs:
        mpath = mats[mi]
        if mpath.endswith('_sky.mat'):  # the sky dome would cover the map from above
            continue
        if mpath not in cache:
            tex = None
            try:
                m = ltmi.parse(game.read(mpath))
                dif = next(p[3] for p in m['params'] if p[2] == 'tDiffuseMap')
                tex = load_texture(game, dif)[..., :3].astype(np.float32)
            except Exception as e:  # noqa: BLE001
                missing.add('%s (%s)' % (mpath, e))
            cache[mpath] = tex
        tex = cache[mpath]
        tri = idx[first_i:first_i + 3 * ntri].astype(np.int64).reshape(-1, 3) + first_v
        for a, b, c in tri:
            P = pos[[a, b, c]]
            xs = (P[:, 0] - lo[0]) * scale
            ys = (hi[2] - P[:, 2]) * scale  # north up
            if xs.max() < 0 or ys.max() < 0 or xs.min() > w or ys.min() > h:
                continue
            x0, x1 = int(max(0, np.floor(xs.min()))), int(min(w - 1, np.ceil(xs.max())))
            y0, y1 = int(max(0, np.floor(ys.min()))), int(min(h - 1, np.ceil(ys.max())))
            if x1 < x0 or y1 < y0:
                continue
            gx, gy = np.meshgrid(np.arange(x0, x1 + 1) + 0.5, np.arange(y0, y1 + 1) + 0.5)
            d = (ys[1] - ys[2]) * (xs[0] - xs[2]) + (xs[2] - xs[1]) * (ys[0] - ys[2])
            if abs(d) < 1e-9:
                continue
            l0 = ((ys[1] - ys[2]) * (gx - xs[2]) + (xs[2] - xs[1]) * (gy - ys[2])) / d
            l1 = ((ys[2] - ys[0]) * (gx - xs[2]) + (xs[0] - xs[2]) * (gy - ys[2])) / d
            l2 = 1 - l0 - l1
            inside = (l0 >= -0.01) & (l1 >= -0.01) & (l2 >= -0.01)
            if not inside.any():
                continue
            z = l0 * P[0, 1] + l1 * P[1, 1] + l2 * P[2, 1]
            sub = zbuf[y0:y1 + 1, x0:x1 + 1]
            take = inside & (z > sub)
            if not take.any():
                continue
            sub[take] = z[take]
            n = nrm[[a, b, c]].mean(0)
            shade = 0.45 + 0.55 * max(0.0, float(np.dot(n / (np.linalg.norm(n) + 1e-9), light)))
            if tex is not None:
                U = l0 * uv[a, 0] + l1 * uv[b, 0] + l2 * uv[c, 0]
                V = l0 * uv[a, 1] + l1 * uv[b, 1] + l2 * uv[c, 1]
                th, tw = tex.shape[:2]
                tx = (np.floor(U * tw).astype(np.int64)) % tw
                ty = (np.floor(V * th).astype(np.int64)) % th
                col = tex[ty, tx]
            else:
                col = np.full(z.shape + (3,), 255.0, np.float32) * np.array([1.0, 0.0, 1.0])
            img[y0:y1 + 1, x0:x1 + 1][take] = col[take] * shade
    rows = [img[r].clip(0, 255).astype(np.uint8).tobytes() for r in range(h)]
    preview.png(png_path, w, h, rows)
    print('%dx%d, %d sections, %d materials, unreadable: %s' % (w, h, len(secs), len(cache), sorted(missing)[:10]))


if __name__ == '__main__':
    main()
