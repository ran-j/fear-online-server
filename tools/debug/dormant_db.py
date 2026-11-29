# usage: dormant_db.py <Loki.gamedb>
# What the game database says about dormant AI: damage types that wake them, the wait time and
# sleep alignment constants, and which records mention the Dormant sensor.
import struct
import sys

sys.path.insert(0, r'C:/fear-online-server\server\scripts\soul-king\local-test')
import gadb

s, cats = gadb.load(sys.argv[1])
H = {gadb.h(n): n for n in ('WakeDormantAI', 'DormantWaitTime', 'Dormant_SleepAlignment', 'AIDefeatable', 'Name',
                            'Dormant_WakePersistentClientFX_Index', 'DormantInitialWakeSound', 'DormantLoopedWakeSound')}


def val(typ, cnt, idx, vals):
    t = typ & 0x3f
    out = []
    if t == 1:
        return [str((vals[0] >> idx) & 1)]
    for k in range(max(cnt, 1)):
        v = vals[idx + k] if idx + k < len(vals) else None
        if v is None:
            out.append('?')
        elif 4 <= t <= 8:
            try:
                out.append(s(v))
            except Exception:
                out.append('<str %d>' % v)
        elif t == 2:
            out.append('%g' % struct.unpack('<f', struct.pack('<I', v))[0])
        elif t == 3:
            out.append('%d' % struct.unpack('<i', struct.pack('<I', v))[0])
        else:
            out.append('t%d:%#x' % (t, v))
    return out


for ci, (cn, recs) in enumerate(cats):
    for ri, (rn, ats, vals) in enumerate(recs):
        for hh, typ, cnt, idx in ats:
            if hh in H and H[hh] not in ('Name', 'AIDefeatable'):
                v = val(typ, cnt, idx, vals)
                if H[hh] == 'WakeDormantAI' and v == ['0']:
                    continue
                print('%-44s [%s] %s = %s' % (cn, rn, H[hh], ', '.join(v)))
# records whose string values include 'Dormant'
seen = 0
for cn, recs in cats:
    for rn, ats, vals in recs:
        for hh, typ, cnt, idx in ats:
            if 4 <= (typ & 0x3f) <= 8:
                v = val(typ, cnt, idx, vals)
                if any(x == 'Dormant' for x in v):
                    seen += 1
                    if seen <= 60:
                        print('uses "Dormant": %-40s [%s] (%d values in the list)' % (cn, rn, len(v)))
print('records listing Dormant:', seen)
