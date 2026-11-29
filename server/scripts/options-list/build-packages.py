# Builds the launcher packages for the two menu files and the manifest that
# lists them, from the live packages and manifest.
# usage: build-packages.py <live dir: mp.gfx.pd, main.gfx.pd, PrerequisiteList.xml>
#                          <work dir: mp_live.gfx, mp_new.gfx, main_live.gfx, main_new.gfx> <stage dir>
import hashlib
import os
import re
import struct
import sys
import time
import zlib

live, work, stage = sys.argv[1:4]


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


now = int((time.time() + 11644473600) * 10_000_000)
raw = open(os.path.join(live, 'PrerequisiteList.xml'), 'rb').read()
assert raw[:2] == b'\xff\xfe'
xml = raw[2:].decode('utf-16le')
os.makedirs(stage, exist_ok=True)
lines = []
for m in ('mp', 'main'):
    name, ft, data = read_pd(open(os.path.join(live, m + '.gfx.pd'), 'rb').read())
    old = open(os.path.join(work, m + '_live.gfx'), 'rb').read()
    new = open(os.path.join(work, m + '_new.gfx'), 'rb').read()
    assert data == old, m + ': the live package is not the file that was edited'
    item = name.decode('utf-16le').rstrip('\0')
    mm = re.search(r'<Item Name="%s" Size="(\d+)" WriteTimeHigh="(\d+)" WriteTimeLow="(\d+)" CRC="([0-9a-fA-F]+)"/>' % re.escape(item), xml, re.I)
    assert mm and xml.count(mm.group(0)) == 1, item
    assert int(mm.group(1)) == len(old) and mm.group(4).lower() == hashlib.md5(old).hexdigest() and (int(mm.group(2)) << 32 | int(mm.group(3))) == ft[2], item + ': the manifest does not describe the live package'
    assert now > ft[2]
    pd = write_pd(name, (ft[0], ft[1], now), new)
    n2, f2, d2 = read_pd(pd)
    assert d2 == new and n2 == name
    open(os.path.join(stage, m + '.gfx.pd'), 'wb').write(pd)
    entry = '<Item Name="%s" Size="%d" WriteTimeHigh="%d" WriteTimeLow="%d" CRC="%s"/>' % (
        mm.group(0).split('"')[1], len(new), now >> 32, now & 0xffffffff, hashlib.md5(new).hexdigest())
    xml = xml.replace(mm.group(0), entry)
    print(item, '|', len(old), '->', len(new), 'bytes | md5', hashlib.md5(new).hexdigest())
open(os.path.join(stage, 'PrerequisiteList.xml'), 'wb').write(b'\xff\xfe' + xml.encode('utf-16le'))
assert xml.count('<Item ') == raw[2:].decode('utf-16le').count('<Item ')
for f in ('mp.gfx.pd', 'main.gfx.pd', 'PrerequisiteList.xml'):
    h = hashlib.sha256(open(os.path.join(stage, f), 'rb').read()).hexdigest()
    lines.append(h + ' ' + f)
    print(h, f)
open(os.path.join(stage, 'release.sha256'), 'w', newline='\n').write('\n'.join(lines) + '\n')
print('live manifest sha256', hashlib.sha256(raw).hexdigest())
