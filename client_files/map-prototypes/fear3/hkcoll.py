# F.E.A.R. 3 collision (.HKX, Havok 2010.2) -> triangles in the object's space.
# Offsets are those of the files' own hkClass data (32-bit layout), see the
# notes in hkx.py. Every hkpRigidBody of the file contributes its shape, moved
# by the body's transform (hkMotionState.transform: rotation columns, then
# translation). Convex shapes are approximated by their surfaces (boxes and
# hulls exactly; cylinders and capsules with 8 sides), their convex radius
# added to boxes.
import math
import struct

import hkx

SIDES = 8


def _v4(pf, s, o):
    return pf.at(s, o, '4f')


def _transform(pf, s, o):
    """hkTransform at (s, o): (columns c0, c1, c2, translation)."""
    c0 = _v4(pf, s, o)[:3]
    c1 = _v4(pf, s, o + 16)[:3]
    c2 = _v4(pf, s, o + 32)[:3]
    t = _v4(pf, s, o + 48)[:3]
    return (c0, c1, c2, t)


def _apply(m, p):
    c0, c1, c2, t = m
    return (c0[0] * p[0] + c1[0] * p[1] + c2[0] * p[2] + t[0],
            c0[1] * p[0] + c1[1] * p[1] + c2[1] * p[2] + t[1],
            c0[2] * p[0] + c1[2] * p[1] + c2[2] * p[2] + t[2])


def _qs_apply(qs, p):
    """hkQsTransform: translation, rotation quaternion (x, y, z, w), scale."""
    t, q, s = qs
    p = (p[0] * s[0], p[1] * s[1], p[2] * s[2])
    x, y, z, w = q
    # rotate p by q
    ix = w * p[0] + y * p[2] - z * p[1]
    iy = w * p[1] + z * p[0] - x * p[2]
    iz = w * p[2] + x * p[1] - y * p[0]
    iw = -x * p[0] - y * p[1] - z * p[2]
    rx = ix * w + iw * -x + iy * -z - iz * -y
    ry = iy * w + iw * -y + iz * -x - ix * -z
    rz = iz * w + iw * -z + ix * -y - iy * -x
    return (rx + t[0], ry + t[1], rz + t[2])


def _box(c, h):
    x, y, z = h
    v = [(c[0] + sx * x, c[1] + sy * y, c[2] + sz * z) for sx in (-1, 1) for sy in (-1, 1) for sz in (-1, 1)]
    faces = [(0, 1, 3, 2), (4, 6, 7, 5), (0, 4, 5, 1), (2, 3, 7, 6), (0, 2, 6, 4), (1, 5, 7, 3)]
    out = []
    for a, b, cc, d in faces:
        out.append((v[a], v[b], v[cc]))
        out.append((v[a], v[cc], v[d]))
    return out


def _tube(a, b, r):
    """A closed 8-sided prism from a to b of radius r."""
    ax = (b[0] - a[0], b[1] - a[1], b[2] - a[2])
    ln = math.sqrt(sum(x * x for x in ax)) or 1e-6
    d = (ax[0] / ln, ax[1] / ln, ax[2] / ln)
    helper = (1.0, 0.0, 0.0) if abs(d[0]) < 0.9 else (0.0, 1.0, 0.0)
    u = (d[1] * helper[2] - d[2] * helper[1], d[2] * helper[0] - d[0] * helper[2], d[0] * helper[1] - d[1] * helper[0])
    un = math.sqrt(sum(x * x for x in u))
    u = tuple(x / un for x in u)
    w = (d[1] * u[2] - d[2] * u[1], d[2] * u[0] - d[0] * u[2], d[0] * u[1] - d[1] * u[0])
    ring = []
    for i in range(SIDES):
        t = 2 * math.pi * i / SIDES
        ring.append(tuple(r * (math.cos(t) * u[k] + math.sin(t) * w[k]) for k in range(3)))
    ra = [tuple(a[k] + p[k] for k in range(3)) for p in ring]
    rb = [tuple(b[k] + p[k] for k in range(3)) for p in ring]
    out = []
    for i in range(SIDES):
        j = (i + 1) % SIDES
        out.append((ra[i], rb[j], rb[i]))  # sides facing out (they faced in: barrels, posts)
        out.append((ra[i], ra[j], rb[j]))
        out.append((a, ra[j], ra[i]))
        out.append((b, rb[i], rb[j]))
    return out


