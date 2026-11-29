# Baked light volumes for converted levels: F.E.A.R. Online lights static
# world geometry mostly from LightStaticVolume objects (stock Kill House is
# nearly black without them). Each volume is a box (object position = centre,
# DIMS = half size, cm) with six R5G6B5 volume textures next to the world:
#   <world>.<object name lower>{px,nx,py,ny,pz,nz}.tex
# one per world direction: the light a surface facing that way receives (an
# ambient cube), 0..1 times the volume's scale (attribute 0xd134d137, stock
# 0.5..1.2). The .slvd / .slvs files beside stock volumes are editor data:
# the game draws the same without them.
# Texel (column i, row j, slice k) of a w x h x d volume sits at
#   x = min x + (i + .5) * size x / w,  z = min z + (j + .5) * size z / h,
#   y = max y - (k + .5) * size y / d   (slice 0 at the top)
# (fitted against stock Kill House: shadowed cells under roofs, lit above).
#
# The bake raytraces the level's own render geometry: sun (with shadows), sky
# (hemisphere visibility), one diffuse bounce, and the level's point and spot
# lights (with shadows). Cells inside solid geometry are filled from their
# neighbours so walls do not pick up black.
import math
import struct

import numba as nb
import numpy as np

FACES = ('px', 'nx', 'py', 'ny', 'pz', 'nz')
FACE_N = np.array([(1, 0, 0), (-1, 0, 0), (0, 1, 0), (0, -1, 0), (0, 0, 1), (0, 0, -1)], np.float32)
SCALE_KEY = 0xd134d137  # LightStaticVolume intensity scale (name unknown)


@nb.njit(cache=True)
def _build(cent, tmin, tmax, leaf):
    n = cent.shape[0]
    order = np.arange(n).astype(np.int32)
    cap = 2 * n + 1
    nmin = np.empty((cap, 3), np.float32)
    nmax = np.empty((cap, 3), np.float32)
    left = np.full(cap, -1, np.int32)
    start = np.zeros(cap, np.int32)
    count = np.zeros(cap, np.int32)
    stack = np.empty((256, 3), np.int32)
    stack[0, 0], stack[0, 1], stack[0, 2] = 0, 0, n
    sp, nn = 1, 1
    keys = np.empty(n, np.float32)
    while sp > 0:
        sp -= 1
        node, s, e = stack[sp, 0], stack[sp, 1], stack[sp, 2]
        lo = tmin[order[s]].copy()
        hi = tmax[order[s]].copy()
        clo = cent[order[s]].copy()
        chi = clo.copy()
        for i in range(s + 1, e):
            t = order[i]
            for k in range(3):
                lo[k] = min(lo[k], tmin[t, k])
                hi[k] = max(hi[k], tmax[t, k])
                clo[k] = min(clo[k], cent[t, k])
                chi[k] = max(chi[k], cent[t, k])
        nmin[node] = lo
        nmax[node] = hi
        ext = chi - clo
        ax = 0
        if ext[1] > ext[ax]:
            ax = 1
        if ext[2] > ext[ax]:
            ax = 2
        if e - s <= leaf or ext[ax] <= 0.0:
            start[node] = s
            count[node] = e - s
            continue
        m = e - s
        for i in range(m):
            keys[i] = cent[order[s + i], ax]
        idx = np.argsort(keys[:m])
        sub = order[s:e].copy()
        for i in range(m):
            order[s + i] = sub[idx[i]]
        mid = s + m // 2
        left[node] = nn
        stack[sp, 0], stack[sp, 1], stack[sp, 2] = nn, s, mid
        stack[sp + 1, 0], stack[sp + 1, 1], stack[sp + 1, 2] = nn + 1, mid, e
        sp += 2
        nn += 2
    return nmin[:nn], nmax[:nn], left[:nn], start[:nn], count[:nn], order


