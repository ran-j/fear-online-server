import collections, io, sys
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
sys.path.insert(0, r'C:/fear-work/f3/tools')
import assets, world, rorf, convert_level as cl
from graph import parse
store = assets.Assets(cl.F3, sys.argv[1])
lv = world.Level(store)
mats = set()
for wp in sys.argv[2:]:
    for o in lv.objects(wp):
        m = lv.model(o[1]) if o[1] else None
        if m:
            mats |= {p[0] for p in m.parts if p[0]}
ins, outs = collections.defaultdict(set), collections.defaultdict(set)
for mp in mats:
    d = store.read(mp)
    if not d: continue
    r = rorf.Rorf(d); buf = io.StringIO(); r.dump(out=buf)
    nodes, edges = parse(buf.getvalue())
    for e in edges:
        ins[nodes[e['input_node']]['type']].add(e['input_name'])
        outs[nodes[e['output_node']]['type']].add(e['output_name'])
for t in sorted(set(ins) | set(outs)):
    print(t[9:], 'IN', sorted(ins[t]), 'OUT', sorted(outs[t]))
