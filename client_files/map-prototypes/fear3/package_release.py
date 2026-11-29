# Launcher release of a converted map: packages (.pd = [u32 size][0x800 UTF-16
# name][3 x u64 file times][u32 packed size] + zlib) for every file, and the
# manifest (PrerequisiteList.xml, UTF-16) with the replaced entries updated and
# the new ones appended.
#   files the overlay already has a package for (copies of the live packages
#     in <live>/overlay/<package path>; e.g. e3.Arch01, Loki.gamedb, menu
#     movies patched before): the live package's name and creation times are
#     kept, the write time is now ("replace")
#   stock files the overlay has no package for (menu movies): a new package
#     under the manifest's name, the manifest entry updated ("override")
#   new files: name = lowercase game path with backslashes (as the F.E.A.R. 2
#     map files were published), package at ClientFear/Prerequisite/<path>.pd
# Every package is read back and checked. Writes <stage>/release.sha256 and
# <stage>/files.txt (package path, kind) for publish_release.py.
# usage: package_release.py <live dir: PrerequisiteList.xml + overlay/<live packages of replaced files>>
#                           <client root: e3.Arch01 + Game\...> <stage dir>
import hashlib
import os
import re
import struct
import sys
import time
import xml.etree.ElementTree as ET
import zlib
from xml.sax.saxutils import quoteattr

BS = chr(92)


def package(name_field, times, data):
    z = zlib.compress(data, 9)
    return struct.pack('<I', len(data)) + name_field + struct.pack('<3Q', *times) + struct.pack('<I', len(z)) + z


def unpack(b):
    size = struct.unpack_from('<I', b, 0)[0]
    name = b[4:0x804]
    times = struct.unpack_from('<3Q', b, 0x804)
    packed = struct.unpack_from('<I', b, 0x81C)[0]
    assert len(b) == 0x820 + packed
    data = zlib.decompress(b[0x820:])
    assert len(data) == size
    return name, times, data


def item(name, data, written):
    return '<Item Name=%s Size="%d" WriteTimeHigh="%d" WriteTimeLow="%d" CRC="%s"/>' % (
        quoteattr(name), len(data), written >> 32, written & 0xFFFFFFFF, hashlib.md5(data).hexdigest())


def main():
    live, client, stage = sys.argv[1:4]
    raw = open(os.path.join(live, 'PrerequisiteList.xml'), 'rb').read()
    assert raw[:2] == b'\xff\xfe'
    xml = raw[2:].decode('utf-16le')
    base = ET.fromstring(raw)
    entries = {i.get('Name').lower(): i for i in base}
    now = time.time_ns() // 100 + 116444736000000000
    files = []
    for dp, _, fn in os.walk(client):
        for f in fn:
            full = os.path.join(dp, f)
            files.append((os.path.relpath(full, client).replace('/', BS).replace(os.sep, BS), full))
    files.sort()
    os.makedirs(stage, exist_ok=False)
    listing, additions = [], []
    for rel, full in files:
        data = open(full, 'rb').read()
        key = rel.lower()
        overlay_pd = os.path.join(live, 'overlay', *(key.replace(BS, '/') + '.pd').split('/'))
        if key in entries and os.path.exists(overlay_pd):
            pd_path = key.replace(BS, '/') + '.pd'
            name_field, times, old = unpack(open(overlay_pd, 'rb').read())
            e = entries[key]
            assert int(e.get('Size')) == len(old) and e.get('CRC').lower() == hashlib.md5(old).hexdigest(), \
                'the live manifest does not describe the live package ' + rel
            pd = package(name_field, (times[0], times[1], now), data)
            m = re.search(r'<Item Name="%s"[^>]*/>' % re.escape(e.get('Name')), xml)
            assert m and xml.count(m.group(0)) == 1, rel
            xml = xml.replace(m.group(0), item(e.get('Name'), data, now))
            kind = 'replace'
        elif key in entries:
            # a stock file that has no package in the overlay: a new package
            # under the manifest's name, and the manifest entry updated
            e = entries[key]
            name = e.get('Name')
            pd = package(name.encode('utf-16-le').ljust(0x800, b'\0'), (now, now, now), data)
            pd_path = key.replace(BS, '/') + '.pd'
            m = re.search(r'<Item Name="%s"[^>]*/>' % re.escape(name), xml)
            assert m and xml.count(m.group(0)) == 1, rel
            xml = xml.replace(m.group(0), item(name, data, now))
            kind = 'override'
        else:
            name = key
            enc = name.encode('utf-16-le')
            assert len(enc) < 0x800
            pd = package(enc.ljust(0x800, b'\0'), (now, now, now), data)
            pd_path = key.replace(BS, '/') + '.pd'
            additions.append(item(name, data, now))
            kind = 'new'
        n2, t2, d2 = unpack(pd)
        assert d2 == data
        target = os.path.join(stage, 'ClientFear', 'Prerequisite', *pd_path.split('/'))
        os.makedirs(os.path.dirname(target), exist_ok=True)
        open(target, 'wb').write(pd)
        listing.append(('ClientFear/Prerequisite/' + pd_path, kind))
    assert xml.count('</FileDataList>') == 1
    xml = xml.replace('</FileDataList>', ''.join(a + '\r\n' for a in additions) + '</FileDataList>')
    manifest = b'\xff\xfe' + xml.encode('utf-16le')
    check = ET.fromstring(manifest)
    assert len(check) == len(base) + len(additions)
    touched = {rel.lower() for rel, _ in files}
    for before, after in zip(base, check):
        if before.get('Name').lower() not in touched:
            assert before.attrib == after.attrib
    open(os.path.join(stage, 'PrerequisiteList.xml'), 'wb').write(manifest)
    listing.append(('PrerequisiteList.xml', 'manifest'))
    with open(os.path.join(stage, 'files.txt'), 'w', newline='\n') as f:
        for p, k in listing:
            f.write('%s %s\n' % (k, p))
    with open(os.path.join(stage, 'release.sha256'), 'w', newline='\n') as f:
        for p, _ in listing:
            f.write('%s  %s\n' % (hashlib.sha256(open(os.path.join(stage, *p.split('/')), 'rb').read()).hexdigest(), p))
    total = sum(os.path.getsize(os.path.join(stage, *p.split('/'))) for p, _ in listing)
    kinds = [k for _, k in listing]
    print('%d packages (%d new, %d replaced, %d overriding stock files) + manifest, %.1f MB; manifest %d -> %d entries' % (
        len(listing) - 1, kinds.count('new'), kinds.count('replace'), kinds.count('override'), total / 1e6, len(base), len(check)))
    print('live manifest sha256', hashlib.sha256(raw).hexdigest())


if __name__ == '__main__':
    main()
