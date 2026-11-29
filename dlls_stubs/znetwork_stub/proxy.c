// ZNetwork.dll proxy with logging.

// Objective: the client stops before opening any socket when a match
// starts, and the decision happens inside Client_On_GAME_START_Callback
// (GameClient.dll FUN_10151060), which picks between a local path and dialling
// a "Dedi IP : Port". Static analysis cannot say which branch runs, so this
// observes it.

#include <math.h>
#include <windows.h>
#include <stdio.h>
#include <stdarg.h>
#include <stdlib.h>

#include "forwards.h"

void engine_adapter_install(void (*log)(const char *fmt, ...));
void fast_udp_install(void (*log)(const char *fmt, ...));

#define ORIG_DLL_NAME L"ZNetwork_orig.dll"
#define LOG_FILE_NAME L"znetwork_proxy.log"
#define CONSOLE_LOG_NAME L"client_console.log"
#define CAPTURE_SENTINEL_NAME L"znproxy_capture.on"

static HMODULE g_orig;
static CRITICAL_SECTION g_log_lock;
static int g_log_ready;
static WCHAR g_log_path[MAX_PATH];
static WCHAR g_console_log_path[MAX_PATH];
static WCHAR g_sentinel_path[MAX_PATH];

static void capture_client_stdout(void)
{
    FILE *redirected = NULL;

    if (g_console_log_path[0] == 0)
    {
        return;
    }

    if (GetConsoleWindow() == NULL)
    {
        AllocConsole();
    }

    // Another process using this DLL (e.g. LokiServer.exe next to the game)
    // may hold the log open; a failed reopen leaves stdout closed and the
    // next stdio call aborts the process (0xC0000409), so fall back to NUL.
    if (_wfreopen_s(&redirected, g_console_log_path, L"w", stdout) != 0)
    {
        _wfreopen_s(&redirected, L"NUL", L"w", stdout);
    }
    if (_wfreopen_s(&redirected, g_console_log_path, L"a", stderr) != 0)
    {
        _wfreopen_s(&redirected, L"NUL", L"w", stderr);
    }
    setvbuf(stdout, NULL, _IONBF, 0);
    setvbuf(stderr, NULL, _IONBF, 0);
    fputs("---- client stdout capture start ----\n", stdout);
    fflush(stdout);
}

// ---------------------------------------------------------------- logging

static void log_line(const char *fmt, ...)
{
    va_list args;
    FILE *fh;

    if (!g_log_ready)
    {
        return;
    }

    EnterCriticalSection(&g_log_lock);
    if (_wfopen_s(&fh, g_log_path, L"a") == 0 && fh)
    {
        SYSTEMTIME now;
        GetLocalTime(&now);
        fprintf(fh, "[%02u:%02u:%02u.%03u] ",
                now.wHour, now.wMinute, now.wSecond, now.wMilliseconds);
        va_start(args, fmt);
        vfprintf(fh, fmt, args);
        va_end(args);
        fputc('\n', fh);
        fclose(fh);
    }
    LeaveCriticalSection(&g_log_lock);
}

static int safe_read(const void *src, void *dst, SIZE_T len)
{
    SIZE_T copied = 0;
    return ReadProcessMemory(GetCurrentProcess(), src, dst, len, &copied) && copied == len;
}

static void describe_wide(const void *p, char *out, size_t out_size)
{
    WCHAR buf[64];
    size_t i;

    if (!p || !safe_read(p, buf, sizeof(buf) - sizeof(WCHAR)))
    {
        _snprintf_s(out, out_size, _TRUNCATE, "<unreadable %p>", p);
        return;
    }
    buf[63] = 0;
    for (i = 0; i < 63 && buf[i]; i++)
    {
        out[i] = (buf[i] >= 0x20 && buf[i] < 0x7f) ? (char)buf[i] : '?';
    }
    out[i] = 0;
}

static void log_module_bases_once(void)
{
    static LONG done = 0;
    static const wchar_t *mods[] = {
        L"Engine.exe",
        L"GameClient.dll",
        L"GameServer.dll",
        L"ZNetwork.dll",
        L"ZNetwork_orig.dll",
    };
    size_t i;

    if (InterlockedExchange(&done, 1) != 0)
    {
        return;
    }
    for (i = 0; i < sizeof(mods) / sizeof(mods[0]); i++)
    {
        HMODULE h = GetModuleHandleW(mods[i]);
        log_line("module %-18ls base=%p", mods[i], (void *)h);
    }
}

// ------------------------------------------------- client console capture
//
// GameClient prints its own diagnostics ("Dedi IP : %s, Port : %d",
// "Client_On_GAME_START_Callback/ bIntude: ...") through the engine's console
// printer: ILTClient (GameClient global at RVA 0x4BB82C), vtable slot +0x11C,
// a __thiscall taking one string. Hooking that slot copies every line into the
// proxy log. The RVA belongs to the Steam build stamped 0x54865E7B, so any
// other GameClient is left alone.
#define GC_TIMESTAMP 0x54865E7Bu
#define GC_LTCLIENT_RVA 0x4BB82Cu
#define LTCLIENT_CPRINT_SLOT (0x11C / sizeof(void *))

typedef void(__fastcall *fn_cprint)(void *self, void *unused, const char *msg);
static fn_cprint g_orig_cprint;
static LONG g_cprint_state; // 0 = not tried yet, 1 = hooked, 2 = gave up

static int g_host_console_on;

static void __fastcall hook_cprint(void *self, void *unused, const char *msg)
{
    if (msg)
    {
        char line[600];
        size_t n;
        strncpy_s(line, sizeof(line), msg, _TRUNCATE);
        n = strlen(line);
        while (n > 0 && (line[n - 1] == '\n' || line[n - 1] == '\r'))
        {
            line[--n] = 0;
        }
        log_line("client> %s", line);
    }
    g_orig_cprint(self, unused, msg);
}

static void try_hook_client_console(void)
{
    HMODULE gc;
    IMAGE_NT_HEADERS *nt;
    void **client;
    void **slot;
    DWORD old;

    if (g_cprint_state != 0)
    {
        return;
    }
    gc = GetModuleHandleW(L"GameClient.dll");
    if (!gc)
    {
        return;
    }
    nt = (IMAGE_NT_HEADERS *)((BYTE *)gc + ((IMAGE_DOS_HEADER *)gc)->e_lfanew);
    if (nt->FileHeader.TimeDateStamp != GC_TIMESTAMP)
    {
        g_cprint_state = 2;
        log_line("proxy: GameClient stamp %08lx is not the known build, console capture off",
                 nt->FileHeader.TimeDateStamp);
        return;
    }
    client = *(void ***)((BYTE *)gc + GC_LTCLIENT_RVA);
    if (!client || !*client)
    {
        return; // engine interface not handed to GameClient yet; try again later
    }
    slot = (void **)*client + LTCLIENT_CPRINT_SLOT;
    if (*slot == (void *)hook_cprint)
    {
        g_cprint_state = 1;
        return;
    }
    if (!VirtualProtect(slot, sizeof(void *), PAGE_READWRITE, &old))
    {
        g_cprint_state = 2;
        log_line("proxy: VirtualProtect on CPrint slot failed (%lu)", GetLastError());
        return;
    }
    g_orig_cprint = (fn_cprint)*slot;
    *slot = (void *)hook_cprint;
    VirtualProtect(slot, sizeof(void *), old, &old);
    g_cprint_state = 1;
    log_line("proxy: client console capture on (CPrint %p)", (void *)g_orig_cprint);
}

// Engine.exe's console print (0x47F87D, cdecl printf-style) carries both the
// engine's own messages and the listen server's (GameServer CPrint ends up
// here), which the client CPrint hook above never sees. It is replaced by an
// equivalent that also writes each line to this log as "host>", so a listen
// host's server side can be compared with LokiServer's ("loki>").
#define ENGINE_TIMESTAMP 0x54865CD5u
#define ENGINE_CONSOLE_PRINT 0x47F87Du
#define ENGINE_CONSOLE_ADD 0x414FAEu

typedef int(__cdecl *fn_console_add)(int color, int flags, const char *text);

static int __cdecl host_console_print(const char *fmt, ...)
{
    char buf[2048];
    va_list args;
    int n;
    va_start(args, fmt);
    n = _vsnprintf_s(buf, sizeof(buf) - 2, _TRUNCATE, fmt, args);
    va_end(args);
    if (n < 0)
    {
        n = (int)strlen(buf);
    }
    if (n == 0)
    {
        return 0;
    }
    if (buf[n - 1] != '\n')
    {
        buf[n++] = '\n';
        buf[n] = 0;
    }
    {
        char line[600];
        size_t k;
        strncpy_s(line, sizeof(line), buf, _TRUNCATE);
        k = strlen(line);
        while (k > 0 && (line[k - 1] == '\n' || line[k - 1] == '\r'))
        {
            line[--k] = 0;
        }
        log_line("host> %s", line);
    }
    return ((fn_console_add)ENGINE_CONSOLE_ADD)(-256, 0, buf);
}

static void hook_engine_console(void)
{
    static const unsigned char expect[] = {0x55, 0x8B, 0xEC, 0x81, 0xEC, 0x00, 0x08, 0x00, 0x00};
    HMODULE exe = GetModuleHandleW(NULL);
    IMAGE_NT_HEADERS *nt = (IMAGE_NT_HEADERS *)((BYTE *)exe + ((IMAGE_DOS_HEADER *)exe)->e_lfanew);
    unsigned char *site = (unsigned char *)ENGINE_CONSOLE_PRINT;
    DWORD old, rel;

    if ((UINT_PTR)exe != 0x400000 || nt->FileHeader.TimeDateStamp != ENGINE_TIMESTAMP ||
        memcmp(site, expect, sizeof(expect)) != 0)
    {
        return;
    }
    if (!VirtualProtect(site, 5, PAGE_EXECUTE_READWRITE, &old))
    {
        return;
    }
    rel = (DWORD)((UINT_PTR)host_console_print - (UINT_PTR)(site + 5));
    site[0] = 0xE9;
    memcpy(site + 1, &rel, 4);
    VirtualProtect(site, 5, old, &old);
    FlushInstructionCache(GetCurrentProcess(), site, 5);
    g_host_console_on = 1;
    log_line("proxy: engine console capture on (host> lines)");
}

// ------------------------------------------- ProudNet tick on a LokiServer

// ProudNet's timer thread (ZNetwork_orig sub_100EF720) runs its loop with
// Sleep(1), and its IOCP worker (sub_10120D80) waits with the same 1 ms
// timeout (dword_10255348). Under Wine every wait is a wineserver round trip,
// so an idle LokiServer woke ~2500 times a second and, with wineserver, used
// ~25% of a core. On a LokiServer ProudNet only carries the lobby connection
// (match reports); player traffic is the engine's own UDP, so a 10 ms tick
// changes nothing players can feel. Only patched where EngineServer.dll is
// loaded, never in the game client. FEAR_PROUDNET_TICK_MS (1-50) overrides,
// 1 keeps the original behaviour.
#define ZN_ORIG_TIMESTAMP 0x54865d92u
#define ZN_RVA_TIMER_SLEEP 0xEF818u   // push 1 ; mov byte [esp+1Ch], 0 ; call Sleep wrapper
#define ZN_RVA_WORKER_WAIT 0x120D50u  // mov edx, [dword_10255348] ; push edx ; mov ecx, esi
#define ZN_RVA_TICK_GLOBAL 0x255348u

static void slow_proudnet_tick(void)
{
    static const unsigned char timer_expect[] = {0x6A, 0x01, 0xC6, 0x44, 0x24, 0x1C, 0x00, 0xE8};
    unsigned char worker_expect[9] = {0x8B, 0x15, 0, 0, 0, 0, 0x52, 0x8B, 0xCE};
    unsigned char *base = (unsigned char *)g_orig;
    unsigned char *timer, *worker;
    IMAGE_NT_HEADERS *nt;
    DWORD old, tick = 10, global;
    char buf[8];

    if (!g_orig || !GetModuleHandleA("EngineServer.dll"))
    {
        return;
    }
    if (GetEnvironmentVariableA("FEAR_PROUDNET_TICK_MS", buf, sizeof(buf)))
    {
        tick = (DWORD)atoi(buf);
    }
    if (tick <= 1 || tick > 50)
    {
        log_line("proxy: ProudNet tick left at 1 ms");
        return;
    }
    nt = (IMAGE_NT_HEADERS *)(base + ((IMAGE_DOS_HEADER *)base)->e_lfanew);
    if (nt->FileHeader.TimeDateStamp != ZN_ORIG_TIMESTAMP)
    {
        log_line("proxy: ZNetwork_orig build %#x is not the known one; ProudNet tick unchanged",
                 (unsigned)nt->FileHeader.TimeDateStamp);
        return;
    }
    timer = base + ZN_RVA_TIMER_SLEEP;
    worker = base + ZN_RVA_WORKER_WAIT;
    global = (DWORD)(UINT_PTR)(base + ZN_RVA_TICK_GLOBAL);
    memcpy(worker_expect + 2, &global, 4);
    if (memcmp(timer, timer_expect, sizeof(timer_expect)) != 0 ||
        memcmp(worker, worker_expect, sizeof(worker_expect)) != 0)
    {
        log_line("proxy: ProudNet tick code not as expected; unchanged");
        return;
    }
    // DllMain holds the loader lock, so no ZNetwork thread is running yet.
    if (!VirtualProtect(timer, 2, PAGE_EXECUTE_READWRITE, &old))
    {
        return;
    }
    timer[1] = (unsigned char)tick; // push tick
    VirtualProtect(timer, 2, old, &old);
    if (!VirtualProtect(worker, 6, PAGE_EXECUTE_READWRITE, &old))
    {
        return;
    }
    worker[0] = 0xBA; // mov edx, tick
    memcpy(worker + 1, &tick, 4);
    worker[5] = 0x90;
    VirtualProtect(worker, 6, old, &old);
    FlushInstructionCache(GetCurrentProcess(), base, 0x260000);
    log_line("proxy: ProudNet tick %lu ms (timer thread and IOCP worker)", tick);
}

// ------------------------------------------- idle LokiServer runs slower
//
// A LokiServer that is not hosting only keeps its lobby connection open, yet
// it still runs its 30 Hz frame (LokiServer sub_409ED0 sleeps until 33 ms
// after the frame began) and ProudNet's 10 ms timer and IOCP wait; under Wine
// that is ~5% of a core per idle worker. Until this process is handed a match
// (On_HOST_GAME_START), all three use FEAR_IDLE_TICK_MS (default 100, 0 or an
// unusable value = off). The worker process exits after every match, so it
// never has to slow down again. Each switch rewrites one immediate byte per
// site, which a running thread reads either before or after, never torn.
#define LOKI_TIMESTAMP 0x537b34e2u
#define LOKI_RVA_FRAME_END 0x9FDDu  // lea ecx, [esi+21h]
#define LOKI_RVA_FRAME_WAIT 0x9FECu // add esi, 21h

static unsigned char *g_idle_site[4];
static unsigned char g_busy_value[4];
static int g_idle_sites;
static volatile LONG g_idle;

static void set_code_byte(unsigned char *p, unsigned char v)
{
    DWORD old;
    if (*p == v || !VirtualProtect(p, 1, PAGE_EXECUTE_READWRITE, &old))
    {
        return;
    }
    *(volatile unsigned char *)p = v;
    VirtualProtect(p, 1, old, &old);
    FlushInstructionCache(GetCurrentProcess(), p, 1);
}

static void idle_add_site(unsigned char *p)
{
    g_busy_value[g_idle_sites] = *p;
    g_idle_site[g_idle_sites++] = p;
}

static void idle_slow_start(void)
{
    static const unsigned char frame_end[] = {0x8D, 0x4E, 0x21};
    static const unsigned char frame_wait[] = {0x83, 0xC6, 0x21};
    unsigned char *exe = (unsigned char *)GetModuleHandleA(NULL);
    unsigned char *zn = (unsigned char *)g_orig;
    IMAGE_NT_HEADERS *nt;
    DWORD idle = 100;
    char buf[8];
    int i;

    if (!g_orig || !GetModuleHandleA("EngineServer.dll"))
    {
        return;
    }
    if (GetEnvironmentVariableA("FEAR_IDLE_TICK_MS", buf, sizeof(buf)))
    {
        idle = (DWORD)atoi(buf);
    }
    if (idle < 34 || idle > 127) // signed 8-bit immediates
    {
        log_line("proxy: idle slow-down off");
        return;
    }
    nt = (IMAGE_NT_HEADERS *)(exe + ((IMAGE_DOS_HEADER *)exe)->e_lfanew);
    if (nt->FileHeader.TimeDateStamp != LOKI_TIMESTAMP ||
        memcmp(exe + LOKI_RVA_FRAME_END, frame_end, sizeof(frame_end)) != 0 ||
        memcmp(exe + LOKI_RVA_FRAME_WAIT, frame_wait, sizeof(frame_wait)) != 0)
    {
        log_line("proxy: LokiServer frame code not the known build; idle slow-down off");
        return;
    }
    idle_add_site(exe + LOKI_RVA_FRAME_END + 2);
    idle_add_site(exe + LOKI_RVA_FRAME_WAIT + 2);
    // ProudNet waits, only if slow_proudnet_tick left them at a byte-sized tick.
    if (zn[ZN_RVA_TIMER_SLEEP] == 0x6A && zn[ZN_RVA_WORKER_WAIT] == 0xBA &&
        zn[ZN_RVA_WORKER_WAIT + 2] == 0 && zn[ZN_RVA_WORKER_WAIT + 3] == 0 &&
        zn[ZN_RVA_WORKER_WAIT + 4] == 0 && zn[ZN_RVA_WORKER_WAIT + 1] < idle &&
        zn[ZN_RVA_TIMER_SLEEP + 1] < idle)
    {
        idle_add_site(zn + ZN_RVA_TIMER_SLEEP + 1);
        idle_add_site(zn + ZN_RVA_WORKER_WAIT + 1);
    }
    for (i = 0; i < g_idle_sites; i++)
    {
        set_code_byte(g_idle_site[i], (unsigned char)idle);
    }
    g_idle = 1;
    log_line("proxy: idle: frame and ProudNet waits %lu ms until a match is hosted (%d sites)",
             idle, g_idle_sites);
}

static void idle_slow_stop(void)
{
    int i;
    if (InterlockedExchange(&g_idle, 0) == 0)
    {
        return;
    }
    for (i = 0; i < g_idle_sites; i++)
    {
        set_code_byte(g_idle_site[i], g_busy_value[i]);
    }
    log_line("proxy: hosting: frame and ProudNet waits back to full speed");
}

// Under Wine's new WoW64 mode (Wine >= 11 with a 64-bit prefix, the build
// that has NTSync), GetQueuedCompletionStatusEx hands ProudNet's 32-bit IOCP
// loop (sub_1010D840) an entry whose completion key is 0xBAADF00D, and
// LokiServer dies at startup dereferencing it. ProudNet falls back to plain
// GetQueuedCompletionStatus when sub_100D0480 ("Ex is available") returns
// false, which is the only reader of that pointer, so make it return false.
#define ZN_RVA_HAS_GQCS_EX 0xD0480u // call sub_100D02D0 ; xor ecx,ecx ; cmp [eax+4],ecx ; setnz cl ; mov al,cl ; ret

static int running_under_wine_wow64(void)
{
    HMODULE ntdll = GetModuleHandleA("ntdll.dll");
    BOOL wow64 = FALSE;

    if (!ntdll || !GetProcAddress(ntdll, "wine_get_version"))
    {
        return 0;
    }
    return IsWow64Process(GetCurrentProcess(), &wow64) && wow64;
}

static void avoid_gqcs_ex(void)
{
    static const unsigned char expect[] = {0x33, 0xC9, 0x39, 0x48, 0x04, 0x0F, 0x95, 0xC1, 0x8A, 0xC1, 0xC3};
    unsigned char *site;
    DWORD old;

    if (!g_orig || !GetModuleHandleA("EngineServer.dll") || !running_under_wine_wow64())
    {
        return;
    }
    if (((IMAGE_NT_HEADERS *)((BYTE *)g_orig + ((IMAGE_DOS_HEADER *)g_orig)->e_lfanew))->FileHeader.TimeDateStamp !=
        ZN_ORIG_TIMESTAMP)
    {
        return;
    }
    site = (unsigned char *)g_orig + ZN_RVA_HAS_GQCS_EX;
    if (site[0] != 0xE8 || memcmp(site + 5, expect, sizeof(expect)) != 0)
    {
        log_line("proxy: ProudNet GetQueuedCompletionStatusEx check not as expected; unchanged");
        return;
    }
    if (!VirtualProtect(site, 3, PAGE_EXECUTE_READWRITE, &old))
    {
        return;
    }
    site[0] = 0x32; // xor al, al
    site[1] = 0xC0;
    site[2] = 0xC3; // ret
    VirtualProtect(site, 3, old, &old);
    FlushInstructionCache(GetCurrentProcess(), site, 3);
    log_line("proxy: Wine WoW64: ProudNet uses GetQueuedCompletionStatus (Ex disabled)");
}

// --------------------------------------------------- original entry points

typedef unsigned char(__cdecl *fn_is_flag)(void);
typedef void(__cdecl *fn_set_cb)(void *);

static fn_is_flag orig_IS_HOST;
static fn_is_flag orig_IS_DEDI;
static fn_set_cb orig_set_game_start;
static fn_set_cb orig_set_host_game_start;
static fn_set_cb orig_set_game_load_complete;
static fn_set_cb orig_set_host_game_load_complete;
static fn_set_cb orig_set_notify_error;
static fn_set_cb orig_set_notify_error_exit;
static fn_set_cb orig_set_login_data;
static fn_set_cb orig_set_my_user_info;
static fn_set_cb orig_set_my_nickname_create;
static fn_set_cb orig_set_nickname_in_use;
static fn_set_cb orig_set_login_fail;
static fn_set_cb orig_set_dedi_login_data;
static void *orig_send_game_leave;
static void *orig_send_game_load_percent;

// Callbacks the client registered; our thunks tail-jump to these.
static void *cb_game_start;
static void *cb_host_game_start;
static void *cb_game_load_complete;
static void *cb_host_game_load_complete;
static void *cb_notify_error;
static void *cb_notify_error_exit;
static void *cb_login_data;
static void *cb_my_user_info;
static void *cb_my_nickname_create;
static void *cb_nickname_in_use;
static void *cb_login_fail;
static void *cb_dedi_login_data;

// ------------------------------------------------------------ log helpers
//
// The thunk passes a pointer to the saved PUSHAD frame, so both register and
// stack arguments are visible (some callbacks are __thiscall/__fastcall and
// pass data in ECX/EDX rather than on the stack). Layout of the frame:
//   [0]=EDI [1]=ESI [2]=EBP [3]=ESP [4]=EBX [5]=EDX [6]=ECX [7]=EAX
//   [8]=return address (caller)   [9+]=stack args
#define R_EDX(f) ((f)[5])
#define R_ECX(f) ((f)[6])
#define R_EAX(f) ((f)[7])
#define R_RET(f) ((f)[8])
#define R_ARG(f, n) ((f)[9 + (n)])

// Whether this process hosts the current match. A listen host gets
// On_HOST_GAME_START then On_GAME_START; a player joining someone else's
// server (another player or a LokiServer) gets only On_GAME_START; LokiServer
// gets only On_HOST_GAME_START.
static int g_hosting;
static int g_host_start_pending;

static void __cdecl log_game_start(void **f)
{
    char name[80];
    g_hosting = g_host_start_pending;
    g_host_start_pending = 0;
    describe_wide(R_ARG(f, 0), name, sizeof(name));
    log_line("On_GAME_START   map=\"%s\" len=%d bIntrude=%d  (caller=%p)",
             name, (int)(short)(INT_PTR)R_ARG(f, 1), (int)(INT_PTR)R_ARG(f, 2),
             R_RET(f));
}

// GameServer.dll picks the round time limit per mode when play begins
// (sub_101DC550, case 6): 8 min for mode 1, 3 for 2, score limit / 10 for
// 3, 5 and 8, 5 for 6, and 15 for everything else. Free for All is mode 9, so
// the match server ran 15 minutes while the Free for All HUD clock counts down
// from 10 (its fallback when the room has no goal time) and players sat at
// 00:00 for five minutes. Point the default at our own value instead.
// The lobby ends Free for All itself at 10 minutes, or in sudden death when
// the lead is tied (freeForAllTimeLimit, match_rounds.go); this limit is the
// backstop that closes a sudden death nobody wins, so it must stay longer.
// Dedicated servers only; FEAR_FFA_MINUTES overrides (1..60).
//
// The same default is the round time of Scenario (mode 7) and Run Away (mode
// 4), where a round is one checkpoint to the next and running out of time
// fails the mission. Those keep their 15 minutes: the patch goes in only when
// the room's map is a Free for All or Gun Game one (map index 9000..9999 and
// 8000..8999, MapInfo.csv; host data +772, filled by NotifyRoomInfo).
#define GS_TIMESTAMP 0x54865EF9u
#define GS_RVA_DEFAULT_TIME 0x1DCA7Fu     // fld dword ptr [GameServer+0x5736F0]
#define GS_RVA_DEFAULT_MINUTES 0x5736F0u // 15.0f

#define HOST_MAP_INDEX 772u
#define FFA_MAP_FIRST 8000u
#define FFA_MAP_LAST 9999u

static float g_ffa_minutes = 13.0f;
typedef unsigned char *(__cdecl *fn_host_data_early)(void);

static void ffa_time_limit(void)
{
    static int done;
    HMODULE gs;
    unsigned char *site, *host;
    fn_host_data_early host_data;
    IMAGE_NT_HEADERS *nt;
    char buf[16];
    DWORD old, map;
    if (done || !GetModuleHandleA("EngineServer.dll"))
    {
        return;
    }
    gs = GetModuleHandleA("GameServer.dll");
    if (!gs || !g_orig)
    {
        return;
    }
    host_data = (fn_host_data_early)GetProcAddress(g_orig, "GetServerHostData");
    host = host_data ? host_data() : NULL;
    map = host ? *(DWORD *)(host + HOST_MAP_INDEX) : 0;
    if (!map)
    {
        return; // the room is not known yet: look again at the next callback
    }
    done = 1;
    if (map < FFA_MAP_FIRST || map > FFA_MAP_LAST)
    {
        log_line("ffa: map %lu is not Free for All, round time left at 15 minutes", map);
        return;
    }
    nt = (IMAGE_NT_HEADERS *)((unsigned char *)gs + ((IMAGE_DOS_HEADER *)gs)->e_lfanew);
    site = (unsigned char *)gs + GS_RVA_DEFAULT_TIME;
    if (nt->FileHeader.TimeDateStamp != GS_TIMESTAMP || site[0] != 0xD9 || site[1] != 0x05 ||
        *(float **)(site + 2) != (float *)((unsigned char *)gs + GS_RVA_DEFAULT_MINUTES) ||
        **(float **)(site + 2) != 15.0f)
    {
        log_line("ffa: unknown GameServer.dll, time limit left at the default");
        return;
    }
    if (GetEnvironmentVariableA("FEAR_FFA_MINUTES", buf, sizeof(buf)))
    {
        int minutes = atoi(buf);
        if (minutes >= 1 && minutes <= 60)
        {
            g_ffa_minutes = (float)minutes;
        }
    }
    if (!VirtualProtect(site + 2, 4, PAGE_EXECUTE_READWRITE, &old))
    {
        log_line("ffa: cannot patch the time limit (error %lu)", GetLastError());
        return;
    }
    *(float *volatile *)(site + 2) = &g_ffa_minutes;
    VirtualProtect(site + 2, 4, old, &old);
    FlushInstructionCache(GetCurrentProcess(), site, 6);
    log_line("ffa: Free for All time limit is %d minutes (was 15)", (int)g_ffa_minutes);
}

static void __cdecl log_host_game_start(void **f)
{
    char name[80];
    idle_slow_stop();
    ffa_time_limit();
    g_hosting = 1;
    g_host_start_pending = 1;
    describe_wide(R_ARG(f, 0), name, sizeof(name));
    log_line("On_HOST_GAME_START map=\"%s\" len=%d bIntrude=%d  (caller=%p)",
             name, (int)(short)(INT_PTR)R_ARG(f, 1), (int)(INT_PTR)R_ARG(f, 2),
             R_RET(f));
}

// Re-assert the ZNetwork "isHost" authority byte (manager ZM at DAT_1025db48,
// +0x350) after the world finishes loading. The world-load session reset clears
// it, and the NotifyRoundBegin stub only fires the host begin-round callback
// (which ends the server-side warmup and spawns the player) when this byte is 1.
#define ZM_ISHOST_RVA (0x25db48 + 0x350)
static int g_force_is_host = 1;

