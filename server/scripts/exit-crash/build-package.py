# Builds the launcher package for the patched GameClient.dll and the manifest
# that lists it. GameClient.dll had no package before (the stock file was
# never served), so the name field follows the GameServer.dll package's.
# usage: build-package.py <stock GameClient.dll> <patched GameClient.dll>
#                         <repo gameserver.dll.pd> <live manifest> <stage dir>
import hashlib
import os
import re
import struct
import sys
import time
import zlib

stock_path, new_path, sibling_pd, manifest, stage = sys.argv[1:6]
ITEM = 'game' + chr(92) + 'gameclient.dll'
NAME = 'game' + chr(92) + 'GameClient.dll'


def read_pd(b):
    size = struct.unpack_from('<I', b, 0)[0]
    name = b[4:4 + 0x800]
    o = 4 + 0x800
    ft = struct.unpack_from('<3Q', b, o)
    o += 24
    packed = struct.unpack_from('<I', b, o)[0]
    o += 4
    assert o + packed == len(b)
    data = zlib.decompress(b[o:])
    assert len(data) == size
    return name, ft, data


def write_pd(name, ft, data):
    z = zlib.compress(data, 9)
    return struct.pack('<I', len(data)) + name + struct.pack('<3Q', *ft) + struct.pack('<I', len(z)) + z


sibling, _, _ = read_pd(open(sibling_pd, 'rb').read())
sibling = sibling.decode('utf-16le').rstrip('\0')
assert sibling == 'game' + chr(92) + 'GameServer.dll', sibling  # the casing and separator to follow
name = NAME.encode('utf-16le').ljust(0x800, b'\0')

stock = open(stock_path, 'rb').read()
new = open(new_path, 'rb').read()
assert len(new) == len(stock) and new != stock
raw = open(manifest, 'rb').read()
assert raw[:2] == b'\xff\xfe'
xml = raw[2:].decode('utf-16le')
m = re.search(r'<Item Name="%s" Size="(\d+)" WriteTimeHigh="(\d+)" WriteTimeLow="(\d+)" CRC="([0-9a-f]+)"/>' % re.escape(ITEM), xml)
assert m and xml.count(m.group(0)) == 1
assert int(m.group(1)) == len(stock) and m.group(4) == hashlib.md5(stock).hexdigest(), 'the manifest does not describe the stock file'
now = int((time.time() + 11644473600) * 10_000_000)
assert now > (int(m.group(2)) << 32 | int(m.group(3)))
pd = write_pd(name, (now, now, now), new)
n2, f2, d2 = read_pd(pd)
assert d2 == new and n2 == name and f2 == (now, now, now)
entry = '<Item Name="%s" Size="%d" WriteTimeHigh="%d" WriteTimeLow="%d" CRC="%s"/>' % (
    ITEM, len(new), now >> 32, now & 0xffffffff, hashlib.md5(new).hexdigest())
xml2 = xml.replace(m.group(0), entry)
assert xml2.count('<Item ') == xml.count('<Item ') and xml2 != xml
os.makedirs(stage, exist_ok=True)
open(os.path.join(stage, 'gameclient.dll.pd'), 'wb').write(pd)
open(os.path.join(stage, 'PrerequisiteList.xml'), 'wb').write(b'\xff\xfe' + xml2.encode('utf-16le'))
print('old entry:', m.group(0))
print('new entry:', entry)
print('items', xml2.count('<Item '), '| package', len(pd), 'bytes')
lines = []
for f in ('gameclient.dll.pd', 'PrerequisiteList.xml'):
    h = hashlib.sha256(open(os.path.join(stage, f), 'rb').read()).hexdigest()
    lines.append(h + ' ' + f)
    print(h, f)
open(os.path.join(stage, 'release.sha256'), 'w', newline='\n').write('\n'.join(lines) + '\n')
print('live manifest sha256', hashlib.sha256(raw).hexdigest())
