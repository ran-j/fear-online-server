# A frame from a chosen place: every GameStartPoint of the test runtime's <map>.wldsrvr is moved to
# (x, z) on the collision floor under it, facing (tx, tz); the frame is grabbed (grabframe.py) and
# the original file put back.
# usage: lookat.py <map> <collision pickle (metres)> <out prefix> x,z,tx,tz[,y hint] [...]
import math
import os
import pickle
import struct
import subprocess
import sys

import numpy as np

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.dirname(HERE))
import lsvbake  # noqa: E402

RT = r'C:/Program Files (x86)/Steam/steamapps/common/FEAR Online/SoulKingTestRuntime'
name, coll, prefix = sys.argv[1:4]
views = [[float(v) for v in a.split(',')] for a in sys.argv[4:]]
tr = lsvbake.Tracer(np.array(pickle.load(open(coll, 'rb'))) * 100.0)
path = os.path.join(RT, 'Game', 'worlds', 'mp', 'f3', name, name + '.wldsrvr')
orig = open(path, 'rb').read()
n = struct.unpack_from('<I', orig, 8)[0]
o, starts = 12, []
for _ in range(n):
    ln, = struct.unpack_from('<H', orig, o)
    cls = orig[o + 2:o + 2 + ln].decode()
    o += 2 + ln
    ln, = struct.unpack_from('<H', orig, o)
    o += 2 + ln
    if cls == 'GameStartPoint':
        starts.append(o)
    o += 28
try:
    for k, v in enumerate(views):
        x, z, tx, tz = v[:4]
        top = v[4] if len(v) > 4 else 3000.0
        st = np.empty(128, np.int32)
        t, hit = lsvbake._trace(x, top, z, 0.0, -1.0, 0.0, 1e6, False, *tr.bvh, tr.v0, tr.e1, tr.e2, st)
        y = top - t + 30.0 if hit >= 0 else 0.0
        yaw = math.atan2(tx - x, tz - z)
        d = bytearray(orig)
        for off in starts:
            struct.pack_into('<6f', d, off + 4, x, y, z, 0.0, yaw, 0.0)
        open(path, 'wb').write(bytes(d))
        B = chr(92)
        subprocess.run([sys.executable, os.path.join(HERE, 'grabframe.py'), RT, B.join(('worlds', 'mp', 'f3', name, name)),
                        '%s_v%d' % (prefix, k), '34', os.environ.get('STEPS', 'grab')],
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=200)
        print(k, (round(x), round(y), round(z)), os.path.exists('%s_v%d_1.png' % (prefix, k)), flush=True)
finally:
    open(path, 'wb').write(orig)
