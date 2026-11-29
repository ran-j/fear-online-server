# Writes a F.E.A.R. Online physics world (.wld, WLDP 126) with one world model
# ("PhysicsBSP") from a triangle soup:
#   - the BSP model: points and polygons in centimetres, planes as a shared
#     normal list plus a distance per polygon, nodes as (polygon, word), the
#     word holding the plane's axis class in bits 25..27, "front is a leaf" in
#     bit 29, "back is a leaf" in bit 30 and the front child's relative index in
#     the low 25 bits; the back child is the next node.
#   - the Havok collision: one mesh shape (metres) with a MOPP code made by
#     mopp.py.
# Layout and constants from compile-room/export_world.py and the converted
# test room (collision-fixed/compile_room.wld), which the game loaded.
import math
import random
import struct

import mopp

VERSION = 126
AXIAL = {(1, 0, 0): 0, (-1, 0, 0): 1, (0, 1, 0): 2, (0, -1, 0): 3, (0, 0, 1): 4, (0, 0, -1): 5}
EPS = 0.05  # cm
# Shape header of a mesh shape, as in the test room (type 1 at u32 index 7).
# Shape record of a volume's world model (no mesh): copied from smm_downfall's
# EndlessFall00 (shape 1 of that world, 96 bytes and nothing after it).
VOLUME_SHAPE_HEADER = struct.pack('<24I', 0, 0, 0, 0, 0, 0, 0x3F800000, 0, 0, 0x4127ACA0, 0, 0, 0, 0, 0x3F800000, 2,
                                  0x3F800000, 0x3F8CCCCD, 0xC0000000, 0x40200000, 0x40200000, 0x40200000, 0, 0)
SHAPE_HEADER = struct.pack('<24I', 0, 0, 0, 0, 0, 0, 0x3F800000, 1, 0x3F800000, 0x3F8CCCCD,
                           *([0] * 13), 0x3F800000)
TAIL = struct.pack('<2I', 0, 0) + struct.pack('<12I', 4, 0, 0, 0, 0, 0, 0, 0, 0, 0xFFFFFFFF, 0, 1) + b'\0' * 4 + struct.pack('<5I', 0, 0, 0, 0, 0)


def _sub(a, b):
    return (a[0] - b[0], a[1] - b[1], a[2] - b[2])


def _cross(a, b):
    return (a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0])


def _dot(a, b):
    return a[0] * b[0] + a[1] * b[1] + a[2] * b[2]


def plane_of(poly):
    n = _cross(_sub(poly[1], poly[0]), _sub(poly[2], poly[0]))
    ln = math.sqrt(_dot(n, n))
    if ln < 1e-9:
        return None
    n = (n[0] / ln, n[1] / ln, n[2] / ln)
    # snap near-axial normals so the axis class bits apply
    for k in range(3):
        if abs(abs(n[k]) - 1.0) < 1e-6:
            n = tuple(float(round(n[j])) if j == k else 0.0 for j in range(3))
    return n, _dot(n, poly[0])


def split(poly, n, d):
    """(front part, back part) of a convex polygon cut by the plane n.p = d."""
    side = [_dot(n, p) - d for p in poly]
    if all(s >= -EPS for s in side):
        return poly, None
    if all(s <= EPS for s in side):
        return None, poly
    front, back = [], []
    for i, p in enumerate(poly):
        q = poly[(i + 1) % len(poly)]
        sp, sq = side[i], side[(i + 1) % len(poly)]
        if sp >= -EPS:
            front.append(p)
        if sp <= EPS:
            back.append(p)
        if (sp > EPS and sq < -EPS) or (sp < -EPS and sq > EPS):
            t = sp / (sp - sq)
            x = (p[0] + (q[0] - p[0]) * t, p[1] + (q[1] - p[1]) * t, p[2] + (q[2] - p[2]) * t)
            front.append(x)
            back.append(x)
    return (front if len(front) >= 3 else None), (back if len(back) >= 3 else None)


