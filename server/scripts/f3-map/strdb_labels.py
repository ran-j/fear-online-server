# Map names for the menus: the map picker shows the string "Z_Map_<name>" of
# Game\database_string\...\Loki.strdb (SKDB v5) for a map's MapDisplay and
# MapName; without them it shows "Invalid String ID". Adds both keys for the
# converted F.E.A.R. 3 maps with new texts (the F.E.A.R. 2 maps' keys, added by
# map-picker-labels/patch_labels.py, reuse existing MP_LEVEL_* texts).
#
# SKDB v5: "SKDB", 5, key count, key count + text count, voice count, pool size;
# pool = keys (ASCII, NUL, 4-byte aligned, sorted ignoring case), texts
# (UTF-16, NUL NUL, 4-byte aligned), voices (ASCII, NUL, aligned); then per
# key (text index, voice index). Voice indexes are ordinals, so texts can be
# appended.
# usage: strdb_labels.py <in Loki.strdb> <out Loki.strdb>
import struct
import sys

LABELS = [  # (MapDisplay, MapName, text)
    ('Tarmac', 'FEAR3_WU4_Tarmac', 'Tarmac'),
    ('Lockdown', 'FEAR3_57_Lockdown', 'Lockdown'),
    ('Oil Rig', 'FEAR3_AR_OilRig', 'Oil Rig'),
]


def unpack(d):
    magic, ver, kc, wide_end, vc, pool = struct.unpack_from('<4s5I', d, 0)
    assert (magic, ver) == (b'SKDB', 5)
    o = 24
    keys = []
    for _ in range(kc):
        e = d.index(0, o)
        keys.append(d[o:e])
        o = (e + 4) & ~3
    texts = []
    for _ in range(wide_end - kc):
        e = o
        while d[e:e + 2] != b'\0\0':
            e += 2
        texts.append(d[o:e])
        o = (e + 5) & ~3
    voices_at = o
    for _ in range(vc):
        o = (d.index(0, o) + 4) & ~3
    assert o == 24 + pool and len(d) - o == 8 * kc
    values = [struct.unpack_from('<2I', d, o + 8 * i) for i in range(kc)]
    return dict(keys=keys, texts=texts, voices=d[voices_at:o], vc=vc, values=values)


def pack(t):
    order = sorted(range(len(t['keys'])), key=lambda i: t['keys'][i].lower())
    kb = b''.join(t['keys'][i] + b'\0' * (4 - len(t['keys'][i]) % 4) for i in order)
    tb = bytearray()
    for s in t['texts']:
        tb += s + b'\0\0'
        tb += b'\0' * (-len(tb) % 4)
    pool = kb + bytes(tb) + t['voices']
    return (struct.pack('<4s5I', b'SKDB', 5, len(t['keys']), len(t['keys']) + len(t['texts']), t['vc'], len(pool)) + pool
            + b''.join(struct.pack('<2I', *t['values'][i]) for i in order))


def patch(raw):
    t = unpack(raw)
    assert pack(t) == raw, 'does not round-trip'
    have = {k.lower() for k in t['keys']}
    for display, key, text in LABELS:
        idx = len(t['texts'])
        t['texts'].append(text.encode('utf-16-le'))
        for name in (display, key):
            k = ('Z_Map_' + name).encode('ascii')
            assert k.lower() not in have, k
            t['keys'].append(k)
            t['values'].append((idx, 0))
    out = pack(t)
    check = unpack(out)
    lookup = dict(zip(check['keys'], check['values']))
    for display, key, text in LABELS:
        for name in (display, key):
            assert check['texts'][lookup[('Z_Map_' + name).encode('ascii')][0]].decode('utf-16-le') == text
    assert check['voices'] == t['voices']
    old = unpack(raw)
    old_lookup = dict(zip(old['keys'], old['values']))
    for k, v in old_lookup.items():  # every existing key still gives its text and voice
        assert check['texts'][lookup[k][0]] == old['texts'][v[0]] and lookup[k][1] == v[1]
    return out


if __name__ == '__main__':
    src, dst = sys.argv[1:3]
    data = patch(open(src, 'rb').read())
    open(dst, 'wb').write(data)
    print(dst, len(data))