@nb.njit(cache=True, fastmath=True)
def _trace(ox, oy, oz, dx, dy, dz, tlim, any_hit, nmin, nmax, left, start, count, order, v0, e1, e2, stack):
    ix = 1.0 / dx if dx != 0.0 else 1e30
    iy = 1.0 / dy if dy != 0.0 else 1e30
    iz = 1.0 / dz if dz != 0.0 else 1e30
    best = tlim
    hit = -1
    stack[0] = 0
    sp = 1
    while sp > 0:
        sp -= 1
        node = stack[sp]
        t1 = (nmin[node, 0] - ox) * ix
        t2 = (nmax[node, 0] - ox) * ix
        tn, tf = min(t1, t2), max(t1, t2)
        t1 = (nmin[node, 1] - oy) * iy
        t2 = (nmax[node, 1] - oy) * iy
        tn, tf = max(tn, min(t1, t2)), min(tf, max(t1, t2))
        t1 = (nmin[node, 2] - oz) * iz
        t2 = (nmax[node, 2] - oz) * iz
        tn, tf = max(tn, min(t1, t2)), min(tf, max(t1, t2))
        if tf < max(tn, 0.0) or tn > best:
            continue
        if left[node] < 0:
            for q in range(start[node], start[node] + count[node]):
                t = order[q]
                px = dy * e2[t, 2] - dz * e2[t, 1]
                py = dz * e2[t, 0] - dx * e2[t, 2]
                pz = dx * e2[t, 1] - dy * e2[t, 0]
                det = e1[t, 0] * px + e1[t, 1] * py + e1[t, 2] * pz
                if abs(det) < 1e-12:
                    continue
                inv = 1.0 / det
                sx, sy, sz = ox - v0[t, 0], oy - v0[t, 1], oz - v0[t, 2]
                u = (sx * px + sy * py + sz * pz) * inv
                if u < 0.0 or u > 1.0:
                    continue
                qx = sy * e1[t, 2] - sz * e1[t, 1]
                qy = sz * e1[t, 0] - sx * e1[t, 2]
                qz = sx * e1[t, 1] - sy * e1[t, 0]
                v = (dx * qx + dy * qy + dz * qz) * inv
                if v < 0.0 or u + v > 1.0:
                    continue
                tt = (e2[t, 0] * qx + e2[t, 1] * qy + e2[t, 2] * qz) * inv
                if tt > 0.5 and tt < best:
                    best = tt
                    hit = t
                    if any_hit:
                        return best, hit
        else:
            stack[sp] = left[node]
            stack[sp + 1] = left[node] + 1
            sp += 2
    return best, hit


