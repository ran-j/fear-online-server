# usage: wldobjs.py <file.wldsrvr> [class regex]
# Lists the objects of a server world file: index, class, name, position,
# rotation. Without a regex prints the count of each class.
import collections
import re
import struct
import sys


def load(path):
    b = open(path, 'rb').read()
    magic, ver, count = struct.unpack_from('<4sII', b, 0)
    assert magic == b'WLDS', magic
    p = 12
    out = []
    for _ in range(count):
        n, = struct.unpack_from('<H', b, p)
        cls = b[p + 2:p + 2 + n].decode('latin1')
        p += 2 + n
        n, = struct.unpack_from('<H', b, p)
        name = b[p + 2:p + 2 + n].decode('latin1')
        p += 2 + n
        idx, x, y, z, rx, ry, rz = struct.unpack_from('<I6f', b, p)
        p += 28
        out.append((idx, cls, name, (x, y, z), (rx, ry, rz)))
    return out, b[p:], ver


if __name__ == '__main__':
    objs, rest, ver = load(sys.argv[1])
    print('version', ver, 'objects', len(objs), 'bytes after the object list', len(rest))
    if len(sys.argv) > 2:
        rx = re.compile(sys.argv[2], re.I)
        for idx, cls, name, pos, rot in objs:
            if rx.search(cls) or rx.search(name):
                print('%4d %-22s %-44s (%9.1f %9.1f %9.1f) rot (%.2f %.2f %.2f)' % ((idx, cls, name) + pos + rot))
    else:
        c = collections.Counter(o[1] for o in objs)
        for k, v in sorted(c.items(), key=lambda kv: -kv[1]):
            print('%5d %s' % (v, k))
