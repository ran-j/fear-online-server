# Counts the objects of a level dump (objs.txt from objdump_safe.py) by class.
import collections
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import scn

for p in sys.argv[1:]:
    objs = scn.load(p)
    c = collections.Counter(o.cls for o in objs)
    print(os.path.basename(os.path.dirname(p)), len(objs))
    print('  ' + ', '.join('%s %d' % kv for kv in c.most_common(80)))
    # which properties ever hold a command (contain "msg " or ";")
    cmdprops = collections.Counter()
    for o in objs:
        for k, (t, v) in o.props.items():
            if 4 <= t <= 8 and ('msg ' in v or 'delay ' in v):
                cmdprops[(o.cls, k)] += 1
    bycls = collections.defaultdict(list)
    for (cls, k), n in cmdprops.items():
        bycls[cls].append('%s %d' % (k, n))
    for cls in sorted(bycls):
        print('  cmd props %-22s %s' % (cls, ', '.join(sorted(bycls[cls]))[:400]))
