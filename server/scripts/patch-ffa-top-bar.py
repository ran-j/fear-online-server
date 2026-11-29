# Free for All top bar: replace the "K / D / A  k / d / a" label with the
# leader's score ("1st: 9"), in place and without moving a byte.
#
# RefreshFreeForAllScoreBar ends with
#     var text = "K / D / A  " + (player == null ? "0 / 0 / 0" : k + " / " + d + " / " + a);
#     if (label.text != text) label.text = text;
# Both statements are swapped for
#     var text = 0;
#     for (r0 in this.m_aFreeForAllPlayers) {
#         r0 = this.m_aFreeForAllPlayers[r0].m_nKills;
#         if (r0 > text) text = r0;
#     }
#     label.text = "1st: " + text;
# using only names already in the block's constant pool. The bytes left over
# hold a string that is pushed and dropped.
#
# usage: hud_leader.py in.gfx out.gfx
import struct, sys

d = bytearray(open(sys.argv[1], 'rb').read())
assert d[:3] in (b'GFX', b'FWS'), 'compressed movies are not handled'
orig = bytes(d)
LABEL = '1st: '


def push_values(body, pool):
    out, k = [], 0
    while k < len(body):
        t = body[k]
        if t == 0:
            j = body.index(b'\0', k + 1); out.append(body[k + 1:j].decode('latin1')); k = j + 1
        elif t == 1: out.append(('float',)); k += 5
        elif t == 2: out.append(None); k += 1
        elif t == 3: out.append(('undefined',)); k += 1
        elif t == 4: out.append(('reg', body[k + 1])); k += 2
        elif t == 5: out.append(bool(body[k + 1])); k += 2
        elif t == 6: out.append(('double',)); k += 9
        elif t == 7: out.append(struct.unpack_from('<i', body, k + 1)[0]); k += 5
        elif t == 8: out.append(pool[body[k + 1]]); k += 2
        elif t == 9: out.append(pool[struct.unpack_from('<H', body, k + 1)[0]]); k += 3
        else: raise ValueError('push type %d' % t)
    return out


def walk(start, end):
    """[(addr, op, body_start, body_len, pool, function)] plus branch targets."""
    acts, targets, pool, funcs, i = [], set(), [], [], start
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
            for _ in range(nparams):
                k = body.index(b'\0', k + 1) + 1
            funcs.append((i + ln + struct.unpack_from('<H', body, k)[0], regcount))
        elif op == 0x9B:
            j = body.index(b'\0'); k = j + 1
            n = struct.unpack_from('<H', body, k)[0]; k += 2
            for _ in range(n): k = body.index(b'\0', k) + 1
            funcs.append((i + ln + struct.unpack_from('<H', body, k)[0], 4))
        acts.append((at, op, i, ln, pool, funcs[-1] if funcs else None))
        i += ln
    return acts, targets


def const(pool, name):
    idx = pool.index(name)
    return bytes([8, idx]) if idx < 256 else b'\x09' + struct.pack('<H', idx)


def push(*items):
    body = b''.join(items)
    return b'\x96' + struct.pack('<H', len(body)) + body


REG0, REG1, NULL, ZERO = b'\x04\x00', b'\x04\x01', b'\x02', b'\x07\x00\x00\x00\x00'
GETMEMBER, GETVAR, SETVAR, ADD2, EQUALS2, GREATER, NOT, ENUM2 = b'\x4e', b'\x1c', b'\x1d', b'\x47', b'\x49', b'\x67', b'\x12', b'\x55'
DEFINELOCAL, SETMEMBER, POP = b'\x3c', b'\x4f', b'\x17'
STORE0 = b'\x87\x01\x00\x00'


def branch(op, delta):
    return bytes([op]) + b'\x02\x00' + struct.pack('<h', delta)


