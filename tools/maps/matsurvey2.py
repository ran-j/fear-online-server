# Every material of the given levels: is its Diffuse Albedo a plain texture's RGBA? node types in the chain.
import collections, io, sys
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
sys.path.insert(0, r'C:/fear-work/f3/tools')
import assets, world, rorf, convert_level as cl
from graph import parse
store = assets.Assets(cl.F3, sys.argv[1])
lv = world.Level(store)
mats = collections.Counter()
for wp in sys.argv[2:]:
    for oname, model, phys, pos, rot, parent in lv.objects(wp):
        m = lv.model(model) if model else None
        if m:
            for (material, verts, ind), extra in zip(m.parts, m.extra):
                mats[material] += len(ind) // 3
types = collections.Counter(); plain = 0; other = []
for mp, tris in mats.most_common():
    d = store.read(mp) if mp else None
    if not d:
        continue
    r = rorf.Rorf(d); buf = io.StringIO(); r.dump(out=buf)
    nodes, edges = parse(buf.getvalue())
    e = next((e for e in edges if e['input_node'] == 0 and e['input_name'] == 'Diffuse Albedo'), None)
    if not e:
        continue
    seen, stack = set(), [e['output_node']]
    while stack:
        k = stack.pop()
        if k in seen: continue
        seen.add(k); types[nodes[k]['type']] += 1
        stack += [x['output_node'] for x in edges if x['input_node'] == k and x['input_name'] != 'UVs']
    if nodes[e['output_node']]['type'] == 'ComponentTexture' and e['output_name'] == 'RGBA':
        plain += 1
    else:
        other.append((tris, mp, sorted({nodes[k]['type'][9:] for k in seen})))
print('plain', plain, 'computed', len(other))
print(types.most_common())
for t in sorted(other, reverse=True)[:40]: print(t)
