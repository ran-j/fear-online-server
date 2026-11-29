# Horizontal render triangles near a point, grouped by material and height:
# floorprobe.py <out dir> <name> x y z radius
import sys, struct, collections, numpy as np
out, name = sys.argv[1], sys.argv[2]; px, py, pz, rad = map(float, sys.argv[3:7])
cl = open('%s/%s.wldclnt' % (out, name), 'rb').read(); ms = open('%s/%s.global.wldmsh' % (out, name), 'rb').read()
count = struct.unpack_from('<I', cl, 16)[0]
o = 4 + 44 + 8; n = struct.unpack_from('<H', cl, o)[0]; o += 2 + n + 4; mats = []
for _ in range(count):
    n = struct.unpack_from('<H', cl, o)[0]; mats.append(cl[o + 2:o + 2 + n].decode()); o += 2 + n
cnt, vb, ib = struct.unpack_from('<3I', ms, 32)
V = np.frombuffer(ms, np.float32, vb // 4, 44).reshape(-1, 15)[:, :3]
I = np.frombuffer(ms, np.uint16, ib // 2, 44 + vb)
p = 44 + vb + ib + 8 + 24 + 4
res = collections.Counter(); area_by = collections.Counter()
for s in range(count):
    _, nv, i0, v0, nt, idx, _, _, _ = struct.unpack_from('<9I', ms, p + 36 * s)
    t = I[i0:i0 + nt * 3].astype(np.int64).reshape(-1, 3) + v0
    T = V[t]
    c = T.mean(1)
    nrm = np.cross(T[:, 1] - T[:, 0], T[:, 2] - T[:, 0]); a = np.linalg.norm(nrm, axis=1)
    ok = (a > 1) & (np.abs(nrm[:, 1]) > 0.9 * a) & (np.hypot(c[:, 0] - px, c[:, 2] - pz) < rad) & (np.abs(c[:, 1] - py) < 120)
    for k in np.nonzero(ok)[0]:
        key = (mats[idx].split(chr(92))[-1], round(float(c[k, 1]), 1), 'up' if nrm[k, 1] > 0 else 'down')
        res[key] += 1; area_by[key] += a[k] / 2 / 1e4
for k, v in sorted(res.items(), key=lambda kv: kv[0][1]):
    print('%-45s y=%8.1f %-4s tris %4d  %.1f m2' % (k[0], k[1], k[2], v, area_by[k]))
