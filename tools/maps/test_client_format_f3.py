from pathlib import Path
import frida,sys,time
runtime=Path(sys.argv[1])
data=Path(sys.argv[2]).read_bytes()
mesh=Path(sys.argv[3]).read_bytes()
d=frida.get_local_device()
p=d.spawn([str(runtime/'Engine.exe'),'+windowed','1'],cwd=str(runtime),stdio='inherit')
try:
 s=d.attach(p)
 f=s.create_script("""
  let e=Process.mainModule;
  let stage="";
  Process.setExceptionHandler(ex=>{send({stage,type:ex.type,ip:ex.address.sub(e.base).toString(),memory:ex.memory});return false;});
  function run(offset,buffer,start) {
   const world=Memory.alloc(256);
   const stream=Memory.alloc(16), vt=Memory.alloc(80);
   const storage=Memory.alloc(buffer.byteLength);
   storage.writeByteArray(buffer);
   for(let i=0;i<20;i++)vt.add(4*i).writePointer(ptr(0));
   stream.writePointer(vt);
   let p=start,bad=false,reads=[];
   const read=new NativeCallback(function(self,dest,n) {
     if(p+n>buffer.byteLength) {
        if(!bad)send({overflow:p,n});
        bad=true;return 1;
     }
     Memory.copy(dest,storage.add(p),n);reads.push([p,n]);p+=n;return 0;
   },'int',['pointer','pointer','uint'],'thiscall');
   vt.add(4).writePointer(read);
   const load=new NativeFunction(e.base.add(offset),'uchar',['pointer','pointer'],'thiscall');
   try { return {ok:load(world,stream),p,bad,bytes:buffer.byteLength,reads:reads.slice(-35)}; }
   catch(exc) { return {error:String(exc),p,bad,bytes:buffer.byteLength,reads:reads.slice(-35)}; }
  }
  rpc.exports.run=(name,offset,start,buffer)=>{stage=name;return run(offset,buffer,start);};
 """)
 f.on('message',lambda m,b:print(m,flush=True))
 f.load();d.resume(p);time.sleep(3)
 for label,offset,start,buf in [('room-visibility',0x55cf5,len(data)-100,data),('room-render',0x25b6e2,8,data),('room-mesh',0x272637,0,mesh)]:
  try: print(label,f.exports_sync.run(label,offset,start,buf),flush=True)
  except frida.Error as e: print(label,str(e),flush=True)
finally:
 try:d.kill(p)
 except frida.Error:pass