static void force_is_host_authority(void)
{
    // Only the host may claim host authority: a player on a dedicated
    // server forcing it would send host reports for a match it doesn't run.
    if (g_force_is_host && g_hosting && g_orig)
    {
        volatile unsigned char *p =
            (unsigned char *)((UINT_PTR)g_orig + ZM_ISHOST_RVA);
        if (*p != 1)
        {
            *p = 1;
            log_line("proxy: forced isHost (ZM+0x350)=1 @%p", (void *)p);
        }
    }
}

// ------------------------------------------------ Tab scoreboard diagnostics
//
// The in-match Tab board is filled by GameClient's "Player.RequestPlayerInfo"
// handler (sub_10092660): for every record in its player list (head at
// GameClient+0x49EBB0, next at +0x84C) it calls the Flash function
// RefreshPlayerInfoStartGame_AS(seat +0x632, name +8, team +0x25, level +0x26,
// clan, marks, local, master, grade +0x24), unless byte GameClient+0x4A6F81 is
// set or the game state (settings +644) is 8. Flash then shows a player only
// with seat > 0, team 1/2 and grade != 2. The records come from the server's
// MID_PLAYER_INFO. This writes those values, plus ZNetwork's own roster rows
// (GameUserList), to the log so an empty board can be traced to its cause.
// Read-only; client only (GameClient build 0x54865e7b).
#define GC_RVA_PLAYER_LIST 0x49EBB0u
#define GC_RVA_TAB_BLOCKED 0x4A6F81u
#define GC_RVA_SETTINGS 0x4B3890u
#define ZN_RVA_GAME_DATA 0x25DBB8u // manager [28]: roster rows at +3896, 192 bytes each

static void dump_tab_state(const char *when)
{
    unsigned char *gc = (unsigned char *)GetModuleHandleA("GameClient.dll");
    IMAGE_NT_HEADERS *nt;
    DWORD node = 0, settings = 0, state = 0, data = 0;
    unsigned char blocked = 0, mode = 0, my_seat = 0, raw[4];
    char name[80];
    int i, n = 0;

    if (!gc || !g_orig || GetModuleHandleA("EngineServer.dll"))
    {
        return;
    }
    nt = (IMAGE_NT_HEADERS *)(gc + ((IMAGE_DOS_HEADER *)gc)->e_lfanew);
    if (nt->FileHeader.TimeDateStamp != GC_TIMESTAMP)
    {
        return;
    }
    safe_read(gc + GC_RVA_TAB_BLOCKED, &blocked, 1);
    if (safe_read(gc + GC_RVA_SETTINGS, &settings, 4) && settings)
    {
        safe_read((void *)(UINT_PTR)(settings + 644), &state, 4);
        safe_read((void *)(UINT_PTR)(settings + 16), &mode, 1);
    }
    if (safe_read((unsigned char *)g_orig + ZN_RVA_GAME_DATA, &data, 4) && data)
    {
        safe_read((void *)(UINT_PTR)(data + 3816), &my_seat, 1);
    }
    log_line("tab[%s]: blocked=%u state=%lu modetype=%u my_seat=%u", when, blocked, state, mode, my_seat);
    safe_read(gc + GC_RVA_PLAYER_LIST, &node, 4);
    for (i = 0; node && i < 32; i++)
    {
        DWORD next = 0, size = 0, res = 0, ptr = 0;
        unsigned char seat = 0;
        if (!safe_read((void *)(UINT_PTR)(node + 0x24), raw, 3) ||
            !safe_read((void *)(UINT_PTR)(node + 0x632), &seat, 1))
        {
            log_line("tab[%s]:   player record %08lX unreadable", when, node);
            break;
        }
        // std::wstring at +8: [4][16-byte buffer or pointer][size][capacity]
        safe_read((void *)(UINT_PTR)(node + 8 + 20), &size, 4);
        safe_read((void *)(UINT_PTR)(node + 8 + 24), &res, 4);
        if (res >= 8)
        {
            safe_read((void *)(UINT_PTR)(node + 12), &ptr, 4);
        }
        else
        {
            ptr = node + 12;
        }
        describe_wide(size ? (void *)(UINT_PTR)ptr : NULL, name, sizeof(name));
        log_line("tab[%s]:   player seat=%u grade=%u team=%u level=%u name=\"%s\"", when, seat, raw[0], raw[1],
                 raw[2], size ? name : "");
        n++;
        if (!safe_read((void *)(UINT_PTR)(node + 0x84C), &next, 4))
        {
            break;
        }
        node = next;
    }
    log_line("tab[%s]: %d in-match player record(s)", when, n);
    for (i = 0; data && i < 20; i++)
    {
        DWORD row = data + 3896 + 192 * i, seat = 0, grade = 0, team = 0;
        unsigned char used = 0;
        if (!safe_read((void *)(UINT_PTR)(row + 4), &used, 1) || !used)
        {
            continue;
        }
        safe_read((void *)(UINT_PTR)row, &seat, 4);
        safe_read((void *)(UINT_PTR)(row + 8), &grade, 4);
        safe_read((void *)(UINT_PTR)(row + 12), &team, 4);
        describe_wide((void *)(UINT_PTR)(row + 20), name, sizeof(name));
        log_line("tab[%s]:   roster row %d seat=%lu grade=%lu team=%lu name=\"%s\"", when, i, seat, grade, team,
                 name);
    }
}

static DWORD WINAPI dump_tab_later(LPVOID unused)
{
    (void)unused;
    Sleep(15000);
    dump_tab_state("+15s");
    Sleep(30000);
    dump_tab_state("+45s");
    return 0;
}

// Flash asks for the players through "Player.RequestPlayerInfo" (handler slot
// GameClient+0x4A6230 -> thunk +0xA1EB, stdcall(movie, a2, a3)) when the Tab
// board opens. This wraps that handler: after the game has pushed its player
// records into Flash, read Flash's own state back with the movie's
// GetVariable (GFxMovie vtable +40, between SetVariable +36 and
// SetVariableArray +44, which GameClient already calls) and log it. Limited
// to a few times per match; every call into the movie is SEH-guarded.
#define GC_RVA_REQ_PLAYER_INFO_SLOT 0x4A6230u
#define GC_RVA_REQ_PLAYER_INFO_THUNK 0xA1EBu

typedef struct
{
    int type; // 0 undefined, 1 null, 2 boolean, 3 number, 4 string, 5 wide string
    int pad;
    union
    {
        double number;
        int boolean;
        const char *string;
        const WCHAR *wide;
    } v;
} gfx_value;

typedef void(__stdcall *fn_request_player_info)(void *movie, int a2, int a3);
typedef char(__fastcall *fn_gfx_get_variable)(void *movie, void *edx, gfx_value *out, const char *path);

static fn_request_player_info orig_request_player_info;
static volatile LONG g_tab_reads_left;

static void flash_read(void *movie, const char *path)
{
    gfx_value val;
    char text[96];
    void **vtable = NULL;
    fn_gfx_get_variable get = NULL;
    char ok = 0;

    memset(&val, 0, sizeof(val));
    if (!safe_read(movie, &vtable, sizeof(vtable)) || !safe_read((char *)vtable + 40, &get, sizeof(get)) || !get)
    {
        log_line("tabflash:   %s = <movie unreadable>", path);
        return;
    }
    __try
    {
        ok = get(movie, NULL, &val, path);
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        log_line("tabflash:   %s = <exception>", path);
        InterlockedExchange(&g_tab_reads_left, 0);
        return;
    }
    switch (val.type & 0x3f)
    {
    case 0: strcpy_s(text, sizeof(text), "undefined"); break;
    case 1: strcpy_s(text, sizeof(text), "null"); break;
    case 2: strcpy_s(text, sizeof(text), val.v.boolean & 0xff ? "true" : "false"); break;
    case 3: _snprintf_s(text, sizeof(text), _TRUNCATE, "%g", val.v.number); break;
    case 4:
    {
        char buf[64];
        if (val.v.string && safe_read(val.v.string, buf, 1))
        {
            size_t i;
            for (i = 0; i < sizeof(buf) - 1 && safe_read(val.v.string + i, buf + i, 1) && buf[i]; i++)
            {
            }
            buf[i] = 0;
            _snprintf_s(text, sizeof(text), _TRUNCATE, "\"%s\"", buf);
        }
        else
        {
            strcpy_s(text, sizeof(text), "<string?>");
        }
        break;
    }
    case 5:
    {
        char buf[80];
        describe_wide(val.v.wide, buf, sizeof(buf));
        _snprintf_s(text, sizeof(text), _TRUNCATE, "L\"%s\"", buf);
        break;
    }
    default: _snprintf_s(text, sizeof(text), _TRUNCATE, "<type %d>", val.type); break;
    }
    log_line("tabflash:   %s = %s%s", path, text, ok ? "" : "  (not found)");
}

static void __stdcall hook_request_player_info(void *movie, int a2, int a3)
{
    static const char *const paths[] = {
        "_global.g_nMonolithPlayerCurModeIndex",
        "_global.Globals._Player.CurModeIndex",
        "_global.Globals._Player.CurModeDisPlay",
        "_global.Enum.GameModes.TEAM_DEATH_MATCH",
        "_global.Enum.TeamType.ARMACHAM",
        "_global.Enum.ETCEnum.n_MAXROOMPLAYERS",
        "_global.HUD.CMPPlayerManager.MAX_PLAYERS",
        "_global.Globals._PlayerMgr.m_nLocalTeam",
        "_global.Globals._PlayerMgr.m_nLocalPlayerId",
        "_global.Globals._PlayerMgr.m_aPlayers.length",
    };
    static const char *const fields[] = {"m_nUserIndex", "m_bInUse", "m_bAlive", "m_sName",
                                         "m_nTeam",      "m_nUserGrade", "m_nGameState"};
    char path[96];
    int i, k;

    orig_request_player_info(movie, a2, a3);
    if (InterlockedDecrement(&g_tab_reads_left) < 0)
    {
        return;
    }
    log_line("tabflash: Flash requested the players (movie %p); its state afterwards:", movie);
    dump_tab_state("tab");
    for (i = 0; i < (int)(sizeof(paths) / sizeof(paths[0])) && g_tab_reads_left >= 0; i++)
    {
        flash_read(movie, paths[i]);
    }
    for (k = 0; k < 3 && g_tab_reads_left >= 0; k++)
    {
        for (i = 0; i < (int)(sizeof(fields) / sizeof(fields[0])) && g_tab_reads_left >= 0; i++)
        {
            _snprintf_s(path, sizeof(path), _TRUNCATE, "_global.Globals._PlayerMgr.m_aPlayers.%d.%s", k, fields[i]);
            flash_read(movie, path);
        }
    }
}

static void hook_tab_request(void)
{
    unsigned char *gc = (unsigned char *)GetModuleHandleA("GameClient.dll");
    IMAGE_NT_HEADERS *nt;
    void **slot;

    if (!gc || GetModuleHandleA("EngineServer.dll"))
    {
        return;
    }
    nt = (IMAGE_NT_HEADERS *)(gc + ((IMAGE_DOS_HEADER *)gc)->e_lfanew);
    if (nt->FileHeader.TimeDateStamp != GC_TIMESTAMP)
    {
        return;
    }
    // Off unless asked for: it calls into the Flash movie, which the plain
    // dump_tab_state above does not.
    {
        char on[4];
        if (!GetEnvironmentVariableA("FEAR_TAB_FLASH_DIAG", on, sizeof(on)) || on[0] != '1')
        {
            return;
        }
    }
    InterlockedExchange(&g_tab_reads_left, 3); // per match
    slot = (void **)(gc + GC_RVA_REQ_PLAYER_INFO_SLOT);
    if (*slot == (void *)hook_request_player_info)
    {
        return;
    }
    if (*slot != (void *)(gc + GC_RVA_REQ_PLAYER_INFO_THUNK))
    {
        log_line("tabflash: RequestPlayerInfo handler slot holds %p, not the expected thunk; not hooked", *slot);
        return;
    }
    orig_request_player_info = (fn_request_player_info)*slot;
    *slot = (void *)hook_request_player_info;
    log_line("tabflash: watching Player.RequestPlayerInfo");
}

static void __cdecl log_game_load_complete(void **f)
{
    HANDLE thread;
    log_line("On_GAME_LOAD_COMPLETE  (caller=%p)", R_RET(f));
    force_is_host_authority();
    hook_tab_request();
    dump_tab_state("loaded");
    thread = CreateThread(NULL, 0, dump_tab_later, NULL, 0, NULL);
    if (thread)
    {
        CloseHandle(thread);
    }
}

static void __cdecl log_host_game_load_complete(void **f)
{
    log_line("On_HOST_GAME_LOAD_COMPLETE  (caller=%p)", R_RET(f));
    force_is_host_authority();
}

static void __cdecl log_notify_error(void **f)
{
    log_line("On_NOTIFY_ERROR      ecx=%p edx=%p a0=%p a1=%p  (caller=%p)",
             R_ECX(f), R_EDX(f), R_ARG(f, 0), R_ARG(f, 1), R_RET(f));
}

static void __cdecl log_notify_error_exit(void **f)
{
    log_line("On_NOTIFY_ERROR_EXIT ecx=%p edx=%p a0=%p a1=%p  (caller=%p)",
             R_ECX(f), R_EDX(f), R_ARG(f, 0), R_ARG(f, 1), R_RET(f));
}

// Hex-dumps up to `n` bytes at a plausible pointer, and flags any embedded
// UTF-16 run (a nickname would show up as one). Used to inspect the account
// structs the login callbacks receive, whose field layout is unknown.
static void dump_ptr(const char *tag, void *p, SIZE_T n)
{
    unsigned char buf[64];
    char hex[64 * 3 + 1];
    char asc[64 + 1];
    char wide[40];
    SIZE_T i, w = 0;

    if ((ULONG_PTR)p < 0x10000 || n > sizeof(buf))
    {
        return;
    }
    if (!safe_read(p, buf, n))
    {
        return;
    }

    for (i = 0; i < n; i++)
    {
        _snprintf_s(hex + i * 3, 4, 3, "%02x ", buf[i]);
        asc[i] = (buf[i] >= 0x20 && buf[i] < 0x7f) ? (char)buf[i] : '.';
    }
    asc[n] = 0;

    // UTF-16LE run: ascii byte followed by 0x00.
    for (i = 0; i + 1 < n && w + 1 < sizeof(wide); i += 2)
    {
        if (buf[i] >= 0x20 && buf[i] < 0x7f && buf[i + 1] == 0)
        {
            wide[w++] = (char)buf[i];
        }
        else if (buf[i] == 0 && buf[i + 1] == 0 && w > 0)
        {
            break;
        }
    }
    wide[w] = 0;

    log_line("    %s [%p] %s| %s%s%s", tag, p, hex, asc,
             w ? "  utf16=" : "", wide);
}

// Login/identity callbacks: the account data that decides the profile. These
// are __thiscall/__fastcall (the data pointer is in ECX, sometimes EDX), so log
// the registers as well as the stack args and hex-dump every one that looks
// like a pointer. Following one level catches a struct whose first field is a
// name buffer.
static void log_login_cb(const char *label, void **f)
{
    void *ecx = R_ECX(f), *edx = R_EDX(f);
    void *a0 = R_ARG(f, 0), *a1 = R_ARG(f, 1);
    void *deref = NULL;

    log_line("%s  ecx=%p edx=%p a0=%p a1=%p  (caller=%p)",
             label, ecx, edx, a0, a1, R_RET(f));
    dump_ptr("ecx  ", ecx, 48);
    dump_ptr("edx  ", edx, 48);
    dump_ptr("a0   ", a0, 48);
    if ((ULONG_PTR)ecx >= 0x10000 && safe_read(ecx, &deref, sizeof(deref)))
    {
        dump_ptr("*ecx ", deref, 48);
    }
}

static void __cdecl log_login_data(void **f) { log_login_cb("On_LOGIN_DATA       ", f); }
static void __cdecl log_my_user_info(void **f) { log_login_cb("On_MY_USER_INFO     ", f); }
static void __cdecl log_my_nickname_create(void **f) { log_login_cb("On_MY_NICKNAME_CREATE", f); }
static void __cdecl log_nickname_in_use(void **f) { log_login_cb("On_NICKNAME_IN_USE  ", f); }
static void __cdecl log_login_fail(void **f) { log_login_cb("On_LOGIN_FAIL       ", f); }
static void __cdecl log_dedi_login_data(void **f) { log_login_cb("On_DEDI_LOGIN_DATA  ", f); }

static void __cdecl log_send_game_leave(void **f)
{
    log_line("Send_GAME_LEAVE      ecx=%p a0=%p  (caller=%p)",
             R_ECX(f), R_ARG(f, 0), R_RET(f));
}

static void __cdecl log_send_game_load_percent(void **f)
{
    log_line("Send_GAME_LOAD_PERCENT ecx=%p pct=%d  (caller=%p)",
             R_ECX(f), (int)(INT_PTR)R_ARG(f, 0), R_RET(f));
}

// ------------------------------------------------------------------ thunks
//
// After `pushad; pushfd`, [esp] is the saved flags and [esp+4] is the start of
// the PUSHAD register frame (EDI..EAX), followed at [esp+36] by the return
// address and at [esp+40] by the original stack args. The logger receives that
// frame pointer so it can read both registers and stack arguments.

#define NAKED_THUNK(thunk_name, logger, target)    \
    __declspec(naked) static void thunk_name(void) \
    {                                              \
        __asm { pushad }                            \
        __asm { pushfd }                           \
        __asm { lea eax, [esp + 4] }                           \
        __asm { push eax }                         \
        __asm { call logger }                        \
        __asm {add esp, 4} __asm { popfd }         \
        __asm { popad }                             \
        __asm { jmp dword ptr[target] }            \
    }

NAKED_THUNK(thunk_game_start, log_game_start, cb_game_start)
NAKED_THUNK(thunk_host_game_start, log_host_game_start, cb_host_game_start)
NAKED_THUNK(thunk_game_load_complete, log_game_load_complete, cb_game_load_complete)
NAKED_THUNK(thunk_host_game_load_complete, log_host_game_load_complete, cb_host_game_load_complete)
NAKED_THUNK(thunk_notify_error, log_notify_error, cb_notify_error)
NAKED_THUNK(thunk_notify_error_exit, log_notify_error_exit, cb_notify_error_exit)
NAKED_THUNK(thunk_login_data, log_login_data, cb_login_data)
NAKED_THUNK(thunk_my_user_info, log_my_user_info, cb_my_user_info)
NAKED_THUNK(thunk_my_nickname_create, log_my_nickname_create, cb_my_nickname_create)
NAKED_THUNK(thunk_nickname_in_use, log_nickname_in_use, cb_nickname_in_use)
NAKED_THUNK(thunk_login_fail, log_login_fail, cb_login_fail)
NAKED_THUNK(thunk_dedi_login_data, log_dedi_login_data, cb_dedi_login_data)
// These two are exports the client calls, not callbacks it registers, so the
// exported symbol is itself the thunk and tail-jumps into ZNetwork_orig.
#define EXPORTED_NAKED_THUNK(export_name, logger, target)                  \
    __declspec(dllexport) __declspec(naked) void __cdecl export_name(void) \
    {                                                                      \
        __asm { pushad }                                                    \
        __asm { pushfd }                                                   \
        __asm { lea eax, [esp + 4] }                                                   \
        __asm { push eax }                                                 \
        __asm { call logger }                                                \
        __asm {add esp, 4} __asm { popfd }                                 \
        __asm { popad }                                                     \
        __asm { jmp dword ptr[target] }                                    \
    }

EXPORTED_NAKED_THUNK(Send_GAME_LEAVE, log_send_game_leave, orig_send_game_leave)
EXPORTED_NAKED_THUNK(Send_GAME_LOAD_PERCENT, log_send_game_load_percent, orig_send_game_load_percent)

// -------------------------------------------------------- exported wrappers

// IS_HOST and IS_DEDI take no arguments and return a byte, so these are safe to
// wrap in plain C. They are polled, so only transitions are logged.
__declspec(dllexport) unsigned char __cdecl IS_HOST(void)
{
    static int last = -1;
    unsigned char value = orig_IS_HOST ? orig_IS_HOST() : 0;
    if ((int)value != last)
    {
        last = (int)value;
        log_line("IS_HOST -> %u", value);
    }
    return value;
}

__declspec(dllexport) unsigned char __cdecl IS_DEDI(void)
{
    static int last = -1;
    unsigned char value = orig_IS_DEDI ? orig_IS_DEDI() : 0;
    if ((int)value != last)
    {
        last = (int)value;
        log_line("IS_DEDI -> %u", value);
    }
    return value;
}

// GetServerHostData hands GameClient's game-start handler the record that
// decides everything: no record means the handler silently does nothing;
// [+0] != [+1104] or [+3788] set means "dial the host", otherwise "host here".
typedef unsigned char *(__cdecl *fn_host_data)(void);
static fn_host_data orig_GetServerHostData;

__declspec(dllexport) unsigned char *__cdecl GetServerHostData(void)
{
    static unsigned char *last = (unsigned char *)-1;
    unsigned char *data;

    try_hook_client_console();
    data = orig_GetServerHostData ? orig_GetServerHostData() : NULL;
    if (data != last)
    {
        last = data;
        if (data)
        {
            log_line("GetServerHostData -> %p  me=%lu host=%lu map=%lu mode=%lu intrude=%u",
                     (void *)data, *(unsigned long *)data, *(unsigned long *)(data + 1104),
                     *(unsigned long *)(data + 1088), *(unsigned long *)(data + 1124),
                     data[3788]);
        }
        else
        {
            log_line("GetServerHostData -> NULL (game-start handler will do nothing)");
        }
    }
    return data;
}

#define SETTER_WRAPPER(export_name, slot, thunk, orig_setter, label) \
    __declspec(dllexport) void __cdecl export_name(void *cb)         \
    {                                                                \
        log_module_bases_once();                                     \
        try_hook_client_console();                                   \
        ffa_time_limit();                                            \
        log_line("register " label " cb=%p", cb);                    \
        slot = cb;                                                   \
        if (orig_setter)                                             \
        {                                                            \
            orig_setter(cb ? (void *)thunk : NULL);                  \
        }                                                            \
    }

SETTER_WRAPPER(Set_On_GAME_START_Callback, cb_game_start,
               thunk_game_start, orig_set_game_start, "On_GAME_START")
SETTER_WRAPPER(Set_On_HOST_GAME_START_Callback, cb_host_game_start,
               thunk_host_game_start, orig_set_host_game_start, "On_HOST_GAME_START")
SETTER_WRAPPER(Set_On_GAME_LOAD_COMPLETE_Callback, cb_game_load_complete,
               thunk_game_load_complete, orig_set_game_load_complete, "On_GAME_LOAD_COMPLETE")
SETTER_WRAPPER(Set_On_HOST_GAME_LOAD_COMPLETE_Callback, cb_host_game_load_complete,
               thunk_host_game_load_complete, orig_set_host_game_load_complete, "On_HOST_GAME_LOAD_COMPLETE")
SETTER_WRAPPER(Set_On_NOTIFY_ERROR_Callback, cb_notify_error,
               thunk_notify_error, orig_set_notify_error, "On_NOTIFY_ERROR")
SETTER_WRAPPER(Set_On_NOTIFY_ERROR_EXIT_Callback, cb_notify_error_exit,
               thunk_notify_error_exit, orig_set_notify_error_exit, "On_NOTIFY_ERROR_EXIT")
SETTER_WRAPPER(Set_On_LOGIN_DATA_Callback, cb_login_data,
               thunk_login_data, orig_set_login_data, "On_LOGIN_DATA")
SETTER_WRAPPER(Set_On_MY_USER_INFO_Callback, cb_my_user_info,
               thunk_my_user_info, orig_set_my_user_info, "On_MY_USER_INFO")
SETTER_WRAPPER(Set_On_MY_NICKNAME_CREATE_Callback, cb_my_nickname_create,
               thunk_my_nickname_create, orig_set_my_nickname_create, "On_MY_NICKNAME_CREATE")
SETTER_WRAPPER(Set_On_NICKNAME_IN_USE_Callback, cb_nickname_in_use,
               thunk_nickname_in_use, orig_set_nickname_in_use, "On_NICKNAME_IN_USE")
SETTER_WRAPPER(Set_On_LOGIN_FAIL_Callback, cb_login_fail,
               thunk_login_fail, orig_set_login_fail, "On_LOGIN_FAIL")
SETTER_WRAPPER(Set_On_DEDI_LOGIN_DATA_Callback, cb_dedi_login_data,
               thunk_dedi_login_data, orig_set_dedi_login_data, "On_DEDI_LOGIN_DATA")

// ------------------------------------------------------------------ gun game
//
// Gun Game (server/internal/proudnet/gun_game.go) hands a player the next
// weapon on every kill. The lobby sends the new set as NotifyUserWeaponInfo
// 0x925D; ZNetwork stores it in the host's per-seat table (seat at +904 + 96*i,
// Game::Weapon at +928) and calls the HOST_GAME_WEAPON_CHANGE callback with the
// seat. GameServer.dll's own callback (sub_10231670 -> sub_101D45E0) only
// acts in PvE (mode 7 or 4), where it runs SetPVEWeaponSlot_UJ (sub_101623D0):
// for the primary, sidearm, melee and grenade, when the table's weapon has a
// different record name from the carried one, drop the carried one and
// acquire the new. Everywhere else the set waits for the next respawn.
//
// The lobby marks a row it wants applied now with GUN_GAME_LIVE in the fifth
// weapon slot (+944, read by nothing outside PvE); its low bits say what kind
// of ladder step it is. Seeing it, run that swap for the seat's living player
// and tell the client to switch weapons (CPlayerObj::ChangeWeapon,
// sub_10159730, as the CHANGEWEAPON command does). Rows without the marker go
// to GameServer.dll untouched. Dedicated servers only.
//
// A Gun Game player carries one weapon, so slots are empty that PvE always
// has filled, and the stock swap is not safe with those as they are:
//
//   - It reads the record name of every carried slot. An empty slot gives
//     LTSubStrICmp a null string and trips its forced assert. The table never
//     asks for a weapon in a slot the lobby keeps empty (the comparison is over
//     the new name's length, and that is 0), so lend each empty slot the
//     primary's record for the call and take it back afterwards.
//   - GUN_GAME_FROM_SIDEARM (pistol -> first gun): the primary is the empty
//     one. Present the pistol as the primary: the swap then drops the pistol
//     (RemoveWeapon frees the weapon's own slot) and acquires the gun into the
//     first free slot, the primary's.
//   - GUN_GAME_TO_MELEE (last gun -> melee): the table has no primary, which
//     the swap reads as "no change". Drop the gun here (sub_101392F0,
//     CPlayerInventory::RemoveWeapon) once the melee weapon has been swapped.
#define GUN_GAME_LIVE 0x47474700u // low byte: 1 | step bits
#define GUN_GAME_FROM_SIDEARM 0x02u
#define GUN_GAME_TO_MELEE 0x04u
#define GS_RVA_PLAYER_LIST 0x64F724u     // CPlayerObj** begin, end at +4
#define GS_RVA_CLIENT_DATA_MGR 0x61A74Cu // this of sub_101C5930
#define GS_RVA_PLAYER_SEAT 0x14C300u     // char __thiscall (player)
#define GS_RVA_LIVE_SWAP 0x1623D0u       // void __thiscall (player)
#define GS_RVA_CLIENT_DATA 0x1C5930u     // void *__thiscall (mgr, client)
#define GS_RVA_FIND_WEAPON 0x3C2B0u      // void *__thiscall (player + 0x160, record)
#define GS_RVA_CHANGE_WEAPON 0x159730u   // void __thiscall (player, record, 1, 0, 1, 1)
#define GS_RVA_REMOVE_WEAPON 0x1392F0u   // char __thiscall (player + 0x1388, record)
#define GS_PLAYER_CLIENT 0x104Cu
#define GS_PLAYER_ARSENAL 0x160u
#define GS_PLAYER_INVENTORY 0x1388u
#define GS_PLAYER_STATE 4764u // CPlayerObj::m_ePlayerState
#define GS_PLAYER_ALIVE 1
// Carried weapon records in the client data (round persistence).
#define GS_CLIENT_PRIMARY 36u
#define GS_CLIENT_SIDEARM 40u
#define GS_CLIENT_MELEE 44u
#define GS_CLIENT_GRENADE 48u

typedef void(__cdecl *fn_weapon_change)(int seat);
typedef unsigned char(__fastcall *fn_player_seat)(void *player, void *edx);
typedef void(__fastcall *fn_live_swap)(void *player, void *edx);
typedef unsigned char *(__fastcall *fn_client_data)(void *mgr, void *edx, void *client);
typedef unsigned char *(__fastcall *fn_find_weapon)(void *arsenal, void *edx, void *record);
typedef void(__fastcall *fn_change_weapon)(void *player, void *edx, void *record, int a, int b, int c, int d);
typedef unsigned char(__fastcall *fn_remove_weapon)(void *inventory, void *edx, void *record);

