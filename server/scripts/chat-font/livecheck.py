# Are the local movies the ones the live launcher manifest lists?
# usage: livecheck.py <live PrerequisiteList.xml> <game folder> <relative path>...
import hashlib
import os
import sys
import xml.etree.ElementTree as ET

BS = chr(92)
manifest, game = sys.argv[1:3]
entries = {i.get('Name').lower(): i for i in ET.fromstring(open(manifest, 'rb').read())}
for rel in sys.argv[3:]:
    key = rel.replace('/', BS).lower()
    local = os.path.join(game, *rel.split('/'))
    md5 = hashlib.md5(open(local, 'rb').read()).hexdigest() if os.path.exists(local) else None
    e = entries.get(key)
    print('%-55s manifest %s local %s %s' % (rel, e.get('CRC') if e is not None else 'NOT LISTED', md5,
                                              'SAME' if e is not None and e.get('CRC').lower() == md5 else 'DIFF'))
