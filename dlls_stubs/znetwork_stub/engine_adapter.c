// Engine interface adapter for the dedicated server (LokiServer.exe).
//
// LokiServer.exe hosts matches with EngineServer.dll, an older engine build
// than the game's Engine.exe. The game's Game\GameServer.dll is compiled
// against Engine.exe's interfaces, and two of them differ in EngineServer:
//
//   ILTServer (CLTServer)   Engine.exe has two extra world-model vtable slots,
//                           at +0x80 (get) and +0x94 (set); every slot after
//                           them sits 4 or 8 bytes lower in EngineServer. Its
//                           old-style function-pointer members (right after
//                           the vtable, called directly by GameServer) also
//                           differ: Engine.exe has one more, at +0x64.
//   ILTCommon (CLTCommonServer, from ILTServer slot +0x08)
//                           Engine.exe has one extra no-op slot at +0x0C.
//
// All other interfaces GameServer uses (physics, model, sound, online
// service, content transfer, game util, message read/write, the server shell
// callbacks) line up slot for slot; they were compared function by function.
//
// The adapter gives GameServer objects with Engine.exe's layout. Each vtable
// slot is a small thunk that loads the real EngineServer object and jumps to
// the matching EngineServer slot; the missing slots get stubs. Members are
// copied in Engine.exe's order. EngineServer looks GameServer's exports up
// with GetProcAddress, so its import is hooked: SetMasterDatabase and
// ObjectDLLSetup (the two places GameServer receives its ILTServer pointer)
// get wrappers that hand GameServer the adapter.
//
// Only active inside a process that has EngineServer.dll with the expected
// build; the game client (Engine.exe) is never touched.

#include <windows.h>
#include <string.h>

typedef void (*adapter_log_fn)(const char *fmt, ...);

static adapter_log_fn g_log;

#define ES_TIMESTAMP 0x537b3226u        // EngineServer.dll from df.arch01
#define ES_LTSERVER_OBJ_RVA 0x1adc88u   // static CLTServer instance
#define ES_LTSERVER_VT_RVA 0x18a610u    // its vtable
#define ES_COMMON_VT_RVA 0x188650u      // CLTCommonServer vtable

#define LTSERVER_SLOTS 145 // Engine.exe CLTServer vtable length
#define COMMON_SLOTS 20    // Engine.exe CLTCommonServer vtable length

// CLTServer's old-style API members: cdecl function pointers right after the
// vtable (GameServer does call [g_pLTServer+0x98]). Engine.exe has 44,
// EngineServer 43: Engine.exe's +0x64 (CreateAttachment that also names the
// child's socket) is missing, so every member after it sits 4 bytes lower.
#define LTSERVER_MEMBERS 44
#define LTSERVER_MISSING_MEMBER 24 // +0x64
#define LTSERVER_ATTACH_MEMBER 23  // +0x60 CreateAttachment(parent, child, socket, pos, rot, out)

// CLTCommonServer is 0x1C bytes in both: the vtable, five embedded
// sub-object vtables and a pointer.
#define COMMON_WORDS 6

// Adapters have Engine.exe's object layout. Their vtable thunks load the
// real EngineServer object from g_*_real, so the layout needs no extra field.
struct ltserver_adapter
{
    void **vtbl;
    void *members[LTSERVER_MEMBERS];
};

struct common_adapter
{
    void **vtbl;
    void *words[COMMON_WORDS];
};

static struct ltserver_adapter g_ltserver;
static struct common_adapter g_common;
static void *g_ltserver_real;
static void *g_common_real;
static void *g_ltserver_vt[LTSERVER_SLOTS];
static void *g_common_vt[COMMON_SLOTS];
static unsigned char *g_code;
static size_t g_code_used;
static UINT_PTR g_es_base;

typedef FARPROC(WINAPI *fn_getprocaddress)(HMODULE, LPCSTR);
typedef void(__cdecl *fn_setmasterdb)(void *);
typedef void *(__cdecl *fn_objectdllsetup)(void *, int *, void *);
typedef int(__cdecl *fn_attach6)(void *, void *, const char *, float *, float *, void *);