@nb.njit(parallel=True, cache=True, fastmath=True)
def _bake(cells, dirs, sun_dir, sun_col, sky_col, ground_col, albedo, lights, maxdist,
          nmin, nmax, left, start, count, order, v0, e1, e2, tn, face_n, out, inside, prev, plo, psize):
    R = dirs.shape[0]
    for c in nb.prange(cells.shape[0]):
        stack = np.empty(128, np.int32)
        px, py, pz = cells[c, 0], cells[c, 1], cells[c, 2]
        acc = np.zeros((6, 3))
        back = 0
        for k in range(R):
            dx, dy, dz = dirs[k, 0], dirs[k, 1], dirs[k, 2]
            t, tri = _trace(px, py, pz, dx, dy, dz, maxdist, False, nmin, nmax, left, start, count, order, v0, e1, e2, stack)
            Lr = Lg = Lb = 0.0
            if tri < 0:
                if dy > 0.0:
                    f = 0.75 + 0.5 * dy
                    Lr, Lg, Lb = sky_col[0] * f, sky_col[1] * f, sky_col[2] * f
                else:
                    Lr, Lg, Lb = ground_col[0], ground_col[1], ground_col[2]
            else:
                nx, ny, nz = tn[tri, 0], tn[tri, 1], tn[tri, 2]
                if nx * dx + ny * dy + nz * dz > 0.0:
                    back += 1
                    nx, ny, nz = -nx, -ny, -nz
                hx, hy, hz = px + dx * t + nx * 2.0, py + dy * t + ny * 2.0, pz + dz * t + nz * 2.0
                if prev.shape[0] > 1:  # later passes: the light at the hit point from the previous pass
                    pd, ph, pw = prev.shape[0], prev.shape[1], prev.shape[2]
                    ii = min(max(int((hx - plo[0]) / psize[0] * pw), 0), pw - 1)
                    jj = min(max(int((hz - plo[2]) / psize[2] * ph), 0), ph - 1)
                    kk = min(max(int((plo[1] + psize[1] - hy) / psize[1] * pd), 0), pd - 1)
                    fx = 0 if nx > 0.0 else 1
                    fy = 2 if ny > 0.0 else 3
                    fz = 4 if nz > 0.0 else 5
                    Lr = albedo * (nx * nx * prev[kk, jj, ii, fx, 0] + ny * ny * prev[kk, jj, ii, fy, 0] + nz * nz * prev[kk, jj, ii, fz, 0])
                    Lg = albedo * (nx * nx * prev[kk, jj, ii, fx, 1] + ny * ny * prev[kk, jj, ii, fy, 1] + nz * nz * prev[kk, jj, ii, fz, 1])
                    Lb = albedo * (nx * nx * prev[kk, jj, ii, fx, 2] + ny * ny * prev[kk, jj, ii, fy, 2] + nz * nz * prev[kk, jj, ii, fz, 2])
                    for f in range(6):
                        w = face_n[f, 0] * dx + face_n[f, 1] * dy + face_n[f, 2] * dz
                        if w > 0.0:
                            acc[f, 0] += Lr * w
                            acc[f, 1] += Lg * w
                            acc[f, 2] += Lb * w
                    continue
                er = sky_col[0] * (0.35 + 0.25 * ny)
                eg = sky_col[1] * (0.35 + 0.25 * ny)
                eb = sky_col[2] * (0.35 + 0.25 * ny)
                ndl = nx * sun_dir[0] + ny * sun_dir[1] + nz * sun_dir[2]
                if ndl > 0.0:
                    _, occ = _trace(hx, hy, hz, sun_dir[0], sun_dir[1], sun_dir[2], 1e9, True,
                                    nmin, nmax, left, start, count, order, v0, e1, e2, stack)
                    if occ < 0:
                        er += sun_col[0] * ndl
                        eg += sun_col[1] * ndl
                        eb += sun_col[2] * ndl
                Lr, Lg, Lb = er * albedo, eg * albedo, eb * albedo
            for f in range(6):
                w = face_n[f, 0] * dx + face_n[f, 1] * dy + face_n[f, 2] * dz
                if w > 0.0:
                    acc[f, 0] += Lr * w
                    acc[f, 1] += Lg * w
                    acc[f, 2] += Lb * w
        for f in range(6):
            for ch in range(3):
                acc[f, ch] *= 4.0 / R
        inside[c] = back * 4 > R
        # sun
        _, occ = _trace(px, py, pz, sun_dir[0], sun_dir[1], sun_dir[2], 1e9, True,
                        nmin, nmax, left, start, count, order, v0, e1, e2, stack)
        if occ < 0:
            for f in range(6):
                w = face_n[f, 0] * sun_dir[0] + face_n[f, 1] * sun_dir[1] + face_n[f, 2] * sun_dir[2]
                if w > 0.0:
                    for ch in range(3):
                        acc[f, ch] += sun_col[ch] * w
        # point / spot lights: pos 3, colour 3, radius, spot direction 3, cos outer, cos inner
        for li in range(lights.shape[0]):
            lx, ly, lz = lights[li, 0] - px, lights[li, 1] - py, lights[li, 2] - pz
            dist = math.sqrt(lx * lx + ly * ly + lz * lz)
            r = lights[li, 6]
            if dist >= r or dist < 1e-3:
                continue
            lx, ly, lz = lx / dist, ly / dist, lz / dist
            a = 1.0 - (dist / r) * (dist / r)
            a = a * a
            if lights[li, 10] > -1.5:  # spot
                cs = -(lx * lights[li, 7] + ly * lights[li, 8] + lz * lights[li, 9])
                co, ci = lights[li, 10], lights[li, 11]
                if cs <= co:
                    continue
                if cs < ci:
                    s = (cs - co) / (ci - co)
                    a *= s * s * (3.0 - 2.0 * s)
            _, occ = _trace(px, py, pz, lx, ly, lz, dist - 5.0, True,
                            nmin, nmax, left, start, count, order, v0, e1, e2, stack)
            if occ >= 0:
                continue
            for f in range(6):
                w = face_n[f, 0] * lx + face_n[f, 1] * ly + face_n[f, 2] * lz
                if w > 0.0:
                    for ch in range(3):
                        acc[f, ch] += lights[li, 3 + ch] * a * w
        out[c] = acc


def sphere_dirs(n):
    """n roughly uniform unit directions (Fibonacci sphere)."""
    i = np.arange(n) + 0.5
    phi = np.arccos(1 - 2 * i / n)
    th = math.pi * (1 + 5 ** 0.5) * i
    return np.stack([np.cos(th) * np.sin(phi), np.cos(phi), np.sin(th) * np.sin(phi)], 1).astype(np.float64)


def pot_dims(size, cell, cap):
    """Power-of-two texel counts per axis for about `cell` cm per texel, at most cap."""
    out = []
    for s, c in zip(size, cap):
        n = 4
        while n < c and s / n > cell:
            n *= 2
        out.append(n)
    return out


