# Drawn upward-facing surfaces (render meshes) with no collision within 40 cm under/over them: model, material, m2, a point.
import sys, collections, numpy as np
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
import assets, world, settle, convert_level as cl
store = assets.Assets(cl.F3, sys.argv[1]); lv = world.Level(store)
ymin = float(sys.argv[2])
objs = []
for wp in sys.argv[3:]: objs += lv.objects(wp)
tris, _ = world.collision(lv, [o for o in objs if not cl.is_ladder(o[1])])
fl = settle.Floors(); fl.add(tris)
res = collections.defaultdict(lambda: [0.0, None, 0.0])
for oname, model, phys, pos, rot, parent in objs:
    m = lv.model(model) if model else None
    if not m: continue
    for material, verts, ind in m.parts:
        w = np.array([world.transform(v, pos, rot) for v in verts])
        T = w[np.array(ind).reshape(-1, 3)]
        n = np.cross(T[:, 1] - T[:, 0], T[:, 2] - T[:, 0]); a = np.linalg.norm(n, axis=1) / 2
        up = (n[:, 1] > 0.8 * 2 * a) & (a > 0.05)
        for k in np.nonzero(up)[0]:
            c = T[k].mean(0)
            if c[1] < ymin: continue
            h = fl.under(c[0], c[1] + 0.4, c[2], reach=0.0)
            key = ((model or '').replace(chr(92), '/').rsplit('/', 1)[-1], (material or '').replace(chr(92), '/').rsplit('/', 1)[-1])
            r = res[key]
            if h is None or c[1] - h > 0.4:
                r[0] += a[k]; r[1] = (c * 100).round().astype(int).tolist(); r[2] = max(r[2], c[1])
for k, (area, pt, top) in sorted(res.items(), key=lambda kv: -kv[1][0]):
    if area > 1.0: print('%7.1f m2  %-40s %-40s e.g. %s' % (area, k[0], k[1], pt))
