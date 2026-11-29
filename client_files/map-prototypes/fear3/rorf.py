# F.E.A.R. 3 (Despair engine) "RORF" container ("FlexML" binary), the format of
# .dsworld, .dsobject, .DSMODEL, .dsMaterial, .dsmpinf and other files.
# Layout worked out from F.E.A.R. 3 dev.exe (IO\FlexMLReader: sub_462750 open,
# sub_4621C0 pool, sub_462320 element, sub_461720 value storage, sub_461860
# attribute, sub_462040/sub_462550 children).
#
# File: "RORF" [u32 ?] [u16 n][n x u16 lengths][pool bytes]  then elements.
#   The pool is n blobs; a blob index i covers bytes sum(len[:i]) .. sum(len[:i+1]).
# Element (at a file offset): [u32 size][size bytes body]
#   body: [varint L][L bytes of attributes][children ...]
#   attribute: [tag] [name] [value]
#     tag & 0x0F  type: 0 bool, 1 i8, 2 u8, 3 i16, 4 u16, 5 i32, 6 u32, 7 i64,
#                       8 u64, 9 f32, 10 f64, 11 str, 12 path, 13 fourcc
#     tag & 0x30  where the name is, (tag >> 2) & 0x30 where the value is:
#        0x00  inline, one item
#        0x10  pool blob, u8 index
#        0x20  pool blob, u16 index
#        0x30  inline array: [varint count][count items]
#   children: [tag with type 14][name][u32 file offset of the child element]...
#     then optionally [0x0F][u32 file offset] of a raw data block [u32 size][bytes],
#     and a closing 0x1F byte.
# Varints are big-endian base-128 (high bit = more).
import struct
import sys

SIZES = {0: 1, 1: 1, 2: 1, 3: 2, 4: 2, 5: 4, 6: 4, 7: 8, 8: 8, 9: 4, 10: 8, 11: 1, 12: 1, 13: 4}
FMT = {0: '?', 1: 'b', 2: 'B', 3: 'h', 4: 'H', 5: 'i', 6: 'I', 7: 'q', 8: 'Q', 9: 'f', 10: 'd', 13: '4s'}


class Rorf:
    def __init__(self, data):
        self.d = data
        assert data[:4] == b'RORF', data[:4]
        self.head, n = struct.unpack_from('<IH', data, 4)
        lens = struct.unpack_from('<%dH' % n, data, 10)
        p = 10 + 2 * n
        self.pool = []
        for ln in lens:
            self.pool.append(data[p:p + ln])
            p += ln
        self.root_at = p

    def varint(self, p):
        v = 0
        while self.d[p] >= 0x80:
            v = (v | (self.d[p] & 0x7f)) << 7
            p += 1
        return v | self.d[p], p + 1

    def storage(self, p, how, item):
        """Bytes of a name or value stored at p; returns (bytes, count, next p)."""
        if how == 0x30:
            count, p = self.varint(p)
            return self.d[p:p + count * item], count, p + count * item
        if how == 0x10 or how == 0x20:
            if how == 0x10:
                idx = self.d[p]
                p += 1
            else:
                idx, = struct.unpack_from('<H', self.d, p)
                p += 2
            blob = self.pool[idx]
            return blob, len(blob) // item if item else 0, p
        return self.d[p:p + item], 1, p + item

    def decode(self, typ, raw, count):
        if typ in (11, 12):
            return raw.rstrip(b'\0').decode('latin1')
        f = FMT[typ]
        size = SIZES[typ]
        vals = [struct.unpack_from('<' + f, raw, i * size)[0] for i in range(count)]
        if typ == 13:
            vals = [v.decode('latin1') for v in vals]
        return vals[0] if count == 1 else vals

    def element(self, at):
        """(attributes {name: value}, children [(name, offset)], data block offset or None)."""
        size, = struct.unpack_from('<I', self.d, at)
        body = at + 4
        end = body + size
        ln, p = self.varint(body)
        attr_end = p + ln
        attrs = []
        while p < attr_end:
            tag = self.d[p]
            p += 1
            typ = tag & 0x0f
            name, _, p = self.storage(p, tag & 0x30, 1)
            raw, count, p = self.storage(p, (tag >> 2) & 0x30, SIZES[typ])
            attrs.append((name.rstrip(b'\0').decode('latin1'), self.decode(typ, raw, count)))
        children, block = [], None
        while p < end:
            tag = self.d[p]
            if tag & 0x0f == 14:
                name, _, p = self.storage(p + 1, tag & 0x30, 1)
                off, = struct.unpack_from('<I', self.d, p)
                p += 4
                children.append((name.rstrip(b'\0').decode('latin1'), off))
            elif tag == 15:
                block, = struct.unpack_from('<I', self.d, p + 1)
                p += 5
            elif tag == 0x1f and p + 1 == end:
                p += 1  # end of the element
            else:
                break
        return attrs, children, block, p, end

    def block(self, at):
        size, = struct.unpack_from('<I', self.d, at)
        return self.d[at + 4:at + 4 + size]

    def dump(self, at=None, indent='', depth=99, out=sys.stdout, maxlen=120):
        at = self.root_at if at is None else at
        attrs, children, block, stop, end = self.element(at)
        for k, v in attrs:
            s = repr(v)
            out.write('%s%s = %s\n' % (indent, k, s if len(s) <= maxlen else s[:maxlen] + '...'))
        if block is not None:
            out.write('%s<data block at %#x, %d bytes>\n' % (indent, block, len(self.block(block))))
        if stop != end:
            out.write('%s<!! %d bytes not understood at %#x>\n' % (indent, end - stop, stop))
        for name, off in children:
            out.write('%s%s:\n' % (indent, name))
            if depth > 0:
                self.dump(off, indent + '    ', depth - 1, out, maxlen)


if __name__ == '__main__':
    r = Rorf(open(sys.argv[1], 'rb').read())
    r.dump(depth=int(sys.argv[2]) if len(sys.argv) > 2 else 99)
