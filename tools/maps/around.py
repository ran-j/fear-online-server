# Collision and drawn upward surfaces around a point: for a grid of points within R cm, the highest collision
# surface under (y + 50) and the highest drawn upward surface, with the objects they come from.
import sys, numpy as np
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
import assets, world, settle, convert_level as cl
store = assets.Assets(cl.F3, sys.argv[1]); lv = world.Level(store)
px, py, pz, R = map(float, sys.argv[2:6])
objs = []
for wp in sys.argv[6:]: objs += lv.objects(wp)
P = np.array([px, py, pz]) / 100
near = []
for o in objs:
    m = lv.model(o[1]) if o[1] else None
    if not m or not any(len(p[1]) for p in m.parts): continue
    W = np.array([world.transform(v, o[3], o[4]) for p in m.parts for v in p[1]])
    lo, hi = W.min(0), W.max(0)
    if np.all(lo - R / 100 <= P) and np.all(P <= hi + R / 100):
        near.append(o)
for o in near:
    m = lv.model(o[1])
    W = np.array([world.transform(v, o[3], o[4]) for p in m.parts for v in p[1]]) * 100
    t = world.collision(lv, [o])[0]
    C = np.array(t).reshape(-1, 3) * 100 if t else None
    print('%-28s %-34s render %s..%s coll %s' % (o[0], o[1].replace(chr(92), '/').rsplit('/', 1)[-1], W.min(0).round().astype(int).tolist(), W.max(0).round().astype(int).tolist(),
          None if C is None else '%s..%s (%d tris)' % (C.min(0).round().astype(int).tolist(), C.max(0).round().astype(int).tolist(), len(t))))
tris = world.collision(lv, [o for o in near if not cl.is_ladder(o[1])])[0]
fl = settle.Floors(); fl.add(tris)
for dz in range(-int(R), int(R) + 1, int(R) // 4):
    row = []
    for dx in range(-int(R), int(R) + 1, int(R) // 4):
        h = fl.under((px + dx) / 100, (py + 50) / 100, (pz + dz) / 100, reach=0.0)
        row.append('%5s' % ('-' if h is None else round(h * 100)))
    print(' '.join(row))
