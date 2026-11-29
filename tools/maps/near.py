# Objects of a level whose model parts come within R cm of a point: name, model, material -> converted.
import sys, numpy as np
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
import assets, world, f3mat, ltar, convert_level as cl
cache, px, py, pz, R = sys.argv[1], *map(float, sys.argv[2:6])
store = assets.Assets(cl.F3, cache)
lv = world.Level(store)
objs = []
for wp in sys.argv[6:]:
    objs += lv.objects(wp)
mats = f3mat.Converter(store, ltar.Game(cl.FEAR_ONLINE))
P = np.array([px, py, pz]) / 100.0
for oname, model, phys, pos, rot, parent in objs:
    m = lv.model(model) if model else None
    if not m:
        continue
    for (material, verts, ind), extra in zip(m.parts, m.extra):
        w = np.array([world.transform(v, pos, rot) for v in verts])
        d = np.linalg.norm(w - P, axis=1).min() * 100
        if d < R:
            lo, hi = w.min(0) * 100, w.max(0) * 100
            print('%5.0f cm  %-40s %s | %s -> %s  box %s..%s' % (d, oname, model, material, mats.convert(material, model),
                  lo.round().astype(int).tolist(), hi.round().astype(int).tolist()))
