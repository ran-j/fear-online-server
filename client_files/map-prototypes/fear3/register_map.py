# Registers converted maps the way the F.E.A.R. 2 maps were registered
# (F:/FEAR-Online-FEAR2-map-test-prep/registration/build_registration.py),
# on top of the LIVE files instead of the stock ones:
#   Loki.gamedb   Missions/MPLevels + Missions/MPMissions records cloned from
#                 TAM_Mansion, world path replaced, appended at the end of both
#                 categories (records are sorted by key hash, so a new key must
#                 hash above the last one; existing records keep their indices)
#   e3.Arch01     the client map table (XOR 9 CSV): TDM / FFA rows cloned from
#                 522 / 9522 (TAM_Mansion)
#   MapInfo.csv   the same rows for the lobby
# usage: register_map.py <maps.json> <live Loki.gamedb> <live e3.Arch01> <repo MapInfo.csv> <out dir>
# maps.json: [{"name": display, "key": record key, "world": "worlds\\...\\x.wld", "tdm": id, "ffa": id}]
import csv
import io
import json
import os
import struct
import sys

HEADER = struct.Struct('<4s6I')
CATEGORY = struct.Struct('<3I')
RECORD = struct.Struct('<5I')
ATTRIBUTE = struct.Struct('<IBBh')
WORD = struct.Struct('<I')
WORLD_ATTRIBUTE = 0x6BC3A4AA
LEVELS_ATTRIBUTE = 0xB082E44F
TEMPLATE = 'TAM_Mansion'
HASH_VALUES = {**{c: i for i, c in enumerate('abcdefghijklmnopqrstuvwxyz', 1)},
               **{c: i for i, c in enumerate('0123456789', 27)}, '_': 38}


def key_hash(key):
    r = 0
    for c in key.lower():
        r = (r * 919 + HASH_VALUES[c]) & 0xFFFFFFFF
    return r


def read_string(pool, offset):
    return pool[offset:pool.index(b'\0', offset)].decode('ascii')


class Db:
    def __init__(self, data):
        magic, ver, pool_size, ncat, nrec, nfield, nattr = HEADER.unpack_from(data)
        assert (magic, ver) == (b'GADB', 6)
        self.header = (magic, ver, pool_size, ncat, nrec, nfield, nattr)
        self.data = data
        self.pool = data[HEADER.size:HEADER.size + pool_size]
        self.attr_off = HEADER.size + pool_size
        o = self.attr_off + nattr * ATTRIBUTE.size
        assert WORD.unpack_from(data, o)[0] == ncat
        o += 4
        self.cats = {}
        recs = fields = 0
        for index in range(ncat):
            start = o
            name, count, _ = CATEGORY.unpack_from(data, o)
            o += CATEGORY.size
            rows = []
            for _ in range(count):
                rs = o
                key, size, acount, first, digest = RECORD.unpack_from(data, o)
                o += RECORD.size + size * 4
                rows.append(dict(key=key, digest=digest, fields=size, raw=data[rs:o]))
                recs += 1
                fields += size
            cname = self.pool[name:self.pool.index(b'\0', name)]
            if cname in (b'Missions/MPLevels', b'Missions/MPMissions'):
                for r in rows:
                    r['name'] = read_string(self.pool, r['key'])
                self.cats[cname.decode()] = dict(index=index, start=start, end=o, rows=rows)
        assert o == len(data) and recs == nrec and fields == nfield

    def record(self, cat, key):
        return next(r for r in self.cats[cat]['rows'] if r['name'] == key)

    def field_offset(self, rec, attr, typ):
        _, size, count, start, _ = RECORD.unpack_from(rec['raw'])
        for i in range(start, start + count):
            ident, flags, items, slot = ATTRIBUTE.unpack_from(self.data, self.attr_off + i * ATTRIBUTE.size)
            if ident == attr:
                assert flags & 63 == typ and items == 1 and 0 <= slot < size
                return RECORD.size + slot * 4
        raise KeyError(hex(attr))


def append_string(pool, value):
    off = len(pool)
    pool.extend(value.encode('ascii') + b'\0')
    pool.extend(bytes(-len(pool) % 4))
    return off


