# Proxy records of Loki.gamedb with yes/no values decoded as bits of the record's first value.
import struct, sys
sys.path.insert(0, r'C:/fear-online-server\server\scripts\soul-king\local-test')
import gadb, gadbdump
s, cats = gadb.load(sys.argv[1])
nm = gadbdump.names()
want = sys.argv[3:] or None
for cn, recs in cats:
    if cn != sys.argv[2]:
        continue
    for rn, attrs, vals in recs:
        row = {}
        for hh, typ, cnt, vi in attrs:
            t = typ & 0x3f
            n = nm.get(hh, '%#x' % hh)
            if t == 1:
                row[n] = (vals[0] >> vi) & 1
            elif t == 2:
                row[n] = round(struct.unpack('<f', struct.pack('<I', vals[vi]))[0], 3)
            elif t == 3:
                row[n] = struct.unpack('<i', struct.pack('<I', vals[vi]))[0]
            elif t == 4:
                row[n] = s(vals[vi])
        keys = want or sorted(k for k, v in row.items() if isinstance(v, int) and v in (0, 1))
        print(rn, {k: row.get(k) for k in keys})
