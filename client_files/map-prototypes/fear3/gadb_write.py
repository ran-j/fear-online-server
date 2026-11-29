# Writes a level object database (<level>.gamedb, GADB 6) the way the game's
# own level files are laid out: one category "ObjectDB", one record
# "ObjectRec" per object (the object list refers to records by index),
# attributes sorted by name hash, yes/no attributes as bits of the record's
# first value (attribute index = bit number), numbers and texts one value
# each after it. Vectors (tuples of 3 floats) are 12 bytes in the string pool
# (type 7). A key can be a name or its hash.
import os
import struct

TABLE = open(os.path.join(os.path.dirname(os.path.abspath(__file__)), 'gadb_hash_table.bin'), 'rb').read()


def name_hash(text):
    r = 0
    for c in text.encode('latin1'):
        r = (TABLE[c] + 919 * r) & 0xffffffff
    return r


def object_db(records):
    strings = bytearray()
    offsets = {}

    def string(value):
        if value not in offsets:
            offsets[value] = len(strings)
            strings.extend(value.encode('ascii') + b'\0')
            strings.extend(b'\0' * (-len(strings) % 4))
        return offsets[value]

    def vector(value):
        off = len(strings)
        strings.extend(struct.pack('<3f', *value))
        return off

    def key_hash(key):
        return key if isinstance(key, int) else name_hash(key)

    category = string('ObjectDB')
    record_name = string('ObjectRec')
    attrs = bytearray()
    body = bytearray()
    total = 0
    for props in records:
        bools = [k for k, v in props.items() if isinstance(v, bool)]
        values = [0] if bools else []
        bits = 0
        first = len(attrs) // 8
        for key in sorted(props, key=key_hash):
            v = props[key]
            if isinstance(v, bool):
                bit = bools.index(key)
                attrs.extend(struct.pack('<IBBH', key_hash(key), 1, 1, bit))
                bits |= int(v) << bit
            elif isinstance(v, tuple):  # vector: 3 floats in the string pool
                attrs.extend(struct.pack('<IBBH', key_hash(key), 7, 1, len(values)))
                values.append(vector(v))
            elif isinstance(v, float):
                attrs.extend(struct.pack('<IBBH', key_hash(key), 2, 1, len(values)))
                values.append(struct.unpack('<I', struct.pack('<f', v))[0])
            elif isinstance(v, int):
                attrs.extend(struct.pack('<IBBH', key_hash(key), 3, 1, len(values)))
                values.append(v & 0xffffffff)
            else:
                attrs.extend(struct.pack('<IBBH', key_hash(key), 4, 1, len(values)))
                values.append(string(v))
        if bools:
            values[0] = bits
        body.extend(struct.pack('<5I', record_name, len(values), len(props), first, name_hash('ObjectRec')))
        body.extend(struct.pack('<%dI' % len(values), *values))
        total += len(values)
    return b''.join((
        b'GADB', struct.pack('<6I', 6, len(strings), 1, len(records), total, len(attrs) // 8),
        bytes(strings), bytes(attrs), struct.pack('<4I', 1, category, len(records), name_hash('ObjectDB')), bytes(body),
    ))