def _hull_from_planes(verts, planes):
    out = []
    for nx, ny, nz, d in planes:
        on = [v for v in verts if abs(nx * v[0] + ny * v[1] + nz * v[2] + d) < 1e-3]
        if len(on) < 3:
            continue
        c = tuple(sum(v[k] for v in on) / len(on) for k in range(3))
        helper = (1.0, 0.0, 0.0) if abs(nx) < 0.9 else (0.0, 1.0, 0.0)
        u = (ny * helper[2] - nz * helper[1], nz * helper[0] - nx * helper[2], nx * helper[1] - ny * helper[0])
        w = (ny * u[2] - nz * u[1], nz * u[0] - nx * u[2], nx * u[1] - ny * u[0])
        on.sort(key=lambda v: math.atan2(sum((v[k] - c[k]) * w[k] for k in range(3)), sum((v[k] - c[k]) * u[k] for k in range(3))))
        for i in range(1, len(on) - 1):
            out.append((on[0], on[i], on[i + 1]))
    return out


class Extractor:
    def __init__(self, data):
        self.pf = hkx.Packfile(data)
        self.kind = {(s, o): c for s, o, c in self.pf.objects}
        self.unknown = set()

    def bodies(self):
        return [(s, o) for (s, o), c in self.kind.items() if c == 'hkpRigidBody']

    def triangles(self):
        out = []
        for s, o in self.bodies():
            shape = self.pf.ptr(s, o + 16)
            m = _transform(self.pf, s, o + 224 + 16)
            for tri in self.shape(shape):
                out.append(tuple(_apply(m, p) for p in tri))
        return out

    def array(self, s, o):
        p, n = self.pf.array(s, o)
        return p, n

    def shape(self, ref):
        if ref is None:
            return []
        pf = self.pf
        s, o = ref
        c = self.kind.get(ref)
        if c == 'hkpMoppBvTreeShape':
            return self.shape(pf.ptr(s, o + 52))
        if c in ('hkpStorageExtendedMeshShape', 'hkpExtendedMeshShape'):
            return self.mesh(s, o)
        if c == 'hkpConvexTranslateShape':
            t = _v4(pf, s, o + 32)[:3]
            return [tuple((p[0] + t[0], p[1] + t[1], p[2] + t[2]) for p in tri) for tri in self.shape(pf.ptr(s, o + 24))]
        if c == 'hkpConvexTransformShape':
            m = _transform(pf, s, o + 32)
            return [tuple(_apply(m, p) for p in tri) for tri in self.shape(pf.ptr(s, o + 24))]
        if c == 'hkpListShape':
            p, n = self.array(s, o + 24)
            out = []
            for i in range(n if p else 0):
                out += self.shape(pf.ptr(p[0], p[1] + 16 * i))
            return out
        if c == 'hkpBoxShape':
            r, = pf.at(s, o + 16, 'f')
            h = _v4(pf, s, o + 32)[:3]
            return _box((0.0, 0.0, 0.0), tuple(x + r for x in h))
        if c == 'hkpCylinderShape':
            r, = pf.at(s, o + 20, 'f')
            cr, = pf.at(s, o + 16, 'f')
            return _tube(_v4(pf, s, o + 32)[:3], _v4(pf, s, o + 48)[:3], r + cr)
        if c == 'hkpCapsuleShape':
            r, = pf.at(s, o + 16, 'f')
            return _tube(_v4(pf, s, o + 32)[:3], _v4(pf, s, o + 48)[:3], r)
        if c == 'hkpConvexVerticesShape':
            return self.hull(s, o)
        self.unknown.add(c)
        return []

    def mesh(self, s, o):
        pf = self.pf
        out = []
        subs = []
        p, n = self.array(s, o + 184)
        for i in range(n if p else 0):
            subs.append((p[0], p[1] + 112 * i))
        emb, = pf.at(s, o + 32 + 20, 'i')
        if not subs and emb > 0:
            subs.append((s, o + 32))
        storage = []
        sp_, sn = self.array(s, o + 240) if self.kind.get((s, o)) == 'hkpStorageExtendedMeshShape' else (None, 0)
        for i in range(sn if sp_ else 0):
            storage.append(pf.ptr(sp_[0], sp_[1] + 4 * i))
        for si, (ss, so) in enumerate(subs):
            ntri, = pf.at(ss, so + 20, 'i')
            vb = pf.ptr(ss, so + 24)
            nv, = pf.at(ss, so + 28, 'i')
            ib = pf.ptr(ss, so + 32)
            vstride, = pf.at(ss, so + 36, 'H')
            istride, = pf.at(ss, so + 44, 'H')
            stype, flip = pf.at(ss, so + 46, 'bb')
            tr = _v4(pf, ss, so + 64)
            q = _v4(pf, ss, so + 80)
            sc = _v4(pf, ss, so + 96)
            qs = (tr[:3], q, sc[:3])
            identity = tr[:3] == (0.0, 0.0, 0.0) and q == (0.0, 0.0, 0.0, 1.0) and sc[:3] == (1.0, 1.0, 1.0)
            if (not vb or not ib) and si < len(storage) and storage[si]:
                # serialized storage: vertices hkVector4[], indices8/16/32[]
                ms_, mo_ = storage[si]
                vb, nv_ = self.array(ms_, mo_ + 8)
                vstride = 16
                nv = nv_ if vb else 0
                sub_stride = istride
                for off_, st_, sz_ in ((44, 3, 4), (32, 2, 2), (20, 1, 1)):
                    ip_, in_ = self.array(ms_, mo_ + off_)
                    if ip_ and in_:
                        ib, stype = ip_, st_
                        # the subpart's own stride (often 4 indices per triangle)
                        istride = sub_stride if sub_stride >= 3 * sz_ else 3 * sz_
                        ntri = min(ntri, (in_ * sz_) // istride) if ntri > 0 else (in_ * sz_) // istride
                        break
                else:
                    ib = None
            if not vb or not ib:
                continue
            fmt = {1: 'B', 2: 'H', 3: 'I'}.get(stype)
            if not fmt:
                self.unknown.add('striding %d' % stype)
                continue
            size = struct.calcsize(fmt)
            verts = [pf.at(vb[0], vb[1] + vstride * i, '3f') for i in range(nv)]
            if not identity:
                verts = [_qs_apply(qs, v) for v in verts]
            for t in range(ntri):
                a, b, c = pf.at(ib[0], ib[1] + istride * t, '3' + fmt)
                if flip and t & 1:
                    b, c = c, b
                if a < nv and b < nv and c < nv and len({a, b, c}) == 3:
                    # F.E.A.R. 3 winds mesh collision the other way round from F.E.A.R. Online (its
                    # solid props came out inside out, its room shells outside in): reversed here, so
                    # the BSP's back (solid) side is inside props and outside rooms
                    out.append((verts[a], verts[c], verts[b]))
            _ = size
        return out

    def hull(self, s, o):
        pf = self.pf
        p, n = self.array(s, o + 64)
        nv, = pf.at(s, o + 76, 'i')
        verts = []
        for i in range(n if p else 0):
            xs = pf.at(p[0], p[1] + 48 * i, '4f')
            ys = pf.at(p[0], p[1] + 48 * i + 16, '4f')
            zs = pf.at(p[0], p[1] + 48 * i + 32, '4f')
            for k in range(4):
                if len(verts) < nv:
                    verts.append((xs[k], ys[k], zs[k]))
        conn = pf.ptr(s, o + 100)
        if conn:
            ip, ni = self.array(conn[0], conn[1] + 8)
            fp, nf = self.array(conn[0], conn[1] + 20)
            idx = [pf.at(ip[0], ip[1] + 2 * i, 'H')[0] for i in range(ni)] if ip else []
            sizes = [pf.at(fp[0], fp[1] + i, 'B')[0] for i in range(nf)] if fp else []
            out, k = [], 0
            for sz in sizes:
                face = [verts[i] for i in idx[k:k + sz] if i < len(verts)]
                k += sz
                for i in range(1, len(face) - 1):
                    out.append((face[0], face[i], face[i + 1]))
            if out:
                return out
        pp, npl = self.array(s, o + 88)
        planes = [pf.at(pp[0], pp[1] + 16 * i, '4f') for i in range(npl)] if pp else []
        return _hull_from_planes(verts, planes)


def triangles(data):
    e = Extractor(data)
    return e.triangles(), e.unknown
