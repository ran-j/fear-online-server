# Per start point: the collision surface right under it and above it, and
# render parts the converter's height filter drops.
import os, sys
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
import assets, world, convert_level as cl
cache = sys.argv[1]; worlds = sys.argv[2:]
lv = world.Level(assets.Assets(cl.F3, cache))
objs = []
for w in worlds: objs += lv.objects(w)
tris, _ = world.collision(lv, objs)
def hits(x, z):
    out = []
    for a, b, c in tris:
        d = (b[0]-a[0])*(c[2]-a[2]) - (c[0]-a[0])*(b[2]-a[2])
        if abs(d) < 1e-9: continue
        u = ((x-a[0])*(c[2]-a[2]) - (c[0]-a[0])*(z-a[2])) / d
        v = ((b[0]-a[0])*(z-a[2]) - (x-a[0])*(b[2]-a[2])) / d
        if u < 0 or v < 0 or u + v > 1: continue
        out.append(a[1] + u*(b[1]-a[1]) + v*(c[1]-a[1]))
    return sorted(out)
for o in objs:
    if cl.is_spawn(o[5]):
        x, y, z = o[3]
        h = hits(x, z)
        below = [v for v in h if v <= y + 0.6]
        above = [v for v in h if v > y + 0.6]
        print('spawn %7.2f %7.2f %7.2f  floor %s  next above %s' % (x, y, z, round(max(below), 2) if below else None, round(min(above), 2) if above else None))
hi = []
for oname, model, phys, pos, rot, parent in objs:
    m = lv.model(model) if model else None
    if not m: continue
    for (mat, verts, ind), ex in zip(m.parts, m.extra):
        w = [world.transform(v, pos, rot) for v in verts]
        lo = min(p[1] for p in w)
        if lo > 40.0: hi.append((round(lo, 1), model))
print('parts dropped by height', len(hi), hi[:8])
ys = [p[1] for t in tris for p in t]
print('collision y range', min(ys), max(ys))
