# F.E.A.R. 3 .dsPack ("mgf " archive) reader.
# usage: dspack.py <file.dsPack> list
#        dspack.py <file.dsPack> extract <out folder> [regex on the path]
#
# Header (little-endian u32s after the 8-byte "mgf " + version): 0, file
# count, file table size, file table offset, folder count, folder table size,
# folder table offset, string table size, string table offset, ...
# File record (24 bytes): name offset, folder index, size, packed size, time,
# data offset. Folder record (24 bytes): name offset, parent index, ...
# Names are NUL-terminated strings in the string table; folder names end in
# "/". Data is one Lzd block, or a chunked stream of them (lzd.py).
import os
import re
import struct
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import lzd  # noqa: E402


class Pack:
    def __init__(self, path):
        self.f = open(path, 'rb')
        head = self.f.read(64)
        assert head[:4] == b'mgf ', head[:4]
        (_, nfiles, files_size, files_at, nfolders, folders_size, folders_at,
         strings_size, strings_at) = struct.unpack_from('<9I', head, 8)
        assert files_size == 24 * nfiles and folders_size == 24 * nfolders
        self.f.seek(strings_at)
        self.strings = self.f.read(strings_size)
        self.f.seek(folders_at)
        raw = self.f.read(folders_size)
        self.folders = [struct.unpack_from('<6i', raw, 24 * i) for i in range(nfolders)]
        self.f.seek(files_at)
        raw = self.f.read(files_size)
        self.files = [struct.unpack_from('<6I', raw, 24 * i) for i in range(nfiles)]
        self._paths = {}

    def text(self, off):
        return self.strings[off:self.strings.index(b'\0', off)].decode('latin1')

    def folder_path(self, index):
        if index not in self._paths:
            name, parent = self.folders[index][:2]
            here = self.text(name)
            if here == '/':
                here = ''
            self._paths[index] = (self.folder_path(parent) if 0 <= parent < len(self.folders) and parent != index else '') + here
        return self._paths[index]

    def entries(self):
        for name, folder, size, packed, stamp, offset in self.files:
            yield self.folder_path(folder) + self.text(name), size, packed, offset

    def read(self, size, packed, offset):
        self.f.seek(offset)
        return lzd.unpack_file(self.f.read(packed), size)


def main():
    pack = Pack(sys.argv[1])
    if sys.argv[2] == 'list':
        for path, size, packed, offset in sorted(pack.entries()):
            print('%10d %10d %s' % (size, packed, path))
        return
    out = sys.argv[3]
    want = re.compile(sys.argv[4], re.I) if len(sys.argv) > 4 else None
    done = failed = 0
    for path, size, packed, offset in pack.entries():
        if want and not want.search(path):
            continue
        safe = path.replace('$', '_').replace(':', '_').lstrip('/')
        target = os.path.normpath(os.path.join(out, safe))
        if not target.startswith(os.path.normpath(out)):
            continue
        os.makedirs(os.path.dirname(target), exist_ok=True)
        try:
            data = pack.read(size, packed, offset)
        except Exception as e:  # noqa: BLE001
            failed += 1
            print('FAILED', path, repr(e))
            continue
        open(target, 'wb').write(data)
        done += 1
    print('extracted', done, 'failed', failed)


if __name__ == '__main__':
    main()
