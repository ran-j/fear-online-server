# Local look at a level: starts the test copy's Engine.exe on a world
# (+runworld, launcher-style arguments, login pointed at a dead address),
# waits, then runs client console commands inside it (GameClient's ILTClient
# slot 512, the way GameClient runs "mipmapbias -2" or "msg Cam_shop ON"),
# e.g. "screenshot" (saved to <runtime>\ScreenShot), then closes it.
# usage: runclient.py <runtime> <world> <wait s> <command>[;<wait s>;<command>...]
import os
import sys
import time

import frida

runtime, world, wait = sys.argv[1], sys.argv[2], float(sys.argv[3])
steps = sys.argv[4].split(';') if len(sys.argv) > 4 else ['screenshot']

SRC = r'''
rpc.exports.run = function (cmd) {
  const gc = Process.findModuleByName('GameClient.dll');
  if (!gc) return 'no GameClient';
  const iface = gc.base.add(0x4AC068).readPointer();
  if (iface.isNull()) return 'no client interface';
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
sc.load()
dev.resume(pid)
print('pid', pid, flush=True)
time.sleep(wait)
try:
    i = 0
    while i < len(steps):
        st = steps[i].strip()
        if st.replace('.', '', 1).isdigit():
            time.sleep(float(st))
        elif st:
            print(sc.exports_sync.run(st), flush=True)
        i += 1
    time.sleep(3)
finally:
    try:
        dev.kill(pid)
    except frida.Error:
        pass
