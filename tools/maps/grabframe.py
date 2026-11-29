# Local look at a level, captured from inside the game: starts the test copy
# on a world (+runworld, FEAR_LOCAL_FADEIN), hooks IDirect3DDevice9::Present
# and, at the given times, saves the back buffer with D3DXSaveSurfaceToFileA
# (d3dx9_40.dll, which the engine loads), so window captures are not needed.
# Client console commands can be run before each grab (ILTClient slot 512).
# usage: grabframe.py <runtime> <world> <out prefix> <wait s> [cmd|grab|<seconds>;...]
import os
import sys
import time

import frida

runtime, world, prefix, wait = sys.argv[1], sys.argv[2], sys.argv[3], float(sys.argv[4])
steps = sys.argv[5].split(';') if len(sys.argv) > 5 else ['grab']

SRC = r'''
let presents = 0, device = null, want = null;
function hookDevice(dev) {
  if (device) return;
  device = dev;
  const vt = dev.readPointer();
  Interceptor.attach(vt.add(17 * 4).readPointer(), {   // Present
    onEnter(args) {
      presents++;
      if (want) {
        const file = want; want = null;
        try {
          const getBB = new NativeFunction(vt.add(18 * 4).readPointer(), 'int', ['pointer', 'uint', 'uint', 'uint', 'pointer'], 'stdcall');
          const pp = Memory.alloc(4);
          const hr = getBB(args[0], 0, 0, 0, pp);
          const surf = pp.readPointer();
          const dx = Process.getModuleByName('d3dx9_40.dll');
          const save = new NativeFunction(dx.getExportByName('D3DXSaveSurfaceToFileA'), 'int', ['pointer', 'int', 'pointer', 'pointer', 'pointer'], 'stdcall');
          const r = save(Memory.allocAnsiString(file), 3 /* PNG */, surf, ptr(0), ptr(0));
          const rel = new NativeFunction(surf.readPointer().add(2 * 4).readPointer(), 'uint', ['pointer'], 'stdcall');
          rel(surf);
          send({saved: file, hr: hr, result: r});
        } catch (e) { send({error: String(e)}); }
      }
    }
  });
  send({device: dev.toString()});
}
function hookD3D() {
  const d3d9 = Process.findModuleByName('d3d9.dll');
  if (!d3d9) return false;
  Interceptor.attach(d3d9.getExportByName('Direct3DCreate9'), {
    onLeave(ret) {
      const d3d = ret;
      const create = d3d.readPointer().add(16 * 4).readPointer();   // CreateDevice
      Interceptor.attach(create, {
        onEnter(args) { this.out = args[6]; },
        onLeave(r) { if (r.toInt32() === 0) hookDevice(this.out.readPointer()); }
      });
    }
  });
  return true;
}
let tries = setInterval(() => { if (hookD3D()) clearInterval(tries); }, 1);
rpc.exports.grab = (file) => { want = file; return presents; };
rpc.exports.presents = () => presents;
rpc.exports.run = function (cmd) {
  const gc = Process.findModuleByName('GameClient.dll');
  if (!gc) return 'no GameClient';
  const iface = gc.base.add(0x4AC068).readPointer();
  const fn = new NativeFunction(iface.readPointer().add(512).readPointer(), 'void', ['pointer', 'pointer'], 'thiscall');
  fn(iface, Memory.allocAnsiString(cmd));
  return 'ran ' + cmd;
};
'''

args = [os.path.join(runtime, 'Engine.exe'), '+runworld', world, '+windowed', '1', '+ScreenWidth', '1280', '+ScreenHeight', '720',
        '+errorlog', '1', '+PB', 'AE', '+UIPB', 'AE', '+UID', 'offlinetest', '+nVersionType', '1', '+Lan', 'en',
        '+LoginServerIP', '127.0.0.1', '+LoginServerPort', '1', '+OnSteam', '0']
env = dict(os.environ, FEAR_LOCAL_FADEIN='1')
dev = frida.get_local_device()
pid = dev.spawn(args, cwd=runtime, env=env)
s = dev.attach(pid)
sc = s.create_script(SRC)
sc.on('message', lambda m, d: print(m.get('payload', m), flush=True))
sc.load()
dev.resume(pid)
time.sleep(wait)
n = 0
try:
    for st in steps:
        st = st.strip()
        if not st:
            continue
        if st.replace('.', '', 1).isdigit():
            time.sleep(float(st))
        elif st == 'grab':
            n += 1
            f = '%s_%d.png' % (prefix, n)
            print('presents so far', sc.exports_sync.grab(f), '->', f, flush=True)
            time.sleep(1.5)
        else:
            print(sc.exports_sync.run(st), flush=True)
    time.sleep(1)
finally:
    try:
        dev.kill(pid)
    except frida.Error:
        pass
