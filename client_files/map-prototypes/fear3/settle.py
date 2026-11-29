# Props that F.E.A.R. 3's physics drops onto the floor when the level starts.
#
# Movable props (templates under objects/gameobjects/environment: tables,
# barrels, crates, carts) are placed by the designers a little above whatever
# they stand on and fall onto it once the level runs. F.E.A.R. Online gets them
# as fixed geometry, so they hung in the air: Lockdown's laundry tables 60 cm
# above the floor. Each such prop is moved straight down onto the collision
# under it, lowest first, so a prop standing on another lands on it.
import numpy as np

import world

PROP_TEMPLATES = ('/objects/gameobjects/environment/',)
# only free-standing things: the same templates hold wall-mounted ones (light cages, fuse boxes,
# levers, signs) whose gap to the floor is meant
PROP_WORDS = ('table', 'barrel', 'bed_', 'matress', 'mattress', 'cart', 'garbage', 'trash', 'crate', 'chair', 'bench',
              'bucket', 'cone', 'pallet', 'drum', 'tire', 'desk', 'stool', 'cooler', 'toolbox', 'can_', 'bin_')
FIXED_WORDS = ('wall', 'light', 'lamp', 'sign', 'decal', 'lever', 'cover', 'pipe', 'hanging', 'ceiling', 'shelf')
MAX_DROP = 1.5   # m: a larger gap is taken as meant (a shelf, a hanging prop): left alone
MIN_DROP = 0.01  # m
MAX_SIZE = 4.0   # m: larger objects are scenery, never moved
CELL = 2.0       # m: grid of the triangle lookup


def is_prop(parent, model=None):
    p = (parent or '').lower().replace(chr(92), '/')
    leaf = (model or '').lower().replace(chr(92), '/').rsplit('/', 1)[-1]
    return (any(t in p for t in PROP_TEMPLATES) and any(w in leaf for w in PROP_WORDS)
            and not any(w in leaf for w in FIXED_WORDS))


class Floors:
    """Collision triangles in a grid on x/z, for 'highest surface under a point' queries."""

    def __init__(self):
        self.cells = {}
        self.tris = []

    def add(self, tris):
        for tri in tris:
            a = np.array(tri, np.float64)
            n = np.cross(a[1] - a[0], a[2] - a[0])
            if abs(n[1]) < 1e-9:
                continue  # vertical: never under a point
            k = len(self.tris)
            self.tris.append(a)
            x0, z0 = int(np.floor(a[:, 0].min() / CELL)), int(np.floor(a[:, 2].min() / CELL))
            x1, z1 = int(np.floor(a[:, 0].max() / CELL)), int(np.floor(a[:, 2].max() / CELL))
            for i in range(x0, x1 + 1):
                for j in range(z0, z1 + 1):
                    self.cells.setdefault((i, j), []).append(k)

    def under(self, x, y, z, reach=0.10):
        """Highest surface at (x, z) at or below y + reach, or None (reach: a prop sunk a little into
        its floor finds that floor, not one further down)."""
        best = None
        for k in self.cells.get((int(np.floor(x / CELL)), int(np.floor(z / CELL))), ()):
            a, b, c = self.tris[k]
            d = (b[0] - a[0]) * (c[2] - a[2]) - (c[0] - a[0]) * (b[2] - a[2])
            if abs(d) < 1e-12:
                continue
            u = ((x - a[0]) * (c[2] - a[2]) - (c[0] - a[0]) * (z - a[2])) / d
            v = ((b[0] - a[0]) * (z - a[2]) - (x - a[0]) * (b[2] - a[2])) / d
            if u < -1e-6 or v < -1e-6 or u + v > 1 + 1e-6:
                continue
            h = a[1] + u * (b[1] - a[1]) + v * (c[1] - a[1])
            if h <= y + reach and (best is None or h > best):
                best = h
        return best


def settle(level, objs, collide, report=None):
    """objs with movable props moved down onto what is under them. collide(objects) -> world triangles.
    report: list to append (name, model, drop m) to."""
    props, fixed = [], []
    for i, o in enumerate(objs):
        (props if is_prop(o[5], o[1]) and o[2] else fixed).append(i)
    floors = Floors()
    floors.add(collide([objs[i] for i in fixed]))
    out = list(objs)
    shapes = []
    for i in props:
        tris = collide([objs[i]])
        if not tris:
            continue
        pts = np.array(tris, np.float64).reshape(-1, 3)
        lo, hi = pts.min(0), pts.max(0)
        shapes.append((lo[1], i, pts, lo, hi))
    shapes.sort(key=lambda s: s[0])
    for _, i, pts, lo, hi in shapes:
        name, model, phys, pos, rot, parent = objs[i]
        if (hi - lo).max() > MAX_SIZE:
            floors.add(collide([objs[i]]))
            continue
        # the prop's lowest points (within 3 cm of its bottom, or its footprint's corners and centre
        # when it is one flat plate) are dropped until the first one meets a surface
        low = pts[pts[:, 1] < lo[1] + 0.03]
        cx, cz = (lo[0] + hi[0]) / 2, (lo[2] + hi[2]) / 2
        samples = list(low[:: max(1, len(low) // 24)])
        samples += [np.array([cx, lo[1], cz])]
        drop = None
        for p in samples:
            # inset a little so a sample on the prop's own edge still finds the floor beneath it
            x = p[0] + np.sign(cx - p[0]) * 0.01
            z = p[2] + np.sign(cz - p[2]) * 0.01
            h = floors.under(x, p[1], z)
            if h is None:
                continue
            gap = p[1] - h
            drop = gap if drop is None else min(drop, gap)
        if drop is not None and MIN_DROP < drop <= MAX_DROP:
            pos = (pos[0], pos[1] - drop, pos[2])
            out[i] = (name, model, phys, pos, rot, parent)
            if report is not None:
                report.append((name, model, drop))
        floors.add(collide([out[i]]))
    return out


def collider(level):
    cache = {}

    def collide(objects):
        return world.collision(level, objects, cache)[0]
    return collide