def build_gamedb(source, maps):
    db = Db(source)
    levels, missions = db.cats['Missions/MPLevels'], db.cats['Missions/MPMissions']
    lt, mt = db.record('Missions/MPLevels', TEMPLATE), db.record('Missions/MPMissions', TEMPLATE)
    wslot = db.field_offset(lt, WORLD_ATTRIBUTE, 4)
    lslot = db.field_offset(mt, LEVELS_ATTRIBUTE, 9)
    assert read_string(db.pool, WORD.unpack_from(lt['raw'], wslot)[0]) == 'worlds\\mp\\tam\\tam_mansion\\tam_mansion.wld'
    assert WORD.unpack_from(mt['raw'], lslot)[0] == (levels['index'] << 16) | levels['rows'].index(lt)
    pool = bytearray(db.pool)
    new = {'Missions/MPLevels': [], 'Missions/MPMissions': []}
    for pos, m in enumerate(sorted(maps, key=lambda m: key_hash(m['key']))):
        digest = key_hash(m['key'])
        koff = append_string(pool, m['key'])
        woff = append_string(pool, m['world'])
        level = bytearray(lt['raw'])
        WORD.pack_into(level, 0, koff)
        WORD.pack_into(level, wslot, woff)
        mission = bytearray(mt['raw'])
        WORD.pack_into(mission, 0, koff)
        WORD.pack_into(mission, lslot, (levels['index'] << 16) | (len(levels['rows']) + pos))
        for cat, row in (('Missions/MPLevels', level), ('Missions/MPMissions', mission)):
            c = db.cats[cat]
            last = WORD.unpack_from(new[cat][-1], 16)[0] if new[cat] else c['rows'][-1]['digest']
            if digest <= last or any(r['name'] == m['key'] for r in c['rows']):
                raise ValueError('%s (hash %08x) cannot be appended to %s (last %08x)' % (m['key'], digest, cat, last))
            WORD.pack_into(row, 16, digest)
            new[cat].append(bytes(row))
    tail = bytearray(source[db.attr_off:])
    for cat in sorted(new, key=lambda c: db.cats[c]['start'], reverse=True):
        c = db.cats[cat]
        WORD.pack_into(tail, c['start'] - db.attr_off + 4, len(c['rows']) + len(new[cat]))
        end = c['end'] - db.attr_off
        tail[end:end] = b''.join(new[cat])
    magic, ver, _, ncat, nrec, nfield, nattr = db.header
    out = HEADER.pack(magic, ver, len(pool), ncat, nrec + 2 * len(maps),
                      nfield + len(maps) * (lt['fields'] + mt['fields']), nattr) + bytes(pool) + bytes(tail)
    check = Db(out)
    for cat in new:
        old = [r['raw'] for r in db.cats[cat]['rows']]
        assert [r['raw'] for r in check.cats[cat]['rows'][:len(old)]] == old, 'an existing record changed'
    for m in maps:
        lv = check.record('Missions/MPLevels', m['key'])
        ms = check.record('Missions/MPMissions', m['key'])
        assert read_string(check.pool, WORD.unpack_from(lv['raw'], wslot)[0]) == m['world']
        assert WORD.unpack_from(ms['raw'], lslot)[0] == (levels['index'] << 16) | check.cats['Missions/MPLevels']['rows'].index(lv)
    # everything outside the two categories and the string pool is unchanged
    assert out[HEADER.size + len(pool):HEADER.size + len(pool) + db.header[6] * ATTRIBUTE.size] == \
        source[db.attr_off:db.attr_off + db.header[6] * ATTRIBUTE.size]
    return out


def xor_csv(data):
    return bytes(b if b in (10, 13) else b ^ 9 for b in data)


def extend_csv(source, maps):
    text = source.decode('utf-8-sig') if source[:3] == b'\xef\xbb\xbf' else source.decode('ascii')
    bom = source[:3] == b'\xef\xbb\xbf'
    reader = csv.DictReader(io.StringIO(text))
    rows = {int(r['MapIndex']): r for r in reader}
    ending = '\r\n' if '\r\n' in text else '\n'
    extra = io.StringIO()
    w = csv.DictWriter(extra, fieldnames=reader.fieldnames, lineterminator=ending)
    added = 0
    for m in maps:
        # (template row, its map, new id): TDM and FFA from Mansion, Soul King
        # (Ghost, MapMode 6) from Kill House's 618
        for tid, tmap, nid in ((522, TEMPLATE, m.get('tdm')), (9522, TEMPLATE, m.get('ffa')),
                               (618, 'TAM_Killhouse', m.get('ghost'))):
            if not nid:
                continue
            assert rows[tid]['MapName'] == tmap, tid
            if nid in rows:
                raise ValueError('map id %d is taken' % nid)
            row = rows[tid] | {'MapIndex': nid, 'MapName': m['key'], 'MapDisplay': m['name']}
            if tid != 618:  # Soul King rows keep Kill House's reward and order
                row |= {'DisplayOrder': m.get('order', 9950), 'WinRewardItem': 0, 'LoseRewardIndex': 0, 'DrawRewardIndex': 0}
            w.writerow(row)
            added += 1
    prefix = text if text.endswith('\n') else text + ending
    out = prefix + extra.getvalue()
    assert len(list(csv.DictReader(io.StringIO(out)))) == len(rows) + added
    return (b'\xef\xbb\xbf' if bom else b'') + out.encode('ascii')


def main():
    maps_path, gamedb, e3, mapinfo, out = sys.argv[1:6]
    maps = json.load(open(maps_path))
    files = {
        'Loki.gamedb': build_gamedb(open(gamedb, 'rb').read(), maps),
        'e3.Arch01': xor_csv(extend_csv(xor_csv(open(e3, 'rb').read()), maps)),
        'MapInfo.csv': extend_csv(open(mapinfo, 'rb').read(), maps),
    }
    os.makedirs(out, exist_ok=True)
    for name, data in files.items():
        open(os.path.join(out, name), 'wb').write(data)
        print(name, len(data))
    for m in maps:
        print('%s: key %s (hash %08x), TDM %s, FFA %s, Soul King %s, %s' % (
            m['name'], m['key'], key_hash(m['key']), m.get('tdm'), m.get('ffa'), m.get('ghost'), m['world']))


if __name__ == '__main__':
    main()
