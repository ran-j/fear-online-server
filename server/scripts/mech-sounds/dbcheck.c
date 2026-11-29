// Opens a .gamedb with the game's own GameDatabase.dll and prints what it
// resolves: the record count of every category, whether the named Sound
// records are found, and the target of every record link read through the
// attribute names in the given list. Run it on the old and the new file: the
// output must be the same apart from the added records.
// usage: dbcheck <folder with GameDatabase.dll and LTMemory.dll> <file.gamedb> <attribute names file> [record ...]
#include <windows.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

// IDatabaseMgr slots (GameDatabase.dll build of the client, vtable 0x100246F8).
#define SLOT_OPEN 2              // (name, stream) -> database
#define SLOT_NUM_CATEGORIES 9    // (database)
#define SLOT_CATEGORY_BY_INDEX 10 // (database, index)
#define SLOT_CATEGORY_NAME 13    // (category)
#define SLOT_RECORD_IN 17        // (category, name)
#define SLOT_NUM_RECORDS 18      // (category)
#define SLOT_RECORD_BY_INDEX 19  // (category, index)
#define SLOT_RECORD_PARENT 20    // (record) -> category
#define SLOT_RECORD_NAME 22      // (record)
#define SLOT_RECORD_LINK 62      // (record, attribute, index, default)

static FILE *g_file;

// ILTInStream: the loader only calls Read (slot 1), 0 = read it all.
static int __fastcall stream_read(void *self, void *edx, void *buffer, unsigned int size)
{
    (void)self;
    (void)edx;
    return fread(buffer, 1, size, g_file) == size ? 0 : 1;
}

static void __fastcall stream_other(void *self, void *edx)
{
    (void)self;
    (void)edx;
    printf("UNEXPECTED stream call\n");
    fflush(stdout);
    ExitProcess(7);
}

typedef void *(__fastcall *fn1)(void *self, void *edx, void *a);
typedef void *(__fastcall *fn2)(void *self, void *edx, void *a, void *b);
typedef void *(__fastcall *fn4)(void *self, void *edx, void *a, void *b, void *c, void *d);

int main(int argc, char **argv)
{
    static void *stream_vt[16];
    static void **stream = stream_vt;
    static char names[400][64];
    int name_count = 0, i, found_links = 0;
    HMODULE dll;
    void **mgr, **vt, *db;
    void *(__cdecl *get)(void);
    FILE *list;
    unsigned int categories, c;

    if (argc < 4)
    {
        printf("usage: dbcheck <dll folder> <file.gamedb> <attribute names> [record ...]\n");
        return 9;
    }
    SetDllDirectoryA(argv[1]);
    SetCurrentDirectoryA(argv[1]);
    dll = LoadLibraryA("GameDatabase.dll");
    if (!dll)
    {
        printf("GameDatabase.dll did not load: %lu\n", GetLastError());
        return 8;
    }
    get = (void *(__cdecl *)(void))GetProcAddress(dll, "?LTGetIDatabaseMgr@@YAPAVIDatabaseMgr@@XZ");
    mgr = (void **)get();
    vt = (void **)*mgr;
    for (i = 0; i < 16; ++i)
    {
        stream_vt[i] = (void *)stream_other;
    }
    stream_vt[1] = (void *)stream_read;
    g_file = fopen(argv[2], "rb");
    list = fopen(argv[3], "r");
    if (!g_file || !list)
    {
        printf("cannot open the input files\n");
        return 6;
    }
    while (name_count < 400 && fscanf(list, "%63s", names[name_count]) == 1)
    {
        ++name_count;
    }
    db = ((fn2)vt[SLOT_OPEN])(mgr, NULL, "check.gamedb", &stream);
    if (!db)
    {
        printf("OPEN FAILED\n");
        return 5;
    }
    categories = (unsigned int)((fn1)vt[SLOT_NUM_CATEGORIES])(mgr, NULL, db);
    printf("opened: %u categories\n", categories);
    for (c = 0; c < categories; ++c)
    {
        void *cat = ((fn2)vt[SLOT_CATEGORY_BY_INDEX])(mgr, NULL, db, (void *)c);
        const char *cat_name = (const char *)((fn1)vt[SLOT_CATEGORY_NAME])(mgr, NULL, cat);
        unsigned int records = (unsigned int)((fn1)vt[SLOT_NUM_RECORDS])(mgr, NULL, cat), r;
        int n;
        if (strcmp(cat_name, "Sound/Sound") == 0)
        {
            for (i = 4; i < argc; ++i)
            {
                void *rec = ((fn2)vt[SLOT_RECORD_IN])(mgr, NULL, cat, argv[i]);
                printf("record %s: %s\n", argv[i], rec ? (const char *)((fn1)vt[SLOT_RECORD_NAME])(mgr, NULL, rec) : "NOT FOUND");
            }
        }
        else
        {
            printf("category %s: %u records\n", cat_name, records);
        }
        for (r = 0; r < records; ++r)
        {
            void *rec = ((fn2)vt[SLOT_RECORD_BY_INDEX])(mgr, NULL, cat, (void *)r);
            const char *rec_name = (const char *)((fn1)vt[SLOT_RECORD_NAME])(mgr, NULL, rec);
            // Every record must be found again by its own name (hash order intact).
            if (((fn2)vt[SLOT_RECORD_IN])(mgr, NULL, cat, (void *)rec_name) == NULL)
            {
                printf("LOOKUP FAILS: %s / %s\n", cat_name, rec_name);
            }
            for (n = 0; n < name_count; ++n)
            {
                int k;
                for (k = 0; k < 4; ++k)
                {
                    void *link = ((fn4)vt[SLOT_RECORD_LINK])(mgr, NULL, rec, names[n], (void *)k, NULL);
                    void *link_cat;
                    if (!link)
                    {
                        break;
                    }
                    link_cat = ((fn1)vt[SLOT_RECORD_PARENT])(mgr, NULL, link);
                    printf("link %s / %s . %s[%d] -> %s / %s\n", cat_name, rec_name, names[n], k,
                           (const char *)((fn1)vt[SLOT_CATEGORY_NAME])(mgr, NULL, link_cat),
                           (const char *)((fn1)vt[SLOT_RECORD_NAME])(mgr, NULL, link));
                    ++found_links;
                }
            }
        }
    }
    printf("done: %d link(s)\n", found_links);
    return 0;
}