static fn_getprocaddress g_real_getprocaddress;
static fn_setmasterdb g_real_setmasterdb;
static fn_objectdllsetup g_real_objectdllsetup;
static fn_attach6 g_es_attach6;

// Engine.exe's CreateAttachment with a child socket; EngineServer only has
// the parent-socket one, so attach at the parent socket.
static int __cdecl attach_with_child_socket(void *parent, void *child, const char *socket,
                                            const char *child_socket, float *pos, float *rot, void *out)
{
    static LONG logged, failed;
    int result = g_es_attach6(parent, child, socket, pos, rot, out);
    // Every failure is logged (up to 200): a soldier whose weapon did not
    // attach is the one that has no weapon object.
    if (g_log && ((result != 0 && InterlockedIncrement(&failed) <= 200) || InterlockedIncrement(&logged) <= 20))
    {
        g_log("adapter: CreateAttachment(%p, %p, \"%s\", second socket \"%s\") -> %d",
              parent, child, socket ? socket : "(none)", child_socket ? child_socket : "(none)", result);
    }
    return result;
}

// The adapter for EngineServer's ILTServer object, or p unchanged.
static void *adapt_ltserver(void *p)
{
    void *real = (void *)(g_es_base + ES_LTSERVER_OBJ_RVA);
    void **es_members = (void **)real + 1;
    unsigned i;

    if (!p || p != real || *(void **)real != (void *)(g_es_base + ES_LTSERVER_VT_RVA))
    {
        return p;
    }
    if (g_ltserver_real != real)
    {
        g_es_attach6 = (fn_attach6)es_members[LTSERVER_ATTACH_MEMBER];
        for (i = 0; i < LTSERVER_MEMBERS; i++)
        {
            if (i == LTSERVER_MISSING_MEMBER)
            {
                g_ltserver.members[i] = (void *)attach_with_child_socket;
            }
            else
            {
                g_ltserver.members[i] = es_members[i < LTSERVER_MISSING_MEMBER ? i : i - 1];
            }
        }
        g_ltserver_real = real;
    }
    return &g_ltserver;
}

static unsigned char *emit(const unsigned char *bytes, size_t n)
{
    unsigned char *at;
    if (!g_code || g_code_used + n > 0x4000)
    {
        return NULL;
    }
    at = g_code + g_code_used;
    memcpy(at, bytes, n);
    g_code_used += (n + 15) & ~(size_t)15;
    return at;
}

// thiscall slot: ecx = *realvar, jump to its vtable[slot].
static void *thunk_this(unsigned slot, void **realvar)
{
    unsigned char b[] = {
        0x8B, 0x0D, 0, 0, 0, 0,       // mov ecx, [realvar]
        0x8B, 0x01,                   // mov eax, [ecx]
        0xFF, 0xA0, 0, 0, 0, 0,       // jmp [eax+disp32]
    };
    DWORD disp = slot * 4;
    void *addr = realvar;
    memcpy(b + 2, &addr, 4);
    memcpy(b + 10, &disp, 4);
    return emit(b, sizeof(b));
}

// cdecl (variadic) slot: this is the first stack argument.
static void *thunk_cdecl(unsigned slot, void **realvar)
{
    unsigned char b[] = {
        0xA1, 0, 0, 0, 0,             // mov eax, [realvar]
        0x89, 0x44, 0x24, 0x04,       // mov [esp+4], eax
        0x8B, 0x08,                   // mov ecx, [eax]
        0xFF, 0xA1, 0, 0, 0, 0,       // jmp [ecx+disp32]
    };
    DWORD disp = slot * 4;
    void *addr = realvar;
    memcpy(b + 1, &addr, 4);
    memcpy(b + 13, &disp, 4);
    return emit(b, sizeof(b));
}

