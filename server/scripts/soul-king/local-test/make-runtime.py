# usage: make_runtime.py <game folder> <runtime folder>
# A second copy of the game folder for running a test LokiServer while the
# real game is open: big asset files are hard links (never written by the
# server), everything else is copied, logs/dumps/backups are left out.
import os
import shutil
import sys

src, dst = sys.argv[1:3]
SKIP_EXT = ('.log', '.dmp', '.bak', '.old', '.dump', '.tmp')
SKIP_DIR = ('dumpfiles', 'xigncode_r', 'xigncode')
linked = copied = skipped = 0
for folder, dirs, files in os.walk(src):
    dirs[:] = [d for d in dirs if d.lower() not in SKIP_DIR]
    rel = os.path.relpath(folder, src)
    out = os.path.join(dst, rel) if rel != '.' else dst
    os.makedirs(out, exist_ok=True)
    for f in files:
        low = f.lower()
        if low.endswith(SKIP_EXT) or '.bak' in low or '.old' in low or '.inuse' in low or 'assert' in low:
            skipped += 1
            continue
        a, b = os.path.join(folder, f), os.path.join(out, f)
        if os.path.exists(b):
            continue
        if os.path.getsize(a) >= 512 * 1024 and not low.endswith(('.dll', '.exe', '.gamedb', '.strdb', '.cfg', '.txt', '.xml', '.ini')):
            os.link(a, b)
            linked += 1
        else:
            shutil.copy2(a, b)
            copied += 1
print('linked', linked, 'copied', copied, 'skipped', skipped)
