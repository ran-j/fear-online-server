# F.E.A.R. 3 level -> triangle soup.
#
# A level (.dsworld) is a list of EmpireObjects. An object names its template
# (.dsobject, element "parents") and has components; a template can have a
# template of its own. The components that matter here:
#   PosRotComponent   position (metres) and rotation (3x3, row major)
#   ModelComponent    sceneObject -> .DSMODEL (render mesh)
#   PhysicsComponent  physicsModel -> .HKX (Havok collision)
# The most derived object's component wins over its templates'.
# Transforms use row vectors: world = local * R + position. Y is up.
#
# A .DSMODEL has vertxml elements (vertex streams; positions are float3 in the
# element's data block), idxxml (index_data: a triangle list), meshxml (which
# streams and indices make a mesh) and a SceneObject whose RigidMeshNodes
# place meshes with the absolute localToWorld (4x4, row vectors) of their
# TransformNode and name their material (graph_material).
import os
import struct
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import assets as assets_mod  # noqa: E402
import rorf  # noqa: E402

IDENTITY3 = [1.0, 0.0, 0.0, 0.0, 1.0, 0.0, 0.0, 0.0, 1.0]


def children(r, at):
    return r.element(at)[1]


def attrs(r, at):
    return dict(r.element(at)[0])


def child(r, at, name):
    for n, o in children(r, at):
        if n == name:
            return o
    return None


def file_ref(r, at):
    """The 'file' attribute of a resource key element (or None)."""
    if at is None:
        return None
    f = attrs(r, at).get('file')
    return f or None


# Vertex element types: byte size and decoder (little-endian).
#   2 float3, 4 colour (4 bytes), 5 bone indices (4 bytes), 10 short4 normalised
#   (tangent xyz + sign), 14 half2 (uv)
ELEMENT = {
    2: (12, lambda b, o: struct.unpack_from('<3f', b, o)),
    4: (4, lambda b, o: tuple(b[o:o + 4])),
    5: (4, lambda b, o: tuple(b[o:o + 4])),
    10: (8, lambda b, o: tuple(v / 32767.0 for v in struct.unpack_from('<4h', b, o))),
    14: (4, lambda b, o: struct.unpack_from('<2e', b, o)),
}


def read_stream(raw, count, elements):
    """{element name: [value per vertex]} of one vertex stream."""
    layout, off = [], 0
    for e in elements:
        t = e.get('type')
        if e.get('name') == 'null' or t == 0:
            continue
        if t not in ELEMENT:
            return {}
        layout.append((e.get('name'), off, ELEMENT[t][1]))
        off += ELEMENT[t][0]
    if not count or len(raw) < off * count:
        return {}
    stride = len(raw) // count
    if stride < off:
        return {}
    return {name: [dec(raw, i * stride + o) for i in range(count)] for name, o, dec in layout}


