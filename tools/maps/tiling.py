# Materials whose Diffuse Albedo texture goes through a UV transform: the transform's constant inputs.
import sys, collections
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
import assets, world, f3graph, convert_level as cl
store = assets.Assets(cl.F3, sys.argv[1]); lv = world.Level(store)
seen = set(); kinds = collections.Counter()
for wp in sys.argv[2:]:
    for o in lv.objects(wp):
        m = lv.model(o[1]) if o[1] else None
        if not m: continue
        for part in m.parts:
            mat = part[0]
            if not mat or mat in seen: continue
            seen.add(mat)
            d = store.read(mat)
            if not d: continue
            try: g = f3graph.Graph(d, store.read)
            except Exception: continue
            # every texture node: its UV source
            for k, n in enumerate(g.nodes):
                if n['type'] not in ('ComponentTexture', 'ComponentNamedTexture'): continue
                src = g.inputs(k).get('UVs')
                t = g.nodes[src[0]]['type'][9:] + ':' + src[1] if src else 'none'
                kinds[t] += 1
                if 'Transform' in t and (n.get('file') or '').lower().find('_dif') >= 0:
                    print(mat.rsplit(chr(92), 1)[-1], t, (n.get('file') or '').rsplit(chr(92), 1)[-1])
print(kinds)
