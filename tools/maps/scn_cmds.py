# usage: scn_cmds.py <objs.txt> [verb-regex]
# Without a regex: every distinct message sent to 'system' / 'player' / 'activator' (verb + count),
# and every message target that is not an object of the world.
# With a regex: every object.property whose command text matches it.
import collections
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import scn

objs = scn.load(sys.argv[1])
names = collections.defaultdict(list)
for o in objs:
    names[o.name.lower()].append(o.cls)

MSG = re.compile(r'msg\s+(<[^>]*>)?([^\s();]+)\s*(\(([^()]*(\([^()]*\))?[^()]*)\)|[^;()]+)?', re.I)


def commands():
    for o in objs:
        for k, (t, v) in o.props.items():
            if 4 <= t <= 8 and ('msg ' in v.lower()):
                yield o, k, scn.text(v) if not v.startswith("t") else v


if len(sys.argv) > 2:
    rx = re.compile(sys.argv[2], re.I)
    for o, k, text in commands():
        if rx.search(text):
            print('%s %s .%s\n    %s' % (o.cls, o.name, k, text[:1500]))
    sys.exit()

special = collections.defaultdict(collections.Counter)
missing = collections.defaultdict(list)
for o, k, text in commands():
    for m in MSG.finditer(text):
        target = m.group(2)
        body = (m.group(4) or m.group(3) or '').strip()
        tl = target.lower()
        if tl in ('system', 'player', 'activator', 'sender', 'self', 'activeplayer', 'servershell'):
            verb = body.split()[0].lower() if body else ''
            special[tl][verb] += 1
        elif tl not in names and '*' not in tl:
            missing[target].append('%s.%s' % (o.name, k))
for tl in special:
    print(tl + ':', ', '.join('%s %d' % kv for kv in sorted(special[tl].items())))
print('targets that are no object of this world: %d' % len(missing))
for t in sorted(missing, key=str.lower):
    print('   %-40s <- %s' % (t, ', '.join(missing[t][:3]) + (' ...%d' % len(missing[t]) if len(missing[t]) > 3 else '')))
