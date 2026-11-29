import struct, sys
d = open(sys.argv[1], 'rb').read()
sig, ver, n, rva = struct.unpack_from('<4sIII', d, 0)
streams = {}
for i in range(n):
    t, size, r = struct.unpack_from('<III', d, rva + 12 * i)
    streams.setdefault(t, (size, r))
mods = []
if 4 in streams:
    size, r = streams[4]
    cnt, = struct.unpack_from('<I', d, r)
    for i in range(cnt):
        o = r + 4 + 108 * i
        base, sz = struct.unpack_from('<QI', d, o)
        nr, = struct.unpack_from('<I', d, o + 20)
        ln, = struct.unpack_from('<I', d, nr)
        mods.append((base, sz, d[nr + 4:nr + 4 + ln].decode('utf-16-le').rsplit(chr(92), 1)[-1]))
def where(a):
    for b, s, nm in mods:
        if b <= a < b + s: return '%s+%x' % (nm, a - b)
    return hex(a)
if 6 in streams:
    size, r = streams[6]
    tid, = struct.unpack_from('<I', d, r)
    code, flags, rec, addr, np_ = struct.unpack_from('<IIQQI', d, r + 8)
    params = struct.unpack_from('<15Q', d, r + 8 + 32)[:np_]
    print('thread', tid, 'code %08x' % code, 'at', where(addr), 'params', [hex(p) for p in params])
    csize, crva = struct.unpack_from('<II', d, r + 8 + 152)
    ctx = d[crva:crva + csize]
    # x86 CONTEXT: edi esi ebx edx ecx eax at 0x9C.., ebp eip segcs eflags esp at 0xB4..
    edi, esi, ebx, edx, ecx, eax, ebp, eip, cs, efl, esp = struct.unpack_from('<11I', ctx, 0x9C)
    print('eax %08x ebx %08x ecx %08x edx %08x esi %08x edi %08x ebp %08x esp %08x eip %s' % (eax, ebx, ecx, edx, esi, edi, ebp, esp, where(eip)))
    # stack scan: memory list stream 5
    if 5 in streams:
        size, r = streams[5]
        cnt, = struct.unpack_from('<I', d, r)
        for i in range(cnt):
            start, dsz, drva = struct.unpack_from('<QII', d, r + 4 + 16 * i)
            if start <= esp < start + dsz:
                mem = d[drva:drva + dsz]
                off = esp - start
                hits = []
                for k in range(off, min(len(mem), off + 4096), 4):
                    v, = struct.unpack_from('<I', mem, k)
                    w = where(v)
                    if '+' in w and any(x in w for x in ('Engine', 'Game', 'ZNetwork', 'Client', 'LTMem')): hits.append(w)
                print('stack:', ' '.join(hits[:40]))
print('mem streams', list(streams))
