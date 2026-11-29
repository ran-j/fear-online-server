// Loads a DLL (GameClient.dll) from its folder and frees it again, which
// runs the DLL's static constructors and destructors the way a clean engine
// quit does. Every access violation on the way is printed with the module
// and offset it happened at, and the code addresses found on the stack.
#include <windows.h>
#include <stdio.h>
#include <string.h>

static const char *base_name(HMODULE module, char *buffer)
{
    char *slash;
    buffer[0] = '?';
    buffer[1] = 0;
    if (module)
    {
        GetModuleFileNameA(module, buffer, MAX_PATH);
    }
    slash = strrchr(buffer, '\\');
    return slash ? slash + 1 : buffer;
}

static HMODULE code_module(DWORD address)
{
    MEMORY_BASIC_INFORMATION info;
    if (address < 0x10000 || !VirtualQuery((void *)address, &info, sizeof info) || info.Type != MEM_IMAGE)
    {
        return NULL;
    }
    if (!(info.Protect & (PAGE_EXECUTE | PAGE_EXECUTE_READ | PAGE_EXECUTE_READWRITE | PAGE_EXECUTE_WRITECOPY)))
    {
        return NULL;
    }
    return (HMODULE)info.AllocationBase;
}

static LONG CALLBACK seen(EXCEPTION_POINTERS *x)
{
    DWORD code = x->ExceptionRecord->ExceptionCode;
    char name[MAX_PATH];
    if (code == EXCEPTION_ACCESS_VIOLATION || code == 0xC0000374 || code == 0xC0000409)
    {
        DWORD at = (DWORD)x->ExceptionRecord->ExceptionAddress;
        HMODULE module = code_module(at);
        DWORD *sp = (DWORD *)x->ContextRecord->Esp;
        int i, shown = 0;
        printf("EXCEPTION %08lx at %08lx = %s+0x%lx", code, at, base_name(module, name), at - (DWORD)module);
        if (code == EXCEPTION_ACCESS_VIOLATION)
        {
            printf(" (access type %lu, address %08lx)", (unsigned long)x->ExceptionRecord->ExceptionInformation[0],
                   (unsigned long)x->ExceptionRecord->ExceptionInformation[1]);
        }
        printf("\n");
        for (i = 0; i < 600 && shown < 16; ++i)
        {
            MEMORY_BASIC_INFORMATION info;
            HMODULE m;
            if (!VirtualQuery(sp + i, &info, sizeof info) || info.State != MEM_COMMIT)
            {
                break;
            }
            m = code_module(sp[i]);
            if (m)
            {
                printf("  stack+%03x: %s+0x%lx\n", i * 4, base_name(m, name), sp[i] - (DWORD)m);
                ++shown;
            }
        }
        fflush(stdout);
    }
    return EXCEPTION_CONTINUE_SEARCH;
}

int main(int argc, char **argv)
{
    HMODULE module;
    BOOL freed;
    if (argc < 3)
    {
        printf("usage: unload <folder> <dll>\n");
        return 9;
    }
    SetErrorMode(SEM_FAILCRITICALERRORS | SEM_NOGPFAULTERRORBOX | SEM_NOOPENFILEERRORBOX);
    SetCurrentDirectoryA(argv[1]);
    SetDllDirectoryA(argv[1]);
    AddVectoredExceptionHandler(1, seen);
    module = LoadLibraryA(argv[2]);
    if (!module)
    {
        printf("LOAD FAILED %lu\n", GetLastError());
        return 8;
    }
    printf("LOADED at %p\n", (void *)module);
    fflush(stdout);
    freed = FreeLibrary(module);
    printf("UNLOADED %d, still mapped: %s\n", freed, GetModuleHandleA(argv[2]) ? "yes" : "no");
    return 0;
}
