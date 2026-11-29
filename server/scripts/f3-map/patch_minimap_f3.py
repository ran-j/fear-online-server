"""Add converted F.E.A.R. 3 maps to the map picture (Icon_Minimap.gfx) and the
loading screen (loadbar.gfx), on top of the LIVE movies that already carry the
F.E.A.R. 2 maps (patch_minimap_fear2.py, the script that added those).

Each map gets frames labelled with its display name and its map key showing a
512x1024 portrait texture (Interface\\TEX\\Common\\Minimap\\<file>.tex) through
the same bitmap shape as the stock pictures (the menu shows its centred 2:1
band).

usage: patch_minimap_f3.py <live icon_minimap.gfx> <live loadbar.gfx> <out dir>
"""
import hashlib
import struct
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from patch_minimap_fear2 import Tag, bitmap_shape, external_image, names_at_end, read_rect, tags  # noqa: E402

TEXTURE_DIR = r"Interface\TEX\Common\Minimap"
# (display name, map key, texture file name); ids from FIRST_ID, two per map
MAPS = (("Tarmac", "FEAR3_WU4_Tarmac", "fe3_tarmac"), ("Lockdown", "FEAR3_57_Lockdown", "fe3_lockdown"),
        ("Oil Rig", "FEAR3_AR_OilRig", "fe3_oilrig"))
FIRST_ID = 1040  # the F.E.A.R. 2 maps use 1024..1031; two ids per map from here
# live movie md5, sprite with the map frames, template shape, its bitmap
SPECS = {
    "icon_minimap.gfx": ("9c190028cf81a2bcf28f2c06e4c91832", 42, 18, 1),
    "loadbar.gfx": ("8c9229fbb4835328dc7c389f0b7f7aec", 151, 135, 32),
}


def patch_sprite(label, sprite, defs, shape, bitmap_id):
    children = tags(sprite.data, 4)
    if children[-1] != Tag(0, b""):
        raise ValueError(f"{label}: invalid sprite terminator")
    count, = struct.unpack_from("<H", sprite.data, 2)
    if sum(t.code == 1 for t in children) != count:
        raise ValueError(f"{label}: frame count mismatch")
    labels = names_at_end(sprite)
    has_image = False
    for t in children:
        if t.code == 26 and struct.unpack_from("<H", t.data, 1)[0] == 1:
            has_image = True
        if t.code == 28 and struct.unpack("<H", t.data)[0] == 1:
            has_image = False
    additions = []
    for index, (name, key, texture) in enumerate(MAPS):
        bitmap = FIRST_ID + index * 2
        shape_id = bitmap + 1
        defs.extend(external_image(bitmap, f"{TEXTURE_DIR}\\{texture}.tex"))
        defs.append(bitmap_shape(shape, shape_id, bitmap, bitmap_id))
        for frame in (name, key):
            if frame in labels:
                raise ValueError(f"{label}: duplicate frame label {frame}")
            additions.extend((
                Tag(43, frame.encode("ascii") + b"\0", True),
                Tag(26, struct.pack("<BHH", 3 if has_image else 2, 1, shape_id)),
                Tag(1, b""),
            ))
            has_image = True
    payload = sprite.data[:2] + struct.pack("<H", count + len(additions) // 3)
    payload += b"".join(t.encode() for t in children[:-1] + additions + children[-1:])
    return Tag(sprite.code, payload, sprite.long_header)


def patch(path, out_dir):
    raw = Path(path).read_bytes()
    md5, sprite_id, shape_id, bitmap_id = SPECS[Path(path).name.lower()]
    if hashlib.md5(raw).hexdigest() != md5 or raw[:3] != b"GFX":
        raise ValueError(f"not the live movie: {path}")
    _, rect_end = read_rect(raw, 8)
    start = rect_end + 4
    original = tags(raw, start)
    if b"".join(t.encode() for t in original) != raw[start:]:
        raise ValueError(f"cannot read the tags losslessly: {path}")
    used = set()
    for t in original:
        if t.code in (2, 22, 32, 39, 1001) and len(t.data) >= 2:
            used.add(struct.unpack_from("<H", t.data)[0])
    for i in range(len(MAPS) * 2):
        assert FIRST_ID + i not in used, f"character id {FIRST_ID + i} is taken"
    target = next(i for i, t in enumerate(original)
                  if t.code == 39 and struct.unpack_from("<H", t.data)[0] == sprite_id)
    shape = next(t for t in original if t.code == 2 and struct.unpack_from("<H", t.data)[0] == shape_id)
    defs = []
    replacement = patch_sprite(path, original[target], defs, shape, bitmap_id)
    if not {k for m in MAPS for k in m[:2]} <= names_at_end(replacement):
        raise ValueError(f"missing frames: {path}")
    update = original[:target] + defs + [replacement] + original[target + 1:]
    payload = b"".join(t.encode() for t in update)
    header = raw[:start]
    header = header[:4] + struct.pack("<I", len(header) + len(payload)) + header[8:]
    out = Path(out_dir) / Path(path).name
    out.write_bytes(header + payload)
    print(f"{Path(path).name}: {len(raw)} -> {out.stat().st_size} bytes, frames {sorted(names_at_end(replacement))}")


if __name__ == "__main__":
    for p in sys.argv[1:3]:
        patch(p, sys.argv[3])
