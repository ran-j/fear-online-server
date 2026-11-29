# Client render files of a converted level (.global.wldmsh + .wldclnt), in
# the layout of compile-room/export_world.py render_files (which the game
# loaded), with any number of sections: each material's triangles are cut into
# sections of at most SECTION_VERTS vertices, and every section gets its own
# entry in the material list (so all counts stay equal, as in the proven file).
# Vertex format and planar UVs come from export_world.render_section.
import os
import struct
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.join(HERE, '..', 'compile-room'))
from export_world import VERSION, lt_string, name_hash, render_section  # noqa: E402

SECTION_VERTS = 60000


def write_render(out_base, mesh_path, groups):
    """groups: {material path: [(normal, [p0, p1, p2]) in cm]}. Writes <out_base>.global.wldmsh and .wldclnt."""
    chunks = []
    for material, faces in groups.items():
        cur, n = [], 0
        for f in faces:
            if n + len(f[1]) > SECTION_VERTS:
                chunks.append((material, cur))
                cur, n = [], 0
            cur.append(f)
            n += len(f[1])
        if cur:
            chunks.append((material, cur))
    vertices = bytearray()
    indices = bytearray()
    sections, placements, materials = [], [], []
    bounds = [float('inf')] * 3 + [-float('inf')] * 3
    for index, (material, faces) in enumerate(chunks):
        vertex_data, index_data, box = render_section(faces)
        sections.append(struct.pack('<9I', 0, len(vertex_data) // 60, len(indices) // 2,
                                    len(vertices) // 60, len(index_data) // 6, index, 0, 0, 0))
        placements.append(struct.pack('<6f2I', *box, 0, index))
        materials.append(material)
        vertices.extend(vertex_data)
        indices.extend(index_data)
        bounds = [min(a, b) for a, b in zip(bounds[:3], box[:3])] + [max(a, b) for a, b in zip(bounds[3:], box[3:])]
    count = len(sections)
    declaration = bytes((0, 2, 0, 0, 0, 2, 1, 0, 0, 4, 5, 0, 0, 1, 4, 0, 0, 2, 2, 0, 0, 2, 3, 0))
    mesh = b''.join((
        b'MESH', struct.pack('<7I', 1, 1, count, 1, 6, len(vertices) + len(indices), 0),
        struct.pack('<3I', count, len(vertices), len(indices)), bytes(vertices), bytes(indices),
        struct.pack('<2I', 1, 6), declaration, struct.pack('<I', count), *sections,
    ))
    client = b''.join((
        b'WLDC', struct.pack('<11I', VERSION, 1, 1, count, 0, 0, 0, 1, count, 0, 0),
        struct.pack('<2I', 1, count), lt_string(mesh_path), struct.pack('<I', 0),
        *(lt_string(m) for m in materials),
        struct.pack('<4I', count, 0, 0, 0), *placements,
        struct.pack('<6I', 0, 0, 0, 0, 0, 0),
        struct.pack('<7I', 1, 0, 1, 0, 0, 0, 1),
        struct.pack('<I6f5I', name_hash('Main'), *bounds, 0, 0, 0, 1, 0),
        struct.pack('<6I', 1, 3, 0, 0xffffffff, 0xffffffff, 0),
    ))
    open(out_base + '.global.wldmsh', 'wb').write(mesh)
    open(out_base + '.wldclnt', 'wb').write(client)
    return dict(sections=count, vertices=len(vertices) // 60, triangles=len(indices) // 6, mesh_bytes=len(mesh))


def _cross(a, b):
    return (a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0])


def _split(verts, ind):
    """A part cut into pieces of at most SECTION_VERTS vertices (whole triangles, vertices remapped)."""
    if len(verts) <= SECTION_VERTS:
        return [(verts, ind)]
    out = []
    remap, pv, pi = {}, [], []
    for t in range(0, len(ind), 3):
        tri = ind[t:t + 3]
        if len(pv) + 3 > SECTION_VERTS:
            out.append((pv, pi))
            remap, pv, pi = {}, [], []
        for i in tri:
            if i not in remap:
                remap[i] = len(pv)
                pv.append(verts[i])
            pi.append(remap[i])
    if pi:
        out.append((pv, pi))
    return out


def write_render_parts(out_base, mesh_path, groups):
    """groups: {material path: [(vertices, indices)]}, a vertex being
    (position cm, normal, (u, v), tangent xyz + sign). Same file layout as
    write_render; vertices are shared within a part and parts are packed into
    sections of at most SECTION_VERTS vertices (16-bit indices)."""
    chunks = []
    for material, parts in groups.items():
        cur_v, cur_i = [], []
        for verts, ind in (piece for part in parts for piece in _split(*part)):
            if len(cur_v) + len(verts) > SECTION_VERTS:
                chunks.append((material, cur_v, cur_i))
                cur_v, cur_i = [], []
            base = len(cur_v)
            cur_v.extend(verts)
            cur_i.extend(i + base for i in ind)
        if cur_v:
            chunks.append((material, cur_v, cur_i))
    vertices = bytearray()
    indices = bytearray()
    sections, placements, materials = [], [], []
    bounds = [float('inf')] * 3 + [-float('inf')] * 3
    for index, (material, verts, ind) in enumerate(chunks):
        vd = bytearray()
        lo = [float('inf')] * 3
        hi = [-float('inf')] * 3
        for p, n, uv, t in verts:
            b = _cross(n, t[:3])
            s = -1.0 if t[3] < 0 else 1.0
            vd += struct.pack('<6fI8f', p[0], p[1], p[2], n[0], n[1], n[2], 0xffffffff, uv[0], uv[1],
                              t[0], t[1], t[2], b[0] * s, b[1] * s, b[2] * s)
            for k in range(3):
                lo[k] = min(lo[k], p[k])
                hi[k] = max(hi[k], p[k])
        idx = struct.pack('<%dH' % len(ind), *ind)
        box = lo + hi
        sections.append(struct.pack('<9I', 0, len(verts), len(indices) // 2, len(vertices) // 60, len(ind) // 3, index, 0, 0, 0))
        placements.append(struct.pack('<6f2I', *box, 0, index))
        materials.append(material)
        vertices.extend(vd)
        indices.extend(idx)
        bounds = [min(a, b) for a, b in zip(bounds[:3], box[:3])] + [max(a, b) for a, b in zip(bounds[3:], box[3:])]
    count = len(sections)
    declaration = bytes((0, 2, 0, 0, 0, 2, 1, 0, 0, 4, 5, 0, 0, 1, 4, 0, 0, 2, 2, 0, 0, 2, 3, 0))
    mesh = b''.join((
        b'MESH', struct.pack('<7I', 1, 1, count, 1, 6, len(vertices) + len(indices), 0),
        struct.pack('<3I', count, len(vertices), len(indices)), bytes(vertices), bytes(indices),
        struct.pack('<2I', 1, 6), declaration, struct.pack('<I', count), *sections,
    ))
    client = b''.join((
        b'WLDC', struct.pack('<11I', VERSION, 1, 1, count, 0, 0, 0, 1, count, 0, 0),
        struct.pack('<2I', 1, count), lt_string(mesh_path), struct.pack('<I', 0),
        *(lt_string(m) for m in materials),
        struct.pack('<4I', count, 0, 0, 0), *placements,
        struct.pack('<6I', 0, 0, 0, 0, 0, 0),
        struct.pack('<7I', 1, 0, 1, 0, 0, 0, 1),
        struct.pack('<I6f5I', name_hash('Main'), *bounds, 0, 0, 0, 1, 0),
        struct.pack('<6I', 1, 3, 0, 0xffffffff, 0xffffffff, 0),
    ))
    open(out_base + '.global.wldmsh', 'wb').write(mesh)
    open(out_base + '.wldclnt', 'wb').write(client)
    return dict(sections=count, vertices=len(vertices) // 60, triangles=len(indices) // 6, mesh_bytes=len(mesh))