class Model:
    """Meshes of a .DSMODEL in model space: [(material, [(x, y, z)], [i0, i1, i2, ...])]."""

    def __init__(self, data):
        r = rorf.Rorf(data)
        streams, idx, meshes, nodes, transforms = {}, {}, {}, [], {}
        for name, off in children(r, r.root_at):
            a, ch, blk, _, _ = r.element(off)
            a = dict(a)
            if name == 'vertxml':
                els = [attrs(r, o) for n, o in ch if n == 'vertex_element']
                if blk is not None and a.get('numverts'):
                    streams[a['name']] = read_stream(r.block(blk), a['numverts'], els)
            elif name == 'idxxml':
                v = a.get('index_data')
                idx[a['name']] = v if isinstance(v, list) else ([v] if v is not None else [])
            elif name == 'meshxml':
                meshes[a['name']] = a
            elif name == 'SceneObject':
                nodes_at = child(r, off, 'Nodes')
                for nn, no in children(r, nodes_at) if nodes_at is not None else []:
                    na = attrs(r, no)
                    if nn == 'TransformNode':
                        transforms[na.get('name')] = na.get('localToWorld')
                    elif nn == 'RigidMeshNode':
                        mesh_at = child(r, no, 'mesh')
                        nodes.append((na.get('graph_material'), na.get('transformParent'),
                                      attrs(r, mesh_at).get('name') if mesh_at is not None else None, na.get('isOn', True)))
        self.parts = []
        self.extra = []  # per part: {'uv': [(u, v)], 'normal': [...], 'tangent': [(x, y, z, w)]} (model space)
        for material, parent, mesh_name, on in nodes:
            m = meshes.get(mesh_name)
            if not m or not on:
                continue
            s1 = streams.get(m.get('vertices')) or {}
            s2 = streams.get(m.get('vertices2')) or {}
            pos = s1.get('position') or s2.get('position')
            ind = idx.get(m.get('indices'))
            if not pos or not ind:
                continue
            extra = {k: (s2.get(k) or s1.get(k)) for k in ('uv0', 'normal', 'tangent_space0')}
            t = transforms.get(parent)
            if t and len(t) == 16 and t != [1.0, 0, 0, 0, 0, 1.0, 0, 0, 0, 0, 1.0, 0, 0, 0, 0, 1.0]:
                pos = [(x * t[0] + y * t[4] + z * t[8] + t[12],
                        x * t[1] + y * t[5] + z * t[9] + t[13],
                        x * t[2] + y * t[6] + z * t[10] + t[14]) for x, y, z in pos]
                rot = [t[0], t[1], t[2], t[4], t[5], t[6], t[8], t[9], t[10]]
                if extra['normal']:
                    extra['normal'] = [transform(n, (0, 0, 0), rot) for n in extra['normal']]
                if extra['tangent_space0']:
                    extra['tangent_space0'] = [transform(q[:3], (0, 0, 0), rot) + (q[3],) for q in extra['tangent_space0']]
            ind = ind[:len(ind) // 3 * 3]
            if max(ind) >= len(pos):
                continue
            self.parts.append((material, pos, ind))
            self.extra.append(extra)


class Level:
    def __init__(self, store):
        self.store = store
        self.templates = {}
        self.models = {}
        self.missing = set()

    def template(self, path):
        """Merged components of a template file: {component type: (rorf, element offset)}."""
        key = assets_mod.norm(path)
        if key in self.templates:
            return self.templates[key]
        self.templates[key] = {}
        data = self.store.read(path)
        if data is None:
            self.missing.add(path)
            return {}
        r = rorf.Rorf(data)
        objs = [o for n, o in children(r, r.root_at) if n == 'EmpireObject']
        comps = self.components(r, objs[0]) if objs else {}
        self.templates[key] = comps
        return comps

    def components(self, r, obj):
        merged = {}
        parents = child(r, obj, 'parents')
        for _, item in children(r, parents) if parents is not None else []:
            for _, value in children(r, item):
                f = file_ref(r, value)
                if f:
                    merged.update(self.template(f))
        comps = child(r, obj, 'Components')
        for cname, coff in children(r, comps) if comps is not None else []:
            merged[cname] = (r, coff)
        return merged

    def model(self, path):
        key = assets_mod.norm(path)
        if key not in self.models:
            data = self.store.read(path)
            if data is None:
                self.missing.add(path)
                self.models[key] = None
            else:
                try:
                    self.models[key] = Model(data)
                except Exception as e:  # noqa: BLE001
                    print('model %s: %r' % (path, e))
                    self.models[key] = None
        return self.models[key]

    def objects(self, world_path):
        """Placed objects: (name, model path or None, physics path or None, position, rotation, template file)."""
        data = self.store.read(world_path) if not os.path.exists(world_path) else open(world_path, 'rb').read()
        r = rorf.Rorf(data)
        out = []
        for n, obj in children(r, r.root_at):
            if n != 'EmpireObject':
                continue
            name = attrs(r, obj).get('name')
            comps = self.components(r, obj)
            parent = None
            parents = child(r, obj, 'parents')
            for _, item in children(r, parents) if parents is not None else []:
                for _, value in children(r, item):
                    parent = file_ref(r, value) or parent
            pos, rot = (0.0, 0.0, 0.0), IDENTITY3
            if 'PosRotComponent' in comps:
                pr, po = comps['PosRotComponent']
                pa = attrs(pr, po)
                pos = tuple(pa.get('position', pos))
                rot = pa.get('rotation', rot)
            model = phys = None
            if 'ModelComponent' in comps:
                mr, mo = comps['ModelComponent']
                model = file_ref(mr, child(mr, mo, 'sceneObject'))
            if 'PhysicsComponent' in comps:
                hr, ho = comps['PhysicsComponent']
                phys = file_ref(hr, child(hr, ho, 'physicsModel'))
            out.append((name, model, phys, pos, rot, parent))
        return out


def transform(v, pos, rot):
    x, y, z = v
    return (x * rot[0] + y * rot[3] + z * rot[6] + pos[0],
            x * rot[1] + y * rot[4] + z * rot[7] + pos[1],
            x * rot[2] + y * rot[5] + z * rot[8] + pos[2])


def write_obj(path, level, objects):
    """All placed render meshes into one OBJ (metres). Returns (triangles, bounds)."""
    tris = 0
    lo = [1e30] * 3
    hi = [-1e30] * 3
    base = 1
    with open(path, 'w', newline='\n') as f:
        for name, model, phys, pos, rot, parent in objects:
            m = level.model(model) if model else None
            if not m:
                continue
            f.write('g %s\n' % (name or 'object').replace(' ', '_'))
            for material, verts, ind in m.parts:
                f.write('usemtl %s\n' % (material or 'none').replace(' ', '_'))
                for v in verts:
                    w = transform(v, pos, rot)
                    for k in range(3):
                        lo[k] = min(lo[k], w[k])
                        hi[k] = max(hi[k], w[k])
                    f.write('v %.4f %.4f %.4f\n' % w)
                for i in range(0, len(ind), 3):
                    f.write('f %d %d %d\n' % (ind[i] + base, ind[i + 1] + base, ind[i + 2] + base))
                tris += len(ind) // 3
                base += len(verts)
    return tris, lo, hi


def collision(level, objects, cache=None):
    """World-space collision triangles of the placed objects (from their .HKX)."""
    import hkcoll
    if cache is None:
        cache = {}
    out = []
    unknown = set()
    for name, model, phys, pos, rot, parent in objects:
        if not phys:
            continue
        key = assets_mod.norm(phys)
        if key not in cache:
            data = level.store.read(phys)
            if data is None:
                level.missing.add(phys)
                cache[key] = []
            else:
                tris, unk = hkcoll.triangles(data)
                unknown |= unk
                cache[key] = tris
        mirrored = (rot[0] * (rot[4] * rot[8] - rot[5] * rot[7]) - rot[1] * (rot[3] * rot[8] - rot[5] * rot[6])
                    + rot[2] * (rot[3] * rot[7] - rot[4] * rot[6])) < 0
        for tri in cache[key]:
            t = tuple(transform(p, pos, rot) for p in tri)
            out.append((t[0], t[2], t[1]) if mirrored else t)
    return out, unknown



def lights(level, world_path):
    """F.E.A.R. 3 lights (HardwareLightComponent) that start on:
    (type, position m, rotation 3x3, colour rgb, intensity, outer radius m, outer angle deg)."""
    data = level.store.read(world_path) if not os.path.exists(world_path) else open(world_path, 'rb').read()
    r = rorf.Rorf(data)
    out = []
    for n, obj in children(r, r.root_at):
        if n != 'EmpireObject':
            continue
        comps = level.components(r, obj)
        if 'HardwareLightComponent' not in comps:
            continue
        lr, lo = comps['HardwareLightComponent']
        a = attrs(lr, lo)
        if not a.get('bStartState', True):
            continue
        data_at = child(lr, lo, 'pLightData')
        d = attrs(lr, data_at) if data_at is not None else {}
        pos, rot = (0.0, 0.0, 0.0), IDENTITY3
        if 'PosRotComponent' in comps:
            pa = attrs(*comps['PosRotComponent'])
            pos = tuple(pa.get('position', pos))
            rot = pa.get('rotation', rot)
        off = a.get('offset') or [0.0, 0.0, 0.0]
        pos = transform(off, pos, rot)
        col = d.get('diffuse2') or [1.0, 1.0, 1.0, 1.0]
        out.append((a.get('enLightType'), pos, rot, tuple(col[:3]), col[3] if len(col) > 3 else 1.0,
                    d.get('fOuterRadius', 0.0), d.get('fOuterAngle', 0.0)))
    return out


def blockers(level, world_path, group='PlayerBlocker'):
    """F.E.A.R. 3 player blockers: box regions (RegionComponent kBox + RegionPhysicsComponent) in the
    editor group \Regions\PlayerBlocker - invisible walls that keep players on the map (Tarmac's upper
    walkways have 105). Returns world-space triangles (metres) of each box. The box is centred on the
    object's position; fLength runs along its local Z axis, fWidth along X, fHeight along Y (checked
    against Tarmac: long thin blockers lie along ledges that run on local Z)."""
    data = level.store.read(world_path) if not os.path.exists(world_path) else open(world_path, 'rb').read()
    r = rorf.Rorf(data)
    out = []
    for n, obj in children(r, r.root_at):
        if n != 'EmpireObject':
            continue
        comps = level.components(r, obj)
        if 'RegionPhysicsComponent' not in comps or 'RegionComponent' not in comps:
            continue
        ed = child(r, obj, 'EmpireObjectData')
        if group.lower() not in ((attrs(r, ed).get('groupName') if ed is not None else '') or '').lower():
            continue
        rr, ro = comps['RegionComponent']
        if attrs(rr, ro).get('enRegionType') != 'kBox':
            continue
        info = child(rr, ro, 'pRegionInfo')
        d = attrs(rr, info) if info is not None else {}
        hx, hy, hz = d.get('fWidth', 0.0) / 2, d.get('fHeight', 0.0) / 2, d.get('fLength', 0.0) / 2
        if min(hx, hz) <= 0.0 and max(hx, hz) <= 0.0 or hy <= 0.0:
            continue
        hx, hz = max(hx, 0.05), max(hz, 0.05)  # a plane (width 0) still needs some thickness
        pos, rot = (0.0, 0.0, 0.0), IDENTITY3
        if 'PosRotComponent' in comps:
            pa = attrs(*comps['PosRotComponent'])
            pos, rot = tuple(pa.get('position', pos)), pa.get('rotation', rot)
        c = [transform((x, y, z), pos, rot) for x in (-hx, hx) for y in (-hy, hy) for z in (-hz, hz)]
        # corners: index = 4*xi + 2*yi + zi; the 6 faces as quads, 2 triangles each
        for q in ((0, 1, 3, 2), (4, 6, 7, 5), (0, 4, 5, 1), (2, 3, 7, 6), (0, 2, 6, 4), (1, 5, 7, 3)):
            out.append((c[q[0]], c[q[1]], c[q[2]]))
            out.append((c[q[0]], c[q[2]], c[q[3]]))
    return out
