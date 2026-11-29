# usage: topdown.py <cache> <out.png> <x0> <z0> <x1> <z1> <world path> [world path ...]
# Top-down preview of the placed render meshes of F.E.A.R. 3 worlds inside a box,
# with player start points marked red.
import sys
import time

sys.path.insert(0, r'C:/fear-online-server\client_files\map-prototypes\fear3')
import assets  # noqa: E402
import preview  # noqa: E402
import world  # noqa: E402

t = time.time()
store = assets.Assets(r'C:/Program Files (x86)/Steam/steamapps/common/F.E.A.R. 3', sys.argv[1])
out = sys.argv[2]
x0, z0, x1, z1 = map(float, sys.argv[3:7])
lv = world.Level(store)
tris, marks = [], []
for wp in sys.argv[7:]:
    for name, model, phys, pos, rot, parent in lv.objects(wp):
        if 'spawn' in (parent or '').lower():
            marks.append((pos[0], pos[2], (230, 40, 40)))
        m = lv.model(model) if model else None
        if not m:
            continue
        for _, verts, ind in m.parts:
            w = [world.transform(v, pos, rot) for v in verts]
            for i in range(0, len(ind), 3):
                a, b, c = w[ind[i]], w[ind[i + 1]], w[ind[i + 2]]
                if max(a[0], b[0], c[0]) < x0 or min(a[0], b[0], c[0]) > x1:
                    continue
                if max(a[2], b[2], c[2]) < z0 or min(a[2], b[2], c[2]) > z1:
                    continue
                if min(a[1], b[1], c[1]) > 40:
                    continue  # sky
                tris.append((a, b, c))
print(len(tris), 'triangles,', len(marks), 'spawn marks')
preview.render(tris, out, 900, (x0, z0, x1, z1), marks)
print('%.1f s' % (time.time() - t))
