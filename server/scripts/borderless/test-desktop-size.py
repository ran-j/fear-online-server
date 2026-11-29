# Starts the test copy of the game on a world and logs what GameClient tells
# the menu about the resolution: every SetVariable of a name containing
# "Desktop" or "ResolutionIndex" made from sub_100843C0 (the function
# patch-gameclient-desktop.py extends). Also says whether the game is still
# running at the end.
# usage: test-desktop-size.py <runtime> <world> [wait s]
import os
import sys
import time

import frida

runtime, world = sys.argv[1:3]
wait = float(sys.argv[3]) if len(sys.argv) > 3 else 45.0

SRC = r'''
let hooked = {};
function attach() {
  const gc = Process.findModuleByName('GameClient.dll');
  if (!gc) return false;
  Interceptor.attach(gc.base.add(0x843C0), {
    onEnter(args) {
      const movie = this.context.esp.add(4).readPointer();
      const setVariable = movie.readPointer().add(0x24).readPointer();
      send('sub_100843C0 called');
      if (hooked[setVariable]) return;
      hooked[setVariable] = true;
      Interceptor.attach(setVariable, {
        onEnter(a) {
          const sp = this.context.esp;
          const name = sp.add(4).readPointer().readAnsiString();
          const value = sp.add(8).readPointer();
          if (name.indexOf('Desktop') >= 0 || name.indexOf('ResolutionIndex') >= 0)
            send(name + ' = ' + value.add(8).readDouble() + ' (type ' + value.readU32() + ')');
        }
      });
    }
  });
  return true;
}
let t = setInterval(() => { if (attach()) clearInterval(t); }, 5);
'''

args = [os.path.join(runtime, 'Engine.exe'), '+runworld', world, '+windowed', '1', '+ScreenWidth', '1280', '+ScreenHeight', '720',
        '+errorlog', '1', '+PB', 'AE', '+UIPB', 'AE', '+UID', 'offlinetest', '+nVersionType', '1', '+Lan', 'en',
        '+LoginServerIP', '127.0.0.1', '+LoginServerPort', '1', '+OnSteam', '0']
dev = frida.get_local_device()
pid = dev.spawn(args, cwd=runtime, env=dict(os.environ, FEAR_LOCAL_FADEIN='1'))
s = dev.attach(pid)
gone = []
s.on('detached', lambda reason, crash: gone.append((reason, crash)))
sc = s.create_script(SRC)
sc.on('message', lambda m, d: print('   ', m.get('payload', m), flush=True))
sc.load()
dev.resume(pid)
try:
    time.sleep(wait)
    print('game still running' if not gone else 'GAME GONE: %r' % (gone,), flush=True)
finally:
    try:
        dev.kill(pid)
    except frida.Error:
        pass
