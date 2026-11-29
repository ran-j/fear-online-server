# F.E.A.R. 3 level -> F.E.A.R. Online world files (server side so far):
#   <name>.wld      physics world: BSP + Havok collision (wldwrite.py)
#   <name>.wldsrvr  server object list
#   <name>.gamedb   server object properties
# Collision comes from the levels' .HKX files; start points from the F.E.A.R.
# 3 player spawn objects (templates named PlayerSpawnLocation*).
# Units: F.E.A.R. 3 metres -> F.E.A.R. Online centimetres (collision stays in
# metres). Both are Y up; the axes are kept as they are.
#
# usage: convert_level.py <cache folder> <out folder> <name> <world path> [world path ...]
import collections
import math
import os
import struct
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import assets  # noqa: E402
import f3mat  # noqa: E402
import gadb_write  # noqa: E402
import lsvbake  # noqa: E402
import ltar  # noqa: E402
import navgen  # noqa: E402
import navmesh  # noqa: E402
import render  # noqa: E402
import settle  # noqa: E402
import world  # noqa: E402
import wldwrite  # noqa: E402

F3 = r'C:/Program Files (x86)/Steam/steamapps/common/F.E.A.R. 3'
FEAR_ONLINE = r'C:/Program Files (x86)/Steam/steamapps/common/FEAR Online/FEAR_Online'


MATERIALS = {
    'concrete': r'materials\-concrete\clean\002.mat',
    'metal': r'materials\-metal\trim\metal_clean_01.mat',
    'wall': r'materials\-concrete\paint\drywall_painted_02_light_beige.mat',
    'floor': r'materials\-tile\floor_tile\linoleum_001.mat',
    'trim': r'materials\-concrete\trim\trim_plastic_01.mat',
    'glass': r'materials\_global\glass\001.mat',
}
METAL = ('metal', 'container', 'crate', 'airplane', 'plane', 'truck', 'trolley', 'ladder', 'crane', 'fence', 'railing',
         'jetway', 'pipe', 'vent', 'barrel', 'car', 'vehicle', 'door', 'light', 'pole', 'sign', 'gate', 'stair', 'rail',
         'generator', 'helipad', 'boiler', 'tank')
TRIM = ('glass', 'window', 'plastic', 'cone', 'chair', 'table', 'cabinet', 'shelf', 'refrigerator', 'stove')


def stock_material(material, model):
    name = ((material or '') + ' ' + (model or '')).lower()
    if any(k in name for k in TRIM):
        return MATERIALS['trim']
    if any(k in name for k in METAL):
        return MATERIALS['metal']
    if 'interior' in name or 'wall' in name:
        return MATERIALS['wall']
    return MATERIALS['concrete']


# lighting (colours are ARGB)
AMBIENT = 0xFF48505C
CHAR_AMBIENT = 0xFF505050
SUN_COLOR = 0xFFD8DEEA
SUN_INTENSITY = 1.0
SUN_PITCH = 1.0  # radians below the horizon
SUN_YAW = 0.6
SKY_MODEL = 'assets/common/skies/sky_stormy_a/sky_stormy_a.dsmodel'
SKY_TEXTURE = 'assets/common/skies/sky_stormy_a/sky_stormy_a_dif.tif'
SKY_SCALE = 500.0  # model metres -> cm, x5: about 1 km across (a 1.5 km dome rendered black: likely past the draw distance)
FLAT_WHITE = f3mat.BS.join(('materials', '_global', 'solids', 'flat_white.tex'))

# baked light volume (lsvbake.py; env LSV=0: the old flat ambient + dynamic lights)
LSV = os.environ.get('LSV', '1') != '0'
LSV_NAME = 'LSV01'
LSV_SCALE = 1.5          # texel 1.0 = this much light
LSV_CELL = float(os.environ.get('LSV_CELL', '100'))  # cm per texel, about (env: Lockdown uses 60: thin walls between sun and dark rooms)
LSV_FLOOR = float(os.environ.get('LSV_FLOOR', '0.04'))  # least light in any cell (env)
LSV_CAP = (256, 256, 64)  # texels on x, z, y at most (stock Kill House's largest)
LSV_MARGIN = (3000.0, 1500.0, 2500.0)  # cm around the start points: sideways, below, above
LSV_AMBIENT, LSV_CHAR_AMBIENT = 0xFF0A0A0A, 0xFF141414  # stock Kill House
LSV_SUN = float(os.environ.get('LSV_SUN', '1.0'))
def _env_rgb(key, default):
    v = os.environ.get(key)
    return tuple(float(x) for x in v.split(',')) if v else default


LSV_SKY = _env_rgb('LSV_SKY', (0.42, 0.45, 0.50))        # sky light (per map: env LSV_SKY="r,g,b")
LSV_GROUND = _env_rgb('LSV_GROUND', (0.10, 0.10, 0.11))  # below the horizon where rays escape
LSV_ALBEDO = float(os.environ.get('LSV_ALBEDO', '0.4'))  # bounce
LSV_LIGHT_GAIN = float(os.environ.get('LSV_LIGHT_GAIN', '1.0'))
FIXTURES = [('light_cage', 600.0, 0.7), ('walllight', 500.0, 0.6), ('fluorescent_hanging', 800.0, 1.0),
            ('flourescent_case', 800.0, 1.0), ('fluorescent_case', 800.0, 1.0), ('light_outdoor', 900.0, 0.9),
            ('light_flood', 1600.0, 1.3)]  # (model name part, radius cm, intensity)
FIXTURE_COLOR = (1.0, 0.93, 0.80)
DEFAULT_SUN = ((0.55, 0.80, 0.25), (0.85, 0.85, 0.82))  # (towards the sun, colour) when a level has none


def argb(rgb):
    c = [max(0, min(255, int(round(v * 255)))) for v in rgb]
    return 0xFF000000 | (c[0] << 16) | (c[1] << 8) | c[2]


NAV_MARGIN = 1500.0  # cm around the start points
NAV_OBJECT = 'AINavMesh00'


def is_spawn(parent):
    return 'playerspawnlocation' in (parent or '').lower().replace(f3mat.BS, '/').rsplit('/', 1)[-1]


def is_ladder(model):
    """A climbable wall ladder (F.E.A.R. 3 'Ladder_*' models; not the mobile stair trucks)."""
    return (model or '').lower().replace(f3mat.BS, '/').rsplit('/', 1)[-1].startswith('ladder_')


