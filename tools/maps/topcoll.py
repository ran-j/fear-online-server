# usage: topcoll.py <cache> <out.png> <x0> <z0> <x1> <z1> <world path> ...
# Top-down preview of the placed collision of F.E.A.R. 3 worlds inside a box.
import sys
import time
sys.path.insert(0, r'C:/fear-online-server\client_files\map-prototypes\fear3')
import assets  # noqa: E402
import preview  # noqa: E402
import world  # noqa: E402
t = time.time()
store = assets.Assets(r'C:/Program Files (x86)/Steam/steamapps/common/F.E.A.R. 3', sys.argv[1])
x0, z0, x1, z1 = map(float, sys.argv[3:7])
lv = world.Level(store)
objs = []
for wp in sys.argv[7:]:
    objs += lv.objects(wp)
tris, unknown = world.collision(lv, objs)
inside = [tr for tr in tris if max(p[0] for p in tr) >= x0 and min(p[0] for p in tr) <= x1 and max(p[2] for p in tr) >= z0 and min(p[2] for p in tr) <= z1 and min(p[1] for p in tr) < 40]
print(len(tris), 'collision triangles,', len(inside), 'in the box; unknown shapes', unknown, '; %.1fs' % (time.time() - t))
preview.render(inside, sys.argv[2], 900, (x0, z0, x1, z1))
