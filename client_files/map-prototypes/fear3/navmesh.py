# F.E.A.R. Online AI nav mesh (blind object data of type 0x83F47C31 in a .wld).
#
# .wld blind data (last part of the file, CWorldSharedBSP::Load sub_479343):
#   [u32 count] [u32 region size] [region] [count x (u32 size, u32 type, u32 offset)]
# The AINavMesh server object's BlindDataIndex names the entry (it must be > 0).
#
# Nav mesh entry (GameServer CAIMgr::SetupNavMesh sub_10311420 /
# CAINavMesh::InitNavMesh sub_102DDCD0): [u32] then version 22 and a chain of
# counted arrays; ARRAYS lists them in file order: (name, record bytes,
# CAINavMesh member offset of the count). Three special parts follow (raw
# block, a counted raw block, variable records).
import struct

BLIND_NAVMESH = 0x83F47C31
VERSION = 22

ARRAYS = [
    ('a172', 8, 172),
    ('a180', 64, 180),
    ('a188', 4, 188),
    ('a196', 4, 196),
    ('a204', 4, 204),
    ('a212', 4, 212),
    ('verts', 12, 84),
    ('polys', 84, 68),
    ('a220', 4, 220),
    ('a148', 32, 148),
    ('edges', 56, 76),
    ('a156', 16, 156),
    ('a164', 16, 164),
    ('a108', 20, 108),
    ('a116', 16, 116),
    ('a124', 12, 124),
    ('a228', 8, 228),
]


def blind_entries(wld):
    """[(size, type, data bytes)] of a .wld's blind data, read from the end of the file."""
    # find the count/size header: try counts until the table and region fit
    n = len(wld)
    for count in range(0, 64):
        tab = n - 12 * count
        if tab < 8:
            break
        ents = [struct.unpack_from('<3I', wld, tab + 12 * i) for i in range(count)]
        region = sum(e[0] for e in ents)
        start = tab - region
        c, size = struct.unpack_from('<2I', wld, start - 8)
        if c == count and size == region and all(e[2] + e[0] <= region for e in ents):
            return [(e[0], e[1], wld[start + e[2]:start + e[2] + e[0]]) for e in ents], start - 8
    raise ValueError('no blind data table found')


def parse(blob):
    d = blob
    o = 4
    ver, = struct.unpack_from('<I', d, o)
    assert ver == VERSION, ver
    o += 4
    out = {'head': struct.unpack_from('<I', d, 0)[0]}
    for name, size, _ in ARRAYS:
        n, = struct.unpack_from('<I', d, o)
        o += 4
        out[name] = [d[o + size * i:o + size * (i + 1)] for i in range(n)]
        o += size * n
    n, = struct.unpack_from('<I', d, o)
    o += 4
    out['raw252'] = d[o:o + n]
    o += n
    out['v236'], n = struct.unpack_from('<2I', d, o)
    o += 8
    out['raw240'] = d[o:o + n]
    o += n
    n, = struct.unpack_from('<I', d, o)
    o += 4
    recs = []
    for _ in range(n):
        k = struct.unpack_from('<I', d, o + 24)[0]
        size = 4 * (7 + 3 * k)
        recs.append(d[o:o + size])
        o += size
    out['recs244'] = recs
    for name, size in (('a272', 148), ('a256', 52)):
        n, = struct.unpack_from('<I', d, o)
        o += 4
        out[name] = [d[o + size * i:o + size * (i + 1)] for i in range(n)]
        o += size * n
    out['v264'], = struct.unpack_from('<I', d, o)
    out['rest268'] = d[o + 4:]
    return out


def build(m):
    out = [struct.pack('<2I', m['head'], VERSION)]
    for name, size, _ in ARRAYS:
        items = m[name]
        assert all(len(x) == size for x in items), name
        out.append(struct.pack('<I', len(items)) + b''.join(items))
    out.append(struct.pack('<I', len(m['raw252'])) + m['raw252'])
    out.append(struct.pack('<2I', m['v236'], len(m['raw240'])) + m['raw240'])
    out.append(struct.pack('<I', len(m['recs244'])) + b''.join(m['recs244']))
    for name in ('a272', 'a256'):
        out.append(struct.pack('<I', len(m[name])) + b''.join(m[name]))
    out.append(struct.pack('<I', m['v264']) + m['rest268'])
    return b''.join(out)


if __name__ == '__main__':
    import sys
    wld = open(sys.argv[1], 'rb').read()
    ents, at = blind_entries(wld)
    print('blind data at', at, [(s, hex(t)) for s, t, _ in ents])
    for s, t, data in ents:
        if t != BLIND_NAVMESH:
            continue
        m = parse(data)
        assert build(m) == data, 'round trip'
        for k, v in m.items():
            if isinstance(v, list):
                print('%-8s %5d' % (k, len(v)), v[0].hex(' ') if v else '')
            elif isinstance(v, bytes):
                print('%-8s %5d bytes' % (k, len(v)), v[:48].hex(' '))
            else:
                print('%-8s %s' % (k, v))
