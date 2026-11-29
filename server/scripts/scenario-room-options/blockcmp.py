# Compares the action blocks of the live and the rebuilt lobby menu
# (main_live.txt and main_new.txt in the current folder, made by the scratchpad
# tools/as2dis.py) and prints the lines that differ. Only the two wait room
# classes (RoomInfoPanel, WaitRoomPage) may differ.
import difflib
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


a = blocks('main_live.txt')
b = blocks('main_new.txt')
diff = [i for i, (x, y) in enumerate(zip(a, b)) if x[1] != y[1]]
print('blocks', len(a), len(b), 'differing:', diff)
for i in diff:
    new = ' '.join(b[i][1])
    print('== block', i, a[i][0], 'lines', len(a[i][1]), '->', len(b[i][1]),
          '| RoomInfoPanel:', "'RoomInfoPanel'" in new, '| WaitRoomPage:', "'WaitRoomPage'" in new)
    for line in difflib.unified_diff(a[i][1], b[i][1], lineterm='', n=2):
        if not line.startswith(('---', '+++')):
            print('   ', line[:150])
