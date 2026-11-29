# F.E.A.R. 3 textures (.tif in the packs: a tagged header, then "d" + size +
# the image data of all mips, top mip first) -> F.E.A.R. Online .tex
# ("TEXR", 1, 0x00020100, then a DDS file).
#
# Header fields (name, 0, type padded to 4 bytes, count, value): mode
# (fourcc, stored reversed: "1TXD" = DXT1), width, height, depth, flags,
# frames, mips, row/slice/frame/image pitch, platform.
import struct

import numpy as np

DDS_FLAGS = 0x1 | 0x2 | 0x4 | 0x1000 | 0x20000 | 0x80000  # caps height width pixelformat mipmapcount linearsize


def read_tif(data):
    """(info dict, image bytes) of a F.E.A.R. 3 texture."""
    assert data[0] == 0x66 and struct.unpack_from('<I', data, 1)[0] == len(data), data[:8]  # 'f' + file size
    info = {}
    o = data.index(b'bitmap\0')
    o = data.index(b'mode\0', o)
    while True:
        # name, 0, type text padded with zeros to 4 bytes, count byte, value
        end = data.index(b'\0', o)
        name = data[o:end].decode('latin1')
        kind = data[end + 1:end + 5].rstrip(b'\0')
        count = data[end + 5]
        o = end + 6
        assert count == 1, (name, count)
        if kind == b'ccf':
            info[name] = data[o:o + 4][::-1]
        elif kind in (b'4i', b'4iu'):
            info[name] = struct.unpack_from('<I', data, o)[0]
        else:
            raise ValueError('field %s kind %r' % (name, kind))
        o += 4
        if name == 'platform':
            break
    # the image is the last record: "d", u32 size (+5), data; other records
    # ("e" user data, small "d" blocks) may come before it
    n = info['image_pitch']
    at = len(data) - n - 5
    assert at >= o and data[at:at + 1] == b'd' and struct.unpack_from('<I', data, at + 1)[0] == n + 5, (at, data[at:at + 5])
    img = data[at + 5:]
    # cube maps (frames 6) and volumes (depth > 1): keep the first face or
    # slice only, so the data matches the plain 2D header written for it
    single = _chain_size(info['mode'], info['width'], info['height'], max(1, info['mips']))
    if single and len(img) > single and (info.get('frames', 1) > 1 or info.get('depth', 1) > 1):
        img = img[:single]
    return info, img


