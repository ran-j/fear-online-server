// Fast UDP for LokiServer under Wine.
//
// EngineServer's game traffic is one non-blocking UDP socket: a receive
// thread loops recvfrom until WSAEWOULDBLOCK, then select()s with a 1 s
// timeout; the engine frame sendto()s. Under Wine every one of those calls is
// a wineserver request (recv_socket / send_socket / poll) plus extra system
// calls, ~6-8 round trips per received packet. Measured under Wine 11 on the
// VPS: receiving 1000 packets/s costs ~56% of a core through Winsock and ~4%
// with direct Linux system calls.
//
// So, only in a LokiServer running under Wine WoW64, EngineServer's WSOCK32
// imports are redirected here and its AF_INET/SOCK_DGRAM sockets become Linux
// sockets driven with i386 system calls (int 0x80), behind fake SOCKET values.
// Every other socket (TCP, ProudNet's own ws2_32 sockets) stays with Wine.
// A closed fake socket keeps its Linux fd open (shut down) so the number can
// never be reused for a Wine-internal fd while another thread still uses it.
// FEAR_FAST_UDP=0 turns it off.
#include <windows.h>
#include <winsock.h>
#include <string.h>
#include <stdlib.h>

typedef void (*fu_log_fn)(const char *fmt, ...);
static fu_log_fn g_log;

// ---------------------------------------------------------- i386 syscalls

static long __declspec(naked) __cdecl lx(long nr, long a, long b, long c, long d, long e, long f)
{
    __asm {
        push ebx
        push esi
        push edi
        push ebp
        mov eax, [esp + 20]
        mov ebx, [esp + 24]
        mov ecx, [esp + 28]
        mov edx, [esp + 32]
        mov esi, [esp + 36]
        mov edi, [esp + 40]
        mov ebp, [esp + 44]
        int 0x80
        pop ebp
        pop edi
        pop esi
        pop ebx
        ret
    }
}

#define LX_IOCTL 54
#define LX_POLL 168
#define LX_SOCKET 359
#define LX_BIND 361
#define LX_SETSOCKOPT 366
#define LX_GETSOCKNAME 367
#define LX_SENDTO 369
#define LX_RECVFROM 371
#define LX_SHUTDOWN 373
#define LX_CLOSE 6

#define LX_EINTR 4
#define LX_SOCK_CLOEXEC 0x80000
#define LX_MSG_DONTWAIT 0x40
#define LX_MSG_NOSIGNAL 0x4000
#define LX_FIONREAD 0x541B
#define LX_POLLIN 1
#define LX_POLLPRI 2
#define LX_POLLOUT 4

struct lx_pollfd
{
    int fd;
    short events, revents;
};

// ------------------------------------------------------------ fake sockets

#define FU_MAX 32
#define FU_BASE 0x7FFE0000u // fake SOCKET = FU_BASE + 4 * slot; Wine handles are small

struct fu_sock
{
    long fd;
    volatile LONG nonblocking;
    volatile LONG closed;
};
static struct fu_sock g_fu[FU_MAX];
static volatile LONG g_fu_count;

typedef SOCKET(WINAPI *fn_socket)(int, int, int);
typedef int(WINAPI *fn_ioctlsocket)(SOCKET, long, u_long *);
typedef int(WINAPI *fn_setsockopt)(SOCKET, int, int, const char *, int);
typedef int(WINAPI *fn_bind)(SOCKET, const struct sockaddr *, int);
typedef int(WINAPI *fn_getsockname)(SOCKET, struct sockaddr *, int *);
typedef int(WINAPI *fn_recvfrom)(SOCKET, char *, int, int, struct sockaddr *, int *);
typedef int(WINAPI *fn_sendto)(SOCKET, const char *, int, int, const struct sockaddr *, int);
typedef int(WINAPI *fn_select)(int, fd_set *, fd_set *, fd_set *, const struct timeval *);
typedef int(WINAPI *fn_closesocket)(SOCKET);
typedef void(WINAPI *fn_wsasetlasterror)(int);

static fn_socket real_socket;
static fn_ioctlsocket real_ioctlsocket;
static fn_setsockopt real_setsockopt;
static fn_bind real_bind;
static fn_getsockname real_getsockname;
static fn_recvfrom real_recvfrom;
static fn_sendto real_sendto;
static fn_select real_select;
static fn_closesocket real_closesocket;
static fn_wsasetlasterror real_wsasetlasterror;

