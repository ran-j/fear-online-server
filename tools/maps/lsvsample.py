# LSV values (x scale) at each GameStartPoint of a converted map folder
import struct, sys
import numpy as np
sys.path.insert(0, r'C:/fear-online-server/server/scripts/soul-king/local-test')
import gadb, wldobjs
out, name = sys.argv[1], sys.argv[2]
base = out + '/' + name
objs, _, _ = wldobjs.load(base + '.wldsrvr')
d = open(base + '.gamedb', 'rb').read(); sts, = struct.unpack_from('<I', d, 8); st = d[28:28 + sts]
s, cats = gadb.load(base + '.gamedb'); recs = cats[0][1]
lsv = [o for o in objs if o[1] == 'LightStaticVolume'][0]
rn, attrs, vals = recs[lsv[0]]
half = scale = None
for hh, typ, cnt, vi in attrs:
    if typ & 0x3f == 7: half = np.array(struct.unpack_from('<3f', st, vals[vi]))
    if typ & 0x3f == 2: scale = struct.unpack('<f', struct.pack('<I', vals[vi]))[0]
c = np.array(lsv[3]); lo, hi = c - half, c + half
faces = {}
for f in ('px', 'nx', 'py', 'ny', 'pz', 'nz'):
    t = open('%s.%s%s.tex' % (base, lsv[2].lower(), f), 'rb').read()
    h, w, _, dd = struct.unpack_from('<4I', t, 24)
    a = np.frombuffer(t, np.uint16, w * h * dd, 140).reshape(dd, h, w)
    faces[f] = np.stack([((a >> 11) & 31) / 31, ((a >> 5) & 63) / 63, (a & 31) / 31], -1) * scale
print('scale', scale, 'dims', (w, h, dd))
for o in objs:
    if o[1] != 'GameStartPoint': continue
    p = np.array(o[3]) + [0, 30, 0]
    i = int((p[0] - lo[0]) / (hi[0] - lo[0]) * w); j = int((p[2] - lo[2]) / (hi[2] - lo[2]) * h); k = int((hi[1] - p[1]) / (hi[1] - lo[1]) * dd)
    if not (0 <= i < w and 0 <= j < h and 0 <= k < dd): print(o[2], 'outside'); continue
    print(o[2], [round(v) for v in o[3]], ' '.join('%s=%s' % (f, np.round(faces[f][k, j, i], 2).tolist()) for f in ('py', 'ny', 'px', 'pz')))
