# Materials of the levels that feed the root's Opacity Mask: expression, and whether f3mat calls them clip.
import io, sys
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
sys.path.insert(0, r'C:/fear-work/f3/tools')
import assets, world, rorf, f3mat, ltar, convert_level as cl
from graph import parse, expr
store = assets.Assets(cl.F3, sys.argv[1])
lv = world.Level(store)
conv = f3mat.Converter(store, ltar.Game(cl.FEAR_ONLINE))
mats = {}
for wp in sys.argv[2:]:
    for o in lv.objects(wp):
        m = lv.model(o[1]) if o[1] else None
        if m:
            for p in m.parts:
                if p[0]:
                    mats[p[0]] = mats.get(p[0], 0) + len(p[2]) // 3
for mp, tris in sorted(mats.items(), key=lambda x: -x[1]):
    d = store.read(mp)
    if not d: continue
    r = rorf.Rorf(d); buf = io.StringIO(); r.dump(out=buf)
    nodes, edges = parse(buf.getvalue())
    e = next((e for e in edges if e['input_node'] == 0 and e['input_name'] == 'Opacity Mask'), None)
    if not e: continue
    g = conv.graph(mp)
    print(tris, mp, 'clip' if g and g[1] else 'NOT clip', g[2] if g else None, '|', expr(nodes, edges, e['output_node'], e['output_name'])[:200])