static struct fu_sock *fu_get(SOCKET s)
{
    UINT_PTR v = (UINT_PTR)s;
    if (v < FU_BASE || v >= FU_BASE + 4 * FU_MAX || (v & 3) || (LONG)((v - FU_BASE) / 4) >= g_fu_count)
    {
        return NULL;
    }
    return &g_fu[(v - FU_BASE) / 4];
}

static int wsa_error(long r)
{
    switch (-r)
    {
    case 11: return WSAEWOULDBLOCK;
    case 9: return WSAENOTSOCK;
    case 13: return WSAEACCES;
    case 14: return WSAEFAULT;
    case 22: return WSAEINVAL;
    case 24: return WSAEMFILE;
    case 90: return WSAEMSGSIZE;
    case 97: return WSAEAFNOSUPPORT;
    case 98: return WSAEADDRINUSE;
    case 99: return WSAEADDRNOTAVAIL;
    case 100: return WSAENETDOWN;
    case 101: return WSAENETUNREACH;
    case 104: return WSAECONNRESET;
    case 105: return WSAENOBUFS;
    case 111: return WSAECONNRESET; // Windows reports ICMP port unreachable this way
    case 113: return WSAEHOSTUNREACH;
    default: return WSAEINVAL;
    }
}

static int fail(int wsa)
{
    real_wsasetlasterror(wsa);
    return SOCKET_ERROR;
}

static int closed_or_fail(struct fu_sock *f)
{
    return f->closed ? fail(WSAENOTSOCK) : 0;
}

// ------------------------------------------------------------------ hooks

static SOCKET WINAPI hook_socket(int af, int type, int protocol)
{
    long fd, slot;
    if (af != AF_INET || type != SOCK_DGRAM || g_fu_count >= FU_MAX)
    {
        return real_socket(af, type, protocol);
    }
    fd = lx(LX_SOCKET, 2, 2 | LX_SOCK_CLOEXEC, protocol, 0, 0, 0);
    if (fd < 0)
    {
        g_log("fast udp: Linux socket failed (%ld); using Wine's", fd);
        return real_socket(af, type, protocol);
    }
    slot = InterlockedIncrement(&g_fu_count) - 1;
    if (slot >= FU_MAX)
    {
        lx(LX_CLOSE, fd, 0, 0, 0, 0, 0);
        return real_socket(af, type, protocol);
    }
    g_fu[slot].fd = fd;
    g_fu[slot].nonblocking = 0;
    g_fu[slot].closed = 0;
    g_log("fast udp: UDP socket %#x is Linux fd %ld", (unsigned)(FU_BASE + 4 * slot), fd);
    return (SOCKET)(FU_BASE + 4 * slot);
}

static int WINAPI hook_ioctlsocket(SOCKET s, long cmd, u_long *argp)
{
    struct fu_sock *f = fu_get(s);
    long r;
    if (!f)
    {
        return real_ioctlsocket(s, cmd, argp);
    }
    if (closed_or_fail(f))
    {
        return SOCKET_ERROR;
    }
    if (cmd == (long)FIONBIO)
    {
        InterlockedExchange(&f->nonblocking, argp && *argp ? 1 : 0);
        return 0;
    }
    if (cmd == (long)FIONREAD)
    {
        r = lx(LX_IOCTL, f->fd, LX_FIONREAD, (long)argp, 0, 0, 0);
        return r < 0 ? fail(wsa_error(r)) : 0;
    }
    return fail(WSAEINVAL);
}

static int WINAPI hook_setsockopt(SOCKET s, int level, int name, const char *value, int len)
{
    struct fu_sock *f = fu_get(s);
    int lx_name = -1;
    long r;
    if (!f)
    {
        return real_setsockopt(s, level, name, value, len);
    }
    if (closed_or_fail(f))
    {
        return SOCKET_ERROR;
    }
    if (level == SOL_SOCKET)
    {
        switch (name)
        {
        case SO_REUSEADDR: lx_name = 2; break;
        case SO_DONTROUTE: lx_name = 5; break;
        case SO_BROADCAST: lx_name = 6; break;
        case SO_SNDBUF: lx_name = 7; break;
        case SO_RCVBUF: lx_name = 8; break;
        }
    }
    if (lx_name < 0 || !value || len < 1)
    {
        g_log("fast udp: setsockopt level %#x option %#x ignored", level, name);
        return 0;
    }
    {
        int v = len >= 4 ? *(const int *)value : (unsigned char)*value;
        r = lx(LX_SETSOCKOPT, f->fd, 1, lx_name, (long)&v, 4, 0);
    }
    return r < 0 ? fail(wsa_error(r)) : 0;
}

