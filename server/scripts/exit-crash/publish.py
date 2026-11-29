# Publishes the patched GameClient.dll into the launcher patch overlay: the
# package first, the manifest last, each put in place atomically. The previous
# manifest is kept in <stage>/previous (the package is new to the overlay:
# before this GameClient.dll was the stock file and was never served).
# No lobby or worker restart: the launcher picks it up at the next start.
# usage: publish.py <stage> <overlay> <live manifest sha256>
# Rollback: copy <stage>/previous/PrerequisiteList.xml back over the overlay's
# manifest, then delete ClientFear/Prerequisite/game/gameclient.dll.pd.
from pathlib import Path
import hashlib
import os
import shutil
import sys

stage, overlay = map(Path, sys.argv[1:3])
expected = sys.argv[3]
dest = {
    'gameclient.dll.pd': overlay / 'ClientFear/Prerequisite/game/gameclient.dll.pd',
    'PrerequisiteList.xml': overlay / 'PrerequisiteList.xml',
}
sums = {}
for line in (stage / 'release.sha256').read_text().splitlines():
    sha, name = line.split()
    sums[name] = sha
assert set(sums) == set(dest), sums
assert hashlib.sha256(dest['PrerequisiteList.xml'].read_bytes()).hexdigest() == expected, 'another release changed the live manifest'
for name, sha in sums.items():
    assert hashlib.sha256((stage / name).read_bytes()).hexdigest() == sha, name
assert not dest['gameclient.dll.pd'].exists(), 'the overlay already has a GameClient.dll package'
previous = stage / 'previous'
previous.mkdir()
shutil.copy2(dest['PrerequisiteList.xml'], previous / 'PrerequisiteList.xml')
dest['gameclient.dll.pd'].parent.mkdir(mode=0o755, exist_ok=True)
for name in ('gameclient.dll.pd', 'PrerequisiteList.xml'):
    tmp = dest[name].with_name('.' + dest[name].name + '.staged')
    shutil.copyfile(stage / name, tmp)
    os.chmod(tmp, 0o644)
    os.replace(tmp, dest[name])
    print('published', name)