def build_bsp(polys, seed=1, surfaces=None):
    """Autopartition BSP. Returns (polygons [(points, normal, dist, surface)], nodes [(poly, back, front)]).
    surfaces: a surface id per input polygon (0 when not given); pieces keep their polygon's."""
    rng = random.Random(seed)
    out_polys = []
    nodes = []
    # each work item: (list of (points, normal, dist), parent node index, side) ; side 'b' or 'f'
    root_items = []
    for i, p in enumerate(polys):
        pl = plane_of(p)
        if pl:
            root_items.append((p, pl[0], pl[1], surfaces[i] if surfaces else 0))
    stack = [(root_items, None, None)]
    while stack:
        items, parent, side = stack.pop()
        if not items:
            continue
        cands = items if len(items) <= 6 else rng.sample(items, 6)
        best = None
        for cp in cands:
            n, d = cp[1], cp[2]
            nf = nb = ns = 0
            for it in items:
                s = [_dot(n, p) - d for p in it[0]]
                if all(x >= -EPS for x in s):
                    nf += 1
                elif all(x <= EPS for x in s):
                    nb += 1
                else:
                    ns += 1
            score = 8 * ns + abs(nf - nb)
            if best is None or score < best[0]:
                best = (score, cp)
        sp = best[1]
        n, d = sp[1], sp[2]
        out_polys.append((sp[0], n, d, sp[3]))
        me = len(nodes)
        nodes.append([len(out_polys) - 1, -1, -1])
        if parent is not None:
            nodes[parent][1 if side == 'b' else 2] = me
        fronts, backs = [], []
        for it in items:
            if it is sp:
                continue
            f, b = split(it[0], n, d)
            if f:
                fronts.append((f, it[1], it[2], it[3]))
            if b:
                backs.append((b, it[1], it[2], it[3]))
        stack.append((fronts, me, 'f'))
        stack.append((backs, me, 'b'))
    return out_polys, nodes


def encode_nodes(nodes, polys):
    order, positions, pending = [], {}, [0] if nodes else []
    while pending:
        src = pending.pop()
        positions[src] = len(order)
        order.append(src)
        _, back, front = nodes[src]
        for child in (front, back):
            if child >= 0:
                pending.append(child)
    out = bytearray()
    for index, src in enumerate(order):
        poly, back, front = nodes[src]
        n = polys[poly][1]
        word = AXIAL.get(tuple(int(x) if x in (1.0, -1.0, 0.0) else 9 for x in n), 6) << 25
        if front < 0:
            word |= 1 << 29
        else:
            word |= positions[front] - index
        if back < 0:
            word |= 1 << 30
        out += struct.pack('<2I', order.index(src) if False else poly_index_after(src, nodes, polys), word)
    return out, order


def poly_index_after(src, nodes, polys):
    return nodes[src][0]


def blind_data(entries):
    """The last part of a .wld (CWorldSharedBSP::Load, Engine sub_479343): [u32 count]
    [u32 region size] [region] [count x (u32 size, u32 type, u32 offset)]; each
    entry starts on a 4-byte boundary."""
    region = bytearray()
    table = []
    for typ, data in entries:
        region += b'\0' * (-len(region) % 4)
        table.append(struct.pack('<3I', len(data), typ, len(region)))
        region += data
    region += b'\0' * (-len(region) % 4)
    return struct.pack('<2I', len(entries), len(region)) + bytes(region) + b''.join(table)


