# Publishes a package_release.py stage into the launcher patch overlay: new
# packages first, then the replaced ones, the manifest last, each replaced
# atomically. Replaced files and the manifest are kept in <stage>/previous;
# the list of new files is <stage>/previous/new.txt (rollback deletes them).
# Client only: nothing is restarted.
# usage: publish_release.py <stage> <overlay> <live manifest sha256>
# Rollback: copy <stage>/previous/* back (manifest last), delete the files in new.txt.
import hashlib
import os
import shutil
import sys
from pathlib import Path

stage, overlay = Path(sys.argv[1]), Path(sys.argv[2])
expected = sys.argv[3]
items = [line.split(' ', 1) for line in (stage / 'files.txt').read_text().splitlines()]
sums = dict(reversed(line.split('  ', 1)) for line in (stage / 'release.sha256').read_text().splitlines())
assert set(sums) == {p for _, p in items}
assert hashlib.sha256((overlay / 'PrerequisiteList.xml').read_bytes()).hexdigest() == expected, \
    'another release changed the live manifest'
for kind, p in items:
    assert hashlib.sha256((stage / p).read_bytes()).hexdigest() == sums[p], p
    if kind in ('new', 'override'):
        assert not (overlay / p).exists(), 'already there: ' + p
    else:
        assert (overlay / p).is_file(), p
previous = stage / 'previous'
previous.mkdir()
(previous / 'new.txt').write_text(''.join(p + '\n' for k, p in items if k in ('new', 'override')))
for kind, p in items:
    if kind not in ('new', 'override'):
        (previous / p).parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(overlay / p, previous / p)
order = [x for x in items if x[0] in ('new', 'override')] + [x for x in items if x[0] == 'replace'] + [x for x in items if x[0] == 'manifest']
done = []
try:
    for kind, p in order:
        dest = overlay / p
        dest.parent.mkdir(parents=True, exist_ok=True)
        tmp = dest.with_name('.' + dest.name + '.staged')
        shutil.copyfile(stage / p, tmp)
        os.chmod(tmp, 0o644)
        os.replace(tmp, dest)
        done.append((kind, p))
except BaseException:
    for kind, p in reversed(done):
        if kind in ('new', 'override'):
            (overlay / p).unlink()
        else:
            shutil.copyfile(previous / p, overlay / p)
    raise
print('published %d new, %d replaced, manifest' % (sum(k in ('new', 'override') for k, _ in done), sum(k == 'replace' for k, _ in done)))