LADDER_DEPTH = 40.0  # cm: least half size of a ladder volume across the ladder, so a player in front is inside it


def yaw_of(rot):
    # row vectors: the object's local +Z axis in world space is row 2
    return math.atan2(rot[6], rot[8])


SPAWN_LIFT = 0.25  # m above the floor under a start point (some F.E.A.R. 3 spawns sit a few cm inside it)
SURFACE_INVISIBLE = 202  # Surfaces/Surfaces 'Invisible'
FILL_WALL_HEIGHT = 120.0  # cm: wall-facing hole fill only this close above a floor
CAP_MIN_OBJECT = 3.0  # m: objects smaller than this (barrels, crates, carts) give no floor caps
CAP_CLEAR = 6.0  # cm: extra depth for a cap that would lie on a drawn floor
CAP_SUPPORT = 40.0  # cm: how far out a floor cap looks for collision around it (see fill_holes)
CAP_EDGE = 60.0  # cm: collision triangles are split to this before deciding where a floor cap goes
# cm: longest edge of a fill or cap triangle as drawn. Every light is a separate pass drawn over the
# first with an equal-depth test, and over triangles many metres across the passes' depths differed in
# rows: lit floor showed horizontal stripes (Lockdown, a 42 m2 two-triangle floor). Stock maps' floors
# are made of small triangles.
DRAW_EDGE = 200.0
FILL_MIN_EDGE = 60.0  # cm: edge pieces are not split further (8 cm gave 170k pieces): kept whole, sunk
FILL_DEEP = 4.0  # cm: how far such edge pieces are sunk (under the real surface, clear of it in depth)
# material for fills and caps (env FILL_MAT, a material path of the converted map, e.g. Lockdown's own
# floor_cement_b): the stock concrete (002.mat: specular shader + a finely tiled detail normal map)
# shimmered in line patterns wherever strong light fell on it at a low angle
FILL_MAT = os.environ.get('FILL_MAT')


def split_vertices(corners, edge):
    """A triangle of vertex tuples ((x, y, z), then any other float tuples) split into 4 until no edge
    is longer than edge; every attribute is interpolated."""
    def mid(a, b):
        return tuple(tuple((p + q) / 2.0 for p, q in zip(x, y)) for x, y in zip(a, b))

    def length(a, b):
        return sum((p - q) ** 2 for p, q in zip(a[0], b[0])) ** 0.5

    todo, out = [tuple(corners)], []
    while todo:
        a, b, c = todo.pop()
        if max(length(a, b), length(b, c), length(c, a)) <= edge:
            out.append([a, b, c])
            continue
        ab, bc, ca = mid(a, b), mid(b, c), mid(c, a)
        todo += [(a, ab, ca), (ab, b, bc), (ca, bc, c), (ab, bc, ca)]
    return out


def floor_under(tris, x, y, z, reach=0.6):
    """Highest collision surface at (x, z) no higher than y + reach (metres), or None."""
    best = None
    for a, b, c in tris:
        if max(a[0], b[0], c[0]) < x or min(a[0], b[0], c[0]) > x or max(a[2], b[2], c[2]) < z or min(a[2], b[2], c[2]) > z:
            continue
        d = (b[0] - a[0]) * (c[2] - a[2]) - (c[0] - a[0]) * (b[2] - a[2])
        if abs(d) < 1e-9:
            continue
        u = ((x - a[0]) * (c[2] - a[2]) - (c[0] - a[0]) * (z - a[2])) / d
        v = ((b[0] - a[0]) * (z - a[2]) - (x - a[0]) * (b[2] - a[2])) / d
        if u < 0 or v < 0 or u + v > 1:
            continue
        h = a[1] + u * (b[1] - a[1]) + v * (c[1] - a[1])
        if h <= y + reach and (best is None or h > best):
            best = h
    return best


def lt_string(s):
    raw = s.encode('ascii')
    return struct.pack('<H', len(raw)) + raw


def server_files(objects):
    """objects: (class, name, position cm, (pitch, yaw, roll), properties dict). Returns (wldsrvr, gamedb)."""
    records = [props for _, _, _, _, props in objects]
    db = gadb_write.object_db(records)
    out = [b'WLDS', struct.pack('<2I', 126, len(objects))]
    for i, (cls, name, pos, rot, _) in enumerate(objects):
        out += [lt_string(cls), lt_string(name), struct.pack('<I6f', i, pos[0], pos[1], pos[2], *rot)]
    return b''.join(out), db


def render_verts(w, extra, rot):
    """Render vertices (cm position, normal, uv, tangent) of a model part placed at w (world metres)."""
    uv = extra['uv0'] or [(0.0, 0.0)] * len(w)
    nrm = extra['normal']
    tan = extra['tangent_space0']
    vs = []
    for i, p in enumerate(w):
        nv = world.transform(nrm[i], (0, 0, 0), rot) if nrm else (0.0, 1.0, 0.0)
        tg = (world.transform(tan[i][:3], (0, 0, 0), rot) + (tan[i][3],)) if tan else (1.0, 0.0, 0.0, 1.0)
        vs.append(((p[0] * 100.0, p[1] * 100.0, p[2] * 100.0), nv, uv[i], tg))
    return vs


def two_sided(vs, ind):
    """A part plus its back faces: copies of its vertices with the normal turned round (tangent kept,
    bitangent sign flipped so the normal map still faces the viewer) and the triangles wound the other way."""
    n = len(vs)
    back = [(p, (-nv[0], -nv[1], -nv[2]), uv, (tg[0], tg[1], tg[2], -tg[3])) for p, nv, uv, tg in vs]
    rev = []
    for t in range(0, len(ind) - 2, 3):
        rev += [ind[t] + n, ind[t + 2] + n, ind[t + 1] + n]
    return vs + back, ind + rev