static fn_set_cb orig_set_weapon_change;
static fn_weapon_change cb_weapon_change;
static int g_gun_game_off;
static int g_gun_game_seen; // a Gun Game row has arrived: this match is one

// A soldier whose weapon has no weapon object yet: CAIWeaponMgr's update
// (sub_103373E0) hands the slot's weapon object (null) to the new AI weapon's
// init, CAIWeaponAbstract::DefaultInit (sub_1039AD40), which writes to
// weapon+0x58 and faults. That killed a Soul King worker when a soldier was
// made as a player took one over (2026-11-27, Lockdown). Guard: with no
// weapon the init only stores the null (as it did) and returns false; the AI
// weapon code checks for a null weapon elsewhere (it cannot shoot, the match
// goes on).
#define GS_RVA_AIWEAPON_INIT 0x39AD40u

static void ai_weapon_guard_install(unsigned char *gs)
{
    static const unsigned char expect[] = {0x8B, 0x44, 0x24, 0x04, 0x85, 0xC0, 0x53, 0x56, 0x8B, 0xF1};
    unsigned char *site = gs + GS_RVA_AIWEAPON_INIT;
    unsigned char *stub;
    DWORD old, rel;
    if (memcmp(site, expect, sizeof(expect)) != 0)
    {
        log_line("proxy: AI weapon guard not installed (unexpected code)");
        return;
    }
    stub = (unsigned char *)VirtualAlloc(NULL, 64, MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE);
    if (!stub)
    {
        return;
    }
    {
        unsigned char code[] = {
            0x8B, 0x44, 0x24, 0x04, // mov eax, [esp+4]  (the weapon)
            0x85, 0xC0,             // test eax, eax
            0x74, 0x05,             // jz null
            0xE9, 0, 0, 0, 0,       // jmp site+6 (ZF stays clear for its jz)
            0x89, 0x41, 0x10,       // null: mov [ecx+10h], eax
            0x32, 0xC0,             // xor al, al
            0xC2, 0x08, 0x00,       // retn 8
        };
        rel = (DWORD)((UINT_PTR)(site + 6) - (UINT_PTR)(stub + 13));
        memcpy(code + 9, &rel, 4);
        memcpy(stub, code, sizeof(code));
    }
    if (!VirtualProtect(site, 6, PAGE_EXECUTE_READWRITE, &old))
    {
        return;
    }
    rel = (DWORD)((UINT_PTR)stub - (UINT_PTR)(site + 5));
    site[0] = 0xE9;
    memcpy(site + 1, &rel, 4);
    site[5] = 0x90;
    VirtualProtect(site, 6, old, &old);
    FlushInstructionCache(GetCurrentProcess(), site, 6);
    log_line("proxy: AI weapon guard on (a soldier's weapon with no object no longer faults)");
}

// A soldier whose arsenal has no ammo count array: its first update
// (sub_102C9780) adds its ammo load through CArsenal::AddAmmo
// (sub_1003FE30), which reads m_pAmmoCountArray (arsenal+0x40) unchecked.
// The array is made by CArsenal::Init (CAmmoCountArray::Create sub_10039C70
// on arsenal+0x38, count = word [gamedb globals 0x655A1C]+0x14E). A Soul King
// soldier on Kill House reached AddAmmo without it (2026-11-27 21:28,
// read 0+0xC4 at GameServer+0x3FF53) and the worker died. Guard: make the
// array there as Init would; if that fails, add nothing (return 0).
#define GS_RVA_ADD_AMMO 0x3FE30u
#define GS_RVA_AMMO_CREATE 0x39C70u
#define GS_RVA_GAMEDB_GLOBALS 0x655A1Cu
static volatile LONG g_ammo_guard_hits;

static void ammo_guard_install(unsigned char *gs)
{
    static const unsigned char expect[] = {0x51, 0x55, 0x56, 0x8B, 0xF1, 0x8B, 0x0D};
    unsigned char *site = gs + GS_RVA_ADD_AMMO;
    unsigned char *stub, *p;
    DWORD old, v;
    if (memcmp(site, expect, sizeof(expect)) != 0)
    {
        log_line("proxy: ammo guard not installed (unexpected code)");
        return;
    }
    stub = (unsigned char *)VirtualAlloc(NULL, 96, MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE);
    if (!stub)
    {
        return;
    }
    p = stub;
#define EMIT(...)                                          \
    do                                                     \
    {                                                      \
        static const unsigned char b_[] = {__VA_ARGS__};   \
        memcpy(p, b_, sizeof(b_));                         \
        p += sizeof(b_);                                   \
    } while (0)
#define EMIT32(x)              \
    do                         \
    {                          \
        v = (DWORD)(x);        \
        memcpy(p, &v, 4);      \
        p += 4;                \
    } while (0)
    {
        unsigned char *jne_orig1, *jz_skip, *jne_orig2, *orig;
        EMIT(0x83, 0x79, 0x40, 0x00); // cmp dword [ecx+40h], 0
        EMIT(0x75);                   // jne orig
        jne_orig1 = p++;
        EMIT(0xF0, 0xFF, 0x05); // lock inc dword [hits]
        EMIT32(&g_ammo_guard_hits);
        EMIT(0x51);             // push ecx (the arsenal)
        EMIT(0x8D, 0x49, 0x38); // lea ecx, [ecx+38h]  (CAmmoCountArray)
        EMIT(0x8B, 0x15);       // mov edx, [globals]
        EMIT32(gs + GS_RVA_GAMEDB_GLOBALS);
        EMIT(0x0F, 0xB7, 0x82, 0x4E, 0x01, 0x00, 0x00); // movzx eax, word [edx+14Eh]
        EMIT(0x85, 0xC0);                               // test eax, eax
        EMIT(0x74);                                     // jz skip
        jz_skip = p++;
        EMIT(0x50); // push eax (count)
        EMIT(0xE8); // call CAmmoCountArray::Create (thiscall, retn 4)
        EMIT32((UINT_PTR)(gs + GS_RVA_AMMO_CREATE) - (UINT_PTR)(p + 4));
        *jz_skip = (unsigned char)(p - (jz_skip + 1));
        EMIT(0x59);                   // skip: pop ecx
        EMIT(0x83, 0x79, 0x40, 0x00); // cmp dword [ecx+40h], 0
        EMIT(0x75);                   // jne orig
        jne_orig2 = p++;
        EMIT(0x33, 0xC0);       // xor eax, eax  (no ammo added)
        EMIT(0xC2, 0x08, 0x00); // retn 8
        orig = p;
        *jne_orig1 = (unsigned char)(orig - (jne_orig1 + 1));
        *jne_orig2 = (unsigned char)(orig - (jne_orig2 + 1));
        EMIT(0x51, 0x55, 0x56, 0x8B, 0xF1); // the 5 bytes replaced
        EMIT(0xE9);                         // jmp site+5
        EMIT32((UINT_PTR)(site + 5) - (UINT_PTR)(p + 4));
    }
#undef EMIT
#undef EMIT32
    if (!VirtualProtect(site, 5, PAGE_EXECUTE_READWRITE, &old))
    {
        return;
    }
    v = (DWORD)((UINT_PTR)stub - (UINT_PTR)(site + 5));
    site[0] = 0xE9;
    memcpy(site + 1, &v, 4);
    VirtualProtect(site, 5, old, &old);
    FlushInstructionCache(GetCurrentProcess(), site, 5);
    log_line("proxy: ammo guard on (a soldier with no ammo table gets one instead of faulting)");
}

// A soldier whose arsenal has no weapons array either: CArsenal::Init
// (sub_1003E110) returns before allocating m_pWeapons (+0x34) and the ammo
// table when sub_10013EB2(its object) gives null at that moment, and some
// Soul King soldiers are made that way. Giving it a weapon (sub_10040D50)
// read m_pWeapons[i] (null + 0x29C) and killed the Lockdown worker
// (2026-11-28 00:16, GameServer+0x40E1F). Guard at that read: allocate the
// array as Init does (sub_100073C4(4 * count), zeroed, count = word
// [[GS+0x655A1C]+0x14C]); if that fails, the weapon is not given.
#define GS_RVA_GIVE_WEAPON_READ 0x40E1Cu
#define GS_RVA_GIVE_WEAPON_NEXT 0x40E22u
#define GS_RVA_GIVE_WEAPON_FAIL 0x40DE2u
#define GS_RVA_ALLOC 0x73C4u
#define GS_RVA_MEMSET 0x49717Cu

// sub_102871D0 (thiscall, 1 argument): walks the list at this+0x3CC..0x3D0 and
// returns the first entry that matches the argument, else 0. Its callers pass
// an AI's component at CAI+3784 (+0xEC8), which a Soul King soldier sometimes
// does not have: this = null killed the Lockdown worker 9 s into a match
// (2026-11-28 02:47, GameServer+0x2871E2, read 0x3CC) and dropped everyone in
// it. Guard at the entry: no object, no match (return 0).
#define GS_RVA_LIST_FIND 0x2871D0u
static volatile LONG g_list_guard_hits;

static void list_guard_install(unsigned char *gs)
{
    static const unsigned char expect[] = {0x53, 0x8B, 0x5C, 0x24, 0x08, 0x55, 0x8B, 0x2D};
    unsigned char *site = gs + GS_RVA_LIST_FIND;
    unsigned char *stub, *p;
    DWORD old, v;
    if (memcmp(site, expect, sizeof(expect)) != 0)
    {
        log_line("proxy: list guard not installed (unexpected code)");
        return;
    }
    stub = (unsigned char *)VirtualAlloc(NULL, 64, MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE);
    if (!stub)
    {
        return;
    }
    p = stub;
    *p++ = 0x85; *p++ = 0xC9;                         // test ecx, ecx
    *p++ = 0x75; *p++ = 0x0C;                         // jnz +12 (past inc/xor/ret: the original code)
    *p++ = 0xF0; *p++ = 0xFF; *p++ = 0x05;            // lock inc dword [hits]
    v = (DWORD)(UINT_PTR)&g_list_guard_hits;
    memcpy(p, &v, 4); p += 4;
    *p++ = 0x31; *p++ = 0xC0;                         // xor eax, eax
    *p++ = 0xC2; *p++ = 0x04; *p++ = 0x00;            // ret 4
    memcpy(p, site, 6); p += 6;                       // push ebx; mov ebx,[esp+8]; push ebp
    *p = 0xE9;                                        // jmp site+6
    v = (DWORD)((UINT_PTR)(site + 6) - (UINT_PTR)(p + 5));
    memcpy(p + 1, &v, 4);
    if (!VirtualProtect(site, 6, PAGE_EXECUTE_READWRITE, &old))
    {
        return;
    }
    v = (DWORD)((UINT_PTR)stub - (UINT_PTR)(site + 5));
    site[0] = 0xE9;
    memcpy(site + 1, &v, 4);
    site[5] = 0x90;
    VirtualProtect(site, 6, old, &old);
    FlushInstructionCache(GetCurrentProcess(), site, 6);
    log_line("proxy: list guard on (an AI with no component at +3784 no longer faults)");
}

// PvE / Run Away safe zones (PlayerTrigger, sub_10180960). A zone fires when
// the players inside its box (alive, client not in state 2) number exactly
// the game's count of players (sub_10153CE0: every CPlayerObj whose client is
// not in state 2 and has the byte at client+2312 set, alive or not). On
// Fire Storm (pve_runaway) the 4th zone never fired with the whole team in
// it, and the fire burned them (owner, 2026-11-28). The compare at
// GameServer+0x180A96 (cmp [esp+10h], eax; je fire) goes through
// zone_check(): it logs every zone that refuses to fire with its counts and
// each player's state, and also fires a zone that holds every living player
// when the game's count is higher (dead or stale players it still counts
// can never walk into the box).
#define GS_RVA_ZONE_CMP 0x180A96u
#define GS_RVA_ZONE_FIRE 0x180AA6u
#define GS_RVA_ZONE_HOLD 0x180A9Cu
#define CPLAYER_ALIVE 4764u  // byte, 1 = alive (what the zone counts)
#define CPLAYER_CLIENT 4172u // client id, 0 = none
#define CPLAYER_PROXY 500u   // HOBJECT of the CharacterProxy (turret) being operated, 0 = none
                             // (CCharacter::HandleModelString: ACTIVATE_PROXY / EXIT_PROXY use it)
static unsigned char *g_zone_gs;
static volatile LONG g_zone_fallback_hits;
static int runaway_zone_one_enough(unsigned char *trigger); // below, with the Fire Storm checkpoint
static void command_log_install(unsigned char *gs);         // below, test runs only
static void turret_trace_install(unsigned char *gs);        // below, with the turret exit
static void scn_area_install(unsigned char *gs);            // below, with the scenario restarts

static int __cdecl zone_check(unsigned char *trigger, int inside, int total)
{
    static unsigned char *last_trigger;
    static int last_inside = -1, last_total = -1, last_alive = -1;
    void **p, **end;
    int alive = 0, players = 0, mounted = 0, fire;
    char who[200];
    size_t n = 0;
    if (inside == total)
    {
        return 1;
    }
    who[0] = 0;
    p = *(void ***)(g_zone_gs + GS_RVA_PLAYER_LIST);
    end = *(void ***)(g_zone_gs + GS_RVA_PLAYER_LIST + 4);
    for (; p && p < end; ++p)
    {
        unsigned char *pl = (unsigned char *)*p;
        unsigned int client;
        if (!pl)
        {
            continue;
        }
        ++players;
        client = *(unsigned int *)(pl + CPLAYER_CLIENT);
        if (pl[CPLAYER_ALIVE] == 1 && client)
        {
            ++alive;
            if (*(void **)(pl + CPLAYER_PROXY))
            {
                ++mounted;
            }
        }
        if (n + 30 < sizeof(who))
        {
            n += (size_t)_snprintf(who + n, sizeof(who) - n, " [c%u %s%s]", client, pl[CPLAYER_ALIVE] == 1 ? "alive" : "down",
                                   *(void **)(pl + CPLAYER_PROXY) ? " on a turret" : "");
        }
    }
    // Every living player is in; a player on a turret (Fire Storm's APCs: the
    // action key did not get them off on the dedicated servers, owner
    // 2026-11-28) is not waited for; the next round's start takes them off.
    fire = inside > 0 && inside < total && (inside == alive || (mounted && inside >= alive - mounted));
    if (!fire && inside > 0 && runaway_zone_one_enough(trigger))
    {
        fire = 1; // Fire Storm's 4th zone: one living player is enough (owner, 2026-11-28)
    }
    if (fire || trigger != last_trigger || inside != last_inside || total != last_total || alive != last_alive)
    {
        log_line("zone %p: %d inside, game wants %d, %d alive of %d players:%s -> %s", (void *)trigger, inside, total, alive,
                 players, who, fire ? "FIRING" : "waiting");
        last_trigger = trigger;
        last_inside = inside;
        last_total = total;
        last_alive = alive;
    }
    if (fire)
    {
        InterlockedIncrement(&g_zone_fallback_hits);
    }
    return fire;
}

static void zone_guard_install(unsigned char *gs)
{
    static const unsigned char expect[] = {0x39, 0x44, 0x24, 0x10, 0x74, 0x0A};
    unsigned char *site = gs + GS_RVA_ZONE_CMP;
    unsigned char *stub, *p;
    DWORD old, v;
    if (memcmp(site, expect, sizeof(expect)) != 0)
    {
        log_line("proxy: zone check not installed (unexpected code)");
        return;
    }
    stub = (unsigned char *)VirtualAlloc(NULL, 64, MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE);
    if (!stub)
    {
        return;
    }
    g_zone_gs = gs;
    p = stub;
    *p++ = 0x60;                                      // pushad
    *p++ = 0x50;                                      // push eax            (game's count)
    *p++ = 0xFF; *p++ = 0x74; *p++ = 0x24; *p++ = 0x34; // push dword [esp+34h] (inside: [esp+10h] at the site)
    *p++ = 0x57;                                      // push edi            (the trigger)
    *p++ = 0xB8;                                      // mov eax, zone_check
    v = (DWORD)(UINT_PTR)&zone_check;
    memcpy(p, &v, 4); p += 4;
    *p++ = 0xFF; *p++ = 0xD0;                         // call eax
    *p++ = 0x83; *p++ = 0xC4; *p++ = 0x0C;            // add esp, 12
    *p++ = 0x89; *p++ = 0x44; *p++ = 0x24; *p++ = 0x1C; // mov [esp+1Ch], eax (pushad's eax)
    *p++ = 0x61;                                      // popad
    *p++ = 0x85; *p++ = 0xC0;                         // test eax, eax
    *p++ = 0x0F; *p++ = 0x85;                         // jnz fire
    v = (DWORD)((UINT_PTR)(gs + GS_RVA_ZONE_FIRE) - (UINT_PTR)(p + 4));
    memcpy(p, &v, 4); p += 4;
    *p++ = 0xE9;                                      // jmp hold
    v = (DWORD)((UINT_PTR)(gs + GS_RVA_ZONE_HOLD) - (UINT_PTR)(p + 4));
    memcpy(p, &v, 4); p += 4;
    if (!VirtualProtect(site, 6, PAGE_EXECUTE_READWRITE, &old))
    {
        return;
    }
    v = (DWORD)((UINT_PTR)stub - (UINT_PTR)(site + 5));
    site[0] = 0xE9;
    memcpy(site + 1, &v, 4);
    site[5] = 0x90;
    VirtualProtect(site, 6, old, &old);
    FlushInstructionCache(GetCurrentProcess(), site, 6);
    log_line("proxy: zone check on (safe zones log why they wait; a zone holding every living player fires)");
}

static volatile LONG g_weapons_guard_hits;

static void weapons_guard_install(unsigned char *gs)
{
    static const unsigned char expect[] = {0x8B, 0x4D, 0x34, 0x8B, 0x14, 0xB9, 0x89, 0x44, 0x24, 0x10};
    unsigned char *site = gs + GS_RVA_GIVE_WEAPON_READ;
    unsigned char *stub, *p, *jnz_have, *jz_bail, *have;
    DWORD old, v;
    if (memcmp(site, expect, sizeof(expect)) != 0)
    {
        log_line("proxy: weapons guard not installed (unexpected code)");
        return;
    }
    stub = (unsigned char *)VirtualAlloc(NULL, 128, MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE);
    if (!stub)
    {
        return;
    }
    p = stub;
#define EMIT(...)                                        \
    do                                                   \
    {                                                    \
        static const unsigned char b_[] = {__VA_ARGS__}; \
        memcpy(p, b_, sizeof(b_));                       \
        p += sizeof(b_);                                 \
    } while (0)
#define EMIT32(x)         \
    do                    \
    {                     \
        v = (DWORD)(x);   \
        memcpy(p, &v, 4); \
        p += 4;           \
    } while (0)
#define CALLTO(t)                                         \
    do                                                    \
    {                                                     \
        EMIT(0xE8);                                       \
        EMIT32((UINT_PTR)(t) - (UINT_PTR)(p + 4));        \
    } while (0)
    EMIT(0x8B, 0x4D, 0x34); // mov ecx, [ebp+34h]   m_pWeapons
    EMIT(0x85, 0xC9);       // test ecx, ecx
    EMIT(0x75);             // jnz have
    jnz_have = p++;
    EMIT(0x50);             // push eax (the caller's value, used at +0x40E22)
    EMIT(0x8B, 0x15);       // mov edx, [globals]
    EMIT32(gs + GS_RVA_GAMEDB_GLOBALS);
    EMIT(0x0F, 0xB7, 0x92, 0x4C, 0x01, 0x00, 0x00); // movzx edx, word [edx+14Ch]  weapon count
    EMIT(0xC1, 0xE2, 0x02);                         // shl edx, 2
    EMIT(0x52);                                     // push edx (size, kept)
    EMIT(0x52);                                     // push edx (argument)
    CALLTO(gs + GS_RVA_ALLOC);
    EMIT(0x83, 0xC4, 0x04);                         // add esp, 4
    EMIT(0x5A);                                     // pop edx (size)
    EMIT(0x85, 0xC0);                               // test eax, eax
    EMIT(0x74);                                     // jz bail
    jz_bail = p++;
    EMIT(0x52, 0x6A, 0x00, 0x50);                   // push size; push 0; push eax
    CALLTO(gs + GS_RVA_MEMSET);
    EMIT(0x83, 0xC4, 0x0C);                         // add esp, 0Ch  (eax = the array)
    EMIT(0x89, 0x45, 0x34);                         // mov [ebp+34h], eax
    EMIT(0x8B, 0xC8);                               // mov ecx, eax
    EMIT(0xF0, 0xFF, 0x05);                         // lock inc [hits]
    EMIT32(&g_weapons_guard_hits);
    EMIT(0x58);                                     // pop eax
    have = p;
    *jnz_have = (unsigned char)(have - (jnz_have + 1));
    EMIT(0x8B, 0x14, 0xB9);                         // have: mov edx, [ecx+edi*4]
    EMIT(0xE9);                                     // jmp site+6
    EMIT32((UINT_PTR)(gs + GS_RVA_GIVE_WEAPON_NEXT) - (UINT_PTR)(p + 4));
    *jz_bail = (unsigned char)(p - (jz_bail + 1));
    EMIT(0x58);                                     // bail: pop eax
    EMIT(0xE9);                                     // jmp to "no weapon" (return false)
    EMIT32((UINT_PTR)(gs + GS_RVA_GIVE_WEAPON_FAIL) - (UINT_PTR)(p + 4));
#undef EMIT
#undef EMIT32
#undef CALLTO
    if (!VirtualProtect(site, 6, PAGE_EXECUTE_READWRITE, &old))
    {
        return;
    }
    v = (DWORD)((UINT_PTR)stub - (UINT_PTR)(site + 5));
    site[0] = 0xE9;
    memcpy(site + 1, &v, 4);
    site[5] = 0x90;
    VirtualProtect(site, 6, old, &old);
    FlushInstructionCache(GetCurrentProcess(), site, 6);
    log_line("proxy: weapons guard on (a soldier with no weapons array gets one instead of faulting)");
}

static unsigned char *gun_game_server(void)
{
    static unsigned char *gs;
    static int checked;
    if (!checked)
    {
        HMODULE m = GetModuleHandleA("GameServer.dll");
        if (!m)
        {
            return NULL; // not loaded yet (no match hosted): ask again later
        }
        checked = 1;
        if (m)
        {
            IMAGE_NT_HEADERS *nt = (IMAGE_NT_HEADERS *)((unsigned char *)m + ((IMAGE_DOS_HEADER *)m)->e_lfanew);
            if (nt->FileHeader.TimeDateStamp == GS_TIMESTAMP)
            {
                gs = (unsigned char *)m;
                ai_weapon_guard_install(gs);
                ammo_guard_install(gs);
                weapons_guard_install(gs);
                list_guard_install(gs);
                zone_guard_install(gs);
                command_log_install(gs);
                turret_trace_install(gs);
                scn_area_install(gs);
            }
        }
        if (!gs)
        {
            log_line("gun game: unknown GameServer.dll, weapons will change on respawn only");
        }
    }
    return gs;
}

// Returns 1 when the seat's player was found.
static int gun_game_swap(unsigned char *gs, unsigned int seat, unsigned int step)
{
    void **p = *(void ***)(gs + GS_RVA_PLAYER_LIST);
    void **end = *(void ***)(gs + GS_RVA_PLAYER_LIST + 4);
    for (; p && p < end; ++p)
    {
        unsigned char *player = (unsigned char *)*p;
        unsigned char *data, *weapon;
        void **primary, **sidearm, **melee, **grenade, **use;
        void *lent, *pistol = NULL;
        int lent_sidearm, lent_melee, lent_grenade;
        if (!player || ((fn_player_seat)(gs + GS_RVA_PLAYER_SEAT))(player, NULL) != seat ||
            !*(void **)(player + GS_PLAYER_CLIENT))
        {
            continue;
        }
        data = ((fn_client_data)(gs + GS_RVA_CLIENT_DATA))(*(void **)(gs + GS_RVA_CLIENT_DATA_MGR), NULL,
                                                         *(void **)(player + GS_PLAYER_CLIENT));
        if (!data)
        {
            log_line("gun game: seat %u has no client data yet", seat);
            return 1;
        }
        primary = (void **)(data + GS_CLIENT_PRIMARY);
        sidearm = (void **)(data + GS_CLIENT_SIDEARM);
        melee = (void **)(data + GS_CLIENT_MELEE);
        grenade = (void **)(data + GS_CLIENT_GRENADE);
        if ((step & GUN_GAME_FROM_SIDEARM) && !*primary && *sidearm)
        {
            pistol = *sidearm;
            *primary = pistol;
        }
        if (!*primary)
        {
            // Not spawned with a ladder weapon yet: the respawn hands it over.
            log_line("gun game: seat %u carries nothing to swap, left for the respawn", seat);
            return 1;
        }
        lent = *primary;
        lent_sidearm = !*sidearm;
        lent_melee = !*melee;
        lent_grenade = !*grenade;
        if (lent_sidearm)
        {
            *sidearm = lent;
        }
        if (lent_melee)
        {
            *melee = lent;
        }
        if (lent_grenade)
        {
            *grenade = lent;
        }
        ((fn_live_swap)(gs + GS_RVA_LIVE_SWAP))(player, NULL);
        if (lent_sidearm && *sidearm == lent)
        {
            *sidearm = NULL;
        }
        if (lent_melee && *melee == lent)
        {
            *melee = NULL;
        }
        if (lent_grenade && *grenade == lent)
        {
            *grenade = NULL;
        }
        if (pistol)
        {
            if (*primary == pistol)
            {
                *primary = NULL; // the table named no gun: the pistol stays where it is
            }
            else if (*sidearm == pistol)
            {
                *sidearm = NULL; // dropped as the "primary"
            }
        }
        use = primary;
        if (step & GUN_GAME_TO_MELEE)
        {
            if (*primary && *melee)
            {
                ((fn_remove_weapon)(gs + GS_RVA_REMOVE_WEAPON))(player + GS_PLAYER_INVENTORY, NULL, *primary);
                *primary = NULL;
            }
            use = melee;
        }
        weapon = *use ? ((fn_find_weapon)(gs + GS_RVA_FIND_WEAPON))(player + GS_PLAYER_ARSENAL, NULL, *use) : NULL;
        if (weapon && weapon[0x54])
        {
            ((fn_change_weapon)(gs + GS_RVA_CHANGE_WEAPON))(player, NULL, *use, 1, 0, 1, 1);
        }
        log_line("gun game: seat %u swapped (step %#x): primary %p sidearm %p melee %p, %s", seat, step,
                 *primary, *sidearm, *melee, weapon && weapon[0x54] ? "switched to it" : "not switched");
        return 1;
    }
    return 0;
}

static void __cdecl gun_game_weapon_change(int seat)
{
    unsigned char *host = orig_GetServerHostData ? orig_GetServerHostData() : NULL;
    unsigned char *gs;
    unsigned int step = 0;
    int i;
    for (i = 0; host && i < 20; ++i)
    {
        unsigned char *row = host + 96 * i;
        if (*(DWORD *)(row + 904) == (DWORD)(seat & 0xFF))
        {
            DWORD mark = *(DWORD *)(row + 944);
            if ((mark & 0xFFFFFF00u) == GUN_GAME_LIVE && (mark & 1))
            {
                *(DWORD *)(row + 944) = 0; // GameServer.dll never sees the marker
                step = mark & 0xFFu;
                g_gun_game_seen = 1;
            }
            break;
        }
    }
    if (!step)
    {
        if (cb_weapon_change)
        {
            cb_weapon_change(seat);
        }
        return;
    }
    gs = g_gun_game_off ? NULL : gun_game_server();
    if (!gs)
    {
        return; // the table is updated: the weapon comes with the respawn
    }
    __try
    {
        if (!gun_game_swap(gs, (unsigned int)(seat & 0xFF), step))
        {
            log_line("gun game: seat %d has no player to swap yet", seat & 0xFF);
        }
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        g_gun_game_off = 1;
        log_line("gun game: live swap for seat %d faulted (%08lx); weapons change on respawn from now on",
                 seat & 0xFF, GetExceptionCode());
    }
}

