# usage: objprops.py <world base path (no extension)> <class regex> [max objects]
# Server objects of a class with their properties from the world's .gamedb
# (names resolved like gadbdump.py; yes/no values are bits of the record's first value).
import re
import struct
import sys

import gadb
import gadbdump
import wldobjs


def main():
    base, crx = sys.argv[1], re.compile(sys.argv[2], re.I)
    limit = int(sys.argv[3]) if len(sys.argv) > 3 else 5
    objs, _, _ = wldobjs.load(base + '.wldsrvr')
    s, cats = gadb.load(base + '.gamedb')
    recs = cats[0][1]
    nm = gadbdump.names()
    shown = 0
    for idx, cls, name, pos, rot in objs:
        if not crx.search(cls) or shown >= limit:
            continue
        shown += 1
        print('%s %s pos (%.0f %.0f %.0f) rot (%.2f %.2f %.2f) record %d' % ((cls, name) + pos + rot + (idx,)))
        rn, attrs, vals = recs[idx]
        for hh, typ, cnt, vi in attrs:
            t = typ & 0x3f
            if t == 1:
                out = [str((vals[0] >> vi) & 1)]
            else:
                out = []
                for k in range(cnt):
                    v = vals[vi + k] if vi + k < len(vals) else None
                    if v is None:
                        out.append('?')
                    elif 4 <= t <= 8:
                        out.append(repr(s(v)))
                    elif t == 2:
                        out.append('%g' % struct.unpack('<f', struct.pack('<I', v))[0])
                    elif t == 3:
                        out.append('%d' % struct.unpack('<i', struct.pack('<I', v))[0])
                    else:
                        out.append('t%d:%#x' % (t, v))
            print('    %-28s t%d x%d %s' % (nm.get(hh, '%#010x' % hh), t, cnt, ', '.join(out)))


if __name__ == '__main__':
    main()
