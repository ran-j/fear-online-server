# LSV face brightness in the cells around a point (box from the bake dump):
# lsvcol.py <out dir> <name> <bake.pkl> x y z
import pickle
import struct
import sys

import numpy as np

out, name, pkl = sys.argv[1:4]
px, py, pz = map(float, sys.argv[4:7])
dump = pickle.load(open(pkl, 'rb'))
blo, bhi = np.array(dump['blo']), np.array(dump['bhi'])


def load(face):
    d = open('%s/%s.lsv01%s.tex' % (out, name, face), 'rb').read()[12:]
    h, w, _, dep = struct.unpack_from('<4I', d, 12)
    pix = np.frombuffer(d, '<u2', h * w * dep, 128).reshape(dep, h, w).astype(np.int32)
    r = (pix >> 11) / 31.0; g = ((pix >> 5) & 63) / 63.0; b = (pix & 31) / 31.0
    return (r + g + b) / 3, (w, h, dep)


faces = {f: load(f) for f in ('py', 'ny', 'px', 'nx', 'pz', 'nz')}
v, (w, h, dep) = faces['py']
size = bhi - blo
ci = int((px - blo[0]) / size[0] * w); cj = int((pz - blo[2]) / size[2] * h); ck = int((bhi[1] - py) / size[1] * dep)
print('cell size x %.0f z %.0f y %.0f; point cell i %d j %d k %d' % (size[0] / w, size[2] / h, size[1] / dep, ci, cj, ck))
for k in range(max(ck - 2, 0), min(ck + 3, dep)):
    yc = bhi[1] - (k + 0.5) / dep * size[1]
    print('slice k=%d centre y %.0f  +Y face:' % (k, yc))
    for j in range(max(cj - 3, 0), min(cj + 4, h)):
        print('   ', ' '.join('%.2f' % v[k, j, i] for i in range(max(ci - 4, 0), min(ci + 5, w))))
