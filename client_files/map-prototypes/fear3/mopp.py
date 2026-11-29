# Havok MOPP code: a box query interpreter (port of the opcode semantics of
# the engine's hkpMoppLongRayVirtualMachine, F.E.A.R. Online Engine.exe
# sub_506840) and the code info that goes with it.
#
# Code info (16 bytes before the code in a F.E.A.R. Online collision shape):
# offset xyz = the shape's minimum corner minus a 0.03 tolerance, w = scale =
# 0xFE0000 / (largest extent + 0.06). A point's root coordinates are
# (p - offset) * scale / 65536: 0..254 "byte units" over the largest axis.
#
# Opcodes (big-endian operands):
#   00            end
#   01..04 x y z  rescale: q = (q - (x, y, z)) * 2^op
#   05 d / 06 dd / 07 ddd       jump forward d bytes after the instruction
#   09 d / 0A dd                primitive id offset += d;  0B dddd  offset = d
#   0C cc         jump to chunk cc (code offset cc * 512); not emitted here
#   0D xxxx       (skipped, 5 bytes)
#   10..12 hi lo j     double cut on X/Y/Z: left child (next) holds coords <= hi,
#                      right child (next + j) holds coords >= lo
#   13..1C hi lo j     the same on diagonal axes (see DIAG)
#   20..22 s j         split: left <= s + 1, right >= s
#   23..25 hi lo LL RR double cut with 16-bit child offsets (left next+LL, right next+RR)
#   26..28 lo hi       bound: nothing below unless the query overlaps [lo, hi]
#   29..2B lo24 hi24   bound in root coordinates (24-bit, /65536)
#   30..4F             terminal: id = op - 0x30 (+ offset)
#   50 i / 51 ii / 52 iii / 53 iiii   terminal with an explicit id (+ offset)
#   60..6B             property values (skipped: 2, 3 or 5 bytes)
import struct

TOLERANCE = 0.03


def code_info(lo, hi):
    extent = max(h - l for h, l in zip(hi, lo)) + 2 * TOLERANCE
    return (lo[0] - TOLERANCE, lo[1] - TOLERANCE, lo[2] - TOLERANCE, float(0xFE0000) / extent)


def to_root(p, info):
    s = info[3] / 65536.0
    return ((p[0] - info[0]) * s, (p[1] - info[1]) * s, (p[2] - info[2]) * s)


# Diagonal cuts 0x13..0x1C: (coefficients, how the byte value maps to the sum)
DIAG = {
    0x13: ((0, 1, 1), lambda a: 2 * a), 0x14: ((0, 1, -1), lambda a: 2 * a - 255),
    0x15: ((1, 0, 1), lambda a: 2 * a), 0x16: ((1, 0, -1), lambda a: 2 * a - 255),
    0x17: ((1, 1, 0), lambda a: 2 * a), 0x18: ((1, -1, 0), lambda a: 2 * a - 255),
    0x19: ((1, 1, 1), lambda a: 3 * a), 0x1A: ((1, 1, -1), lambda a: 3 * (a - 85)),
    0x1B: ((1, -1, 1), lambda a: 3 * (a - 85)), 0x1C: ((1, -1, -1), lambda a: 3 * (a - 170)),
}


def _range(qmin, qmax, coef):
    lo = hi = 0.0
    for c, a, b in zip(coef, qmin, qmax):
        if c > 0:
            lo += a
            hi += b
        elif c < 0:
            lo -= b
            hi -= a
    return lo, hi


