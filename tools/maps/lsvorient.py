import struct, sys
import numpy as np
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
import navmesh
KH = r'C:/Program Files (x86)/Steam/steamapps/common/FEAR Online/FEAR_Online/Game/worlds/mp/tam/tam_killhouse/tam_killhouse'
wld = open(KH + '.wld', 'rb').read()
ents, _ = navmesh.blind_entries(wld)
nav = [e for e in ents if e[1] == navmesh.BLIND_NAVMESH][0][2]
m = navmesh.parse(nav)
verts = np.array([struct.unpack_from('<3f', p, 28) for p in m['polys']])
print('nav verts', len(verts), verts.min(0), verts.max(0))
def load(face, name='01'):
    d = open(KH + '.lsv%s%s.tex' % (name, face), 'rb').read()
    h, w, pitch, depth = struct.unpack_from('<4I', d, 24)
    a = np.frombuffer(d, np.uint16, offset=140, count=w * h * depth).reshape(depth, h, w)
    r = ((a >> 11) & 31) / 31.0; g = ((a >> 5) & 63) / 63.0; b = (a & 31) / 31.0
    return (r + g + b) / 3, (w, h, depth)
py, (w, h, dd) = load('py')
print('dims', w, h, dd, 'mean', py.mean(), 'max', py.max())
print('per depth slice mean', np.round(py.mean(axis=(1, 2)), 3))
c = np.array([-3, 1001, 1130.]); half = np.array([8175.5, 2525, 4112])
lo = c - half
pts = verts + np.array([0, 60, 0])
for fx in (0, 1):
    for fz in (0, 1):
        for fy in (0, 1):
            t = (pts - lo) / (2 * half)
            ok = np.all((t >= 0) & (t < 1), axis=1)
            t = t[ok]
            u = t[:, 0] if not fx else 1 - t[:, 0]
            v = t[:, 2] if not fz else 1 - t[:, 2]
            wv = t[:, 1] if not fy else 1 - t[:, 1]
            s = py[(wv * dd).astype(int), (v * h).astype(int), (u * w).astype(int)]
            print('flipx', fx, 'flipz', fz, 'flipy', fy, 'n', len(s), 'mean %.3f' % s.mean(), 'black %.3f' % (s < 0.02).mean())
