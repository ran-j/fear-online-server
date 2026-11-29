# For objects whose model matches a word: upward render triangles (> 0.05 m2) with / without collision within 40 cm.
import sys, numpy as np
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
import assets, world, settle, convert_level as cl
store = assets.Assets(cl.F3, sys.argv[1]); lv = world.Level(store)
word = sys.argv[2].lower()
objs = []
for wp in sys.argv[3:]: objs += lv.objects(wp)
tris, _ = world.collision(lv, [o for o in objs if not cl.is_ladder(o[1])])
fl = settle.Floors(); fl.add(tris)
for oname, model, phys, pos, rot, parent in objs:
    if word not in (model or '').lower(): continue
    m = lv.model(model)
    for material, verts, ind in m.parts:
        w = np.array([world.transform(v, pos, rot) for v in verts])
        T = w[np.array(ind).reshape(-1, 3)]
        n = np.cross(T[:, 1] - T[:, 0], T[:, 2] - T[:, 0]); a = np.linalg.norm(n, axis=1) / 2
        for k in np.nonzero((n[:, 1] > 0.8 * 2 * a) & (a > 0.05))[0]:
            c = T[k].mean(0)
            if c[1] < 2.0: continue
            h = fl.under(c[0], c[1] + 0.4, c[2], reach=0.0)
            print(oname, material.rsplit(chr(92), 1)[-1], (c * 100).round().astype(int).tolist(), '%.2f m2' % a[k], 'coll at %s' % (None if h is None else round(h * 100)))
