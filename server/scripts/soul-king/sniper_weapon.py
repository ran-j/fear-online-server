# Soul King sniper weapon. The sniper soldier (Character/Models TakeAI_SNIPER_sniperN) carries
# Arsenal/Weapons/"Sniper Rifle", an old AI rifle whose first-person reload looked wrong when a specter
# took over the soldier's body and got the rifle (owner, 2026-11-28). Its DefaultWeapon link is
# repointed to Arsenal/Weapons/1_Sniper_M40A3, a multiplayer sniper with proper first-person animations
# that also has an AI record (Arsenal/Weapons/AI/1_Sniper_M40A3), so the soldier can still use it.
# Exactly one 4-byte link value changes; everything else is checked to be identical.
#
# usage: sniper_weapon.py <in Loki.gamedb> <out Loki.gamedb>
import os
import struct
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
TABLE = open(os.path.join(HERE, 'gadb_hash_table.bin'), 'rb').read()
MODEL = 'TakeAI_SNIPER_sniperN'
OLD = 'Sniper Rifle'
NEW = '1_Sniper_M40A3'


def name_hash(text):
    r = 0
    for c in text.encode('latin1'):
        r = (TABLE[c] + 919 * r) & 0xffffffff
    return r


def parse(d):
    """(string reader, categories [(name, [(record name, attrs [(hash, type, count, index)], values offset)])])"""
    _, ver, sts, ncat, nrec, nval, nattr = struct.unpack_from('<4s6I', d, 0)
    st = d[28:28 + sts]

    def s(o):
        return st[o:st.index(b'\0', o)].decode('latin1')
    p = 28 + sts
    attrs = [struct.unpack_from('<IBBH', d, p + 8 * i) for i in range(nattr)]
    p += 8 * nattr
    ncat2, = struct.unpack_from('<I', d, p)
    p += 4
    cats = []
    for _ in range(ncat2):
        cn, cr, _cx = struct.unpack_from('<3I', d, p)
        p += 12
        recs = []
        for _ in range(cr):
            rn, nv, na, fa, _rx = struct.unpack_from('<5I', d, p)
            p += 20
            recs.append((s(rn), [attrs[fa + i] for i in range(na)], p))
            p += 4 * nv
        cats.append((s(cn), recs))
    return s, cats


def patch(raw):
    _, cats = parse(raw)
    cat_index = {name: i for i, (name, _) in enumerate(cats)}
    weapons = cats[cat_index['Arsenal/Weapons']][1]
    rec_index = {name: i for i, (name, _, _) in enumerate(weapons)}
    old_link = (cat_index['Arsenal/Weapons'] << 16) | rec_index[OLD]
    new_link = (cat_index['Arsenal/Weapons'] << 16) | rec_index[NEW]
    models = cats[cat_index['Character/Models']][1]
    rec = next(r for r in models if r[0] == MODEL)
    want = name_hash('DefaultWeapon')
    hh, typ, cnt, idx = next(a for a in rec[1] if a[0] == want)
    assert typ & 0x3f in (9, 10), 'DefaultWeapon is not a link'
    out = bytearray(raw)
    changed = 0
    for k in range(cnt):
        at = rec[2] + 4 * (idx + k)
        v, = struct.unpack_from('<I', raw, at)
        if v == old_link:
            struct.pack_into('<I', out, at, new_link)
            changed += 1
    assert changed == 1, 'expected one %s link in %s.DefaultWeapon, found %d' % (OLD, MODEL, changed)
    diff = [i for i in range(len(raw)) if raw[i] != out[i]]
    assert len(raw) == len(out) and len(diff) <= 4 and max(diff) - min(diff) < 4
    return bytes(out), old_link, new_link


if __name__ == '__main__':
    src, dst = sys.argv[1:3]
    data, old, new = patch(open(src, 'rb').read())
    open(dst, 'wb').write(data)
    print('%s: %s.DefaultWeapon %#x (%s) -> %#x (%s)' % (dst, MODEL, old, OLD, new, NEW))
