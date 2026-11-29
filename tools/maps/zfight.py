# coplanar overlapping render triangles (z-fighting) in a converted map's .global.wldmsh + .wldclnt
import sys, struct, collections, numpy as np
out, name = sys.argv[1], sys.argv[2]
cl = open('%s/%s.wldclnt' % (out, name), 'rb').read(); ms = open('%s/%s.global.wldmsh' % (out, name), 'rb').read()
count = struct.unpack_from('<I', cl, 16)[0]
o = 4 + 44 + 8; n = struct.unpack_from('<H', cl, o)[0]; o += 2 + n + 4; mats = []
for _ in range(count):
    n = struct.unpack_from('<H', cl, o)[0]; mats.append(cl[o + 2:o + 2 + n].decode().split(chr(92))[-1]); o += 2 + n
cnt, vb, ib = struct.unpack_from('<3I', ms, 32)
V = np.frombuffer(ms, np.float32, vb // 4, 44).reshape(-1, 15)[:, :3]
I = np.frombuffer(ms, np.uint16, ib // 2, 44 + vb)
p = 44 + vb + ib + 8 + 24 + 4
tris, owner = [], []
for s in range(count):
    _, nv, i0, v0, nt, idx, _, _, _ = struct.unpack_from('<9I', ms, p + 36 * s)
    t = I[i0:i0 + nt * 3].astype(np.int64).reshape(-1, 3) + v0
    tris.append(V[t]); owner += [idx] * len(t)
T = np.concatenate(tris); owner = np.array(owner)
nrm = np.cross(T[:, 1] - T[:, 0], T[:, 2] - T[:, 0]); area = np.linalg.norm(nrm, axis=1) / 2
ok = area > 100.0  # > 100 cm2
nrm[ok] /= (2 * area[ok])[:, None]
cen = T.mean(1)
d = (nrm * cen).sum(1)
# bucket by quantised plane (normal sign-folded so opposite-facing coplanar also counts)
sgn = np.where(nrm[:, 1] < -1e-6, -1, 1)[:, None]
qn = np.round(nrm * sgn * 20).astype(int); qd = np.round(d * sgn[:, 0] / 1.5).astype(int)
qc = np.floor(cen / 400).astype(int)
buckets = collections.defaultdict(list)
for i in np.nonzero(ok)[0]:
    buckets[(tuple(qn[i]), qd[i], qc[i, 0], qc[i, 1], qc[i, 2])].append(i)
def inside(pt, t, n):
    for k in range(3):
        a, b = t[k], t[(k + 1) % 3]
        if np.dot(np.cross(b - a, pt - a), n) < -1e-3: return False
    return True
pairs = collections.Counter(); where = {}
for key, idxs in buckets.items():
    if len(idxs) < 2 or len(idxs) > 400: continue
    for a in idxs:
        for b in idxs:
            if a >= b: continue
            if np.abs(np.sort(T[a].round(0), axis=0) - np.sort(T[b].round(0), axis=0)).max() < 1.0: continue
            if np.dot(nrm[a], nrm[b]) < 0.9 or abs(d[a] - d[b]) > 1.5: continue
            if inside(cen[a], T[b], nrm[b]) or inside(cen[b], T[a], nrm[a]):
                k2 = tuple(sorted((mats[owner[a]], mats[owner[b]])))
                pairs[k2] += min(area[a], area[b]) / 1e4; where.setdefault(k2, [round(v) for v in cen[a]])
for k, v in pairs.most_common(25): print('%.1f m2' % v, k, 'e.g. at', where[k])