def build(pool, size):
    players, kills_m, text, label = (const(pool, n) for n in ('m_aFreeForAllPlayers', 'm_nKills', 'text', 'label'))
    init = push(text, ZERO) + DEFINELOCAL                    # var text = 0
    head = push(REG1, players) + GETMEMBER + ENUM2
    test = STORE0 + push(NULL) + EQUALS2                     # + If -> done
    value = push(REG1, players) + GETMEMBER + push(REG0) + GETMEMBER + push(kills_m) + GETMEMBER
    compare = STORE0 + push(text) + GETVAR + GREATER + NOT   # + If -> loop
    keep = push(text, REG0) + SETVAR                         # + Jump -> loop
    body_len = len(test) + 5 + len(value) + len(compare) + 5 + len(keep) + 5
    loop = test + branch(0x9D, body_len - len(test) - 5) + value + compare
    loop += branch(0x9D, -(len(loop) + 5))
    loop += keep
    loop += branch(0x99, -(len(loop) + 5))
    assert len(loop) == body_len
    # label.text = "1st: " + text
    tail = (push(label) + GETVAR + push(text, b'\x00' + LABEL.encode('latin1') + b'\x00') +
            push(text) + GETVAR + ADD2 + SETMEMBER)
    spare = size - len(init) - len(head) - len(loop) - len(tail)
    if spare < 6:
        raise SystemExit('no room for the replacement (%d bytes spare, need 6 or more for padding)' % spare)
    pad = push(b'\x00' + b'.' * (spare - 6) + b'\x00') + POP    # a string pushed and dropped
    code = pad + init + head + loop + tail
    assert len(code) == size
    return code


def values_of(x):
    return push_values(bytes(d[x[2]:x[2] + x[3]]), x[4]) if x[1] == 0x96 else []


def patch(start, end):
    acts, targets = walk(start, end)
    done = 0
    for n, a in enumerate(acts):
        if a[1] != 0x96 or a[5] is None or values_of(a) != ['text', 'K / D / A  ', 'player']:
            continue
        # var text = "K / D / A  " + (...);  if (label.text != text) label.text = text;  return
        ops = [x[1] for x in acts[n:n + 60]]
        try:
            define = n + ops.index(0x3C)
            setm = define + [x[1] for x in acts[define:define + 20]].index(0x4F)
        except ValueError:
            raise SystemExit('label statement at %#x does not end as expected' % a[0])
        inner = acts[n:setm + 1]
        names = [v for x in inner for v in values_of(x)]
        want = ['text', 'K / D / A  ', 'player', None, '0 / 0 / 0', 'player', 'm_nKills', ' / ', 'player', 'm_nDeaths',
                ' / ', 'player', 'm_nAssistNum', 'label', 'text', 'text', 'label', 'text', 'text']
        after = acts[setm + 1:setm + 3]
        if names != want or a[5][1] < 2 or [x[1] for x in after] != [0x96, 0x3E] or values_of(after[0]) != [('undefined',)]:
            raise SystemExit('label statement at %#x is not the expected code: %r' % (a[0], names))
        seg_start, seg_end = a[0], after[0][0]
        own = set(x[2] + x[3] + struct.unpack_from('<h', d, x[2])[0] for x in inner if x[1] in (0x99, 0x9D))
        stray = [t for t in targets if seg_start < t < seg_end and t not in own]
        if stray:
            raise SystemExit('a branch from elsewhere lands inside the label code: %s' % [hex(t) for t in stray])
        d[seg_start:seg_end] = build(a[4], seg_end - seg_start)
        print('  patched %#x..%#x (%d bytes)' % (seg_start, seg_end, seg_end - seg_start))
        return 1  # the action list is stale past this point; a block has one such statement
    return done


pos = 8; nbits = d[pos] >> 3; pos += (5 + 4 * nbits + 7) // 8 + 4
count = 0


def tags(pos, end):
    global count
    while pos < end:
        h = struct.unpack_from('<H', d, pos)[0]; pos += 2
        code, ln = h >> 6, h & 0x3f
        if ln == 0x3f:
            ln = struct.unpack_from('<I', d, pos)[0]; pos += 4
        if code == 12: count += patch(pos, pos + ln)
        elif code == 59: count += patch(pos + 2, pos + ln)
        elif code == 39: tags(pos + 4, pos + ln)
        pos += ln


tags(pos, len(d))
assert len(d) == len(orig)
if count != 1:
    raise SystemExit('expected exactly one label statement, found %d' % count)
open(sys.argv[2], 'wb').write(d)
print('bytes changed: %d, size unchanged: %d' % (sum(1 for a, b in zip(orig, d) if a != b), len(d)))
