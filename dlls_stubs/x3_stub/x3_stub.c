// x3.xem replacement: the game's anti-cheat (XIGNCODE3), switched off.
//
// ZNetwork.dll starts the anti-cheat from XignCodeInit: a thread loads
// XignCode_R\x3.xem, asks its only export (ordinal 1) for functions by number
// and calls them (ZNetwork sub_100C2C50, sub_100C2EC0):
//
//    1  start      int __stdcall (const wchar_t *license, const wchar_t *dir, int flags)
//   26  set option int __stdcall (int option, va_list args)   option 200 = user info callback
//   22  on detect  void __stdcall (callback, context)
//    3  run        int __stdcall (void)
//    4  stop       int __stdcall (void)      on shutdown
//    2  unload     int __stdcall (void)      on shutdown, followed by FreeLibrary
//    6  probe      int __stdcall (void *packet, int size, callback, context)
//                  for the server's CommandXignCodeToClient 0xA798, which this
//                  lobby never sends
//
// The real file is a packed loader that maps xnina.xem into memory by hand and
// installs a driver. This server does not use any of it, and on some PCs it
// stops the game at login (Windows refuses the exception handlers of code that
// is not in a loaded module when DEP is enforced for Engine.exe). Every
// function here succeeds and does nothing: no code is mapped, nothing is
// scanned, the callbacks are never called.
//
// No C runtime: the file must load on a PC with nothing installed.
#include <windows.h>

static int __stdcall x3_start(const wchar_t *license, const wchar_t *dir, int flags)
{
    (void)license;
    (void)dir;
    (void)flags;
    return 1;
}

static int __stdcall x3_set_option(int option, void *args)
{
    (void)option;
    (void)args;
    return 1;
}

static void __stdcall x3_on_detect(void *callback, void *context)
{
    (void)callback;
    (void)context;
}

static int __stdcall x3_done(void)
{
    return 1;
}

static int __stdcall x3_probe(void *packet, int size, void *callback, void *context)
{
    (void)packet;
    (void)size;
    (void)callback;
    (void)context;
    return 1;
}

// Ordinal 1. A negative result tells the caller the function is not there, and
// it then calls nothing.
int __stdcall x3_query(void **function, int number)
{
    void *found = NULL;
    switch (number)
    {
    case 1:
        found = (void *)x3_start;
        break;
    case 2:
    case 3:
    case 4:
        found = (void *)x3_done;
        break;
    case 6:
        found = (void *)x3_probe;
        break;
    case 22:
        found = (void *)x3_on_detect;
        break;
    case 26:
        found = (void *)x3_set_option;
        break;
    }
    if (function)
    {
        *function = found;
    }
    return found && function ? 0 : (int)0x80004001; // E_NOTIMPL
}

BOOL WINAPI DllMain(HINSTANCE instance, DWORD reason, LPVOID reserved)
{
    (void)reserved;
    if (reason == DLL_PROCESS_ATTACH)
    {
        DisableThreadLibraryCalls(instance);
    }
    return TRUE;
}
