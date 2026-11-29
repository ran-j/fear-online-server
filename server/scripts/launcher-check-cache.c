#define WIN32_LEAN_AND_MEAN
#define _WIN32_WINNT 0x0602
#include <windows.h>
#include <wincrypt.h>
#include <winioctl.h>
#include <stdint.h>
#include <string.h>
#include <wchar.h>

#define SLOT_COUNT 16384
#define CACHE_VERSION 1

typedef struct {
    uint64_t file_id;
    uint64_t journal_id;
    uint64_t usn;
    int64_t size;
    int64_t created;
    int64_t written;
    int64_t changed;
    DWORD volume;
    DWORD reserved;
} FileIdentity;

typedef struct {
    FileIdentity file;
    BYTE digest[16];
} Entry;

typedef struct {
    DWORD serial;
    uint64_t journal_id;
} Volume;

static Entry entries[SLOT_COUNT];
static Volume volumes[8];
static size_t volume_count;
static volatile LONG owner_thread;
static BOOL forced_scan;
static BOOL wine;
static BOOL changed_cache;
static WCHAR directory[MAX_PATH];
static WCHAR cache_path[MAX_PATH];
static HANDLE pending_file;
static FileIdentity pending_identity;

static Entry *find_entry(const FileIdentity *file) {
    uint64_t hash = (file->file_id ^ ((uint64_t)file->volume << 32)) * UINT64_C(0x9e3779b97f4a7c15);
    size_t slot = (size_t)(hash >> 50);
    for (size_t checked = 0; checked < SLOT_COUNT; ++checked) {
        Entry *entry = &entries[slot];
        if (!entry->file.file_id ||
            (entry->file.file_id == file->file_id && entry->file.volume == file->volume))
            return entry;
        slot = (slot + 1) % SLOT_COUNT;
    }
    return NULL;
}

static uint64_t find_journal(HANDLE file, DWORD serial) {
    for (size_t index = 0; index < volume_count; ++index)
        if (volumes[index].serial == serial) return volumes[index].journal_id;
    if (volume_count == ARRAYSIZE(volumes)) return 0;

    Volume *cached = &volumes[volume_count++];
    cached->serial = serial;
    cached->journal_id = 0;
    WCHAR path[512];
    DWORD len = GetFinalPathNameByHandleW(file, path, ARRAYSIZE(path), VOLUME_NAME_GUID | FILE_NAME_OPENED);
    if (len < 12 || len >= ARRAYSIZE(path) || wcsncmp(path, L"\\\\?\\Volume{", 11) != 0) return 0;
    WCHAR *end = wcschr(path + 11, L'\\');
    if (!end) return 0;
    *end = 0;
    HANDLE volume = CreateFileW(path, GENERIC_READ, FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE,
        NULL, OPEN_EXISTING, 0, NULL);
    if (volume == INVALID_HANDLE_VALUE) return 0;

    USN_JOURNAL_DATA_V0 journal;
    DWORD size = 0;
    if (DeviceIoControl(volume, FSCTL_QUERY_USN_JOURNAL, NULL, 0, &journal, sizeof journal, &size, NULL) &&
        size >= sizeof journal)
        cached->journal_id = journal.UsnJournalID;
    CloseHandle(volume);
    return cached->journal_id;
}

static BOOL identify(HANDLE file, FileIdentity *identity) {
    BY_HANDLE_FILE_INFORMATION file_info;
    FILE_BASIC_INFO basic;
    if (!GetFileInformationByHandle(file, &file_info) ||
        !GetFileInformationByHandleEx(file, FileBasicInfo, &basic, sizeof basic) ||
        (basic.FileAttributes & (FILE_ATTRIBUTE_DIRECTORY | FILE_ATTRIBUTE_REPARSE_POINT)) ||
        basic.ChangeTime.QuadPart <= 0)
        return FALSE;

    memset(identity, 0, sizeof *identity);
    identity->volume = file_info.dwVolumeSerialNumber;
    identity->file_id = ((uint64_t)file_info.nFileIndexHigh << 32) | file_info.nFileIndexLow;
    identity->size = ((uint64_t)file_info.nFileSizeHigh << 32) | file_info.nFileSizeLow;
    identity->created = basic.CreationTime.QuadPart;
    identity->written = basic.LastWriteTime.QuadPart;
    identity->changed = basic.ChangeTime.QuadPart;
    if (!identity->file_id) return FALSE;

    // Wine reports POSIX ctime, including content changes and mtime resets.
    // A coarse or unavailable change time gets a full scan.
    if (wine) return identity->changed % 10000000 != 0;

    identity->journal_id = find_journal(file, identity->volume);
    if (!identity->journal_id) return FALSE;
    READ_FILE_USN_DATA version = {2, 2};
    union {
        USN_RECORD_V2 record;
        BYTE storage[1024];
    } result;
    DWORD size = 0;
    if (!DeviceIoControl(file, FSCTL_READ_FILE_USN_DATA, &version, sizeof version,
            &result, sizeof result, &size, NULL) || size < (DWORD)FIELD_OFFSET(USN_RECORD_V2, FileName) ||
        result.record.MajorVersion != 2 || result.record.Usn <= 0 ||
        result.record.FileReferenceNumber != identity->file_id)
        return FALSE;
    identity->usn = result.record.Usn;
    return TRUE;
}

