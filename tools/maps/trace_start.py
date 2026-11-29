# Offline client start trace: mutexes, message boxes, world file opens, exit.
import sys, time, frida
from pathlib import Path
runtime = Path(sys.argv[1]); world = sys.argv[2]; secs = int(sys.argv[3]) if len(sys.argv) > 3 else 40
src = r'''
function hook(mod, name, fn) { let m=Process.findModuleByName(mod); if(!m){try{m=Module.load(mod);}catch(e){send({noload:mod});return;}} const a=m.findExportByName(name); if (a) Interceptor.attach(a, fn); else send({noexp:name}); }
hook('kernel32.dll','CreateMutexA',{onEnter(a){send({mutex:a[2].isNull()?null:a[2].readAnsiString()});}});
hook('kernel32.dll','CreateMutexW',{onEnter(a){send({mutex:a[2].isNull()?null:a[2].readUtf16String()});},onLeave(r){send({mutexErr:Process.getCurrentThreadId()})}});
hook('kernel32.dll','OpenMutexW',{onEnter(a){send({openmutex:a[2].readUtf16String()});}});
hook('user32.dll','MessageBoxA',{onEnter(a){send({msgbox:a[1].readAnsiString(),cap:a[2].isNull()?'':a[2].readAnsiString()});}});
hook('user32.dll','MessageBoxW',{onEnter(a){send({msgbox:a[1].readUtf16String()});}});
hook('kernel32.dll','ExitProcess',{onEnter(a){send({exit:a[0].toInt32()});}});
let seen=0;
hook('kernel32.dll','CreateFileA',{onEnter(a){const s=a[0].readAnsiString(); if(seen<400 && /world|wld|\.cfg|arch/i.test(s)){seen++;send({open:s});}}});
hook('kernel32.dll','CreateFileW',{onEnter(a){const s=a[0].readUtf16String(); if(seen<400 && /world|wld|\.cfg|arch/i.test(s)){seen++;send({openW:s});}}});
'''
d = frida.get_local_device()
pid = d.spawn([str(runtime / 'Engine.exe'), '+runworld', world, '+windowed', '1', '+ScreenWidth', '1024', '+ScreenHeight', '768', '+errorlog', '1', '+PB','AE','+UIPB','AE','+UID','offlinetest','+nVersionType','1','+Lan','en','+LoginServerIP','127.0.0.1','+LoginServerPort','1','+OnSteam','0'], cwd=str(runtime))
s = d.attach(pid)
last = {}
t0 = time.time()
def on(m, data):
    p = m.get('payload', m)
    k = str(p)
    if 'openW' in p or 'open' in p:
        v = p.get('open') or p.get('openW')
        if v in last: return
        last[v] = 1
    print(round(time.time() - t0, 1), p, flush=True)
sc = s.create_script(src); sc.on('message', on); sc.load()
t0 = time.time(); d.resume(pid)
time.sleep(secs)
try: d.kill(pid)
except frida.Error: pass