// A Gun Game player may carry only the ladder's weapons. The lobby marks the
// slots that must stay empty with GUN_GAME_STRIP in the seat's row of the host
// table, and the spawn loadout and the live swap honour that; but a weapon can
// still arrive some other way afterwards (a player on the last step, who has
// no gun, came back from a respawn with one). So, twice a second, anything in
// a living player's inventory that is not one of the weapons of an unstripped
// slot is taken away again (CPlayerInventory::RemoveWeapon, which also tells
// the client), and the player is switched to a weapon that is left.
//
// RemoveWeapon empties the slot the weapon's own record names (SlotNum), not
// the slot the record was found in. A record left in another slot stayed
// there, was "removed" again every half second, and the first version of
// this check then gave up on the whole seat (both players of the first real
// Gun Game match, at their first weapon change). So: a record the arsenal
// does not hold is only a stale slot entry and is cleared in place; a slot
// RemoveWeapon emptied by mistake is put back; and what keeps coming back is
// let be record by record, never seat by seat.
#define GUN_GAME_STRIP 1u
#define GS_INVENTORY_SLOTS 112u // HRECORD *begin, end at +4: the weapon in each slot
#define GS_RVA_DATABASE 0x652590u // ILTDatabase; vtable +88 is GetRecordName(record)

typedef const char *(__fastcall *fn_record_name)(void *db, void *edx, void *record);

static const char *gun_game_record_name(unsigned char *gs, void *record)
{
    const char *name = NULL;
    __try
    {
        void **db = *(void ***)(gs + GS_RVA_DATABASE);
        name = db && record ? ((fn_record_name)((void **)*db)[22])(db, NULL, record) : NULL;
        if (name && !name[0])
        {
            name = NULL;
        }
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        name = NULL; // only a name for the log: never worth a fault
    }
    return name ? name : "?";
}

static void gun_game_enforce(unsigned char *gs)
{
    static const unsigned int slot_offset[4] = {GS_CLIENT_PRIMARY, GS_CLIENT_SIDEARM, GS_CLIENT_MELEE, GS_CLIENT_GRENADE};
    unsigned char *host = orig_GetServerHostData ? orig_GetServerHostData() : NULL;
    void **p = *(void ***)(gs + GS_RVA_PLAYER_LIST);
    void **end = *(void ***)(gs + GS_RVA_PLAYER_LIST + 4);
    for (; host && p && p < end; ++p)
    {
        unsigned char *player = (unsigned char *)*p, *data, *row = NULL, *inventory;
        void *allowed[8], **slots, **slots_end, **slot, *keep = NULL;
        unsigned int seat;
        static DWORD churn_at[32];
        static unsigned char churn[32];
        static void *churn_record[32], *let_be[32][4];
        void *before[32], *last = NULL;
        int i, n = 0, stripped = 0, removed = 0, cleared = 0, count;
        if (!player || !*(void **)(player + GS_PLAYER_CLIENT) || player[GS_PLAYER_STATE] != GS_PLAYER_ALIVE)
        {
            continue;
        }
        seat = ((fn_player_seat)(gs + GS_RVA_PLAYER_SEAT))(player, NULL);
        for (i = 0; i < 20; ++i)
        {
            if (*(DWORD *)(host + 96 * i + 904) == seat)
            {
                row = host + 96 * i;
                break;
            }
        }
        if (!row || !seat)
        {
            continue;
        }
        data = ((fn_client_data)(gs + GS_RVA_CLIENT_DATA))(*(void **)(gs + GS_RVA_CLIENT_DATA_MGR), NULL,
                                                         *(void **)(player + GS_PLAYER_CLIENT));
        if (!data)
        {
            continue;
        }
        for (i = 0; i < 4; ++i)
        {
            void **carried = (void **)(data + slot_offset[i]);
            if (*(DWORD *)(row + 928 + 4 * i) == GUN_GAME_STRIP)
            {
                ++stripped;
            }
            else if (*carried)
            {
                allowed[n++] = *carried;
            }
        }
        if (!stripped)
        {
            continue; // not a Gun Game row
        }
        // The grenade's second record goes with the grenade slot. The PvE
        // slot (+56) is never part of a ladder step.
        if (*(DWORD *)(row + 928 + 4 * 3) != GUN_GAME_STRIP && *(void **)(data + 52))
        {
            allowed[n++] = *(void **)(data + 52);
        }
        inventory = player + GS_PLAYER_INVENTORY;
        slots = *(void ***)(inventory + GS_INVENTORY_SLOTS);
        slots_end = *(void ***)(inventory + GS_INVENTORY_SLOTS + 4);
        if (!slots || slots_end < slots || slots_end - slots > 32)
        {
            continue;
        }
        count = (int)(slots_end - slots);
        for (slot = slots; slot < slots_end; ++slot)
        {
            void *record = *slot;
            unsigned char *weapon;
            int ok = !record, held;
            for (i = 0; !ok && i < n; ++i)
            {
                ok = allowed[i] == record;
            }
            for (i = 0; !ok && seat < 32 && i < 4; ++i)
            {
                ok = let_be[seat][i] == record;
            }
            if (ok)
            {
                continue;
            }
            weapon = ((fn_find_weapon)(gs + GS_RVA_FIND_WEAPON))(player + GS_PLAYER_ARSENAL, NULL, record);
            held = weapon && weapon[0x54];
            if (held)
            {
                memcpy(before, slots, (size_t)count * sizeof(void *));
                ((fn_remove_weapon)(gs + GS_RVA_REMOVE_WEAPON))(inventory, NULL, record);
                for (i = 0; i < count; ++i)
                {
                    // Emptied because the removed record names that slot,
                    // while another, allowed weapon sits in it.
                    if (!slots[i] && before[i] && before[i] != record)
                    {
                        slots[i] = before[i];
                    }
                }
                ++removed;
            }
            if (*slot == record)
            {
                *slot = NULL; // not (or no longer) in the arsenal: a stale entry
                ++cleared;
            }
            for (i = 0; i < 4; ++i)
            {
                if (*(void **)(data + slot_offset[i]) == record)
                {
                    *(void **)(data + slot_offset[i]) = NULL;
                }
            }
            last = record;
            log_line("gun game: seat %u slot %d held %s (%s), not on its ladder step: %s", seat, (int)(slot - slots),
                     gun_game_record_name(gs, record), held ? "in the arsenal" : "stale entry",
                     held ? "removed" : "cleared");
        }
        if (!removed && !cleared)
        {
            continue;
        }
        if (seat < 32 && last)
        {
            // The same record straight back, five times running: something
            // else owns it. Let that one record be; the rest is still checked.
            churn[seat] = last == churn_record[seat] && GetTickCount() - churn_at[seat] < 1600 ? churn[seat] + 1 : 1;
            churn_record[seat] = last;
            churn_at[seat] = GetTickCount();
            if (churn[seat] > 4)
            {
                for (i = 0; i < 4 && let_be[seat][i]; ++i)
                {
                }
                if (i < 4)
                {
                    let_be[seat][i] = last;
                }
                churn[seat] = 0;
                log_line("gun game: seat %u keeps getting %s back; that weapon is left alone from now on", seat,
                         gun_game_record_name(gs, last));
            }
        }
        if (!removed)
        {
            continue; // only stale entries: the player's hands are unchanged
        }
        // Put a weapon that is left in the player's hands: the gun, else the
        // pistol, else the melee weapon.
        for (i = 0; i < 3 && !keep; ++i)
        {
            void *record = *(void **)(data + slot_offset[i]);
            unsigned char *weapon = record && *(DWORD *)(row + 928 + 4 * i) != GUN_GAME_STRIP
                                        ? ((fn_find_weapon)(gs + GS_RVA_FIND_WEAPON))(player + GS_PLAYER_ARSENAL, NULL, record)
                                        : NULL;
            if (weapon && weapon[0x54])
            {
                keep = record;
            }
        }
        if (keep)
        {
            ((fn_change_weapon)(gs + GS_RVA_CHANGE_WEAPON))(player, NULL, keep, 1, 0, 1, 1);
        }
        log_line("gun game: seat %u carried %d weapon(s) that are not on its ladder step, removed%s", seat, removed,
                 keep ? "" : " (nothing left to switch to)");
    }
}

// Weapons lying in the map (placed by the level, or dropped) are not part of
// anybody's ladder. CPlayerInventory::PickupWeapon (message 1005 of the
// inventory's pickup handler, sub_10143090) answers 0 for "not taken", and
// the handler then tells the item so (message 1006) and the item stays where
// it is. In a Gun Game match, and only there, the function is made to answer
// 0 at once: the change goes in when the rows show a Gun Game match and comes
// out again the moment they no longer do (a worker hosts one match and exits,
// so that is a second lock on the same door). No other mode ever runs the
// changed code.
#define GS_RVA_PICKUP_WEAPON 0x1417A0u // char __thiscall (inventory, sender, message), ret 8

static const unsigned char g_pickup_stock[5] = {0x81, 0xEC, 0xC0, 0x00, 0x00};  // sub esp, 0xC0 (first 5 of 6 bytes)
static const unsigned char g_pickup_refuse[5] = {0x32, 0xC0, 0xC2, 0x08, 0x00}; // xor al, al; ret 8

// on = 1: refuse pickups; on = 0: the stock code again. Returns 1 when the
// code is in the wanted state.
static int gun_game_pickups(unsigned char *gs, int on)
{
    const unsigned char *from = on ? g_pickup_stock : g_pickup_refuse;
    const unsigned char *to = on ? g_pickup_refuse : g_pickup_stock;
    unsigned char *at = gs + GS_RVA_PICKUP_WEAPON;
    DWORD old = 0;
    if (memcmp(at, to, 5) == 0)
    {
        return 1;
    }
    if (memcmp(at, from, 5) != 0 || at[5] != 0x00)
    {
        log_line("gun game: PickupWeapon is not the known code, left as it is");
        return 0;
    }
    if (!VirtualProtect(at, 5, PAGE_EXECUTE_READWRITE, &old))
    {
        log_line("gun game: cannot change PickupWeapon (%lu), left as it is", GetLastError());
        return 0;
    }
    memcpy(at, to, 5);
    VirtualProtect(at, 5, old, &old);
    FlushInstructionCache(GetCurrentProcess(), at, 5);
    log_line(on ? "gun game: weapons lying in the map cannot be picked up in this match"
                : "gun game: this is no Gun Game match any more, weapons can be picked up again");
    return 1;
}

// A Gun Game match is known by its rows: a seat with a slot the lobby marked
// to stay empty. (Waiting for the first live weapon change, as before, left
// everything unchecked until somebody made a kill.)
static int gun_game_rows(void)
{
    unsigned char *host = orig_GetServerHostData ? orig_GetServerHostData() : NULL;
    int i, k;
    for (i = 0; host && i < 20; ++i)
    {
        unsigned char *row = host + 96 * i;
        if (!*(DWORD *)(row + 904))
        {
            continue;
        }
        for (k = 0; k < 4; ++k)
        {
            if (*(DWORD *)(row + 928 + 4 * k) == GUN_GAME_STRIP)
            {
                return 1;
            }
        }
    }
    return 0;
}

static void gun_game_tick(void)
{
    static DWORD last;
    static int pickups_off;
    unsigned char *gs;
    if (g_gun_game_off || GetTickCount() - last < 500)
    {
        return;
    }
    last = GetTickCount();
    // Soul King rows carry GUN_GAME_STRIP too (the lobby empties the specter's
    // other slots), so they looked like Gun Game: the check then took away the
    // weapons of a soldier a player took over (and faulted on them, e06d7363).
    // CServerMissionMgr (GameServer +0x650444) mode byte +229: 6 is Soul King.
    gs = gun_game_server();
    if (gs)
    {
        unsigned char *mission = NULL;
        __try
        {
            mission = *(unsigned char **)(gs + 0x650444u);
            if (mission && mission[229] != 6)
            {
                mission = NULL;
            }
        }
        __except (EXCEPTION_EXECUTE_HANDLER)
        {
            mission = NULL;
        }
        if (mission)
        {
            if (pickups_off)
            {
                gun_game_pickups(gs, 0);
                pickups_off = 0;
            }
            g_gun_game_seen = 0;
            return;
        }
    }
    if (!gun_game_rows())
    {
        // Not a Gun Game match (or not one any more): nothing of this runs.
        if (pickups_off)
        {
            gs = gun_game_server();
            if (gs)
            {
                gun_game_pickups(gs, 0);
            }
            pickups_off = 0;
        }
        g_gun_game_seen = 0;
        return;
    }
    gs = gun_game_server();
    if (!gs)
    {
        return;
    }
    g_gun_game_seen = 1;
    if (!pickups_off)
    {
        pickups_off = 1;
        gun_game_pickups(gs, 1);
    }
    __try
    {
        gun_game_enforce(gs);
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        g_gun_game_off = 1;
        log_line("gun game: checking the players' weapons faulted (%08lx); no more live changes this match",
                 GetExceptionCode());
    }
}

__declspec(dllexport) void __cdecl Set_On_HOST_GAME_WEAPON_CHANGE_Callback(void *cb)
{
    cb_weapon_change = (fn_weapon_change)cb;
    if (orig_set_weapon_change)
    {
        orig_set_weapon_change(cb && GetModuleHandleA("EngineServer.dll") ? (void *)gun_game_weapon_change : cb);
    }
}

// ---------------------------------------------------------- king of the hill
//
// King of the Hill (server/internal/proudnet/koth.go) is a Team Deathmatch
// whose score is time spent holding a zone that moves around the map. The
// lobby owns the rules: it tells this dedicated server when to put the hill
// somewhere (new), and this side answers with who is standing on it.
//
// Lobby -> here: NotifyOccupy 0x9255 [KOTH_MAGIC][command][hill number], sent
// to the dedicated server only. ZNetwork hands it to the HOST_GAME_OCCUPY
// callback; rows without the magic go on to GameServer.dll untouched.
// Here -> lobby: RequestOccupy 0x9097 through Send_HOST_GAME_OCCUPY:
//   [seats 1-8][seats 9-16][KOTH_REPORT_OCCUPANTS]  who is inside, as a seat mask
//   [hill number][0][KOTH_REPORT_PLACED]             the hill is in place
//
// Where the hill goes. Nothing in a Team Deathmatch world says where a hill
// could be, so the spots come from the players: every place somebody has
// walked on level ground is a spot the hill can be reached at. The hill is a
// random one of them that is not near a spawn point of the map, is a real
// walk from the hill before it, and is on the ground floor where the map has
// storeys (koth_choose). The draw is weighted, not even: towards the middle
// of the map, half way between the two teams' spawn points; towards the side
// of the team that is behind (the lobby says how far, KOTH_CMD_LEAN); and
// towards whichever side the hills so far have favoured less, so that over a
// match neither spawn has the hill on its doorstep more than the other.
//
// What players see. A SpecialFX object carrying the game's own team area glow
// (CYMap_TeamArea_8x8 of fx/cy_fx.fxp, which the PvE maps use for their
// gathering zones; world units are centimetres, so the zone's radius of 400
// matches its 8 m), and a NavMarker (the
// HUD icon with a distance that Control Point uses), both spawned with
// GameServer.dll's own helpers and removed when the hill moves:
//   sub_10201300(class, user data, pos + rotation)  GetClass + CreateObject
//   sub_10125130 NavMarkerCreator::SpawnMarker
//   SpecialFX::CreateSFXMessage (sub_101F2770) is the format of the effect
//   message: u8 56 (SFX_CLIENTFXGROUP), bit has target, string effect name,
//   bit smooth shutdown, bit loop, bit on.
// Dedicated servers only, known GameServer.dll only; a fault switches the
// hill off for the rest of the match.
#define KOTH_MAGIC 0xFBu
#define KOTH_CMD_PLACE 1u
#define KOTH_CMD_STOP 2u
#define KOTH_CMD_LEAN 3u // [100 + lean]: -30..30, hundredths towards room team 2's spawn (team 1 leads)
#define KOTH_CMD_RESTART_FADE 4u // not King of the Hill: a scenario round restarted after a wipe
#define KOTH_CMD_TURRET_EXIT 5u  // not King of the Hill: take the player in seat [c] off the turret they operate
#define KOTH_CMD_RESTART_COMING 6u // not King of the Hill: round [c] is about to be ended for a checkpoint restart
#define KOTH_REPORT_OCCUPANTS 0xF0u
#define KOTH_REPORT_PLACED 0xF1u

#define GS_RVA_LTSERVER 0x6371C0u         // ILTServer *
#define GS_RVA_LTDATABASE 0x652590u       // ILTDatabase *
#define GS_RVA_NAV_TYPE_DB 0x655D7Cu      // NavMarkerTypeDB *: HDATABASE at +264, its category at +268
#define GS_RVA_SPAWN_OBJECT 0x201300u     // void *__cdecl (const char *cls, void *user, float pos_rot[7])
#define GS_RVA_MSG_INIT 0x297C0u          // CAutoMessage::Init, __thiscall (ILTMessage_Write **)
#define GS_RVA_NAV_CREATOR 0xF9DA0u       // NavMarkerCreator::NavMarkerCreator, __thiscall
#define GS_RVA_NAV_SPAWN 0x125130u        // NavMarker *__thiscall NavMarkerCreator::SpawnMarker
#define GS_RVA_START_POINTS 0x636F80u     // GameStartPoint ** begin, end at +4
#define LTSERVER_GET_POS 72u              // void (HOBJECT, LTVector *)
#define LTSERVER_INTERSECT_SEGMENT 156u   // bool (IntersectQuery &, IntersectInfo *): CProjectile::DoVector's call
#define LTSERVER_REMOVE_OBJECT 376u       // void (HOBJECT)
#define LTSERVER_SET_SFX_MESSAGE 464u     // void (HOBJECT, ILTMessage_Read *)
#define LTDB_GET_CATEGORY 32u             // HCATEGORY (HDATABASE, const char *)
#define LTDB_GET_RECORD 68u               // HRECORD (HCATEGORY, const char *)
#define LTMSG_RELEASE 8u
#define LTMSG_ADDREF 4u
#define LTMSG_READ 28u
#define LTMSG_WRITE_BITS 36u              // (value, bits)
#define LTMSG_WRITE_STRING 56u            // (const char *)
#define SFX_CLIENTFXGROUP 56u

#define KOTH_MAX_SPOTS 400
#define KOTH_MAX_SEATS 16
#define KOTH_MAX_STARTS 64
#define KOTH_MIN_MOVE 900.0f // centimetres: a new hill is normally no nearer the old one than this
#define KOTH_STOREY 200.0f   // spots this little above the lowest usable one are on the same floor
#define GS_START_POINT_TEAM 21u // GameStartPoint: engine team 0 or 1, 0xFF none (sub_100ED0F0)

typedef void(__cdecl *fn_occupy)(int a, int b, int c);
typedef void(__cdecl *fn_send_occupy)(char a, char b, int c);
typedef void *(__fastcall *fn_virtual0)(void *self, void *edx);
typedef void *(__fastcall *fn_virtual1)(void *self, void *edx, void *a);
typedef void *(__fastcall *fn_virtual2)(void *self, void *edx, void *a, void *b);
typedef void *(__cdecl *fn_spawn_object)(const char *cls, void *user, float *pos_rot);

static fn_set_cb orig_set_occupy;
static fn_occupy cb_occupy;
static fn_send_occupy orig_send_occupy;
static void(__cdecl *orig_tick)(void);

static struct
{
    int on;              // the lobby asked for a hill this match
    int off;             // a fault: no more engine calls
    int want;            // hill number the lobby wants in place (0 = none)
    int placed;          // hill number that is in place
    DWORD asked_at;      // when the lobby asked for the hill that is not placed yet
    float hill[3];       // where it is (a spot: player origin height)
    float before[3];     // where the one before it was
    float start[KOTH_MAX_STARTS][3]; // the start points of the map
    int starts, starts_read;
    int sides;           // the map has start points for either team, a real distance apart
    float base[2][3];    // the middle of each team's start points (engine team 0 = room team 1)
    float middle[3];     // of the map: half way between the bases, else the middle of all start points
    float reach;         // how far from the middle the map goes
    float lean;          // asked for by the lobby: > 0 puts the hill nearer base[1]
    float debt;          // how far the hills so far have leaned on their own (sum of side - lean)
    void *fx, *marker;   // BaseClass * of the two objects
    float spot[KOTH_MAX_SPOTS][3];
    int spots;
    float spawn[KOTH_MAX_SEATS + 1][3];
    unsigned char seen[KOTH_MAX_SEATS + 1];
    float last[KOTH_MAX_SEATS + 1][3];
    unsigned int reported;
    DWORD reported_at, ticked_at;
    int effect_again; // ticks left on which the effect message is set again
    float radius, height, floor;
    char effect[64], icon[64];
    int icon_logged;
    unsigned int rng;
} koth;

static void *koth_vcall0(void *self, unsigned int offset)
{
    return ((fn_virtual0)(*(void ***)self)[offset / 4])(self, NULL);
}

static void *koth_vcall1(void *self, unsigned int offset, void *a)
{
    return ((fn_virtual1)(*(void ***)self)[offset / 4])(self, NULL, a);
}

static void *koth_vcall2(void *self, unsigned int offset, void *a, void *b)
{
    return ((fn_virtual2)(*(void ***)self)[offset / 4])(self, NULL, a, b);
}

static float koth_env(const char *name, float fallback, float low, float high)
{
    char buf[24];
    if (GetEnvironmentVariableA(name, buf, sizeof(buf)))
    {
        float v = (float)atof(buf);
        if (v >= low && v <= high)
        {
            return v;
        }
    }
    return fallback;
}

static float koth_dist2(const float *a, const float *b)
{
    float dx = a[0] - b[0], dy = a[1] - b[1], dz = a[2] - b[2];
    return dx * dx + dy * dy + dz * dz;
}

static unsigned int koth_random(void)
{
    koth.rng = koth.rng * 1664525u + 1013904223u;
    return koth.rng >> 8;
}

// The effect and the marker of the hill that is in place, gone.
static void koth_remove(unsigned char *gs)
{
    void *server = *(void **)(gs + GS_RVA_LTSERVER);
    void *objects[2];
    int i;
    objects[0] = koth.fx;
    objects[1] = koth.marker;
    koth.fx = koth.marker = NULL;
    for (i = 0; i < 2; ++i)
    {
        void *handle = objects[i] ? *(void **)((unsigned char *)objects[i] + 4) : NULL;
        if (handle)
        {
            koth_vcall1(server, LTSERVER_REMOVE_OBJECT, handle);
        }
    }
}

// Give the effect object its effect: the message clients build the glow from.
// SpecialFX writes one of its own when it is created and whenever it turns on
// or off, naming the effect in its world properties; an object spawned here
// has none ("<none>"), so this one replaces it.
static void koth_effect_message(unsigned char *gs, void *object)
{
    void *server = *(void **)(gs + GS_RVA_LTSERVER);
    void *handle = object ? *(void **)((unsigned char *)object + 4) : NULL;
    void *msg = NULL, *read;
    if (!handle)
    {
        return;
    }
    ((fn_virtual0)(gs + GS_RVA_MSG_INIT))(&msg, NULL);
    if (!msg)
    {
        return;
    }
    koth_vcall2(msg, LTMSG_WRITE_BITS, (void *)(UINT_PTR)SFX_CLIENTFXGROUP, (void *)8);
    koth_vcall2(msg, LTMSG_WRITE_BITS, (void *)0, (void *)1); // no target object
    koth_vcall1(msg, LTMSG_WRITE_STRING, koth.effect);
    koth_vcall2(msg, LTMSG_WRITE_BITS, (void *)1, (void *)1); // smooth shutdown
    koth_vcall2(msg, LTMSG_WRITE_BITS, (void *)1, (void *)1); // loop
    koth_vcall2(msg, LTMSG_WRITE_BITS, (void *)1, (void *)1); // on
    read = koth_vcall0(msg, LTMSG_READ);
    if (read)
    {
        koth_vcall0(read, LTMSG_ADDREF);
        koth_vcall2(server, LTSERVER_SET_SFX_MESSAGE, handle, read);
        koth_vcall0(read, LTMSG_RELEASE);
    }
    koth_vcall0(msg, LTMSG_RELEASE);
}

// The zone glow at pos: a SpecialFX object carrying the effect.
static void *koth_spawn_effect(unsigned char *gs, const float *pos)
{
    float pos_rot[7];
    void *object;
    pos_rot[0] = pos[0];
    pos_rot[1] = pos[1];
    pos_rot[2] = pos[2];
    pos_rot[3] = pos_rot[4] = pos_rot[5] = 0.0f;
    pos_rot[6] = 1.0f;
    object = ((fn_spawn_object)(gs + GS_RVA_SPAWN_OBJECT))("SpecialFX", NULL, pos_rot);
    if (object && !*(void **)((unsigned char *)object + 4))
    {
        object = NULL;
    }
    koth_effect_message(gs, object);
    return object;
}

// The HUD icon at pos, for everybody (team 255). The icon is a nav marker
// type of the game database.
static void *koth_spawn_marker(unsigned char *gs, const float *pos)
{
    static const char *const tables[2] = {"Interface/NavMarkerTypes", "Interface/NavMarkerTypes_FO"};
    const char *names[3];
    void *db = *(void **)(gs + GS_RVA_LTDATABASE);
    unsigned char *types = *(unsigned char **)(gs + GS_RVA_NAV_TYPE_DB);
    void *database = types ? *(void **)(types + 264) : NULL;
    unsigned char creator[64];
    void *type = NULL;
    int t, n;
    if (!db || !database)
    {
        log_line("koth: no game database (%p %p), the hill has no HUD icon", db, database);
        return NULL;
    }
    names[0] = koth.icon;
    names[1] = "Ghost_King";
    names[2] = "Goal_Enemy";
    for (n = 0; n < 3 && !type; ++n)
    {
        for (t = 0; t < 2 && !type; ++t)
        {
            void *category = ((void *(__fastcall *)(void *, void *, void *, const char *))(*(void ***)db)[LTDB_GET_CATEGORY / 4])(
                db, NULL, database, tables[t]);
            type = category ? koth_vcall2(db, LTDB_GET_RECORD, category, (void *)names[n]) : NULL;
            if (type && !koth.icon_logged)
            {
                koth.icon_logged = 1;
                log_line("koth: HUD icon is nav marker type %s in %s", names[n], tables[t]);
            }
        }
    }
    if (!type)
    {
        log_line("koth: no nav marker type \"%s\", the hill has no HUD icon", koth.icon);
        return NULL;
    }
    memset(creator, 0, sizeof(creator));
    ((fn_virtual0)(gs + GS_RVA_NAV_CREATOR))(creator, NULL);
    *(void **)(creator + 20) = type;
    creator[24] = 0xFF; // every team
    memcpy(creator + 28, pos, 12);
    creator[41] = 0; // a server object (removable), not a client-only marker
    return ((fn_virtual0)(gs + GS_RVA_NAV_SPAWN))(creator, NULL);
}

// Every living player's position by seat (1..16); the mask says which are set.
static unsigned int koth_positions(unsigned char *gs, float pos[KOTH_MAX_SEATS + 1][3])
{
    void *server = *(void **)(gs + GS_RVA_LTSERVER);
    void **p = *(void ***)(gs + GS_RVA_PLAYER_LIST);
    void **end = *(void ***)(gs + GS_RVA_PLAYER_LIST + 4);
    unsigned int present = 0;
    for (; p && p < end; ++p)
    {
        unsigned char *player = (unsigned char *)*p;
        unsigned int seat;
        void *handle;
        if (!player || !*(void **)(player + GS_PLAYER_CLIENT))
        {
            continue;
        }
        seat = ((fn_player_seat)(gs + GS_RVA_PLAYER_SEAT))(player, NULL);
        handle = *(void **)(player + 4);
        if (seat < 1 || seat > KOTH_MAX_SEATS || !handle || player[GS_PLAYER_STATE] != GS_PLAYER_ALIVE)
        {
            continue; // nobody, or dead: a body on the hill holds nothing
        }
        koth_vcall2(server, LTSERVER_GET_POS, handle, pos[seat]);
        present |= 1u << (seat - 1);
    }
    return present;
}

// Remember where players walk: the hill can only be where somebody has been.
static void koth_learn(unsigned int present, float pos[KOTH_MAX_SEATS + 1][3])
{
    int seat, i;
    for (seat = 1; seat <= KOTH_MAX_SEATS; ++seat)
    {
        float moved, rise;
        if (!(present & (1u << (seat - 1))))
        {
            continue;
        }
        if (!koth.seen[seat])
        {
            koth.seen[seat] = 1;
            memcpy(koth.spawn[seat], pos[seat], 12);
            memcpy(koth.last[seat], pos[seat], 12);
            continue;
        }
        moved = koth_dist2(pos[seat], koth.last[seat]);
        if (moved < 30.0f * 30.0f || moved > 400.0f * 400.0f)
        {
            // Standing still, or a jump too long to be walking (a respawn).
            if (moved > 400.0f * 400.0f)
            {
                memcpy(koth.last[seat], pos[seat], 12);
            }
            continue;
        }
        rise = pos[seat][1] - koth.last[seat][1];
        memcpy(koth.last[seat], pos[seat], 12);
        if (rise > 20.0f || rise < -20.0f)
        {
            continue; // jumping, falling or on stairs: not level ground
        }
        for (i = 0; i < koth.spots; ++i)
        {
            if (koth_dist2(koth.spot[i], pos[seat]) < 120.0f * 120.0f)
            {
                break;
            }
        }
        if (i == koth.spots && koth.spots < KOTH_MAX_SPOTS)
        {
            memcpy(koth.spot[koth.spots++], pos[seat], 12);
        }
    }
}

