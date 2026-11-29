# Publishes the x3.xem replacement into the launcher patch overlay: the package
# first, the manifest last, each put in place atomically. The previous manifest
# is kept in <stage>/previous (the package is new to the overlay: before this
# the lobby served the copy built into it).
# usage: publish_x3.py <stage> <overlay> <live manifest sha256>
from pathlib import Path
import hashlib, os, shutil, sys

stage, overlay = map(Path, sys.argv[1:3])
expected = sys.argv[3]
dest = {
    'x3.xem.pd': overlay / 'ClientFear/Prerequisite/xigncode_r/x3.xem.pd',
    'PrerequisiteList.xml': overlay / 'PrerequisiteList.xml',
}
sums = dict(line.split() for line in (stage / 'release.sha256').read_text().splitlines())
sums = {name: sha for sha, name in sums.items()}
assert set(sums) == set(dest), sums
assert hashlib.sha256(dest['PrerequisiteList.xml'].read_bytes()).hexdigest() == expected, 'another release changed the live manifest'
for name, sha in sums.items():
    assert hashlib.sha256((stage / name).read_bytes()).hexdigest() == sha, name
assert not dest['x3.xem.pd'].exists(), 'the overlay already has an x3.xem package'
previous = stage / 'previous'
previous.mkdir()
shutil.copy2(dest['PrerequisiteList.xml'], previous / 'PrerequisiteList.xml')
dest['x3.xem.pd'].parent.mkdir(mode=0o755, exist_ok=True)
for name in ('x3.xem.pd', 'PrerequisiteList.xml'):
    tmp = dest[name].with_name('.' + dest[name].name + '.staged')
    shutil.copyfile(stage / name, tmp)
    os.chmod(tmp, 0o644)
    os.replace(tmp, dest[name])
    print('published', name)
