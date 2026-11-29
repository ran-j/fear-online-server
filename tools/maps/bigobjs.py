# usage: bigobjs.py <cache> <world path> [world path ...]
# The placed models of F.E.A.R. 3 worlds, largest first, and a top-down preview.
import collections
import sys

sys.path.insert(0, r'C:/fear-online-server\client_files\map-prototypes\fear3')
import assets  # noqa: E402
import world  # noqa: E402

store = assets.Assets(r'C:/Program Files (x86)/Steam/steamapps/common/F.E.A.R. 3', sys.argv[1])
lv = world.Level(store)
rows = []
for wp in sys.argv[2:]:
    part = wp.rsplit('_', 1)[-1].split('.')[0]
    for name, model, phys, pos, rot, parent in lv.objects(wp):
        m = lv.model(model) if model else None
        if not m:
            continue
        pts = [world.transform(v, pos, rot) for _, vs, _ in m.parts for v in vs]
        if not pts:
            continue
        lo = [min(p[k] for p in pts) for k in range(3)]
        hi = [max(p[k] for p in pts) for k in range(3)]
        tmpl = (parent or '').replace('\\', '/').rsplit('/', 1)[-1]
        rows.append((max(hi[0] - lo[0], hi[2] - lo[2]), part, name, model.replace('\\', '/').rsplit('/', 1)[-1], tmpl,
                     [round(x) for x in lo], [round(x) for x in hi], sum(len(i) // 3 for _, _, i in m.parts)))
rows.sort(reverse=True)
for r in rows[:24]:
    print('%7.1f' % r[0], r[1:])
print(collections.Counter(r[4] for r in rows if r[1] == 'design').most_common(12))
