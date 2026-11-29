# Builds the launcher package for the x3.xem replacement and the manifest that
# lists it. usage: build.py <new x3.xem> <repo x3.xem.pd> <live manifest> <stage dir>
import struct, zlib, hashlib, time, re, sys, os
new_path, old_pd, manifest, stage = sys.argv[1:5]
ITEM = 'xigncode_r' + chr(92) + 'x3.xem'

def read_pd(b):
    size = struct.unpack_from('<I', b, 0)[0]; name = b[4:4 + 0x800]; o = 4 + 0x800
    ft = struct.unpack_from('<3Q', b, o); o += 24
    packed = struct.unpack_from('<I', b, o)[0]; o += 4
    assert o + packed == len(b)
    data = zlib.decompress(b[o:]); assert len(data) == size
    return name, ft, data

def write_pd(name, ft, data):
    z = zlib.compress(data, 9)
    return struct.pack('<I', len(data)) + name + struct.pack('<3Q', *ft) + struct.pack('<I', len(z)) + z

name, ft, old = read_pd(open(old_pd, 'rb').read())
assert name.decode('utf-16le').rstrip('\0').lower() == ITEM
new = open(new_path, 'rb').read()
raw = open(manifest, 'rb').read(); assert raw[:2] == b'\xff\xfe'
xml = raw[2:].decode('utf-16le')
m = re.search(r'<Item Name="%s" Size="(\d+)" WriteTimeHigh="(\d+)" WriteTimeLow="(\d+)" CRC="([0-9a-f]+)"/>' % re.escape(ITEM), xml)
assert m and xml.count(m.group(0)) == 1
assert int(m.group(1)) == len(old) and m.group(4) == hashlib.md5(old).hexdigest() and (int(m.group(2)) << 32 | int(m.group(3))) == ft[2], 'manifest does not describe the current package'
now = int((time.time() + 11644473600) * 10_000_000)
pd = write_pd(name, (now, now, now), new)
n2, f2, d2 = read_pd(pd); assert d2 == new and n2 == name
entry = '<Item Name="%s" Size="%d" WriteTimeHigh="%d" WriteTimeLow="%d" CRC="%s"/>' % (ITEM, len(new), now >> 32, now & 0xffffffff, hashlib.md5(new).hexdigest())
xml2 = xml.replace(m.group(0), entry)
assert xml2.count('<Item ') == xml.count('<Item ') and len(xml2) != len(xml) or xml2 != xml
os.makedirs(stage, exist_ok=True)
open(os.path.join(stage, 'x3.xem.pd'), 'wb').write(pd)
open(os.path.join(stage, 'PrerequisiteList.xml'), 'wb').write(b'\xff\xfe' + xml2.encode('utf-16le'))
open(os.path.join(stage, 'x3.xem'), 'wb').write(new)
open(os.path.join(stage, 'filetime.txt'), 'w').write(str(now))
print('old entry:', m.group(0)); print('new entry:', entry); print('items', xml2.count('<Item '))
lines = []
for f in ('x3.xem.pd', 'PrerequisiteList.xml'):
    h = hashlib.sha256(open(os.path.join(stage, f), 'rb').read()).hexdigest(); lines.append(h + ' ' + f); print(h, f)
open(os.path.join(stage, 'release.sha256'), 'w', newline='\n').write('\n'.join(lines) + '\n')
