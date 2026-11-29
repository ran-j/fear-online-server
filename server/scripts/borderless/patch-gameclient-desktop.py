# GameClient.dll (md5 3f871bdb139fb0b9c2a5323cf0654dd8, the build with the
# window position clamp): tells the menu the size of the desktop.
#
# The menu's "Borderless Window" tick box (edit_video_panel.py) has to know
# which entry of the resolution list is the desktop's. sub_100843C0 gives the
# menu the current resolution index (_global.g_nMonolithPerformanceResolutionIndex
# and ...ActualResolutionIndex, through the movie's SetVariable at vtable +24h)
# when the performance settings are set up and after a resolution change.
#
# Patch: its epilogue (pop esi / add esp, 18h / ret 4 at +0x84425, no
# relocation) becomes a jump to new code in the unused tail of .text that also
# sets _global.g_nDesktopWidth and _global.g_nDesktopHeight from
# GetWindowRect(GetDesktopWindow()) (the primary screen, the same rectangle the
# engine patch compares the resolution with), then returns as before. The new
# code finds its imports and its two strings relative to its own address.
#
# usage: patch-gameclient-desktop.py <GameClient.dll 3f871bdb> <out>
import hashlib
import struct
import sys

import keystone
import pefile

IN_MD5 = '3f871bdb139fb0b9c2a5323cf0654dd8'
BASE = 0x10000000
SITE = 0x10084425
CAVE = 0x1041EA10
IAT = {'GetDesktopWindow': 0x104C9564, 'GetWindowRect': 0x104C9560}

src, out = sys.argv[1:3]
data = bytearray(open(src, 'rb').read())
assert hashlib.md5(data).hexdigest() == IN_MD5, 'not the GameClient.dll this patch was made for'
pe = pefile.PE(data=bytes(data))
assert pe.OPTIONAL_HEADER.ImageBase == BASE
found = set()
for e in pe.DIRECTORY_ENTRY_IMPORT:
    for imp in e.imports:
        if imp.name and imp.name.decode() in IAT:
            assert imp.address == IAT[imp.name.decode()], imp.name
            found.add(imp.name.decode())
assert found == set(IAT), found

L = CAVE + 6  # the address the code learns: after push ebx (1) and call (5)
STR_W = b'_global.g_nDesktopWidth\0'
STR_H = b'_global.g_nDesktopHeight\0'


def source(str_w, str_h):
    return '''
        push ebx
        call next
    next:
        pop ebx
        sub esp, 16
        call dword ptr [ebx + %d]
        mov ecx, esp
        push ecx
        push eax
        call dword ptr [ebx + %d]
        mov eax, dword ptr [esp + 8]
        sub eax, dword ptr [esp]
        mov edx, dword ptr [esp + 12]
        sub edx, dword ptr [esp + 4]
        add esp, 16
        push edx
        mov dword ptr [esp + 0xc], eax
        fild dword ptr [esp + 0xc]
        fstp qword ptr [esp + 0x1c]
        mov dword ptr [esp + 0x14], 3
        lea ecx, [esp + 0x14]
        push ecx
        lea ecx, [ebx + %d]
        push ecx
        mov eax, dword ptr [esi]
        mov ecx, esi
        call dword ptr [eax + 0x24]
        pop eax
        mov dword ptr [esp + 8], eax
        fild dword ptr [esp + 8]
        fstp qword ptr [esp + 0x18]
        mov dword ptr [esp + 0x10], 3
        lea ecx, [esp + 0x10]
        push ecx
        lea ecx, [ebx + %d]
        push ecx
        mov eax, dword ptr [esi]
        mov ecx, esi
        call dword ptr [eax + 0x24]
        pop ebx
        pop esi
        add esp, 0x18
        ret 4
    ''' % (IAT['GetDesktopWindow'] - L, IAT['GetWindowRect'] - L, str_w - L, str_h - L)


ks = keystone.Ks(keystone.KS_ARCH_X86, keystone.KS_MODE_32)
size = 0
for _ in range(4):  # the string addresses depend on the code's length
    enc, _n = ks.asm(source(CAVE + size, CAVE + size + len(STR_W)), CAVE)
    if len(enc) == size:
        break
    size = len(enc)
else:
    raise SystemExit('the code length did not settle')
code = bytes(enc) + STR_W + STR_H
assert code[:7] == bytes.fromhex('53e8000000005b'), code[:7].hex()

text = pe.sections[0]
assert text.Name.rstrip(b'\0') == b'.text' and CAVE + len(code) <= BASE + text.VirtualAddress + text.SizeOfRawData
site = pe.get_offset_from_rva(SITE - BASE)
cave = pe.get_offset_from_rva(CAVE - BASE)
assert bytes(data[site:site + 7]) == bytes.fromhex('5e83c418c20400'), data[site:site + 7].hex()
assert bytes(data[cave:cave + len(code)]) == bytes(len(code)), 'the tail of .text is not empty there'
changed = set(range(SITE - BASE, SITE - BASE + 7)) | set(range(CAVE - BASE, CAVE - BASE + len(code)))
for block in pe.DIRECTORY_ENTRY_BASERELOC:
    for entry in block.entries:
        if entry.type == 3:
            assert not (set(range(entry.rva, entry.rva + 4)) & changed), hex(entry.rva)
data[site:site + 7] = b'\xe9' + struct.pack('<i', CAVE - (SITE + 5)) + b'\xcc\xcc'
data[cave:cave + len(code)] = code
patched = pefile.PE(data=bytes(data), fast_load=True)
patched.OPTIONAL_HEADER.CheckSum = 0
patched = pefile.PE(data=patched.write(), fast_load=True)
patched.OPTIONAL_HEADER.CheckSum = patched.generate_checksum()
result = patched.write()
assert len(result) == len(data)
open(out, 'wb').write(result)
print('patched', out, 'md5', hashlib.md5(result).hexdigest(), 'new code', size, 'bytes +', len(STR_W) + len(STR_H), 'of names at %x' % CAVE)
