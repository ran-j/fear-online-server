# Files of maps9 that differ from the live build (maps8), laid out as a client root (Game\...),
# plus keys.txt: their lowercase package keys (game/worlds/...).
# usage: collect_release.py <f3 scratch> <release dir>
import hashlib
import os
import shutil
import sys

S, R = sys.argv[1:3]
B = chr(92)


def h(p):
    return hashlib.sha256(open(p, 'rb').read()).hexdigest()


out = {}
for m in ['lockdown', 'tarmac', 'oilrig']:
    base = os.path.join(S, os.environ.get('NEW','maps9'), m)
    for dp, _, fs in os.walk(base):
        for f in fs:
            p = os.path.join(dp, f)
            rel = os.path.relpath(p, base)
            q = os.path.join(S, os.environ.get('BASE','maps8'), m, rel)
            if os.path.exists(q) and h(p) == h(q):
                continue
            game = rel if rel.startswith('Game') else os.path.join('Game', 'worlds', 'mp', 'f3', m, rel)
            if game in out and h(out[game]) != h(p):
                print('two versions of %s: keeping the %s one' % (game, m))  # shared asset, the later map wins
            out[game] = p
for game, p in out.items():
    d = os.path.join(R, 'client', game)
    os.makedirs(os.path.dirname(d), exist_ok=True)
    shutil.copyfile(p, d)
keys = sorted(g.lower().replace(os.sep, '/').replace(B, '/') for g in out)
open(os.path.join(R, 'keys.txt'), 'w', newline='\n').write('\n'.join(keys) + '\n')
print(len(out), 'files', sum(os.path.getsize(p) for p in out.values()) // 1000, 'KB')
