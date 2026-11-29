# Soul King soldier spots for a converted level: "<level> x y z" lines for
# Game\soulking.txt (see the proxy's Soul King module). Spots are nav mesh
# polygon centres in the pieces of the mesh that hold a start point (so the
# soldiers stand where the players can get to), spread out by
# farthest-point sampling.
# usage: navspots.py <out folder> <name> [count]
import math
import os
import struct
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import navmesh  # noqa: E402

MIN_AREA = 120.0 * 120.0  # cm2: small polygons are skipped


def lt_strings(d, o, n):
    out = []
    for _ in range(n):
        ln, = struct.unpack_from('<H', d, o)
        out.append(d[o + 2:o + 2 + ln].decode('latin1'))
        o += 2 + ln
    return out, o


def start_points(path):
    d = open(path, 'rb').read()
    n, = struct.unpack_from('<I', d, 8)
    o, pts = 12, []
    for _ in range(n):
        (cls, _), o = lt_strings(d, o, 2)
        p = struct.unpack_from('<I3f', d, o)[1:]
        o += 28
        if cls == 'GameStartPoint':
            pts.append(p)
    return pts


def spots(out, name, count=40):
    wld = open(os.path.join(out, name + '.wld'), 'rb').read()
    ents, _ = navmesh.blind_entries(wld)
    m = navmesh.parse(next(d for s, t, d in ents if t == navmesh.BLIND_NAVMESH))
    P = [struct.unpack('<5I3f6f7I', p) for p in m['polys']]
    # stock start points float above the floor (Kill House: 2.3 m); NAVSPOTS_DROP (cm) lowers them so
    # the nearest polygon is the floor, not a roof or ledge piece
    drop = float(os.environ.get('NAVSPOTS_DROP', '0'))
    starts = [(p[0], p[1] - drop, p[2]) for p in start_points(os.path.join(out, name + '.wldsrvr'))]

    def nearest(p):
        return min(P, key=lambda q: (q[5] - p[0]) ** 2 + (q[7] - p[2]) ** 2 + 4 * (q[6] - p[1]) ** 2)
    comps = {nearest(s)[2] for s in starts}
    cands = [p for p in P if p[2] in comps and (p[11] - p[8]) * (p[13] - p[10]) >= MIN_AREA]
    chosen = []
    if cands:
        chosen.append(max(cands, key=lambda p: (p[11] - p[8]) * (p[13] - p[10])))
        dist = [math.dist((p[5], p[7]), (chosen[0][5], chosen[0][7])) for p in cands]
        while len(chosen) < min(count, len(cands)):
            k = max(range(len(cands)), key=lambda i: dist[i])
            chosen.append(cands[k])
            dist = [min(dist[i], math.dist((cands[i][5], cands[i][7]), (cands[k][5], cands[k][7]))) for i in range(len(cands))]
    return ['%s %.1f %.1f %.1f' % (name, p[5], p[6] + 2.0, p[7]) for p in chosen], len(comps), len(cands)


if __name__ == '__main__':
    lines, comps, cands = spots(sys.argv[1], sys.argv[2], int(sys.argv[3]) if len(sys.argv) > 3 else 40)
    sys.stderr.write('%d spots from %d candidate polygons in %d piece(s)\n' % (len(lines), cands, comps))
    print('\n'.join(lines))