static int WINAPI hook_bind(SOCKET s, const struct sockaddr *addr, int len)
{
    struct fu_sock *f = fu_get(s);
    long r;
    if (!f)
    {
        return real_bind(s, addr, len);
    }
    if (closed_or_fail(f))
    {
        return SOCKET_ERROR;
    }
    r = lx(LX_BIND, f->fd, (long)addr, len, 0, 0, 0);
    g_log("fast udp: bind %#x port %u -> %ld", (unsigned)s,
          addr && len >= 4 ? (unsigned)(((const unsigned char *)addr)[2] << 8 | ((const unsigned char *)addr)[3]) : 0u, r);
    return r < 0 ? fail(wsa_error(r)) : 0;
}

static int WINAPI hook_getsockname(SOCKET s, struct sockaddr *addr, int *len)
{
    struct fu_sock *f = fu_get(s);
    long r;
    if (!f)
    {
        return real_getsockname(s, addr, len);
    }
    if (closed_or_fail(f))
    {
        return SOCKET_ERROR;
    }
    r = lx(LX_GETSOCKNAME, f->fd, (long)addr, (long)len, 0, 0, 0);
    return r < 0 ? fail(wsa_error(r)) : 0;
}

static int WINAPI hook_recvfrom(SOCKET s, char *buf, int len, int flags, struct sockaddr *from, int *fromlen)
{
    struct fu_sock *f = fu_get(s);
    long r;
    if (!f)
    {
        return real_recvfrom(s, buf, len, flags, from, fromlen);
    }
    do
    {
        if (closed_or_fail(f))
        {
            return SOCKET_ERROR;
        }
        r = lx(LX_RECVFROM, f->fd, (long)buf, len, (flags & 3) | (f->nonblocking ? LX_MSG_DONTWAIT : 0),
               (long)(fromlen ? from : NULL), (long)(from ? fromlen : NULL));
    } while (r == -LX_EINTR);
    return r < 0 ? fail(wsa_error(r)) : (int)r;
}

static int WINAPI hook_sendto(SOCKET s, const char *buf, int len, int flags, const struct sockaddr *to, int tolen)
{
    struct fu_sock *f = fu_get(s);
    long r;
    if (!f)
    {
        return real_sendto(s, buf, len, flags, to, tolen);
    }
    do
    {
        if (closed_or_fail(f))
        {
            return SOCKET_ERROR;
        }
        r = lx(LX_SENDTO, f->fd, (long)buf, len,
               (flags & 5) | LX_MSG_NOSIGNAL | (f->nonblocking ? LX_MSG_DONTWAIT : 0), (long)to, tolen);
    } while (r == -LX_EINTR);
    return r < 0 ? fail(wsa_error(r)) : (int)r;
}

static int fakes_in(const fd_set *set, int *reals)
{
    u_int i;
    int n = 0;
    if (!set)
    {
        return 0;
    }
    for (i = 0; i < set->fd_count && i < FD_SETSIZE; i++)
    {
        if (fu_get(set->fd_array[i]))
        {
            n++;
        }
        else
        {
            (*reals)++;
        }
    }
    return n;
}

