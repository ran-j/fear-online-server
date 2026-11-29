# F.E.A.R. Online physics world (.wld, "WLDP" version 126) reader, enough to
# find where each part of the file starts. Layout as written by
# compile-room/export_world.py (physics_file), generalised to several models:
#   "WLDP" [u32 126] [world bounds 9f] [tree bounds 6f] [u32 tree nodes]
#   [tree flags: (nodes+7)/8 bytes]
#   [9 x u32: name count, names size, normal count, model count, nodes,
#             polygons, indices, vertices, extra]  [extra x u32]
#   [names: names size + name count * 8] [normals: count * 12]
#   per model: [5 x u32 flags, points, polygons, indices, nodes] [bounds 6f]
#              [polygon sizes: 1 byte each] [polygons: u8 u8 u16 u32 f32 + size * u32]
#              [nodes: 8 bytes each] [points: 12 bytes each]
#   then the Havok collision: [u32 shape count] [shapes ...]
import struct
import sys


def read(data):
    assert data[:4] == b'WLDP'
    ver, = struct.unpack_from('<I', data, 4)
    p = 8 + 36 + 24
    tree_nodes, = struct.unpack_from('<I', data, p)
    p += 4 + (tree_nodes + 7) // 8
    counts = struct.unpack_from('<9I', data, p)
    p += 36
    name_count, names_size, normal_count, model_count = counts[:4]
    p += 4 * counts[8]  # the ninth count: that many u32s before the names
    names_at = p
    p += names_size + name_count * 8
    p += normal_count * 12
    models = []
    for m in range(model_count):
        flags, points, polys, indices, nodes = struct.unpack_from('<5I', data, p)
        start = p
        p += 20 + 24
        sizes = data[p:p + polys]
        p += polys
        for s in sizes:
            p += 12 + 4 * s
        p += nodes * 8
        p += points * 12
        models.append(dict(at=start, flags=flags, points=points, polys=polys, indices=indices, nodes=nodes, end=p))
    return dict(version=ver, counts=counts, names_at=names_at, models=models, collision_at=p, size=len(data))


if __name__ == '__main__':
    d = open(sys.argv[1], 'rb').read()
    w = read(d)
    print('version', w['version'], 'counts', w['counts'])
    print('models', len(w['models']), 'sum polys', sum(m['polys'] for m in w['models']),
          'sum points', sum(m['points'] for m in w['models']), 'sum nodes', sum(m['nodes'] for m in w['models']))
    for m in w['models'][:5]:
        print('  ', m)
    c = w['collision_at']
    print('collision at %#x of %#x' % (c, w['size']), 'next u32s', struct.unpack_from('<12I', d, c))
    print(d[c:c + 160].hex(' ', 4))