// ILTServer +0x210 (Engine.exe slot 132, EngineServer 130): LTRESULT GetObjectName(HOBJECT, char *,
// uint32). GameServer's GetObjectName (ServerUtilities.cpp) is called with a null HOBJECT by an AI
// helper (sub_103EAC30, the name is not even used) and EngineServer reads the object's flags at +0x4A:
// the Oil Rig worker faulted at round start (2026-11-28 05:02, EngineServer+0x1739B). No object, no
// name: an empty string and LT_ERROR (the caller then gives NULL).
volatile long g_null_name_hits;
typedef int(__fastcall *fn_object_name)(void *self, void *edx, void *hobj, char *buf, unsigned size);
static int __fastcall object_name_guard(void *self, void *edx, void *hobj, char *buf, unsigned size)
{
    void **vt;
    (void)self;
    if (!hobj)
    {
        if (buf && size)
        {
            buf[0] = 0;
        }
        InterlockedIncrement(&g_null_name_hits);
        return 1;
    }
    vt = *(void ***)g_ltserver_real;
    return ((fn_object_name)vt[130])(g_ltserver_real, edx, hobj, buf, size);
}

// ILTServer +0x80: LTRESULT Get...(HOBJECT, uint8 *out) -> *out = 0, LT_OK.
static void *stub_get_byte(void)
{
    static const unsigned char b[] = {
        0x8B, 0x44, 0x24, 0x08,       // mov eax, [esp+8]
        0x85, 0xC0,                   // test eax, eax
        0x74, 0x03,                   // jz +3
        0xC6, 0x00, 0x00,             // mov byte [eax], 0
        0x31, 0xC0,                   // xor eax, eax
        0xC2, 0x08, 0x00,             // retn 8
    };
    return emit(b, sizeof(b));
}

// ILTServer +0x94: LTRESULT Set...(HOBJECT, uint8) -> LT_OK.
static void *stub_set_byte(void)
{
    static const unsigned char b[] = {0x31, 0xC0, 0xC2, 0x08, 0x00};
    return emit(b, sizeof(b));
}

// ILTCommon +0x0C: void (a, b), a no-op in Engine.exe too.
static void *stub_nop8(void)
{
    static const unsigned char b[] = {0xC2, 0x08, 0x00};
    return emit(b, sizeof(b));
}

typedef void *(__fastcall *fn_getter)(void *self, void *edx);

// ILTServer +0x08 returns ILTCommon: hand out the adapted one.
static void *__fastcall get_common(struct ltserver_adapter *self, void *edx)
{
    void **vt = *(void ***)g_ltserver_real;
    void *real = ((fn_getter)vt[2])(g_ltserver_real, edx);
    (void)self;
    if (!real)
    {
        return NULL;
    }
    if (g_common_real != real)
    {
        memcpy(g_common.words, (void **)real + 1, sizeof(g_common.words));
        g_common_real = real;
        if (*(void **)real != (void *)(g_es_base + ES_COMMON_VT_RVA) && g_log)
        {
            g_log("adapter: ILTCommon vtable %p is not CLTCommonServer", *(void **)real);
        }
    }
    return &g_common;
}

// EngineServer prints its console through the host program's console
// object (*(ES+0x1B6F54) + 2004, print at vtable +8). LokiServer shows it
// only in its window, so it is mirrored into the proxy log.
#define ES_CONSOLE_OWNER_RVA 0x1b6f54u
#define ES_CONSOLE_OFFSET 2004

typedef void(__fastcall *fn_console_print)(void *self, void *edx, const char *text);
static fn_console_print g_console_print;
static void *g_console_vt[32];

// The level being hosted, from the engine's "Loading world: <path>.wld" line:
// the file's name without folder and extension, in lower case.
static char g_world[64];

static void note_world(const char *line)
{
    static const char prefix[] = "Loading world: ";
    const char *name, *p, *dot;
    size_t n, i;
    if (strncmp(line, prefix, sizeof(prefix) - 1) != 0)
    {
        return;
    }
    name = line + sizeof(prefix) - 1;
    for (p = name; *p; p++)
    {
        if (*p == '\\' || *p == '/')
        {
            name = p + 1;
        }
    }
    dot = strrchr(name, '.');
    n = dot ? (size_t)(dot - name) : strlen(name);
    if (n >= sizeof(g_world))
    {
        n = sizeof(g_world) - 1;
    }
    for (i = 0; i < n; i++)
    {
        char c = name[i];
        g_world[i] = c >= 'A' && c <= 'Z' ? (char)(c + 32) : c;
    }
    g_world[n] = 0;
}

