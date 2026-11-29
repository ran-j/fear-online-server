# usage: objrec.py <world.gamedb> <record index> [...]   (all attributes, raw)
import sys,os,struct
sys.path.insert(0,os.path.dirname(os.path.abspath(__file__)))
import gadb,gadbdump
s,cats=gadb.load(sys.argv[1]); nm=gadbdump.names()
recs=cats[0][1]
for i in map(int,sys.argv[2:]):
    rn,attrs,vals=recs[i]
    print('== record',i,len(attrs),'attrs',len(vals),'values')
    for hh,typ,cnt,idx in attrs:
        t=typ&0x3f; out=[]
        for k in range(cnt):
            v=vals[idx+k]
            if 4<=t<=8: out.append(repr(s(v)))
            elif t==2: out.append('%g'%struct.unpack('<f',struct.pack('<I',v))[0])
            elif t==3: out.append('%d'%struct.unpack('<i',struct.pack('<I',v))[0])
            else: out.append('t%d:%#x'%(t,v))
        print('   %-30s t%d(raw %#x) n%d @%d  %s'%(nm.get(hh,'%#010x'%hh),t,typ,cnt,idx,', '.join(out)[:160]))