// select over fake sockets only, as Linux poll.
static int select_fake(fd_set *rd, fd_set *wr, fd_set *ex, const struct timeval *tv)
{
    struct lx_pollfd pfd[3 * FD_SETSIZE];
    SOCKET who[3 * FD_SETSIZE];
    fd_set *sets[3] = {rd, wr, ex};
    static const short ev[3] = {LX_POLLIN, LX_POLLOUT, LX_POLLPRI};
    int n = 0, k, ready = 0;
    long timeout = -1, r;
    DWORD start = GetTickCount();
    u_int i;

    if (tv)
    {
        timeout = tv->tv_sec * 1000 + (tv->tv_usec + 999) / 1000;
    }
    for (k = 0; k < 3; k++)
    {
        if (!sets[k])
        {
            continue;
        }
        for (i = 0; i < sets[k]->fd_count && i < FD_SETSIZE; i++)
        {
            struct fu_sock *f = fu_get(sets[k]->fd_array[i]);
            if (!f || f->closed)
            {
                return fail(WSAENOTSOCK);
            }
            pfd[n].fd = (int)f->fd;
            pfd[n].events = ev[k];
            pfd[n].revents = 0;
            who[n++] = sets[k]->fd_array[i];
        }
    }
    for (;;)
    {
        long left = timeout;
        if (timeout >= 0)
        {
            left = timeout - (long)(GetTickCount() - start);
            if (left < 0)
            {
                left = 0;
            }
        }
        r = lx(LX_POLL, (long)pfd, n, left, 0, 0, 0);
        if (r != -LX_EINTR)
        {
            break;
        }
    }
    if (r < 0)
    {
        return fail(wsa_error(r));
    }
    n = 0;
    for (k = 0; k < 3; k++)
    {
        u_int count;
        if (!sets[k])
        {
            continue;
        }
        count = sets[k]->fd_count;
        sets[k]->fd_count = 0;
        for (i = 0; i < count && i < FD_SETSIZE; i++, n++)
        {
            // An error or hang-up makes a read wait return so recvfrom reports it.
            short hit = pfd[n].revents & (k == 0 ? (LX_POLLIN | 8 | 16) : pfd[n].events);
            if (hit)
            {
                sets[k]->fd_array[sets[k]->fd_count++] = who[n];
                ready++;
            }
        }
    }
    return ready;
}

static int WINAPI hook_select(int nfds, fd_set *rd, fd_set *wr, fd_set *ex, const struct timeval *tv)
{
    int reals = 0, fakes = fakes_in(rd, &reals) + fakes_in(wr, &reals) + fakes_in(ex, &reals);
    static volatile LONG warned;
    if (!fakes)
    {
        return real_select(nfds, rd, wr, ex, tv);
    }
    if (!reals)
    {
        return select_fake(rd, wr, ex, tv);
    }
    // EngineServer never mixes them; refuse rather than guess.
    if (!InterlockedExchange(&warned, 1))
    {
        g_log("fast udp: select mixing Wine and Linux sockets refused");
    }
    return fail(WSAEINVAL);
}

static int WINAPI hook_closesocket(SOCKET s)
{
    struct fu_sock *f = fu_get(s);
    if (!f)
    {
        return real_closesocket(s);
    }
    if (InterlockedExchange(&f->closed, 1))
    {
        return fail(WSAENOTSOCK);
    }
    // Wakes a thread blocked on it; the fd itself stays open (see the top).
    lx(LX_SHUTDOWN, f->fd, 2, 0, 0, 0, 0);
    g_log("fast udp: socket %#x closed", (unsigned)s);
    return 0;
}

// ----------------------------------------------------------------- install

static int linux_syscalls_work(void)
{
    long fd = -1;
    __try
    {
        fd = lx(LX_SOCKET, 2, 2 | LX_SOCK_CLOEXEC, 0, 0, 0, 0);
    }
    __except (EXCEPTION_EXECUTE_HANDLER)
    {
        return 0;
    }
    if (fd < 0)
    {
        return 0;
    }
    lx(LX_CLOSE, fd, 0, 0, 0, 0, 0);
    return 1;
}

struct fu_hook
{
    const char *name;
    WORD ordinal; // WSOCK32 imports these by ordinal (Winsock 1.1 numbers)
    void *hook;
    void **real;
};