static void __fastcall console_print(void *self, void *edx, const char *text)
{
    if (g_log && text)
    {
        char line[600];
        size_t n = strlen(text);
        if (n >= sizeof(line))
        {
            n = sizeof(line) - 1;
        }
        memcpy(line, text, n);
        while (n && (line[n - 1] == 10 || line[n - 1] == 13))
        {
            n--;
        }
        line[n] = 0;
        g_log("loki> %s", line);
        note_world(line);
    }
    g_console_print(self, edx, text);
}

const char *engine_adapter_world(void)
{
    return g_world;
}

static DWORD WINAPI watch_console(LPVOID unused)
{
    int i;
    (void)unused;
    for (i = 0; i < 600; i++)
    {
        void *owner = *(void **)(g_es_base + ES_CONSOLE_OWNER_RVA);
        void *console = owner ? *(void **)((char *)owner + ES_CONSOLE_OFFSET) : NULL;
        if (console)
        {
            void **vt = *(void ***)console;
            memcpy(g_console_vt, vt, sizeof(g_console_vt));
            g_console_print = (fn_console_print)vt[2];
            g_console_vt[2] = (void *)console_print;
            *(void ***)console = g_console_vt;
            g_log("adapter: mirroring the EngineServer console");
            return 0;
        }
        Sleep(500);
    }
    return 0;
}

// Object update packets. Engine.exe's server writes two fields EngineServer
// does not, and the game client reads them, so without them every bit after
// is misread and the client drops the connection:
//   attachments: child (16), socket (7), left socket (7)   <- ES lacks the last
//   world models: ... (2), flag at +214 (1)                <- ES lacks the flag
// Both ES write calls are redirected to stubs that make the call and then
// write the missing field (left socket -1 -> 0x7F, flag 0), as Engine.exe
// would for objects that never set them.
#define ES_WRITEBITS_RVA 0x478d9u        // Packet_Write::WriteBits(value, bits)
#define ES_ATTACH_SOCKET_CALL_RVA 0x5d1dcu
#define ES_WORLDMODEL_FIELD_CALL_RVA 0x5d076u

static void *stub_write_then(int world_model)
{
    unsigned char b[64];
    size_t n = 0;
    DWORD wb = (DWORD)(g_es_base + ES_WRITEBITS_RVA);
    static const unsigned char repeat[] = {
        0x51,                         // push ecx
        0xFF, 0x74, 0x24, 0x0C,       // push [esp+0Ch]  (bits)
        0xFF, 0x74, 0x24, 0x0C,       // push [esp+0Ch]  (value)
    };
    memcpy(b + n, repeat, sizeof(repeat)); n += sizeof(repeat);
    b[n++] = 0xB8; memcpy(b + n, &wb, 4); n += 4;   // mov eax, WriteBits
    b[n++] = 0xFF; b[n++] = 0xD0;                   // call eax
    b[n++] = 0x59;                                  // pop ecx
    if (world_model)
    {
        static const unsigned char test[] = {0x80, 0x7F, 0x14, 0x02, 0x75, 0x0B}; // cmp byte [edi+14h],2 ; jnz +11
        static const unsigned char push01[] = {0x6A, 0x01, 0x6A, 0x00};           // push 1 ; push 0
        memcpy(b + n, test, sizeof(test)); n += sizeof(test);
        memcpy(b + n, push01, sizeof(push01)); n += sizeof(push01);
    }
    else
    {
        static const unsigned char push7f[] = {0x6A, 0x07, 0x6A, 0x7F};           // push 7 ; push 7Fh
        memcpy(b + n, push7f, sizeof(push7f)); n += sizeof(push7f);
    }
    b[n++] = 0xB8; memcpy(b + n, &wb, 4); n += 4;   // mov eax, WriteBits
    b[n++] = 0xFF; b[n++] = 0xD0;                   // call eax
    b[n++] = 0xC2; b[n++] = 0x08; b[n++] = 0x00;    // retn 8
    return emit(b, n);
}

