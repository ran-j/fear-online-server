# Frames from several start points of a converted map in the test runtime: for each chosen start N the
# runtime's <map>.wldsrvr gets every GameStartPoint moved onto start N (position and yaw), the frame
# is grabbed (grabframe.py), and the original file is put back.
# usage: views.py <map> <out prefix> <start index> [...]
import os
import shutil
import struct
import subprocess
import sys

RT = r'C:/Program Files (x86)/Steam/steamapps/common/FEAR Online/SoulKingTestRuntime'
HERE = os.path.dirname(os.path.abspath(__file__))
name, prefix = sys.argv[1], sys.argv[2]
picks = [int(a) for a in sys.argv[3:]]
path = os.path.join(RT, 'Game', 'worlds', 'mp', 'f3', name, name + '.wldsrvr')
orig = open(path, 'rb').read()


def parse(d):
    n = struct.unpack_from('<I', d, 8)[0]
    o, out = 12, []
    for _ in range(n):
        l, = struct.unpack_from('<H', d, o)
        cls = d[o + 2:o + 2 + l].decode()
        o += 2 + l
        l, = struct.unpack_from('<H', d, o)
        o += 2 + l
        out.append((cls, o))  # offset of (index u32, 6 floats)
        o += 28
    return out


objs = parse(orig)
starts = [off for cls, off in objs if cls == 'GameStartPoint']
try:
    for k in picks:
        d = bytearray(orig)
        src = orig[starts[k] + 4:starts[k] + 28]
        for off in starts:
            d[off + 4:off + 28] = src
        open(path, 'wb').write(bytes(d))
        B = chr(92)
        world = B.join(('worlds', 'mp', 'f3', name, name))
        subprocess.run([sys.executable, os.path.join(HERE, 'grabframe.py'), RT, world, '%s_s%02d' % (prefix, k), '34', 'grab'],
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=200)
        print(k, os.path.exists('%s_s%02d_1.png' % (prefix, k)), flush=True)
finally:
    open(path, 'wb').write(orig)
