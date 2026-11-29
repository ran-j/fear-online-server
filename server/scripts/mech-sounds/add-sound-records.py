# Armored Front (TCP_EPA_TH_01): the robot had no movement sounds for its
# pilot. The first-person robot animations (char_05.arch01) carry the frame
# keys "bute_sound_key ch_epa_pl_move_lft" / "..._rt" (steps) and
# "ch_epa_pl_rattle_lft" / "..._rt", and the third-person ones
# "ch_pa_move_sm"; Game\database\Loki.gamedb has no Sound record of those
# names, only ch_epa_pl_move, ch_epa_pl_rattle and ch_pa_move, so the key
# found nothing to play (gun and rocket sounds are other records). This adds
# the missing records as copies of the ones that exist: same settings, same
# waves (the copy keeps the original's sound bank entry).
#
# GADB v6: [magic, ver, string table size, categories, records, values,
# attributes], string table, attributes (8 bytes: name hash, type, count,
# value index), then per category [name, record count, name hash] and per
# record [name, values, attributes, first attribute, name hash] + values.
# Records are in name-hash order (the game searches by hash), so a new record
# goes in at its place and every record link (type 9: category << 16 |
# record index) to a later record of that category moves up by one.
#
# usage: add-sound-records.py <Loki.gamedb> <out> (needs gadb_hash_table.bin beside it)
import hashlib
import os
import struct
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
TABLE = open(os.path.join(HERE, 'gadb_hash_table.bin'), 'rb').read()
CATEGORY = 'Sound/Sound'
ADD = [  # (existing record, new record)
    ('ch_epa_pl_move', 'ch_epa_pl_move_lft'),
    ('ch_epa_pl_move', 'ch_epa_pl_move_rt'),
    ('ch_epa_pl_rattle', 'ch_epa_pl_rattle_lft'),
    ('ch_epa_pl_rattle', 'ch_epa_pl_rattle_rt'),
    ('ch_pa_move', 'ch_pa_move_sm'),
]
LINK = 9


def name_hash(text):
    r = 0
    for c in text.encode('latin1'):
        r = (TABLE[c] + 919 * r) & 0xffffffff
    return r


def parse(d):
    magic, ver, sts, ncat, nrec, nval, nattr = struct.unpack_from('<4s6I', d, 0)
    assert magic == b'GADB' and ver == 6, (magic, ver)
    strings = bytearray(d[28:28 + sts])
    p = 28 + sts
    attrs = [struct.unpack_from('<IBBH', d, p + 8 * i) for i in range(nattr)]
    p += 8 * nattr
    count, = struct.unpack_from('<I', d, p)
    assert count == ncat
    p += 4
    cats = []
    for _ in range(ncat):
        cn, cr, ch = struct.unpack_from('<3I', d, p)
        p += 12
        recs = []
        for _ in range(cr):
            rn, nv, na, fa, rh = struct.unpack_from('<5I', d, p)
            p += 20
            recs.append([rn, na, fa, rh, list(struct.unpack_from('<%dI' % nv, d, p))])
            p += 4 * nv
        cats.append([cn, ch, recs])
    assert p == len(d), (p, len(d))
    return strings, attrs, cats


def build(strings, attrs, cats):
    assert len(strings) % 4 == 0
    nrec = sum(len(c[2]) for c in cats)
    nval = sum(len(r[4]) for c in cats for r in c[2])
    out = bytearray(struct.pack('<4s6I', b'GADB', 6, len(strings), len(cats), nrec, nval, len(attrs)))
    out += strings
    for a in attrs:
        out += struct.pack('<IBBH', *a)
    out += struct.pack('<I', len(cats))
    for cn, ch, recs in cats:
        out += struct.pack('<3I', cn, len(recs), ch)
        for rn, na, fa, rh, vals in recs:
            out += struct.pack('<5I', rn, len(vals), na, fa, rh)
            out += struct.pack('<%dI' % len(vals), *vals)
    return bytes(out)


def text(strings, o):
    return strings[o:strings.index(b'\0', o)].decode('latin1')


