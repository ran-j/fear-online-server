# Armored Front: robot sounds that never stopped.
#
# Once the map's sound bank loaded, some robot sounds kept playing after the
# pilot got out, and piled up. They are Sound records with Loop set that the
# animations start through "bute_sound_key": that key plays a sound and keeps
# no handle to it (GameClient: the body's and the character's key handlers
# call the plain play function; only LOOP_SOUND_KEY and the code-driven idle
# and aiming loops keep a handle and stop theirs), so a looping record
# started that way plays for ever, and every animation cycle starts another:
#   ch_epa_shield_lp       third-person robot animation, about every 7 s
#   ch_epa_pl_rattle(+_lft, _rt)   first-person walk animation
# These four are made one-shots (the Loop flag's low bit cleared: the game
# reads the flag as that bit, e.g. 98 is "no" and 99 is "yes"). The robot's
# code-driven loops (idle first/third person, aiming, health alarms) are left
# as they are.
#
# usage: set-sound-loops.py <Loki.gamedb> <out> (needs gadb_hash_table.bin beside it)
import hashlib
import os
import struct
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
TABLE = open(os.path.join(HERE, 'gadb_hash_table.bin'), 'rb').read()
CATEGORY = 'Sound/Sound'
ONE_SHOT = ['ch_epa_shield_lp', 'ch_epa_pl_rattle', 'ch_epa_pl_rattle_lft', 'ch_epa_pl_rattle_rt']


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
want = name_hash('Loop')
done = []
for _ in range(ncat):
    cn, cr, ch = struct.unpack_from('<3I', data, p)
    p += 12
    for _ in range(cr):
        rn, nv, na, fa, rh = struct.unpack_from('<5I', data, p)
        p += 20
        if text(strings, cn) == CATEGORY and text(strings, rn) in ONE_SHOT:
            for hh, typ, cnt, idx in attrs[fa:fa + na]:
                if hh == want:
                    assert typ & 0x3f == 1 and cnt == 1
                    at = p + 4 * idx
                    old, = struct.unpack_from('<I', data, at)
                    assert old & 1, text(strings, rn) + ' does not loop'
                    struct.pack_into('<I', data, at, old & ~1)
                    done.append(text(strings, rn))
                    print('%s: Loop %d -> %d' % (text(strings, rn), old, old & ~1))
        p += 4 * nv
assert p == len(data) and sorted(done) == sorted(ONE_SHOT), done
open(dst, 'wb').write(data)
print('md5', hashlib.md5(data).hexdigest())
