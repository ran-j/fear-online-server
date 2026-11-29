"""Read the two packed version 5 LithTech animation tree layouts."""

from struct import iter_unpack, unpack_from


LEGACY_ANIMATION_STRIDE = 44
ONLINE_ANIMATION_STRIDE = 52


def string(blob, offset):
    return blob[offset:blob.index(0, offset)].decode('ascii')


class Library:
    def __init__(self, path):
        data = path.read_bytes()
        signature, version, pool_length = unpack_from('<4s2I', data)
        if (signature, version) != (b'ANTL', 5):
            raise ValueError('Invalid version 5 animation library header')
        self.pool = data[12:12 + pool_length]
        cursor = 12 + pool_length
        count, = unpack_from('<I', data, cursor)
        cursor += 4
        desc_end = cursor + 12 * count
        block_length, = unpack_from('<I', data, desc_end)
        if desc_end + 4 + block_length != len(data):
            raise ValueError('Invalid tree library data length')
        self.trees = {}
        for offset, block_offset, block_size in iter_unpack('<3I', data[cursor:desc_end]):
            name = string(self.pool, offset)
            start = desc_end + 4 + block_offset
            self.trees[name] = data[start:start+block_size]

    def tree(self, name, animation_stride=ONLINE_ANIMATION_STRIDE):
        return Tree(self.pool, self.trees[name], animation_stride)


class Tree:
    def __init__(self, pool, data, animation_stride):
        self.pool = pool
        self.data = data
        self.cursor = 0
        self.tree_base = self.u32()
        self.groups = self.array(12)
        self.descriptors = self.array(12)
        self.properties = self.array(2)
        self.desc_properties = self.array(2)
        self.transitions = self.matrix(32, len(self.descriptors)//12)
        self.unknown_4 = self.array(4)
        self.unknown_8 = self.array(8)
        self.animation_stride = animation_stride
        self.animations = self.matrix(animation_stride, len(self.descriptors)//12)
        self.patterns = self.matrix(8, len(self.groups)//12)
        self.node_stride = 4 if animation_stride == LEGACY_ANIMATION_STRIDE else 8
        self.nodes = self.array(self.node_stride)
        self.names = self.array(1)
        if len(data) - self.cursor not in (0, 4):
            raise ValueError(f'Tree length mismatch {self.cursor} vs {len(data)}')

    def u32(self):
        data, = unpack_from('<I', self.data, self.cursor)
        self.cursor += 4
        return data

    def read(self, count):
        start = self.cursor
        self.cursor += count
        return self.data[start:self.cursor]

    def align(self):
        self.cursor += (-self.cursor) % 4

    def array(self, stride):
        count = self.u32()
        data = self.read(count * stride)
        self.align()
        return data

    def matrix(self, stride, width):
        count = self.u32()
        props = self.read(count * width * 2)
        self.align()
        entries = self.read(count * stride)
        return props, entries

    def group_names(self):
        return [string(self.pool, offset) for offset, _, _ in iter_unpack('<3I', self.groups)]

    def prop_names(self):
        return [string(self.pool, offset) for (offset,) in iter_unpack('<H', self.properties)]

    def animation_names(self):
        entries = self.animations[1]
        names = []
        for row in range(0, len(entries), self.animation_stride):
            offset, = unpack_from('<I', entries, row)
            names.append(string(self.names, offset))
        return names

    def pattern_entries(self):
        props = self.prop_names()
        groups = self.group_names()
        anim_names = self.animation_names()
        group_count = len(groups)
        if self.animation_stride == LEGACY_ANIMATION_STRIDE:
            entries = ((offset, index, count) for offset, index, count, _ in iter_unpack('<4H', self.patterns[1]))
        else:
            entries = iter_unpack('<IHH', self.patterns[1])
        for offset, index, count in entries:
            indices = unpack_from(f'<{group_count}H', self.patterns[0], offset * 2)
            yield dict(zip(groups, (props[i] for i in indices))), anim_names[index:index + count]



