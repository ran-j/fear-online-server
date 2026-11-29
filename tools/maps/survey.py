# Parts of a level whose model/material/object name matches a word: model, material -> converted, count, a position.
import sys, collections
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
import assets, world, f3mat, ltar, convert_level as cl
cache, words = sys.argv[1], sys.argv[2].lower().split(',')
store = assets.Assets(cl.F3, cache); lv = world.Level(store)
conv = f3mat.Converter(store, ltar.Game(cl.FEAR_ONLINE))
seen = collections.OrderedDict()
for wp in sys.argv[3:]:
    for oname, model, phys, pos, rot, parent in lv.objects(wp):
        m = lv.model(model) if model else None
        if not m: continue
        for (material, verts, ind) in m.parts:
            s = ' '.join(x or '' for x in (oname, model, material)).lower()
            if not any(w in s for w in words): continue
            k = (model, material)
            if k in seen: seen[k][0] += 1; continue
            seen[k] = [1, [round(c * 100) for c in pos], conv.convert(material, model), len(ind) // 3, phys]
for (model, material), (n, pos, out, tris, phys) in seen.items():
    print(n, model, '|', material, '->', out, tris, 'tris', pos, 'phys' if phys else '')
