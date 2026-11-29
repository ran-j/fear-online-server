# Trigger boxes (DIMS, 3 floats in the string blob) of the Run Away safe zones and other triggers.
import re, struct, sys
sys.path.insert(0, r'C:/fear-online-server\server\scripts\soul-king\local-test')
import gadb, gadbdump, wldobjs

base = sys.argv[1]
rx = re.compile(sys.argv[2])
objs, _, _ = wldobjs.load(base + '.wldsrvr')
blob = open(base + '.gamedb', 'rb').read()
s, cats = gadb.load(base + '.gamedb')
recs = cats[0][1]
nm = gadbdump.names()
# locate the string table the same way gadb does: header 28 bytes then sts bytes
_, ver, sts, *_ = struct.unpack_from('<4s6I', blob, 0)
st = blob[28:28 + sts]
for idx, cls, name, pos, rot in objs:
    if not rx.search(name):
        continue
    rn, attrs, vals = recs[idx]
    out = []
    for hh, typ, cnt, vi in attrs:
        t = typ & 0x3f
        n = nm.get(hh, '%#x' % hh)
        if t == 7 or n in ('DIMS',):
            v = vals[vi]
            f = struct.unpack_from('<3f', st, v)
            out.append('%s=(%.0f %.0f %.0f)' % (n, *f))
        elif t == 3:
            out.append('%s=%d' % (n, struct.unpack('<i', struct.pack('<I', vals[vi]))[0]))
        elif t == 2:
            out.append('%s=%g' % (n, struct.unpack('<f', struct.pack('<I', vals[vi]))[0]))
        elif t == 1:
            out.append('%s=%d' % (n, (vals[0] >> vi) & 1))
    print('%-14s %-16s pos (%.0f %.0f %.0f) rot (%.2f %.2f %.2f)  %s' % ((cls, name) + pos + rot + (' '.join(out),)))