static int redirect_call(DWORD rva, void *stub)
{
    unsigned char *site = (unsigned char *)(g_es_base + rva);
    DWORD old, rel;
    if (site[0] != 0xE8 || (UINT_PTR)(site + 5) + *(LONG *)(site + 1) != g_es_base + ES_WRITEBITS_RVA || !stub)
    {
        return 0;
    }
    if (!VirtualProtect(site, 5, PAGE_EXECUTE_READWRITE, &old))
    {
        return 0;
    }
    rel = (DWORD)((UINT_PTR)stub - (UINT_PTR)(site + 5));
    memcpy(site + 1, &rel, 4);
    VirtualProtect(site, 5, old, &old);
    FlushInstructionCache(GetCurrentProcess(), site, 5);
    return 1;
}

static void patch_update_writer(void)
{
    int a = redirect_call(ES_ATTACH_SOCKET_CALL_RVA, stub_write_then(0));
    int w = redirect_call(ES_WORLDMODEL_FIELD_CALL_RVA, stub_write_then(1));
    g_log("adapter: object update writer: attachment left socket %s, world-model flag %s",
          a ? "added" : "NOT PATCHED", w ? "added" : "NOT PATCHED");
}

static int build_tables(void)
{
    unsigned i;

    g_code = (unsigned char *)VirtualAlloc(NULL, 0x4000, MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE);
    if (!g_code)
    {
        return 0;
    }

    // Engine.exe slot i -> EngineServer slot: same below +0x80, -1 for
    // +0x84..+0x90, -2 from +0x98.
    for (i = 0; i < LTSERVER_SLOTS; i++)
    {
        void *t;
        if (i == 2)
        {
            t = (void *)get_common;
        }
        else if (i == 32)
        {
            t = stub_get_byte();
        }
        else if (i == 37)
        {
            t = stub_set_byte();
        }
        else if (i == 132)
        {
            t = (void *)object_name_guard;
        }
        else
        {
            unsigned es = i < 32 ? i : (i < 37 ? i - 1 : i - 2);
            // +0x12C is CPrint(const char *, ...): variadic, so cdecl.
            t = (i == 75) ? thunk_cdecl(es, &g_ltserver_real) : thunk_this(es, &g_ltserver_real);
        }
        if (!t)
        {
            return 0;
        }
        g_ltserver_vt[i] = t;
    }

    // CLTCommonServer: same below +0x0C, -1 after it.
    for (i = 0; i < COMMON_SLOTS; i++)
    {
        void *t = (i == 3) ? stub_nop8() : thunk_this(i < 3 ? i : i - 1, &g_common_real);
        if (!t)
        {
            return 0;
        }
        g_common_vt[i] = t;
    }

    g_ltserver.vtbl = g_ltserver_vt;
    g_common.vtbl = g_common_vt;
    FlushInstructionCache(GetCurrentProcess(), g_code, g_code_used);
    return 1;
}

static IMAGE_NT_HEADERS *nt_headers(UINT_PTR base)
{
    IMAGE_DOS_HEADER *dos = (IMAGE_DOS_HEADER *)base;
    if (dos->e_magic != IMAGE_DOS_SIGNATURE)
    {
        return NULL;
    }
    return (IMAGE_NT_HEADERS *)(base + dos->e_lfanew);
}

// GameServer's interface holders ("ILTServer.Default" etc.) are objects laid
// out [vtable][name][ILTServer **target]; the interface database calls the
// holder's vtable slot +0x08, SetIFace(ptr), which stores ptr in *target. It
// can do so again after SetMasterDatabase, so the holder's SetIFace is
// replaced with one that stores the adapter instead of EngineServer's object.
static void *__fastcall holder_set_iface(void **holder, void *edx, void *iface)
{
    (void)edx;
    *(void **)holder[2] = adapt_ltserver(iface);
    return holder[2];
}

static int in_image(UINT_PTR base, IMAGE_NT_HEADERS *nt, UINT_PTR p)
{
    return p >= base && p < base + nt->OptionalHeader.SizeOfImage;
}

