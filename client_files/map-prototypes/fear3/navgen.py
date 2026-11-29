# AI nav mesh for a converted level, in the layout of the stock meshes
# (navmesh.py; checked against tam_killhouse):
#   poly  (84 bytes): id, normal index, component, link (-1), AINavMesh object
#         id, centre, AABB min, AABB max, edge count, first edge in the edge
#         list, 5 zeros. Edges are listed in order around the polygon
#         (clockwise seen from above with x right and z up).
#   edge  (64 bytes): id, type (0x300 border, 0x301 shared), end 0, end 1,
#         midpoint, poly A, poly B (-1 for a border), border normal (x, 0, z)
#         pointing into poly A.
#   component (16 bytes): id, id, 0, 0 - polys joined by shared edges.
#   AINavMesh objects (8 bytes): id, name hash.
#   quadtree node (52 bytes): id, min (x, -inf, z), max (x, +inf, z), poly
#         count, first poly in the list, 4 children (-1 on leaves) in the order
#         (-x,+z) (+x,+z) (-x,-z) (+x,-z); leaves list the polys they overlap.
#
# Generation (centimetres): the collision triangles are sampled into a grid of
# CELL cm columns; a column's walkable floors are the tops of solid spans whose
# surface is flat enough, with AGENT_HEIGHT of room above; neighbouring floors
# connect when the step is at most CLIMB. Floors closer than AGENT_RADIUS to a
# drop or a wall are removed. Connected floors are merged into rectangles of
# nearly the same height, and the rectangles' sides are cut where neighbours
# change so that neighbouring polys share whole edges.
import math
import struct
from collections import defaultdict, deque

import numpy as np

import gadb_write
import navmesh

CELL = 20.0
VCELL = 5.0
AGENT_HEIGHT = 180.0
CLIMB = 35.0  # cm: below the game's StairStepHeight (40, GameServer cvar default): at 45 the nav mesh sent soldiers up ledges they cannot step onto and they stood pushing against them (Tarmac)
MAX_SLOPE = 46.0  # degrees
AGENT_RADIUS = 20.0  # one 20 cm ring: with 40 cm cells and a 40 cm radius every doorway was eroded away
FLAT = 8.0  # max height difference inside one rectangle
MIN_ISLAND = 12  # cells; smaller walkable islands are dropped
LEAF_POLYS = 8
MAX_DEPTH = 8


def _clip_rect(poly, x0, z0, x1, z1):
    def clip(pts, inside, inter):
        out = []
        for i, p in enumerate(pts):
            q = pts[i - 1]
            if inside(p):
                if not inside(q):
                    out.append(inter(q, p))
                out.append(p)
            elif inside(q):
                out.append(inter(q, p))
        return out

    def ix(a, b, x):
        t = (x - a[0]) / (b[0] - a[0])
        return (x, a[1] + (b[1] - a[1]) * t, a[2] + (b[2] - a[2]) * t)

    def iz(a, b, z):
        t = (z - a[2]) / (b[2] - a[2])
        return (a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t, z)
    pts = list(poly)
    for inside, inter in ((lambda p: p[0] >= x0, lambda a, b: ix(a, b, x0)),
                          (lambda p: p[0] <= x1, lambda a, b: ix(a, b, x1)),
                          (lambda p: p[2] >= z0, lambda a, b: iz(a, b, z0)),
                          (lambda p: p[2] <= z1, lambda a, b: iz(a, b, z1))):
        if not pts:
            break
        pts = clip(pts, inside, inter)
    return pts


def heightfield(tris_cm, x0, z0, nx, nz):
    """Per column: list of (y, walkable) samples of the triangles over it."""
    cos_max = math.cos(math.radians(MAX_SLOPE))
    xs, zs, ys, ws = [], [], [], []
    step = CELL / 2.5
    x1, z1 = x0 + nx * CELL, z0 + nz * CELL
    for t in tris_cm:
        a, b, c = (np.array(p, dtype=np.float64) for p in t)
        n = np.cross(b - a, c - a)
        ln = np.linalg.norm(n)
        if ln < 1e-6:
            continue
        walk = abs(n[1]) / ln >= cos_max
        poly = _clip_rect(t, x0, z0, x1, z1)
        if len(poly) < 3:
            continue
        # sample the clipped polygon as a fan of triangles
        for i in range(1, len(poly) - 1):
            p, q, r = (np.array(v, dtype=np.float64) for v in (poly[0], poly[i], poly[i + 1]))
            e1, e2 = q - p, r - p
            k = int(max(np.linalg.norm(e1), np.linalg.norm(e2), np.linalg.norm(r - q)) / step) + 2
            u, v = np.meshgrid(np.arange(k + 1), np.arange(k + 1))
            m = (u + v) <= k
            u, v = u[m] / k, v[m] / k
            pts = p + np.outer(u, e1) + np.outer(v, e2)
            xs.append(pts[:, 0])
            ys.append(pts[:, 1])
            zs.append(pts[:, 2])
            ws.append(np.full(len(pts), walk))
    X, Y, Z, W = (np.concatenate(v) for v in (xs, ys, zs, ws))
    ix = np.clip(((X - x0) / CELL).astype(np.int64), 0, nx - 1)
    iz = np.clip(((Z - z0) / CELL).astype(np.int64), 0, nz - 1)
    col = ix * nz + iz
    order = np.lexsort((Y, col))
    return col[order], Y[order], W[order]