def links(strings, attrs, cats):
    """Every record link as (owner, attribute, slot) -> (category, record) names."""
    out = {}
    for cn, ch, recs in cats:
        for rn, na, fa, rh, vals in recs:
            for hh, typ, cnt, idx in attrs[fa:fa + na]:
                if typ & 0x3f != LINK:
                    continue
                for k in range(cnt):
                    v = vals[idx + k]
                    c, r = v >> 16, v & 0xffff
                    target = (text(strings, cats[c][0]), text(strings, cats[c][2][r][0])) if c < len(cats) and r < len(cats[c][2]) else ('?', v)
                    out[(text(strings, cn), text(strings, rn), hh, k)] = target
    return out


src, dst = sys.argv[1:3]
data = open(src, 'rb').read()
strings, attrs, cats = parse(data)
assert build(strings, attrs, cats) == data, 'the file does not round-trip'
before = links(strings, attrs, cats)

ci = next(i for i, c in enumerate(cats) if text(strings, c[0]) == CATEGORY)
assert ci < 0x10000
for old, new in ADD:
    recs = cats[ci][2]
    names = [text(strings, r[0]) for r in recs]
    assert new not in names, new + ' is already there'
    source = recs[names.index(old)]
    assert [r[3] for r in recs] == sorted(r[3] for r in recs), 'records are not in hash order'
    h = name_hash(new)
    assert name_hash(old) == source[3], 'the hash table does not give the stored hash'
    assert h not in [r[3] for r in recs], 'hash collision for ' + new
    offset = len(strings)
    strings += new.encode('latin1') + b'\0'
    strings += b'\0' * (-len(strings) % 4)
    at = sum(1 for r in recs if r[3] < h)
    assert len(recs) + 1 < 0x10000
    recs.insert(at, [offset, source[1], source[2], h, list(source[4])])
    moved = 0
    for cn, ch, crecs in cats:
        for rn, na, fa, rh, vals in crecs:
            for hh, typ, cnt, idx in attrs[fa:fa + na]:
                if typ & 0x3f != LINK:
                    continue
                for k in range(cnt):
                    v = vals[idx + k]
                    if v >> 16 == ci and v != 0xffffffff and (v & 0xffff) >= at:
                        vals[idx + k] = v + 1
                        moved += 1
    print('%s: copy of %s, at %d of %d, %d link(s) moved up' % (new, old, at, len(recs), moved))

result = build(strings, attrs, cats)
strings2, attrs2, cats2 = parse(result)
after = links(strings2, attrs2, cats2)
assert set(before) <= set(after)
changed = [k for k in before if before[k] != after[k]]
assert not changed, changed[:5]
recs = cats2[ci][2]
assert [r[3] for r in recs] == sorted(r[3] for r in recs)
names = {text(strings2, r[0]): r for r in recs}
for old, new in ADD:
    assert names[new][4] == names[old][4] and names[new][3] == name_hash(new)
# Nothing else changed: taking the new records out again gives the old
# records, in order, with the same names and values (links aside).
strings0, attrs0, cats0 = parse(data)
assert attrs0 == attrs2 and len(cats0) == len(cats2)
added = {n for _, n in ADD}
for c0, c2 in zip(cats0, cats2):
    kept = [r for r in c2[2] if not (c2 is cats2[ci] and text(strings2, r[0]) in added)]
    assert len(kept) == len(c0[2]) and text(strings0, c0[0]) == text(strings2, c2[0]) and c0[1] == c2[1]
    for r0, r2 in zip(c0[2], kept):
        assert text(strings0, r0[0]) == text(strings2, r2[0]) and r0[1:4] == r2[1:4] and len(r0[4]) == len(r2[4])
        link_slots = {idx + k for hh, typ, cnt, idx in attrs0[r0[2]:r0[2] + r0[1]] if typ & 0x3f == LINK for k in range(cnt)}
        assert all(a == b for i, (a, b) in enumerate(zip(r0[4], r2[4])) if i not in link_slots)
open(dst, 'wb').write(result)
print('%d -> %d bytes, %d record link(s) checked, md5 %s' % (len(data), len(result), len(before), hashlib.md5(result).hexdigest()))
