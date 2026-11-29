# usage: worldscan.py <worlds folder> [needle ...]
# For every server world file (.wldsrvr) counts how often some object class
# names and other strings occur, and gives the file sizes.
import os
import sys

root = sys.argv[1]
needles = sys.argv[2:] or ['AINavMesh', 'AINode', 'AISpawner', 'AIRegion', 'GameStartPoint', 'StartPoint', 'CharacterProxy',
                           'Ghostmode', 'MultiPlayer', 'Scenario', 'WeaponItem', 'Trigger']
print('%-34s %9s ' % ('world', 'size') + ' '.join('%s' % n[:10].rjust(10) for n in needles))
for d, _, files in os.walk(root):
    for f in sorted(files):
        if not f.lower().endswith('.wldsrvr'):
            continue
        b = open(os.path.join(d, f), 'rb').read()
        print('%-34s %9d ' % (f[:-8][:34], len(b)) + ' '.join('%10d' % b.count(n.encode('latin1')) for n in needles))