def floors(col, Y, W, nx, nz):
    """{(ix, iz): [floor heights]}: walkable span tops with head room."""
    out = defaultdict(list)
    bounds = np.flatnonzero(np.diff(col)) + 1
    starts = np.concatenate(([0], bounds))
    ends = np.concatenate((bounds, [len(col)]))
    for s, e in zip(starts, ends):
        c = int(col[s])
        ys, ws = Y[s:e], W[s:e]
        # merge samples into solid spans (gaps of more than 2 VCELL split them)
        spans = []
        lo = hi = float(ys[0])
        top_walk = bool(ws[0])
        for y, w in zip(ys[1:], ws[1:]):
            y, w = float(y), bool(w)
            if y - hi > 2 * VCELL:  # a gap: a new span starts
                spans.append((lo, hi, top_walk))
                lo, hi, top_walk = y, y, w
            elif y > hi + 1.0:  # a new top
                hi, top_walk = y, w
            else:  # about the same height as the top
                top_walk = top_walk or w
        spans.append((lo, hi, top_walk))
        for i, (lo, hi, walk) in enumerate(spans):
            above = spans[i + 1][0] if i + 1 < len(spans) else float('inf')
            if walk and above - hi >= AGENT_HEIGHT:
                out[(c // nz, c % nz)].append(hi)
    return out


def walkable_cells(fl):
    """Cells (ix, iz, k) with their height, eroded by the agent radius."""
    cells = {}
    for (i, j), hs in fl.items():
        for k, h in enumerate(sorted(hs)):
            cells[(i, j, k)] = h

    def neighbours(key):
        i, j, k = key
        h = cells[key]
        for di, dj in ((1, 0), (-1, 0), (0, 1), (0, -1)):
            for k2, h2 in enumerate(sorted(fl.get((i + di, j + dj), ()))):
                if abs(h2 - h) <= CLIMB:
                    yield (i + di, j + dj, k2)
    # erosion: drop cells within AGENT_RADIUS of a cell missing a neighbour
    rings = max(1, int(round(AGENT_RADIUS / CELL)))
    alive = set(cells)
    for _ in range(rings):
        edge = {c for c in alive if sum(1 for n in neighbours(c) if n in alive) < 4}
        alive -= edge
    # drop small islands (crate tops, ledges)
    seen = set()
    for s in list(alive):
        if s in seen:
            continue
        group, dq = [s], deque([s])
        seen.add(s)
        while dq:
            x = dq.popleft()
            for y in neighbours(x):
                if y in alive and y not in seen:
                    seen.add(y)
                    group.append(y)
                    dq.append(y)
        if len(group) < MIN_ISLAND:
            alive -= set(group)
    return {c: cells[c] for c in alive}, neighbours


def rectangles(cells, neighbours):
    """Greedy merge of cells into rectangles of almost the same height."""
    by_pos = defaultdict(dict)
    for (i, j, k), h in cells.items():
        by_pos[(i, j)][k] = h
    used = set()
    rects = []
    for key in sorted(cells, key=lambda c: (c[1], c[0])):
        if key in used:
            continue
        i0, j0, k0 = key
        h0 = cells[key]

        def ok(i, j):
            for k, h in by_pos.get((i, j), {}).items():
                if (i, j, k) not in used and abs(h - h0) <= FLAT:
                    return k
            return None
        # grow along x, then along z
        i1 = i0
        row = [k0]
        while True:
            k = ok(i1 + 1, j0)
            if k is None:
                break
            i1 += 1
            row.append(k)
        j1 = j0
        layers = [row]
        while True:
            nxt = [ok(i, j1 + 1) for i in range(i0, i1 + 1)]
            if any(k is None for k in nxt):
                break
            j1 += 1
            layers.append(nxt)
        members = []
        for dj, ks in enumerate(layers):
            for di, k in enumerate(ks):
                c = (i0 + di, j0 + dj, k)
                used.add(c)
                members.append(c)
        h = sum(cells[c] for c in members) / len(members)
        rects.append((i0, j0, i1 + 1, j1 + 1, h, members))
    return rects


def build(tris_m, area, nav_name='AINavMesh00', nav_id=1):
    """Nav mesh bytes for collision triangles (metres) over area (x0, z0, x1, z1 in cm)."""
    tris = [[(p[0] * 100.0, p[1] * 100.0, p[2] * 100.0) for p in t] for t in tris_m]
    x0, z0, x1, z1 = area
    nx, nz = int(math.ceil((x1 - x0) / CELL)), int(math.ceil((z1 - z0) / CELL))
    col, Y, W = heightfield(tris, x0, z0, nx, nz)
    fl = floors(col, Y, W, nx, nz)
    cells, neighbours = walkable_cells(fl)
    rects = rectangles(cells, neighbours)
    owner = {}
    for r, rect in enumerate(rects):
        for c in rect[5]:
            owner[c] = r
    # neighbouring rectangle per boundary cell side (None: border)
    polys, edges, edge_list = [], [], []
    edge_ids = {}

    def wx(i):
        return x0 + i * CELL

    def wz(j):
        return z0 + j * CELL

    def side_runs(r):
        """Boundary of rectangle r as runs of (start corner, end corner, neighbour rect) clockwise."""
        i0, j0, i1, j1, h, members = rects[r]
        kmap = {(c[0], c[1]): c for c in members}

        def nb(i, j, di, dj):
            c = kmap[(i, j)]
            for n in neighbours(c):
                if n[0] == i + di and n[1] == j + dj and n in owner:
                    return owner[n]
            return None
        sides = []
        # clockwise from above (x right, z up): west side going +z, north going +x, east going -z, south going -x
        sides.append([((i0, j), (i0, j + 1), nb(i0, j, -1, 0)) for j in range(j0, j1)])
        sides.append([((i, j1), (i + 1, j1), nb(i, j1 - 1, 0, 1)) for i in range(i0, i1)])
        sides.append([((i1, j + 1), (i1, j), nb(i1 - 1, j, 1, 0)) for j in range(j1 - 1, j0 - 1, -1)])
        sides.append([((i + 1, j0), (i, j0), nb(i, j0, 0, -1)) for i in range(i1 - 1, i0 - 1, -1)])
        runs = []
        for side in sides:  # consecutive cells of one side with the same neighbour make one run
            start = len(runs)
            for a, b, n in side:
                if len(runs) > start and runs[-1][2] == n and runs[-1][1] == a:
                    runs[-1] = (runs[-1][0], b, n)
                else:
                    runs.append((a, b, n))
        return runs

    # cut runs where the neighbour's own runs change, so shared edges match:
    # collect every corner used by any run, split runs at corners lying on them
    runs = {r: side_runs(r) for r in range(len(rects))}
    corners = defaultdict(set)
    for r, rr in runs.items():
        for a, b, n in rr:
            corners[a].add(r)
            corners[b].add(r)

    def split(a, b):
        pts = [a]
        if a[0] == b[0]:
            step = 1 if b[1] > a[1] else -1
            for j in range(a[1] + step, b[1], step):
                if (a[0], j) in corners:
                    pts.append((a[0], j))
        else:
            step = 1 if b[0] > a[0] else -1
            for i in range(a[0] + step, b[0], step):
                if (i, a[1]) in corners:
                    pts.append((i, a[1]))
        pts.append(b)
        return list(zip(pts, pts[1:]))

    for r, (i0, j0, i1, j1, h, members) in enumerate(rects):
        first = len(edge_list)
        verts = []
        for a, b, n in runs[r]:
            for p, q in split(a, b):
                # a shared edge is found again by its ends and its two polys
                # (floors stacked above each other have the same ends)
                shared_key = (min(p, q), max(p, q), min(r, n), max(r, n)) if n is not None else None
                eid = edge_ids.get(shared_key) if n is not None else None
                if eid is None:
                    eid = len(edges)
                    if n is not None:
                        edge_ids[shared_key] = eid
                    hb = h if n is None else (h + rects[n][4]) / 2
                    P = (wx(p[0]), hb, wz(p[1]))
                    Q = (wx(q[0]), hb, wz(q[1]))
                    # normal into this polygon: the polygon is on the right of p->q (clockwise)
                    dx, dz = Q[0] - P[0], Q[2] - P[2]
                    ln = math.hypot(dx, dz)
                    nrm = (dz / ln, 0.0, -dx / ln)
                    edges.append([eid, 0x300 if n is None else 0x301, P, Q, r, -1 if n is None else n, nrm])
                edge_list.append(eid)
                verts.append((wx(p[0]), h, wz(p[1])))
        cx = sum(v[0] for v in verts) / len(verts)
        cz = sum(v[2] for v in verts) / len(verts)
        polys.append((r, (cx, h, cz), (wx(i0), h, wz(j0)), (wx(i1), h, wz(j1)), len(edge_list) - first, first))
    # components
    adj = defaultdict(set)
    for e in edges:
        if e[5] != -1 and e[5] is not None:
            adj[e[4]].add(e[5])
            adj[e[5]].add(e[4])
    comp = {}
    ncomp = 0
    for s in range(len(polys)):
        if s in comp:
            continue
        comp[s] = ncomp
        dq = deque([s])
        while dq:
            x = dq.popleft()
            for y in adj[x]:
                if y not in comp:
                    comp[y] = ncomp
                    dq.append(y)
        ncomp += 1
    # quadtree
    pb = [(p[2][0], p[2][2], p[3][0], p[3][2]) for p in polys]
    nodes, plist = [], []
    if polys:
        root = (min(b[0] for b in pb), min(b[1] for b in pb), max(b[2] for b in pb), max(b[3] for b in pb))
        queue = deque([(root, list(range(len(polys))), 0)])
        while queue:
            (bx0, bz0, bx1, bz1), ids, depth = queue.popleft()
            me = len(nodes)
            nodes.append([me, bx0, bz0, bx1, bz1, 0, 0, [0xFFFFFFFF] * 4])
            if len(ids) <= LEAF_POLYS or depth >= MAX_DEPTH:
                nodes[me][5], nodes[me][6] = len(ids), len(plist)
                plist.extend(ids)
                continue
            mx, mz = (bx0 + bx1) / 2, (bz0 + bz1) / 2
            quads = [(bx0, mz, mx, bz1), (mx, mz, bx1, bz1), (bx0, bz0, mx, mz), (mx, bz0, bx1, mz)]
            for q in quads:
                sub = [i for i in ids if pb[i][0] <= q[2] and pb[i][2] >= q[0] and pb[i][1] <= q[3] and pb[i][3] >= q[1]]
                queue.append((q, sub, depth + 1))
            nodes[me][7] = quads  # replaced by child ids below
    # child ids: nodes are numbered in breadth-first order and every inner node
    # queues exactly 4 children, so the k-th inner node's are 1+4k .. 4+4k
    idx = 1
    for n in nodes:
        if isinstance(n[7][0], tuple):
            n[7] = [idx, idx + 1, idx + 2, idx + 3]
            idx += 4
    # serialise
    pack = struct.pack
    m = {'head': 1}
    m['a172'] = [pack('<2I', nav_id, gadb_write.name_hash(nav_name))]
    m['a180'] = [pack('<2I9f2I3f', e[0], e[1], *e[2], *e[3], *[(e[2][k] + e[3][k]) / 2 for k in range(3)],
                      e[4], 0xFFFFFFFF if e[5] in (-1, None) else e[5], *e[6]) for e in edges]
    m['a188'] = [pack('<I', x) for x in edge_list]
    for k in ('a196', 'a204', 'a212', 'a220', 'a148', 'edges', 'a164', 'a108', 'a116', 'a124', 'a228', 'recs244', 'a272'):
        m[k] = []
    m['verts'] = [pack('<3f', 0.0, 1.0, 0.0), pack('<3f', 0.0, -0.0, 0.0)]
    m['polys'] = [pack('<5I3f6f7I', p[0], 0, comp[p[0]], 0xFFFFFFFF, nav_id, *p[1], *p[2], *p[3], p[4], p[5], 0, 0, 0, 0, 0)
                  for p in polys]
    m['a156'] = [pack('<4I', c, c, 0, 0) for c in range(ncomp)]
    m['raw252'] = b'\0\0\0\0'
    m['v236'] = 0
    m['raw240'] = b''
    inf = float('inf')
    m['a256'] = [pack('<I6f6I', n[0], n[1], -inf, n[2], n[3], inf, n[4], n[5], n[6], *n[7]) for n in nodes]
    m['v264'] = len(plist)
    m['rest268'] = b''.join(pack('<I', x) for x in plist)
    data = navmesh.build(m)
    stats = dict(cells=len(cells), polys=len(polys), edges=len(edges), components=ncomp, nodes=len(nodes),
                 shared=sum(1 for e in edges if e[5] not in (-1, None)))
    return data, stats, polys
