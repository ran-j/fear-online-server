# Keyframer key commands of a level: every printable string in a .wld that holds a 'msg ' command, with its offset.
# usage: keyscan.py <world.wld>
import re, sys
d = open(sys.argv[1], 'rb').read()
n = 0
for m in re.finditer(rb'[\x20-\x7e]{6,}', d):
    s = m.group().decode('latin1')
    if 'msg ' in s.lower():
        n += 1
        print(m.start(), s)
print('total', n, file=sys.stderr)
