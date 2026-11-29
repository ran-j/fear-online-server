# Frames from any spots of a converted map in the test runtime: every GameStartPoint of the runtime's
# <map>.wldsrvr is moved to (x, y, z) (cm, feet) facing (tx, tz), the frame is grabbed (grabframe.py),
# and the original file is put back.
# usage: lookat.py <map> <out prefix> x,y,z,tx,tz [...]
import math, os, struct, subprocess, sys
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
RT = r'C:/Program Files (x86)/Steam/steamapps/common/FEAR Online/SoulKingTestRuntime'
HERE = os.path.dirname(os.path.abspath(__file__))
name, prefix = sys.argv[1], sys.argv[2]
path = os.path.join(RT, 'Game', 'worlds', 'mp', 'f3', name, name + '.wldsrvr')
orig = open(path, 'rb').read()


def parse(d):
    n = struct.unpack_from('<I', d, 8)[0]
    o, out = 12, []
    for _ in range(n):
        l, = struct.unpack_from('<H', d, o); cls = d[o + 2:o + 2 + l].decode(); o += 2 + l
        l, = struct.unpack_from('<H', d, o); o += 2 + l
        out.append((cls, o)); o += 28
    return out


starts = [off for cls, off in parse(orig) if cls == 'GameStartPoint']
try:
    for k, spec in enumerate(sys.argv[3:]):
        x, y, z, tx, tz = map(float, spec.split(','))
        d = bytearray(orig)
        for off in starts:
            struct.pack_into('<6f', d, off + 4, x, y, z, 0.0, math.atan2(tx - x, tz - z), 0.0)
        open(path, 'wb').write(bytes(d))
        world = chr(92).join(('worlds', 'mp', 'f3', name, name))
        subprocess.run([sys.executable, os.path.join(HERE, 'grabframe.py'), RT, world, '%s_%d' % (prefix, k), '34', 'grab'],
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=200)
        print(k, spec, os.path.exists('%s_%d_1.png' % (prefix, k)), flush=True)
finally:
    open(path, 'wb').write(orig)
