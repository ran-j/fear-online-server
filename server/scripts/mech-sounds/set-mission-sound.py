# Armored Front (TCP_EPA_TH_01): load the map's own sound bank.
#
# With "SoundReportPlaySounds" 1 the client shows what happens: every robot
# sound is asked for (ch_epa_pl_move, ch_epa_pl_rattle, ft_pa_pilot_lft,
# ch_epa_shield_lp, ...) and answered "found[n]", and the only bank loaded
# for the level is snd\vox_tcp.snd. All those sounds are in
# snd\tcp_epa_th_01.snd. The engine loads, per level: the fixed banks of the
# game mode (sub_47B9F2), the localized twin of the world's bank
# (snd\en\<map>.snd, an empty stub in this client: "Unable to load
# resource") and whatever the mission record lists in "MissionSound"
# (sub_47BB69). RAG_Town lists its own bank there ('snd\rag_town.snd'); the
# TCP_EPA_TH_01 record has one empty entry. This fills it in.
#
# usage: set-mission-sound.py <Loki.gamedb> <out>
import hashlib
import os
import struct
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
TABLE = open(os.path.join(HERE, 'gadb_hash_table.bin'), 'rb').read()
CATEGORY = 'Missions/MPLevels'
# The other maps: the bank each world names (seen in a client log as the
# localized twin it could not load, snd/en/<bank>.snd) and that exists in
# Game/snd. PvE and the F.E.A.R. 2 maps are not in this list: their records
# already hold other banks, or no log shows the name of their bank.
SET = {
    'TCP_EPA_TH_01': 'snd\\tcp_epa_th_01.snd',
    'TAM_Rooftop': 'snd\\tam_rooftop.snd',
    'TAM_Rooftop_Light': 'snd\\tam_rooftop.snd',
    'TAM_Killhouse': 'snd\\tam_killhouse.snd',
    'TAM_Mansion': 'snd\\tam_mansion.snd',
    'TAM_RuinCity': 'snd\\tam_ruincity.snd',
    'TAM_Gore_Mansion': 'snd\\tam_gore_mansion.snd',
    'SSM_Downfall': 'snd\\smm_downfall.snd',
    'TDM_PentHouse': 'snd\\tdm_penthouse.snd',
    'TDM__Laboratory': 'snd\\tdm_laboratory.snd',
    'TDM_Airport': 'snd\\tdm_airport.snd',
}
ATTRIBUTE = 'MissionSound'


def name_hash(text):
    r = 0
    for c in text.encode('latin1'):
        r = (TABLE[c] + 919 * r) & 0xffffffff
    return r


def parse(d):
    magic, ver, sts, ncat, nrec, nval, nattr = struct.unpack_from('<4s6I', d, 0)
    assert magic == b'GADB' and ver == 6
    strings = bytearray(d[28:28 + sts])
    p = 28 + sts
    attrs = [struct.unpack_from('<IBBH', d, p + 8 * i) for i in range(nattr)]
    p += 8 * nattr
    count, = struct.unpack_from('<I', d, p)
    p += 4
    cats = []
    for _ in range(count):
        cn, cr, ch = struct.unpack_from('<3I', d, p)
        p += 12
        recs = []
        for _ in range(cr):
            rn, nv, na, fa, rh = struct.unpack_from('<5I', d, p)
            p += 20
            recs.append([rn, na, fa, rh, list(struct.unpack_from('<%dI' % nv, d, p))])
            p += 4 * nv
        cats.append([cn, ch, recs])
    assert p == len(d)
    return strings, attrs, cats


def build(strings, attrs, cats):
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
            out += struct.pack('<5I', rn, len(vals), na, fa, rh) + struct.pack('<%dI' % len(vals), *vals)
    return bytes(out)


def text(strings, o):
    return strings[o:strings.index(b'\0', o)].decode('latin1')


src, dst = sys.argv[1:3]
data = open(src, 'rb').read()
strings, attrs, cats = parse(data)
assert build(strings, attrs, cats) == data
want = name_hash(ATTRIBUTE)
done = 0
for cn, ch, recs in cats:
    if text(strings, cn) != CATEGORY:
        continue
    for rn, na, fa, rh, vals in recs:
        bank = SET.get(text(strings, rn))
        if not bank:
            continue
        for hh, typ, cnt, idx in attrs[fa:fa + na]:
            if hh != want:
                continue
            assert typ & 0x3f == 4 and cnt == 1, (typ, cnt)
            if text(strings, vals[idx]) == bank:
                done += 1
                print('%s / %s : already %s' % (CATEGORY, text(strings, rn), bank))
                continue
            assert text(strings, vals[idx]) == '', 'the record already lists ' + text(strings, vals[idx])
            offset = len(strings)
            strings += bank.encode('latin1') + b'\0'
            strings += b'\0' * (-len(strings) % 4)
            vals[idx] = offset
            done += 1
            print('%s / %s : %s = %s' % (CATEGORY, text(strings, rn), ATTRIBUTE, bank))
assert done == len(SET), done
result = build(strings, attrs, cats)
s2, a2, c2 = parse(result)
assert a2 == attrs and len(c2) == len(cats)
open(dst, 'wb').write(result)
print('%d -> %d bytes, md5 %s' % (len(data), len(result), hashlib.md5(result).hexdigest()))
