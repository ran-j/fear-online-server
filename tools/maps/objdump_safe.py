# Dumps every server object of a level (.wldsrvr) with its properties to text, skipping records the reader cannot parse.
# The output (objs.txt) is what scn.py, scn_show.py, scn_cmds.py and scn_classes.py read.
import sys, os
sys.path.insert(0, r'C:/fear-online-server\server\scripts\soul-king\local-test')
import gadb
_load = gadb.load
def load(path):
    d = open(path, 'rb').read()
    import struct
    sts = struct.unpack_from('<4s6I', d, 0)[2]
    st = d[28:28+sts]
    s0, cats = _load(path)
    def s(o):
        if not (0 <= o < len(st)): return '<bad %d>' % o
        e = st.find(b'\0', o)
        if e < 0: e = len(st)
        return st[o:e].decode('latin1')
    return s, cats
gadb.load = load
import objprops
objprops.main()