def fill_inside(vol, inside, passes=6):
    """vol (d, h, w, 6, 3), inside (d, h, w): replace inside cells by the mean of valid neighbours."""
    valid = ~inside
    for _ in range(passes):
        if valid.all():
            break
        tot = np.zeros_like(vol)
        cnt = np.zeros(valid.shape, np.float64)
        for ax in range(3):
            for sh in (1, -1):
                v = np.roll(valid, sh, ax)
                x = np.roll(vol, sh, ax)
                # no wrap-around
                sl = [slice(None)] * 3
                sl[ax] = 0 if sh == 1 else -1
                v[tuple(sl)] = False
                tot += x * v[..., None, None]
                cnt += v
        grow = ~valid & (cnt > 0)
        vol[grow] = tot[grow] / cnt[grow][:, None, None]
        valid = valid | grow
    return vol, valid


def encode(face, scale):
    """face (d, h, w, 3) light -> R5G6B5 volume texture (.tex: TEXR + DDS)."""
    d, h, w, _ = face.shape
    v = np.clip(face / scale, 0.0, 1.0)
    r = np.round(v[..., 0] * 31).astype(np.uint16)
    g = np.round(v[..., 1] * 63).astype(np.uint16)
    b = np.round(v[..., 2] * 31).astype(np.uint16)
    pix = (r << 11) | (g << 5) | b
    hdr = struct.pack('<4sI', b'DDS ', 124) + struct.pack('<6I', 0x80100F, h, w, w * 2, d, 0) + b'\0' * 44
    hdr += struct.pack('<8I', 32, 0x40, 0, 16, 0xF800, 0x07E0, 0x001F, 0)
    hdr += struct.pack('<5I', 0x1008, 0x200000, 0, 0, 0)
    assert len(hdr) == 128
    return b'TEXR' + struct.pack('<2I', 1, 0) + hdr + pix.astype('<u2').tobytes()


def bake(tris_cm, box_lo, box_hi, dims, sun_dir, sun_col, sky_col, ground_col, lights, albedo=0.35, rays=64,
         floor=0.04, maxdist=20000.0, passes=2, log=print):
    """tris_cm (N, 3, 3) occluders; box in cm; dims (w, h, d); sun_dir points at the sun.
    lights: [(pos cm, rgb, radius cm, spot dir or None, outer half angle rad)].
    Returns {face: (d, h, w, 3) float}."""
    import time
    t0 = time.time()
    T = np.asarray(tris_cm, np.float32)
    v0 = T[:, 0].copy()
    e1 = (T[:, 1] - T[:, 0]).astype(np.float32)
    e2 = (T[:, 2] - T[:, 0]).astype(np.float32)
    n = np.cross(e1.astype(np.float64), e2.astype(np.float64))
    ln = np.linalg.norm(n, axis=1)
    keep = ln > 1e-6
    v0, e1, e2, n, ln = v0[keep], e1[keep], e2[keep], n[keep], ln[keep]
    tn = (n / ln[:, None]).astype(np.float64)
    tmin = np.minimum(np.minimum(v0, v0 + e1), v0 + e2)
    tmax = np.maximum(np.maximum(v0, v0 + e1), v0 + e2)
    cent = (tmin + tmax) * 0.5
    nmin, nmax, left, start, count, order = _build(cent, tmin, tmax, 4)
    log('lsv: %d occluder triangles, %d BVH nodes (%.1f s)' % (len(v0), len(nmin), time.time() - t0))
    w, h, d = dims
    lo = np.asarray(box_lo, np.float64)
    hi = np.asarray(box_hi, np.float64)
    size = hi - lo
    i = (np.arange(w) + 0.5) / w * size[0] + lo[0]
    j = (np.arange(h) + 0.5) / h * size[2] + lo[2]
    k = hi[1] - (np.arange(d) + 0.5) / d * size[1]
    K, J, I = np.meshgrid(k, j, i, indexing='ij')
    cells = np.stack([I.ravel(), K.ravel(), J.ravel()], 1).astype(np.float64)
    L = np.full((max(len(lights), 1), 12), 0.0)
    L[:, 10] = -2.0
    for q, (pos, col, radius, sdir, half) in enumerate(lights):
        L[q, 0:3] = pos
        L[q, 3:6] = col
        L[q, 6] = radius
        if sdir is not None:
            L[q, 7:10] = sdir
            L[q, 10] = math.cos(half)
            L[q, 11] = math.cos(half * 0.7)
    if not lights:
        L[0, 6] = 0.0
    sd = np.asarray(sun_dir, np.float64)
    sd = sd / np.linalg.norm(sd)
    # cells with a walkable floor between them and the cell above: they take the light of the cell above
    # (see under_floor)
    under = np.zeros(len(cells), np.bool_)
    _under_floor(cells, float(size[1] / d), nmin, nmax, left, start, count, order, v0, e1, e2, tn, under)
    under = under.reshape(d, h, w)
    log('lsv: %d cells just under a floor take the light above it' % int(under.sum()))
    prev = np.zeros((1, 1, 1, 6, 3), np.float32)
    for p in range(passes):
        out = np.zeros((len(cells), 6, 3))
        inside = np.zeros(len(cells), np.bool_)
        _bake(cells, sphere_dirs(rays), sd, np.asarray(sun_col, np.float64), np.asarray(sky_col, np.float64),
              np.asarray(ground_col, np.float64), float(albedo), L, float(maxdist),
              nmin, nmax, left, start, count, order, v0, e1, e2, tn, FACE_N.astype(np.float64), out, inside,
              prev, lo, size)
        log('lsv pass %d: %d cells x %d rays, %.1f%% inside geometry (%.1f s)' % (p + 1, len(cells), rays, inside.mean() * 100, time.time() - t0))
        vol = out.reshape(d, h, w, 6, 3).astype(np.float32)
        vol, valid = fill_inside(vol, inside.reshape(d, h, w))
        for z in range(1, d):  # top to bottom (slice 0 is the top), so stacked ones chain
            m = under[z]
            vol[z][m] = vol[z - 1][m]
        prev = vol
    vol = np.maximum(vol, floor)
    return {f: vol[:, :, :, q, :] for q, f in enumerate(FACES)}


