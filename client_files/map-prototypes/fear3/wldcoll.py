# The Havok collision part of a F.E.A.R. Online .wld: one shape per world model.
#   [u32 shape count] then per shape:
#   [96-byte header] [u32 vertex count] [u32 index count]
#   [vertices: float3 each, metres] [indices: u16 if fewer than 65536 vertices, else u32]
#   [code info: 4 floats] [u32 MOPP size] [MOPP code]
import struct
import sys

import wldp


def shapes(data):
    w = wldp.read(data)
    p = w['collision_at']
    n, = struct.unpack_from('<I', data, p)
    p += 4
    out = []
    for _ in range(n):
        header = data[p:p + 96]
        p += 96
        nv, ni = struct.unpack_from('<2I', data, p)
        p += 8
        verts = [struct.unpack_from('<3f', data, p + 12 * i) for i in range(nv)]
        p += 12 * nv
        fmt = 'H' if nv < 65536 else 'I'
        idx = struct.unpack_from('<%d%s' % (ni, fmt), data, p)
        p += ni * struct.calcsize(fmt)
        info = struct.unpack_from('<4f', data, p)
        p += 16
        size, = struct.unpack_from('<I', data, p)
        p += 4
        code = data[p:p + size]
        p += size
        tris = [idx[i:i + 3] for i in range(0, len(idx) - 2, 3)]
        out.append(dict(header=header, verts=verts, tris=tris, info=info, code=code))
    return out, p


if __name__ == '__main__':
    import random
    import mopp
    data = open(sys.argv[1], 'rb').read()
    ss, end = shapes(data)
    print(len(ss), 'shapes; collision ends at %#x of %#x' % (end, len(data)))
    for i, s in enumerate(ss[:int(sys.argv[2]) if len(sys.argv) > 2 else 3]):
        t = s['tris']
        if not t:
            print(i, 'empty')
            continue
        lo = [min(v[k] for v in s['verts']) for k in range(3)]
        hi = [max(v[k] for v in s['verts']) for k in range(3)]
        expect = mopp.code_info(lo, hi)
        sample = None if len(t) <= 3000 else random.Random(1).sample(range(len(t)), 3000)
        miss = mopp.check(s['code'], s['info'], s['verts'], t, sample)
        found = mopp.query(s['code'], [-1e9] * 3, [1e9] * 3)
        print('%d: %d tris, mopp %d bytes, info %s (expected %s), all-query ids %d (max %s), misses %d of %d checked'
              % (i, len(t), len(s['code']), [round(x, 3) for x in s['info']], [round(x, 3) for x in expect],
                 len(found), max(found) if found else None, len(miss), len(sample) if sample else len(t)))
