# Havok binary packfile reader (the .HKX files of F.E.A.R. 3: Havok 2010.2,
# 32-bit little endian layout). Lists the objects with their class names and
# gives raw access to each object's bytes and its pointers.
#
# File: header (0x40) [+ predicate padding], section headers (0x30 each for
# file version 8), then the sections. A section's data runs from its
# absoluteDataStart; inside it, at the given offsets, are:
#   local fixups   (src, dst) pairs: the pointer at src points to dst (same section)
#   global fixups  (src, dst section, dst) triples: pointer to another section
#   virtual fixups (src, class name section, class name offset): an object of
#                  that class starts at src
# Entries of 0xFFFFFFFF are padding.
import struct
import sys


class Section:
    pass


class Packfile:
    def __init__(self, data):
        self.d = data
        m0, m1, tag, ver = struct.unpack_from('<4I', data, 0)
        assert (m0, m1) == (0x57E0E057, 0x10C0C010), (hex(m0), hex(m1))
        self.version = ver
        self.layout = data[16:20]
        (nsec, self.contents_sec, self.contents_off, self.names_sec, self.names_off) = struct.unpack_from('<5I', data, 20)
        self.contents_version = data[40:56].split(b'\0')[0].decode()
        flags, maxpred, predpad = struct.unpack_from('<Ihh', data, 56)
        p = 0x40
        if maxpred != -1:
            p += predpad
        hdr = 0x30 if ver < 11 else 0x40
        self.sections = []
        for i in range(nsec):
            s = Section()
            s.tag = data[p:p + 19].split(b'\0')[0].decode()
            (s.start, s.local, s.glob, s.virt, s.exports, s.imports, s.end) = struct.unpack_from('<7I', data, p + 20)
            self.sections.append(s)
            p += hdr
        self.pointers = {}  # (section, offset) -> (section, offset)
        self.objects = []  # (section, offset, class name)
        for si, s in enumerate(self.sections):
            for o in range(s.start + s.local, s.start + s.glob - 7, 8):
                src, dst = struct.unpack_from('<2I', data, o)
                if src != 0xFFFFFFFF:
                    self.pointers[(si, src)] = (si, dst)
            for o in range(s.start + s.glob, s.start + s.virt - 11, 12):
                src, dsec, dst = struct.unpack_from('<3I', data, o)
                if src != 0xFFFFFFFF:
                    self.pointers[(si, src)] = (dsec, dst)
            for o in range(s.start + s.virt, s.start + s.exports - 11, 12):
                src, nsec_, noff = struct.unpack_from('<3I', data, o)
                if src != 0xFFFFFFFF:
                    self.objects.append((si, src, self.cstr(nsec_, noff)))

    def cstr(self, sec, off):
        s = self.sections[sec]
        a = s.start + off
        return self.d[a:self.d.index(b'\0', a)].decode('latin1')

    def at(self, sec, off, fmt):
        return struct.unpack_from('<' + fmt, self.d, self.sections[sec].start + off)

    def ptr(self, sec, off):
        """Where the pointer stored at (sec, off) points, or None."""
        return self.pointers.get((sec, off))

    def array(self, sec, off):
        """An hkArray at (sec, off): (data pointer target or None, size)."""
        size, = self.at(sec, off + 4, 'I')
        return self.ptr(sec, off), size

    def by_class(self, name):
        return [(s, o) for s, o, c in self.objects if c == name]

    def object_size(self, sec, off):
        """Bytes up to the next object in the same section (an upper bound)."""
        nxt = sorted(o for s, o, _ in self.objects if s == sec and o > off)
        end = nxt[0] if nxt else self.sections[sec].exports
        return end - off


if __name__ == '__main__':
    pf = Packfile(open(sys.argv[1], 'rb').read())
    print('version', pf.version, pf.contents_version, 'layout', pf.layout.hex(), 'sections', [s.tag for s in pf.sections])
    for s, o, c in pf.objects:
        print('%d %6x %-36s %d bytes' % (s, o, c, pf.object_size(s, o)))


# ------------------------------------------------- reflection (hkClass data)
# 32-bit Havok 2010 layouts:
#   hkClass:       name*, parent*, objectSize, numInterfaces, enums*, numEnums,
#                  members*, numMembers, defaults*, attributes*, flags, version
#   hkClassMember: name*, class*, enum*, u8 type, u8 subtype, i16 cArraySize,
#                  u16 flags, u16 offset, attributes*   (24 bytes)
TYPE_NAMES = ['VOID', 'BOOL', 'CHAR', 'INT8', 'UINT8', 'INT16', 'UINT16', 'INT32', 'UINT32', 'INT64', 'UINT64',
              'REAL', 'VECTOR4', 'QUATERNION', 'MATRIX3', 'ROTATION', 'QSTRANSFORM', 'MATRIX4', 'TRANSFORM',
              'ZERO', 'POINTER', 'FUNCTIONPOINTER', 'ARRAY', 'INPLACEARRAY', 'ENUM', 'STRUCT', 'SIMPLEARRAY',
              'HOMOGENEOUSARRAY', 'VARIANT', 'CSTRING', 'ULONG', 'FLAGS', 'HALF', 'STRINGPTR', 'RELARRAY']


def classes(pf):
    """{class name: {'parent': name, 'size': n, 'members': [(name, type, subtype, offset, class name, carray)]}}"""
    out = {}
    for s, o, c in pf.objects:
        if c != 'hkClass':
            continue
        name_p = pf.ptr(s, o)
        name = pf.cstr(*name_p) if name_p else '?'
        parent_p = pf.ptr(s, o + 4)
        parent = pf.cstr(*pf.ptr(*parent_p)) if parent_p and pf.ptr(*parent_p) else None
        size, = pf.at(s, o + 8, 'i')
        mem_p = pf.ptr(s, o + 24)
        nmem, = pf.at(s, o + 28, 'i')
        members = []
        for i in range(nmem if mem_p else 0):
            ms, mo = mem_p[0], mem_p[1] + 24 * i
            mname = pf.cstr(*pf.ptr(ms, mo)) if pf.ptr(ms, mo) else '?'
            cls_p = pf.ptr(ms, mo + 4)
            cls = pf.cstr(*pf.ptr(*cls_p)) if cls_p and pf.ptr(*cls_p) else None
            typ, sub, carr, flags, off = pf.at(ms, mo + 12, 'BBhHH')
            members.append((mname, TYPE_NAMES[typ] if typ < len(TYPE_NAMES) else typ,
                            TYPE_NAMES[sub] if sub < len(TYPE_NAMES) else sub, off, cls, carr))
        out[name] = dict(parent=parent, size=size, members=members)
    return out


def all_members(cls, name):
    """Members of a class with those of its parents."""
    out = []
    while name:
        c = cls.get(name)
        if not c:
            break
        out = c['members'] + out
        name = c['parent']
    return out
