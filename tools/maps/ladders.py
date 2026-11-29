# Ladder objects of a F.E.A.R. 3 level: name, model, position (cm), model bounds (cm, world).
import sys, numpy as np
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
import assets, world, convert_level as cl
store = assets.Assets(cl.F3, sys.argv[1])
lv = world.Level(store)
for wp in sys.argv[2:]:
    for oname, model, phys, pos, rot, parent in lv.objects(wp):
        if 'ladder' not in (model or '').lower() and 'ladder' not in (oname or '').lower():
            continue
        m = lv.model(model) if model else None
        box = None
        if m and m.parts:
            w = np.array([world.transform(v, pos, rot) for p in m.parts for v in p[1]]) * 100
            box = (w.min(0).round().astype(int).tolist(), w.max(0).round().astype(int).tolist())
        print(wp.rsplit('/', 1)[-1], oname, model, 'phys', phys, box)
