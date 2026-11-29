# LithTech GADB v6 reader. usage: gadb.py <file.gamedb> <category-substring> [attrnames,comma]
import struct, sys, os
TABLE=open(os.path.join(os.path.dirname(__file__),"gadb_hash_table.bin"),"rb").read()
def h(s):
    r=0
    for c in s.encode('latin1'): r=(TABLE[c]+919*r)&0xffffffff
    return r
NAMES=["Alignment","Other","Stance","CanDamage","TeamAlignments","Name","Team","InitialAlignment","Alignments","Relationship","Relation","Default","GameMode","UseTeams","Mode","Type"]
def load(path):
    d=open(path,"rb").read()
    _,ver,sts,ncat,nrec,nval,nattr=struct.unpack_from("<4s6I",d,0)
    st=d[28:28+sts]
    def s(o):
        return st[o:st.index(b"\0",o)].decode('latin1') if 0<=o<len(st) else f"<bad {o}>"
    p=28+sts
    attrs=[struct.unpack_from("<IBBH",d,p+8*i) for i in range(nattr)]; p+=8*nattr
    (ncat2,)=struct.unpack_from("<I",d,p); p+=4
    cats=[]
    for c in range(ncat2):
        cn,cr,cx=struct.unpack_from("<3I",d,p); p+=12
        recs=[]
        for r in range(cr):
            rn,nv,na,fa,rx=struct.unpack_from("<5I",d,p); p+=20
            vals=struct.unpack_from(f"<{nv}I",d,p); p+=4*nv
            recs.append((s(rn),[attrs[fa+i] for i in range(na)],vals))
        cats.append((s(cn),recs))
    return s,cats
def fmt(s,typ,cnt,idx,vals):
    t=typ&0x3f; out=[]
    for k in range(max(cnt,1) if cnt else 0):
        v=vals[idx+k] if idx+k<len(vals) else None
        if v is None: out.append("?"); continue
        if 4<=t<=8: out.append(repr(s(v)))
        elif t==2: out.append(f"{struct.unpack('<f',struct.pack('<I',v))[0]:g}")
        else: out.append(f"t{t}:{v:#x}")
    return out
if __name__=="__main__":
    s,cats=load(sys.argv[1]); want=sys.argv[2].lower()
    names={h(n):n for n in NAMES+(sys.argv[3].split(",") if len(sys.argv)>3 else [])}
    for cn,recs in cats:
        if want not in cn.lower(): continue
        print(f"== {cn} ({len(recs)} records)")
        for rn,ats,vals in recs:
            print(f"  [{rn}]")
            for hh,typ,cnt,idx in ats:
                print(f"     {names.get(hh,hex(hh))} type={typ&0x3f} cnt={cnt}: {fmt(s,typ,cnt,idx,vals)}")
