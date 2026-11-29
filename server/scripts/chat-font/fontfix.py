# Lets players type (and read) non-English text in the outgame popups.
#
# The outgame chat, mail, report, room options, clan search and gift popups
# draw their text boxes with the library font "$Normal" (Armata: Latin only,
# no Cyrillic, no Korean...). Letters it does not have are invisible, so
# typing Russian looks like nothing happens and Backspace seems to do nothing
# (it deletes the invisible letters). The in-match chat uses "$hiankus"
# (Malgun Gothic: Latin, Cyrillic, Hangul, Kana), which is why other languages
# work there.
#
# Fix, per movie: a new ImportAssets2 tag, placed right after the one that
# imports "$Normal", imports "$hiankus" from the same font library under a new
# character id; every DefineEditText that used the "$Normal" id now uses the
# new one, and face="$Normal" in their starting HTML text becomes
# face="$hiankus" (typed text takes the face of the text it is typed into).
# Static text (glyph indices) and everything else are untouched; a tag that
# grew gets a long length header.
#
# usage: fontfix.py <in.gfx> <out.gfx>
import struct
import sys
import zlib

DEFINE_TAGS = {2, 6, 7, 10, 11, 20, 21, 22, 32, 33, 34, 35, 36, 37, 39, 46, 48, 60, 75, 83, 84, 87, 90, 1001}


def rect_len(d, o):
    return (5 + 4 * (d[o] >> 3) + 7) // 8


def tags(d):
    o = 8 + rect_len(d, 8) + 4
    while o < len(d):
        start = o
        cl, = struct.unpack_from('<H', d, o)
        o += 2
        code, ln = cl >> 6, cl & 63
        if ln == 63:
            ln, = struct.unpack_from('<I', d, o)
            o += 4
        yield code, start, o, ln
        o += ln
        if code == 0:
            break


def cstr(b, o):
    e = b.index(b'\0', o)
    return b[o:e], e + 1


def imports(body, code):
    url, q = cstr(body, 0)
    if code == 71:
        q += 2
    n, = struct.unpack_from('<H', body, q)
    q += 2
    out = []
    for _ in range(n):
        tid, = struct.unpack_from('<H', body, q)
        q += 2
        nm, q = cstr(body, q)
        out.append((tid, nm))
    return url, out


def edit_font_offset(body):
    """Offset of the font id in a DefineEditText body, or None."""
    o = 2 + rect_len(body, 2)
    if not body[o] & 1:  # HasFont
        return None
    return o + 2


def main():
    src, dst = sys.argv[1:3]
    d = open(src, 'rb').read()
    assert d[:3] in (b'GFX', b'FWS'), 'compressed movies are not handled'
    ids = set()
    normal = None
    for code, start, o, ln in tags(d):
        body = d[o:o + ln]
        if code in (57, 71):
            url, items = imports(body, code)
            for tid, nm in items:
                ids.add(tid)
                if nm == b'$Normal':
                    assert normal is None, 'two $Normal imports'
                    reserved = body[len(url) + 1:len(url) + 3] if code == 71 else b''
                    normal = (tid, url, start, o + ln, code, reserved)
        elif code in DEFINE_TAGS and ln >= 2:
            ids.add(struct.unpack_from('<H', body, 0)[0])
    assert normal, 'no $Normal import'
    old_id, url, _, after, icode, reserved = normal
    new_id = max(ids) + 1
    assert new_id < 0xFFFF and new_id not in ids
    # same kind of import tag, same library URL as the "$Normal" one
    body = url + b'\0' + reserved + struct.pack('<H', 1) + struct.pack('<H', new_id) + b'$hiankus\0'
    tag = struct.pack('<H', (icode << 6) | 63) + struct.pack('<I', len(body)) + body
    out = bytearray(d[:after] + tag + d[after:])
    struct.pack_into('<I', out, 4, len(out))
    # retarget the text fields; their starting HTML text may name the face too
    rebuilt = bytearray(out[:8 + rect_len(out, 8) + 4])
    changed, faces = [], 0
    for code, start, o, ln in tags(out):
        body = bytearray(out[o:o + ln])
        if code == 37:
            fo = edit_font_offset(body)
            if fo is not None and struct.unpack_from('<H', body, fo)[0] == old_id:
                struct.pack_into('<H', body, fo, new_id)
                changed.append(struct.unpack_from('<H', body, 0)[0])
                n = body.count(b'face="$Normal"')
                if n:
                    faces += n
                    body = bytearray(body.replace(b'face="$Normal"', b'face="$hiankus"'))
        if len(body) == ln:  # same size: keep the original tag header
            rebuilt += out[start:o] + body
        else:
            rebuilt += struct.pack('<H', (code << 6) | 63) + struct.pack('<I', len(body)) + body
    out = rebuilt
    struct.pack_into('<I', out, 4, len(out))
    # check: every tag still parses and ends exactly at the file end
    last = None
    for code, start, o, ln in tags(out):
        last = o + ln
    assert last == len(out), (last, len(out))
    open(dst, 'wb').write(bytes(out))
    print('%s: $Normal id %d -> new $hiankus import id %d; text fields %s; %d face names' % (
        src.replace('\\', '/').rsplit('/', 1)[-1], old_id, new_id, changed, faces))


if __name__ == '__main__':
    main()
