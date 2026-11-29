# Converted materials of a map folder (<out>/<name>.wldclnt + <out>/Game): average diffuse colour and
# the area each covers (from the render mesh), brightest and darkest first.
import os, struct, sys
import numpy as np
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
import ltmi, texconv, ltar
out, name = sys.argv[1], sys.argv[2]
game = ltar.Game(r'C:/Program Files (x86)/Steam/steamapps/common/FEAR Online/FEAR_Online')
def read(p):
    loc = os.path.join(out, 'Game', *p.split(chr(92)))
    return open(loc, 'rb').read() if os.path.exists(loc) else game.read(p)
def avg_tex(p):
    d = read(p)
    h, w = struct.unpack_from('<2I', d, 12 + 12)
    fourcc = d[12 + 84:12 + 88]
    img = d[12 + 128:]
    if fourcc in (b'DXT1', b'DXT3', b'DXT5'):
        rgba = texconv.decode(fourcc, w, h, img)
    else:
        return None
    return rgba[..., :3].reshape(-1, 3).mean(0)
# materials and section areas from wldclnt + wldmsh
cl = open(os.path.join(out, name + '.wldclnt'), 'rb').read()
ms = open(os.path.join(out, name + '.global.wldmsh'), 'rb').read()
count = struct.unpack_from('<I', cl, 4 + 4 * 3)[0]
o = 4 + 44 + 8
n = struct.unpack_from('<H', cl, o)[0]; o += 2 + n + 4
mats = []
for _ in range(count):
    n = struct.unpack_from('<H', cl, o)[0]; mats.append(cl[o + 2:o + 2 + n].decode()); o += 2 + n
cnt, vb, ib = struct.unpack_from('<3I', ms, 32)
V = np.frombuffer(ms, np.float32, vb // 4, 44).reshape(-1, 15)
I = np.frombuffer(ms, np.uint16, ib // 2, 44 + vb)
p = 44 + vb + ib + 8 + 24 + 4
area = {}
for s in range(count):
    _, nv, i0, v0, nt, idx, _, _, _ = struct.unpack_from('<9I', ms, p + 36 * s)
    tri = I[i0:i0 + nt * 3].astype(np.int64).reshape(-1, 3) + v0
    P = V[:, :3]
    a = np.linalg.norm(np.cross(P[tri[:, 1]] - P[tri[:, 0]], P[tri[:, 2]] - P[tri[:, 0]]), axis=1).sum() / 2 / 1e4
    area[mats[idx]] = area.get(mats[idx], 0) + a
rows = []
for m, a in area.items():
    try:
        mm = ltmi.parse(read(m))
    except Exception as e:
        rows.append((None, a, m, 'ERR %s' % e)); continue
    t = {q[2]: q[3] for q in mm['params'] if q[0] == 1}
    c = avg_tex(t.get('tDiffuseMap', '')) if t.get('tDiffuseMap') else None
    rows.append((None if c is None else float(c.mean()), a, m, t.get('tDiffuseMap')))
rows.sort(key=lambda r: -(r[0] or -1))
for r in rows:
    print(('%s %7.0f m2  %s  <- %s' % (None if r[0] is None else round(r[0]), r[1], r[2].split(chr(92))[-1], r[3])))
