# Starts the test copy of the game on a world in a given display mode and
# reports what its window does when the game loses focus, gets it back, and is
# minimised and restored: window style, rectangle, topmost flag, cursor clip,
# whether frames are still being presented, and a back-buffer grab at each step
# (taken inside the game from IDirect3DDevice9::Present, so nothing on the
# desktop is captured).
# usage: test-window.py <runtime> <world> <windowed 0|1> <width> <height> <out prefix> [wait s]
import ctypes
import ctypes.wintypes as wt
import os
import sys
import time

import frida

runtime, world, windowed, width, height, prefix = sys.argv[1:7]
wait = float(sys.argv[7]) if len(sys.argv) > 7 else 35.0
u = ctypes.windll.user32
u.SetProcessDPIAware()

SRC = r'''
let presents = 0, device = null, want = null, resets = 0, creates = 0;
function mode(pp) {
  return pp.readU32() + 'x' + pp.add(4).readU32() + (pp.add(32).readU32() ? ' windowed' : ' exclusive fullscreen') + ', swap effect ' + pp.add(24).readU32();
}
function hookDevice(dev) {
  creates++;
  if (device) return;
  device = dev;
  const vt = dev.readPointer();
  Interceptor.attach(vt.add(16 * 4).readPointer(), {   // Reset
    onEnter(args) { resets++; this.pp = args[1]; },
    onLeave(r) { send('Reset ' + mode(this.pp) + ' -> ' + (r.toInt32() >>> 0).toString(16)); }
  });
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
}
function hookD3D() {
  const d3d9 = Process.findModuleByName('d3d9.dll');
  if (!d3d9) return false;
  Interceptor.attach(d3d9.getExportByName('Direct3DCreate9'), {
    onLeave(ret) {
      const create = ret.readPointer().add(16 * 4).readPointer();   // CreateDevice
      Interceptor.attach(create, {
        onEnter(args) { this.out = args[6]; this.pp = args[5]; },
        onLeave(r) { send('CreateDevice ' + mode(this.pp) + ' -> ' + (r.toInt32() >>> 0).toString(16)); if (r.toInt32() === 0) hookDevice(this.out.readPointer()); }
      });
    }
  });
  return true;
}
let tries = setInterval(() => { if (hookD3D()) clearInterval(tries); }, 1);
const user32 = Process.getModuleByName('user32.dll');
function fn(name, ret, args) { return new NativeFunction(user32.getExportByName(name), ret, args, 'stdcall'); }
const SetForegroundWindow = fn('SetForegroundWindow', 'int', ['pointer']);
const SwitchToThisWindow = fn('SwitchToThisWindow', 'void', ['pointer', 'int']);
const FindWindowA = fn('FindWindowA', 'pointer', ['pointer', 'pointer']);
const PostMessageA = fn('PostMessageA', 'int', ['pointer', 'uint', 'uint', 'uint']);
rpc.exports.grab = (file) => { want = file; return presents; };
rpc.exports.counts = () => [presents, resets, creates];
rpc.exports.away = () => SetForegroundWindow(FindWindowA(Memory.allocAnsiString('Shell_TrayWnd'), ptr(0)));
rpc.exports.back = (h) => { SwitchToThisWindow(ptr(h), 1); return SetForegroundWindow(ptr(h)); };
rpc.exports.syscommand = (h, c) => PostMessageA(ptr(h), 0x112, c, 0);
'''

args = [os.path.join(runtime, 'Engine.exe'), '+runworld', world, '+windowed', windowed, '+ScreenWidth', width, '+ScreenHeight', height,
        '+errorlog', '1', '+PB', 'AE', '+UIPB', 'AE', '+UID', 'offlinetest', '+nVersionType', '1', '+Lan', 'en',
        '+LoginServerIP', '127.0.0.1', '+LoginServerPort', '1', '+OnSteam', '0']
env = dict(os.environ, FEAR_LOCAL_FADEIN='1')
dev = frida.get_local_device()
pid = dev.spawn(args, cwd=runtime, env=env)
s = dev.attach(pid)
sc = s.create_script(SRC)
sc.on('message', lambda m, d: print('   ', m.get('payload', m), flush=True))
sc.load()
dev.resume(pid)


def game_window():
    found = []

    @ctypes.WINFUNCTYPE(wt.BOOL, wt.HWND, wt.LPARAM)
    def each(h, _):
        p = wt.DWORD()
        u.GetWindowThreadProcessId(h, ctypes.byref(p))
        if p.value == pid and u.IsWindowVisible(h) and u.GetWindow(h, 4) == 0:
            found.append(h)
        return True

    u.EnumWindows(each, 0)
    return found[0] if found else None


def state(hwnd, label, n):
    r, c, clip = wt.RECT(), wt.RECT(), wt.RECT()
    u.GetWindowRect(hwnd, ctypes.byref(r))
    u.GetClientRect(hwnd, ctypes.byref(c))
    u.GetClipCursor(ctypes.byref(clip))
    style = u.GetWindowLongW(hwnd, -16) & 0xFFFFFFFF
    ex = u.GetWindowLongW(hwnd, -20) & 0xFFFFFFFF
    a = sc.exports_sync.counts()
    time.sleep(2)
    b = sc.exports_sync.counts()
    print('%-22s style %08x%s%s topmost %d | window %d,%d %dx%d | client %dx%d | foreground %d iconic %d | clip %d,%d-%d,%d | frames in 2 s: %d, device resets %d, devices made %d'
          % (label, style, ' caption' if style & 0xC00000 == 0xC00000 else '', ' popup' if style & 0x80000000 else '', 1 if ex & 8 else 0,
             r.left, r.top, r.right - r.left, r.bottom - r.top, c.right, c.bottom,
             int(u.GetForegroundWindow() == hwnd), u.IsIconic(hwnd), clip.left, clip.top, clip.right, clip.bottom,
             b[0] - a[0], b[1], b[2]), flush=True)
    if b[0] - a[0] > 0:
        f = '%s_%d.png' % (prefix, n)
        sc.exports_sync.grab(f)
        time.sleep(1.5)


try:
    time.sleep(wait)
    hwnd = game_window()
    assert hwnd, 'no game window'
    state(hwnd, 'in the level', 1)
    sc.exports_sync.away()
    time.sleep(3)
    state(hwnd, 'focus on the taskbar', 2)
    sc.exports_sync.back(hwnd)
    time.sleep(4)
    state(hwnd, 'focus back', 3)
    sc.exports_sync.syscommand(hwnd, 0xF020)   # SC_MINIMIZE
    time.sleep(3)
    state(hwnd, 'minimised', 4)
    sc.exports_sync.syscommand(hwnd, 0xF120)   # SC_RESTORE
    time.sleep(6)
    state(hwnd, 'restored', 5)
finally:
    try:
        dev.kill(pid)
    except frida.Error:
        pass
