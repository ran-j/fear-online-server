# Engine.exe (live build, md5 77e771ed66443395c955ba6d4c4d746f): borderless
# fullscreen.
#
# Stock: the renderer sets the game window up in sub_655571 (height in eax,
# window in edi, width and the "Windowed" flag on the stack). Fullscreen makes
# it a WS_POPUP window and the device takes the display exclusively; windowed
# gives it a caption and sizes it so the client area is the resolution.
# Exclusive fullscreen is what breaks on Alt+Tab (the device is lost and the
# engine tears its renderer down, or keeps drawing to a dead surface).
#
# Patch: in windowed mode, when the resolution is at least the size of the
# primary screen, the window gets no caption and covers the screen (WS_POPUP |
# WS_MINIMIZEBOX at the desktop rectangle, not topmost). The device stays a
# windowed one, so nothing is lost when the game loses focus. Smaller windowed
# resolutions and exclusive fullscreen are untouched.
#
# The six-byte "je fullscreen" at 0x65557F becomes a jump to new code in the
# unused tail of .text (0x6CC180). The new code finds its imports relative to
# its own address, so it needs no base relocation.
#
# usage: patch-engine.py <live Engine.exe> <out>
import hashlib
import struct
import sys

import pefile

LIVE_MD5 = '77e771ed66443395c955ba6d4c4d746f'
BASE = 0x400000
SITE = 0x65557F          # je 0x65566E (fullscreen branch)
FULLSCREEN = 0x65566E
WINDOWED = 0x655585      # the stock windowed set-up
TAIL = 0x65568D          # ShowWindow(hwnd, SW_SHOW); return
CAVE = 0x6CC180
TEXT_END = 0x6CC200
IAT = {'GetDesktopWindow': 0x6CD630, 'GetWindowRect': 0x6CD64C, 'SetWindowLongA': 0x6CD5DC, 'SetWindowPos': 0x6CD5E4}
STYLE = 0x80000000 | 0x00020000  # WS_POPUP | WS_MINIMIZEBOX

src, out = sys.argv[1:3]
data = bytearray(open(src, 'rb').read())
assert hashlib.md5(data).hexdigest() == LIVE_MD5, 'not the live Engine.exe'
pe = pefile.PE(data=bytes(data))
assert pe.OPTIONAL_HEADER.ImageBase == BASE
found = set()
for e in pe.DIRECTORY_ENTRY_IMPORT:
    for imp in e.imports:
        if imp.name and imp.name.decode() in IAT:
            assert imp.address == IAT[imp.name.decode()], imp.name
            found.add(imp.name.decode())
assert found == set(IAT), found


def offset(va):
    return pe.get_offset_from_rva(va - BASE)


code = bytearray()
fix = []  # (position of a rel8, label)
labels = {}
pic = None


def rel32(to):
    return struct.pack('<i', to - (CAVE + len(code) + 4))


def emit(hexbytes):
    code.extend(bytes.fromhex(hexbytes))


def call_import(name):
    emit('ff96')  # call [esi + disp32]
    code.extend(struct.pack('<i', IAT[name] - pic))


emit('0f84')
code.extend(rel32(FULLSCREEN))                 # je fullscreen (flags of cmp byte [ebp+0Ch], 0)
emit('e800000000')                             # call next
pic = CAVE + len(code)
emit('5e')                                     # pop esi            esi = this address
call_import('GetDesktopWindow')
emit('8d4dd8')                                 # lea ecx, [ebp-28h]
emit('51')                                     # push ecx
emit('50')                                     # push eax
call_import('GetWindowRect')                   # the primary screen
emit('8b45e0')                                 # mov eax, [ebp-20h]
emit('2b45d8')                                 # sub eax, [ebp-28h]   screen width
emit('8b4de4')                                 # mov ecx, [ebp-1Ch]
emit('2b4ddc')                                 # sub ecx, [ebp-24h]   screen height
emit('394508')                                 # cmp [ebp+8], eax     width below the screen width?
emit('72')
fix.append((len(code), 'normal'))
emit('00')
emit('3bd9')                                   # cmp ebx, ecx         height below the screen height?
emit('72')
fix.append((len(code), 'normal'))
emit('00')
emit('8945f8')                                 # mov [ebp-8], eax
emit('894dfc')                                 # mov [ebp-4], ecx
emit('68')
code.extend(struct.pack('<I', STYLE))          # push style
emit('6af0')                                   # push GWL_STYLE
emit('57')                                     # push edi
call_import('SetWindowLongA')
emit('6a20')                                   # push SWP_FRAMECHANGED
emit('ff75fc')                                 # push screen height
emit('ff75f8')                                 # push screen width
emit('ff75dc')                                 # push screen top
emit('ff75d8')                                 # push screen left
emit('6afe')                                   # push HWND_NOTOPMOST
emit('57')                                     # push edi
call_import('SetWindowPos')
emit('e9')
code.extend(rel32(TAIL))
labels['normal'] = len(code)
emit('e9')
code.extend(rel32(WINDOWED))
for pos, label in fix:
    d = labels[label] - (pos + 1)
    assert 0 <= d < 128
    code[pos] = d
assert CAVE + len(code) <= TEXT_END, len(code)

site, cave = offset(SITE), offset(CAVE)
assert bytes(data[site:site + 6]) == bytes.fromhex('0f84e9000000'), data[site:site + 6].hex()
assert bytes(data[cave:cave + len(code)]) == bytes(len(code)), 'the tail of .text is not empty'
text = pe.sections[0]
assert text.Name.rstrip(b'\0') == b'.text' and BASE + text.VirtualAddress + text.SizeOfRawData == TEXT_END
assert text.Misc_VirtualSize <= CAVE - BASE - text.VirtualAddress

# No base relocation may land in the bytes that change.
changed = set(range(SITE - BASE, SITE - BASE + 6)) | set(range(CAVE - BASE, CAVE - BASE + len(code)))
for block in pe.DIRECTORY_ENTRY_BASERELOC:
    for entry in block.entries:
        if entry.type == 3:
            assert not (set(range(entry.rva, entry.rva + 4)) & changed), hex(entry.rva)

data[site:site + 6] = b'\xe9' + struct.pack('<i', CAVE - (SITE + 5)) + b'\x90'
data[cave:cave + len(code)] = code

patched = pefile.PE(data=bytes(data))
patched.sections[0].Misc_VirtualSize = patched.sections[0].SizeOfRawData  # the new code is part of the section
patched.OPTIONAL_HEADER.CheckSum = 0
patched = pefile.PE(data=patched.write())
patched.OPTIONAL_HEADER.CheckSum = patched.generate_checksum()
result = patched.write()
assert len(result) == len(data)
open(out, 'wb').write(result)
print('patched', out, 'md5', hashlib.md5(result).hexdigest(), 'new code', len(code), 'bytes at %x' % CAVE)
