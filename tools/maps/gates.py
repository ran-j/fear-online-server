import sys, collections, numpy as np
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
import assets, world, f3mat, ltar, convert_level as cl
store = assets.Assets(cl.F3, sys.argv[1]); lv = world.Level(store)
conv = f3mat.Converter(store, ltar.Game(cl.FEAR_ONLINE))
seen = collections.OrderedDict()
for wp in sys.argv[2:]:
    for oname, model, phys, pos, rot, parent in lv.objects(wp):
        if 'gate' not in (model or '').lower() and 'gate' not in (oname or '').lower():
            continue
        m = lv.model(model) if model else None
        if not m: continue
        key = model
        if key in seen: seen[key][1] += 1; continue
        mats = [(p[0].rsplit(chr(92),1)[-1] if p[0] else None, conv.convert(p[0], model)) for p in m.parts]
        seen[key] = [[round(c * 100) for c in pos], 1, mats]
for k, (pos, n, mats) in seen.items():
    print(n, k, pos, mats)
