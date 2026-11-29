# Default key bindings of Loki.gamedb: each Binding struct of a Profile/Inputs/PC/Bindings record.
import struct, sys
sys.path.insert(0, r'C:/fear-online-server\server\scripts\soul-king\local-test')
import gadb, gadbdump
s, cats = gadb.load(sys.argv[1])
nm = gadbdump.names()
def recname(link):
    c, r = link >> 16, link & 0xffff
    if c >= len(cats) or r >= len(cats[c][1]): return '<none>'
    return cats[c][0] + '/' + cats[c][1][r][0]
def fields(link):
    c, r = link >> 16, link & 0xffff
    rn, attrs, vals = cats[c][1][r]
    out = {}
    for hh, typ, cnt, vi in attrs:
        t = typ & 0x3f; n = nm.get(hh, '%#x' % hh)
        if t in (9, 10): out[n] = [recname(vals[vi + k]).split('/')[-1] for k in range(cnt)]
        elif t == 4: out[n] = [s(vals[vi + k]) for k in range(cnt)]
        elif t == 3: out[n] = [struct.unpack('<i', struct.pack('<I', vals[vi + k]))[0] for k in range(cnt)]
    return out
for cn, recs in cats:
    if cn != 'Profile/Inputs/PC/Bindings': continue
    for rn, attrs, vals in recs:
        if rn not in sys.argv[2:]: continue
        print('==', rn)
        for hh, typ, cnt, vi in attrs:
            if (typ & 0x3f) in (9, 10):
                for k in range(cnt):
                    f = fields(vals[vi + k])
                    print('  ', ' | '.join('%s=%s' % (a, ','.join(map(str, b))) for a, b in f.items()))
