# Yes/no attributes of Character/Proxy records: raw attribute slots, to check how bools are stored.
import struct, sys
sys.path.insert(0, r'C:/fear-online-server\server\scripts\soul-king\local-test')
import gadb, gadbdump
s, cats = gadb.load(sys.argv[1])
nm = gadbdump.names()
for cn, recs in cats:
    if cn != 'Character/Proxy': continue
    for rn, attrs, vals in recs:
        if rn not in ('Turret', 'EPA', 'EPA_MP', 'EPA_PVE', 'TakeMP_SNIPER_sniperN'): continue
        bools = [(nm.get(hh, '%#x' % hh), cnt, vi) for hh, typ, cnt, vi in attrs if (typ & 0x3f) == 1]
        print(rn, 'values:', len(vals), 'first words: %08x %08x %08x' % tuple(vals[:3]), 'bools:', len(bools), 'max index', max(b[2] for b in bools))
        row = []
        for n, cnt, vi in sorted(bools, key=lambda b: b[2]):
            a = (vals[0] >> vi) & 1 if vi < 32 else None
            b = (vals[vi // 32] >> (vi % 32)) & 1
            row.append('%s[%d]=%s/%s' % (n, vi, a, b))
        print('   ', '  '.join(row))