// The map's start points, read once: they say how big the map is and where
// its middle lies, and they are places a player can stand.
static void koth_start_points(unsigned char *gs)
{
    void *server = *(void **)(gs + GS_RVA_LTSERVER);
    void **p = *(void ***)(gs + GS_RVA_START_POINTS);
    void **end = *(void ***)(gs + GS_RVA_START_POINTS + 4);
    float all[3] = {0, 0, 0}, sum[2][3] = {{0, 0, 0}, {0, 0, 0}};
    int count[2] = {0, 0}, k;
    if (koth.starts_read)
    {
        return;
    }
    koth.starts_read = 1;
    for (; p && p < end && koth.starts < KOTH_MAX_STARTS; ++p)
    {
        void *handle = *p ? *(void **)((unsigned char *)*p + 4) : NULL;
        if (handle)
        {
            unsigned int team = ((unsigned char *)*p)[GS_START_POINT_TEAM];
            float *at = koth.start[koth.starts++];
            koth_vcall2(server, LTSERVER_GET_POS, handle, at);
            for (k = 0; k < 3; ++k)
            {
                all[k] += at[k];
                if (team < 2)
                {
                    sum[team][k] += at[k];
                }
            }
            if (team < 2)
            {
                ++count[team];
            }
        }
    }
    for (k = 0; k < 3 && koth.starts; ++k)
    {
        koth.middle[k] = all[k] / (float)koth.starts;
    }
    if (count[0] && count[1])
    {
        for (k = 0; k < 3; ++k)
        {
            koth.base[0][k] = sum[0][k] / (float)count[0];
            koth.base[1][k] = sum[1][k] / (float)count[1];
        }
        // Two bases a real walk apart: the map has sides. (Start points of
        // both teams mixed all over the map average out to the same place.)
        if (koth_dist2(koth.base[0], koth.base[1]) >= 1200.0f * 1200.0f)
        {
            koth.sides = 1;
            for (k = 0; k < 3; ++k)
            {
                koth.middle[k] = (koth.base[0][k] + koth.base[1][k]) * 0.5f;
            }
            koth.reach = (float)sqrt(koth_dist2(koth.base[0], koth.base[1])) * 0.5f;
        }
    }
    if (!koth.sides)
    {
        for (k = 0; k < koth.starts; ++k)
        {
            float d = (float)sqrt(koth_dist2(koth.start[k], koth.middle));
            if (d > koth.reach)
            {
                koth.reach = d;
            }
        }
    }
    if (koth.reach < 500.0f)
    {
        koth.reach = 500.0f;
    }
    log_line("koth: %d start point(s), %d and %d with a team, %s; middle (%.0f %.0f %.0f), reach %.0f", koth.starts,
             count[0], count[1], koth.sides ? "the map has sides" : "no sides", koth.middle[0], koth.middle[1],
             koth.middle[2], koth.reach);
}

// Which side of the map a spot is on: -1 at team 0's base, +1 at team 1's,
// 0 half way between them (and everywhere on a map without sides).
static float koth_side(const float *spot)
{
    float a, b;
    if (!koth.sides)
    {
        return 0.0f;
    }
    a = (float)sqrt(koth_dist2(spot, koth.base[0]));
    b = (float)sqrt(koth_dist2(spot, koth.base[1]));
    return a + b > 1.0f ? (a - b) / (a + b) : 0.0f;
}

// The side the next hill should be on: where the lobby wants it (towards the
// team that is behind) plus what evens out the hills so far.
static float koth_wanted_side(void)
{
    float want = koth.lean - 0.75f * koth.debt;
    return want > 0.45f ? 0.45f : want < -0.45f ? -0.45f : want;
}

// How much a spot counts in the draw. Never nothing: any usable spot can
// still come up, the likely ones are just the fair ones near the middle.
static float koth_weight(const float *spot, float want)
{
    float out = (float)sqrt(koth_dist2(spot, koth.middle)) / koth.reach, weight;
    if (out > 3.0f)
    {
        out = 3.0f;
    }
    if (koth.sides)
    {
        float off = (koth_side(spot) - want) / 0.2f;
        weight = (float)exp(-off * off) * (float)exp(-out * out * 0.6f);
    }
    else
    {
        weight = (float)exp(-out * out / 0.4f);
    }
    return weight + 0.03f;
}

// Pick the next hill. Returns 0 when nowhere will do yet (the hill in place
// stays until somewhere does).
//
// It is a random spot players have walked on the ground, never near one of the
// map's spawn points and a real walk away from the hill it replaces. Where the
// map has several storeys the lowest one that has a fair share of the usable
// spots is taken: the ground floor. Each pass asks for a little less. Among
// the spots that will do the draw is weighted (koth_weight).
static int koth_choose(unsigned char *gs, float out[3])
{
    static const float from_spawn[4] = {800.0f, 800.0f, 500.0f, 300.0f};
    static const float from_hill[4] = {1500.0f, KOTH_MIN_MOVE, KOTH_MIN_MOVE, 700.0f};
    int pass, i, k;
    koth_start_points(gs);
    if (!koth.placed && koth.spots < 12 && GetTickCount() - koth.asked_at < 20000)
    {
        return 0; // give the players a moment to spread out
    }
    if (!koth.sides && koth.spots >= 12)
    {
        // No team bases to go by (and such maps carry the start points of
        // every mode): the middle is the middle of where people play.
        float mid[3] = {0, 0, 0};
        for (i = 0; i < koth.spots; ++i)
        {
            for (k = 0; k < 3; ++k)
            {
                mid[k] += koth.spot[i][k] / (float)koth.spots;
            }
        }
        memcpy(koth.middle, mid, 12);
        koth.reach = 500.0f;
        for (i = 0; i < koth.spots; ++i)
        {
            float d = (float)sqrt(koth_dist2(koth.spot[i], koth.middle));
            if (d > koth.reach)
            {
                koth.reach = d;
            }
        }
    }
    for (pass = 0; pass < 4; ++pass)
    {
        int picks[KOTH_MAX_SPOTS], count = 0, low = 0;
        float lowest = 0;
        for (i = 0; i < koth.spots; ++i)
        {
            int ok = !koth.placed || (koth_dist2(koth.spot[i], koth.hill) >= from_hill[pass] * from_hill[pass] &&
                                      koth_dist2(koth.spot[i], koth.before) >= from_hill[pass] * from_hill[pass] * 0.25f);
            for (k = 0; ok && k < koth.starts; ++k)
            {
                if (koth_dist2(koth.spot[i], koth.start[k]) < from_spawn[pass] * from_spawn[pass])
                {
                    ok = 0;
                }
            }
            if (ok)
            {
                if (!count || koth.spot[i][1] < lowest)
                {
                    lowest = koth.spot[i][1];
                }
                picks[count++] = i;
            }
        }
        if (!count)
        {
            continue;
        }
        // The ground floor: the spots within a storey of the lowest one, when
        // they are a fair share of what there is to pick from.
        for (i = 0; i < count; ++i)
        {
            if (koth.spot[picks[i]][1] <= lowest + KOTH_STOREY)
            {
                ++low;
            }
        }
        if (low >= 3 && low * 5 >= count)
        {
            int kept = 0;
            for (i = 0; i < count; ++i)
            {
                if (koth.spot[picks[i]][1] <= lowest + KOTH_STOREY)
                {
                    picks[kept++] = picks[i];
                }
            }
            count = kept;
        }
        {
            float want = koth_wanted_side(), total = 0.0f, draw;
            for (i = 0; i < count; ++i)
            {
                total += koth_weight(koth.spot[picks[i]], want);
            }
            draw = total * (float)(koth_random() & 0xFFFFu) / 65536.0f;
            for (i = 0; i < count - 1; ++i)
            {
                draw -= koth_weight(koth.spot[picks[i]], want);
                if (draw < 0.0f)
                {
                    break;
                }
            }
            memcpy(out, koth.spot[picks[i]], 12);
            log_line("koth: drew from %d spot(s) (pass %d), wanted side %+.2f (lean %+.2f, debt %+.2f), got %+.2f, %.0f cm from the middle",
                     count, pass, want, koth.lean, koth.debt, koth_side(out), (float)sqrt(koth_dist2(out, koth.middle)));
            koth.debt += koth_side(out) - koth.lean;
        }
        return 1;
    }
    return 0;
}

// FEAR_KOTH_TEST=1 (smoke tests, no players): put the hill at the map's first
// start point, moved a little per hill, so the effect and the marker are
// really spawned and removed.
static int koth_test_spot(unsigned char *gs, float out[3])
{
    char buf[8];
    void **begin = *(void ***)(gs + GS_RVA_START_POINTS);
    void **end = *(void ***)(gs + GS_RVA_START_POINTS + 4);
    void *handle;
    if (!GetEnvironmentVariableA("FEAR_KOTH_TEST", buf, sizeof(buf)) || buf[0] != '1')
    {
        return 0;
    }
    out[0] = out[1] = out[2] = 0.0f;
    handle = begin && begin < end && *begin ? *(void **)((unsigned char *)*begin + 4) : NULL;
    if (handle)
    {
        koth_vcall2(*(void **)(gs + GS_RVA_LTSERVER), LTSERVER_GET_POS, handle, out);
    }
    out[0] += 100.0f * (float)koth.want;
    log_line("koth: test spot (%.0f %.0f %.0f), %d start point(s)", out[0], out[1], out[2],
             begin ? (int)(end - begin) : 0);
    return 1;
}

static void koth_report(unsigned int a, unsigned int b, unsigned int kind)
{
    if (orig_send_occupy)
    {
        orig_send_occupy((char)a, (char)b, (int)kind);
    }
}

// Once a quarter second, on the game thread (ZNetwork's Tick).
static void koth_tick(unsigned char *gs)
{
    float pos[KOTH_MAX_SEATS + 1][3];
    unsigned int present, inside = 0;
    int seat;
    memset(pos, 0, sizeof(pos));
    present = koth_positions(gs, pos);
    koth_learn(present, pos);
    if (koth.want != koth.placed)
    {
        float spot[3], at[3];
        if (!koth.want)
        {
            koth_remove(gs);
            koth.placed = 0;
            return;
        }
        if (!koth_choose(gs, spot) && !koth_test_spot(gs, spot))
        {
            return; // nobody has walked anywhere usable yet
        }
        koth_remove(gs);
        memcpy(koth.before, koth.placed ? koth.hill : spot, 12);
        memcpy(koth.hill, spot, 12);
        memcpy(at, spot, 12);
        at[1] -= koth.floor; // a spot is a player's origin: the glow goes on the ground
        koth.fx = koth_spawn_effect(gs, at);
        at[1] = spot[1] + 60.0f; // the icon at about head height
        koth.marker = koth_spawn_marker(gs, at);
        koth.placed = koth.want;
        koth.effect_again = 4;
        koth.reported = ~0u;
        log_line("koth: hill %d at (%.0f %.0f %.0f), %.0f cm from the last, %d spot(s) and %d start point(s) known, effect %s marker %s",
                 koth.placed, spot[0], spot[1], spot[2], (float)sqrt(koth_dist2(koth.hill, koth.before)), koth.spots,
                 koth.starts, koth.fx ? "up" : "MISSING", koth.marker ? "up" : "MISSING");
        koth_report((unsigned int)koth.placed, 0, KOTH_REPORT_PLACED);
    }
    if (!koth.placed)
    {
        return;
    }
    if (koth.effect_again > 0 && koth.fx)
    {
        // Once more after the object's own start-up has run.
        --koth.effect_again;
        koth_effect_message(gs, koth.fx);
    }
    for (seat = 1; seat <= KOTH_MAX_SEATS; ++seat)
    {
        float dx, dy, dz;
        if (!(present & (1u << (seat - 1))))
        {
            continue;
        }
        dx = pos[seat][0] - koth.hill[0];
        dy = pos[seat][1] - koth.hill[1];
        dz = pos[seat][2] - koth.hill[2];
        if (dx * dx + dz * dz <= koth.radius * koth.radius && dy >= -koth.height && dy <= koth.height)
        {
            inside |= 1u << (seat - 1);
        }
    }
    if (inside != koth.reported || GetTickCount() - koth.reported_at >= 2000)
    {
        koth.reported = inside;
        koth.reported_at = GetTickCount();
        koth_report(inside & 0xFF, (inside >> 8) & 0xFF, KOTH_REPORT_OCCUPANTS);
    }
}

// A scenario round that restarts after everybody died: the players' screens
// are told to fade back in and show the HUD, with the command the levels'
// own scripts use ("msg player (fadein N)"). Seen in Act01Ms02: dying in the
// first part of the map left the screen black after the restart, with the
// player alive again on the server. The command goes out twice, shortly after
// the round begins and again a little later, in case the first lands before
// the client has finished its own round-change fade.
#define GS_RVA_RUN_COMMAND 0x2BB50u // int __thiscall CCommandMgr (const char *command, HOBJECT sender, HOBJECT target)
#define GS_RVA_COMMAND_MGR 0x61AD6Cu // CCommandMgr * (what every caller loads into ecx)
typedef int(__fastcall *fn_run_command)(void *mgr, void *edx, const char *command, void *sender, void *target);

static struct
{
    int left;     // how many times the command is still to be sent
    DWORD next_at;
    int runaway_round; // Fire Storm round whose fire is to be reset first (0 = none)
    int scenario_round; // any other level: the restarted round, for scn_restart (0 = none)
} restart_fade;

// Fire Storm (pve_runaway, map table rows 423-425: easy, normal, hard).
//
// Each round's fire is a set of segments NN: a world model FE.WMNN (carrying
// the burn volume FE.BurnNN, the wall effect FX.WallNN, the sound
// Fire.Burn.FXNN) pushed along a path by the keyframer FE.KFNN (_N, _H for
// normal and hard), started by the command object FE.On.CONN. The path keys
// switch on more burn volumes (DMG.Vxx) and light the next segment. Nothing in
// the level ever turns a segment off, so restarting a round after a wipe put
// the team back inside its fire (owner, 2026-11-28). A restart now puts the
// round's fire back: every segment's starter, burn volume, wall, sound and
// keyframers off (a keyframer switched on while inactive starts over from its
// first key), the round's countdown again, then its first segment relit 25 s
// later, as a fresh round does; the keys relight the rest on their way.
// (GOTO <key> was tried first: three keyframers use another key base name, and
// the round 3 fire did not move after it, 2026-11-28 18:50.)
#define RUNAWAY_MAP_FIRST 423u
#define RUNAWAY_MAP_LAST 425u
static const struct
{
    unsigned char first;    // segment the round's start lights
    unsigned char segs[7];  // segments of the round (0 ends)
    const char *burns;      // burn volumes the round's keys light
} k_runaway_rounds[5] = {
    {1, {1}, "msg FE.Burn17 off;msg DMG.V01 off;msg DMG.V02 off;msg DMG.V03 off;"},
    {2, {2, 3}, "msg DMG.V04 off;msg DMG.V05 off;"},
    {4, {4, 5, 6, 7, 8}, "msg DMG.V06 off;msg DMG.V12 off;msg DMG.V14 off;msg DMG.V07 off;msg DMG.V08 off;msg DMG.V15 off;"},
    {9, {9, 10, 11, 12, 13, 14}, "msg DMG.V09 off;msg DMG.V10 off;msg DMG.V16 off;msg DMG.V17 off;msg DMG.V18 off;msg DMG.V19 off;"
                                 "msg DMG.V20 off;msg DMG.V21 off;msg DMG.V11 off;msg DMG.V13 off;"},
    {16, {16, 15}, ""},
};

static DWORD host_map_index(void)
{
    typedef unsigned char *(__cdecl * fn_host)(void);
    fn_host host_data = g_orig ? (fn_host)GetProcAddress(g_orig, "GetServerHostData") : NULL;
    unsigned char *host = host_data ? host_data() : NULL;
    return host ? *(DWORD *)(host + HOST_MAP_INDEX) : 0;
}

static int runaway_map(void)
{
    DWORD map = host_map_index();
    return map >= RUNAWAY_MAP_FIRST && map <= RUNAWAY_MAP_LAST;
}

// The 4th zone (PlayerTrigger T_TR04, at 24740 -928 -5189) is done as soon as
// one living player stands in it, so a team that lost players still goes on.
static int runaway_zone_one_enough(unsigned char *trigger)
{
    float pos[3];
    void *handle;
    if (!g_zone_gs || !runaway_map())
    {
        return 0;
    }
    handle = *(void **)(trigger + 4);
    if (!handle)
    {
        return 0;
    }
    pos[0] = pos[1] = pos[2] = 0.0f;
    __try
    {
        koth_vcall2(*(void **)(g_zone_gs + GS_RVA_LTSERVER), LTSERVER_GET_POS, handle, pos);
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        return 0;
    }
    return fabsf(pos[0] - 24740.0f) < 60.0f && fabsf(pos[2] + 5189.0f) < 60.0f;
}

// Test runs (FEAR_LOG_COMMANDS=1): log the level commands that name a fire
// segment, keyframer or burn volume, as they go through GameServer's command
// manager (CCommandMgr::QueueCommand, sub_10095F70, __thiscall (const char *,
// HOBJECT sender, HOBJECT target, bool); delayed commands and keyframer keys go
// through it), to see a relit fire run its path.
#define GS_RVA_QUEUE_COMMAND 0x95F70u
static int contains_nocase(const char *text, const char *word)
{
    size_t n = strlen(word);
    for (; *text; ++text)
    {
        if (_strnicmp(text, word, n) == 0)
        {
            return 1;
        }
    }
    return 0;
}

static void __cdecl command_log(const char *command)
{
    __try
    {
        if (command && (contains_nocase(command, "FE.On") || contains_nocase(command, "FE.KF") || contains_nocase(command, "DMG.V")))
        {
            log_line("command: %.200s", command);
        }
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
    }
}

static void command_log_install(unsigned char *gs)
{
    static const unsigned char expect[] = {0xB8, 0x18, 0x19, 0x00, 0x00}; // mov eax, 1918h (stack probe size)
    unsigned char *site = gs + GS_RVA_QUEUE_COMMAND;
    unsigned char *stub, *p;
    DWORD old, v;
    char flag[4];
    if (!GetEnvironmentVariableA("FEAR_LOG_COMMANDS", flag, sizeof(flag)) || flag[0] != '1')
    {
        return;
    }
    if (memcmp(site, expect, sizeof(expect)) != 0)
    {
        log_line("proxy: command log not installed (unexpected code)");
        return;
    }
    stub = (unsigned char *)VirtualAlloc(NULL, 64, MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE);
    if (!stub)
    {
        return;
    }
    p = stub;
    *p++ = 0x60;                                      // pushad
    *p++ = 0xFF; *p++ = 0x74; *p++ = 0x24; *p++ = 0x24; // push dword [esp+24h] (the command)
    *p++ = 0xB8;                                      // mov eax, command_log
    v = (DWORD)(UINT_PTR)&command_log;
    memcpy(p, &v, 4); p += 4;
    *p++ = 0xFF; *p++ = 0xD0;                         // call eax
    *p++ = 0x83; *p++ = 0xC4; *p++ = 0x04;            // add esp, 4
    *p++ = 0x61;                                      // popad
    memcpy(p, site, sizeof(expect)); p += sizeof(expect);
    *p = 0xE9;                                        // jmp site+5
    v = (DWORD)((UINT_PTR)(site + sizeof(expect)) - (UINT_PTR)(p + 5));
    memcpy(p + 1, &v, 4);
    if (!VirtualProtect(site, sizeof(expect), PAGE_EXECUTE_READWRITE, &old))
    {
        return;
    }
    v = (DWORD)((UINT_PTR)stub - (UINT_PTR)(site + 5));
    site[0] = 0xE9;
    memcpy(site + 1, &v, 4);
    VirtualProtect(site, sizeof(expect), old, &old);
    FlushInstructionCache(GetCurrentProcess(), site, sizeof(expect));
    log_line("proxy: command log on (FEAR_LOG_COMMANDS)");
}

static void runaway_reset(unsigned char *gs, void *mgr, void *sender, int round)
{
    static const char *const variant[3] = {"", "_N", "_H"};
    char cmd[640];
    int i, v, ok;
    if (round < 1 || round > 5)
    {
        return;
    }
    for (i = 0; i < 7 && k_runaway_rounds[round - 1].segs[i]; ++i)
    {
        int s = k_runaway_rounds[round - 1].segs[i];
        // The segment's starter goes off too, so its next "on" runs it again,
        // and its keyframers go inactive: a keyframer switched on while
        // inactive starts over from its first key (CSharedKeyFramer, ON).
        int n = wsprintfA(cmd, "msg FE.On.CO%02d off;msg FE.Burn%02d off;msg FX.Wall%02d off;msg Fire.Burn.FX%02d off;", s, s, s, s);
        if (s <= 14)
        {
            for (v = 0; v < 3; ++v)
            {
                n += wsprintfA(cmd + n, "msg FE.KF%02d%s off;", s, variant[v]);
            }
        }
        ok = ((fn_run_command)(gs + GS_RVA_RUN_COMMAND))(mgr, NULL, cmd, sender, sender);
        log_line("fire storm: round %d segment %02d put back (%s)", round, s, ok ? "ok" : "command refused");
    }
    if (*k_runaway_rounds[round - 1].burns)
    {
        ((fn_run_command)(gs + GS_RVA_RUN_COMMAND))(mgr, NULL, k_runaway_rounds[round - 1].burns, sender, sender);
    }
    wsprintfA(cmd, "msg system (bombtimerstart 25);delay 25 (msg system (bombtimerstart 0));delay 25 (msg FE.On.CO%02d on);",
              k_runaway_rounds[round - 1].first);
    ok = ((fn_run_command)(gs + GS_RVA_RUN_COMMAND))(mgr, NULL, cmd, sender, sender);
    log_line("fire storm: round %d fire relights in 25 s from segment %02d (%s)", round, k_runaway_rounds[round - 1].first,
             ok ? "ok" : "command refused");
}

// Turrets (CharacterProxy with PlayerProxyRecord "Turret": Fire Storm's APCs).
//
// How getting off is meant to work (GameClient PlayerCharacterProxy,
// GameServer CharacterProxy; the Turret record: UseDismountAnimations 0,
// DeactivateInputPattern = hold ProxyDeactivate 0.1 s, bound like Activate):
//   client: the hold completes and the current weapon is idle -> sends
//           MID_PLAYER_ACTIVATE (118) with type 6 and no target;
//   server: CPlayerObj::DoActivate (sub_10151920): type 6, no target, the
//           player has a proxy (+500) -> CharacterProxy::RequestDeactivate
//           (sub_10079970: state machine to state 3), whose entry sends the
//           client player event 62 and, with no dismount animation, the exit
//           event at once (the player is put beside the turret, proxy cleared).
// On the dedicated servers a player could not get off (owner, 2026-11-28) and
// nothing was logged, so:
// - every type 6 activate the server gets is logged with the turret's state,
//   to show which step is missing;
// - the lobby can order the exit itself (KOTH_CMD_TURRET_EXIT, the player's
//   "/exit" in chat): the same RequestDeactivate the activate would have run.
#define GS_RVA_DO_ACTIVATE 0x151920u         // char __thiscall CPlayerObj::DoActivate(CActivationData *)
#define GS_RVA_PROXY_DEACTIVATE 0x79970u     // int __thiscall CharacterProxy::RequestDeactivate()
#define LTSERVER_MEMBER_HANDLE_TO_OBJECT 92u // BaseClass *(__cdecl *)(HOBJECT)
#define ACTIVATION_TYPE 28u                  // u8: 6 = proxy
#define ACTIVATION_TARGET 44u                // HOBJECT
#define ACTIVATION_PROXY 6u
typedef void *(__cdecl * fn_handle_to_object)(void *handle);

static struct
{
    int pending; // seats to take off a turret, one bit each
} turret_exit;

// The CharacterProxy object a player operates, and its state (0 idle,
// 1 being mounted, 2 occupied, 3 being left, 4 disabled), or NULL.
static unsigned char *turret_of(unsigned char *gs, unsigned char *player, int *state)
{
    void *handle = *(void **)(player + CPLAYER_PROXY);
    unsigned char *server = *(unsigned char **)(gs + GS_RVA_LTSERVER);
    unsigned char *proxy, *machine;
    *state = -1;
    if (!handle || !server)
    {
        return NULL;
    }
    proxy = (unsigned char *)(*(fn_handle_to_object *)(server + LTSERVER_MEMBER_HANDLE_TO_OBJECT))(handle);
    machine = proxy ? *(unsigned char **)(proxy + 16) : NULL;
    if (machine)
    {
        *state = *(int *)(machine + 4);
    }
    return proxy;
}

static void __cdecl turret_trace(unsigned char *player, unsigned char *data)
{
    __try
    {
        unsigned int type = data[ACTIVATION_TYPE];
        void *target = *(void **)(data + ACTIVATION_TARGET);
        void *handle = *(void **)(player + CPLAYER_PROXY);
        int state = -1;
        if (type != ACTIVATION_PROXY && !handle)
        {
            return; // doors, pickups and the like
        }
        if (g_zone_gs)
        {
            turret_of(g_zone_gs, player, &state);
        }
        log_line("turret: activate from client %u: type %u, target %p, operating %p (turret state %d), alive %d",
                 *(unsigned int *)(player + CPLAYER_CLIENT), type, target, handle, state, player[CPLAYER_ALIVE] == 1);
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
    }
}

static void turret_trace_install(unsigned char *gs)
{
    static const unsigned char expect[] = {0x81, 0xEC, 0x5C, 0x01, 0x00, 0x00}; // sub esp, 15Ch
    unsigned char *site = gs + GS_RVA_DO_ACTIVATE;
    unsigned char *stub, *p;
    DWORD old, v;
    if (memcmp(site, expect, sizeof(expect)) != 0)
    {
        log_line("proxy: turret trace not installed (unexpected code)");
        return;
    }
    stub = (unsigned char *)VirtualAlloc(NULL, 64, MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE);
    if (!stub)
    {
        return;
    }
    p = stub;
    *p++ = 0x60;                                          // pushad
    *p++ = 0xFF; *p++ = 0x74; *p++ = 0x24; *p++ = 0x24;   // push dword [esp+24h] (the activation data)
    *p++ = 0x51;                                          // push ecx            (the player)
    *p++ = 0xB8;                                          // mov eax, turret_trace
    v = (DWORD)(UINT_PTR)&turret_trace;
    memcpy(p, &v, 4); p += 4;
    *p++ = 0xFF; *p++ = 0xD0;                             // call eax
    *p++ = 0x83; *p++ = 0xC4; *p++ = 0x08;                // add esp, 8
    *p++ = 0x61;                                          // popad
    memcpy(p, site, sizeof(expect)); p += sizeof(expect); // sub esp, 15Ch
    *p = 0xE9;                                            // jmp site+6
    v = (DWORD)((UINT_PTR)(site + sizeof(expect)) - (UINT_PTR)(p + 5));
    memcpy(p + 1, &v, 4);
    if (!VirtualProtect(site, sizeof(expect), PAGE_EXECUTE_READWRITE, &old))
    {
        return;
    }
    v = (DWORD)((UINT_PTR)stub - (UINT_PTR)(site + 5));
    site[0] = 0xE9;
    memcpy(site + 1, &v, 4);
    site[5] = 0x90;
    VirtualProtect(site, sizeof(expect), old, &old);
    FlushInstructionCache(GetCurrentProcess(), site, sizeof(expect));
    log_line("proxy: turret trace on (proxy activates are logged; /exit takes a player off a turret)");
}

static void turret_exit_tick(void)
{
    unsigned char *gs;
    void **p, **end;
    int pending = turret_exit.pending;
    if (!pending)
    {
        return;
    }
    turret_exit.pending = 0;
    gs = gun_game_server();
    if (!gs)
    {
        return;
    }
    __try
    {
        p = *(void ***)(gs + GS_RVA_PLAYER_LIST);
        end = *(void ***)(gs + GS_RVA_PLAYER_LIST + 4);
        for (; p && p < end; ++p)
        {
            unsigned char *player = (unsigned char *)*p;
            unsigned char *proxy;
            unsigned int seat;
            int state;
            if (!player || !*(void **)(player + GS_PLAYER_CLIENT))
            {
                continue;
            }
            seat = ((fn_player_seat)(gs + GS_RVA_PLAYER_SEAT))(player, NULL);
            if (seat > 31 || !(pending & (1 << seat)))
            {
                continue;
            }
            proxy = turret_of(gs, player, &state);
            if (!proxy)
            {
                log_line("turret: exit asked for seat %u, who is not on a turret", seat);
                continue;
            }
            log_line("turret: exit asked for seat %u, turret %p in state %d", seat, (void *)proxy, state);
            ((int(__fastcall *)(void *, void *))(gs + GS_RVA_PROXY_DEACTIVATE))(proxy, NULL);
            turret_of(gs, player, &state);
            log_line("turret: seat %u after the exit: operating %p (turret state %d)", seat,
                     *(void **)(player + CPLAYER_PROXY), state);
        }
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        log_line("turret: the exit faulted (%08lx)", GetExceptionCode());
    }
}

