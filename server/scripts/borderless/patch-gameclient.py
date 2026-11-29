# GameClient.dll (live build, md5 ba11c96eb231cdc999351005a25e7f4b): a
# windowed game window is never placed above or left of the screen.
#
# Stock: at start-up sub_1013C9C0 centres a windowed game window in the work
# area (the screen without the taskbar): x = (work width - width) / 2,
# y = (work height - height) / 2. At the screen's own resolution y is minus
# half the taskbar (x with a taskbar at the side), so a borderless window (see
# patch-engine.py) would sit shifted with a strip of desktop showing.
#
# Patch: x and y are clamped at 0. The 28 bytes at +0x13CA73 that compute and
# push the size and position (no relocation in them) become a jump to the same
# code with the clamps, in the unused tail of .text; it uses no absolute
# address. The stock rounding (cdq / sub / sar) only differed from a plain sar
# for negative values, which are now 0.
#
# usage: patch-gameclient.py <live GameClient.dll> <out>
import hashlib
import struct
import sys

import pefile

LIVE_MD5 = 'ba11c96eb231cdc999351005a25e7f4b'
BASE = 0x10000000
SITE = 0x1013CA73
BACK = 0x1013CA8F        # mov eax, [hwnd]; push HWND_NOTOPMOST; push eax; call SetWindowPos
CAVE = 0x1041E9E0
OLD = bytes.fromhex('6a20' '2bc6' '99' '2bc2' 'd1f8' '56' '57' '50'
                    '8b44241c' '2b442414' '2bc7' '99' '2bc2' 'd1f8' '50')
NEW = bytes.fromhex('6a20'        # push SWP_FRAMECHANGED
                    '2bc6'        # sub eax, esi        work height - height
                    'd1f8'        # sar eax, 1
                    '7902'        # jns +2
                    '33c0'        # xor eax, eax        y = 0 when it would be above the screen
                    '56'          # push esi            height
                    '57'          # push edi            width
                    '50'          # push eax            y
                    '8b44241c'    # mov eax, [esp+1Ch]
                    '2b442414'    # sub eax, [esp+14h]  work width
                    '2bc7'        # sub eax, edi
                    'd1f8'        # sar eax, 1
                    '7902'        # jns +2
                    '33c0'        # xor eax, eax        x = 0 when it would be left of the screen
                    '50')         # push eax            x
assert len(OLD) == 28 and len(NEW) == 30

src, out = sys.argv[1:3]
data = bytearray(open(src, 'rb').read())
assert hashlib.md5(data).hexdigest() == LIVE_MD5, 'not the live GameClient.dll'
pe = pefile.PE(data=bytes(data), fast_load=True)
assert pe.OPTIONAL_HEADER.ImageBase == BASE
text = pe.sections[0]
text_end = BASE + text.VirtualAddress + text.SizeOfRawData
code = NEW + b'\xe9' + struct.pack('<i', BACK - (CAVE + len(NEW) + 5))
assert text.Name.rstrip(b'\0') == b'.text'
assert BASE + text.VirtualAddress + text.Misc_VirtualSize <= CAVE and CAVE + len(code) <= text_end
site = pe.get_offset_from_rva(SITE - BASE)
cave = pe.get_offset_from_rva(CAVE - BASE)
assert bytes(data[site:site + 28]) == OLD, data[site:site + 28].hex()
assert bytes(data[cave:cave + len(code)]) == bytes(len(code)), 'the tail of .text is not empty'
pe.parse_data_directories(directories=[pefile.DIRECTORY_ENTRY['IMAGE_DIRECTORY_ENTRY_BASERELOC']])
changed = set(range(SITE - BASE, SITE - BASE + 28)) | set(range(CAVE - BASE, CAVE - BASE + len(code)))
for block in pe.DIRECTORY_ENTRY_BASERELOC:
    for entry in block.entries:
        if entry.type == 3:
            assert not (set(range(entry.rva, entry.rva + 4)) & changed), hex(entry.rva)
data[site:site + 28] = b'\xe9' + struct.pack('<i', CAVE - (SITE + 5)) + b'\xcc' * 23
data[cave:cave + len(code)] = code
patched = pefile.PE(data=bytes(data), fast_load=True)
patched.sections[0].Misc_VirtualSize = patched.sections[0].SizeOfRawData  # the new code is part of the section
patched.OPTIONAL_HEADER.CheckSum = 0
patched = pefile.PE(data=patched.write(), fast_load=True)
patched.OPTIONAL_HEADER.CheckSum = patched.generate_checksum()
result = patched.write()
assert len(result) == len(data)
open(out, 'wb').write(result)
print('patched', out, 'md5', hashlib.md5(result).hexdigest(), 'new code', len(code), 'bytes at %x' % CAVE)
