# Soul King: where the soldiers of a level appear (Game\soulking.txt on the
# worker, read by the proxy: lines "<level> x y z").
#
# The spots of a level are the positions of AI node objects of its server
# object list (<level>.wldsrvr): level designers put those on the navigation
# mesh, so a soldier created there can walk. Which object classes to take is
# given per level below; a level with no navigation mesh is left out and the
# proxy uses its start points.
#
# usage: build-spots.py <worlds folder> <out soulking.txt>
import os
import re
import struct
import sys

# level file name -> (regex on "Class Name", lowest y, highest y)
LEVELS = {
    # Kill House: the rats' mesh covers the lower floor (y about -1857); the
    # horror set pieces have small meshes of their own that are not used.
    'tam_killhouse': (r'^(AINodeMenacePlace M6S1_|AINodeGuard Rat|AISpawner Rat)', -1900.0, -1800.0),
}


def objects(path):
    b = open(path, 'rb').read()
    magic, _, count = struct.unpack_from('<4sII', b, 0)
    assert magic == b'WLDS', path
    p = 12
    for _ in range(count):
        n, = struct.unpack_from('<H', b, p)
        cls = b[p + 2:p + 2 + n].decode('latin1')
        p += 2 + n
        n, = struct.unpack_from('<H', b, p)
        name = b[p + 2:p + 2 + n].decode('latin1')
        p += 2 + n
        _, x, y, z = struct.unpack_from('<I3f', b, p)
        p += 28
        yield cls, name, (x, y, z)
    assert p == len(b), path


root, out = sys.argv[1:3]
lines = ['# Soul King soldier spots: <level> x y z (made by build-spots.py)']
for folder, _, files in os.walk(root):
    for f in sorted(files):
        level = f[:-8].lower()
        if not f.lower().endswith('.wldsrvr') or level not in LEVELS:
            continue
        want, low, high = LEVELS[level]
        rx = re.compile(want)
        seen = []
        for cls, name, pos in objects(os.path.join(folder, f)):
            if not rx.search(cls + ' ' + name) or not low <= pos[1] <= high:
                continue
            if any((pos[0] - q[0]) ** 2 + (pos[2] - q[2]) ** 2 < 120.0 ** 2 for q in seen):
                continue  # one of a cluster is enough
            seen.append(pos)
            lines.append('%s %.1f %.1f %.1f' % ((level,) + pos))
        print(level, len(seen), 'spots')
open(out, 'w', newline='\n').write('\n'.join(lines) + '\n')
