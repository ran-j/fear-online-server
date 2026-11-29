# GameClient.dll (build 0x54865E7B, md5 3508f0fa2c7dccd70b793a4a798e7137):
# stop the crash on a clean quit (Engine.exe 0xC0000005 in GameClient.dll at
# +0x34C0F4, every time the game window is closed).
#
# Cause, stock code: the item table's destructor (sub_1007CB20, a static
# object, run when the engine frees GameClient.dll) destroys its CSV/.Arch01
# parser member twice: once through the parser's virtual destructor
# (vtable slot 0, sub_1034C450) and then again directly (sub_1034C1E0). Both
# end in sub_1034C0E0, which frees the parser's two maps and clears their
# head pointers; the second time it reads through the cleared head.
#
# Fix: sub_1034C0E0 returns at once when the head is already cleared. Five
# bytes at +0x34C0F1 (mov eax,[esi+4]; mov ecx,[eax]) become a jump to the
# padding after the function, where the same two instructions sit behind a
# null check. No relocation is touched. The PE checksum is recomputed.
#
# usage: patch-gameclient.py <stock GameClient.dll> <out>
import hashlib
import struct
import sys

import pefile

STOCK_MD5 = '3508f0fa2c7dccd70b793a4a798e7137'
BASE = 0x10000000
SITE = 0x1034C0F1
BACK = 0x1034C0F6
CAVE = 0x1034C14B
CAVE_END = 0x1034C170


def rel32(at, to):
    return struct.pack('<i', to - (at + 5))


src, out = sys.argv[1:3]
data = bytearray(open(src, 'rb').read())
assert hashlib.md5(data).hexdigest() == STOCK_MD5, 'not the stock GameClient.dll'
pe = pefile.PE(data=bytes(data), fast_load=True)
assert pe.OPTIONAL_HEADER.ImageBase == BASE and pe.FILE_HEADER.TimeDateStamp == 0x54865E7B


def offset(va):
    return pe.get_offset_from_rva(va - BASE)


site, cave = offset(SITE), offset(CAVE)
assert bytes(data[site:site + 5]) == bytes.fromhex('8b46048b08'), data[site:site + 5].hex()
assert bytes(data[cave:cave + (CAVE_END - CAVE)]) == b'\xcc' * (CAVE_END - CAVE)

code = bytearray()
code += bytes.fromhex('8b4604')        # mov eax, [esi+4]   the second map's head
code += bytes.fromhex('85c0')          # test eax, eax
code += bytes.fromhex('7407')          # jz gone
code += bytes.fromhex('8b08')          # mov ecx, [eax]
code += b'\xe9' + rel32(CAVE + len(code), BACK)
assert len(code) == 14
code += bytes.fromhex('5f5e5b83c408c3')  # gone: pop edi; pop esi; pop ebx; add esp, 8; ret
assert len(code) <= CAVE_END - CAVE

# No base relocation may land in the bytes that change.
pe.parse_data_directories(directories=[pefile.DIRECTORY_ENTRY['IMAGE_DIRECTORY_ENTRY_BASERELOC']])
changed = set(range(SITE - BASE, SITE - BASE + 5)) | set(range(CAVE - BASE, CAVE - BASE + len(code)))
for block in pe.DIRECTORY_ENTRY_BASERELOC:
    for entry in block.entries:
        if entry.type == 3:
            assert not (set(range(entry.rva, entry.rva + 4)) & changed), hex(entry.rva)

data[site:site + 5] = b'\xe9' + rel32(SITE, CAVE)
data[cave:cave + len(code)] = code

patched = pefile.PE(data=bytes(data), fast_load=True)
patched.OPTIONAL_HEADER.CheckSum = patched.generate_checksum()
result = patched.write()
open(out, 'wb').write(result)
assert len(result) == len(data)
print('patched', out, 'md5', hashlib.md5(result).hexdigest(), 'checksum %08x' % patched.OPTIONAL_HEADER.CheckSum)
