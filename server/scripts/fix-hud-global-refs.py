# Rewrites `_global.HUD` class-package reads in an AS2 GFX movie back to the
# bare `HUD` lookup the original compiler emitted, without moving a byte.
#
# In this game `_global.HUD` is only an empty placeholder: the class setup code
# attaches every HUD class through the bare name, which resolves to the movie
# clip `_root.HUD`. Recompiled functions that read `_global.HUD.<Class>` get
# undefined (empty Tab board in every mode; endless seat loop in the FFA board).
#
#   A)  Push ..., '_global' ; GetVariable ; Push 'HUD' ; GetMember
#   ->  Push ..., 'HUD'     ; GetVariable ; Push 'HUD' ; Pop
#   B)  Push ..., rG, 'HUD' ; GetMember              (rG = preloaded _global)
#   ->  Push ..., 'HUD'     ; GetVariable ; PushDuplicate ; Pop
#
# usage: fix_hud_refs.py in.gfx out.gfx
import struct, sys

d = bytearray(open(sys.argv[1], 'rb').read())
assert d[:3] in (b'GFX', b'FWS'), 'compressed movies are not handled'
orig = bytes(d)
PRELOAD = [('this', 0), ('arguments', 2), ('super', 4), ('_root', 6), ('_parent', 7), ('_global', 8)]


def push_values(body):
    """[(type, offset, size, value)] of a Push action body."""
    out, k = [], 0
    while k < len(body):
        t = body[k]
        if t == 0:
            j = body.index(b'\0', k + 1); out.append((t, k, j + 1 - k, body[k + 1:j].decode('latin1')))
        elif t == 1: out.append((t, k, 5, None))
        elif t in (2, 3): out.append((t, k, 1, None))
        elif t == 4: out.append((t, k, 2, body[k + 1]))
        elif t == 5: out.append((t, k, 2, body[k + 1]))
        elif t == 6: out.append((t, k, 9, None))
        elif t == 7: out.append((t, k, 5, None))
        elif t == 8: out.append((t, k, 2, body[k + 1]))
        elif t == 9: out.append((t, k, 3, struct.unpack_from('<H', body, k + 1)[0]))
        else: raise ValueError('push type %d' % t)
        k += out[-1][2]
    return out


sites, targets, edits = [], set(), []


def walk(start, end):
    pool, funcs, i = [], [], start
    acts = []  # (addr, op, body_start, body_len)
    while i < end:
        at, op = i, d[i]; i += 1
        ln = 0
        if op >= 0x80:
            ln = struct.unpack_from('<H', d, i)[0]; i += 2
        body = bytes(d[i:i + ln])
        funcs = [f for f in funcs if f[0] > at]
        if op == 0x88:
            n = struct.unpack_from('<H', body, 0)[0]; k = 2; pool = []
            for _ in range(n):
                j = body.index(b'\0', k); pool.append(body[k:j].decode('latin1')); k = j + 1
        elif op in (0x99, 0x9D):
            targets.add(i + ln + struct.unpack_from('<h', body, 0)[0])
        elif op == 0x8E:
            j = body.index(b'\0'); k = j + 1
            nparams, regcount, flags = struct.unpack_from('<HBH', body, k); k += 5
            params = set()
            for _ in range(nparams):
                params.add(body[k]); k = body.index(b'\0', k + 1) + 1
            size = struct.unpack_from('<H', body, k)[0]
            reg, r = {}, 1
            for nm, bit in PRELOAD:
                if flags >> bit & 1:
                    reg[r] = nm; r += 1
            funcs.append((i + ln + size, reg, params))
        elif op == 0x9B:
            j = body.index(b'\0'); k = j + 1
            n = struct.unpack_from('<H', body, k)[0]; k += 2
            for _ in range(n): k = body.index(b'\0', k) + 1
            funcs.append((i + ln + struct.unpack_from('<H', body, k)[0], {}, set()))
        acts.append((at, op, i, ln, list(pool), funcs[-1] if funcs else None))
        i += ln
    def const(a, v):  # value -> string for constant refs
        return a[4][v[3]] if v[0] in (8, 9) and v[3] < len(a[4]) else (v[3] if v[0] == 0 else None)
    for n, a in enumerate(acts):
        if a[1] != 0x96 or n + 1 >= len(acts): continue
        vals = push_values(bytes(d[a[2]:a[2] + a[3]]))
        nxt = acts[n + 1]
        # A
        # Only where the recompile diverged from the original: inside a function,
        # or the class-end ASSetPropFlags(...prototype, null, 1) call (Push 1, null, '_global').
        # The original's own block-level reads (`if (!_global.HUD)`, `implements`) stay.
        if const(a, vals[-1]) == '_global' and nxt[1] == 0x1C and n + 3 < len(acts) and (a[5] or (len(vals) == 3 and vals[1][0] == 2)):
            p2, gm = acts[n + 2], acts[n + 3]
            if p2[1] == 0x96 and gm[1] == 0x4E:
                v2 = push_values(bytes(d[p2[2]:p2[2] + p2[3]]))
                if len(v2) == 1 and const(p2, v2[0]) == 'HUD':
                    last, hud = vals[-1], v2[0]
                    if last[0] != hud[0]:
                        raise SystemExit('site %#x: constant widths differ' % a[0])
                    sites.append(('A', a[0], gm[0] + 1))
                    edits.append((a[2] + last[1], bytes(d[p2[2] + hud[1]:p2[2] + hud[1] + hud[2]])))
                    edits.append((gm[0], b'\x17'))
        # B
        if len(vals) >= 2 and const(a, vals[-1]) == 'HUD' and vals[-2][0] == 4 and nxt[1] == 0x4E and a[5]:
            reg = vals[-2][3]
            if a[5][1].get(reg) == '_global' and reg not in a[5][2]:
                keep = bytes(d[a[2]:a[2] + vals[-2][1]]) + bytes(d[a[2] + vals[-1][1]:a[2] + a[3]])
                new = b'\x96' + struct.pack('<H', len(keep)) + keep + b'\x1c\x4c\x17'
                assert len(new) == 3 + a[3] + 1
                sites.append(('B', a[0], nxt[0] + 1))
                edits.append((a[0], new))


pos = 8; nbits = d[pos] >> 3; pos += (5 + 4 * nbits + 7) // 8 + 4


def tags(pos, end):
    while pos < end:
        h = struct.unpack_from('<H', d, pos)[0]; pos += 2
        code, ln = h >> 6, h & 0x3f
        if ln == 0x3f:
            ln = struct.unpack_from('<I', d, pos)[0]; pos += 4
        if code == 12: walk(pos, pos + ln)
        elif code == 59: walk(pos + 2, pos + ln)
        elif code == 39: tags(pos + 4, pos + ln)
        pos += ln


tags(pos, len(d))
for kind, s, e in sites:
    inside = [t for t in targets if s < t < e]
    if inside:
        raise SystemExit('site %#x: a branch lands inside it at %s' % (s, [hex(t) for t in inside]))
for off, data in edits:
    d[off:off + len(data)] = data
assert len(d) == len(orig)
open(sys.argv[2], 'wb').write(d)
changed = sum(1 for a, b in zip(orig, d) if a != b)
print('sites: A=%d B=%d, bytes changed: %d, size unchanged: %d' % (
    sum(1 for s in sites if s[0] == 'A'), sum(1 for s in sites if s[0] == 'B'), changed, len(d)))
for kind, s, e in sites: print('  %s at %#x' % (kind, s))
