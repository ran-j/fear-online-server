# Soul King release, client side: the launcher package of the map table
# (e3.Arch01) and the manifest that lists it, from the live package and
# manifest, plus the same table for the workers.
#
# The new table is the lobby's MapInfo.csv (CRLF, every byte but the line
# ends XOR 9). It must be the live table with rows added and nothing else
# changed: the script checks that.
#
# usage: build-packages.py <live dir: e3.arch01.pd, PrerequisiteList.xml> <MapInfo.csv> <stage dir>
import hashlib
import os
import re
import struct
import sys
import time
import zlib

live, csv_path, stage = sys.argv[1:4]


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


def xor(b):
    return bytes(c if c in (10, 13) else c ^ 9 for c in b)


name, ft, old = read_pd(open(os.path.join(live, 'e3.arch01.pd'), 'rb').read())
want = [l for l in open(csv_path, 'rb').read().decode('utf-8-sig').replace('\r', '').split('\n') if l.strip()]
have = [l for l in xor(old).decode('latin1').replace('\r', '').split('\n') if l.strip()]
added = [l for l in want if l not in have]
assert [l for l in want if l in have] == have, 'a live row changed or moved'
assert added and len(want) == len(have) + len(added)
for row in added:
    print('new row:', row)
new = xor(('\r\n'.join(want) + '\r\n').encode('latin1'))

now = int((time.time() + 11644473600) * 10_000_000)
raw = open(os.path.join(live, 'PrerequisiteList.xml'), 'rb').read()
assert raw[:2] == b'\xff\xfe'
xml = raw[2:].decode('utf-16le')
item = name.decode('utf-16le').rstrip('\0')
m = re.search(r'<Item Name="%s" Size="(\d+)" WriteTimeHigh="(\d+)" WriteTimeLow="(\d+)" CRC="([0-9a-fA-F]+)"/>' % re.escape(item), xml, re.I)
assert m and xml.count(m.group(0)) == 1, item
assert int(m.group(1)) == len(old) and m.group(4).lower() == hashlib.md5(old).hexdigest() and (int(m.group(2)) << 32 | int(m.group(3))) == ft[2], \
    'the manifest does not describe the live package'
assert now > ft[2]
pd = write_pd(name, (ft[0], ft[1], now), new)
n2, f2, d2 = read_pd(pd)
assert d2 == new and n2 == name
entry = '<Item Name="%s" Size="%d" WriteTimeHigh="%d" WriteTimeLow="%d" CRC="%s"/>' % (
    m.group(0).split('"')[1], len(new), now >> 32, now & 0xffffffff, hashlib.md5(new).hexdigest())
count = xml.count('<Item ')
xml = xml.replace(m.group(0), entry)
assert xml.count('<Item ') == count
os.makedirs(stage, exist_ok=True)
out = {
    'e3.arch01.pd': pd,
    'PrerequisiteList.xml': b'\xff\xfe' + xml.encode('utf-16le'),
    'e3.Arch01': new,  # the workers' copy (not published to clients as a loose file)
}
for f, data in out.items():
    open(os.path.join(stage, f), 'wb').write(data)
    print(hashlib.sha256(data).hexdigest(), f)
open(os.path.join(stage, 'release.sha256'), 'w', newline='\n').write(
    ''.join('%s  %s\n' % (hashlib.sha256(out[f]).hexdigest(), f) for f in ('e3.arch01.pd', 'PrerequisiteList.xml')))
print(item, '|', len(old), '->', len(new), 'bytes | md5', hashlib.md5(old).hexdigest(), '->', hashlib.md5(new).hexdigest())
print('live manifest sha256', hashlib.sha256(raw).hexdigest())
