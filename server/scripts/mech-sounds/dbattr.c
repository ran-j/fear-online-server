// Prints one attribute of every record of a category, read through the
// game's own GameDatabase.dll (so types and defaults are the game's).
// usage: dbattr <folder with GameDatabase.dll and LTMemory.dll> <file.gamedb> <category> <b|i|s> <attribute> [attribute ...]
#include <windows.h>
#include <stdio.h>
#include <string.h>

#define SLOT_OPEN 2
#define SLOT_CATEGORY 8          // (database, name)
#define SLOT_NUM_RECORDS 18      // (category)
#define SLOT_RECORD_BY_INDEX 19  // (category, index)
#define SLOT_RECORD_NAME 22      // (record)
#define SLOT_INT 38              // (record, attribute, index, default)
#define SLOT_STRING 44           // (record, attribute, index, default)
#define SLOT_BOOL 59             // (record, attribute, index, default)

static FILE *g_file;

static int __fastcall stream_read(void *self, void *edx, void *buffer, unsigned int size)
{
    (void)self;
    (void)edx;
    return fread(buffer, 1, size, g_file) == size ? 0 : 1;
}

typedef void *(__fastcall *fn1)(void *self, void *edx, void *a);
typedef void *(__fastcall *fn2)(void *self, void *edx, void *a, void *b);
typedef void *(__fastcall *fn4)(void *self, void *edx, void *a, void *b, void *c, void *d);

int main(int argc, char **argv)
{
    static void *stream_vt[16];
    static void **stream = stream_vt;
    HMODULE dll;
    void **mgr, **vt, *db, *cat;
    void *(__cdecl *get)(void);
    unsigned int records, r;
    int i;
    if (argc < 6)
    {
        printf("usage: dbattr <dll folder> <file.gamedb> <category> <b|i|s> <attribute> ...\n");
        return 9;
    }
    SetDllDirectoryA(argv[1]);
    SetCurrentDirectoryA(argv[1]);
    dll = LoadLibraryA("GameDatabase.dll");
    if (!dll)
    {
        return 8;
    }
    get = (void *(__cdecl *)(void))GetProcAddress(dll, "?LTGetIDatabaseMgr@@YAPAVIDatabaseMgr@@XZ");
    mgr = (void **)get();
    vt = (void **)*mgr;
    for (i = 0; i < 16; ++i)
    {
        stream_vt[i] = (void *)stream_read;
    }
    g_file = fopen(argv[2], "rb");
    if (!g_file)
    {
        return 6;
    }
    db = ((fn2)vt[SLOT_OPEN])(mgr, NULL, "attr.gamedb", &stream);
    cat = db ? ((fn2)vt[SLOT_CATEGORY])(mgr, NULL, db, argv[3]) : NULL;
    if (!cat)
    {
        printf("no such category\n");
        return 5;
    }
    records = (unsigned int)((fn1)vt[SLOT_NUM_RECORDS])(mgr, NULL, cat);
    for (r = 0; r < records; ++r)
    {
        void *rec = ((fn2)vt[SLOT_RECORD_BY_INDEX])(mgr, NULL, cat, (void *)r);
        printf("%s", (const char *)((fn1)vt[SLOT_RECORD_NAME])(mgr, NULL, rec));
        for (i = 5; i < argc; ++i)
        {
            if (argv[4][0] == 'b')
            {
                printf("\t%s=%u", argv[i], (unsigned int)((fn4)vt[SLOT_BOOL])(mgr, NULL, rec, argv[i], 0, 0) & 0xFF);
            }
            else if (argv[4][0] == 'i')
            {
                printf("\t%s=%d", argv[i], (int)((fn4)vt[SLOT_INT])(mgr, NULL, rec, argv[i], 0, 0));
            }
            else
            {
                const char *text = (const char *)((fn4)vt[SLOT_STRING])(mgr, NULL, rec, argv[i], 0, "");
                printf("\t%s=%s", argv[i], text ? text : "");
            }
        }
        printf("\n");
    }
    return 0;
}
