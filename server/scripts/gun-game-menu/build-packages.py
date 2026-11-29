import struct, zlib, hashlib, time, re
def read_pd(b):
    size=struct.unpack_from('<I',b,0)[0]; name=b[4:4+0x800]; o=4+0x800
    ft=struct.unpack_from('<3Q',b,o); o+=24
    packed=struct.unpack_from('<I',b,o)[0]; o+=4
    assert o+packed==len(b)
    data=zlib.decompress(b[o:]); assert len(data)==size
    return name,ft,data
def write_pd(name,ft,data):
    z=zlib.compress(data,9)
    return struct.pack('<I',len(data))+name+struct.pack('<3Q',*ft)+struct.pack('<I',len(z))+z
xor=lambda b: bytes(c if c in (10,13) else c^9 for c in b)
# e3.Arch01: the live table plus the Gun Game rows from the lobby's copy
name3,ft3,old3=read_pd(open('live/e3.arch01.pd','rb').read())
cur=open(r'C:/Program Files (x86)/Steam/steamapps/common/FEAR Online/FEAR_Online/e3.Arch01','rb').read()
assert cur==old3, 'installed e3.Arch01 is not the published one'
lobby=open(r'C:/fear-online-server/server/internal/catalog/data/MapInfo.csv','rb').read().decode('utf-8-sig')
want=[l for l in lobby.replace('\r','').split('\n') if l.strip()]
have=[l for l in xor(old3).decode('latin1').replace('\r','').split('\n') if l.strip()]
assert want[:len(have)]==have, 'lobby table does not start with the client table'
extra=want[len(have):]
assert len(extra)==11 and all(8000<=int(l.split(',')[0])<9000 for l in extra)
new3=old3+xor(('\r\n'.join(extra)+'\r\n').encode('latin1'))
assert [l for l in xor(new3).decode('latin1').replace('\r','').split('\n') if l.strip()]==want
open('stage/e3.Arch01','wb').write(new3)
now=int((time.time()+11644473600)*10_000_000)
raw=open('live/PrerequisiteList.xml','rb').read(); assert raw[:2]==b'\xff\xfe'
xml=raw[2:].decode('utf-16le')
jobs=[('live/e3.arch01.pd',old3,new3,'e3.arch01.pd'),
      ('live/mp.gfx.pd',open('mp_live.gfx','rb').read(),open('mp_new.gfx','rb').read(),'mp.gfx.pd'),
      ('live/main.gfx.pd',open('main_live.gfx','rb').read(),open('main_new.gfx','rb').read(),'main.gfx.pd')]
for src,old,new,out in jobs:
    name,ft,data=read_pd(open(src,'rb').read())
    assert data==old, src+': live package is not the file that was patched'
    item=name.decode('utf-16le').rstrip('\0')
    m=re.search(r'<Item Name="%s" Size="(\d+)" WriteTimeHigh="(\d+)" WriteTimeLow="(\d+)" CRC="([0-9a-fA-F]+)"/>'%re.escape(item),xml,re.I)
    assert m, item
    assert int(m.group(1))==len(old) and m.group(4).lower()==hashlib.md5(old).hexdigest() and (int(m.group(2))<<32|int(m.group(3)))==ft[2], item+': manifest does not describe the live package'
    nft=(ft[0],ft[1],now)
    pd=write_pd(name,nft,new)
    n2,f2,d2=read_pd(pd); assert d2==new and n2==name and f2==nft
    open('stage/'+out,'wb').write(pd)
    entry='<Item Name="%s" Size="%d" WriteTimeHigh="%d" WriteTimeLow="%d" CRC="%s"/>'%(m.group(0).split('"')[1],len(new),now>>32,now&0xffffffff,hashlib.md5(new).hexdigest())
    assert xml.count(m.group(0))==1
    xml=xml.replace(m.group(0),entry)
    print(item,'|',len(old),'->',len(new),'bytes | md5',hashlib.md5(new).hexdigest())
open('stage/PrerequisiteList.xml','wb').write(b'\xff\xfe'+xml.encode('utf-16le'))
print('manifest items',xml.count('<Item '))
for f in ('live/PrerequisiteList.xml','stage/e3.arch01.pd','stage/mp.gfx.pd','stage/main.gfx.pd','stage/PrerequisiteList.xml','stage/e3.Arch01'):
    print(hashlib.sha256(open(f,'rb').read()).hexdigest(),f)