def write_wld(path, tris_m, seed=1, log=print, blind=(), volumes=(), surfaces=None):
    """tris_m: triangles in metres (world space, F.E.A.R. Online axes).
    blind: [(type, bytes)] blind object data entries (index = position).
    volumes: [(world model name, (half x, half y, half z) cm)] box world
    models for volume objects of the same name (positioned by the object)."""
    # Havok collision (metres)
    vmap, verts, tris, tri_surf = {}, [], [], []
    for ti, t in enumerate(tris_m):
        ids = []
        for p in t:
            key = (round(p[0], 4), round(p[1], 4), round(p[2], 4))
            if key not in vmap:
                vmap[key] = len(verts)
                verts.append(key)
            ids.append(vmap[key])
        if len(set(ids)) == 3:
            tris.append(tuple(ids))
            tri_surf.append(surfaces[ti] if surfaces else 0)
    info, code = mopp.encode_mesh(verts, tris)
    log('collision: %d vertices, %d triangles, MOPP %d bytes' % (len(verts), len(tris), len(code)))
    # BSP (centimetres)
    polys_cm = [[(v[0] * 100.0, v[1] * 100.0, v[2] * 100.0) for v in (verts[a], verts[b], verts[c])] for a, b, c in tris]
    # each polygon's surface (SurfaceFlags id, the u16 after the two flag bytes): 0 (unknown) on every
    # polygon made each bullet's DoVector pass through everything until its loop limit ("Infinite
    # loop encountered", hundreds a match) and the converted maps' servers lagged
    bsp_polys, nodes = build_bsp(polys_cm, seed, tri_surf)
    log('bsp: %d polygons (%d triangles in), %d nodes' % (len(bsp_polys), len(polys_cm), len(nodes)))
    normals, nidx = [], {}
    points, pidx = [], {}
    poly_bytes_sizes = bytearray()
    poly_bytes = bytearray()
    index_count = 0
    for pts, n, d, surf in bsp_polys:
        key = (round(n[0], 6), round(n[1], 6), round(n[2], 6))
        if key not in nidx:
            nidx[key] = len(normals)
            normals.append(n)
        refs = []
        for p in pts:
            k = (round(p[0], 3), round(p[1], 3), round(p[2], 3))
            if k not in pidx:
                pidx[k] = len(points)
                points.append(p)
            refs.append(pidx[k])
        if len(refs) > 255:
            raise ValueError('polygon with more than 255 points')
        poly_bytes_sizes.append(len(refs))
        poly_bytes += struct.pack('<BBHIf', 1, 255, surf, nidx[key], d) + struct.pack('<%dI' % len(refs), *refs)
        index_count += len(refs)
    node_bytes, _ = encode_nodes(nodes, bsp_polys)
    lo = [min(p[k] for p in points) for k in range(3)]
    hi = [max(p[k] for p in points) for k in range(3)]
    half = [(hi[k] - lo[k]) / 2 for k in range(3)]
    center = [(hi[k] + lo[k]) / 2 for k in range(3)]
    models = [struct.pack('<5I', 1, len(points), len(bsp_polys), index_count, len(nodes)) + struct.pack('<6f', *half, *center)
              + bytes(poly_bytes_sizes) + bytes(poly_bytes) + bytes(node_bytes) + b''.join(struct.pack('<3f', *p) for p in points)]
    totals = [len(nodes), len(bsp_polys), index_count, len(points)]
    shapes = []
    fmt = 'H' if len(verts) < 65536 else 'I'
    shapes.append(b''.join((
        SHAPE_HEADER, struct.pack('<2I', len(verts), 3 * len(tris)),
        b''.join(struct.pack('<3f', *v) for v in verts),
        struct.pack('<%d%s' % (3 * len(tris), fmt), *[i for t in tris for i in t]),
        struct.pack('<4f', *info), struct.pack('<I', len(code)), code,
    )))
    # volumes (kill boxes): a box world model each, in the volume object's
    # own space (the object's position is the box centre), like smm_downfall's
    # EndlessFall00: polygons with flags 10, outward planes, no collision
    names = [('PhysicsBSP', 0)]
    for vi, (vname, vhalf) in enumerate(volumes):
        hx, hy, hz = vhalf
        c = [(x, y, z) for x in (-hx, hx) for y in (-hy, hy) for z in (-hz, hz)]
        faces = [[(-hx, hy, -hz), (-hx, hy, hz), (hx, hy, hz), (hx, hy, -hz)],  # top (+y), clockwise seen from outside
                 [(-hx, -hy, -hz), (hx, -hy, -hz), (hx, -hy, hz), (-hx, -hy, hz)],
                 [(hx, -hy, -hz), (hx, hy, -hz), (hx, hy, hz), (hx, -hy, hz)],
                 [(-hx, -hy, -hz), (-hx, -hy, hz), (-hx, hy, hz), (-hx, hy, -hz)],
                 [(-hx, -hy, hz), (hx, -hy, hz), (hx, hy, hz), (-hx, hy, hz)],
                 [(-hx, -hy, -hz), (-hx, hy, -hz), (hx, hy, -hz), (hx, -hy, -hz)]]
        vpolys, vnodes = build_bsp(faces, seed)
        assert len(vpolys) == 6 and all(_dot(plane_of(f)[0], f[0]) > 0 for f in faces), 'box faces must face out'
        vsizes, vbytes, vidx = bytearray(), bytearray(), 0
        for pts, n, d, _ in vpolys:
            key = (round(n[0], 6), round(n[1], 6), round(n[2], 6))
            if key not in nidx:
                nidx[key] = len(normals)
                normals.append(n)
            refs = [c.index(p) for p in pts]
            vsizes.append(len(refs))
            vbytes += struct.pack('<BBHIf', 1, 255, 10, nidx[key], d) + struct.pack('<%dI' % len(refs), *refs)
            vidx += len(refs)
        vnode_bytes, _ = encode_nodes(vnodes, vpolys)
        models.append(struct.pack('<5I', 0, 8, 6, vidx, len(vnodes)) + struct.pack('<6f', hx, hy, hz, 0.0, 0.0, 0.0)
                      + bytes(vsizes) + bytes(vbytes) + bytes(vnode_bytes) + b''.join(struct.pack('<3f', *p) for p in c))
        totals = [totals[0] + len(vnodes), totals[1] + 6, totals[2] + vidx, totals[3] + 8]
        # collision: one 1 cm triangle at the box's bottom corner (under the floor for a ladder, far
        # below the level for a kill box), with a real MOPP code. An empty mesh with an empty MOPP
        # code crashed clients (Engine.exe+db460, hkpExtendedMeshShape triangle fetch: the MOPP walk
        # read past the empty code and returned a garbage key) and an Oil Rig worker (EngineServer
        # +66F0C) when something touched the volume. The engine finds what is inside a volume from
        # its BSP, not from this shape.
        x, y, z = -hx / 100.0, -hy / 100.0, -hz / 100.0
        vv = [(x, y, z), (x, y, z + 0.01), (x + 0.01, y, z)]
        vinfo, vcode = mopp.encode_mesh(vv, [(0, 1, 2)])
        shapes.append(b''.join((
            SHAPE_HEADER, struct.pack('<2I', 3, 3), b''.join(struct.pack('<3f', *v) for v in vv),
            struct.pack('<3H', 0, 1, 2), struct.pack('<4f', *vinfo), struct.pack('<I', len(vcode)), vcode)))
        names.append((vname, vi + 1))
    # name table: the names (sorted, any case), then (name offset, model index) each
    names.sort(key=lambda x: x[0].lower())
    blob, entries = bytearray(), []
    for n, mi in names:
        entries.append(struct.pack('<2I', len(blob), mi))
        blob += n.encode('ascii') + b'\0'
    blob += b'\0' * (-len(blob) % 4)
    counts = (len(names), len(blob), len(normals), len(models), *totals, 0)
    geometry = b''.join((
        b'WLDP', struct.pack('<I', VERSION),
        struct.pack('<9f', *lo, *hi, 0.0, 0.0, 0.0),
        struct.pack('<6f', *lo, *hi),
        struct.pack('<I', 5), b'\x01',
        struct.pack('<9I', *counts),
        bytes(blob), b''.join(entries),
        b''.join(struct.pack('<3f', *n) for n in normals),
        *models,
    ))
    collision = struct.pack('<I', len(shapes)) + b''.join(shapes)
    data = geometry + collision + TAIL[:-8] + blind_data(blind)
    open(path, 'wb').write(data)
    log('wrote %s: %d bytes' % (path, len(data)))
    return dict(bounds_cm=(lo, hi), verts=len(verts), tris=len(tris), mopp=len(code), bsp_nodes=len(nodes))