def query(code, qmin, qmax, out=None, pc=0, offset=0, S=1.0, O=(0.0, 0.0, 0.0), depth=0):
    """Ids of the primitives whose region the box [qmin, qmax] (root coordinates) may touch."""
    if out is None:
        out = set()
    qmin = [qmin[k] * S - O[k] for k in range(3)] if depth == 0 else list(qmin)
    qmax = [qmax[k] * S - O[k] for k in range(3)] if depth == 0 else list(qmax)
    O = list(O)
    while True:
        op = code[pc]
        if op == 0:
            return out
        if 1 <= op <= 4:
            s = 1 << op
            o = code[pc + 1:pc + 4]
            for k in range(3):
                qmin[k] = (qmin[k] - o[k]) * s
                qmax[k] = (qmax[k] - o[k]) * s
                O[k] = (O[k] + o[k]) * s
            S *= s
            pc += 4
        elif op == 5:
            pc += code[pc + 1] + 2
        elif op == 6:
            pc += (code[pc + 1] << 8 | code[pc + 2]) + 3
        elif op == 7:
            pc += (code[pc + 1] << 16 | code[pc + 2] << 8 | code[pc + 3]) + 4
        elif op == 9:
            offset += code[pc + 1]
            pc += 2
        elif op == 0x0A:
            offset += code[pc + 1] << 8 | code[pc + 2]
            pc += 3
        elif op == 0x0B:
            offset, = struct.unpack_from('>I', code, pc + 1)
            pc += 5
        elif op == 0x0C:
            # jump to a 512-byte chunk of the code (only in chunked codes;
            # the engine also ORs (chunk << 8) & a shape mask into the key)
            pc = (code[pc + 1] << 8 | code[pc + 2]) << 9
        elif op == 0x0D:
            pc += 5
        elif 0x10 <= op <= 0x1C or 0x20 <= op <= 0x25:
            if 0x10 <= op <= 0x12 or 0x23 <= op <= 0x25:
                axis = op - 0x10 if op <= 0x12 else op - 0x23
                lo_v, hi_v = qmin[axis], qmax[axis]
                hi_c, lo_c = code[pc + 1], code[pc + 2]
            elif 0x13 <= op <= 0x1C:
                coef, f = DIAG[op]
                lo_v, hi_v = _range(qmin, qmax, coef)
                hi_c, lo_c = f(code[pc + 1]), f(code[pc + 2])
            else:
                axis = op - 0x20
                lo_v, hi_v = qmin[axis], qmax[axis]
                lo_c = code[pc + 1]
                hi_c = lo_c + 1
            if op <= 0x1C:
                nxt = pc + 4
                left, right = nxt, nxt + code[pc + 3]
            elif op <= 0x22:
                nxt = pc + 3
                left, right = nxt, nxt + code[pc + 2]
            else:
                nxt = pc + 7
                left = nxt + (code[pc + 3] << 8 | code[pc + 4])
                right = nxt + (code[pc + 5] << 8 | code[pc + 6])
            go_left = lo_v <= hi_c
            go_right = hi_v >= lo_c
            if go_left and go_right:
                query(code, qmin, qmax, out, left, offset, S, tuple(O), depth + 1)
                pc = right
            elif go_left:
                pc = left
            elif go_right:
                pc = right
            else:
                return out
        elif 0x26 <= op <= 0x28:
            axis = op - 0x26
            if qmax[axis] < code[pc + 1] or qmin[axis] > code[pc + 2]:
                return out
            pc += 3
        elif 0x29 <= op <= 0x2B:
            axis = op - 0x29
            lo24 = code[pc + 1] << 16 | code[pc + 2] << 8 | code[pc + 3]
            hi24 = code[pc + 4] << 16 | code[pc + 5] << 8 | code[pc + 6]
            lo_c = lo24 / 65536.0 * S - O[axis]
            hi_c = hi24 / 65536.0 * S - O[axis]
            if qmax[axis] < lo_c or qmin[axis] > hi_c:
                return out
            pc += 7
        elif 0x30 <= op <= 0x4F:
            out.add(op - 0x30 + offset)
            return out
        elif 0x50 <= op <= 0x53:
            n = op - 0x4F
            v = 0
            for i in range(n):
                v = v << 8 | code[pc + 1 + i]
            out.add(v + offset)
            return out
        elif 0x60 <= op <= 0x63:
            pc += 2
        elif 0x64 <= op <= 0x67:
            pc += 3
        elif 0x68 <= op <= 0x6B:
            pc += 5
        else:
            raise ValueError('unknown MOPP opcode %#x at %d' % (op, pc))


def check(code, info, verts, tris, sample=None):
    """Every triangle must be found by a query of its own box. Returns the misses."""
    misses = []
    ids = range(len(tris)) if sample is None else sample
    for t in ids:
        pts = [to_root(verts[i], info) for i in tris[t]]
        qmin = [min(p[k] for p in pts) for k in range(3)]
        qmax = [max(p[k] for p in pts) for k in range(3)]
        if t not in query(code, qmin, qmax):
            misses.append(t)
    return misses


# ------------------------------------------------------------------ encoder
# A plain bounding-volume tree in MOPP opcodes: each node splits its
# triangles at the median of the widest axis with a double cut (left child:
# coordinates <= hi, right child: >= lo, both rounded outwards, so every
# triangle is reachable by any query that touches its box); a node whose
# triangles fill only part of its frame zooms in first (rescale), so deep
# nodes keep 8-bit precision; a leaf is one terminal. Only opcodes whose
# meaning was checked against the engine's interpreter are used.

