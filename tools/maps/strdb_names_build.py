# Unpacks the live Loki.strdb packages (live/overlay/game/database_string/...), adds the
# weapon names (strdb_weapon_names.py) and writes the client root (client/Game/database_string/...).
import os
import struct
import sys
import zlib

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, r'C:/fear-online-server/server/scripts/soul-king')
import strdb_weapon_names as wn  # noqa: E402

ov = os.path.join(HERE, 'live', 'overlay', 'game', 'database_string')
for dp, _, fs in os.walk(ov):
    for f in fs:
        if not f.endswith('.strdb.pd'):
            continue
        b = open(os.path.join(dp, f), 'rb').read()
        size = struct.unpack_from('<I', b, 0)[0]
        name = b[4:0x804].decode('utf-16-le').rstrip('\0')
        data = zlib.decompress(b[0x820:])
        assert len(data) == size
        out, n = wn.patch(data)
        rel = name.replace('/', '\\')  # e.g. game\database_string\English\Loki.strdb
        parts = rel.split('\\')
        parts[0] = 'Game'
        dst = os.path.join(HERE, 'client', *parts)
        os.makedirs(os.path.dirname(dst), exist_ok=True)
        open(dst, 'wb').write(out)
        print(rel, len(data), '->', len(out), 'added', n)