static void patch_holder(UINT_PTR base, IMAGE_NT_HEADERS *nt, UINT_PTR target)
{
    void ***holder = (void ***)(target + 4);
    void **vt = *holder;
    DWORD old;

    // The first holder sits right after its target and points back at it;
    // the others share its vtable.
    if (!in_image(base, nt, (UINT_PTR)vt) || (UINT_PTR)holder[2] != target)
    {
        return;
    }
    if (vt[2] == (void *)holder_set_iface)
    {
        return;
    }
    if (!in_image(base, nt, (UINT_PTR)vt[2]) || !VirtualProtect(&vt[2], sizeof(void *), PAGE_READWRITE, &old))
    {
        g_log("adapter: could not patch holder vtable GameServer+%#x", (unsigned)((UINT_PTR)vt - base));
        return;
    }
    vt[2] = (void *)holder_set_iface;
    VirtualProtect(&vt[2], sizeof(void *), old, &old);
    g_log("adapter: holder vtable GameServer+%#x SetIFace -> adapter", (unsigned)((UINT_PTR)vt - base));
}

// Repoint every copy of EngineServer's ILTServer pointer in GameServer's
// writable sections at the adapter, and keep the holders from undoing it.
static void adapt_gameserver(HMODULE gameserver)
{
    UINT_PTR base = (UINT_PTR)gameserver;
    IMAGE_NT_HEADERS *nt = nt_headers(base);
    IMAGE_SECTION_HEADER *sec;
    void *real = (void *)(g_es_base + ES_LTSERVER_OBJ_RVA);
    void *adapter;
    WORD s;
    int replaced = 0;

    if (!nt)
    {
        return;
    }
    adapter = adapt_ltserver(real);
    if (adapter == real)
    {
        g_log("adapter: EngineServer ILTServer object has vtable %p, not adapting", *(void **)real);
        return;
    }

    sec = IMAGE_FIRST_SECTION(nt);
    for (s = 0; s < nt->FileHeader.NumberOfSections; s++, sec++)
    {
        UINT_PTR p, end;
        if (!(sec->Characteristics & IMAGE_SCN_MEM_WRITE))
        {
            continue;
        }
        p = base + sec->VirtualAddress;
        end = p + (sec->Misc.VirtualSize & ~(DWORD)3);
        for (; p < end; p += 4)
        {
            if (*(void **)p == real)
            {
                *(void **)p = adapter;
                replaced++;
                g_log("adapter: GameServer+%#x ILTServer -> adapter", (unsigned)(p - base));
                patch_holder(base, nt, p);
            }
        }
    }
    g_log("adapter: repointed %d ILTServer pointer(s) in GameServer", replaced);
}

static void __cdecl hook_setmasterdb(void *db)
{
    HMODULE gameserver = NULL;
    g_real_setmasterdb(db);
    if (GetModuleHandleExA(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS | GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT,
                           (LPCSTR)g_real_setmasterdb, &gameserver))
    {
        adapt_gameserver(gameserver);
    }
}

// ObjectDLLSetup(ILTServer *, int *count, ClassDef ***defs) stores its first
// argument as GameServer's g_pLTServer.
static void *__cdecl hook_objectdllsetup(void *server, int *count, void *defs)
{
    void *adapted = adapt_ltserver(server);
    if (adapted != server)
    {
        g_log("adapter: ObjectDLLSetup gets the ILTServer adapter");
    }
    return g_real_objectdllsetup(adapted, count, defs);
}

static int is_gameserver(HMODULE h)
{
    char path[MAX_PATH];
    DWORD n = GetModuleFileNameA(h, path, MAX_PATH);
    const char *base;
    if (n == 0 || n >= MAX_PATH)
    {
        return 0;
    }
    base = strrchr(path, '\\');
    base = base ? base + 1 : path;
    return _stricmp(base, "GameServer.dll") == 0;
}

