# Starts the test copy at the front-end (no +runworld, login pointed at a dead
# address) and lists the menu movies (.gfx) the game opens, then says whether
# the game is still running. A lobby menu file that does not load shows here:
# main.gfx missing from the list, or the game gone.
# Do not run it while the real game (FEAR_Online\Engine.exe) is running.
# usage: test-frontend-load.py <runtime> [wait s]
import os
import sys
import time

import frida

runtime = sys.argv[1]
wait = float(sys.argv[2]) if len(sys.argv) > 2 else 40.0

SRC = r'''
const seen = {};
function hook(name, wide) {
  const f = Process.getModuleByName('kernel32.dll').getExportByName(name);
  Interceptor.attach(f, {
    onEnter(args) {
      let p = null;
      try { p = wide ? args[0].readUtf16String() : args[0].readAnsiString(); } catch (e) {}
      if (p && p.toLowerCase().endsWith('.gfx') && !seen[p.toLowerCase()]) {
        seen[p.toLowerCase()] = true;
        send('opened ' + p);
      }
    }
  });
}
hook('CreateFileA', false);
hook('CreateFileW', true);
'''

args = [os.path.join(runtime, 'Engine.exe'), '+windowed', '1', '+ScreenWidth', '1280', '+ScreenHeight', '720',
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
