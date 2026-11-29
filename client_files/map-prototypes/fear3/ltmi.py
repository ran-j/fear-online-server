# F.E.A.R. Online material files (.mat, "LTMI" version 4):
#   header: "LTMI", 4, data size, texture count u16, scalar count u16,
#           scalar bytes, a shader-specific u32
#   shader path: u16 length + text (no terminator)
#   data: the scalar values, then the texture paths (zero-terminated, each
#         starting on a 4-byte boundary); data size is a multiple of 4
#   parameters: u16 type (1 texture, 4 int, 5 float), u16 texture kind,
#               u16 name length + name, u32 offset into the data
import struct


def parse(d):
    magic, ver, size, ntex, nsc, scbytes, extra = struct.unpack_from('<4sIIHHII', d, 0)
    assert magic == b'LTMI' and ver == 4
    o = 24
    n = struct.unpack_from('<H', d, o)[0]
    shader = d[o + 2:o + 2 + n].decode('latin1')
    o += 2 + n
    data = d[o:o + size]
    o += size
    params = []
    while o < len(d):
        typ, kind, ln = struct.unpack_from('<3H', d, o)
        name = d[o + 6:o + 6 + ln].decode('latin1')
        off = struct.unpack_from('<I', d, o + 6 + ln)[0]
        o += 10 + ln
        if typ == 1:
            value = data[off:data.index(b'\0', off)].decode('latin1')
        else:
            value = data[off:off + 4]
        params.append([typ, kind, name, value])
    assert len(params) == ntex + nsc
    return dict(shader=shader, extra=extra, params=params)


def build(m):
    scal = [p for p in m['params'] if p[0] != 1]
    texs = [p for p in m['params'] if p[0] == 1]
    data = bytearray()
    offs = {}
    for p in scal:
        offs[p[2]] = len(data)
        data += p[3]
    for p in texs:
        offs[p[2]] = len(data)
        data += p[3].encode('latin1') + b'\0'
        data += b'\0' * (-len(data) % 4)
    sh = m['shader'].encode('latin1')
    out = [b'LTMI', struct.pack('<IIHHII', 4, len(data), len(texs), len(scal), 4 * len(scal), m['extra']),
           struct.pack('<H', len(sh)), sh, bytes(data)]
    for typ, kind, name, value in m['params']:
        nb = name.encode('latin1')
        out.append(struct.pack('<3H', typ, kind, len(nb)) + nb + struct.pack('<I', offs[name]))
    return b''.join(out)


def with_textures(template, textures):
    """Material bytes of a template .mat with some texture parameters replaced: {param name: path}."""
    m = parse(template)
    for p in m['params']:
        if p[0] == 1 and p[2] in textures:
            p[3] = textures[p[2]]
    return build(m)
