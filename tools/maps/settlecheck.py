import sys, time, collections
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
import assets, world, settle, convert_level as cl
t = time.time()
store = assets.Assets(cl.F3, sys.argv[1]); lv = world.Level(store)
objs = []
for wp in sys.argv[2:]: objs += lv.objects(wp)
rep = []
settle.settle(lv, objs, settle.collider(lv), rep)
print(sum(settle.is_prop(o[5], o[1]) for o in objs), 'props,', len(rep), 'moved, %.0fs' % (time.time() - t))
c = collections.Counter()
for name, model, drop in sorted(rep, key=lambda r: -r[2]):
    print('%6.1f cm  %-30s %s' % (drop * 100, name, (model or '').replace(chr(92), '/').rsplit('/', 1)[-1]))