def _chain_size(mode, w, h, mips):
    bb = block_bytes(mode)
    total = 0
    for k in range(mips):
        lw, lh = max(1, w >> k), max(1, h >> k)
        if bb:
            total += max(1, (lw + 3) // 4) * max(1, (lh + 3) // 4) * bb
        elif mode == b'8888':
            total += lw * lh * 4
        elif mode == b'\0\0L8':
            total += lw * lh
        else:
            return 0
    return total


def block_bytes(mode):
    return {b'DXT1': 8, b'DXT3': 16, b'DXT5': 16}.get(mode)


def dds(info, img):
    mode = info['mode']
    w, h, mips = info['width'], info['height'], max(1, info['mips'])
    if block_bytes(mode):
        linear = max(1, (w + 3) // 4) * max(1, (h + 3) // 4) * block_bytes(mode)
        pf = struct.pack('<2I4s5I', 32, 0x4, mode, 0, 0, 0, 0, 0)
    elif mode == b'8888':
        linear = w * 4
        pf = struct.pack('<2I4s5I', 32, 0x41, b'\0\0\0\0', 32, 0xFF0000, 0xFF00, 0xFF, 0xFF000000)
    elif mode == b'\0\0L8':
        linear = w
        pf = struct.pack('<2I4s5I', 32, 0x20000, b'\0\0\0\0', 8, 0xFF, 0, 0, 0)
    else:
        raise ValueError('texture mode %r' % mode)
    caps = 0x1000 | (0x400008 if mips > 1 else 0)
    head = b'DDS ' + struct.pack('<7I', 124, DDS_FLAGS, h, w, linear, 0, mips) + b'\0' * 44 + pf + struct.pack('<4I', caps, 0, 0, 0) + b'\0' * 4
    return head + img


def tex(info, img):
    return b'TEXR' + struct.pack('<I', 1) + bytes((0, 1, 2, 0)) + dds(info, img)


def _c565(c):
    r = ((c >> 11) & 31) * 255 // 31
    g = ((c >> 5) & 63) * 255 // 63
    b = (c & 31) * 255 // 31
    return np.stack([r, g, b], -1).astype(np.int32)


def decode(mode, w, h, img):
    """RGBA uint8 array of the top mip (DXT1/3/5, 8888, L8)."""
    if mode == b'8888':
        a = np.frombuffer(img[:w * h * 4], np.uint8).reshape(h, w, 4)
        return a[..., [2, 1, 0, 3]]
    if mode == b'\0\0L8':
        a = np.frombuffer(img[:w * h], np.uint8).reshape(h, w)
        return np.stack([a, a, a, np.full_like(a, 255)], -1)
    bb = block_bytes(mode)
    bw, bh = max(1, (w + 3) // 4), max(1, (h + 3) // 4)
    raw = np.frombuffer(img[:bw * bh * bb], np.uint8).reshape(bw * bh, bb)
    col = raw[:, bb - 8:]
    c0 = col[:, 0].astype(np.int32) | (col[:, 1].astype(np.int32) << 8)
    c1 = col[:, 2].astype(np.int32) | (col[:, 3].astype(np.int32) << 8)
    p0, p1 = _c565(c0), _c565(c1)
    four = (c0 > c1) | (mode != b'DXT1')
    p2 = np.where(four[:, None], (2 * p0 + p1) // 3, (p0 + p1) // 2)
    p3 = np.where(four[:, None], (p0 + 2 * p1) // 3, 0)
    pal = np.stack([p0, p1, p2, p3], 1)  # n,4,3
    bits = col[:, 4:8].astype(np.uint32)
    idx = bits[:, 0] | (bits[:, 1] << 8) | (bits[:, 2] << 16) | (bits[:, 3] << 24)
    sel = np.stack([(idx >> (2 * i)) & 3 for i in range(16)], 1)  # n,16
    rgb = np.take_along_axis(pal, sel[:, :, None].astype(np.int64).repeat(3, 2), 1)
    alpha = np.full((len(raw), 16), 255, np.int32)
    if mode == b'DXT1':
        alpha = np.where((~four[:, None]) & (sel == 3), 0, 255)
    elif mode == b'DXT3':
        a = raw[:, :8]
        nib = np.stack([(a[:, i // 2] >> (4 * (i % 2))) & 15 for i in range(16)], 1)
        alpha = nib.astype(np.int32) * 17
    elif mode == b'DXT5':
        a0, a1 = raw[:, 0].astype(np.int32), raw[:, 1].astype(np.int32)
        ab = raw[:, 2:8].astype(np.uint64)
        abits = sum(ab[:, i] << np.uint64(8 * i) for i in range(6))
        asel = np.stack([((abits >> np.uint64(3 * i)) & np.uint64(7)).astype(np.int32) for i in range(16)], 1)
        eight = a0 > a1
        tab = []
        for k in range(8):
            if k == 0:
                v = a0
            elif k == 1:
                v = a1
            else:
                v8 = ((8 - k) * a0 + (k - 1) * a1) // 7
                v6 = np.where(k <= 5, ((6 - k) * a0 + (k - 1) * a1) // 5, 0 if k == 6 else 255) if k < 8 else 0
                if k == 6:
                    v6 = np.zeros_like(a0)
                elif k == 7:
                    v6 = np.full_like(a0, 255)
                v = np.where(eight, v8, v6)
            tab.append(v)
        tab = np.stack(tab, 1)
        alpha = np.take_along_axis(tab, asel, 1)
    out = np.concatenate([rgb, alpha[:, :, None]], 2).astype(np.uint8)  # n,16,4
    out = out.reshape(bh, bw, 4, 4, 4).transpose(0, 2, 1, 3, 4).reshape(bh * 4, bw * 4, 4)
    return out[:h, :w]


def encode_dxt1(rgb):
    """DXT1 blocks of an RGB image (h, w multiples of 4): per block the two
    colours at the ends of the block's bounding box, four-colour mode."""
    h, w = rgb.shape[:2]
    blk = rgb.reshape(h // 4, 4, w // 4, 4, 3).transpose(0, 2, 1, 3, 4).reshape(-1, 16, 3).astype(np.int32)
    lo, hi = blk.min(1), blk.max(1)

    def to565(c):
        return ((c[:, 0] * 31 + 127) // 255 << 11) | ((c[:, 1] * 63 + 127) // 255 << 5) | ((c[:, 2] * 31 + 127) // 255)
    c0, c1 = to565(hi), to565(lo)
    swap = c0 < c1
    c0, c1 = np.where(swap, c1, c0), np.where(swap, c0, c1)
    same = c0 == c1
    c0 = np.where(same & (c0 < 0xFFFF), c0 + 1, c0)  # keep c0 > c1 (four-colour mode)
    c1 = np.where(same & (c0 == c1), c1 - 1, c1)
    p0, p1 = _c565(c0), _c565(c1)
    pal = np.stack([p0, p1, (2 * p0 + p1) // 3, (p0 + 2 * p1) // 3], 1)  # n,4,3
    dist = ((blk[:, :, None, :] - pal[:, None, :, :]) ** 2).sum(3)
    sel = dist.argmin(2).astype(np.uint32)
    bits = np.zeros(len(blk), np.uint32)
    for i in range(16):
        bits |= sel[:, i] << np.uint32(2 * i)
    out = np.zeros((len(blk), 8), np.uint8)
    out[:, 0], out[:, 1] = c0 & 255, c0 >> 8
    out[:, 2], out[:, 3] = c1 & 255, c1 >> 8
    for i in range(4):
        out[:, 4 + i] = (bits >> np.uint32(8 * i)) & 255
    return out.tobytes()


def tex_dxt1(rgb, mips):
    """F.E.A.R. Online .tex (DXT1, with mips) of an RGB image."""
    from PIL import Image
    h, w = rgb.shape[:2]
    data = b''
    im = Image.fromarray(rgb)
    n = 0
    for n in range(mips):
        lw, lh = max(4, w >> n), max(4, h >> n)
        data += encode_dxt1(np.asarray(im.resize((lw, lh), Image.LANCZOS)) if n else rgb)
    return tex(dict(mode=b'DXT1', width=w, height=h, mips=mips), data)


def _scale565(c, f):
    r, g, b = (c >> 11) & 31, (c >> 5) & 63, c & 31
    return (int(r * f + 0.5) << 11) | (int(g * f + 0.5) << 5) | int(b * f + 0.5)


def dimmed(info, img, factor, drop=1):
    """(info, image) of a darker, smaller copy of a texture: the top `drop`
    mips are left out and every colour is scaled by `factor` (block formats:
    the two end colours of each block, which scales all its colours)."""
    mode, w, h, mips = info['mode'], info['width'], info['height'], max(1, info['mips'])
    drop = min(drop, mips - 1)
    bb = block_bytes(mode)

    def level_size(lw, lh):
        if bb:
            return max(1, (lw + 3) // 4) * max(1, (lh + 3) // 4) * bb
        return lw * lh * (4 if mode == b'8888' else 1)
    o = 0
    for k in range(drop):
        o += level_size(max(1, w >> k), max(1, h >> k))
    data = bytearray(img[o:])
    if bb:
        base = 0 if mode == b'DXT1' else 8
        for p in range(0, len(data) - bb + 1, bb):
            c0, c1 = struct.unpack_from('<2H', data, p + base)
            n0, n1 = _scale565(c0, factor), _scale565(c1, factor)
            if mode == b'DXT1' and c0 > c1 and n0 <= n1:
                n0 = n1 + 1 if n1 < 0xFFFF else n0  # keep the four-colour mode
                if n0 <= n1:
                    n1 = n0 - 1
            struct.pack_into('<2H', data, p + base, n0, n1)
    elif mode == b'8888':
        a = np.frombuffer(bytes(data), np.uint8).reshape(-1, 4).copy()
        a[:, :3] = (a[:, :3] * factor).astype(np.uint8)
        data = bytearray(a.tobytes())
    else:
        a = np.frombuffer(bytes(data), np.uint8)
        data = bytearray((a * factor).astype(np.uint8).tobytes())
    new = dict(info, width=max(1, w >> drop), height=max(1, h >> drop), mips=mips - drop)
    return new, bytes(data)
