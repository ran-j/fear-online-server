# usage: gadbdump.py <file.gamedb> <category regex> [record regex]
# Dumps records with attribute names resolved from a dictionary of every
# identifier-like string in the game DLLs (cached in names.cache beside this
# script; delete it to rebuild). Links are shown as category/record.
import os
import re
import struct
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
import gadb  # noqa: E402

GAME = 'C:/Program Files (x86)/Steam/steamapps/common/FEAR Online/FEAR_Online/Game'
CACHE = os.path.join(HERE, 'names.cache')


def names():
    if not os.path.exists(CACHE):
        found = set()
        for f in ('GameServer.dll.orig.bak', 'GameClient.dll', 'GameServer.dll'):
            p = os.path.join(GAME, f)
            if os.path.exists(p):
                b = open(p, 'rb').read()
                for m in re.finditer(rb'[A-Za-z_][A-Za-z0-9_ ]{1,63}', b):
                    found.add(m.group().decode())
        open(CACHE, 'w').write('\n'.join(sorted(found)))
    out = {}
    for n in open(CACHE).read().split('\n'):
        out.setdefault(gadb.h(n), n)
    return out


def main():
    s, cats = gadb.load(sys.argv[1])
    crx = re.compile(sys.argv[2], re.I)
    rrx = re.compile(sys.argv[3], re.I) if len(sys.argv) > 3 else None
    nm = names()
    for cn, recs in cats:
        if not crx.search(cn):
            continue
        for rn, attrs, vals in recs:
            if rrx and not rrx.search(rn):
                continue
            print('[%s / %s]' % (cn, rn))
            for hh, typ, cnt, idx in attrs:
                t = typ & 0x3f
                out = []
                for k in range(cnt):
                    v = vals[idx + k]
                    if 4 <= t <= 8:
                        out.append(repr(s(v)))
                    elif t == 2:
                        out.append('%g' % struct.unpack('<f', struct.pack('<I', v))[0])
                    elif t in (9, 10):
                        if v == 0xffffffff:
                            out.append('<none>')
                        else:
                            c, r = v >> 16, v & 0xffff
                            try:
                                out.append('->%s/%s' % (cats[c][0], cats[c][1][r][0]))
                            except IndexError:
                                out.append('->?%#x' % v)
                    elif t == 3:
                        out.append('%d' % struct.unpack('<i', struct.pack('<I', v))[0])
                    else:
                        out.append('t%d:%#x' % (t, v))
                print('    %-32s t%d %s' % (nm.get(hh, '%#010x' % hh), t, ', '.join(out)))


if __name__ == '__main__':
    main()
