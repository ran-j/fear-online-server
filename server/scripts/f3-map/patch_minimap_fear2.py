"""Add the original F.E.A.R. 2 preview textures to the Online menu timelines."""

from __future__ import annotations

from dataclasses import dataclass
import hashlib
from pathlib import Path
import shutil
import struct


@dataclass(frozen=True)
class Tag:
    code: int
    data: bytes
    long_header: bool = False

    def encode(self) -> bytes:
        length = len(self.data)
        if self.long_header or length >= 63:
            return struct.pack("<HI", self.code << 6 | 63, length) + self.data
        return struct.pack("<H", self.code << 6 | length) + self.data


def tags(raw: bytes, offset: int = 0) -> list[Tag]:
    result = []
    while offset < len(raw):
        header, = struct.unpack_from("<H", raw, offset)
        offset += 2
        length = header & 63
        long_header = length == 63
        if long_header:
            length, = struct.unpack_from("<I", raw, offset)
            offset += 4
        end = offset + length
        if end > len(raw):
            raise ValueError("Truncated Flash tag")
        result.append(Tag(header >> 6, raw[offset:end], long_header))
        offset = end
    return result


class Bits:
    def __init__(self, raw: bytes, bit: int = 0) -> None:
        self.raw = raw
        self.bit = bit

    def read(self, width: int, signed: bool = False) -> int:
        value = 0
        for _ in range(width):
            value = value << 1 | (self.raw[self.bit // 8] >> (7 - self.bit % 8) & 1)
            self.bit += 1
        if signed and width and value & 1 << (width - 1):
            value -= 1 << width
        return value

    def matrix(self) -> None:
        for _ in range(2):
            if self.read(1):
                self.read(2 * self.read(5))
        self.read(2 * self.read(5))

    @property
    def bytes_used(self) -> int:
        return (self.bit + 7) // 8


def matrix(scale: int, x: int, y: int) -> bytes:
    """SWF bitmap matrix, with an integer scale expressed in twips per pixel."""
    fields: list[str] = []

    def put(value: int, width: int) -> None:
        fields.append(format(value & ((1 << width) - 1), f"0{width}b"))

    def pair(a: int, b: int) -> None:
        width = max((~v if v < 0 else v).bit_length() for v in (a, b)) + 1
        put(width, 5)
        put(a, width)
        put(b, width)

    put(1, 1)
    pair(scale << 16, scale << 16)
    put(0, 1)
    pair(x, y)
    bit_string = "".join(fields)
    return int(bit_string.ljust((len(bit_string) + 7) // 8 * 8, "0"), 2).to_bytes(
        (len(bit_string) + 7) // 8, "big"
    )


def read_rect(raw: bytes, offset: int) -> tuple[tuple[int, int, int, int], int]:
    reader = Bits(raw, offset * 8)
    width = reader.read(5)
    values = tuple(reader.read(width, signed=True) for _ in range(4))
    return values, reader.bytes_used


def bitmap_shape(template: Tag, shape_id: int, bitmap_id: int, old_bitmap_id: int) -> Tag:
    data = template.data
    (left, right, top, bottom), fill_start = read_rect(data, 2)
    if data[fill_start] not in (1, 2):
        raise ValueError("Unknown template fill style count")
    fill = fill_start + 1
    for _ in range(data[fill_start]):
        if data[fill] not in (64, 65, 66, 67):
            raise ValueError("Template uses a non-bitmap fill")
        reader = Bits(data, (fill + 3) * 8)
        reader.matrix()
        char_id, = struct.unpack_from("<H", data, fill + 1)
        if char_id == old_bitmap_id:
            # The stock map clips are 2:1, while the original images are
            # 512x1024 portraits. Use a centered crop of the untouched TEX.
            scale, remainder = divmod(right - left, 512)
            if remainder or scale * 1024 < bottom - top:
                raise ValueError("Unexpected preview rectangle")
            offset = top - (scale * 1024 - (bottom - top)) // 2
            updated_data = (
                struct.pack("<H", shape_id) + data[2:fill]
                + struct.pack("<BH", 65, bitmap_id)
                + matrix(scale, left, offset) + data[reader.bytes_used:]
            )
            return Tag(template.code, updated_data, template.long_header)
        fill = reader.bytes_used
    raise ValueError("The original preview bitmap was not found")


def external_image(char_id: int, name: str) -> list[Tag]:
    export = name.encode("ascii")
    source = export + b".tga"
    return [
        Tag(1001, struct.pack("<HHHH", char_id, 13, 512, 1024)
            + bytes([len(export)]) + export + bytes([len(source)]) + source, True),
        Tag(56, struct.pack("<HH", 1, char_id) + export + b"\0"),
    ]


def names_at_end(sprite: Tag) -> frozenset[str]:
    return frozenset(t.data.split(b"\0", 1)[0].decode("ascii")
                     for t in tags(sprite.data, 4) if t.code == 43)


INPUT = Path("C:/Program Files (x86)/Steam/steamapps/common/FEAR Online/FEAR_Online")
STAGE = Path(__file__).resolve().parent
PREVIEWS = STAGE.parent / "map-picker-previews"
TEXTURE_DIR = r"Interface\TEX\Common\Minimap"
MAPS = (
    ("FullTilt", "TAM_FullTilt", "MP_TitleUpdate/epa_city.tex"),
    ("Recess", "FEAR2_Recess_Origin", "MP_TitleUpdate/recess.tex"),
    ("Cockroach", "FEAR2_Cockroach_DLC", "MP_TitleUpdate/hospital.tex"),
    ("Fathom", "FEAR2PO_Fathom_MP", "MP/sealab.tex"),
)
SPECS = (
    ("Game/Interface/GameFlash/Common/Icon_Minimap.gfx",
     "65ee17e6ce944a853459ed5da149b229", 42, 18, 1),
    ("Game/Interface/menu/modules/loadbar.gfx",
     "7aa3c18dc7b538cfd8856ec50283bdb0", 151, 135, 32),
)


def patch_sprite(label: str, sprite: Tag, defs: list[Tag], shape: Tag, bitmap_id: int) -> Tag:
    children = tags(sprite.data, 4)
    if children[-1] != Tag(0, b""):
        raise ValueError(f"{label}: invalid sprite terminator")
    count, = struct.unpack_from("<H", sprite.data, 2)
    if sum(t.code == 1 for t in children) != count:
        raise ValueError(f"{label}: frame count mismatch")
    labels = names_at_end(sprite)
    additions: list[Tag] = []
    has_image = False
    for t in children:
        if t.code == 26 and struct.unpack_from("<H", t.data, 1)[0] == 1:
            has_image = True
        if t.code == 28 and struct.unpack("<H", t.data)[0] == 1:
            has_image = False

    for index, (name, alias, _) in enumerate(MAPS):
        # The SHA-verified stock files use character IDs below 256.
        new_bitmap_id = 1024 + index * 2
        new_shape_id = new_bitmap_id + 1
        texture = f"{TEXTURE_DIR}\\fe2_{name.lower()}.tex"
        defs.extend(external_image(new_bitmap_id, texture))
        defs.append(bitmap_shape(shape, new_shape_id, new_bitmap_id, bitmap_id))

        for key in (name, alias):
            if key in labels:
                raise ValueError(f"{label}: duplicate frame label {key}")
            additions.extend((
                Tag(43, key.encode("ascii") + b"\0", True),
                Tag(26, struct.pack("<BHH", 3 if has_image else 2, 1, new_shape_id)),
                Tag(1, b""),
            ))
            has_image = True

    payload = sprite.data[:2] + struct.pack("<H", count + len(additions) // 3)
    payload += b"".join(t.encode() for t in children[:-1] + additions + children[-1:])
    return Tag(sprite.code, payload, sprite.long_header)


def patch_gfx(path: str, original_md5: str, sprite_id: int, shape_id: int, bitmap_id: int) -> None:
    raw = (INPUT / path).read_bytes()
    if hashlib.md5(raw).hexdigest() != original_md5 or raw[:3] != b"GFX":
        raise ValueError(f"Unexpected baseline: {path}")
    _, rect_end = read_rect(raw, 8)
    tag_start = rect_end + 4
    original = tags(raw, tag_start)
    if b"".join(t.encode() for t in original) != raw[tag_start:]:
        raise ValueError(f"Unable to read Flash tags losslessly: {path}")
    target = next(i for i, t in enumerate(original)
                  if t.code == 39 and struct.unpack_from("<H", t.data)[0] == sprite_id)
    shape = next(t for t in original if t.code == 2 and struct.unpack_from("<H", t.data)[0] == shape_id)
    defs: list[Tag] = []
    replacement = patch_sprite(path, original[target], defs, shape, bitmap_id)
    if not frozenset(key for m in MAPS for key in m[:2]) <= names_at_end(replacement):
        raise ValueError(f"Missing preview frames: {path}")
    update = original[:target] + defs + [replacement] + original[target + 1:]
    header = raw[:tag_start]
    payload = b"".join(t.encode() for t in update)
    header = header[:4] + struct.pack("<I", len(header) + len(payload)) + header[8:]
    output = STAGE / "files" / path.lower()
    output.parent.mkdir(parents=True, exist_ok=True)
    output.write_bytes(header + payload)
    print(f"{path}: {len(raw)} -> {output.stat().st_size} bytes; {len(defs) // 3} previews")


def stage_textures() -> None:
    for name, _, source in MAPS:
        src = PREVIEWS / source
        data = src.read_bytes()
        if data[:4] != b"TEXR" or struct.unpack_from("<II", data, 24) != (1024, 512):
            raise ValueError(f"Unexpected TEX format: {source}")
        output = STAGE / "files/game/interface/tex/common/minimap" / f"fe2_{name.lower()}.tex"
        output.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(src, output)
        print(f"{name}: {hashlib.sha256(data).hexdigest()}")


if __name__ == "__main__":
    stage_textures()
    for spec in SPECS:
        patch_gfx(*spec)
