# Fall damage, toned down.
#
# The game client works out fall damage itself (GameClient sub_10270750) from
# the Client/PlayerMovement record of the player's movement: no damage below
# FallDamageMinHeight, then FallDamageMin rising in a straight line to
# FallDamageMax at FallDamageMaxHeight (and on past it), and sends the server
# the amount. World units are centimetres. A character model can bring its
# own lower limit (EnableFallDamageMinHeight + PlayerFallDamageMinHeight);
# among the player models only the Bloodlust berserker does (10 m), so it is
# left alone.
#
# Stock values: 5 m / 12 m, 5..200 damage. A player has 100 health and 50
# armour: an 8 m drop took 88, a 12 m drop 200. New values: no damage below
# 8 m, 5 at 8 m rising to 100 at 25 m (10 m: 16, 12 m: 27, 15 m: 44,
# 20 m: 72).
#
# usage: set-fall-damage.py <Loki.gamedb> <out> (needs gadb_hash_table.bin beside it)
import hashlib
import os
import struct
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
TABLE = open(os.path.join(HERE, 'gadb_hash_table.bin'), 'rb').read()
CATEGORY = 'Client/PlayerMovement'
RECORDS = ['PlayerMovement', 'MPPlayerMovement', 'PlayerProxyMovement', 'MPEPAMovement', 'MPTurret']
STOCK = {'FallDamageMinHeight': 500.0, 'FallDamageMaxHeight': 1200.0, 'FallDamageMin': 5.0, 'FallDamageMax': 200.0}
NEW = {'FallDamageMinHeight': 800.0, 'FallDamageMaxHeight': 2500.0, 'FallDamageMin': 5.0, 'FallDamageMax': 100.0}


def name_hash(text):
    r = 0
    for c in text.encode('latin1'):
        r = (TABLE[c] + 919 * r) & 0xffffffff
    return r


def text(strings, o):
    return strings[o:strings.index(b'\0', o)].decode('latin1')


src, dst = sys.argv[1:3]
data = bytearray(open(src, 'rb').read())
magic, ver, sts, ncat, nrec, nval, nattr = struct.unpack_from('<4s6I', data, 0)
assert magic == b'GADB' and ver == 6
strings = bytes(data[28:28 + sts])
p = 28 + sts
attrs = [struct.unpack_from('<IBBH', data, p + 8 * i) for i in range(nattr)]
p += 8 * nattr + 4
want = {name_hash(k): k for k in NEW}
done = []
for _ in range(ncat):
    cn, cr, ch = struct.unpack_from('<3I', data, p)
    p += 12
    for _ in range(cr):
        rn, nv, na, fa, rh = struct.unpack_from('<5I', data, p)
        p += 20
        if text(strings, cn) == CATEGORY and text(strings, rn) in RECORDS:
            for hh, typ, cnt, idx in attrs[fa:fa + na]:
                if hh in want:
                    key = want[hh]
                    assert typ & 0x3f == 2 and cnt == 1, (key, typ, cnt)
                    at = p + 4 * idx
                    old, = struct.unpack_from('<f', data, at)
                    assert old == STOCK[key], (text(strings, rn), key, old)
                    struct.pack_into('<f', data, at, NEW[key])
                    done.append((text(strings, rn), key))
                    print('%s.%s: %g -> %g' % (text(strings, rn), key, old, NEW[key]))
        p += 4 * nv
assert p == len(data) and len(done) == len(RECORDS) * len(NEW), done
open(dst, 'wb').write(data)
print('md5', hashlib.md5(data).hexdigest())
