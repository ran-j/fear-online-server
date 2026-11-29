# Lists Lockdown's door objects: name, model, position (cm), and how each part's material converts.
import collections, sys
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
import assets, world, f3mat, ltar, convert_level as cl
store = assets.Assets(cl.F3, sys.argv[1])
lv = world.Level(store)
objs = []
for wp in sys.argv[2:]:
    objs += lv.objects(wp)
mats = f3mat.Converter(store, ltar.Game(cl.FEAR_ONLINE))
seen = collections.Counter()
for oname, model, phys, pos, rot, parent in objs:
    if 'door' not in (model or '').lower() and 'door' not in (oname or '').lower():
        continue
    m = lv.model(model) if model else None
    parts = []
    if m:
        for (material, verts, ind), extra in zip(m.parts, m.extra):
            parts.append((material, mats.convert(material, model)))
    seen[model] += 1
    if seen[model] <= 2:
        print(oname, model, [round(c * 100) for c in pos], parts)
print(seen.most_common())
