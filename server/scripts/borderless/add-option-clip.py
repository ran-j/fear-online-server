# Interface\GameFlash\Common\OptionPopup.gfx: a second tick box on the video
# options panel, with its label.
#
# The panel is sprite 123: "Resolution" label and drop list on row 1 with the
# "Full Screen" tick box (b_Check, sprite 99) and its label (edit text 95) to
# the right, the gamma slider on row 2, the auto-detect button on row 3.
# Added on row 3, in the label column and the control column:
#   - edit text 191 "Borderless Window" (a copy of the "Resolution" label, 100,
#     with wider bounds), placed at 480,1620 twips, depth 124
#   - sprite 99 again as "b_Borderless" at 4960,1480, scale 1.125, depth 125
# Both depths are under the resolution drop list (130), which opens over row 3.
# The menu code (Common.Option.VideoOptionPanel in main.gfx and mp.gfx) wires
# the new tick box up. Everything else in the file is copied byte for byte.
#
# usage: add-option-clip.py <live OptionPopup.gfx> <out>
import hashlib
import struct
import sys

LIVE_MD5 = 'a11d1c3ac1619e095e803723cb0db09c'
PANEL = 123
CHECK_SPRITE = 99
LABEL_TEMPLATE = 100
NEW_TEXT_ID = 191
OLD_TEXT = b'#Z_Resolution'
NEW_TEXT = b'Borderless Window'


class Bits:
    def __init__(self):
        self.bits = []

    def put(self, value, n):
        for i in range(n - 1, -1, -1):
            self.bits.append((value >> i) & 1)

    def bytes(self):
        b = self.bits + [0] * (-len(self.bits) % 8)
        return bytes(int(''.join(map(str, b[i:i + 8])), 2) for i in range(0, len(b), 8))


def read_rect(data, o):
    n = data[o] >> 3
    total = 5 + 4 * n
    size = (total + 7) // 8
    v = int.from_bytes(data[o:o + size], 'big') >> (size * 8 - total)
    vals = []
    for k in range(4):
        x = (v >> (n * (3 - k))) & ((1 << n) - 1)
        if x >> (n - 1):
            x -= 1 << n
        vals.append(x)
    return vals, size  # xmin, xmax, ymin, ymax


def rect(xmin, xmax, ymin, ymax, n):
    b = Bits()
    b.put(n, 5)
    for v in (xmin, xmax, ymin, ymax):
        b.put(v & ((1 << n) - 1), n)
    return b.bytes()


def matrix(tx, ty, scale=None):
    b = Bits()
    if scale is None:
        b.put(0, 1)
    else:
        f = int(round(scale * 65536))
        n = f.bit_length() + 1
        b.put(1, 1)
        b.put(n, 5)
        b.put(f, n)
        b.put(f, n)
    b.put(0, 1)  # no rotation
    n = max(tx.bit_length(), ty.bit_length()) + 1
    b.put(n, 5)
    b.put(tx, n)
    b.put(ty, n)
    return b.bytes()


def tag(code, body, long_form=False):
    if len(body) >= 0x3F or long_form:
        return struct.pack('<HI', code << 6 | 0x3F, len(body)) + body
    return struct.pack('<H', code << 6 | len(body)) + body


def tags(data, o, end):
    while o < end:
        h = struct.unpack_from('<H', data, o)[0]
        code, n, head = h >> 6, h & 0x3F, 2
        if n == 0x3F:
            n = struct.unpack_from('<I', data, o + 2)[0]
            head = 6
        yield code, o, head, n
        o += head + n
        if code == 0:
            break


src, out = sys.argv[1:3]
data = open(src, 'rb').read()
assert hashlib.md5(data).hexdigest() == LIVE_MD5, 'not the live OptionPopup.gfx'
assert data[:3] == b'GFX' and struct.unpack_from('<I', data, 4)[0] == len(data)
_, rsize = read_rect(data, 8)
first = 8 + rsize + 4

top = list(tags(data, first, len(data)))
ids = set()
panel = template = csm = None
for code, o, head, n in top:
    body = data[o + head:o + head + n]
    if code == 39:
        ids.add(struct.unpack_from('<H', body, 0)[0])
        if struct.unpack_from('<H', body, 0)[0] == PANEL:
            panel = (o, head, n)
    elif code == 37:
        ids.add(struct.unpack_from('<H', body, 0)[0])
        if struct.unpack_from('<H', body, 0)[0] == LABEL_TEMPLATE:
            template = body
    elif code == 74 and struct.unpack_from('<H', body, 0)[0] == LABEL_TEMPLATE:
        csm = body
    elif code in (2, 22, 32, 83, 10, 48, 75, 6, 21, 35, 20, 36, 11, 33, 7, 34):
        ids.add(struct.unpack_from('<H', body, 0)[0])
assert panel and template and csm, 'the panel or the label it is copied from is missing'
assert NEW_TEXT_ID not in ids and CHECK_SPRITE in ids

# the new label: the template with its id, bounds and text changed
(xmin, xmax, ymin, ymax), tsize = read_rect(template, 2)
assert (xmin, xmax, ymin, ymax) == (-40, 1881, -40, 307), (xmin, xmax, ymin, ymax)
assert template.count(OLD_TEXT) == 1
label = struct.pack('<H', NEW_TEXT_ID) + rect(-40, 3000, -40, 307, 13) + template[2 + tsize:].replace(OLD_TEXT, NEW_TEXT)
new_defs = tag(37, label, True) + tag(74, struct.pack('<H', NEW_TEXT_ID) + csm[2:], True)

# the panel: two more objects before its ShowFrame
po, phead, pn = panel
body = data[po + phead:po + phead + pn]
sub = list(tags(body, 4, len(body)))
depths = set()
show = None
for code, o, head, n in sub:
    if code == 26:
        depths.add(struct.unpack_from('<H', body, o + head + 1)[0])
    if code == 1 and show is None:
        show = o
assert show is not None and sub[-1][0] == 0 and struct.unpack_from('<H', body, 2)[0] == 1
assert not ({124, 125} & depths), depths
place_label = tag(26, bytes([0x06]) + struct.pack('<HH', 124, NEW_TEXT_ID) + matrix(480, 1620))
place_check = tag(26, bytes([0x26]) + struct.pack('<HH', 125, CHECK_SPRITE) + matrix(4960, 1480, 1.125) + b'b_Borderless\0', True)
new_body = body[:show] + place_label + place_check + body[show:]
new_panel = tag(39, new_body, True)

result = bytearray(data[:po] + new_defs + new_panel + data[po + phead + pn:])
struct.pack_into('<I', result, 4, len(result))
open(out, 'wb').write(result)
print('written', out, len(data), '->', len(result), 'bytes | md5', hashlib.md5(result).hexdigest(), '| from', hashlib.md5(data).hexdigest())
