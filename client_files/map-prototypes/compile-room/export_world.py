"""Export a one-model room cooked by the FEAR 1 SDK into FEAR Online files."""

import argparse
from dataclasses import dataclass
from itertools import product
import math
from pathlib import Path, PureWindowsPath
import struct


VERSION = 126
DEFAULT_MATERIAL = r"materials\-concrete\clean\002.mat"
DEFAULT_WORLD = r"worlds\mp\tam\compile_room\compile_room"
OBJECT_TYPES = {"WorldProperties", "GameStartPoint", "LightPoint"}
AXIAL_PLANES = {
    (1, 0, 0): 0, (-1, 0, 0): 1, (0, 1, 0): 2,
    (0, -1, 0): 3, (0, 0, 1): 4, (0, 0, -1): 5,
}


def pack(fmt, *values):
    return struct.pack("<" + fmt, *values)


class Reader:
    def __init__(self, data, pos=0):
        self.data = data
        self.pos = pos

    def take(self, size):
        end = self.pos + size
        if size < 0 or end > len(self.data):
            raise ValueError("Truncated SDK world")
        value = self.data[self.pos:end]
        self.pos = end
        return value

    def unpack(self, fmt):
        return struct.unpack("<" + fmt, self.take(struct.calcsize("<" + fmt)))

    def string(self):
        size, = self.unpack("H")
        return self.take(size).decode("ascii")


def cstring(data, offset):
    end = data.find(b"\0", offset)
    if end < 0:
        raise ValueError("Invalid SDK property string offset")
    return data[offset:end].decode("ascii")


def lt_string(value):
    raw = value.encode("ascii")
    return pack("H", len(raw)) + raw


@dataclass
class RoomObject:
    kind: str
    name: str
    location: tuple
    yaw: float
    settings: dict


@dataclass
class Room:
    geometry: bytes
    collision: bytes
    faces: list
    objects: list
    origin: tuple


def legacy_objects(data, start, end):
    reader = Reader(data[:end], start)
    count, = reader.unpack("I")
    objects = []
    names = set()
    for _ in range(count):
        kind = reader.string()
        property_count, property_size = reader.unpack("2I")
        properties = reader.take(property_size)
        attributes = {}
        for _ in range(property_count):
            offset, property_type, value = reader.unpack("3I")
            attributes[cstring(properties, offset)] = (property_type, value)
        if kind not in OBJECT_TYPES:
            raise ValueError(f"Unsupported room object {kind}")
        name = cstring(properties, attributes["Name"][1])
        if len(name) > 30 or name.casefold() in names:
            raise ValueError(f"Invalid or duplicate object name {name}")
        names.add(name.casefold())
        location = struct.unpack_from("<3f", properties, attributes["Pos"][1])
        x, y, z, w = struct.unpack_from("<4f", properties, attributes["Rotation"][1])
        if abs(x) > 0.00001 or abs(z) > 0.00001:
            raise ValueError(f"Only yaw rotations are supported for {name}")
        if not all(math.isfinite(v) for v in (*location, x, y, z, w)):
            raise ValueError(f"Invalid transform for {name}")
        yaw = math.atan2(2 * w * y, 1 - 2 * y * y)
        if kind == "GameStartPoint":
            team = cstring(properties, attributes["Team"][1])
            if team not in ("NoTeam", "Team1", "Team2"):
                raise ValueError(f"Unsupported FEAR SDK team {team}")
            settings = {
                "GameMode0": "DeathMatch" if team == "NoTeam" else "TeamDeathMatch",
                "ModelTemplate": "MP_Default",
                "PhysicsModel": "Normal",
                "StartPoint": attributes.get("StartPoint", (0, 1))[1],
                "SpawnPoint": attributes.get("SpawnPoint", (0, 1))[1],
            }
            if team != "NoTeam":
                settings["Team"] = "Team0" if team == "Team1" else "Team1"
        elif kind == "WorldProperties":
            settings = {"WorldType": "MultiPlayer", "GlobalSoundFilter": "Unfiltered"}
        else:
            radius, = struct.unpack("<f", pack("I", attributes["LightRadius"][1]))
            settings = {"LightRadius": radius}
        objects.append(RoomObject(kind, name, location, yaw, settings))
    if reader.pos != end:
        raise ValueError("Unexpected data after the SDK object list")
    if sum(obj.kind == "WorldProperties" for obj in objects) != 1:
        raise ValueError("The room needs one WorldProperties object")
    return objects