// ---- Scenario checkpoint restarts: what the 2026-11-28 scan of the three
// scenario levels found a restarted round leaves wrong. ----
//
// 1. The round's area. CServerMissionMgr's round start (sub_101E1D20) zeroes
//    the area the level set with "msg system (RoundAreaPve N)", so a team
//    that wiped deep in a round of Act01Ms02 (the subway) came back at the
//    round's first start points. The lobby now says a restart is coming
//    (KOTH_CMD_RESTART_COMING) and the reset keeps the area for that begin.
// 2. Delayed commands. A level's "delay N (cmd)" waits in CCommandMgr's
//    pending list and nothing clears it, so Act01Ms02's bomb (round 3) and
//    boss (round 4) time limits ran on through a restart and failed the
//    mission seconds after the team was back (room 15, 15:49:54; room 20,
//    16:24:46). A restart puts those timers back to their full time.
// 3. Runaway02 (the train) has a fire wall of its own in rounds 2, 4 and 6
//    (segments 01-03) which, like Fire Storm's, nothing put back.
#define SCN_RVA_MISSION_MGR 0x650444u // CServerMissionMgr *
#define SCN_RVA_AREA_RESET 0x1E1D59u  // mov byte ptr [esi+0E6h], 0 (modes 4 and 7), in sub_101E1D20
#define SCN_MISSION_AREA 230u         // byte: the round's area
#define SCN_HOST_ROUND 832u           // word in the host data: the round being played
#define SCN_RVA_SP_ROUND 0xED4B0u     // int __thiscall GameStartPoint: PveRound
#define SCN_RVA_SP_AREA 0xED4F0u      // int __thiscall GameStartPoint: PveRoundArea
#define SCN_RVA_AI_LIST 0x659FDCu     // CAI ** begin, end at +4 (what BroadcastAllBadAI walks)
// CCommandMgr: std::vector<CPendingCmd *> at +72 (begin +76, end +80).
// CPendingCmd (132 bytes): float seconds left at +4, the command as a
// std::string at +76 (28 bytes: buffer or pointer at +4, length +20,
// capacity +24), its id string at +104 (sub_10094100, sub_10090310).
#define SCN_PENDING_BEGIN 76u
#define SCN_PENDING_DELAY 4u
#define SCN_PENDING_TEXT 76u
#define ACT01_MAP_FIRST 704u
#define ACT01_MAP_LAST 706u
#define RUNAWAY2_MAP_FIRST 729u
#define RUNAWAY2_MAP_LAST 731u

static struct
{
    int armed;
    DWORD at;
    DWORD round;
    unsigned char area;
} restart_keep;

static DWORD scn_host_round(void)
{
    typedef unsigned char *(__cdecl * fn_host)(void);
    fn_host host_data = g_orig ? (fn_host)GetProcAddress(g_orig, "GetServerHostData") : NULL;
    unsigned char *host = host_data ? host_data() : NULL;
    return host ? *(WORD *)(host + SCN_HOST_ROUND) : 0;
}

// How many start points the level has for this round and area.
static int scn_start_points(unsigned char *gs, DWORD round, DWORD area)
{
    typedef int(__fastcall * fn_prop)(void *self, void *edx);
    void **p = *(void ***)(gs + GS_RVA_START_POINTS);
    void **end = *(void ***)(gs + GS_RVA_START_POINTS + 4);
    int n = 0;
    for (; p && p < end; ++p)
    {
        if (*p && (DWORD)((fn_prop)(gs + SCN_RVA_SP_ROUND))(*p, NULL) == round &&
            (DWORD)((fn_prop)(gs + SCN_RVA_SP_AREA))(*p, NULL) == area)
        {
            ++n;
        }
    }
    return n;
}

// Called in place of the round start's "area = 0".
static void __cdecl scn_area_begin(unsigned char *mgr)
{
    __try
    {
        unsigned char *gs = gun_game_server();
        DWORD round = scn_host_round();
        unsigned char area = restart_keep.area;
        int keep = restart_keep.armed && GetTickCount() - restart_keep.at < 60000 && round == restart_keep.round && area != 0;
        if (restart_keep.armed && !keep && area != 0)
        {
            log_line("restart: round %lu begins, not the restart of round %lu (area %u) that was announced", round,
                     restart_keep.round, area);
        }
        restart_keep.armed = 0;
        if (keep && gs && scn_start_points(gs, round, area) > 0)
        {
            mgr[SCN_MISSION_AREA] = area;
            log_line("restart: round %lu begins again, the team comes back in area %u (not at the round's start)", round, area);
            return;
        }
        if (keep)
        {
            log_line("restart: round %lu area %u has no start points, the round's first area is used", round, area);
        }
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        log_line("restart: the area check faulted (%08lx)", GetExceptionCode());
    }
    mgr[SCN_MISSION_AREA] = 0;
}

static void scn_area_install(unsigned char *gs)
{
    static const unsigned char expect[] = {0xC6, 0x86, 0xE6, 0x00, 0x00, 0x00, 0x00}; // mov byte ptr [esi+0E6h], 0
    unsigned char *site = gs + SCN_RVA_AREA_RESET;
    unsigned char *stub, *p;
    DWORD old, v;
    if (memcmp(site, expect, sizeof(expect)) != 0)
    {
        log_line("proxy: restart area keep not installed (unexpected code)");
        return;
    }
    stub = (unsigned char *)VirtualAlloc(NULL, 32, MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE);
    if (!stub)
    {
        return;
    }
    p = stub;
    *p++ = 0x9C;                           // pushfd
    *p++ = 0x60;                           // pushad
    *p++ = 0x56;                           // push esi (the mission manager)
    *p++ = 0xB8;                           // mov eax, scn_area_begin
    v = (DWORD)(UINT_PTR)&scn_area_begin;
    memcpy(p, &v, 4); p += 4;
    *p++ = 0xFF; *p++ = 0xD0;              // call eax
    *p++ = 0x83; *p++ = 0xC4; *p++ = 0x04; // add esp, 4
    *p++ = 0x61;                           // popad
    *p++ = 0x9D;                           // popfd
    *p++ = 0xC3;                           // ret
    if (!VirtualProtect(site, sizeof(expect), PAGE_EXECUTE_READWRITE, &old))
    {
        return;
    }
    v = (DWORD)((UINT_PTR)stub - (UINT_PTR)(site + 5));
    site[0] = 0xE8; // call stub
    memcpy(site + 1, &v, 4);
    site[5] = 0x90;
    site[6] = 0x90;
    VirtualProtect(site, sizeof(expect), old, &old);
    FlushInstructionCache(GetCurrentProcess(), site, sizeof(expect));
    log_line("proxy: restart area keep on (a restarted round keeps the area the team had reached)");
}

// The lobby is about to end the round for a checkpoint restart.
static void scn_restart_coming(DWORD round)
{
    unsigned char *gs = gun_game_server();
    unsigned char *mgr = gs ? *(unsigned char **)(gs + SCN_RVA_MISSION_MGR) : NULL;
    restart_keep.armed = mgr != NULL;
    restart_keep.at = GetTickCount();
    restart_keep.round = round;
    restart_keep.area = mgr ? mgr[SCN_MISSION_AREA] : 0;
    log_line("restart: round %lu is about to restart, the team is in area %u", round, restart_keep.area);
}

// One waiting delayed command: its text, or NULL when the entry does not look right.
static const char *scn_pending_text(unsigned char *cmd)
{
    unsigned char *str;
    DWORD len, cap;
    const char *text;
    if (!cmd || IsBadReadPtr(cmd, 132))
    {
        return NULL;
    }
    str = cmd + SCN_PENDING_TEXT;
    len = *(DWORD *)(str + 20);
    cap = *(DWORD *)(str + 24);
    text = cap >= 16 ? *(const char **)(str + 4) : (const char *)(str + 4);
    if (!text || !len || len > 6000 || cap < len || IsBadReadPtr(text, len + 1))
    {
        return NULL;
    }
    return text;
}

// Walk the waiting delayed commands. needle NULL: log them (at most show).
// Otherwise every command holding needle gets seconds to wait again; returns
// how many did.
static int scn_pending(unsigned char *mgr, const char *needle, float seconds, int show)
{
    unsigned char **p, **end;
    int n = 0, total = 0;
    __try
    {
        p = *(unsigned char ***)(mgr + SCN_PENDING_BEGIN);
        end = *(unsigned char ***)(mgr + SCN_PENDING_BEGIN + 4);
        if (!p || end < p || end - p > 4096 || IsBadReadPtr(p, (UINT_PTR)((unsigned char *)end - (unsigned char *)p)))
        {
            if (!needle)
            {
                // Say so: a silent return here looked the same as an empty list in
                // the first live restarts (2026-11-28, subway round 1).
                log_line("pending: the delayed command list could not be read (begin %p, end %p)", (void *)p, (void *)end);
            }
            return 0;
        }
        if (!needle)
        {
            log_line("pending: %d delayed command(s) in the list", (int)(end - p));
        }
        for (; p < end; ++p)
        {
            const char *text = scn_pending_text(*p);
            float *left;
            if (!text)
            {
                continue;
            }
            ++total;
            left = (float *)(*p + SCN_PENDING_DELAY);
            if (!needle)
            {
                if (n < show)
                {
                    log_line("pending: in %.1f s: %.150s", *left, text);
                }
                ++n;
            }
            else if (contains_nocase(text, needle))
            {
                log_line("restart: \"%.90s\" was due in %.1f s, now in %.1f s", text, *left, seconds);
                *left = seconds;
                ++n;
            }
        }
        if (!needle && total > show)
        {
            log_line("pending: %d more not shown", total - show);
        }
        if (!needle && n == 0 && end != *(unsigned char ***)(mgr + SCN_PENDING_BEGIN))
        {
            log_line("pending: none of the entries had readable command text");
        }
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        log_line("pending: reading the delayed commands faulted (%08lx)", GetExceptionCode());
    }
    return n;
}

// Act01Ms02 (the subway, 704 easy / 705 normal / 706 hard).
//   Round 3: Ep3.BombStart_E/N/H.Co starts the station bomb: 180 / 240 / 270 s
//     on the clock, "delay <that + 0.1> (msg Exp_Tr_01 on)" fails the mission,
//     and 45 s before the end the signal effects change.
//   Round 4: EP5.Dlg03 gives the boss 300 s: "delay 300 (msg ep5.missionfail.TR on)".
// A restart gives a timer that is running its full time again. One that has
// not started, or that the team already stopped, has no waiting command and
// is left alone.
static void act01_restart(unsigned char *gs, void *mgr, void *sender, int round)
{
    char cmd[96];
    DWORD map = host_map_index();
    float limit = 0.0f;
    scn_pending((unsigned char *)mgr, NULL, 0.0f, 12);
    if (round == 3)
    {
        limit = map == 704 ? 180.0f : map == 705 ? 240.0f : 270.0f;
        if (!scn_pending((unsigned char *)mgr, "Exp_Tr_01 on", limit + 0.1f, 0))
        {
            return;
        }
        scn_pending((unsigned char *)mgr, "BombSignal", limit - 45.0f, 0);
        scn_pending((unsigned char *)mgr, "BombCount", limit - 45.0f, 0);
    }
    else if (round == 4)
    {
        limit = 300.0f;
        if (!scn_pending((unsigned char *)mgr, "missionfail.TR on", limit, 0))
        {
            return;
        }
    }
    else
    {
        return;
    }
    wsprintfA(cmd, "msg system (BombTimerStart %d);", (int)limit);
    ((fn_run_command)(gs + GS_RVA_RUN_COMMAND))(mgr, NULL, cmd, sender, sender);
    log_line("subway: round %d restarted with its time limit running, back to %d s", round, (int)limit);
}

// Runaway02 (the train, 729-731). Rounds 2, 4 and 6 are the runs along the
// train with a fire wall behind the team: world model FE.WM0N (burn volume
// FE.Burn0N, wall FX.Wall0N, sound Fire.SoundFX0N, marker Nav_Fire0(N-1))
// pushed by keyframer FE.KF0N, started by FE.On.CO0N (lit 31 / 22 / 33 s into
// the round by Round2.Co / Start00.co / Start01.co). Its path keys run no
// commands. Same reset as Fire Storm: everything off, then the starter again.
static void runaway2_restart(unsigned char *gs, void *mgr, void *sender, int round)
{
    char cmd[400];
    int seg = round == 2 ? 1 : round == 4 ? 2 : round == 6 ? 3 : 0;
    int ok;
    if (!seg)
    {
        return;
    }
    wsprintfA(cmd,
              "msg FE.On.CO%02d off;msg FE.Burn%02d off;msg FX.Wall%02d off;msg Fire.SoundFX%02d off;msg Nav_Fire%02d off;"
              "msg FE.KF%02d off;",
              seg, seg, seg, seg, seg - 1, seg);
    ok = ((fn_run_command)(gs + GS_RVA_RUN_COMMAND))(mgr, NULL, cmd, sender, sender);
    log_line("train: round %d fire segment %02d put back (%s)", round, seg, ok ? "ok" : "command refused");
    wsprintfA(cmd, "msg system (bombtimerstart 25);delay 25 (msg system (bombtimerstart 0));delay 25 (msg FE.On.CO%02d on);", seg);
    ok = ((fn_run_command)(gs + GS_RVA_RUN_COMMAND))(mgr, NULL, cmd, sender, sender);
    log_line("train: round %d fire relights in 25 s (%s)", round, ok ? "ok" : "command refused");
}

// What a restarted round needs besides the fade-in, by level.
static void scn_restart(unsigned char *gs, void *mgr, void *sender, int round)
{
    DWORD map = host_map_index();
    if (map >= ACT01_MAP_FIRST && map <= ACT01_MAP_LAST)
    {
        act01_restart(gs, mgr, sender, round);
    }
    else if (map >= RUNAWAY2_MAP_FIRST && map <= RUNAWAY2_MAP_LAST)
    {
        runaway2_restart(gs, mgr, sender, round);
    }
}

// Test runs. FEAR_TEST_CMD="<seconds>|<command>#<seconds>|<command>...": level
// commands run that long after the level's command manager is up (sent from a
// start point, like the restart commands). FEAR_LOG_PENDING=1: the waiting
// delayed commands every 5 s. Both also log the level's AI (how many, and
// each one's position while there are few).
static struct
{
    int state; // 0 not read, 1 running, 2 off
    DWORD t0, pending_at;
    char text[2048];
    char *at[16];
    DWORD due[16];
    int n, log_pending;
} scn_test;

static void scn_test_tick(void)
{
    unsigned char *gs;
    void *mgr, *sender = NULL;
    void **sp;
    int i;
    if (scn_test.state == 2)
    {
        return;
    }
    if (!scn_test.state)
    {
        char flag[4];
        char *p;
        scn_test.log_pending = GetEnvironmentVariableA("FEAR_LOG_PENDING", flag, sizeof(flag)) && flag[0] == '1';
        if (!GetEnvironmentVariableA("FEAR_TEST_CMD", scn_test.text, sizeof(scn_test.text)))
        {
            scn_test.text[0] = 0;
        }
        for (p = scn_test.text; *p && scn_test.n < 16;)
        {
            char *bar = strchr(p, '|');
            char *next = strchr(p, '#');
            if (!bar || (next && bar > next))
            {
                break;
            }
            *bar = 0;
            if (next)
            {
                *next = 0;
            }
            scn_test.due[scn_test.n] = (DWORD)atoi(p) * 1000;
            scn_test.at[scn_test.n++] = bar + 1;
            if (!next)
            {
                break;
            }
            p = next + 1;
        }
        scn_test.state = scn_test.n || scn_test.log_pending ? 1 : 2;
        if (scn_test.state == 2)
        {
            return;
        }
        log_line("test: %d command(s) to run, pending log %s", scn_test.n, scn_test.log_pending ? "on" : "off");
    }
    gs = gun_game_server();
    mgr = gs ? *(void **)(gs + GS_RVA_COMMAND_MGR) : NULL;
    sp = gs ? *(void ***)(gs + GS_RVA_START_POINTS) : NULL;
    if (sp && sp < *(void ***)(gs + GS_RVA_START_POINTS + 4) && *sp)
    {
        sender = *(void **)((unsigned char *)*sp + 4);
    }
    if (!mgr || !sender)
    {
        return;
    }
    if (!scn_test.t0)
    {
        scn_test.t0 = GetTickCount();
        scn_test.pending_at = scn_test.t0;
    }
    __try
    {
        for (i = 0; i < scn_test.n; ++i)
        {
            if (scn_test.at[i] && GetTickCount() - scn_test.t0 >= scn_test.due[i] && scn_test.at[i][0] == '!')
            {
                // "!area N": put the round's area to N, as the level's RoundAreaPve would with players in.
                unsigned char *mission = *(unsigned char **)(gs + SCN_RVA_MISSION_MGR);
                if (mission && strncmp(scn_test.at[i], "!area ", 6) == 0)
                {
                    mission[SCN_MISSION_AREA] = (unsigned char)atoi(scn_test.at[i] + 6);
                    log_line("test: +%lu s: area set to %u; start points for round 1 in that area: %d, in area 0: %d",
                             scn_test.due[i] / 1000, mission[SCN_MISSION_AREA],
                             scn_start_points(gs, 1, mission[SCN_MISSION_AREA]), scn_start_points(gs, 1, 0));
                }
                scn_test.at[i] = NULL;
            }
            if (scn_test.at[i] && GetTickCount() - scn_test.t0 >= scn_test.due[i])
            {
                int ok = ((fn_run_command)(gs + GS_RVA_RUN_COMMAND))(mgr, NULL, scn_test.at[i], sender, sender);
                log_line("test: +%lu s: %s (%s)", scn_test.due[i] / 1000, scn_test.at[i], ok ? "ok" : "refused");
                scn_test.at[i] = NULL;
            }
        }
        if (GetTickCount() - scn_test.pending_at >= 5000)
        {
            unsigned char **ai = *(unsigned char ***)(gs + SCN_RVA_AI_LIST);
            unsigned char **ai_end = *(unsigned char ***)(gs + SCN_RVA_AI_LIST + 4);
            int count = ai && ai_end >= ai ? (int)(ai_end - ai) : 0;
            scn_test.pending_at = GetTickCount();
            if (scn_test.log_pending)
            {
                scn_pending((unsigned char *)mgr, NULL, 0.0f, 10);
            }
            log_line("test: +%lu s: %d AI in the level; command manager: %d and %d queued, %d pooled, %d waiting; area %u",
                     (GetTickCount() - scn_test.t0) / 1000, count,
                     (int)((*(unsigned char **)((unsigned char *)mgr + 24) - *(unsigned char **)((unsigned char *)mgr + 20)) / 4),
                     (int)((*(unsigned char **)((unsigned char *)mgr + 40) - *(unsigned char **)((unsigned char *)mgr + 36)) / 4),
                     (int)((*(unsigned char **)((unsigned char *)mgr + 64) - *(unsigned char **)((unsigned char *)mgr + 60)) / 4),
                     (int)((*(unsigned char **)((unsigned char *)mgr + 80) - *(unsigned char **)((unsigned char *)mgr + 76)) / 4),
                     *(unsigned char **)(gs + SCN_RVA_MISSION_MGR) ? (*(unsigned char **)(gs + SCN_RVA_MISSION_MGR))[SCN_MISSION_AREA] : 255);
            for (i = 0; i < count && i < 6; ++i)
            {
                float pos[3] = {0.0f, 0.0f, 0.0f};
                unsigned char *one = ai[i];
                if (one && *(void **)(one + 4))
                {
                    koth_vcall2(*(void **)(gs + GS_RVA_LTSERVER), LTSERVER_GET_POS, *(void **)(one + 4), pos);
                    log_line("test:   AI %p at %.0f %.0f %.0f, alignment %u", one, pos[0], pos[1], pos[2], one[920]);
                }
            }
        }
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        log_line("test: faulted (%08lx), test commands off", GetExceptionCode());
        scn_test.state = 2;
    }
}

// Act01Ms02 round 2: the two bomb-site soldiers (AISpawner BombSiteCAI.SP01 /
// SP02, spawned by Trig.respawn.02, named BombSiteCAI01 / 02). Their template
// starts them in a scripted loop ("animate M2_ATC_SC7_Idle_Loop1 loop force");
// 9 s later the spawner's delayed commands stand them up ("animate
// Gren_CrSt_A Force") and switch their senses on. The owner's clip of
// 2026-11-28 shows one standing in the bind pose, doing nothing and taking a
// magazine without dying (both died 67 s and 72 s into the round in the two
// logged matches). Cause not known: this only records what the server has,
// every 3 s while one is alive: where it is, whether it moved, and whether
// its two delayed commands are still waiting.
#define LTSERVER_GET_OBJECT_NAME 528u // (HOBJECT, char *, int)
static void planter_watch_tick(void)
{
    static DWORD checked_at;
    static float last[2][3];
    static int seen[2];
    unsigned char *gs;
    unsigned char **ai, **end;
    void *mgr;
    DWORD map;
    int found[2] = {0, 0};
    int i;
    if (GetTickCount() - checked_at < 3000)
    {
        return;
    }
    checked_at = GetTickCount();
    gs = gun_game_server();
    if (!gs)
    {
        return;
    }
    map = host_map_index();
    if (map < ACT01_MAP_FIRST || map > ACT01_MAP_LAST || scn_host_round() != 2)
    {
        seen[0] = seen[1] = 0;
        return;
    }
    __try
    {
        mgr = *(void **)(gs + GS_RVA_COMMAND_MGR);
        ai = *(unsigned char ***)(gs + SCN_RVA_AI_LIST);
        end = *(unsigned char ***)(gs + SCN_RVA_AI_LIST + 4);
        for (; ai && ai < end; ++ai)
        {
            char name[40];
            float pos[3] = {0.0f, 0.0f, 0.0f};
            void *object = *ai ? *(void **)(*ai + 4) : NULL;
            typedef int(__fastcall * fn_name)(void *self, void *edx, void *object, char *name, int size);
            void *lt = *(void **)(gs + GS_RVA_LTSERVER);
            if (!object)
            {
                continue;
            }
            name[0] = 0;
            ((fn_name)(*(void ***)lt)[LTSERVER_GET_OBJECT_NAME / 4])(lt, NULL, object, name, 32);
            if (_strnicmp(name, "BombSiteCAI0", 12) != 0 || (name[12] != '1' && name[12] != '2'))
            {
                continue;
            }
            i = name[12] - '1';
            found[i] = 1;
            koth_vcall2(lt, LTSERVER_GET_POS, object, pos);
            if (!seen[i])
            {
                log_line("bomb site: %s is in the level at %.0f %.0f %.0f, alignment %u", name, pos[0], pos[1], pos[2], (*ai)[920]);
                if (mgr)
                {
                    scn_pending((unsigned char *)mgr, NULL, 0.0f, 8);
                }
            }
            else
            {
                float dx = pos[0] - last[i][0], dy = pos[1] - last[i][1], dz = pos[2] - last[i][2];
                log_line("bomb site: %s at %.0f %.0f %.0f, moved %.0f in 3 s", name, pos[0], pos[1], pos[2],
                         (float)sqrt(dx * dx + dy * dy + dz * dz));
            }
            seen[i] = 1;
            memcpy(last[i], pos, sizeof(pos));
        }
        for (i = 0; i < 2; ++i)
        {
            if (seen[i] && !found[i])
            {
                seen[i] = 0;
                log_line("bomb site: BombSiteCAI0%d is gone", i + 1);
            }
        }
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        log_line("bomb site: the watch faulted (%08lx)", GetExceptionCode());
    }
}

static void restart_fade_tick(void)
{
    unsigned char *gs;
    void **p, **end;
    if (!restart_fade.left || (int)(GetTickCount() - restart_fade.next_at) < 0)
    {
        return;
    }
    --restart_fade.left;
    restart_fade.next_at = GetTickCount() + 3000;
    gs = gun_game_server();
    if (!gs)
    {
        restart_fade.left = 0;
        return;
    }
    __try
    {
        void *sender = NULL;
        p = *(void ***)(gs + GS_RVA_PLAYER_LIST);
        end = *(void ***)(gs + GS_RVA_PLAYER_LIST + 4);
        for (; p && p < end && !sender; ++p)
        {
            unsigned char *player = (unsigned char *)*p;
            sender = player && *(void **)(player + GS_PLAYER_CLIENT) ? *(void **)(player + 4) : NULL;
        }
        if (!sender)
        {
            // Nobody in the match (a test run): any object of the level does
            // as the sender, so the command still runs.
            void **sp = *(void ***)(gs + GS_RVA_START_POINTS);
            if (sp && sp < *(void ***)(gs + GS_RVA_START_POINTS + 4) && *sp)
            {
                sender = *(void **)((unsigned char *)*sp + 4);
            }
            log_line("restart: no player in the match, sending the fade-in %s", sender ? "from a start point" : "NOT AT ALL (no object)");
        }
        if (sender)
        {
            // Any object will do as the sender; the command names its targets.
            void *mgr = *(void **)(gs + GS_RVA_COMMAND_MGR);
            if (!mgr)
            {
                log_line("restart: no command manager, no fade-in");
                restart_fade.left = 0;
            }
            else
            {
                if (restart_fade.runaway_round)
                {
                    char test[4];
                    int round = restart_fade.runaway_round;
                    restart_fade.runaway_round = 0;
                    if (GetEnvironmentVariableA("FEAR_RUNAWAY_RESET_ALL", test, sizeof(test)) && test[0] == '1')
                    {
                        // test runs: every round's commands, to check them all against the level
                        for (round = 1; round <= 5; ++round)
                        {
                            runaway_reset(gs, mgr, sender, round);
                        }
                    }
                    else
                    {
                        runaway_reset(gs, mgr, sender, round);
                    }
                }
                if (restart_fade.scenario_round)
                {
                    int round = restart_fade.scenario_round;
                    restart_fade.scenario_round = 0;
                    scn_restart(gs, mgr, sender, round);
                }
                ((fn_run_command)(gs + GS_RVA_RUN_COMMAND))(mgr, NULL, "msg player (fadein 1.0);msg player (showhud 1)", sender, sender);
                log_line("restart: fade-in sent to the players (%d more to go)", restart_fade.left);
            }
        }
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        restart_fade.left = 0;
        log_line("restart: the fade-in command faulted (%08lx)", GetExceptionCode());
    }
}

static void __cdecl koth_occupy(int a, int b, int c)
{
    if ((a & 0xFF) != KOTH_MAGIC)
    {
        if (cb_occupy)
        {
            cb_occupy(a, b, c);
        }
        return;
    }
    if ((b & 0xFF) == KOTH_CMD_TURRET_EXIT)
    {
        if ((c & 0xFF) <= 31)
        {
            turret_exit.pending |= 1 << (c & 0xFF);
        }
        return;
    }
    if ((b & 0xFF) == KOTH_CMD_RESTART_COMING)
    {
        scn_restart_coming(c & 0xFF);
        return;
    }
    if ((b & 0xFF) == KOTH_CMD_RESTART_FADE)
    {
        restart_fade.left = 2;
        restart_fade.next_at = GetTickCount() + 1500;
        restart_fade.runaway_round = runaway_map() ? (c & 0xFF) : 0;
        restart_fade.scenario_round = runaway_map() ? 0 : (c & 0xFF);
        log_line("restart: round %d restarted after a wipe, fade-in in 1.5 s%s", c & 0xFF,
                 restart_fade.runaway_round ? ", Fire Storm fire reset first" : "");
        return;
    }
    if (koth.off)
    {
        return;
    }
    if (!koth.on)
    {
        koth.on = 1;
        koth.radius = koth_env("FEAR_KOTH_RADIUS", 400.0f, 40.0f, 2000.0f);
        koth.height = koth_env("FEAR_KOTH_HEIGHT", 170.0f, 20.0f, 2000.0f);
        koth.floor = koth_env("FEAR_KOTH_FLOOR", 88.0f, 0.0f, 500.0f);
        if (!GetEnvironmentVariableA("FEAR_KOTH_EFFECT", koth.effect, sizeof(koth.effect)))
        {
            lstrcpyA(koth.effect, "CYMap_TeamArea_8x8");
        }
        if (!GetEnvironmentVariableA("FEAR_KOTH_ICON", koth.icon, sizeof(koth.icon)))
        {
            lstrcpyA(koth.icon, "CP1_Neutral");
        }
        koth.rng = GetTickCount() ^ 0x9E3779B9u;
        log_line("koth: on (radius %.0f, height %.0f, effect %s, icon %s)", koth.radius, koth.height, koth.effect,
                 koth.icon);
    }
    switch (b & 0xFF)
    {
    case KOTH_CMD_PLACE:
        koth.want = c & 0xFF ? c & 0xFF : 1;
        koth.asked_at = GetTickCount();
        break;
    case KOTH_CMD_STOP:
        koth.want = 0;
        break;
    case KOTH_CMD_LEAN:
        koth.lean = (float)((c & 0xFF) - 100) / 100.0f;
        if (koth.lean > 0.3f || koth.lean < -0.3f)
        {
            koth.lean = koth.lean > 0.0f ? 0.3f : -0.3f;
        }
        break;
    }
}

