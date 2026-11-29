# usage: aitemplates.py <worlds folder>
# Every CAI object of every world with its main properties (counted).
import sys,os,struct,collections
sys.path.insert(0,os.path.dirname(os.path.abspath(__file__)))
import gadb,gadbdump,wldobjs
nm=gadbdump.names()
combos=collections.Counter()
for d,_,fs in os.walk(sys.argv[1]):
    for f in fs:
        if f.endswith('.wldsrvr'):
            objs,_,_=wldobjs.load(os.path.join(d,f))
            s,cats=gadb.load(os.path.join(d,f[:-8]+'.gamedb'))
            recs=cats[0][1]
            for idx,cls,name,pos,rot in objs:
                if cls!='CAI': continue
                rn,attrs,vals=recs[idx]
                p={}
                for hh,typ,cnt,i in attrs:
                    t=typ&0x3f
                    if 4<=t<=8 and cnt: p[nm.get(hh,hex(hh))]=s(vals[i])
                    elif t==1: p[nm.get(hh,hex(hh))]=(vals[0]>>i)&1
                combos[(f[:-8],str(p.get('ModelTemplate')),str(p.get('GOALSET')),str(p.get('ALIGNMENT')),str(p.get('AWARENESS')),str(p.get('Template')),str(p.get('SEEKENEMY')))]+=1
for k,v in sorted(combos.items()): print(v,k)