void fast_udp_install(fu_log_fn log)
{
    HMODULE es = GetModuleHandleA("EngineServer.dll");
    HMODULE ntdll = GetModuleHandleA("ntdll.dll");
    UINT_PTR base = (UINT_PTR)es;
    IMAGE_NT_HEADERS *nt;
    IMAGE_DATA_DIRECTORY dir;
    IMAGE_IMPORT_DESCRIPTOR *imp;
    BOOL wow64 = FALSE;
    char buf[8];
    int patched = 0, i;
    struct fu_hook hooks[] = {
        {"socket", 23, hook_socket, (void **)&real_socket},
        {"ioctlsocket", 12, hook_ioctlsocket, (void **)&real_ioctlsocket},
        {"setsockopt", 21, hook_setsockopt, (void **)&real_setsockopt},
        {"bind", 2, hook_bind, (void **)&real_bind},
        {"getsockname", 6, hook_getsockname, (void **)&real_getsockname},
        {"recvfrom", 17, hook_recvfrom, (void **)&real_recvfrom},
        {"sendto", 20, hook_sendto, (void **)&real_sendto},
        {"select", 18, hook_select, (void **)&real_select},
        {"closesocket", 3, hook_closesocket, (void **)&real_closesocket},
    };
    const int nhooks = sizeof(hooks) / sizeof(hooks[0]);

    g_log = log;
    if (!es || !ntdll || !GetProcAddress(ntdll, "wine_get_version") ||
        !IsWow64Process(GetCurrentProcess(), &wow64) || !wow64)
    {
        return;
    }
    if (GetEnvironmentVariableA("FEAR_FAST_UDP", buf, sizeof(buf)) && buf[0] == '0')
    {
        log("fast udp: off (FEAR_FAST_UDP=0)");
        return;
    }
    real_wsasetlasterror = (fn_wsasetlasterror)GetProcAddress(GetModuleHandleA("wsock32.dll"), "WSASetLastError");
    if (!real_wsasetlasterror || !linux_syscalls_work())
    {
        log("fast udp: Linux system calls unavailable; EngineServer keeps Wine's sockets");
        return;
    }
    nt = (IMAGE_NT_HEADERS *)(base + ((IMAGE_DOS_HEADER *)base)->e_lfanew);
    dir = nt->OptionalHeader.DataDirectory[IMAGE_DIRECTORY_ENTRY_IMPORT];
    // Resolve every original first, then patch, so it is all or nothing.
    for (imp = (IMAGE_IMPORT_DESCRIPTOR *)(base + dir.VirtualAddress); imp->Name; imp++)
    {
        IMAGE_THUNK_DATA *thunk = (IMAGE_THUNK_DATA *)(base + imp->FirstThunk);
        IMAGE_THUNK_DATA *names = (IMAGE_THUNK_DATA *)(base + (imp->OriginalFirstThunk ? imp->OriginalFirstThunk : imp->FirstThunk));
        if (_stricmp((const char *)(base + imp->Name), "WSOCK32.dll") != 0)
        {
            continue;
        }
        for (; thunk->u1.Function; thunk++, names++)
        {
            int by_ordinal = (names->u1.Ordinal & IMAGE_ORDINAL_FLAG) != 0;
            for (i = 0; i < nhooks; i++)
            {
                int match = by_ordinal
                    ? IMAGE_ORDINAL(names->u1.Ordinal) == hooks[i].ordinal
                    : strcmp((const char *)((IMAGE_IMPORT_BY_NAME *)(base + names->u1.AddressOfData))->Name,
                             hooks[i].name) == 0;
                if (match && !*hooks[i].real)
                {
                    *hooks[i].real = (void *)thunk->u1.Function;
                }
            }
        }
    }
    for (i = 0; i < nhooks; i++)
    {
        if (!*hooks[i].real)
        {
            log("fast udp: EngineServer does not import %s; keeps Wine's sockets", hooks[i].name);
            return;
        }
    }
    for (imp = (IMAGE_IMPORT_DESCRIPTOR *)(base + dir.VirtualAddress); imp->Name; imp++)
    {
        IMAGE_THUNK_DATA *thunk = (IMAGE_THUNK_DATA *)(base + imp->FirstThunk);
        if (_stricmp((const char *)(base + imp->Name), "WSOCK32.dll") != 0)
        {
            continue;
        }
        for (; thunk->u1.Function; thunk++)
        {
            for (i = 0; i < nhooks; i++)
            {
                if ((void *)thunk->u1.Function == *hooks[i].real)
                {
                    DWORD old;
                    if (VirtualProtect(&thunk->u1.Function, sizeof(void *), PAGE_READWRITE, &old))
                    {
                        thunk->u1.Function = (UINT_PTR)hooks[i].hook;
                        VirtualProtect(&thunk->u1.Function, sizeof(void *), old, &old);
                        patched++;
                    }
                    break;
                }
            }
        }
    }
    log("fast udp: EngineServer UDP sockets use Linux system calls (%d imports redirected)", patched);
}
