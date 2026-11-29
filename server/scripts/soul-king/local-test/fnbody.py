# usage: fnbody.py <all.c> <sub_XXXXXXXX | hex address> [max lines]
# Prints the decompiled body of a function, following thunks to the real one.
import re
import sys

path = sys.argv[1]
want = sys.argv[2]
limit = int(sys.argv[3]) if len(sys.argv) > 3 else 400
lines = open(path, encoding='utf-8', errors='replace').read().split('\n')
index = {}
for i, line in enumerate(lines):
    if line.startswith('// ===== '):
        m = re.match(r'// ===== ([0-9A-Fa-f]+) -> (\S+)', line)
        if m:
            index[m.group(2)] = i
            index[m.group(1).upper()] = i


def body(name):
    key = name if name in index else name.replace('sub_', '').upper()
    if key not in index:
        return None
    i = index[key]
    j = i + 1
    while j < len(lines) and not lines[j].startswith('// ===== '):
        j += 1
    return lines[i:j]


seen = set()
while True:
    b = body(want)
    if b is None:
        print('not found', want)
        break
    text = '\n'.join(b)
    m = re.search(r'attributes: thunk', text)
    t = re.search(r'return (sub_[0-9A-Fa-f]+|[A-Za-z_][A-Za-z0-9_]*)\(', text) if m else None
    if t and t.group(1) not in seen:
        seen.add(t.group(1))
        print('%s -> thunk -> %s' % (want, t.group(1)))
        want = t.group(1)
        continue
    print('\n'.join(b[:limit]))
    if len(b) > limit:
        print('... (%d more lines)' % (len(b) - limit))
    break
