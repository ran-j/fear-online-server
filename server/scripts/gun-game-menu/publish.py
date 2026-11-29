# Publishes staged client packages into the launcher patch overlay: packages
# first, the manifest last, each replaced atomically; the previous files are
# kept in <stage>/previous. usage: publish.py <stage> <overlay> <live manifest sha256>
from pathlib import Path
import hashlib, os, shutil, sys

stage, overlay = map(Path, sys.argv[1:3])
expected = sys.argv[3]
menu = 'ClientFear/Prerequisite/game/interface/menu'
dest = {
    'e3.arch01.pd': overlay / 'ClientFear/Prerequisite/e3.arch01.pd',
    'mp.gfx.pd': overlay / menu / 'mp.gfx.pd',
    'main.gfx.pd': overlay / menu / 'main.gfx.pd',
    'PrerequisiteList.xml': overlay / 'PrerequisiteList.xml',
}
sums = dict(line.split() for line in (stage / 'release.sha256').read_text().splitlines())
assert set(sums) == set(dest), sums
assert hashlib.sha256(dest['PrerequisiteList.xml'].read_bytes()).hexdigest() == expected, 'another release changed the live manifest'
for name, sha in sums.items():
    assert hashlib.sha256((stage / name).read_bytes()).hexdigest() == sha, name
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