__declspec(dllexport) void __cdecl Set_On_HOST_GAME_OCCUPY_Callback(void *cb)
{
    cb_occupy = (fn_occupy)cb;
    if (orig_set_occupy)
    {
        orig_set_occupy(cb && GetModuleHandleA("EngineServer.dll") ? (void *)koth_occupy : cb);
    }
}

// ------------------------------------------------------------- Soul King
// The game's "Ghost" mode (MapMode 6). Players start as specters, take over
// AI soldiers (GameServer swaps a soldier hit by the specter's "take" shot
// for the CharacterProxy its AI type names, and puts the player in it) and
// collect the skulls that dead soldiers and players drop. The mode's own
// level never shipped and no other level has its soldiers, so in a mode 6
// match the proxy keeps a number of them alive. A soldier is a CAI object
// created the way a Spawner creates one from a level template, with its
// properties coming from Game\soulking.gamedb (server/scripts/soul-king/
// build-ai-db.py: one record per soldier kind). Where they appear comes from
// Game\soulking.txt, lines "<level> x y z": spots on the level's AI
// navigation mesh. A level with no lines there uses its start points, where
// the soldiers can only stand and shoot.
// Nothing here runs in any other mode.
#define GS_RVA_MISSION_MGR 0x650444u // CServerMissionMgr *
#define GS_MISSION_MODE 229u         // its mode byte
#define GS_MODE_GHOST 6
#define GS_RVA_OCS_INIT 0x37A30u // ObjectCreateStruct::ObjectCreateStruct, __thiscall
#define OCS_BYTES 3400u          // the structure is 3336 bytes
#define OCS_POS 12u
#define OCS_ROT 28u
#define OCS_NAME 3252u  // char[32]
#define OCS_PROPS 3320u // the record the new object reads its properties from
// Old-style function pointer members of ILTServer (after the vtable pointer).
#define LTSERVER_MEMBER_GET_CLASS 156u     // HCLASS (__cdecl *)(const char *)
#define LTSERVER_MEMBER_CREATE_OBJECT 168u // BaseClass *(__cdecl *)(HCLASS, ObjectCreateStruct *)
#define LTDB_OPEN 8u                       // HDATABASE (const char *name, ILTInStream *)
#define LTDB_RECORD_BY_INDEX 76u           // HRECORD (HCATEGORY, index)
#define GS_CHARACTER_DEAD 84u              // CCharacter: bit 0 of its damage flags
#define SK_MAX_AI 24
#define SK_MAX_SPOTS 160
#define SK_MAX_WALKED 96
#define SK_MAX_BAD 32
// Soldiers appear at least this far from every player (cm): at 7 m they
// popped up in plain view.
#define SK_SPAWN_CLEAR 1500.0f
#define SK_SPAWN_RING 4000.0f
// Spawns keep this far from every soldier and from the last few spawn spots (cm): two soldiers
// appeared one on top of the other (2026-11-28).
#define SK_SPAWN_APART 400.0f
#define SK_RECENT 4
// A soldier that stood still (under 60 cm) for this many reports in a row
// (20 s each) with no player within SK_STILL_ALONE is taken away; a new one
// comes elsewhere. Snipers are left: they hold a spot by design.
#define SK_STILL_REPORTS 3
#define SK_STILL_ALONE 2500.0f
#define SK_KINDS 6

const char *engine_adapter_world(void);

typedef void *(__cdecl *fn_get_class)(const char *name);
typedef unsigned char *(__cdecl *fn_create_object)(void *cls, void *ocs);

static const struct
{
    const char *category;
    int weight;
} sk_kind[SK_KINDS] = {
    {"SoulKing/Regular", 4}, {"SoulKing/Elite", 2},  {"SoulKing/Kidnapper", 2},
    {"SoulKing/Sniper", 1},  {"SoulKing/Flame", 1},  {"SoulKing/Missile", 1},
};

static struct
{
    int ready;  // the database and the spots are loaded
    int off;    // a fault or a missing file: nothing more this match
    int test;   // FEAR_SOULKING_TEST: soldiers with nobody in the match, positions logged
    int want;   // soldiers to keep alive when FEAR_SOULKING_AI fixes it (want_fixed)
    int want_fixed;
    void *record[SK_KINDS + 1]; // the last: FEAR_SOULKING_TEST's own record, if any
    int test_made;
    float spot[SK_MAX_SPOTS][3];
    int spots, spots_from_file;
    struct
    {
        unsigned char *object; // BaseClass *
        void *handle;
        int kind;
        float seen[3]; // where it was at the last report
        unsigned int serial; // its name is SoulKingAI<serial>
        int wake;            // "senses 1" messages still to send
        DWORD hunt_at;       // when it was last told to go for a player
        unsigned int hunts;
        // Animation movement handed to its AI since the last report
        // (sk_menc_hook): calls, calls with any movement, total cm.
        unsigned int menc_calls, menc_moving;
        float menc_cm;
        float born[3]; // the spot it appeared at
        int still;     // reports in a row it stood still with nobody near (sk_unstick)
    } ai[SK_MAX_AI];
    // Spots where a soldier stood still all along: no way from there to the
    // players on the navigation mesh (Kill House's ground floor). Not used again.
    float bad[SK_MAX_BAD][3];
    unsigned int bad_n;
    int los_tested;
    float recent[SK_RECENT][3]; // the last spawn spots
    DWORD recent_at[SK_RECENT];
    unsigned int recent_n;
    // Where players have been: soldiers may appear there too, so that a level
    // whose navigation mesh is out of the players' way (or that has none)
    // still has soldiers where the match is played.
    float walked[SK_MAX_WALKED][3];
    unsigned int walked_n;
    void *vtable; // of a CAI
    unsigned char *file;
    DWORD file_size, file_at;
    DWORD seen_at, ticked_at, spawned_at, reported_at;
    unsigned int rng, serial, created;
} sk;

// ILTModel::GetMovementEncodingTransform (slot 73, +292; thiscall(hObj,
// LTRigidTransform *)): the movement a model's animation gathered since its
// last reset. The AI reads it, then resets it (+296), every frame (GameServer
// sub_103634D0), so a check from the report always sees nothing; this hook
// counts what each soldier's AI was given instead.
typedef int(__fastcall *fn_menc)(void *self, void *edx, void *hobj, float *out);
static fn_menc g_orig_menc;

static int __fastcall sk_menc_hook(void *self, void *edx, void *hobj, float *out)
{
    int r = g_orig_menc(self, edx, hobj, out);
    int i;
    if (out)
    {
        for (i = 0; i < SK_MAX_AI; ++i)
        {
            if (sk.ai[i].object && sk.ai[i].handle == hobj)
            {
                float cm = (float)sqrt(out[0] * out[0] + out[1] * out[1] + out[2] * out[2]);
                ++sk.ai[i].menc_calls;
                if (cm > 0.001f)
                {
                    ++sk.ai[i].menc_moving;
                }
                sk.ai[i].menc_cm += cm;
                break;
            }
        }
    }
    return r;
}

static void sk_menc_hook_install(unsigned char *gs)
{
    static int done;
    void **model, **slot;
    DWORD old;
    if (done || !gs)
    {
        return;
    }
    model = *(void ***)(gs + 0x6526BCu);
    if (!model || !*model)
    {
        return; // not handed to GameServer yet
    }
    done = 1;
    slot = (void **)*model + 292 / 4;
    if (*slot == (void *)sk_menc_hook)
    {
        return;
    }
    if (!VirtualProtect(slot, sizeof(void *), PAGE_READWRITE, &old))
    {
        log_line("soul king: animation movement hook not installed (%lu)", GetLastError());
        return;
    }
    g_orig_menc = (fn_menc)*slot;
    *slot = (void *)sk_menc_hook;
    VirtualProtect(slot, sizeof(void *), old, &old);
    log_line("soul king: animation movement hook on");
}

// Animation data on the dedicated server. A model's animation keyframes are
// resources loaded on demand: asking a resource for its data loads it only
// when the resource manager's auto-prefetch flag is on (EngineServer
// sub_10052149: CResourceMgr +0x4CD; set only by ILTResourceMgr's
// sub_100264E3, and 0 from the constructor sub_1005689C). The game client
// turns it on, and in a listen server client and server share one engine, so
// soldiers there get their animation data; LokiServer has no client, every
// soldier animation stayed "not loaded" (ILTModel::IsAnimDataLoaded = 0x49),
// run animations gave no movement, and soldiers ran in place (2026-11-27:
// 600 movement queries per 20 s per running soldier, all 0 cm). Here the flag
// is turned on, and each new soldier model asks every one of its animations
// for its data once, which queues the load.
#define ES_RVA_RESOURCE_MGR 0x1B5F00u      // CResourceMgr singleton (sub_10058453)
#define ES_RVA_RESOURCE_MGR_READY 0x1B63D0u // its construct-once guard (bit 0)
#define ES_RES_AUTOPREFETCH 0x4CDu
#define ES_RVA_HANDLE_OBJECT 0x1827Bu       // thiscall(hObj) -> object
#define ES_RVA_ARRAY_COUNT 0x14B7u          // thiscall(array) -> count
#define ES_RVA_ARRAY_AT 0x14CAu             // thiscall(array, index) -> entry
#define ES_RVA_RESOURCE_DATA 0x523EBu       // thiscall(resource) -> data (auto-prefetches)

static void *g_anim_models[32];
static int g_anim_models_n;

static void es_anim_prefetch(void *hobj)
{
    unsigned char *es = (unsigned char *)GetModuleHandleA("EngineServer.dll");
    unsigned char *mgr, *object, *model;
    unsigned int n, i, asked = 0, had = 0;
    int k;
    if (!es || !hobj)
    {
        return;
    }
    __try
    {
        if (!(*(unsigned int *)(es + ES_RVA_RESOURCE_MGR_READY) & 1))
        {
            return;
        }
        mgr = es + ES_RVA_RESOURCE_MGR;
        if (!mgr[ES_RES_AUTOPREFETCH])
        {
            mgr[ES_RES_AUTOPREFETCH] = 1;
            log_line("soul king: resource auto-prefetch turned on (animation data loads on use)");
        }
        object = ((unsigned char *(__fastcall *)(void *, void *))(es + ES_RVA_HANDLE_OBJECT))(hobj, NULL);
        model = object ? *(unsigned char **)(object + 0xF4) : NULL;
        if (!model)
        {
            return;
        }
        for (k = 0; k < g_anim_models_n; ++k)
        {
            if (g_anim_models[k] == model)
            {
                return; // this model's animations were asked for already
            }
        }
        if (g_anim_models_n < (int)(sizeof(g_anim_models) / sizeof(g_anim_models[0])))
        {
            g_anim_models[g_anim_models_n++] = model;
        }
        n = ((unsigned int(__fastcall *)(void *, void *))(es + ES_RVA_ARRAY_COUNT))(model + 0x5C, NULL);
        for (i = 0; i < n && i < 4096; ++i)
        {
            void **entry = ((void **(__fastcall *)(void *, void *, unsigned int))(es + ES_RVA_ARRAY_AT))(model + 0x5C, NULL, i);
            unsigned char *anim = entry ? (unsigned char *)*entry : NULL;
            unsigned char *data = anim ? *(unsigned char **)(anim + 0xC) : NULL;
            unsigned char *res = data ? *(unsigned char **)(data + 0x58) : NULL;
            if (!res)
            {
                continue;
            }
            if (*(void **)(res + 0x18))
            {
                ++had;
                continue;
            }
            ((void *(__fastcall *)(void *, void *))(es + ES_RVA_RESOURCE_DATA))(res, NULL);
            ++asked;
        }
        log_line("soul king: model %p: %u animation(s), %u loaded already, %u asked for", (void *)model, n, had, asked);
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        log_line("soul king: animation prefetch faulted (%08lx)", GetExceptionCode());
    }
}

// ILTInStream for the database loader, which only calls Read (slot 1).
static int __fastcall sk_stream_read(void *self, void *edx, void *buffer, unsigned int size)
{
    (void)self;
    (void)edx;
    if (size > sk.file_size - sk.file_at)
    {
        return 1;
    }
    memcpy(buffer, sk.file + sk.file_at, size);
    sk.file_at += size;
    return 0;
}

static int __fastcall sk_stream_other(void *self, void *edx)
{
    (void)self;
    (void)edx;
    return 0;
}

// A file beside this DLL, whole, NUL-terminated. NULL when there is none.
static unsigned char *sk_read_file(const char *name, DWORD *size)
{
    char path[MAX_PATH];
    HMODULE self = NULL;
    HANDLE f;
    unsigned char *data = NULL;
    DWORD n, got = 0;
    char *slash;
    if (!GetModuleHandleExA(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS | GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT,
                            (LPCSTR)sk_read_file, &self) ||
        !GetModuleFileNameA(self, path, MAX_PATH - 40))
    {
        return NULL;
    }
    slash = strrchr(path, '\\');
    lstrcpyA(slash ? slash + 1 : path, name);
    f = CreateFileA(path, GENERIC_READ, FILE_SHARE_READ, NULL, OPEN_EXISTING, 0, NULL);
    if (f == INVALID_HANDLE_VALUE)
    {
        return NULL;
    }
    n = GetFileSize(f, NULL);
    if (n != INVALID_FILE_SIZE && n < 4u * 1024 * 1024)
    {
        data = (unsigned char *)HeapAlloc(GetProcessHeap(), 0, n + 1);
        if (data && (!ReadFile(f, data, n, &got, NULL) || got != n))
        {
            HeapFree(GetProcessHeap(), 0, data);
            data = NULL;
        }
    }
    CloseHandle(f);
    if (data)
    {
        data[n] = 0;
        *size = n;
    }
    return data;
}

static unsigned int sk_random(void)
{
    sk.rng = sk.rng * 1664525u + 1013904223u;
    return sk.rng >> 8;
}

// The soldier records, and the spots of this level. 1 when soldiers can be made.
static int sk_load(unsigned char *gs)
{
    static void *stream_vt[16];
    static void **stream = stream_vt;
    void *db = *(void **)(gs + GS_RVA_LTDATABASE);
    void *database;
    const char *world = engine_adapter_world();
    unsigned char *text;
    DWORD text_size = 0;
    char buf[16];
    int i;
    sk.file = sk_read_file("soulking.gamedb", &sk.file_size);
    if (!db || !sk.file)
    {
        log_line("soul king: no soulking.gamedb beside the proxy, the match has no soldiers");
        return 0;
    }
    for (i = 0; i < 16; ++i)
    {
        stream_vt[i] = (void *)sk_stream_other;
    }
    stream_vt[1] = (void *)sk_stream_read;
    sk.file_at = 0;
    database = koth_vcall2(db, LTDB_OPEN, (void *)"soulking.gamedb", &stream);
    if (!database)
    {
        log_line("soul king: soulking.gamedb did not open, the match has no soldiers");
        return 0;
    }
    for (i = 0; i < SK_KINDS; ++i)
    {
        void *category = ((void *(__fastcall *)(void *, void *, void *, const char *))(*(void ***)db)[LTDB_GET_CATEGORY / 4])(
            db, NULL, database, sk_kind[i].category);
        sk.record[i] = category ? koth_vcall2(db, LTDB_RECORD_BY_INDEX, category, (void *)0) : NULL;
        if (!sk.record[i])
        {
            log_line("soul king: soulking.gamedb has no %s, the match has no soldiers", sk_kind[i].category);
            return 0;
        }
    }
    text = sk_read_file("soulking.txt", &text_size);
    if (text && world[0])
    {
        char *line = (char *)text;
        size_t wlen = strlen(world);
        while (line && *line && sk.spots < SK_MAX_SPOTS)
        {
            char *next = strchr(line, '\n');
            float *at = sk.spot[sk.spots];
            if (!_strnicmp(line, world, wlen) && (line[wlen] == ' ' || line[wlen] == '\t') &&
                sscanf(line + wlen, "%f %f %f", &at[0], &at[1], &at[2]) == 3)
            {
                ++sk.spots;
            }
            line = next ? next + 1 : NULL;
        }
    }
    if (text)
    {
        HeapFree(GetProcessHeap(), 0, text);
    }
    sk.spots_from_file = sk.spots;
    if (!sk.spots)
    {
        void *server = *(void **)(gs + GS_RVA_LTSERVER);
        void **p = *(void ***)(gs + GS_RVA_START_POINTS);
        void **end = *(void ***)(gs + GS_RVA_START_POINTS + 4);
        for (; p && p < end && sk.spots < SK_MAX_SPOTS; ++p)
        {
            void *handle = *p ? *(void **)((unsigned char *)*p + 4) : NULL;
            if (handle)
            {
                koth_vcall2(server, LTSERVER_GET_POS, handle, sk.spot[sk.spots++]);
            }
        }
    }
    sk.want = 8;
    if (GetEnvironmentVariableA("FEAR_SOULKING_AI", buf, sizeof(buf)))
    {
        int v = atoi(buf);
        if (v >= 1 && v <= SK_MAX_AI)
        {
            sk.want_fixed = 1;
            sk.want = v;
        }
    }
    {
        // Test runs: FEAR_SOULKING_TEST makes soldiers with nobody in the
        // match and logs where they are. If its value names a category of
        // soulking.gamedb, the first character made is that one (something
        // the soldiers fight, to see them move).
        char name[64];
        sk.test = GetEnvironmentVariableA("FEAR_SOULKING_TEST", name, sizeof(name)) != 0;
        if (sk.test)
        {
            // With nobody in the match every object is far from all clients
            // and the engine puts it to sleep (GameServer sets the console
            // variable "autodeactivate" to 1 at startup): wake them up so the
            // test shows the soldiers moving. ILTServer slot 320 sets a
            // console variable (name, value).
            void *server = *(void **)(gs + GS_RVA_LTSERVER);
            if (server)
            {
                ((void(__fastcall *)(void *, void *, const char *, float))(*(void ***)server)[320 / 4])(server, NULL,
                                                                                                     "autodeactivate", 0.0f);
                log_line("soul king: test: autodeactivate 0");
            }
        }
        if (sk.test && strchr(name, '/'))
        {
            void *category = ((void *(__fastcall *)(void *, void *, void *, const char *))(*(void ***)db)[LTDB_GET_CATEGORY / 4])(
                db, NULL, database, name);
            sk.record[SK_KINDS] = category ? koth_vcall2(db, LTDB_RECORD_BY_INDEX, category, (void *)0) : NULL;
            log_line("soul king: test record %s %s", name, sk.record[SK_KINDS] ? "found" : "NOT FOUND");
        }
    }
    sk.rng = GetTickCount() ^ 0x51ED270Bu;
    log_line("soul king: level %s, %d spot(s) from %s, keeping %d soldier(s)%s", world[0] ? world : "?", sk.spots,
             sk.spots_from_file ? "soulking.txt" : "the start points", sk.want, sk.test ? " (test: no players needed)" : "");
    return sk.spots > 0;
}

// Still the soldier that was created, and not dead.
static int sk_alive(int i)
{
    int alive = 0;
    __try
    {
        unsigned char *o = sk.ai[i].object;
        alive = o && *(void **)o == sk.vtable && *(void **)(o + 4) == sk.ai[i].handle && !(o[GS_CHARACTER_DEAD] & 1);
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        alive = 0;
    }
    return alive;
}

static unsigned char *sk_create(unsigned char *gs, int kind, const float *pos, float yaw)
{
    unsigned char ocs[OCS_BYTES];
    unsigned char *server = *(unsigned char **)(gs + GS_RVA_LTSERVER);
    fn_get_class get_class = *(fn_get_class *)(server + LTSERVER_MEMBER_GET_CLASS);
    fn_create_object create = *(fn_create_object *)(server + LTSERVER_MEMBER_CREATE_OBJECT);
    void *cls = get_class("CAI");
    float *rot;
    if (!cls)
    {
        return NULL;
    }
    memset(ocs, 0, sizeof(ocs));
    ((fn_virtual0)(gs + GS_RVA_OCS_INIT))(ocs, NULL);
    memcpy(ocs + OCS_POS, pos, 12);
    rot = (float *)(ocs + OCS_ROT);
    rot[0] = 0.0f;
    rot[1] = (float)sin(yaw / 2.0f);
    rot[2] = 0.0f;
    rot[3] = (float)cos(yaw / 2.0f);
    *(void **)(ocs + OCS_PROPS) = sk.record[kind];
    wsprintfA((char *)ocs + OCS_NAME, "SoulKingAI%u", ++sk.serial);
    return create(cls, ocs);
}

// An AI's senses start off: level spawners turn them on with their
// InitialCommand "msg <CAI> (senses 1);" (worlds/mp/pve/act01ms02). Without
// that the soldiers neither see nor hear anyone: they stand still. Sent on
// the soldier's first few ticks (the first may come before it is fully up).
static void sk_wake(unsigned char *gs, int i)
{
    void *mgr = *(void **)(gs + GS_RVA_COMMAND_MGR);
    char command[64];
    if (!mgr)
    {
        return;
    }
    wsprintfA(command, "msg SoulKingAI%u (senses 1)", sk.ai[i].serial);
    ((fn_run_command)(gs + GS_RVA_RUN_COMMAND))(mgr, NULL, command, sk.ai[i].handle, sk.ai[i].handle);
    if (--sk.ai[i].wake == 0 && sk.created <= 12)
    {
        log_line("soul king: %s", command);
    }
}

// Soldiers stand where they spawn until they sense somebody, and the
// converted maps have no patrol nodes: one with no target is told to go for a
// player (CAI command TARGET, GameServer sub_1036BBE0: "RandPlayer" picks a
// live player and sets the AI's target, blackboard +124, and its replan flag).
// Its current target is CAI +3840 (blackboard) +92 (HOBJECT).
#define SK_HUNT_EVERY 6000u

// Players' alignment (CCharacter +920; Character/Alignments order: 6 Team0,
// 7 Team1, 13 Specter, 18 Ghost). The soldiers are Team1, which hates only
// Team0: a player who is Team1 (taking over a soldier's body) is a friend to
// every soldier, and they stand. Such a player is made Team0 again, the
// alignment GameServer gives at a respawn. Returns "seat:alignment" pairs.
#define SK_ALIGN_OFFSET 920u
#define SK_ALIGN_TEAM0 6
#define SK_ALIGN_TEAM1 7
static unsigned int sk_forced;
static void sk_players(unsigned char *gs, char *desc, int size)
{
    void **p = *(void ***)(gs + GS_RVA_PLAYER_LIST);
    void **end = *(void ***)(gs + GS_RVA_PLAYER_LIST + 4);
    int len = 0;
    desc[0] = 0;
    for (; p && p < end; ++p)
    {
        unsigned char *player = (unsigned char *)*p;
        unsigned int seat;
        if (!player || !*(void **)(player + GS_PLAYER_CLIENT))
        {
            continue;
        }
        seat = ((fn_player_seat)(gs + GS_RVA_PLAYER_SEAT))(player, NULL);
        if (len < size - 16)
        {
            len += wsprintfA(desc + len, " %u:%u", seat, (unsigned int)player[SK_ALIGN_OFFSET]);
        }
        if (player[SK_ALIGN_OFFSET] == SK_ALIGN_TEAM1)
        {
            player[SK_ALIGN_OFFSET] = SK_ALIGN_TEAM0;
            if (++sk_forced <= 5)
            {
                log_line("soul king: seat %u was Team1 (a friend of the soldiers): made Team0", seat);
            }
        }
    }
}
static void sk_hunt(unsigned char *gs, int i, DWORD now)
{
    void *mgr = *(void **)(gs + GS_RVA_COMMAND_MGR);
    char command[64];
    unsigned char *board;
    if (!mgr || now - sk.ai[i].hunt_at < SK_HUNT_EVERY || sk.ai[i].wake > 0)
    {
        return;
    }
    sk.ai[i].hunt_at = now;
    board = *(unsigned char **)(sk.ai[i].object + 3840);
    if (board && *(void **)(board + 92))
    {
        return; // it has somebody already
    }
    {
        // Tests without players: FEAR_SOULKING_TARGET names an object (the
        // test enemy is SoulKingAI1) to hunt instead of a random player.
        char target[32];
        if (!sk.test || !GetEnvironmentVariableA("FEAR_SOULKING_TARGET", target, sizeof(target)) ||
            sk.ai[i].serial == 1)
        {
            lstrcpyA(target, "RandPlayer");
        }
        // A value with a space is a whole command ("BLITZ SoulKingAI1").
        wsprintfA(command, strchr(target, ' ') ? "msg SoulKingAI%u (%s)" : "msg SoulKingAI%u (TARGET %s)",
                  sk.ai[i].serial, target);
    }
    ((fn_run_command)(gs + GS_RVA_RUN_COMMAND))(mgr, NULL, command, sk.ai[i].handle, sk.ai[i].handle);
    if (++sk.ai[i].hunts == 1 && sk.created <= 12)
    {
        log_line("soul king: %s", command);
    }
}

// Whether any player can see a spot: a world-only IntersectSegment (flags 0) from the player's eyes
// to a soldier's chest there finds nothing in between. A new soldier stands in its bind pose until its
// AI's first animation (the "T-pose when they spawn in"); appearing out of sight nobody sees that, nor
// the soldier popping up.
static int sk_seen_from(void *server, unsigned int present, float players[][3], const float *at)
{
    int seat;
    for (seat = 1; seat <= KOTH_MAX_SEATS; ++seat)
    {
        float q[16], info[32];
        if (!(present & (1u << (seat - 1))))
        {
            continue;
        }
        memset(q, 0, sizeof(q));
        memset(info, 0, sizeof(info));
        q[0] = players[seat][0];
        q[1] = players[seat][1] + 60.0f;
        q[2] = players[seat][2];
        q[3] = at[0];
        q[4] = at[1] + 100.0f;
        q[5] = at[2];
        __try
        {
            typedef unsigned char(__fastcall * fn_isect)(void *self, void *edx, float *query, float *info);
            fn_isect f = (fn_isect)(*(void ***)server)[LTSERVER_INTERSECT_SEGMENT / 4];
            if (!f(server, NULL, q, info))
            {
                return 1; // nothing in between
            }
        }
        __except (EXCEPTION_EXECUTE_HANDLER)
        {
            return 0;
        }
    }
    return 0;
}

static int sk_player_near(unsigned int present, float players[][3], const float *at, float range)
{
    int seat;
    for (seat = 1; seat <= KOTH_MAX_SEATS; ++seat)
    {
        if ((present & (1u << (seat - 1))) && koth_dist2(at, players[seat]) < range * range)
        {
            return 1;
        }
    }
    return 0;
}

// Takes away soldiers that stood still SK_STILL_REPORTS reports in a row with
// nobody near (out of sight: nobody sees one vanish) and marks their spot bad.
// Returns how many went.
static int sk_unstick(unsigned char *gs)
{
    void *mgr = *(void **)(gs + GS_RVA_COMMAND_MGR);
    char command[64];
    int i, gone = 0;
    if (!mgr)
    {
        return 0;
    }
    for (i = 0; i < SK_MAX_AI; ++i)
    {
        void *handle = sk.ai[i].handle;
        if (!sk.ai[i].object || sk.ai[i].still < SK_STILL_REPORTS || sk.ai[i].kind == 3 || !handle)
        {
            continue;
        }
        if (sk.bad_n < SK_MAX_BAD)
        {
            memcpy(sk.bad[sk.bad_n++], sk.ai[i].born, 12);
        }
        log_line("soul king: soldier %u stood still at (%.0f %.0f %.0f) for %d reports with nobody near: taken away, spot (%.0f %.0f %.0f) not used again",
                 sk.ai[i].serial, sk.ai[i].seen[0], sk.ai[i].seen[1], sk.ai[i].seen[2], sk.ai[i].still,
                 sk.ai[i].born[0], sk.ai[i].born[1], sk.ai[i].born[2]);
        // the object's own REMOVE command (GameBase), not ILTServer::RemoveObject straight away:
        // that left the AI's systems pointing at it and EngineServer faulted the same frame
        wsprintfA(command, "msg SoulKingAI%u (REMOVE)", sk.ai[i].serial);
        ((fn_run_command)(gs + GS_RVA_RUN_COMMAND))(mgr, NULL, command, handle, handle);
        sk.ai[i].object = NULL;
        sk.ai[i].handle = NULL;
        sk.ai[i].still = 0;
        ++gone;
    }
    return gone;
}

