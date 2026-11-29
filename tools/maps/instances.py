# Instances of models matching a word: object name, world bbox (cm) of each part.
import sys
import numpy as np
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
import assets, world, convert_level as cl
cache, word = sys.argv[1], sys.argv[2].lower()
store = assets.Assets(cl.F3, cache); lv = world.Level(store)
for wp in sys.argv[3:]:
    for oname, model, phys, pos, rot, parent in lv.objects(wp):
        if word not in (model or '').lower(): continue
        m = lv.model(model)
        if not m: continue
        W = np.array([world.transform(v, pos, rot) for part in m.parts for v in part[1]]) * 100
        print(wp.rsplit('_', 1)[-1], oname, model.rsplit('/', 1)[-1], 'pos', [round(c * 100) for c in pos], 'rot', [round(c, 3) for c in rot],
              'box', W.min(0).round().astype(int).tolist(), W.max(0).round().astype(int).tolist(), 'phys' if phys else '', parent)
