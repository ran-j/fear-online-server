# Survey of LightDirectional / WorldProperties settings over every stock world
# (loose files and the .Arch01 archives).
import collections, io, os, struct, sys, tempfile
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
import ltar, gadb, gadbdump
B = chr(92)
g = ltar.Game(r'C:/Program Files (x86)/Steam/steamapps/common/FEAR Online/FEAR_Online')
loose = []
root = os.path.join(g.root, 'Game')
for dp, dn, fn in os.walk(os.path.join(root, 'worlds')):
    for f in fn:
        if f.endswith('.wldsrvr'):
            loose.append(os.path.relpath(os.path.join(dp, f), root).replace(os.sep, B).lower())
keys = sorted(set([k for k in g.index if k.endswith('.wldsrvr')] + loose))
nm = gadbdump.names()
def load_objs(b):
    magic, ver, count = struct.unpack_from('<4sII', b, 0); p = 12; out = []
    for _ in range(count):
        n, = struct.unpack_from('<H', b, p); cls = b[p+2:p+2+n].decode('latin1'); p += 2+n
        n, = struct.unpack_from('<H', b, p); name = b[p+2:p+2+n].decode('latin1'); p += 2+n
        idx, x, y, z, rx, ry, rz = struct.unpack_from('<I6f', b, p); p += 28
        out.append((idx, cls, name, (x, y, z), (rx, ry, rz)))
    return out
want = sys.argv[1] if len(sys.argv) > 1 else 'LightDirectional'
for k in keys:
    try:
        objs = load_objs(g.read(k))
        db = g.read(k[:-8] + '.gamedb')
    except Exception as e:
        continue
    tmp = os.path.join(tempfile.gettempdir(), 'survey.gamedb'); open(tmp, 'wb').write(db)
    s, cats = gadb.load(tmp)
    pool = db[28:28 + struct.unpack_from('<I', db, 8)[0]]
    recs = cats[0][1]
    for idx, cls, name, pos, rot in objs:
        if cls != want: continue
        rn, attrs, vals = recs[idx]
        props = {}
        for hh, typ, cnt, vi in attrs:
            t = typ & 0x3f; n = nm.get(hh, '%#x' % hh)
            if t == 1: v = (vals[0] >> vi) & 1
            elif t == 2: v = round(struct.unpack('<f', struct.pack('<I', vals[vi]))[0], 3)
            elif t == 3: v = vals[vi] & 0xffffffff; v = '#%08x' % v
            elif t == 7: v = tuple(round(x, 3) for x in struct.unpack_from('<3f', pool, vals[vi]))
            elif 4 <= t <= 8: v = s(vals[vi])
            else: v = 't%d:%#x' % (t, vals[vi])
            props[n] = v
        print(k.rsplit(B, 1)[-1][:-8], name, [round(r, 2) for r in rot], props)