static void sk_tick(unsigned char *gs)
{
    void *server = *(void **)(gs + GS_RVA_LTSERVER);
    float players[KOTH_MAX_SEATS + 1][3], soldiers[SK_MAX_AI][3];
    unsigned int present;
    int i, alive = 0, free_slot = -1, seat, tries;
    DWORD now = GetTickCount();
    if (!sk.ready)
    {
        void **starts = *(void ***)(gs + GS_RVA_START_POINTS);
        if (!starts || starts == *(void ***)(gs + GS_RVA_START_POINTS + 4))
        {
            return; // the level is not up yet
        }
        if (!sk.seen_at)
        {
            sk.seen_at = now;
        }
        if (now - sk.seen_at < 4000)
        {
            return; // let the level's own start-up finish
        }
        if (!sk_load(gs))
        {
            sk.off = 1;
            return;
        }
        sk.ready = 1;
    }
    memset(players, 0, sizeof(players));
    present = koth_positions(gs, players);
    {
        char aligns[96];
        sk_players(gs, aligns, sizeof(aligns));
        if (now - sk.reported_at >= (sk.test ? 5000u : 20000u) && (present || sk.test))
        {
            int targeted = 0, k;
            for (k = 0; k < SK_MAX_AI; ++k)
            {
                unsigned char *board = sk.ai[k].object ? *(unsigned char **)(sk.ai[k].object + 3840) : NULL;
                if (board && *(void **)(board + 92))
                {
                    ++targeted;
                }
            }
            log_line("soul king: players (seat:alignment)%s; %d soldier(s) with a target; %u alignment fix(es)", aligns,
                     targeted, sk_forced);
        }
    }
    for (i = 0; i < SK_MAX_AI; ++i)
    {
        if (sk.ai[i].object && !sk_alive(i))
        {
            sk.ai[i].object = NULL;
        }
        if (sk.ai[i].object)
        {
            koth_vcall2(server, LTSERVER_GET_POS, sk.ai[i].handle, soldiers[i]);
            ++alive;
            if (sk.ai[i].wake > 0)
            {
                sk_wake(gs, i);
            }
            else if (present || sk.test)
            {
                sk_hunt(gs, i, now);
            }
        }
        else if (free_slot < 0)
        {
            free_slot = i;
        }
    }
    for (seat = 1; seat <= KOTH_MAX_SEATS; ++seat)
    {
        unsigned int k, known = sk.walked_n < SK_MAX_WALKED ? sk.walked_n : SK_MAX_WALKED;
        int fresh = (present & (1u << (seat - 1))) != 0;
        for (k = 0; k < known && fresh; ++k)
        {
            fresh = koth_dist2(players[seat], sk.walked[k]) > 350.0f * 350.0f;
        }
        if (fresh)
        {
            memcpy(sk.walked[sk.walked_n++ % SK_MAX_WALKED], players[seat], 12);
        }
    }
    if (now - sk.reported_at >= (sk.test ? 5000u : 20000u) && (present || sk.test))
    {
        // How many soldiers have moved since the last report, and how near
        // the nearest one is to a player: whether they walk and find anybody.
        int moved = 0;
        float nearest = -1.0f;
        for (i = 0; i < SK_MAX_AI; ++i)
        {
            if (!sk.ai[i].object)
            {
                continue;
            }
            if (koth_dist2(soldiers[i], sk.ai[i].seen) > 60.0f * 60.0f)
            {
                ++moved;
                sk.ai[i].still = 0;
            }
            else if (!sk_player_near(present, players, soldiers[i], SK_STILL_ALONE))
            {
                ++sk.ai[i].still;
            }
            else
            {
                sk.ai[i].still = 0;
            }
            memcpy(sk.ai[i].seen, soldiers[i], 12);
            for (seat = 1; seat <= KOTH_MAX_SEATS; ++seat)
            {
                if (present & (1u << (seat - 1)))
                {
                    float d = koth_dist2(soldiers[i], players[seat]);
                    if (nearest < 0.0f || d < nearest)
                    {
                        nearest = d;
                    }
                }
            }
        }
        sk.reported_at = now;
        log_line("soul king: %d soldier(s) alive, %u created, %d moved since the last report, nearest to a player %.0f, %u place(s) players have been",
                 alive, sk.created, moved, nearest < 0.0f ? -1.0f : (float)sqrt(nearest),
                 sk.walked_n < SK_MAX_WALKED ? sk.walked_n : SK_MAX_WALKED);
        alive -= sk_unstick(gs);
        {
            // Why soldiers do not walk on the dedicated server (they did in
            // the test client), for every soldier: where it is; the AI
            // movement object (CAI +3812): its state (+4), and the movement
            // type of the animation its last update saw (+40; the proxy
            // leaves 0xEEEE there, so 0xEEEE again means no movement update
            // ran since); the position the AI asked to move to (+3932)
            // against where it is; its move flags (+4122 moving, +4139 move
            // asked, +4140); and the animation movement its AI was handed
            // since the last report (sk_menc_hook: calls, calls with any
            // movement, total cm).
            if (g_ammo_guard_hits)
            {
                log_line("soul king: ammo guard made %ld missing ammo table(s) so far", g_ammo_guard_hits);
            }
            {
                extern volatile long g_null_name_hits;
                if (g_null_name_hits)
                {
                    log_line("soul king: GetObjectName guard skipped %ld null object(s) so far", g_null_name_hits);
                }
            }
            if (g_list_guard_hits)
            {
                log_line("soul king: list guard skipped %ld call(s) on a missing AI component so far", g_list_guard_hits);
            }
            if (g_weapons_guard_hits)
            {
                log_line("soul king: weapons guard made %ld missing weapons array(s) so far", g_weapons_guard_hits);
            }
            for (i = 0; i < SK_MAX_AI; ++i)
            {
                unsigned char *o = sk.ai[i].object;
                if (!o)
                {
                    continue;
                }
                __try
                {
                    unsigned char *m = *(unsigned char **)(o + 3812);
                    float *want = (float *)(o + 3932);
                    float dx = want[0] - soldiers[i][0], dz = want[2] - soldiers[i][2];
                    unsigned int type = m ? *(unsigned int *)(m + 40) : 0xFFFFFFFFu;
                    unsigned int state = m ? *(unsigned int *)(m + 4) : 0xFFFFFFFFu;
                    log_line("soul king:   soldier %u (%s) at (%.0f %.0f %.0f): movement state %u, animation movement type %#x, "
                             "asked to move %.0f cm away, flags %u/%u/%u, animation movement %u call(s), %u moving, %.1f cm, %s",
                             sk.ai[i].serial, sk.ai[i].kind < SK_KINDS ? sk_kind[sk.ai[i].kind].category + 9 : "test",
                             soldiers[i][0], soldiers[i][1], soldiers[i][2], state, type, (float)sqrt(dx * dx + dz * dz),
                             o[4122], o[4139], o[4140], sk.ai[i].menc_calls, sk.ai[i].menc_moving, sk.ai[i].menc_cm,
                             *(unsigned char **)(o + 3840) && *(void **)(*(unsigned char **)(o + 3840) + 92) ? "has a target"
                                                                                                          : "no target");
                    {
                        // The main animation: its index, time, rate, whether it plays, and whether
                        // its data is loaded (ILTModel slots 45 GetCurAnim, 54 GetCurAnimTime,
                        // 58 GetAnimRate, 51 GetPlaying, 77 IsAnimDataLoaded: 0 = loaded,
                        // 0x49 = not). A dedicated server draws nothing; if it never loads
                        // animation data, run animations give no movement.
                        void **mdl = *(void ***)(gs + 0x6526BCu);
                        unsigned int anim = 0xFFFFFFFFu, ms = 0, playing = 0, loaded = 0xFFFF;
                        float rate = -1.0f;
                        if (mdl)
                        {
                            typedef int(__fastcall * fn3)(void *, void *, void *, unsigned int, void *);
                            typedef int(__fastcall * fn2)(void *, void *, void *, unsigned int);
                            void **vt = *(void ***)mdl;
                            ((fn3)vt[45])(mdl, NULL, sk.ai[i].handle, 0xFF, &anim);
                            ((fn3)vt[54])(mdl, NULL, sk.ai[i].handle, 0xFF, &ms);
                            ((fn3)vt[58])(mdl, NULL, sk.ai[i].handle, 0xFF, &rate);
                            playing = (unsigned int)((fn2)vt[51])(mdl, NULL, sk.ai[i].handle, 0xFF);
                            if (anim != 0xFFFFFFFFu)
                            {
                                loaded = (unsigned int)((fn2)vt[77])(mdl, NULL, sk.ai[i].handle, anim);
                            }
                        }
                        log_line("soul king:   soldier %u animation %#x at %u ms, rate %.2f, playing %#x, data %s (%#x)",
                                 sk.ai[i].serial, anim, ms, rate, playing,
                                 loaded == 0 ? "loaded" : loaded == 0x49 ? "NOT LOADED" : "?", loaded);
                    }
                    sk.ai[i].menc_calls = sk.ai[i].menc_moving = 0;
                    sk.ai[i].menc_cm = 0.0f;
                    if (m)
                    {
                        *(unsigned int *)(m + 40) = 0xEEEEu;
                    }
                }
                __except (EXCEPTION_EXECUTE_HANDLER)
                {
                    log_line("soul king:   soldier %u: reading its movement faulted", sk.ai[i].serial);
                }
            }
        }
        for (i = 0; sk.test && i < SK_MAX_AI; ++i)
        {
            if (sk.ai[i].object)
            {
                log_line("soul king:   %s at (%.0f %.0f %.0f)",
                         sk.ai[i].kind < SK_KINDS ? sk_kind[sk.ai[i].kind].category : "test record", soldiers[i][0],
                         soldiers[i][1], soldiers[i][2]);
            }
        }
    }
    {
        // 10 soldiers, 2 more for every player after the first (up to 16), unless
        // FEAR_SOULKING_AI fixed the number: 8 for anybody felt thin (Kill House, 2026-11-28)
        int n = 0, want;
        for (seat = 1; seat <= KOTH_MAX_SEATS; ++seat)
        {
            n += (present & (1u << (seat - 1))) != 0;
        }
        want = sk.want_fixed ? sk.want : 10 + 2 * (n > 1 ? n - 1 : 0);
        if (want > 16)
        {
            want = 16;
        }
        if (alive >= want || free_slot < 0 || now - sk.spawned_at < 1500 || (!present && !sk.test))
        {
            return;
        }
    }
    if (sk.test && !sk.los_tested && sk.spots > 4)
    {
        // test runs (no players): check the sight test itself once, from spot 0 to a few spots
        float fake[KOTH_MAX_SEATS + 1][3];
        int k;
        sk.los_tested = 1;
        memset(fake, 0, sizeof(fake));
        memcpy(fake[1], sk.spot[0], 12);
        for (k = 1; k < 5; ++k)
        {
            log_line("soul king: sight test from spot 0 to spot %d (%.0f cm): %s", k, (float)sqrt(koth_dist2(sk.spot[0], sk.spot[k])),
                     sk_seen_from(server, 1u, fake, sk.spot[k]) ? "visible" : "blocked");
        }
        log_line("soul king: sight test to itself: %s", sk_seen_from(server, 1u, fake, sk.spot[0]) ? "visible" : "blocked");
    }
    for (tries = 0; tries < 24; ++tries)
    {
        // A spot of the level, or (every other try) a place a player has
        // been; not within 700 of a player, and for the first tries not
        // further than 3000 from every player either.
        unsigned int known = sk.walked_n < SK_MAX_WALKED ? sk.walked_n : SK_MAX_WALKED;
        const float *at = (known && (tries & 1)) ? sk.walked[sk_random() % known] : sk.spot[sk_random() % (unsigned int)sk.spots];
        float pos[3], near2 = -1.0f;
        unsigned char *object;
        int kind = 0, roll, taken = 0;
        for (seat = 1; seat <= KOTH_MAX_SEATS; ++seat)
        {
            if (present & (1u << (seat - 1)))
            {
                float d = koth_dist2(at, players[seat]);
                if (near2 < 0.0f || d < near2)
                {
                    near2 = d;
                }
            }
        }
        // In a ring around the players: at least SK_SPAWN_CLEAR from every one, and for the first
        // tries within SK_SPAWN_RING of one, so soldiers come from every side. Preferring spots
        // far away put them all at the far end of Kill House ("favours one side").
        taken = near2 >= 0.0f && (near2 < SK_SPAWN_CLEAR * SK_SPAWN_CLEAR ||
                                  (tries < 16 && near2 > SK_SPAWN_RING * SK_SPAWN_RING));
        for (i = 0; i < (int)sk.bad_n && !taken; ++i)
        {
            taken = koth_dist2(at, sk.bad[i]) < 200.0f * 200.0f;
        }
        for (i = 0; i < SK_RECENT && !taken; ++i)
        {
            taken = sk.recent_at[i] && now - sk.recent_at[i] < 8000 && koth_dist2(at, sk.recent[i]) < SK_SPAWN_APART * SK_SPAWN_APART;
        }
        if (!taken && tries < 20 && present)
        {
            taken = sk_seen_from(server, present, players, at);
        }
        for (i = 0; i < SK_MAX_AI && !taken; ++i)
        {
            taken = sk.ai[i].object && koth_dist2(at, soldiers[i]) < SK_SPAWN_APART * SK_SPAWN_APART;
        }
        if (taken)
        {
            continue;
        }
        roll = (int)(sk_random() % 11u);
        while (kind < SK_KINDS - 1 && roll >= sk_kind[kind].weight)
        {
            roll -= sk_kind[kind].weight;
            ++kind;
        }
        if (sk.record[SK_KINDS] && !sk.test_made)
        {
            sk.test_made = 1;
            kind = SK_KINDS;
        }
        memcpy(pos, at, 12);
        pos[1] += 70.0f; // a spot is on the floor; the soldier settles onto it
        sk.spawned_at = now;
        object = sk_create(gs, kind, pos, (float)(sk_random() % 628u) / 100.0f);
        if (!object || !*(void **)(object + 4))
        {
            log_line("soul king: kind %d was not created at (%.0f %.0f %.0f)", kind, pos[0], pos[1], pos[2]);
            return;
        }
        if (!sk.vtable)
        {
            sk.vtable = *(void **)object;
        }
        sk.ai[free_slot].object = object;
        sk.ai[free_slot].handle = *(void **)(object + 4);
        sk.ai[free_slot].kind = kind;
        sk.ai[free_slot].serial = sk.serial;
        sk.ai[free_slot].wake = 3;
        sk.ai[free_slot].hunt_at = GetTickCount();
        sk.ai[free_slot].hunts = 0;
        sk.ai[free_slot].still = 0;
        memcpy(sk.ai[free_slot].seen, pos, 12);
        memcpy(sk.ai[free_slot].born, at, 12);
        memcpy(sk.recent[sk.recent_n % SK_RECENT], at, 12);
        sk.recent_at[sk.recent_n++ % SK_RECENT] = now;
        es_anim_prefetch(sk.ai[free_slot].handle);
        ++sk.created;
        if (sk.created <= 12 || sk.created % 25 == 0)
        {
            log_line("soul king: soldier %u, a %s, at (%.0f %.0f %.0f)", sk.created,
                     kind < SK_KINDS ? sk_kind[kind].category : "test record", pos[0], pos[1], pos[2]);
        }
        return;
    }
}

static void soul_king_tick(void)
{
    unsigned char *gs, *mission;
    // FEAR_SOULKING_LOCAL (tests only): soldiers in an offline +runworld game too, whatever the mode,
    // so their behaviour can be watched with a player in the level
    static int local = -1;
    if (local < 0)
    {
        local = GetEnvironmentVariableA("FEAR_SOULKING_LOCAL", NULL, 0) != 0;
    }
    if (sk.off || GetTickCount() - sk.ticked_at < 500 || (!local && !GetModuleHandleA("EngineServer.dll")))
    {
        return;
    }
    sk.ticked_at = GetTickCount();
    gs = gun_game_server();
    if (!gs)
    {
        return;
    }
    __try
    {
        mission = *(unsigned char **)(gs + GS_RVA_MISSION_MGR);
        if (mission && (mission[GS_MISSION_MODE] == GS_MODE_GHOST || local))
        {
            sk_menc_hook_install(gs);
            sk_tick(gs);
        }
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        sk.off = 1;
        log_line("soul king: faulted (%08lx); no more soldiers this match", GetExceptionCode());
    }
}

__declspec(dllexport) void __cdecl Tick(void)
{
    if (orig_tick)
    {
        orig_tick();
    }
    gun_game_tick();
    soul_king_tick();
    {
        // Local look at a level (Engine.exe +runworld): round 1 waits for the
        // level's intro script to fade the screen in, and converted levels
        // have none. FEAR_LOCAL_FADEIN sends the restart fade-in once a
        // player is in the world. Test runs only.
        static int local_fade = -1;
        if (local_fade < 0)
        {
            char v[8];
            local_fade = GetEnvironmentVariableA("FEAR_LOCAL_FADEIN", v, sizeof(v)) ? 1 : 0;
        }
        if (local_fade == 1)
        {
            unsigned char *gs = gun_game_server();
            void **p = gs ? *(void ***)(gs + GS_RVA_PLAYER_LIST) : NULL;
            if (p && p < *(void ***)(gs + GS_RVA_PLAYER_LIST + 4))
            {
                local_fade = 2;
                restart_fade.left = 4;
                restart_fade.next_at = GetTickCount() + 3000;
                log_line("local: fade-in requested (FEAR_LOCAL_FADEIN)");
                // No lobby says the match is loaded, so the client's loading
                // screen would stay up: call its own load-complete callback.
                if (cb_game_load_complete)
                {
                    ((void(__cdecl *)(void))cb_game_load_complete)();
                    log_line("local: client load-complete callback called");
                }
            }
        }
    }
    restart_fade_tick();
    turret_exit_tick();
    scn_test_tick();
    planter_watch_tick();
    if (koth.on && !koth.off && GetTickCount() - koth.ticked_at >= 250)
    {
        unsigned char *gs = gun_game_server();
        koth.ticked_at = GetTickCount();
        if (!gs)
        {
            koth.off = 1;
            return;
        }
        __try
        {
            koth_tick(gs);
        }
        __except (EXCEPTION_EXECUTE_HANDLER)
        {
            koth.off = 1;
            log_line("koth: faulted (%08lx); no hill for the rest of this match", GetExceptionCode());
        }
    }
}

// ----------------------------------------------------------------- startup

static void resolve_originals(void)
{
    orig_IS_HOST = (fn_is_flag)GetProcAddress(g_orig, "IS_HOST");
    orig_IS_DEDI = (fn_is_flag)GetProcAddress(g_orig, "IS_DEDI");
    orig_GetServerHostData = (fn_host_data)GetProcAddress(g_orig, "GetServerHostData");
    orig_set_game_start = (fn_set_cb)GetProcAddress(g_orig, "Set_On_GAME_START_Callback");
    orig_set_host_game_start = (fn_set_cb)GetProcAddress(g_orig, "Set_On_HOST_GAME_START_Callback");
    orig_set_weapon_change = (fn_set_cb)GetProcAddress(g_orig, "Set_On_HOST_GAME_WEAPON_CHANGE_Callback");
    orig_set_occupy = (fn_set_cb)GetProcAddress(g_orig, "Set_On_HOST_GAME_OCCUPY_Callback");
    orig_send_occupy = (fn_send_occupy)GetProcAddress(g_orig, "Send_HOST_GAME_OCCUPY");
    orig_tick = (void(__cdecl *)(void))GetProcAddress(g_orig, "Tick");
    orig_set_game_load_complete = (fn_set_cb)GetProcAddress(g_orig, "Set_On_GAME_LOAD_COMPLETE_Callback");
    orig_set_host_game_load_complete = (fn_set_cb)GetProcAddress(g_orig, "Set_On_HOST_GAME_LOAD_COMPLETE_Callback");
    orig_set_notify_error = (fn_set_cb)GetProcAddress(g_orig, "Set_On_NOTIFY_ERROR_Callback");
    orig_set_notify_error_exit = (fn_set_cb)GetProcAddress(g_orig, "Set_On_NOTIFY_ERROR_EXIT_Callback");
    orig_set_login_data = (fn_set_cb)GetProcAddress(g_orig, "Set_On_LOGIN_DATA_Callback");
    orig_set_my_user_info = (fn_set_cb)GetProcAddress(g_orig, "Set_On_MY_USER_INFO_Callback");
    orig_set_my_nickname_create = (fn_set_cb)GetProcAddress(g_orig, "Set_On_MY_NICKNAME_CREATE_Callback");
    orig_set_nickname_in_use = (fn_set_cb)GetProcAddress(g_orig, "Set_On_NICKNAME_IN_USE_Callback");
    orig_set_login_fail = (fn_set_cb)GetProcAddress(g_orig, "Set_On_LOGIN_FAIL_Callback");
    orig_set_dedi_login_data = (fn_set_cb)GetProcAddress(g_orig, "Set_On_DEDI_LOGIN_DATA_Callback");
    orig_send_game_leave = (void *)GetProcAddress(g_orig, "Send_GAME_LEAVE");
    orig_send_game_load_percent = (void *)GetProcAddress(g_orig, "Send_GAME_LOAD_PERCENT");
}

static BOOL load_original(HMODULE self)
{
    WCHAR path[MAX_PATH];
    DWORD len = GetModuleFileNameW(self, path, MAX_PATH);
    WCHAR *slash;

    if (len == 0 || len >= MAX_PATH)
    {
        return FALSE;
    }

    slash = wcsrchr(path, L'\\');
    if (!slash)
    {
        return FALSE;
    }
    slash[1] = 0;

    if (wcslen(path) + wcslen(LOG_FILE_NAME) < MAX_PATH)
    {
        wcscpy_s(g_log_path, MAX_PATH, path);
        wcscat_s(g_log_path, MAX_PATH, LOG_FILE_NAME);
    }

    {
        // The game keeps client_console.log; any other program loading this
        // DLL (LokiServer.exe) gets <Program>_console.log so they never
        // share an open file.
        WCHAR exe[MAX_PATH];
        WCHAR name[MAX_PATH] = CONSOLE_LOG_NAME;
        DWORD n = GetModuleFileNameW(NULL, exe, MAX_PATH);
        if (n > 0 && n < MAX_PATH)
        {
            WCHAR *base = wcsrchr(exe, L'\\');
            WCHAR *dot;
            base = base ? base + 1 : exe;
            dot = wcsrchr(base, L'.');
            if (dot)
            {
                *dot = 0;
            }
            if (_wcsicmp(base, L"Engine") != 0)
            {
                _snwprintf_s(name, MAX_PATH, _TRUNCATE, L"%s_console.log", base);
            }
        }
        if (wcslen(path) + wcslen(name) < MAX_PATH)
        {
            wcscpy_s(g_console_log_path, MAX_PATH, path);
            wcscat_s(g_console_log_path, MAX_PATH, name);
        }
    }

    if (wcslen(path) + wcslen(CAPTURE_SENTINEL_NAME) < MAX_PATH)
    {
        wcscpy_s(g_sentinel_path, MAX_PATH, path);
        wcscat_s(g_sentinel_path, MAX_PATH, CAPTURE_SENTINEL_NAME);
    }

    if (wcslen(path) + wcslen(ORIG_DLL_NAME) >= MAX_PATH)
    {
        return FALSE;
    }
    wcscat_s(path, MAX_PATH, ORIG_DLL_NAME);

    g_orig = LoadLibraryW(path);
    return g_orig != NULL;
}

// ------------------------------------------- crash reports
// Workers die silently under Wine (no dump, no message), and several did in
// Soul King matches right after a soldier was made. A vectored handler logs
// the faulting address as module+offset, the registers and the return
// addresses found on the stack (values that point into a loaded module), so
// the next one says where. First-chance: faults the game catches itself are
// logged too, so only the first few of a process are.
static LONG g_crash_logged;

static void crash_where(DWORD addr, char *out, int size)
{
    HMODULE mod = NULL;
    char path[MAX_PATH];
    const char *base;
    if (GetModuleHandleExA(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS | GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT,
                           (LPCSTR)(ULONG_PTR)addr, &mod) && mod && GetModuleFileNameA(mod, path, sizeof(path)))
    {
        base = strrchr(path, 0x5C);
        base = base ? base + 1 : path;
        _snprintf(out, size, "%s+%lx", base, (unsigned long)(addr - (DWORD)(ULONG_PTR)mod));
    }
    else
    {
        _snprintf(out, size, "%08lx", (unsigned long)addr);
    }
    out[size - 1] = 0;
}

static LONG CALLBACK crash_handler(PEXCEPTION_POINTERS info)
{
    DWORD code = info->ExceptionRecord->ExceptionCode;
    CONTEXT *c = info->ContextRecord;
    char where[96], line[512];
    DWORD *sp;
    int i, n = 0, len;
    if (code != EXCEPTION_ACCESS_VIOLATION && code != EXCEPTION_ILLEGAL_INSTRUCTION && code != EXCEPTION_STACK_OVERFLOW &&
        code != EXCEPTION_INT_DIVIDE_BY_ZERO && code != EXCEPTION_PRIV_INSTRUCTION && code != 0xC0000409u)
    {
        return EXCEPTION_CONTINUE_SEARCH;
    }
    if (InterlockedIncrement(&g_crash_logged) > 12)
    {
        return EXCEPTION_CONTINUE_SEARCH;
    }
    crash_where(c->Eip, where, sizeof(where));
    log_line("CRASH? exception %08lx at %s (%s %08lx) eax=%08lx ebx=%08lx ecx=%08lx edx=%08lx esi=%08lx edi=%08lx ebp=%08lx esp=%08lx",
             code, where, code == EXCEPTION_ACCESS_VIOLATION ? (info->ExceptionRecord->ExceptionInformation[0] ? "write" : "read") : "-",
             code == EXCEPTION_ACCESS_VIOLATION ? (unsigned long)info->ExceptionRecord->ExceptionInformation[1] : 0ul,
             c->Eax, c->Ebx, c->Ecx, c->Edx, c->Esi, c->Edi, c->Ebp, c->Esp);
    len = _snprintf(line, sizeof(line), "CRASH? stack:");
    sp = (DWORD *)(ULONG_PTR)c->Esp;
    __try
    {
        for (i = 0; i < 512 && n < 14; ++i)
        {
            DWORD v = sp[i];
            HMODULE mod = NULL;
            if (v > 0x10000 && GetModuleHandleExA(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS | GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT,
                                                  (LPCSTR)(ULONG_PTR)v, &mod) && mod)
            {
                crash_where(v, where, sizeof(where));
                if (len < (int)sizeof(line) - 40)
                {
                    len += _snprintf(line + len, sizeof(line) - len, " %s", where);
                }
                ++n;
            }
        }
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
    }
    line[sizeof(line) - 1] = 0;
    log_line("%s", line);
    return EXCEPTION_CONTINUE_SEARCH;
}

BOOL APIENTRY DllMain(HMODULE self, DWORD reason, LPVOID reserved)
{
    (void)reserved;

    if (reason == DLL_PROCESS_ATTACH)
    {
        DisableThreadLibraryCalls(self);
        InitializeCriticalSection(&g_log_lock);
        g_log_ready = 1;

        if (!load_original(self))
        {
            g_log_ready = 0;
            DeleteCriticalSection(&g_log_lock);
            return FALSE;
        }

        resolve_originals();
        {
            char buf[8];
            if (GetEnvironmentVariableA("FEAR_FORCE_ISHOST", buf, sizeof(buf)) && buf[0] == '0')
            {
                g_force_is_host = 0;
            }
        }
        if (g_sentinel_path[0] != 0 && GetFileAttributesW(g_sentinel_path) != INVALID_FILE_ATTRIBUTES)
        {
            capture_client_stdout();
            log_line("client stdout capture enabled (sentinel present)");
        }
        log_line("---- proxy attached, ZNetwork_orig loaded at %p (force_is_host=%d) ----", g_orig, g_force_is_host);
        engine_adapter_install(log_line);
        fast_udp_install(log_line);
        slow_proudnet_tick();
        avoid_gqcs_ex();
        idle_slow_start();
        hook_engine_console();
        AddVectoredExceptionHandler(1, crash_handler);
    }
    else if (reason == DLL_PROCESS_DETACH)
    {
        if (g_log_ready)
        {
            log_line("---- proxy detached ----");
            g_log_ready = 0;
            DeleteCriticalSection(&g_log_lock);
        }
    }

    return TRUE;
}
