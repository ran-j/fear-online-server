# F.E.A.R. 3 "Lzd" block decompressor (Despair engine), after the game's own
# code (F.E.A.R. 3 dev.exe: sub_45C1B0 block, sub_463040 Huffman table,
# sub_463200 long codes, sub_45BDF0 token loop).
#
# A block: [n][n+1 leaf symbols][n tree bytes] then, as big-endian 32-bit
# words read low bit first: token count, output size, offset of the literal
# bytes from the start of the block, and the Huffman-coded tokens.
# A token byte t:
#   00xxxxxx  t+3 literal bytes
#   01xxxxxx  match, length (t & 63) + 6, then a symbol: the distance
#   10xxxxxx  match, distance t & 63, then a symbol: length - 6
#   11xxxxxx  then a symbol s: distance ((t << 8) | s) & 0x3FFF, then a symbol: length - 6
# and after the last token one more symbol: that many literal bytes.
# Matches are copied the way the game copies them: 8 bytes at a time as two
# 32-bit moves, then the rest byte by byte.
import struct
import sys

sys.setrecursionlimit(10000)


class BadBlock(Exception):
    pass


def decompress(src, out_size):
    if len(src) == out_size:
        return bytes(src)
    n = src[0]
    a1 = 1  # base of the table bytes
    fast_val = [0] * 1024
    fast_bits = [0] * 1024
    left = [0] * 512
    right = [0] * 512

    def build(a2, a3, node, count, depth, code):
        while True:
            if depth == 10:
                fast_val[code] = node
                fast_bits[code] = 10
            v19 = src[a1 + a2]
            if v19:
                left[node] = node - 1
                leaf = build(a2 + 1, a3, node - 1, v19, depth + 1, code)
            else:
                sym = src[a1 + a3]
                leaf = a3 + 1
                left[node] = sym
                if depth < 10:
                    for c in range(code, 0x400, 1 << (depth + 1)):
                        fast_val[c] = sym
                        fast_bits[c] = depth + 1
            code1 = (1 << depth) | code
            if count - v19 <= 1:
                sym = src[a1 + leaf]
                right[node] = sym
                if depth < 10:
                    for c in range(code1, 0x400, 1 << (depth + 1)):
                        fast_val[c] = sym
                        fast_bits[c] = depth + 1
                return leaf + 1
            nxt = node - v19 - 1
            right[node] = nxt
            a2, a3, node, count, depth, code = v19 + a2 + 1, leaf, nxt, count - v19 - 1, depth + 1, code1

    build(n + 1, 0, n + 255, n, 0, 0)
    pos = 1 + 2 * n + 1  # the bit stream
    words = (len(src) - pos) >> 2
    state = [0, 0, 0]  # buffer, bits in it, next word

    def refill():
        w, = struct.unpack_from('>I', src, pos + 4 * state[2])
        state[2] += 1
        state[0] |= w << state[1]
        state[1] += 32

    def need():
        if state[1] <= 32 and state[2] < words:
            refill()

    if words:
        refill()
        if words > 1:
            refill()

    def take32():
        need()
        v = state[0] & 0xffffffff
        state[0] >>= 32
        state[1] -= 32
        return v

    tokens = take32()
    size = take32()
    lit = take32()
    need()
    if size != out_size:
        raise BadBlock('block says %d bytes, expected %d' % (size, out_size))

    def sym():
        v = fast_val[state[0] & 0x3ff]
        if v < 0x100:
            bits = fast_bits[state[0] & 0x3ff]
            need()
            state[0] >>= bits
            state[1] -= bits
            return v
        need()
        state[0] >>= 10
        state[1] -= 10
        while v > 0xff:
            need()
            bit = state[0] & 1
            state[0] >>= 1
            state[1] -= 1
            v = right[v] if bit else left[v]
        return v

    out = bytearray(size + 16)
    d = 0

    def match(dist, length):
        nonlocal d
        s = d - dist
        if s < 0:
            raise BadBlock('match before the start of the block')
        q = d
        k = length >> 3
        for _ in range(k):
            out[q:q + 4] = out[s:s + 4]
            out[q + 4:q + 8] = out[s + 4:s + 8]
            q += 8
            s += 8
        for _ in range(length - 8 * k):
            out[q] = out[s]
            q += 1
            s += 1
        d += length

    for _ in range(tokens):
        t = sym()
        kind = t & 0xc0
        if kind == 0:
            ln = t + 3
            out[d:d + ln] = src[lit:lit + ln]
            lit += ln
            d += ln
        elif kind == 0xc0:
            s2 = sym()
            dist = ((t << 8) | s2) & 0x3fff
            match(dist, sym() + 6)
        elif kind == 0x80:
            match(t & 0x3f, sym() + 6)
        else:
            ln = (t & 0x3f) + 6
            match(sym(), ln)
        if d > size:
            raise BadBlock('output overran the block')
    t = sym()
    if t & 0xc0:
        raise BadBlock('bad final token')
    out[d:d + t] = src[lit:lit + t]
    d += t
    if d != size:
        raise BadBlock('decoded %d of %d bytes' % (d, size))
    return bytes(out[:size])


STREAM_MAGIC = 0xC5735A11


def unpack_file(data, size):
    """One packed file of a .dsPack: a single block, or a chunked stream."""
    if len(data) >= 32 and struct.unpack_from('>I', data, 4)[0] == STREAM_MAGIC:
        _, _, chunks, total, _, chunk_size, table, _ = struct.unpack_from('>8I', data, 0)
        if total != size:
            raise BadBlock('stream says %d bytes, expected %d' % (total, size))
        out = []
        left = total
        for i in range(chunks):
            off, ln, _ = struct.unpack_from('>3I', data, 32 + 12 * i)
            want = min(chunk_size, left)
            out.append(decompress(data[off:off + ln], want))
            left -= want
        return b''.join(out)
    return decompress(data, size)
