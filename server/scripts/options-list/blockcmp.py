# Compares the action blocks of the live and the rebuilt menu files (listings
# made by the scratchpad tools/as2dis.py: <name>_live.txt and <name>_new.txt
# in the current folder) and says which blocks differ and what changed in
# them. Only the two option list classes may differ.
import re


def blocks(p):
    out = []
    cur = None
    for line in open(p, encoding='utf-8', errors='replace'):
        if line.startswith('#### '):
            cur = [line.strip(), []]
            out.append(cur)
            continue
        if cur is not None and line.strip():
            x = re.sub(r'^[0-9a-f]{6} ', '', line.rstrip())
            x = re.sub(r'(Jump|If) -> \w+', r'\1', x)
            x = re.sub(r'-> ?[0-9a-fx]+', '->', x)
            cur[1].append(x)
    return out


for m in ('mp', 'main'):
    a = blocks(m + '_live.txt')
    b = blocks(m + '_new.txt')
    diff = [i for i, (x, y) in enumerate(zip(a, b)) if x[1] != y[1]]
    print(m, 'blocks', len(a), len(b), 'differing:', len(diff))
    for i in diff:
        new = ' '.join(b[i][1])
        old = ' '.join(a[i][1])
        print('   block', i, 'lines', len(a[i][1]), '->', len(b[i][1]),
              '| EnvironmentList class:', "'EnvironmentList'" in new, '| EnvironmentOptionPanel class:', "'EnvironmentOptionPanel'" in new,
              '| m_bAdult', old.count('m_bAdult'), '->', new.count('m_bAdult'),
              '| GetItem', old.count("'GetItem'"), '->', new.count("'GetItem'"),
              '| m_nIndex', old.count("'m_nIndex'"), '->', new.count("'m_nIndex'"))