def overlapped(a, b, c, n, cen, area2, cand, batch=48):
    """Triangles (of the candidates) whose centre lies on a larger candidate kept before them, within 8 cm
    along its normal: largest first, kept ones go into a tracer between batches, and inside a batch
    each is also checked against the batch's larger kept ones directly."""
    import numpy as np
    idx = np.nonzero(cand)[0]
    idx = idx[np.argsort(-area2[idx])]
    out = np.zeros(len(cand), bool)
    kept = []
    tr = None

    def on(t, k):  # centre of t over triangle k, within 8 cm of its plane, facing the same way
        if float(np.dot(n[t], n[k])) < 0.9:
            return False
        d = float(np.dot(cen[t] - a[k], n[k]))
        if abs(d) > 8.0:
            return False
        p = cen[t] - n[k] * d
        v0, v1, v2 = b[k] - a[k], c[k] - a[k], p - a[k]
        d00, d01, d11 = np.dot(v0, v0), np.dot(v0, v1), np.dot(v1, v1)
        d20, d21 = np.dot(v2, v0), np.dot(v2, v1)
        den = d00 * d11 - d01 * d01
        if den <= 1e-9:
            return False
        v = (d11 * d20 - d01 * d21) / den
        w = (d00 * d21 - d01 * d20) / den
        return v >= -1e-3 and w >= -1e-3 and v + w <= 1.001

    for s in range(0, len(idx), batch):
        chunk = idx[s:s + batch]
        if tr is not None:
            hit = tr.hits(cen[chunk] + n[chunk] * 8.0, -n[chunk], 16.0)
        else:
            hit = np.zeros(len(chunk), bool)
        mine = []
        for j, t in enumerate(chunk):
            if hit[j] or any(on(t, k) for k in mine):
                out[t] = True
            else:
                mine.append(t)
        kept += [(a[t], b[t], c[t]) for t in mine]
        if kept:
            tr = lsvbake.Tracer(kept)
    return out


