# Opacity-mask materials of levels: coverage at threshold 0.5 (old) and > 0.02 (F.E.A.R. 3's clip at 0), two_sided flag.
import sys, numpy as np
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
import assets, world, f3graph, convert_level as cl
store = assets.Assets(cl.F3, sys.argv[1]); lv = world.Level(store)
seen = set()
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
            root = g.nodes[0] if g.nodes else {}
            two = root.get('two_sided')
            if not f3graph.masked(d, store.read):
                if two == 'True': print('two-sided, no mask:', mat, root.get('blending'))
                continue
            src = g.root_input('Opacity Mask'); g.shape = (128, 128)
            try:
                v = np.broadcast_to(g.value(*src), (128, 128, 4))[..., 0]
                print('%-80s two=%s  >0.5 %.3f  >0.02 %.3f  min %.2f max %.2f' % (mat, two, (v > 0.5).mean(), (v > 0.02).mean(), v.min(), v.max()))
            except Exception as e:
                print('%-80s two=%s  unevaluated %r' % (mat, two, e))
