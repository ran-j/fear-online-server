"""Bind the Pulse Weapon's original F.E.A.R. 2 clips in F.E.A.R. Online.

Pass the stock Online ANTL, the original F.E.A.R. 2 ANTL, the Online
Pulse startup-fix GADB, and an output directory. This writes staged
assets under output/files/game without modifying either installation.
"""

from argparse import ArgumentParser
from functools import cache
from hashlib import sha256
from pathlib import Path
from struct import iter_unpack, pack, pack_into, unpack_from

from read_antl import LEGACY_ANIMATION_STRIDE, ONLINE_ANIMATION_STRIDE, Library, string

TREE = 'Player_Upper'
STOCK_WEAPON = 'WEAP_LaserN'
PULSE_WEAPON = 'WEAP_BlueBall'
GADB_SHA256 = 'e4ebcf90f2454fff6b1e671d0cd1972f1f6a28d20e6d085514a533df676a67de'
# The startup-fix GADB uses the same Energy_Weapon record in Default and Multiplayer.
GADB_POSE_OFFSET = 0x2CF7D8
LEAF_MARKER = 0x3FFF0000
MOVEMENT_RUN = 'MOV_Run'


def counts_and_entries(raw, width):
    return pack('<I', len(raw) // width) + aligned(raw)


def aligned(raw):
    return bytes(raw) + b'\x00' * (-len(raw) % 4)


def packed_matrix(part, width):
    properties, entries = part
    return pack('<I', len(entries) // width) + aligned(properties) + entries


def named_properties(library):
    result = {}
    for block in library.trees.values():
        header_end = 8 + 12 * unpack_from('<I', block, 4)[0]
        header_end += 4 + 12 * unpack_from('<I', block, header_end)[0]
        count, = unpack_from('<I', block, header_end)
        for offset in unpack_from(f'<{count}H', block, header_end + 4):
            name = string(library.pool, offset)
            if name:
                result.setdefault(name.lower(), name)
    return tuple(result.values())


def append_name(raw, name):
    if raw[-4:] != b'XXXX':
        raise ValueError('Unrecognized string table footer')
    offset = len(raw) - 4
    return aligned(raw[:offset] + name.encode('ascii') + b'\x00') + raw[-4:], offset


def replace_tree(data, pool, tree, replacement):
    old_pool_length, = unpack_from('<I', data, 8)
    cursor = 12 + old_pool_length
    tree_count, = unpack_from('<I', data, cursor)
    entries_start = cursor + 4
    entries_end = entries_start + 12 * tree_count
    entries = list(iter_unpack('<3I', data[entries_start:entries_end]))
    block_length, = unpack_from('<I', data, entries_end)
    data_start = entries_end + 4
    _, start, length = next((a, b, c) for a, b, c in entries if string(pool, a) == tree)
    assert (len(replacement) - length) % 4 == 0
    delta = len(replacement) - length
    table = bytearray()
    for name_offset, offset, size in entries:
        if offset == start:
            assert size == length
            size = len(replacement)
        elif offset > start:
            assert offset >= start + length
            offset += delta
        table += pack('<3I', name_offset, offset, size)
    return b''.join((data[:8], pack('<I', len(pool)), pool, pack('<I', tree_count), table,
        pack('<I', block_length + delta), data[data_start:data_start+start], replacement,
        data[data_start+start+length:]))


def clip_override(props, running):
    action = props['Action']
    if action not in ('ACT_Fire', 'ACT_Reload'):
        return None
    client = props['Client']
    posture = props['Posture']
    if client not in ('CLIENT_Local', 'CLIENT_NonLocal') or posture not in ('POS_Stand', 'POS_Crouch'):
        raise ValueError(f'Unexpected Pulse clip selection {client} {posture} {action}')
    is_remote = client == 'CLIENT_NonLocal'
    suffix = 'Reload' if action == 'ACT_Reload' else 'Fire'
    posture_prefix = 'Run_' if running else 'Crouch_' if posture == 'POS_Crouch' else ''
    scope_suffix = '_Site' if is_remote and suffix == 'Fire' and props['WeaponPosition'] == 'WPOS_Up' else ''
    remote_prefix = 'MP_' if is_remote else ''
    return f'{remote_prefix}Plasma_{posture_prefix}{suffix}{scope_suffix}'


def branch_tree(stock, f2, new_property):
    groups = stock.group_names()
    properties = stock.prop_names()
    weapon_group = groups.index('Weapon')
    movement_group = groups.index('Movement')
    stock_property = properties.index(STOCK_WEAPON)
    pulse_property = len(properties)
    run_property = properties.index(MOVEMENT_RUN)
    stock_patterns = tuple(stock.pattern_entries())
    pattern_width = 2 * len(groups)
    desc_width = 2 * (len(stock.descriptors) // 12)
    patterns = bytearray(stock.patterns[1])
    pattern_props = bytearray(stock.patterns[0])
    animations = bytearray(stock.animations[1])
    animation_props = bytearray(stock.animations[0])
    nodes = tuple(iter_unpack('<II', stock.nodes))
    names = stock.names
    offsets = {}
    selection = {}
    valid_clips = {
        clip for props, names in f2.pattern_entries() if props['Weapon'] == PULSE_WEAPON for clip in names
    }

    @cache
    def clone_pattern(old_index, running=False):
        nonlocal names
        props, clips = stock_patterns[old_index]
        if props['Weapon'] != STOCK_WEAPON:
            return old_index
        old_offset, old_animation, count = unpack_from('<IHH', stock.patterns[1], 8 * old_index)
        new_index = len(patterns) // 8
        new_animation = len(animations) // ONLINE_ANIMATION_STRIDE
        new_clip = clip_override(props, running)
        if new_clip is not None and new_clip not in valid_clips:
            raise ValueError(f'Cannot bind missing canonical clip {new_clip}')
        new_props = bytearray(stock.patterns[0][old_offset*2:old_offset*2 + pattern_width])
        pack_into('<H', new_props, 2 * weapon_group, pulse_property)
        if running:
            pack_into('<H', new_props, 2 * movement_group, run_property)
        patterns.extend(pack('<IHH', len(pattern_props) // 2, new_animation, count))
        pattern_props.extend(new_props)
        for number in range(count):
            former = old_animation + number
            row_start = ONLINE_ANIMATION_STRIDE * former
            row = bytearray(stock.animations[1][row_start:row_start + ONLINE_ANIMATION_STRIDE])
            assert unpack_from('<2H', row, 24) == (former * (desc_width // 2), former)
            next_index = new_animation + number
            pack_into('<HH', row, 24, next_index * (desc_width // 2), next_index)
            if new_clip is not None:
                if new_clip not in offsets:
                    names, offsets[new_clip] = append_name(names, new_clip)
                pack_into('<I', row, 0, offsets[new_clip])
            animations.extend(row)
            animation_props.extend(stock.animations[0][desc_width*former:desc_width*(former+1)])
        selection[new_index] = (old_index, running, new_clip)
        return new_index

    def add_test(group, prop, negative, positive):
        jump = 1 + len(negative) // 8
        if not (0 < jump <= 0x3FFFF and prop <= 0x7FF and group <= 0x1F):
            raise ValueError('Decision node exceeds packed field bounds')
        return pack('<II', prop << 18 | jump, group) + negative + positive

    @cache
    def specialize(node_index):
        # Resolve stock weapon tests up front so the new branch shares
        # compatible poses and never overrides another weapon's selection.
        first, group = nodes[node_index]
        if first >> 16 == 0x3FFF:
            original = first & 0xFFFF
            props, _ = stock_patterns[original]
            fallback = pack('<II', LEAF_MARKER | clone_pattern(original), 0)
            if props['Weapon'] == STOCK_WEAPON and props['Posture'] == 'POS_Stand' and (
                props['Action'] == 'ACT_Reload' or
                props['Action'] == 'ACT_Fire' and props['WeaponPosition'] == 'Any'
            ):
                run = pack('<II', LEAF_MARKER | clone_pattern(original, True), 0)
                return add_test(movement_group, run_property, fallback, run)
            return fallback
        jump = first & 0x3FFFF
        prop = (first >> 18) & 0x7FF
        assert group == group & 0x1F and 1 < jump < len(nodes) and first >> 29 == 0
        if group == weapon_group:
            return specialize(node_index + (jump if prop == stock_property else 1))
        negative = specialize(node_index + 1)
        positive = specialize(node_index + jump)
        if negative == positive:
            return negative
        return add_test(group, prop, negative, positive)

    new_nodes = add_test(weapon_group, pulse_property, stock.nodes, specialize(0))
    if len(new_nodes) // 8 > 0x3FFFF or len(patterns) // 8 > 0xFFFF:
        raise ValueError('Player_Upper packed offsets are too large')
    packed = b''.join((pack('<I', stock.tree_base), counts_and_entries(stock.groups, 12),
        counts_and_entries(stock.descriptors, 12),
        counts_and_entries(stock.properties + pack('<H', new_property), 2),
        counts_and_entries(stock.desc_properties, 2), packed_matrix(stock.transitions, 32),
        counts_and_entries(stock.unknown_4, 4), counts_and_entries(stock.unknown_8, 8),
        packed_matrix((animation_props, animations), ONLINE_ANIMATION_STRIDE),
        packed_matrix((pattern_props, patterns), 8),
        counts_and_entries(new_nodes, 8), counts_and_entries(names, 1), stock.data[stock.cursor:]))
    return packed, selection


def verify_tree(before, after, selection):
    original_patterns = tuple(before.pattern_entries())
    modified_patterns = tuple(after.pattern_entries())
    if modified_patterns[:len(original_patterns)] != original_patterns:
        raise ValueError('Stock animation patterns changed')
    if after.nodes[8:8+len(before.nodes)] != before.nodes:
        raise ValueError('Stock animation decision nodes changed')
    if after.animations[0][:len(before.animations[0])] != before.animations[0] or after.animations[1][:len(before.animations[1])] != before.animations[1]:
        raise ValueError('Stock animation rows changed')
    if before.group_names() != after.group_names() or before.prop_names() + [PULSE_WEAPON] != after.prop_names():
        raise ValueError('Unexpected animation property changes')
    group_names = after.group_names()
    property_names = after.prop_names()

    def lookup(values, tree):
        node = 0
        while 0 <= node < len(tree.nodes)//8:
            a, b = unpack_from('<II', tree.nodes, 8*node)
            if a >> 16 == 0x3FFF:
                return a & 0xFFFF
            prop = property_names[(a >> 18) & 0x7FF]
            name = group_names[b & 0x1F]
            node += a & 0x3FFFF if values[name] == prop else 1
        raise ValueError('Decision node jumps out of bounds')

    bindings = {}
    for new_index, (old_index, running, override) in selection.items():
        props, clips = original_patterns[old_index]
        expected = props | {'Weapon': PULSE_WEAPON}
        if running:
            expected['Movement'] = MOVEMENT_RUN
        actual, selected = modified_patterns[new_index]
        if actual != expected or selected != ([override] * len(clips) if override else clips):
            raise ValueError(f'Unexpected Pulse animation pattern {new_index}')
        if override:
            bindings[(props['Action'], props['Posture'], props['Client'], props['WeaponPosition'], running)] = override

    covered = set()
    # Compare every exact stock selector plus representative standing/off-scope/scope/run/crouch Pulse inputs.
    for props, _ in original_patterns:
        probe = props.copy()
        if lookup(probe, before) != lookup(probe, after):
            raise ValueError('Stock pattern selection changed')
        if props['Weapon'] != STOCK_WEAPON:
            continue
        for movement in (props['Movement'], MOVEMENT_RUN, 'MOV_Idle'):
            for position in (props['WeaponPosition'], 'WPOS_Up', 'WPOS_Down'):
                probe = props | {'Movement': movement, 'WeaponPosition': position}
                expected = lookup(probe, before)
                actual = lookup(probe | {'Weapon': PULSE_WEAPON}, after)
                if selection.get(actual, (actual,))[0] != expected:
                    raise ValueError('Pulse lookup diverged from the compatible stock branch')
                if actual in selection and selection[actual][2]:
                    covered.add(actual)
    if any(override and i not in covered for i, (_, _, override) in selection.items()):
        raise ValueError('One or more of the canonical clip branches were unreachable')
    return bindings


def patch_gadb(source):
    original = source.read_bytes()
    if sha256(original).hexdigest() != GADB_SHA256 or original[:8] != b'GADB\x06\x00\x00\x00':
        raise ValueError('Expected the published Pulse startup-fix GADB')
    pool_length, = unpack_from('<I', original, 8)
    prop_offset, = unpack_from('<I', original, GADB_POSE_OFFSET)
    if string(original, 28 + prop_offset) != STOCK_WEAPON:
        raise ValueError('Expected the Pulse weapon to reference the current compatible pose')
    tag = aligned(PULSE_WEAPON.encode('ascii') + b'\x00')
    pool_end = 28 + pool_length
    result = b''.join((original[:8], pack('<I', pool_length + len(tag)), original[12:pool_end], tag,
        original[pool_end:GADB_POSE_OFFSET], pack('<I', pool_length), original[GADB_POSE_OFFSET+4:]))
    shifted = GADB_POSE_OFFSET + len(tag)
    if result[shifted+4:] != original[GADB_POSE_OFFSET+4:] or string(result, pool_end) != PULSE_WEAPON:
        raise ValueError('GADB change did not verify')
    return result


def main():
    parser = ArgumentParser(description=__doc__)
    for key in ('online_tree', 'f2_tree', 'gamedb', 'output'):
        parser.add_argument(key, type=Path)
    args = parser.parse_args()
    stock = Library(args.online_tree)
    f2 = Library(args.f2_tree)
    name_pool, prop_offset = append_name(stock.pool, PULSE_WEAPON)
    before = stock.tree(TREE)
    tree, selection = branch_tree(before, f2.tree(TREE, LEGACY_ANIMATION_STRIDE), prop_offset)
    anim = replace_tree(args.online_tree.read_bytes(), name_pool, TREE, tree)
    (args.output/'files/game/database_anim').mkdir(parents=True, exist_ok=True)
    (args.output/'files/game/database').mkdir(parents=True, exist_ok=True)
    tree_path = args.output/'files/game/database_anim/anim.anmtree'
    tree_path.write_bytes(anim)
    verified = Library(tree_path)
    if stock.trees.keys() != verified.trees.keys() or any(stock.trees[name] != verified.trees[name] for name in stock.trees if name != TREE):
        raise ValueError('A separate animation tree changed')
    if named_properties(verified) != named_properties(stock) + (PULSE_WEAPON,):
        raise ValueError('Existing dynamic property IDs could shift')
    bindings = verify_tree(before, verified.tree(TREE), selection)
    gadb = patch_gadb(args.gamedb)
    (args.output/'files/game/database/Loki.gamedb').write_bytes(gadb)
    for k, v in sorted(bindings.items()):
        print(*k, v)
    print('Pulse patterns:', len(selection), 'original fire/reload bindings:', len(bindings))
    print('Animation SHA256:', sha256(anim).hexdigest())
    print('Game DB SHA256:', sha256(gadb).hexdigest())


if __name__ == '__main__':
    main()