static void load_entries(void) {
    HANDLE file = CreateFileW(cache_path, GENERIC_READ, FILE_SHARE_READ | FILE_SHARE_DELETE,
        NULL, OPEN_EXISTING, FILE_FLAG_SEQUENTIAL_SCAN, NULL);
    if (file == INVALID_HANDLE_VALUE) return;
    DWORD size = GetFileSize(file, NULL);
    BYTE *encrypted = NULL;
    if (size > 0 && size <= sizeof entries + 65536)
        encrypted = HeapAlloc(GetProcessHeap(), 0, size);
    DWORD read = 0;
    if (encrypted && ReadFile(file, encrypted, size, &read, NULL) && read == size) {
        DATA_BLOB input = {size, encrypted}, output = {0};
        if (CryptUnprotectData(&input, NULL, NULL, NULL, NULL, CRYPTPROTECT_UI_FORBIDDEN, &output)) {
            DWORD version = 0;
            if (output.cbData == sizeof entries + sizeof version) {
                memcpy(&version, output.pbData, sizeof version);
                if (version == CACHE_VERSION) memcpy(entries, output.pbData + sizeof version, sizeof entries);
            }
            LocalFree(output.pbData);
        }
    }
    if (encrypted) HeapFree(GetProcessHeap(), 0, encrypted);
    CloseHandle(file);
}

static void save_entries(void) {
    const DWORD size = sizeof entries + sizeof(DWORD);
    BYTE *plain = HeapAlloc(GetProcessHeap(), 0, size);
    if (!plain) return;
    const DWORD version = CACHE_VERSION;
    memcpy(plain, &version, sizeof version);
    memcpy(plain + sizeof version, entries, sizeof entries);
    DATA_BLOB input = {size, plain}, output = {0};
    if (CryptProtectData(&input, L"FEAR Online launcher checks", NULL, NULL, NULL,
            CRYPTPROTECT_UI_FORBIDDEN, &output)) {
        WCHAR temp[MAX_PATH];
        if (GetTempFileNameW(directory, L"foc", 0, temp)) {
            HANDLE file = CreateFileW(temp, GENERIC_WRITE, 0, NULL, TRUNCATE_EXISTING, 0, NULL);
            if (file != INVALID_HANDLE_VALUE) {
                DWORD written = 0;
                BOOL complete = WriteFile(file, output.pbData, output.cbData, &written, NULL) && written == output.cbData;
                CloseHandle(file);
                if (complete && MoveFileExW(temp, cache_path, MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH))
                    temp[0] = 0;
            }
            if (temp[0]) DeleteFileW(temp);
        }
        LocalFree(output.pbData);
    }
    HeapFree(GetProcessHeap(), 0, plain);
}

static void begin_scan(BOOL force) {
    if (InterlockedCompareExchange(&owner_thread, (LONG)GetCurrentThreadId(), 0) != 0) return;
    DWORD len = GetEnvironmentVariableW(L"LOCALAPPDATA", directory, ARRAYSIZE(directory));
    if (!len || len >= ARRAYSIZE(directory) - 48) {
        InterlockedExchange(&owner_thread, 0);
        return;
    }
    wcscat_s(directory, ARRAYSIZE(directory), L"\\FEAROnline");
    if (!CreateDirectoryW(directory, NULL) && GetLastError() != ERROR_ALREADY_EXISTS) {
        InterlockedExchange(&owner_thread, 0);
        return;
    }

    swprintf_s(cache_path, ARRAYSIZE(cache_path), L"%ls\\LauncherChecks.dat", directory);
    forced_scan = force;
    wine = GetProcAddress(GetModuleHandleW(L"ntdll.dll"), "wine_get_version") != NULL;
    changed_cache = FALSE;
    volume_count = 0;
    pending_file = NULL;
    memset(entries, 0, sizeof entries);
    load_entries();
}

#pragma comment(linker, "/EXPORT:LauncherCheck=_LauncherCheck@16")

// Calls occur on the launcher's manifest worker. The caller always retains
// responsibility for opening the file and comparing the digest to its manifest.
BOOL WINAPI LauncherCheck(DWORD action, HANDLE file, BYTE *digest, BOOL force) {
    if (action == 0) {
        begin_scan(force);
        return FALSE;
    }
    if ((DWORD)owner_thread != GetCurrentThreadId()) return FALSE;
    if (action == 3) {
        if (changed_cache) save_entries();
        InterlockedExchange(&owner_thread, 0);
        return FALSE;
    }
    if (action == 1) {
        pending_file = NULL;
        if (!identify(file, &pending_identity)) return FALSE;
        pending_file = file;
        Entry *entry = find_entry(&pending_identity);
        if (forced_scan || !entry || memcmp(&entry->file, &pending_identity, sizeof pending_identity) != 0)
            return FALSE;
        memcpy(digest, entry->digest, sizeof entry->digest);
        pending_file = NULL;
        return TRUE;
    }
    if (action == 2 && pending_file == file) {
        FileIdentity after;
        if (identify(file, &after) && memcmp(&after, &pending_identity, sizeof after) == 0) {
            Entry *entry = find_entry(&after);
            if (entry && (memcmp(&entry->file, &after, sizeof after) != 0 ||
                    memcmp(entry->digest, digest, sizeof entry->digest) != 0)) {
                entry->file = after;
                memcpy(entry->digest, digest, sizeof entry->digest);
                changed_cache = TRUE;
            }
        }
        pending_file = NULL;
    }
    return FALSE;
}
