# F.E.A.R. Online archives (.Arch01, "LTAR" version 3):
#   header: "LTAR", version, name table size, folder count, file count, 3 x u32, 16-byte hash
#   name table (zero-terminated names; folder names are full paths)
#   files:   name offset u32, data offset u64, packed size u64, size u64, compression u32
#   folders: name offset, first child folder, next sibling folder, file count
#   Files belong to folders in folder order. Compression 0 = stored, else
#   zlib blocks.
import os
import struct
import zlib

BS = chr(92)


class Archive:
    def __init__(self, path):
        self.path = path
        f = open(path, 'rb')
        head = f.read(0x30)
        magic, ver, ns, nd, nf = struct.unpack_from('<4s4I', head)
        assert magic == b'LTAR' and ver == 3, (path, magic, ver)
        names = f.read(ns)
        files = [struct.unpack('<IQQQI', f.read(32)) for _ in range(nf)]
        dirs = [struct.unpack('<Iiii', f.read(16)) for _ in range(nd)]
        name = lambda o: names[o:names.index(b'\0', o)].decode('latin1')
        self.files = {}
        k = 0
        for dn, _, _, count in dirs:
            folder = name(dn)
            for _ in range(count):
                no, off, packed, size, comp = files[k]
                k += 1
                full = (folder + BS + name(no)) if folder else name(no)
                self.files[full.lower()] = (full, off, packed, size, comp)
        assert k == nf

    def read(self, key):
        full, off, packed, size, comp = self.files[key.lower().replace('/', BS)]
        with open(self.path, 'rb') as f:
            f.seek(off)
            raw = f.read(packed)
        if comp == 0:
            return raw
        out = bytearray()
        o = 0
        while len(out) < size:
            n, m = struct.unpack_from('<2I', raw, o)
            o += 8
            blk = raw[o:o + n]
            o += (n + 3) & ~3
            out += zlib.decompress(blk) if n != m else blk
        return bytes(out[:size])


class Game:
    """All archives of a F.E.A.R. Online folder plus its loose Game files."""

    def __init__(self, root):
        self.root = root
        self.index = {}
        for fn in sorted(os.listdir(root)):
            if fn.lower().endswith('.arch01'):
                try:
                    a = Archive(os.path.join(root, fn))
                except AssertionError:
                    continue
                for k in a.files:
                    self.index.setdefault(k, a)

    def read(self, path):
        key = path.lower().replace('/', BS)
        loose = os.path.join(self.root, 'Game', key.replace(BS, os.sep))
        if os.path.isfile(loose):
            return open(loose, 'rb').read()
        return self.index[key].read(key)

    def exists(self, path):
        key = path.lower().replace('/', BS)
        return key in self.index or os.path.isfile(os.path.join(self.root, 'Game', key.replace(BS, os.sep)))