def encode_bsp_nodes(nodes, planes, normals):
    # Version 126 lays out the back child immediately after its parent.
    # The front child uses a relative offset in the low 25 bits.
    order = []
    positions = {}
    pending = [0]
    while pending:
        source = pending.pop()
        if source in positions or not 0 <= source < len(nodes):
            raise ValueError("Invalid SDK BSP tree")
        positions[source] = len(order)
        order.append(source)
        # The SDK writes the negative-side child first, then the positive side.
        _, back, front = nodes[source]
        for child in (front, back):
            if child not in (-1, -2):
                pending.append(child)
    if len(order) != len(nodes):
        raise ValueError("SDK BSP tree contains unreachable nodes")

    encoded = bytearray()
    for index, source in enumerate(order):
        polygon, back, front = nodes[source]
        word = AXIAL_PLANES.get(normals[planes[polygon]], 6) << 25
        if front < 0:
            word |= 1 << 29
        else:
            word |= positions[front] - index
        if back < 0:
            word |= 1 << 30
        encoded.extend(pack("2I", polygon, word))
    return encoded


def legacy_room(data):
    reader = Reader(data)
    version, render_at, _, objects_at, end_at = reader.unpack("5I")
    if version != 113 or not 88 < render_at < objects_at < end_at <= len(data):
        raise ValueError("Expected a PC World00p made with the FEAR 1 SDK (version 113)")
    world_bounds = reader.take(36)
    tree_bounds = reader.take(24)
    tree_nodes, tree_reserved = reader.unpack("2I")
    if not 0 < tree_nodes <= 65535 or tree_reserved:
        raise ValueError("Unsupported SDK world-tree layout")
    tree_flags = reader.take((tree_nodes + 7) // 8)
    # The FEAR SDK stores these eight capacities XORed with 399.
    counts = tuple(value ^ 399 for value in reader.unpack("8I"))
    name_count, names_size, normal_count, model_count, nodes, polygons, indices, vertices = counts
    if model_count != 1 or not 0 < vertices < 65536 or not 0 < nodes <= 32768:
        raise ValueError("Only small rooms with one static BSP model are supported")
    names = reader.take(names_size + name_count * 8)
    normal_bytes = reader.take(normal_count * 12)
    normals = tuple(struct.iter_unpack("<3f", normal_bytes))
    flags, point_count, polygon_count, index_count, node_count = reader.unpack("5I")
    model_bounds = reader.take(24)
    reserved, = reader.unpack("I")
    if reserved or (point_count, polygon_count, index_count, node_count) != (
        vertices, polygons, indices, nodes
    ):
        raise ValueError("Unsupported BSP model header")

    polygon_start = reader.pos
    face_sizes = reader.take(polygons)
    vertex_refs = []
    for size in face_sizes:
        _, _, _, plane, _ = reader.unpack("BBHIf")
        refs = reader.unpack(f"{size}I")
        if size < 3 or plane >= normal_count or any(i >= vertices for i in refs):
            raise ValueError("Invalid BSP face")
        vertex_refs.append((plane, refs))
    polygon_bytes = data[polygon_start:reader.pos]
    source_nodes = [reader.unpack("Iii") for _ in range(nodes)]
    if any(polygon >= polygons for polygon, _, _ in source_nodes):
        raise ValueError("BSP node references a missing polygon")
    cells = encode_bsp_nodes(source_nodes, [plane for plane, _ in vertex_refs], normals)
    vertex_bytes = reader.take(vertices * 12)
    points = tuple(struct.iter_unpack("<3f", vertex_bytes))
    if any(not math.isfinite(coordinate) for point in points for coordinate in point):
        raise ValueError("BSP vertices must be finite")
    faces = [(normals[plane], [points[i] for i in refs]) for plane, refs in vertex_refs]

    if reader.unpack("2I") != (0, 0):
        raise ValueError("SDK worlds with separate blockers are unsupported")
    shape_start = reader.pos
    shape_count, = reader.unpack("I")
    if shape_count != 1:
        raise ValueError("Expected one cooked room collision shape")
    reader.take(96)
    shape_vertices, shape_indices = reader.unpack("2I")
    if not 0 < shape_vertices < 65536 or not shape_indices or shape_indices % 3:
        raise ValueError("Expected a 16-bit indexed Havok mesh")
    reader.take(shape_vertices * 12)
    if any(index >= shape_vertices for index, in struct.iter_unpack(
        "<H", reader.take(shape_indices * 2)
    )):
        raise ValueError("Havok mesh references a missing vertex")
    reader.take(16)
    mopp_bytes, = reader.unpack("I")
    if not mopp_bytes or reader.pos + mopp_bytes > render_at:
        raise ValueError("Missing SDK collision acceleration data")
    reader.take(mopp_bytes)
    collision = data[shape_start:reader.pos]

    geometry = b"".join((
        b"WLDP", pack("I", VERSION), world_bounds, tree_bounds, pack("I", tree_nodes),
        tree_flags, pack("9I", *counts, 0), names, normal_bytes,
        pack("5I", flags, vertices, polygons, indices, nodes), model_bounds,
        polygon_bytes, cells, vertex_bytes,
    ))
    return Room(geometry, collision, faces, legacy_objects(data, objects_at, end_at),
                struct.unpack_from("<3f", world_bounds, 24))


def physics_file(room):
    # A global room has no streaming regions, external resource lists, or blockers.
    streaming = pack("12I", 4, 0, 0, 0, 0, 0, 0, 0, 0, 0xffffffff, 0, 1)
    return b"".join((
        room.geometry, room.collision, pack("2I", 0, 0),
        streaming, b"\0" * 4, pack("5I", 0, 0, 0, 0, 0),
    ))


def name_hash(name):
    result = 0
    for char in name.upper():
        if "A" <= char <= "Z":
            index = ord(char) - ord("A") + 1
        elif "0" <= char <= "9":
            index = ord(char) - ord("0") + 27
        else:
            raise ValueError(f"Unsupported GADB key {name}")
        result = (result * 919 + index) & 0xffffffff
    return result


def server_files(objects):
    strings = bytearray()
    offsets = {}

    def add_string(value):
        if value not in offsets:
            offsets[value] = len(strings)
            strings.extend(value.encode("ascii") + b"\0")
            strings.extend(b"\0" * (-len(strings) % 4))
        return offsets[value]

    category = add_string("ObjectDB")
    record_name = add_string("ObjectRec")
    descriptors = bytearray()
    records = bytearray()
    registry = [b"WLDS", pack("2I", VERSION, len(objects))]
    value_count = 0
    for index, obj in enumerate(objects):
        vals = []
        first_attribute = len(descriptors) // 8
        for key in sorted(obj.settings, key=name_hash):
            value = obj.settings[key]
            if isinstance(value, str):
                attrib_type, word = 4, add_string(value)
            elif isinstance(value, float):
                attrib_type, word = 2, struct.unpack("<I", pack("f", value))[0]
            else:
                attrib_type, word = 1, value
            descriptors.extend(pack("IBBH", name_hash(key), attrib_type, 1, len(vals)))
            vals.append(word)
        records.extend(pack("5I", record_name, len(vals), len(vals), first_attribute, name_hash("ObjectRec")))
        records.extend(pack(f"{len(vals)}I", *vals))
        value_count += len(vals)
        registry.extend((lt_string(obj.kind), lt_string(obj.name), pack("I6f", index, *obj.location, 0, obj.yaw, 0)))

    database = b"".join((
        b"GADB", pack("6I", 6, len(strings), 1, len(objects), value_count, len(descriptors) // 8),
        strings, descriptors, pack("4I", 1, category, len(objects), name_hash("ObjectDB")), records,
    ))
    return b"".join(registry), database


def dot(a, b):
    return sum(x * y for x, y in zip(a, b))


def cross(a, b):
    x, y, z = a
    u, v, w = b
    return y * w - z * v, z * u - x * w, x * v - y * u


def unit(vec):
    length = math.sqrt(dot(vec, vec))
    if length == 0 or not math.isfinite(length):
        raise ValueError("Degenerate BSP normal")
    return tuple(v / length for v in vec)


def render_section(faces):
    vertices, indices = bytearray(), []
    bounds = [float("inf")] * 3 + [-float("inf")] * 3
    stride = 60
    for normal, points in faces:
        normal = unit(normal)
        axis = (0, 1, 0) if abs(normal[1]) < 0.9 else (1, 0, 0)
        tangent = unit(cross(axis, normal))
        binormal = cross(normal, tangent)
        first = len(vertices) // stride
        if first + len(points) >= 65536:
            raise ValueError("Room render mesh exceeds one 16-bit section")
        for point in points:
            uv = dot(point, tangent) / 256, dot(point, binormal) / 256
            vertices.extend(pack("6fI8f", *point, *normal, 0xffffffff, *uv, *tangent, *binormal))
            for axis in range(3):
                bounds[axis] = min(bounds[axis], point[axis])
                bounds[axis + 3] = max(bounds[axis + 3], point[axis])
        for i in range(1, len(points) - 1):
            indices.extend((first, first + i, first + i + 1))

    return vertices, pack(f"{len(indices)}H", *indices), bounds


def prefab_placement(prefab, origin):
    # Prefab bounds are supplied in model space. The renderer culls instances
    # using the transformed bounds and resolves the path in the mounted archives.
    x, y, z = (prefab[axis] - offset for axis, offset in zip("xyz", origin))
    angle = math.radians(prefab["yaw"])
    c, s = math.cos(angle), math.sin(angle)
    min_x, min_y, min_z, max_x, max_y, max_z = prefab["bounds"]
    corners = [(x + c * px + s * pz, z - s * px + c * pz)
               for px, pz in product((min_x, max_x), (min_z, max_z))]
    world_x, world_z = zip(*corners)
    return (pack("13f3I", min(world_x), y + min_y, min(world_z),
                 max(world_x), y + max_y, max(world_z), x, y, z,
                 0, math.sin(angle / 2), 0, math.cos(angle / 2), 1, 0, 0)
            + lt_string(prefab["asset"]))


def render_files(faces, mesh_path, material, brush_materials=(), origin=(0, 0, 0), prefabs=()):
    groups = {}
    for normal, points in faces:
        face_material = material
        if brush_materials:
            axis = max(range(3), key=lambda i: abs(normal[i]))
            center = [sum(pt[i] for pt in points) / len(points) + origin[i] for i in range(3)]
            matches = []
            for low, high, path in brush_materials:
                edge = high[axis] if normal[axis] > 0 else low[axis]
                if abs(center[axis] - edge) < 0.1 and all(
                    low[i] - 0.1 <= center[i] <= high[i] + 0.1 for i in range(3) if i != axis
                ):
                    area = math.prod(high[i] - low[i] for i in range(3) if i != axis)
                    matches.append((area, path))
            if matches:
                face_material = min(matches, key=lambda match: match[0])[1]
        if face_material is None:
            continue
        groups.setdefault(face_material, []).append((normal, points))

    vertices = bytearray()
    indices = bytearray()
    sections = []
    placements = []
    bounds = [float("inf")] * 3 + [-float("inf")] * 3
    for index, group in enumerate(groups.values()):
        vertex_data, index_data, box = render_section(group)
        sections.append(pack("9I", 0, len(vertex_data) // 60, len(indices) // 2,
                             len(vertices) // 60, len(index_data) // 6, index, 0, 0, 0))
        placements.append(pack("6f2I", *box, 0, index))
        vertices.extend(vertex_data)
        indices.extend(index_data)
        bounds = [min(a, b) for a, b in zip(bounds[:3], box[:3])] + [
            max(a, b) for a, b in zip(bounds[3:], box[3:])
        ]

    count = len(sections)
    declaration = bytes((0, 2, 0, 0, 0, 2, 1, 0, 0, 4, 5, 0,
                         0, 1, 4, 0, 0, 2, 2, 0, 0, 2, 3, 0))
    mesh = b"".join((
        b"MESH", pack("7I", 1, 1, count, 1, 6, len(vertices) + len(indices), 0),
        pack("3I", count, len(vertices), len(indices)), vertices, indices,
        pack("2I", 1, 6), declaration, pack("I", count), *sections,
    ))
    prefab_count = len(prefabs)
    client = b"".join((
        b"WLDC", pack("11I", VERSION, 1, 1, count, prefab_count, prefab_count, 0, 1, count, 0, 0),
        pack("2I", 1, count), lt_string(mesh_path), pack("I", 0),
        *(lt_string(path) for path in groups),
        *(prefab_placement(prefab, origin) for prefab in prefabs),
        pack("4I", count, 0, prefab_count, 0), *placements,
        pack(f"{prefab_count}I", *range(prefab_count)),
        # One static world model with no auxiliary sections.
        pack("6I", 0, 0, 0, 0, 0, 0),
        # One visibility sector, no portals, and a leaf that includes group zero.
        pack("7I", 1, 0, 1, 0, 0, 0, 1),
        pack("I6f5I", name_hash("Main"), *bounds, 0, 0, 0, 1, 0),
        pack("6I", 1, 3, 0, 0xffffffff, 0xffffffff, 0),
    ))
    return mesh, client


def export_files(sdk_world, out, world_path=DEFAULT_WORLD, material=DEFAULT_MATERIAL,
                 brush_materials=(), prefabs=()):
    path = PureWindowsPath(world_path)
    if path.root or path.drive or ".." in path.parts or path.suffix or not path.name:
        raise ValueError("Use a relative asset path without an extension.")
    room = legacy_room(sdk_world.read_bytes())
    registry, db = server_files(room.objects)
    mesh, client = render_files(room.faces, str(path) + ".global.wldmsh", material,
                                brush_materials, room.origin, prefabs)
    files = {".wld": physics_file(room), ".wldsrvr": registry, ".gamedb": db,
             ".global.wldmsh": mesh, ".wldclnt": client}
    out.mkdir(parents=True, exist_ok=True)
    for ext, payload in files.items():
        target = out / (path.name + ext)
        target.write_bytes(payload)
        print(f"{target.name} {len(payload)} bytes")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("sdk_world", type=Path, help="original SDK-cooked version 113 World00p")
    parser.add_argument("out", type=Path, help="output directory for the world files")
    parser.add_argument("--world-path", default=DEFAULT_WORLD, help="game-relative world path without extension")
    parser.add_argument("--material", default=DEFAULT_MATERIAL, help="existing FEAR Online material path")
    args = parser.parse_args()
    try:
        export_files(args.sdk_world, args.out, args.world_path, args.material)
    except (ValueError, OSError) as exc:
        parser.error(str(exc))


if __name__ == "__main__":
    main()
