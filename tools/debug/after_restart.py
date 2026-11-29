# usage: after_restart.py <worker log>...
# For every checkpoint restart: the highest character id that had died before it (ids grow as
# characters are created), then every character death in the next 3 minutes, marked OLD when its
# id is below the newest id seen before the restart, with bursts (deaths within 0.3 s) collapsed.
import re
import sys

T = re.compile(r'^\[(\d\d):(\d\d):(\d\d)\.(\d+)\] (.*)')


def secs(m):
    return int(m.group(1)) * 3600 + int(m.group(2)) * 60 + int(m.group(3)) + int(m.group(4)) / 1000.0


for path in sys.argv[1:]:
    print('==', path.replace('\\', '/').split('/')[-1])
    deaths = []   # (t, id)
    events = []   # (t, text)
    seen = set()
    for line in open(path, encoding='latin1'):
        m = T.match(line)
        if not m:
            continue
        t, text = secs(m), m.group(5)
        d = re.search(r'Character noname(\d+) is missing animation', text)
        if d:
            cid = int(d.group(1))
            if (cid, int(t)) not in seen:
                seen.add((cid, int(t)))
                seen.add((cid, int(t) + 1))
                deaths.append((t, cid))
        elif 'restart: round' in text and 'restarted' in text:
            events.append((t, 'RESTART ' + text[:40]))
        elif 'ROUND_END_Callback' in text:
            events.append((t, 'round end'))
        elif 'Loading world' in text:
            events.append((t, 'WORLD ' + text[-40:]))
    for t, text in events:
        if not text.startswith('RESTART'):
            continue
        before = [c for (dt, c) in deaths if dt < t]
        newest = max(before) if before else 0
        nxt = min([et for (et, x) in events if et > t + 1 and (x == 'round end' or x.startswith('WORLD'))] + [t + 600])
        after = [(dt, c) for (dt, c) in deaths if t <= dt <= nxt + 0.5]
        hh = '%02d:%02d:%02d' % (t // 3600, t % 3600 // 60, t % 60)
        print('  %s %s; newest id dead before: %d; next round end +%.0f s' % (hh, text, newest, nxt - t))
        i = 0
        while i < len(after):
            j = i
            while j + 1 < len(after) and after[j + 1][0] - after[j][0] < 0.3:
                j += 1
            group = after[i:j + 1]
            old = sum(1 for (_, c) in group if c <= newest + 3)
            ids = ','.join(str(c) for (_, c) in group[:12])
            print('      +%5.1f s  %2d death(s)%s  ids %s%s' % (group[0][0] - t, len(group), ' (burst)' if len(group) > 2 else '',
                                                              ids, '  [%d old]' % old if old else ''))
            i = j + 1
