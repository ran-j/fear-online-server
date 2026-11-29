
from pathlib import Path
import threading
import sys
import frida
import time

runtime=Path(r'C:/Program Files (x86)/Steam/steamapps/common/FEAR Online/SoulKingTestRuntime')
world=sys.argv[1] if len(sys.argv)>1 else r'worlds\mp\DLC\cockroach'
src='''
const readers=new Set();
const parsers=new Set();
const active=new Map();
const engine=Process.mainModule;
function attachParser(fn,name) {
    if(parsers.has(fn.toString()))return;
    parsers.add(fn.toString());
    Interceptor.attach(fn,{
        onEnter(args) {this.trace=active.get(args[0].toString()); if(this.trace)send({part:name,start:this.trace.offset});},
        onLeave(result) {if(this.trace)send({partEnd:name,offset:this.trace.offset,ok:result.toInt32()&255});}
    });
}
function begin(rva,name) {
    Interceptor.attach(engine.base.add(rva),{
        onEnter(args) {
            const stream=args[0];
            if(stream.isNull())return;
            this.key=stream.toString();
            this.trace={name,offset:0,reads:[]};
            active.set(this.key,this.trace);
            if(name==="wldclnt") {
                const tbl=this.context.ecx.readPointer();
                attachParser(tbl.add(0x44).readPointer(),"render-data");
                attachParser(tbl.add(0x48).readPointer(),"render-objects");
            }
            const read=stream.readPointer().add(4).readPointer();
            const key=read.toString();
            if(!readers.has(key)) {
                readers.add(key);
                Interceptor.attach(read,{
                    onEnter(args) {
                        const info=active.get(this.context.ecx.toString());
                        if(!info)return;
                        const bytes=args[1].toUInt32();
                        if(info.name==="wldclnt" && info.reads.length<100)
                            info.reads.push([info.offset,bytes,this.returnAddress.sub(engine.base).toString()]);
                        info.offset+=bytes;
                    }
                });
            }
            send({opening:name});
        },
        onLeave(result) {
            if(this.trace) {
                active.delete(this.key);
                send({loaded:name,bytes:this.trace.offset,ok:result.toInt32()&255,reads:this.trace.reads});
            }
        }
    });
}
if(engine.size===0)throw new Error("No client engine");
begin(0x77791,"wldclnt");
'''
device=frida.get_local_device()
finished=threading.Event()
pid=device.spawn([str(runtime/'Engine.exe'),'+runworld',world,'+windowed','1','+ScreenWidth','1024','+ScreenHeight','768','+errorlog','1','+PB','AE','+UIPB','AE','+UID','offlinetest','+nVersionType','1','+Lan','en','+LoginServerIP','127.0.0.1','+LoginServerPort','1','+OnSteam','0'],cwd=str(runtime),stdio='pipe')
session=None
try:
    print("Offline test engine PID:",pid,flush=True)
    session=device.attach(pid)
    session.on('detached',lambda *args:(print('Client detached:',args[0],flush=True),finished.set()))
    def read(message,data):
        payload=message.get('payload',message)
        print(payload,flush=True)
        if isinstance(payload,dict) and 'loaded' in payload:finished.set()
    script=session.create_script(src)
    script.on('message',read)
    script.load()
    device.resume(pid)
    finished.wait(48)
    time.sleep(2)
finally:
    if session:
        try:session.detach()
        except frida.Error:pass
    try:device.kill(pid)
    except frida.Error:pass
