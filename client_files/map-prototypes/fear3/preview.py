# Top-down preview of a triangle soup: every triangle projected on X/Z and
# filled, shaded by height (highest surface wins). Pure Python, writes a PNG.
# usage (as a module): render(tris, path, size) with tris [(v0, v1, v2)].
import struct
import zlib


def png(path, w, h, rows):
    raw = b''.join(b'\0' + bytes(r) for r in rows)

    def chunk(t, d):
        c = struct.pack('>I', len(d)) + t + d
        return c + struct.pack('>I', zlib.crc32(t + d) & 0xffffffff)
    open(path, 'wb').write(b'\x89PNG\r\n\x1a\n' + chunk(b'IHDR', struct.pack('>IIBBBBB', w, h, 8, 2, 0, 0, 0))
                           + chunk(b'IDAT', zlib.compress(raw, 6)) + chunk(b'IEND', b''))


def render(tris, path, size=1024, bounds=None, marks=()):
    if bounds is None:
        xs = [v[0] for t in tris for v in t]
        zs = [v[2] for t in tris for v in t]
        bounds = (min(xs), min(zs), max(xs), max(zs))
    x0, z0, x1, z1 = bounds
    scale = (size - 1) / max(x1 - x0, z1 - z0, 1e-6)
    w = int((x1 - x0) * scale) + 1
    h = int((z1 - z0) * scale) + 1
    height = [[None] * w for _ in range(h)]
    ys = [v[1] for t in tris for v in t]
    y_lo, y_hi = min(ys), max(ys)
    for a, b, c in tris:
        pts = [((v[0] - x0) * scale, (z1 - v[2]) * scale, v[1]) for v in (a, b, c)]
        ymax = max(p[2] for p in pts)
        lo_r = max(0, int(min(p[1] for p in pts)))
        hi_r = min(h - 1, int(max(p[1] for p in pts)) + 1)
        for row in range(lo_r, hi_r + 1):
            yc = row + 0.5
            xs = []
            for i in range(3):
                p, q = pts[i], pts[(i + 1) % 3]
                if (p[1] <= yc < q[1]) or (q[1] <= yc < p[1]):
                    xs.append(p[0] + (yc - p[1]) * (q[0] - p[0]) / (q[1] - p[1]))
            if len(xs) < 2:
                continue
            c0 = max(0, int(min(xs)))
            c1 = min(w - 1, int(max(xs)))
            line = height[row]
            for col in range(c0, c1 + 1):
                if line[col] is None or line[col] < ymax:
                    line[col] = ymax
    rows = []
    span = max(y_hi - y_lo, 1e-6)
    for line in height:
        out = bytearray()
        for v in line:
            if v is None:
                out += b'\x10\x10\x18'
            else:
                g = int(40 + 215 * (v - y_lo) / span)
                out += bytes((g, g, min(255, g + 20)))
        rows.append(out)
    for mx, mz, color in marks:
        col = int((mx - x0) * scale)
        row = int((z1 - mz) * scale)
        for dr in range(-3, 4):
            for dc in range(-3, 4):
                r_, c_ = row + dr, col + dc
                if 0 <= r_ < h and 0 <= c_ < w:
                    rows[r_][3 * c_:3 * c_ + 3] = bytes(color)
    png(path, w, h, rows)
    return bounds