def _term(i):
    if i < 32:
        return bytes((0x30 + i,))
    for n, op in ((1, 0x50), (2, 0x51), (3, 0x52), (4, 0x53)):
        if i < 1 << (8 * n):
            return bytes((op,)) + i.to_bytes(n, 'big')
    raise ValueError('id too large')


def encode(boxes, ids=None, slack=6):
    """boxes: per primitive (min3, max3) in root coordinates (0..254). Returns the code.

    Each node knows the range per axis its ancestors already guarantee (g);
    where its own box is narrower by more than `slack` units it adds a bound
    (0x26..0x28), so queries in empty space stop early."""
    import math
    import sys as _sys
    _sys.setrecursionlimit(max(_sys.getrecursionlimit(), 20000))
    if ids is None:
        ids = list(range(len(boxes)))

    def build(items, S, O, g):
        # items: (id, bmin, bmax) in root coordinates; frame: b = v * S - O;
        # g: per axis [lo, hi] already guaranteed, in this frame
        lo = [min(it[1][k] for it in items) * S - O[k] for k in range(3)]
        hi = [max(it[2][k] for it in items) * S - O[k] for k in range(3)]
        out = bytearray()
        g = [list(x) for x in g]
        span = max(hi[k] - lo[k] for k in range(3))
        n = 0
        for cand in (4, 3, 2, 1):
            if span * (1 << cand) <= 250:
                n = cand
                break
        if n:
            o = [max(0, int(math.floor(lo[k]))) for k in range(3)]
            if all((hi[k] - o[k]) * (1 << n) <= 254 for k in range(3)):
                out += bytes((n, o[0], o[1], o[2]))
                f = 1 << n
                S = S * f
                O = [(O[k] + o[k]) * f for k in range(3)]
                lo = [(lo[k] - o[k]) * f for k in range(3)]
                hi = [(hi[k] - o[k]) * f for k in range(3)]
                g = [[(g[k][0] - o[k]) * f, (g[k][1] - o[k]) * f] for k in range(3)]
        for k in range(3):
            blo = max(0, int(math.floor(lo[k])))
            bhi = min(255, int(math.ceil(hi[k])))
            if blo - g[k][0] > slack or g[k][1] - bhi > slack:
                out += bytes((0x26 + k, blo, bhi))
                g[k] = [blo, bhi]
        if len(items) == 1:
            return bytes(out) + _term(items[0][0])
        axis = max(range(3), key=lambda k: hi[k] - lo[k])
        items.sort(key=lambda it: it[1][axis] + it[2][axis])
        mid = len(items) // 2
        left, right = items[:mid], items[mid:]
        cut_hi = min(255, int(math.ceil(max(it[2][axis] for it in left) * S - O[axis])))
        cut_lo = max(0, int(math.floor(min(it[1][axis] for it in right) * S - O[axis])))
        gl = [list(x) for x in g]
        gr = [list(x) for x in g]
        gl[axis][1] = min(gl[axis][1], cut_hi)
        gr[axis][0] = max(gr[axis][0], cut_lo)
        lcode = build(left, S, O, gl)
        rcode = build(right, S, O, gr)
        if len(lcode) <= 255:
            out += bytes((0x10 + axis, cut_hi, cut_lo, len(lcode))) + lcode + rcode
        else:
            j = len(rcode)
            if j >= 1 << 24:
                raise ValueError('subtree too large for a 24-bit jump')
            out += bytes((0x10 + axis, cut_hi, cut_lo, 4, 0x07)) + j.to_bytes(3, 'big') + rcode + lcode
        return bytes(out)

    items = [(i, tuple(b[0]), tuple(b[1])) for i, b in zip(ids, boxes)]
    return build(items, 1.0, [0.0, 0.0, 0.0], [[0, 255], [0, 255], [0, 255]])


def encode_mesh(verts, tris, info=None):
    """Code info and code for a triangle mesh (metres)."""
    if info is None:
        lo = [min(v[k] for v in verts) for k in range(3)]
        hi = [max(v[k] for v in verts) for k in range(3)]
        info = code_info(lo, hi)
    boxes = []
    for t in tris:
        pts = [to_root(verts[i], info) for i in t]
        boxes.append(([min(p[k] for p in pts) for k in range(3)], [max(p[k] for p in pts) for k in range(3)]))
    return info, encode(boxes)