@nb.njit(parallel=True, cache=True)
def _under_floor(cells, cell_h, nmin, nmax, left, start, count, order, v0, e1, e2, tn, out):
    """Marks cells with an upward-facing surface less than one cell height above their centre. On a
    floor the volume is sampled between the cell above and the one below; the one below is inside the
    floor or in the room under it, and its light differed a lot: the engine's position for the sample
    wavers at low view angles, and lit floors showed stripes and sharp wedges (Lockdown). Giving such a
    cell the light of the cell above makes the floor's light the same either side."""
    for q in nb.prange(cells.shape[0]):
        stack = np.empty(128, np.int32)
        t, hit = _trace(cells[q, 0], cells[q, 1], cells[q, 2], 0.0, 1.0, 0.0, cell_h, False,
                        nmin, nmax, left, start, count, order, v0, e1, e2, stack)
        if hit >= 0 and tn[hit, 1] > 0.7:
            out[q] = True


@nb.njit(parallel=True, cache=True)
def _rays(orig, dirs, tlim, nmin, nmax, left, start, count, order, v0, e1, e2):
    out = np.zeros(orig.shape[0], np.bool_)
    for q in nb.prange(orig.shape[0]):
        stack = np.empty(128, np.int32)
        _, hit = _trace(orig[q, 0], orig[q, 1], orig[q, 2], dirs[q, 0], dirs[q, 1], dirs[q, 2], tlim[q], True,
                        nmin, nmax, left, start, count, order, v0, e1, e2, stack)
        out[q] = hit >= 0
    return out


class Tracer:
    """Any-hit ray queries against a triangle soup (N, 3, 3)."""

    def __init__(self, tris):
        T = np.asarray(tris, np.float32).reshape(-1, 3, 3)
        self.v0 = T[:, 0].copy()
        self.e1 = (T[:, 1] - T[:, 0]).astype(np.float32)
        self.e2 = (T[:, 2] - T[:, 0]).astype(np.float32)
        tmin = np.minimum(np.minimum(self.v0, self.v0 + self.e1), self.v0 + self.e2)
        tmax = np.maximum(np.maximum(self.v0, self.v0 + self.e1), self.v0 + self.e2)
        self.bvh = _build((tmin + tmax) * 0.5, tmin, tmax, 4)

    def hits(self, orig, dirs, tlim):
        orig = np.asarray(orig, np.float64)
        n = len(orig)
        return _rays(orig, np.asarray(dirs, np.float64).reshape(n, 3), np.broadcast_to(np.asarray(tlim, np.float64), (n,)).copy(),
                     *self.bvh, self.v0, self.e1, self.e2)
