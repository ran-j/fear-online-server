# Publishes the staged Loki.gamedb package into the launcher patch overlay:
# the package first, the manifest last, each replaced atomically; the previous
# files are kept in <stage>/previous.
# usage: publish.py <stage> <overlay> <live manifest sha256>
from pathlib import Path
import hashlib
import os
import shutil
import sys

stage, overlay = map(Path, sys.argv[1:3])
expected = sys.argv[3]
dest = {
    'loki.gamedb.pd': overlay / 'ClientFear/Prerequisite/game/database/loki.gamedb.pd',
    'PrerequisiteList.xml': overlay / 'PrerequisiteList.xml',
}
sums = {}
for line in (stage / 'release.sha256').read_text().splitlines():
    sha, name = line.split()
    sums[name] = sha
assert set(dest) <= set(sums), sums
assert hashlib.sha256(dest['PrerequisiteList.xml'].read_bytes()).hexdigest() == expected, 'another release changed the live manifest'
for name in dest:
    assert hashlib.sha256((stage / name).read_bytes()).hexdigest() == sums[name], name
    assert dest[name].is_file(), name
previous = stage / 'previous'
previous.mkdir()
for name in dest:
    shutil.copy2(dest[name], previous / name)
applied = []
try:
    for name in dest:  # the manifest is last
        tmp = dest[name].with_name('.' + dest[name].name + '.staged')
        shutil.copyfile(stage / name, tmp)
        os.chmod(tmp, 0o644)
        os.replace(tmp, dest[name])
        applied.append(name)
except BaseException:
    for name in reversed(applied):
        shutil.copyfile(previous / name, dest[name])
    raise
print('published', ', '.join(applied))
