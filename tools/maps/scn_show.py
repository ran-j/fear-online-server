# usage: scn_show.py <objs.txt> <class regex> [name regex] [-a]   (-a: all props, default only non-empty strings + a few)
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import scn

args = [a for a in sys.argv[1:] if a != '-a']
allp = '-a' in sys.argv
objs = scn.load(args[0])
crx = re.compile(args[1], re.I)
nrx = re.compile(args[2], re.I) if len(args) > 2 else None
for o in objs:
    if not crx.fullmatch(o.cls):
        continue
    if nrx and not nrx.search(o.name):
        continue
    print('%s %s pos (%.0f %.0f %.0f)' % ((o.cls, o.name) + o.pos))
    for k, (t, v) in o.props.items():
        if allp:
            print('    %-26s %s' % (k, v))
            continue
        if 4 <= t <= 8:
            s = scn.text(v) if ', ' not in v else v
            if s in ('', "''", 'None', '<none>'):
                continue
            if isinstance(s, str) and not s.strip("', "):
                continue
            print('    %-26s %s' % (k, s))
        elif k in ('TeamID', 'Team', 'Round', 'StartOn', 'Active', 'TriggerDelay', 'NumberOfActivations', 'PlayerTriggered',
                   'AITriggered', 'TimeOut', 'PVE_Round', 'PVE_Timer', 'Locked', 'ActivationCount', 'SendDelay',
                   'TRIGGERDELAY', 'NUMBEROFACTIVATIONS', 'LOCKED', 'PVE_ROUND', 'DIMS') or 'PVE' in k.upper() or 'ROUND' in k.upper():
            print('    %-26s %s' % (k, v))