def fill_holes(groups, held, coll_m):
    """Some F.E.A.R. 3 floors are only a blended layer (a tinted detail texture, e.g. Stains_A over the
    Lockdown cell block floor): left out, they leave holes onto the sky dome. Upward-facing triangles of
    skipped blended parts with no drawn surface right behind them and the collision floor under them are
    drawn with a stock material instead."""
    import numpy as np
    if not held:
        return
    kept = [(vs[ind[t]][0], vs[ind[t + 1]][0], vs[ind[t + 2]][0]) for parts in groups.values() for vs, ind in parts
            for t in range(0, len(ind) - 2, 3)]
    drawn = lsvbake.Tracer(kept)
    floor = lsvbake.Tracer([[[c * 100.0 for c in p] for p in t] for t in coll_m])
    added = parts_added = 0
    filled = []  # triangles drawn by this step: blended layers stacked on one floor fill it once
    filled_tr = None
    # largest parts (by area, not triangle count: a whole floor can be one 2-triangle quad) first, so
    # the base layer is the one kept and the stain pieces over it are left out
    def part_area(h):
        P = np.array([v[0] for v in h[2]], np.float64)
        I = np.array(h[3], np.int64).reshape(-1, 3)
        return float(np.linalg.norm(np.cross(P[I[:, 1]] - P[I[:, 0]], P[I[:, 2]] - P[I[:, 0]]), axis=1).sum())
    held = sorted(held, key=lambda h: -part_area(h))
    for material, model, vs, ind in held:
        P = np.array([v[0] for v in vs], np.float64)
        I = np.array(ind, np.int64).reshape(-1, 3)
        a, b, c = P[I[:, 0]], P[I[:, 1]], P[I[:, 2]]
        n = np.cross(b - a, c - a)
        ln = np.linalg.norm(n, axis=1)
        ok = ln > 1e-6
        n[ok] /= ln[ok, None]
        cen = (a + b + c) / 3
        if not ok.any():
            continue
        keep = ok.copy()
        # the same layer twice in one part (duplicated triangles): once
        seen = set()
        for t in np.nonzero(keep)[0]:
            key = tuple(np.round(cen[t] / 10.0).astype(int)) + tuple(np.round(n[t] * 10).astype(int))
            if key in seen:
                keep[t] = False
            seen.add(key)
        # one part can also hold several overlapping layers a few millimetres apart (a big floor quad and
        # stain pieces over it): drawn all, they z-fought in stripes (Lockdown cell blocks, 2026-11-27).
        # Largest triangles first; a triangle lying on one already kept (its centre within 8 cm of it
        # along the normal) is left out.
        keep &= ~overlapped(a, b, c, n, cen, ln, keep)
        if keep.sum() == 0:
            continue
        # Every kept triangle is split into pieces of at most CAP_EDGE and each piece tested on its own
        # (any orientation: floors, walls, stair sides): nothing drawn, and nothing filled before, within
        # 8 cm along the normal at its centre and corners, and a collision surface there. (Tested at the
        # centre only, a big layer triangle was drawn under real floor a few mm away over most of its area:
        # Lockdown's cell block floor striped.)
        pa, pb, pc, pn, pt = [], [], [], [], []
        for t in np.nonzero(keep)[0]:
            for q in split_vertices([(tuple(a[t]),), (tuple(b[t]),), (tuple(c[t]),)], CAP_EDGE):
                pa.append(q[0][0]); pb.append(q[1][0]); pc.append(q[2][0]); pn.append(n[t]); pt.append(t)
        if not pa:
            continue
        pa, pb, pc, pn = np.array(pa), np.array(pb), np.array(pc), np.array(pn)
        # floors face up (winding as the caps', normal up): a layer drawn the other way round put its fill
        # 1.5 cm above the real floor, with a downward normal
        down = pn[:, 1] < -0.7
        pn[down] = -pn[down]
        pb[down], pc[down] = pc[down].copy(), pb[down].copy()
        # wall-facing pieces only near the ground (stair sides, kerbs): a blended grime layer on the
        # prison yard's corrugated walls was filled with cement and hung there as a grey panel
        side = np.abs(pn[:, 1]) < 0.7
        if side.any():
            cen_s = (pa[side] + pb[side] + pc[side]) / 3
            low = floor.hits(cen_s, np.tile([0.0, -1.0, 0.0], (len(cen_s), 1)), FILL_WALL_HEIGHT)
            drop = np.zeros(len(pa), bool)
            drop[np.nonzero(side)[0][~np.asarray(low, bool)]] = True
            if drop.any():
                pa, pb, pc, pn = pa[~drop], pb[~drop], pc[~drop], pn[~drop]
                pt = [t for t, d in zip(pt, drop) if not d]
            if not len(pa):
                continue
        # Against real geometry, adaptively: a piece with nothing drawn within 8 cm along its normal at
        # its centre and corners is kept; one covered there everywhere is dropped; one covered in part (a
        # real floor's ragged edge) is split again, down to FILL_MIN_EDGE, and the smallest such pieces are
        # kept but sunk FILL_DEEP, under the real surface (dropping whole 60 cm pieces left holes along
        # every edge of real floor)
        A, Bv, Cv, N, Tt = pa, pb, pc, pn, np.array(pt)
        keep_p = []  # (a, b, c, n, t, deep)
        while len(A):
            cen_ = (A + Bv + Cv) / 3
            solid = floor.hits(cen_ + N * 15.0, -N, 35.0)
            cnt = np.zeros(len(A), int)
            for sp in (cen_, A * 0.85 + cen_ * 0.15, Bv * 0.85 + cen_ * 0.15, Cv * 0.85 + cen_ * 0.15):
                cnt += drawn.hits(sp + N * 8.0, -N, 16.0)
            edge = np.max(np.stack([np.linalg.norm(Bv - A, axis=1), np.linalg.norm(Cv - Bv, axis=1),
                                    np.linalg.norm(A - Cv, axis=1)], 1), 1)
            mixed = solid & (cnt > 0) & (cnt < 4)
            split = mixed & (edge > FILL_MIN_EDGE)
            for j in np.nonzero(solid & (cnt == 0))[0]:
                keep_p.append((A[j], Bv[j], Cv[j], N[j], Tt[j], False))
            for j in np.nonzero(mixed & ~split)[0]:
                keep_p.append((A[j], Bv[j], Cv[j], N[j], Tt[j], True))
            if not split.any():
                break
            S = np.nonzero(split)[0]
            a1, b1, c1 = A[S], Bv[S], Cv[S]
            ab, bc, ca = (a1 + b1) / 2, (b1 + c1) / 2, (c1 + a1) / 2
            A = np.concatenate([a1, ab, ca, ab])
            Bv = np.concatenate([ab, b1, bc, bc])
            Cv = np.concatenate([ca, bc, c1, ca])
            N = np.concatenate([N[S]] * 4)
            Tt = np.concatenate([Tt[S]] * 4)
        if not keep_p:
            continue
        # against everything filled so far, this part's own pieces included (two partly overlapping
        # layer triangles of one part gave pieces on top of each other), in batches: a piece whose centre
        # lies on a filled one is dropped, one only partly on filled ones is sunk too
        kept_f = []
        mine = []
        for s0 in range(0, len(keep_p), 256):
            chunk = keep_p[s0:s0 + 256]
            ca_ = np.array([c[0] for c in chunk]); cb_ = np.array([c[1] for c in chunk])
            cc_ = np.array([c[2] for c in chunk]); cn_ = np.array([c[3] for c in chunk])
            ccen = (ca_ + cb_ + cc_) / 3
            tr = lsvbake.Tracer(filled + mine) if (filled or mine) else None
            if tr is not None:
                on_c = tr.hits(ccen + cn_ * 8.0, -cn_, 16.0)
                part = np.zeros(len(chunk), bool)
                for sp in (ca_ * 0.85 + ccen * 0.15, cb_ * 0.85 + ccen * 0.15, cc_ * 0.85 + ccen * 0.15):
                    part |= tr.hits(sp + cn_ * 8.0, -cn_, 16.0)
            else:
                on_c = part = np.zeros(len(chunk), bool)
            seen_c = set()
            for q, c in enumerate(chunk):
                key = tuple(np.round(ccen[q] / np.array([4.0, 8.0, 4.0])).astype(int))
                if on_c[q] or key in seen_c:
                    continue
                seen_c.add(key)
                kept_f.append(c[:5] + (c[5] or bool(part[q]),))
                mine.append((c[0], c[1], c[2]))
        if not kept_f:
            continue
        # drawn back along the normal (FILL_DEEP), so they never tie in depth with a real
        # surface; texture coordinates from the position (2 m per repeat, on the plane the piece faces
        # most), not the layer's own: a stain layer's detail mapping tiles many times per metre
        fvs, tri = [], []
        for pa_j, pb_j, pc_j, pn_j, t, deep in kept_f:
            ax = int(np.argmax(np.abs(pn_j)))
            uaxes = {0: (2, 1), 1: (0, 2), 2: (0, 1)}[ax]
            # the piece's own normal and a tangent along its u axis: the layer's first vertex's ones
            # differed between parts, and overlapping pieces lit differently showed as stripes
            nrm_j = tuple(float(x) for x in pn_j)
            tan_j = tuple(1.0 if q == uaxes[0] else 0.0 for q in range(3)) + (1.0,)
            back = FILL_DEEP  # always: 1.5 cm left fills 2 mm off Lockdown's tiled cell floors (stripes at the cell doors)
            for corner in (pa_j, pb_j, pc_j):
                pos = tuple(float(corner[q] - pn_j[q] * back) for q in range(3))
                fvs.append((pos, nrm_j, (pos[uaxes[0]] / 200.0, pos[uaxes[1]] / 200.0), tan_j))
            tri += [len(fvs) - 3, len(fvs) - 2, len(fvs) - 1]
        groups.setdefault(FILL_MAT or stock_material(material, model), []).append((fvs, tri))
        filled += mine
        filled_tr = lsvbake.Tracer(filled)
        added += len(kept_f)
        parts_added += 1
    print('holes filled: %d pieces from %d blended parts' % (added, parts_added))
    # what is still open: walkable collision with nothing drawn on it (some F.E.A.R. 3 floors have no
    # render geometry of their own in the converted worlds): a concrete cap 5 cm under the collision
    # (under anything real there, so it never ties in depth with it)
    kept = [(vs[ind[t]][0], vs[ind[t + 1]][0], vs[ind[t + 2]][0]) for parts in groups.values() for vs, ind in parts
            for t in range(0, len(ind) - 2, 3)]
    drawn = lsvbake.Tracer(kept)
    C = np.array(coll_m, np.float64) * 100.0
    n = np.cross(C[:, 1] - C[:, 0], C[:, 2] - C[:, 0])
    ln = np.linalg.norm(n, axis=1)
    ok = ln > 1e-6
    n[ok] /= ln[ok, None]
    # nearly flat only: on stairs the collision is a ramp under drawn steps, and a cap there showed through
    up = ok & (np.abs(n[:, 1]) > 0.95)
    # a collision triangle can be many square metres: tested at its centre and corners only, a whole one
    # was capped while drawn floor (or fills) covered most of it, and the two z-fought in stripes. Split
    # flat ones into pieces of at most CAP_EDGE first, so only the open pieces are capped.
    # split as a tree (each too-big triangle into 4), test the leaves, then merge back up: a node whose
    # 4 children are all open is capped as one triangle (the mesh stays near its old size)
    P0, n0 = C[up], n[up]
    tri, nrm = [P0], [n0]
    kids = []  # per level: (parent node ids, first child id) for the nodes split at that level
    level_ids = np.arange(len(P0))
    total = len(P0)
    while True:
        T = np.concatenate(tri)
        cur = T[level_ids]
        e = np.max(np.stack([np.linalg.norm(cur[:, (k + 1) % 3] - cur[:, k], axis=1) for k in range(3)], 1), 1)
        big = level_ids[e > CAP_EDGE]
        if not len(big):
            break
        B = T[big]
        m01, m12, m20 = (B[:, 0] + B[:, 1]) / 2, (B[:, 1] + B[:, 2]) / 2, (B[:, 2] + B[:, 0]) / 2
        ch = np.stack([np.stack(q, 1) for q in ((B[:, 0], m01, m20), (m01, B[:, 1], m12), (m20, m12, B[:, 2]),
                                                 (m01, m12, m20))], 1).reshape(-1, 3, 3)
        first = total
        tri.append(ch)
        nrm.append(np.repeat(np.concatenate(nrm)[big], 4, axis=0))
        kids.append((big, first))
        total += len(ch)
        level_ids = np.arange(first, total)
    T, N = np.concatenate(tri), np.concatenate(nrm)
    child0 = np.full(total, -1)
    for big, first in kids:
        child0[big] = first + 4 * np.arange(len(big))
    leaf = child0 < 0
    cen = T.mean(1)
    open_ = np.zeros(total, bool)
    L = np.nonzero(leaf)[0]
    cov = np.zeros(len(L), int)
    down = np.tile([0.0, -1.0, 0.0], (len(L), 1))
    for p in [cen[L]] + [T[L, k] * 0.8 + cen[L] * 0.2 for k in range(3)]:  # centre and vertices pulled in
        cov += drawn.hits(p + [0, 40.0, 0], down, 80.0)
    # capped unless covered at all four points: a cap is 5 cm under the collision, clear in depth of a
    # real floor over part of it, and a piece left out at a floor's edge was a hole
    lo = cov < 4
    # and only where the collision is a floor, not a ledge: collision at the same height (within 10 cm)
    # at least 2 of 4 points 40 cm out from the piece's centre. Railing tops, stair stringers and beam
    # edges are flat strips a few cm wide; capped, they showed as rows of white teeth (Oil Rig stairs).
    support = np.zeros(len(L), int)
    ctr = lsvbake.Tracer(C)
    for off in ([CAP_SUPPORT, 0.0, 0.0], [-CAP_SUPPORT, 0.0, 0.0], [0.0, 0.0, CAP_SUPPORT], [0.0, 0.0, -CAP_SUPPORT]):
        support += ctr.hits(cen[L] + off + [0, 10.0, 0], down, 20.0)
    lo &= support >= 2
    open_[L] = lo
    for big, first in reversed(kids):  # deepest level first
        c = child0[big]
        open_[big] = open_[c] & open_[c + 1] & open_[c + 2] & open_[c + 3]
    # emit the highest open nodes: a node is emitted when open and its parent is not
    emit = open_.copy()
    for big, first in kids:
        c = child0[big]
        for k in range(4):
            emit[c + k] &= ~open_[big]
    caps = [(T[t], N[t], 5.0) for t in np.nonzero(emit)[0]]
    # overlapping collision shapes gave caps on top of caps (z-fighting): one per place (whole triangles
    # by 20 cm, pieces by 5 cm: their centres are some 20 cm apart. Caps that still overlap are at the
    # same height with the same planar mapping, so they look the same.)
    seen = set()
    vs, ind = [], []
    # a cap 5 cm under its collision can still land on a drawn floor that lies lower than the collision
    # (Lockdown's tiled cell floors, 2026-11-28: stripes): one with a drawn surface within 3 cm of it at
    # its centre or corners goes CAP_CLEAR deeper
    if caps:
        CT = np.array([c[0] for c in caps])
        CC = CT.mean(1)
        near = np.zeros(len(caps), bool)
        dn = np.tile([0.0, -1.0, 0.0], (len(caps), 1))
        for sp in [CC] + [CT[:, k] * 0.85 + CC * 0.15 for k in range(3)]:
            near |= drawn.hits(sp + [0.0, -5.0 + 3.0, 0.0], dn, 6.0)
    for ci, (tri, nt, cell) in enumerate(caps):
        key = (cell,) + tuple(np.round(tri.mean(0) / cell).astype(int))
        if key in seen:
            continue
        seen.add(key)
        drop = 5.0 + (CAP_CLEAR if near[ci] else 0.0)
        corners = [((x, y - drop, z), (0.0, 1.0, 0.0), (x / 200.0, z / 200.0), (1.0, 0.0, 0.0, 1.0)) for x, y, z in tri]
        for piece in split_vertices(corners, DRAW_EDGE):
            vs += piece
            a = len(vs) - 3
            ind += [a, a + 1, a + 2] if nt[1] > 0 else [a, a + 2, a + 1]
    if ind:
        groups.setdefault(FILL_MAT or MATERIALS['concrete'], []).append((vs, ind))
    print('floor caps from collision: %d triangles (%d open leaves of %d)' % (len(ind) // 3, int(lo.sum()), len(L)))


def bake_volume(server, groups, mats, sky_mat, starts, lo, hi, sun, lights, out, name, extra_occ=()):
    """Bakes one LightStaticVolume over the start points' area and adds its object."""
    occ = list(extra_occ)
    for mat, parts in groups.items():
        if mat == sky_mat or mat in mats.clip_out:
            continue
        for vs, ind in parts:
            for t in range(0, len(ind) - 2, 3):
                occ.append((vs[ind[t]][0], vs[ind[t + 1]][0], vs[ind[t + 2]][0]))
    sx = [p[0] for p in starts]
    sy = [p[1] for p in starts]
    sz = [p[2] for p in starts]
    side, below, above = LSV_MARGIN
    blo = (max(min(sx) - side, lo[0]), max(min(sy) - below, lo[1]), max(min(sz) - side, lo[2]))
    bhi = (min(max(sx) + side, hi[0]), min(max(sy) + above, hi[1]), min(max(sz) + side, hi[2]))
    if os.environ.get('LSV_BOX'):  # tests: x0,y0,z0,x1,y1,z1 (cm)
        b = [float(v) for v in os.environ['LSV_BOX'].split(',')]
        blo, bhi = tuple(b[:3]), tuple(b[3:])
    size = [bhi[k] - blo[k] for k in range(3)]
    dims = lsvbake.pot_dims((size[0], size[2], size[1]), LSV_CELL, LSV_CAP)  # x, z, y
    if sun:
        sun_dir, sun_col = sun[0], sun[1]
    else:
        sun_dir, sun_col = DEFAULT_SUN
    sun_col = tuple(c * LSV_SUN for c in sun_col)
    print('lsv: box %s .. %s, %s texels, sun %s %s, %d lights' % ([round(v) for v in blo], [round(v) for v in bhi], dims,
                                                                   [round(v, 2) for v in sun_dir], [round(v, 2) for v in sun_col], len(lights)))
    if os.environ.get('LSV_DUMP'):  # bake inputs, for re-baking without converting again
        import pickle
        pickle.dump(dict(occ=occ, blo=blo, bhi=bhi, dims=dims, sun=sun, lights=lights), open(os.environ['LSV_DUMP'], 'wb'))
    faces = lsvbake.bake(occ, blo, bhi, dims, sun_dir, sun_col, LSV_SKY, LSV_GROUND, lights, albedo=LSV_ALBEDO, floor=LSV_FLOOR)
    for f, vol in faces.items():
        open(os.path.join(out, '%s.%s%s.tex' % (name, LSV_NAME.lower(), f)), 'wb').write(lsvbake.encode(vol, LSV_SCALE))
    centre = tuple((blo[k] + bhi[k]) / 2 for k in range(3))
    half = tuple(size[k] / 2 for k in range(3))
    server.append(('LightStaticVolume', LSV_NAME, centre, (0.0, 0.0, 0.0), {'DIMS': half, lsvbake.SCALE_KEY: LSV_SCALE}))


def main():
    cache, out, name = sys.argv[1:4]
    worlds = sys.argv[4:]
    t = time.time()
    store = assets.Assets(F3, cache)
    lv = world.Level(store)
    objs = []
    for wp in worlds:
        objs += lv.objects(wp)
    # props F.E.A.R. 3's physics drops onto the floor (Lockdown's laundry tables hung 60 cm up)
    if os.environ.get('SETTLE', '1') != '0':
        moved = []
        objs = settle.settle(lv, objs, settle.collider(lv), moved)
        print('%d prop(s) settled onto the floor%s' % (len(moved), ''.join(
            '; %s %.0f cm' % (n, d * 100) for n, _, d in moved if d > 0.2)))
    # ladders: no collision of their own (Soul King specters got caught on the rungs; they were not
    # climbable either); a Ladder volume over each instead, as stock maps have (Kill House's
    # ladder_yellow_4xx.Ladder: a box world model + a Ladder object, SurfaceFlagsOverride = Ladder)
    ladders = []
    for oname, model, phys, pos, rot, parent in objs:
        if not is_ladder(model):
            continue
        m = lv.model(model)
        if not m or not m.parts:
            continue
        w = [world.transform(v, pos, rot) for part in m.parts for v in part[1]]
        lo_l = [min(p[k] for p in w) * 100.0 for k in range(3)]
        hi_l = [max(p[k] for p in w) * 100.0 for k in range(3)]
        centre = tuple((a + b) / 2 for a, b in zip(lo_l, hi_l))
        half = [(b - a) / 2 for a, b in zip(lo_l, hi_l)]
        half[0], half[2] = max(half[0], LADDER_DEPTH), max(half[2], LADDER_DEPTH)
        half[1] += 30.0  # past the top rung, so the climb carries the player over the edge
        ladders.append(('Ladder%02d' % len(ladders), centre, tuple(half)))
    # collision triangles, each with its object's surface (bullet impacts, footsteps, and whether a
    # bullet stops: see wldwrite)
    tris, surfaces, unknown, ccache = [], [], set(), {}
    for o in objs:
        if is_ladder(o[1]) or not o[2]:
            continue
        ot, unk = world.collision(lv, [o], ccache)
        unknown |= unk
        tris += ot
        surfaces += [f3mat.surface_of(' '.join(x or '' for x in (o[0], o[1], o[2])))] * len(ot)
    # invisible player blockers (Tarmac's upper walkways: players walked off the map): world
    # collision on the Invisible surface (bullets pass), kept out of the AI navigation mesh
    nav_tris = list(tris)
    blocker_tris = []
    for wp in worlds:
        blocker_tris += world.blockers(lv, wp)
    if blocker_tris:
        print('%d player blocker box(es)' % (len(blocker_tris) // 12))
        tris += blocker_tris
        surfaces += [SURFACE_INVISIBLE] * len(blocker_tris)
    if ladders:
        print('%d ladder volume(s)' % len(ladders))
    print('%d objects, %d collision triangles, unknown shapes %s, missing files %d' % (len(objs), len(tris), unknown, len(lv.missing)))
    os.makedirs(out, exist_ok=True)
    # AI nav mesh over the play area (the start points plus NAV_MARGIN), stored
    # as blind object data entry 1 (entry 0 is a placeholder: the AINavMesh
    # object's BlindDataIndex must be above 0)
    spawn_cm = [(o[3][0] * 100.0, o[3][2] * 100.0) for o in objs if is_spawn(o[5])]
    blind = []
    if spawn_cm and os.environ.get('NAV', '1') != '0':
        area = (min(p[0] for p in spawn_cm) - NAV_MARGIN, min(p[1] for p in spawn_cm) - NAV_MARGIN,
                max(p[0] for p in spawn_cm) + NAV_MARGIN, max(p[1] for p in spawn_cm) + NAV_MARGIN)
        nav, nav_stats, _ = navgen.build(nav_tris, area, nav_name=NAV_OBJECT)
        print('nav mesh: %s, %d bytes' % (nav_stats, len(nav)))
        blind = [(0, struct.pack('<I', 0)), (navmesh.BLIND_NAVMESH, nav)]
    # kill zone (env KILL_Y="top,bottom" in cm): an EndlessFall box over the
    # whole map between those heights, as stock maps have (smm_downfall)
    volumes, kill = [], None
    if os.environ.get('KILL_Y'):
        top, bottom = (float(v) for v in os.environ['KILL_Y'].split(','))
        xs = [p[0] * 100.0 for t in tris for p in t]
        ys = [p[1] * 100.0 for t in tris for p in t]
        zs = [p[2] * 100.0 for t in tris for p in t]
        bottom = max(bottom, min(ys) + 50.0)  # inside the world bounds
        cx, cz = (min(xs) + max(xs)) / 2, (min(zs) + max(zs)) / 2
        half = (max(xs) - min(xs)) / 2 - 10.0, (top - bottom) / 2, (max(zs) - min(zs)) / 2 - 10.0
        kill = ((cx, (top + bottom) / 2, cz), half)
        volumes.append(('EndlessFall00', half))
    volumes += [(lname, lhalf) for lname, _, lhalf in ladders]
    info = wldwrite.write_wld(os.path.join(out, name + '.wld'), tris, blind=blind, volumes=volumes, surfaces=surfaces)
    print('collision surfaces: %s' % sorted(collections.Counter(surfaces).items()))
    lo, hi = info['bounds_cm']
    server = [('WorldProperties', 'WorldProperties00', ((lo[0] + hi[0]) / 2, hi[1], (lo[2] + hi[2]) / 2), (0.0, 0.0, 0.0),
               {'WorldType': 'MultiPlayer', 'LevelSoundBank': ''})]
    # lighting: the F.E.A.R. 3 levels are lit by baked data that does not carry
    # over, so: ambient light, one world-lighting directional light over the
    # whole map (like Downfall's), and the level's own omni / spot lights
    server[0][4].update({'AMBIENTLIGHT': LSV_AMBIENT if LSV else AMBIENT,
                         'Char_AmbientLight': LSV_CHAR_AMBIENT if LSV else CHAR_AMBIENT, 'FarZ': 200000.0})
    mid = ((lo[0] + hi[0]) / 2, (lo[1] + hi[1]) / 2, (lo[2] + hi[2]) / 2)  # inside the world bounds
    span = max(hi[k] - lo[k] for k in range(3)) + 4000.0  # tilted box: cover the whole map on every axis
    server.append(('LightDirectional', 'LightDirectional00', mid, (SUN_PITCH, SUN_YAW, 0.0),
                   {'LightColor': SUN_COLOR, 'IntensityScale': SUN_INTENSITY,
                    'DIMS': (span, span, span),
                    'Direction': (0.087, 1.145, 2.967), 'TEXTURE': FLAT_WHITE,
                    'WorldShadowsLOD': 'Never', 'ObjectShadowsLOD': 'Never'}))
    if LSV and os.environ.get('SUN_SKELETON', '1') != '0':  # world light comes from the volume; the sun lights characters, as on stock maps
        server[-1][4]['LightAdjust'] = 'SkeletonOnly'
    nl = 0
    bake_lights, sun = [], None
    for wp in worlds:
        for kind, lpos, lrot, col, inten, radius, angle in world.lights(lv, wp):
            if kind == 'kLightCylinder' and radius >= 30.0 and max(col) > 0 and (sun is None or radius > sun[2]):
                # F.E.A.R. 3's sun: a huge cylinder light shining along its forward axis
                fwd = (lrot[6], lrot[7], lrot[8])
                sun = ((-fwd[0], -fwd[1], -fwd[2]), tuple(c * min(max(inten, 0.5), 2.0) for c in col), radius)
            if kind not in ('kLightOmni', 'kLightSpot') or radius <= 0 or max(col) <= 0:
                continue
            p = (lpos[0] * 100.0, lpos[1] * 100.0, lpos[2] * 100.0)
            if LSV:
                fwd = (lrot[6], lrot[7], lrot[8])
                bake_lights.append((p, tuple(c * min(max(inten, 0.1), 8.0) * LSV_LIGHT_GAIN for c in col), radius * 100.0,
                                    fwd if kind == 'kLightSpot' else None,
                                    math.radians(min(max(angle, 10.0), 170.0)) / 2))
                nl += 1
                continue
            props = {'LightColor': argb(col), 'IntensityScale': float(min(max(inten, 0.1), 8.0)),
                     'LightRadius': float(radius * 100.0), 'WorldShadowsLOD': 'Never'}
            if kind == 'kLightOmni':
                server.append(('LightPoint', 'LightPoint%02d' % nl, p, (0.0, 0.0, 0.0), props))
            else:
                fwd = (lrot[6], lrot[7], lrot[8])
                pitch = math.asin(max(-1.0, min(1.0, -fwd[1])))
                yaw = math.atan2(fwd[0], fwd[2])
                fov = float(min(max(angle, 10.0), 170.0))
                props.update({'FovX': fov, 'FovY': fov, 'TEXTURE': FLAT_WHITE})
                server.append(('LightSpot', 'LightSpot%02d' % nl, p, (pitch, yaw, 0.0), props))
            nl += 1
    if LSV:  # lamp models without a F.E.A.R. 3 light of their own (its light came from baked data)
        nf = 0
        for oname, model, phys, pos, rot, parent in objs:
            base = (model or '').lower().replace(chr(92), '/').rsplit('/', 1)[-1]
            kind = next((k for k in FIXTURES if k[0] in base), None)
            if not kind or any(x in base for x in ('_off', 'ray', 'blink', 'card', 'alarm')):
                continue
            p = (pos[0] * 100.0, pos[1] * 100.0 - 30.0, pos[2] * 100.0)
            if any(sum((a - b) ** 2 for a, b in zip(p, q[0])) < 150.0 ** 2 for q in bake_lights):
                continue
            bake_lights.append((p, tuple(c * kind[2] * LSV_LIGHT_GAIN for c in FIXTURE_COLOR), kind[1], None, 0.0))
            nf += 1
        print('%d lamp lights added' % nf)
    print('%d lights' % nl)
    # tone mapping as tam_rooftop has it (without one the glow washed out white)
    server.append(('HDRProperties', 'HDRProperties00', mid, (0.0, 0.0, 0.0),
                   {'Glow': 0.3, 'ToneMapScale': 1.0, 'ToneMapExponent': 2.0, 'ToneMapAmount': 0.5}))
    if blind:
        server.append(('AINavMesh', NAV_OBJECT, mid, (0.0, 0.0, 0.0), {'BlindDataIndex': 1.1}))
    for lname, lcentre, _ in ladders:
        server.append(('Ladder', lname, lcentre, (0.0, 0.0, 0.0), {'SurfaceFlagsOverride': 'Ladder'}))
    if kill:
        print('kill zone: centre %s, half size %s' % ([round(v) for v in kill[0]], [round(v) for v in kill[1]]))
        server.append(('EndlessFall', 'EndlessFall00', kill[0], (0.0, 0.0, 0.0), {
            'DAMAGE': 100000000.0, 'ForceDir': (0.0, 0.0, 0.0), 'ForceMag': 0.0, 'PhysicsModel': 'Normal',
            'DamageDuration': 1.0, 'DamageType': '5_Equip_Take', 'ForceWaveAmp': 0.0, 'ForceWaveFreq': 1.0,
            'Density': 0.0}))
    n = 0
    for oname, model, phys, pos, rot, parent in objs:
        if is_spawn(parent):
            team = 'Team0' if n % 2 == 0 else 'Team1'
            fl = floor_under(nav_tris, pos[0], pos[1], pos[2])
            y = max(pos[1], fl if fl is not None else pos[1]) + SPAWN_LIFT
            server.append(('GameStartPoint', 'GameStartPoint%02d' % n, (pos[0] * 100.0, y * 100.0, pos[2] * 100.0),
                           (0.0, yaw_of(rot), 0.0), {'GameMode0': 'TeamDeathMatch', 'ModelTemplate': 'MP_Default',
                                         'PhysicsModel': 'Normal', 'TEAM': team}))
            n += 1
    # render: placed models with their own textures (f3mat), stock materials
    # where a F.E.A.R. 3 material can't be converted
    online = ltar.Game(os.environ.get('FEAR_ONLINE') or FEAR_ONLINE)
    mats = f3mat.Converter(store, online)
    groups = {}
    skipped = 0
    held, shadow_occ = [], []  # skipped blended parts; invisible shadow-caster triangles (cm)
    for oname, model, phys, pos, rot, parent in objs:
        m = lv.model(model) if model else None
        if not m:
            continue
        for (material, verts, ind), extra in zip(m.parts, m.extra):
            w = [world.transform(v, pos, rot) for v in verts]
            if min(p[1] for p in w) > 40.0 or 'rift' in (model or '').lower() or 'sky' in (model or '').lower():
                skipped += 1
                continue
            mat = mats.convert(material, model)
            if mat == 'skip':
                skipped += 1
                if 'shadow' in (material or '').lower():  # invisible shadow casters: still occluders for the bake
                    shadow_occ.extend(tuple(tuple(c * 100.0 for c in w[i]) for i in ind[t:t + 3]) for t in range(0, len(ind) - 2, 3))
                else:
                    held.append((material, model, render_verts(w, extra, rot), list(ind)))
                continue
            if not mat:
                mat = (MATERIALS['glass'] if 'glass' in (material or '').lower() else stock_material(material, model))
            vs, ind = render_verts(w, extra, rot), list(ind)
            xf = mats.uv_xf.get(mat)
            if xf:  # tiled in F.E.A.R. 3 (TransformUVs2): Lockdown's cement floor drew once, stretched
                vs = [(p, nv, (uv[0] * xf[0] + xf[2], uv[1] * xf[1] + xf[3]), tg) for p, nv, uv, tg in vs]
            if mat in mats.two_sided:  # fences, nets, thin walls: drawn from both sides in F.E.A.R. 3
                vs, ind = two_sided(vs, ind)
            groups.setdefault(mat, []).append((vs, ind))
    if os.environ.get('FILL_HOLES', '1') != '0':
        # floor caps come from the level's own floors only: a barrel's collision cylinder (2 cm wider
        # than the barrel) got a cement cap in every Lockdown barrel, which drew as a box inside it
        cache, big = {}, []
        for o in objs:
            if is_ladder(o[1]):
                continue
            ot = world.collision(lv, [o], cache)[0]
            if ot:
                pts = [p for tri in ot for p in tri]
                if max(max(p[k] for p in pts) - min(p[k] for p in pts) for k in range(3)) >= CAP_MIN_OBJECT:
                    big.extend(ot)
        fill_holes(groups, held, big)
    # sky: F.E.A.R. 3's stormy sky dome (about 100 m across) scaled up around
    # the play area, drawn unlit
    starts = [o[2] for o in server if o[0] == 'GameStartPoint']
    if starts and lv.model(SKY_MODEL):
        cx = sum(p[0] for p in starts) / len(starts)
        cz = sum(p[2] for p in starts) / len(starts)
        gy = min(p[1] for p in starts) - 200.0
        sky_mat = mats.sky(SKY_TEXTURE)
        sm = lv.model(SKY_MODEL)
        for (material, verts, ind), extra in zip(sm.parts, sm.extra):
            vs = []
            for i, v in enumerate(verts):
                nv = extra['normal'][i] if extra['normal'] else (0.0, 1.0, 0.0)
                vs.append(((cx + v[0] * SKY_SCALE, gy + v[1] * SKY_SCALE, cz + v[2] * SKY_SCALE), nv,
                           extra['uv0'][i] if extra['uv0'] else (0.0, 0.0), (1.0, 0.0, 0.0, 1.0)))
            # upper half only: through a gap in the level the lower half glared white
            ind = [i for t in range(0, len(ind) - 2, 3) if max(vs[j][0][1] for j in ind[t:t + 3]) > gy + 1.0
                   for i in ind[t:t + 3]]
            if sky_mat:
                groups.setdefault(sky_mat, []).append((vs, list(ind)))
    if LSV and starts:
        bake_volume(server, groups, mats, sky_mat if lv.model(SKY_MODEL) else None, starts, lo, hi, sun, bake_lights, out, name,
                    shadow_occ)
    world_path = os.environ.get('WORLD_PATH') or f3mat.BS.join(('worlds', 'mp', 'tam', name, name))
    ri = render.write_render_parts(os.path.join(out, name), world_path + '.global.wldmsh', groups)
    mats.write(os.path.join(out, 'Game'))
    print('render: %s, %d materials (%s), %d parts left out' % (ri, len(groups), mats.notes, skipped))
    srv, db = server_files(server)
    open(os.path.join(out, name + '.wldsrvr'), 'wb').write(srv)
    open(os.path.join(out, name + '.gamedb'), 'wb').write(db)
    print('%d start points; done in %.1f s' % (n, time.time() - t))


if __name__ == '__main__':
    main()
