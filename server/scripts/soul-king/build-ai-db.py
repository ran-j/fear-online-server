# Soul King (the game's "Ghost" mode): the properties of the soldiers the
# worker proxy creates, as a game database the proxy opens beside itself
# (Game\soulking.gamedb).
#
# A level keeps the properties of its objects in <level>.gamedb: one record
# per object, and a Spawner creates a soldier from a template object's record.
# No level has the mode's soldiers, so their records are made here, laid out
# as the level files lay theirs out:
#   - attributes sorted by name hash;
#   - every yes/no attribute is one bit of the record's first value, its
#     index being the bit number;
#   - numbers and texts take the values after that, one each.
# One record per soldier kind, each alone in a category of its own. The engine
# remembers a created object's record by its index and later looks that index
# up in the level's own object table (and tells clients the index). Index 0
# there is the level's WorldProperties record, which has nothing a character
# asks for, so those later look-ups read defaults.
#
# The kinds are the mode's six character models (Character/Models TakeAI_*:
# AI type with the skull drop and the body a specter takes over). Goal sets
# follow what the PvE levels give the same soldiers. No alignment is given:
# the AI types' own (ATCSecurity) is hostile to players and specters alike.
#
# usage: build-ai-db.py <out.gamedb> [test]   (needs gadb_hash_table.bin beside it)
# With "test" the file also has SoulKing/TestEnemy, an abomination that the
# soldiers and it fight on sight: for runs without players
# (FEAR_SOULKING_TEST=SoulKing/TestEnemy on the worker) that show whether the
# soldiers can walk on a level.
import hashlib
import os
import struct
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
TABLE = open(os.path.join(HERE, 'gadb_hash_table.bin'), 'rb').read()

# category, model template, goal set. The *Guard sets are the base set plus a goal that keeps a
# soldier at its guard post; the converted maps have no posts, so with them the soldiers held where
# they appeared ("passive", 2026-11-28). The base sets chase and flank; the sniper keeps its post.
KINDS = [
    ('SoulKing/Regular', 'TakeAI_ATCREGULAR_AssaultN', 'ATCBase'),
    ('SoulKing/Elite', 'TakeAI_ATCELITE_shotgunN', 'ATCBase'),
    ('SoulKing/Kidnapper', 'TakeAI_KIDNAPPER_NailgunN', 'ATCBase'),
    ('SoulKing/Sniper', 'TakeAI_SNIPER_sniperN', 'ATCGuard'),
    ('SoulKing/Flame', 'TakeAI_HAZMATA_Flame', 'HeavyFlamerBase'),
    ('SoulKing/Missile', 'TakeAI_HAZMATB_ML', 'ATCBase'),
]
RECORD = 'ObjectRec'
if len(sys.argv) > 2 and sys.argv[2] == 'test':
    KINDS.append(('SoulKing/TestEnemy', 'FO_Pre_Abomination_OnlyMelee', 'Abomination_OnlyMelee'))


def name_hash(text):
    r = 0
    for c in text.encode('latin1'):
        r = (TABLE[c] + 919 * r) & 0xffffffff
    return r


def properties(model, goal, team='Team1'):
    # ALIGNMENT/TEAM as the scenario levels' soldier spawners give them
    # (Team1, hostile to the players' Team0); the test enemy is Team0
    return {
        'ALIGNMENT': team,
        'TEAM': team,
        'ModelTemplate': model,
        'GOALSET': goal,
        'AWARENESS': 'Alert',
        'AWARENESSMOD': 'ImmediateThreat',
        'Armor': -1.0,
        'HitPoints': -1.0,
        'NEVERDESTROY': False,
        'SEEKENEMY': True,
        'CANDAMAGE': True,
        'TargetInitiallyOn': False,
    }


strings = bytearray()
offsets = {}


def string(value):
    if value not in offsets:
        offsets[value] = len(strings)
        strings.extend(value.encode('ascii') + b'\0')
        strings.extend(b'\0' * (-len(strings) % 4))
    return offsets[value]


attrs = bytearray()
body = bytearray()
values_total = 0
record_name = string(RECORD)
for category, model, goal in sorted(KINDS, key=lambda k: name_hash(k[0])):
    props = properties(model, goal, 'Team0' if category == 'SoulKing/TestEnemy' else 'Team1')
    bits = 0
    bit_count = 0
    values = [0]
    first = len(attrs) // 8
    for key in sorted(props, key=name_hash):
        value = props[key]
        if isinstance(value, bool):
            attrs.extend(struct.pack('<IBBH', name_hash(key), 1, 1, bit_count))
            bits |= int(value) << bit_count
            bit_count += 1
        elif isinstance(value, float):
            attrs.extend(struct.pack('<IBBH', name_hash(key), 2, 1, len(values)))
            values.append(struct.unpack('<I', struct.pack('<f', value))[0])
        else:
            attrs.extend(struct.pack('<IBBH', name_hash(key), 4, 1, len(values)))
            values.append(string(value))
    values[0] = bits
    body.extend(struct.pack('<3I', string(category), 1, name_hash(category)))
    body.extend(struct.pack('<5I', record_name, len(values), len(props), first, name_hash(RECORD)))
    body.extend(struct.pack('<%dI' % len(values), *values))
    values_total += len(values)

data = b''.join((
    b'GADB', struct.pack('<6I', 6, len(strings), len(KINDS), len(KINDS), values_total, len(attrs) // 8),
    bytes(strings), bytes(attrs), struct.pack('<I', len(KINDS)), bytes(body),
))
open(sys.argv[1], 'wb').write(data)
print(len(data), 'bytes, md5', hashlib.md5(data).hexdigest())