static FARPROC WINAPI hook_getprocaddress(HMODULE h, LPCSTR name)
{
    FARPROC p = g_real_getprocaddress(h, name);
    if (!p || ((UINT_PTR)name >> 16) == 0 || !is_gameserver(h))
    {
        return p;
    }
    if (strcmp(name, "SetMasterDatabase") == 0)
    {
        g_real_setmasterdb = (fn_setmasterdb)p;
        g_log("adapter: EngineServer asked GameServer for SetMasterDatabase; wrapping it");
        return (FARPROC)hook_setmasterdb;
    }
    if (strcmp(name, "ObjectDLLSetup") == 0)
    {
        g_real_objectdllsetup = (fn_objectdllsetup)p;
        g_log("adapter: EngineServer asked GameServer for ObjectDLLSetup; wrapping it");
        return (FARPROC)hook_objectdllsetup;
    }
    return p;
}

// Patch EngineServer's import of kernel32!GetProcAddress.
static int hook_iat(UINT_PTR base)
{
    IMAGE_NT_HEADERS *nt = nt_headers(base);
    IMAGE_DATA_DIRECTORY dir;
    IMAGE_IMPORT_DESCRIPTOR *imp;
    FARPROC target = GetProcAddress(GetModuleHandleA("kernel32.dll"), "GetProcAddress");

    if (!nt)
    {
        return 0;
    }
    dir = nt->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_IMPORT];
    for (imp = (IMAGE_IMPORT_DESCRIPTOR *)(base + dir.VirtualAddress); imp->Name; imp++)
    {
        IMAGE_THUNK_DATA *thunk = (IMAGE_THUNK_DATA *)(base + imp->FirstThunk);
        IMAGE_THUNK_DATA *names = (IMAGE_THUNK_DATA *)(base + (imp->OriginalFirstThunk ? imp->OriginalFirstThunk : imp->FirstThunk));
        if (_stricmp((const char *)(base + imp->Name), "KERNEL32.dll") != 0)
        {
            continue;
        }
        for (; thunk->u1.Function; thunk++, names++)
        {
            int match = 0;
            if (!(names->u1.Ordinal & IMAGE_ORDINAL_FLAG))
            {
                IMAGE_IMPORT_BY_NAME *by = (IMAGE_IMPORT_BY_NAME *)(base + names->u1.AddressOfData);
                match = strcmp((const char *)by->Name, "GetProcAddress") == 0;
            }
            if (match || (FARPROC)thunk->u1.Function == target)
            {
                DWORD old;
                if (!VirtualProtect(&thunk->u1.Function, sizeof(void *), PAGE_READWRITE, &old))
                {
                    return 0;
                }
                g_real_getprocaddress = (fn_getprocaddress)thunk->u1.Function;
                thunk->u1.Function = (UINT_PTR)hook_getprocaddress;
                VirtualProtect(&thunk->u1.Function, sizeof(void *), old, &old);
                return 1;
            }
        }
    }
    return 0;
}

void engine_adapter_install(adapter_log_fn log)
{
    HMODULE es = GetModuleHandleA("EngineServer.dll");
    IMAGE_NT_HEADERS *nt;

    g_log = log;
    if (!es)
    {
        return; // the game client: nothing to adapt
    }
    g_es_base = (UINT_PTR)es;
    nt = nt_headers(g_es_base);
    if (!nt || nt->FileHeader.TimeDateStamp != ES_TIMESTAMP)
    {
        g_log("adapter: EngineServer.dll build %#x is not the known one (%#x); not adapting",
              nt ? (unsigned)nt->FileHeader.TimeDateStamp : 0u, ES_TIMESTAMP);
        return;
    }
    if (!build_tables())
    {
        g_log("adapter: could not build the interface tables");
        return;
    }
    if (!hook_iat(g_es_base))
    {
        g_log("adapter: could not hook EngineServer's GetProcAddress");
        return;
    }
    patch_update_writer();
    CloseHandle(CreateThread(NULL, 0, watch_console, NULL, 0, NULL));
    g_log("adapter: installed in EngineServer.dll at %p (ILTServer %d slots + %d members, ILTCommon %d slots)",
          es, LTSERVER_SLOTS, LTSERVER_MEMBERS, COMMON_SLOTS);
}
