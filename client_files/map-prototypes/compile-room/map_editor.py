"""Edit box brushes, lights, and multiplayer spawns and export a FEAR SDK world."""

import argparse
import json
import math
from pathlib import Path, PureWindowsPath
import re
import struct
import subprocess
from tempfile import NamedTemporaryFile
import tkinter as tk
from tkinter import filedialog, messagebox, simpledialog, ttk

from export_world import DEFAULT_MATERIAL, export_files


HERE = Path(__file__).resolve().parent
GRID = 16
BOXES = ("wall", "floor", "ceiling", "cover")
TEAMS = {"ffa": "NoTeam", "team1": "Team1", "team2": "Team2"}
COLORS = {
    "wall": "#536478", "floor": "#283542", "ceiling": "#45566b", "cover": "#aa8049",
    "light": "#ffd278", "prefab": "#a9debc",
    "ffa": "#dce3ed", "team1": "#68b9f5", "team2": "#ef8c89",
}
FACE_VERTICES = ((2, 0, 1, 3), (4, 6, 7, 5), (0, 2, 6, 4),
                 (3, 1, 5, 7), (1, 0, 4, 5), (2, 3, 7, 6))
FACE_AXES = ((0, 2), (0, 2), (2, 1), (2, 1), (0, 1), (0, 1))


def fields(kind):
    if kind in BOXES:
        return ("x", "y", "z", "width", "height", "depth")
    if kind == "light":
        return ("x", "y", "z", "radius")
    return ("x", "y", "z", "yaw")


def validate(items):
    occupied = {"roomproperties"}
    for obj in items:
        name = obj["name"]
        kind = obj["kind"]
        if kind not in COLORS or not re.fullmatch(r"[a-zA-Z][a-zA-Z0-9_]{0,29}", name):
            raise ValueError("Use a recognized object type and a unique identifier of up to 30 characters.")
        if name.casefold() in occupied:
            raise ValueError(f"Duplicate object name {name}")
        occupied.add(name.casefold())
        values = [obj[key] for key in fields(kind)]
        if any(type(value) is not int or abs(value) > 30000 for value in values):
            raise ValueError(f"{name} needs integer coordinates and dimensions within ±30,000.")
        if (kind in BOXES and min(values[3:]) <= 0) or (kind == "light" and obj["radius"] <= 0):
            raise ValueError(f"{name} needs positive dimensions.")
        material = obj.get("material", "")
        if material and (kind not in BOXES or not re.fullmatch(r"(?:materials|prefabs)\\[a-zA-Z0-9_.\\ -]+\.mat", material)
                         or ".." in PureWindowsPath(material).parts):
            raise ValueError(f"{name} needs a game-relative material path such as materials\\folder\\surface.mat.")
        if kind == "prefab":
            asset = obj.get("asset", "")
            bounds = obj.get("bounds", ())
            if (not re.fullmatch(r"prefabs\\[a-zA-Z0-9_.\\ -]+\.inst", asset, re.IGNORECASE)
                    or ".." in PureWindowsPath(asset).parts or len(asset) > 240):
                raise ValueError(f"{name} needs an installed .inst path under prefabs.")
            if (len(bounds) != 6 or any(type(value) not in (int, float) or not -30000 <= value <= 30000 for value in bounds)
                    or any(lo > hi for lo, hi in zip(bounds[:3], bounds[3:]))):
                raise ValueError(f"{name} needs six numbers for its local minimum and maximum bounds.")


def box_points(obj):
    x, y, z, w, h, d = (obj[key] for key in fields(obj["kind"]))
    return [(a, b, c) for b in (y, y + h) for c in (z, z + d) for a in (x, x + w)]


def sdk_float(value):
    bits = struct.unpack("<I", struct.pack("<f", value))[0]
    return f"0x{bits:08X}"


def sdk_vector(xyz):
    return " ".join(map(sdk_float, xyz))


def brush(obj):
    result = ["(polyhedron ((color 255 255 255) (pointlist"]
    for pt in box_points(obj):
        result.append(f"({sdk_vector(pt)} 255 255 255 255)")
    result.append(") (polylist (")
    for vertices, axes in zip(FACE_VERTICES, FACE_AXES):
        indices = " ".join(map(str, vertices))
        u, v = (sdk_vector(tuple(int(i == axis) for i in range(3))) for axis in axes)
        origin = sdk_vector((0, 0, 0))
        result.append(fr'(editpoly (f {indices}) (material "Materials\Tutorials\Grid.Mat00") (occlusion "") (mappings (')
        for index in range(5):
            result.append(f"({index} (textureinfo ({origin}) ({u}) ({v})))")
        result.append(")))")
    result.append("))))")
    return "\n".join(result)


def properties(name, values):
    return f'(proplist ((string "Name" () (data "{name}"))\n{values}\n))'


def sdk_world(title, items):
    validate(items)
    boxes = [obj for obj in items if obj["kind"] in BOXES]
    entities = [obj for obj in items if obj["kind"] == "light" or obj["kind"] in TEAMS]
    if not boxes or not all(any(obj["kind"] == kind for obj in entities) for kind in TEAMS):
        raise ValueError("The world needs geometry and at least one spawn for each team and Free-for-All.")
    if not re.fullmatch(r"[a-zA-Z0-9 _-]{1,50}", title):
        raise ValueError("Use letters, numbers, spaces, underscores, or hyphens in the world title.")
    props = ["(proplist ())"]
    nodes = []

    def add(kind, name, values, brush_index=None):
        index = len(props)
        node_type = "brush" if brush_index is not None else "object"
        reference = f"(brushindex {brush_index}) " if brush_index is not None else ""
        nodes.append(f'(worldnode (type {node_type}) {reference}(nodeid {index + 1}) '
                     f'(flags ()) (properties (name "{kind}") (propid {index})))')
        props.append(properties(name, values))

    zero_transform = '(vector "Pos" (hidden distance) (data (vector (0 0 0))))\n' + (
        '(rotation "Rotation" (hidden) (data (eulerangles (0 0 0))))'
    )
    for index, obj in enumerate(boxes):
        add("Brush", obj["name"], '\n'.join((
            '(string "Type" (staticlist) (data "Normal"))',
            '(bool "NotAStep" () (data 0))',
            '(bool "ClipLight" () (data 1))',
            '(real "CreaseAngle" () (data 45))',
            '(string "TangentMethod" (staticlist) (data "World"))',
            '(string "ShadowLOD" (staticlist) (data "Low"))',
            zero_transform,
        )), index)
    add("WorldProperties", "RoomProperties", zero_transform)
    for obj in entities:
        kind = obj["kind"]
        yaw = math.radians(obj.get("yaw", 0))
        pos = " ".join(str(obj[key]) for key in ("x", "y", "z"))
        lines = [f'(vector "Pos" (distance) (data (vector ({pos}))))',
                 f'(rotation "Rotation" () (data (eulerangles (0 {yaw:.8f} 0))))']
        if kind == "light":
            lines.append(f'(real "LightRadius" () (data {obj["radius"]}))')
            lines.append('(color "LightColor" () (data (color (240 240 255))))')
            add("LightPoint", obj["name"], "\n".join(lines))
        else:
            lines.extend((f'(string "Team" () (data "{TEAMS[kind]}"))',
                          '(bool "StartPoint" () (data 1))', '(bool "SpawnPoint" () (data 1))'))
            add("GameStartPoint", obj["name"], "\n".join(lines))
    return "\n".join((
        "(world (header ((versioncode 2)))",
        "(polyhedronlist (", *(brush(obj) for obj in boxes), "))",
        f'(nodehierarchy (worldnode (type null) (label "{title}") (nodeid 1)',
        "(flags (worldroot expanded)) (properties (propid 0)) (childlist (",
        *nodes, "))))", "(globalproplist (", *props, "))", "(navigatorposlist ()))", "",
    ))


def read_project(path):
    data = json.loads(path.read_text(encoding="utf-8-sig"))
    validate(data["objects"])
    return data["title"], data["objects"]


def build_online(title, items, sdk, out, world_path=None, material=DEFAULT_MATERIAL):
    if not world_path:
        slug = re.sub(r"[^a-z0-9]+", "_", title.lower()).strip("_")
        if not slug:
            raise ValueError("The map title needs a letter or number.")
        world_path = f"worlds/mp/tam/{slug}/{slug}"
    relative = PureWindowsPath(world_path)
    if relative.root or relative.drive or ".." in relative.parts or relative.suffix or not relative.name:
        raise ValueError("Use a game-relative world path without an extension.")
    sdk = sdk.resolve()
    worlds = sdk / "Runtime/Game/Worlds"
    compiler = sdk / "Tools/winpacker.exe"
    packers = sdk / "Tools/Packers"
    if not compiler.is_file() or not (packers / "WorldPacker.dll").is_file() or not worlds.is_dir():
        raise ValueError("Select the FEAR SDK directory that contains both Tools and Runtime.")
    source = sdk_world(title, items)
    startup = subprocess.STARTUPINFO()
    startup.dwFlags |= subprocess.STARTF_USESHOWWINDOW
    startup.wShowWindow = subprocess.SW_HIDE
    with NamedTemporaryFile(mode="w", encoding="ascii", prefix="map_editor_", suffix=".World00a",
                            dir=worlds, delete=False) as temporary:
        authoring = Path(temporary.name)
        temporary.write(source)
    packed = authoring.with_suffix(".World00p")
    try:
        # The old packer reads quoted paths with its own command-line parser.
        command = (f'"{compiler}" -file "{authoring}" -PackerDir "{packers}" '
                   "-SkipPropDlg -NoPauseWhenDone -ForceWriteable")
        subprocess.run(
            command, executable=compiler,
            cwd=sdk / "Runtime", timeout=45, startupinfo=startup,
        )
        if not packed.is_file():
            raise ValueError("WorldPacker did not produce a .World00p. Open the source in the SDK for diagnostics.")
        destination = out.joinpath("Game", *relative.parts[:-1])
        brush_materials = []
        for obj in items:
            if obj["kind"] in BOXES and (obj.get("material") or obj.get("collision_only")):
                lo, hi = box_points(obj)[::7]
                brush_materials.append((lo, hi, None if obj.get("collision_only") else obj["material"]))
        export_files(packed, destination, str(relative), material, brush_materials,
                     [obj for obj in items if obj["kind"] == "prefab"])
    finally:
        authoring.unlink(missing_ok=True)
        packed.unlink(missing_ok=True)
    return destination


class Editor:
    def __init__(self, root, path):
        self.root = root
        self.path = path
        self.title, self.objects = read_project(path)
        self.saved = self.project_data()
        self.index = None
        self.drag = None
        self.view = tk.StringVar(value="Floor plan")
        self.status = tk.StringVar(value="")
        self.inputs = {}
        root.title("F.E.A.R. Online Map Editor")
        root.geometry("1100x720")
        root.minsize(820, 540)

        toolbar = ttk.Frame(root, padding=8)
        toolbar.pack(fill="x")
        for label, handler in (("New", self.new), ("Open", self.open), ("Save", self.save), ("Save As", self.save_as),
                               ("Export SDK World", self.export)):
            ttk.Button(toolbar, text=label, command=handler).pack(side="left", padx=3)
        view_select = ttk.Combobox(toolbar, textvariable=self.view, width=14,
                                   values=("Floor plan", "3D cutaway"), state="readonly")
        view_select.pack(side="right")
        view_select.bind("<<ComboboxSelected>>", self.draw)

        pane = ttk.Panedwindow(root, orient="horizontal")
        pane.pack(fill="both", expand=True)
        self.canvas = tk.Canvas(pane, bg="#171f2b", highlightthickness=0)
        pane.add(self.canvas, weight=4)
        sidebar = ttk.Frame(pane, padding=8)
        pane.add(sidebar, weight=1)
        self.list = tk.Listbox(sidebar, height=12, exportselection=False)
        self.list.pack(fill="both", expand=True)
        self.list.bind("<<ListboxSelect>>", self.select_list)
        add_row = ttk.Frame(sidebar)
        add_row.pack(fill="x", pady=6)
        self.new_kind = ttk.Combobox(add_row, values=list(COLORS), state="readonly", width=10)
        self.new_kind.set("cover")
        self.new_kind.pack(side="left")
        ttk.Button(add_row, text="Add", command=self.add).pack(side="left", padx=4)
        ttk.Button(add_row, text="Delete", command=self.delete).pack(side="left")
        self.form = ttk.Frame(sidebar)
        self.form.pack(fill="x")
        ttk.Label(root, textvariable=self.status, padding=(8, 3)).pack(fill="x")
        for sequence, handler in (("<Configure>", self.draw), ("<Button-1>", self.press),
                                  ("<B1-Motion>", self.move), ("<ButtonRelease-1>", self.release)):
            self.canvas.bind(sequence, handler)
        self.refresh()
        root.protocol("WM_DELETE_WINDOW", self.close)

    def refresh(self):
        self.list.delete(0, "end")
        for obj in self.objects:
            self.list.insert("end", f'{obj["name"]}  ·  {obj["kind"]}')
        if self.index is not None:
            self.list.selection_set(self.index)
            self.list.see(self.index)
        self.detail()
        self.draw()

    def detail(self):
        for child in self.form.winfo_children():
            child.destroy()
        self.inputs.clear()
        if self.index is None:
            return
        obj = self.objects[self.index]
        keys = ("name", *fields(obj["kind"]))
        if obj["kind"] in BOXES:
            keys += ("material",)
        elif obj["kind"] == "prefab":
            keys += ("asset", "bounds")
        for row, key in enumerate(keys):
            ttk.Label(self.form, text=key.capitalize()).grid(row=row, column=0, sticky="w")
            initial = obj.get(key, "")
            if key == "bounds":
                initial = " ".join(map(str, initial))
            value = tk.StringVar(value=initial)
            self.inputs[key] = value
            ttk.Entry(self.form, textvariable=value, width=14).grid(row=row, column=1, sticky="ew", padx=4)
        self.form.columnconfigure(1, weight=1)
        ttk.Button(self.form, text="Apply", command=self.apply).grid(row=len(self.inputs), columnspan=2, pady=8)

    def select_list(self, _):
        selection = self.list.curselection()
        if selection:
            self.index = selection[0]
            self.detail()
            self.draw()

    def apply(self):
        obj = self.objects[self.index]
        try:
            values = {}
            for key, var in self.inputs.items():
                if key == "bounds":
                    values[key] = [float(value) for value in var.get().split()]
                elif key in ("name", "material", "asset"):
                    values[key] = var.get()
                else:
                    values[key] = int(var.get())
            replacement = obj | values
            validate(self.objects[:self.index] + [replacement] + self.objects[self.index + 1:])
        except (KeyError, ValueError) as exc:
            messagebox.showerror("Invalid object", str(exc))
            return
        self.objects[self.index] = replacement
        self.refresh()

    def add(self):
        kind = self.new_kind.get()
        names = {obj["name"].casefold() for obj in self.objects}
        index = next(i for i in range(1, len(names) + 2) if f"{kind}{i}" not in names)
        obj = {"name": f"{kind}{index}", "kind": kind, "x": 0, "y": 64, "z": 0}
        if kind in BOXES:
            obj.update(y=0, width=128, height=96, depth=128)
        elif kind == "light":
            obj.update(y=300, radius=650)
        elif kind == "prefab":
            obj.update(y=0, yaw=0, asset=r"prefabs\_global\lights\fluor01a_on_i.inst",
                       bounds=[-110, -14, -14, 110, 0, 14])
        else:
            obj["yaw"] = 0
        self.index = len(self.objects)
        self.objects.append(obj)
        self.refresh()

    def delete(self):
        if self.index is not None:
            self.objects.pop(self.index)
            self.index = None
            self.refresh()

    def draw(self, _=None):
        canvas = self.canvas
        canvas.delete("all")
        iso = self.view.get() == "3D cutaway"

        def project(point):
            x, y, z = point
            return (0.81 * (x - z), 0.41 * (x + z) - y) if iso else (x, z)

        points = [project(pt) for obj in self.objects for pt in (
            box_points(obj) if obj["kind"] in BOXES else [(obj["x"], obj["y"], obj["z"])]
        )]
        if not points:
            return
        left, top = map(min, zip(*points))
        right, bottom = map(max, zip(*points))
        # Frame the scene, then freeze that frame while dragging a brush.
        width, height = canvas.winfo_width(), canvas.winfo_height()
        scale = max(0.001, min((width - 64) / max(128, right - left),
                               (height - 64) / max(128, bottom - top)))
        frame = (scale, (width - (left + right) * scale) / 2,
                 (height - (top + bottom) * scale) / 2)
        self.scale, self.ox, self.oy = self.drag[4] if self.drag else frame

        def to_screen(pt):
            x, y = project(pt)
            return x * self.scale + self.ox, y * self.scale + self.oy

        if not iso:
            for axis, shift, extent in ((0, self.ox, width), (1, self.oy, height)):
                spacing = 128 * self.scale
                if spacing >= 12:
                    dim = height if axis == 0 else width
                    start = shift % spacing
                    while start < extent:
                        coordinates = (start, 0, start, dim) if axis == 0 else (0, start, dim, start)
                        canvas.create_line(*coordinates, fill="#223040")
                        start += spacing
        layers = ("floor", "ceiling", "wall", "cover", "light", "prefab", *TEAMS)
        ordered = sorted(enumerate(self.objects), key=lambda pair: (
            layers.index(pair[1]["kind"]),
            pair[1]["x"] + pair[1]["z"] if iso else pair[0],
        ))
        for index, obj in ordered:
            kind = obj["kind"]
            hit = (f"object{index}",)
            color = COLORS[kind]
            border = "#edce93" if index == self.index else "#91a1b3"
            if kind in BOXES:
                if kind == "ceiling" and index != self.index:
                    continue
                pts = box_points(obj)
                if iso:
                    if kind == "wall":
                        # Leave the lower 80 cm visible so the interior is editable.
                        pts = [(x, min(y, obj["y"] + 80), z) for x, y, z in pts]
                    for face in ((1, 3, 7, 5), (2, 3, 7, 6), (4, 5, 7, 6)):
                        polygon = [coordinate for i in face for coordinate in to_screen(pts[i])]
                        canvas.create_polygon(polygon, fill=color, outline=border, tags=hit)
                else:
                    a = to_screen(pts[0])
                    b = to_screen(pts[7])
                    canvas.create_rectangle(*a, *b, fill=color, outline=border, tags=hit)
            else:
                x, y = to_screen((obj["x"], obj["y"], obj["z"]))
                canvas.create_oval(x-5, y-5, x+5, y+5, fill=color, outline=border, tags=hit)
                if kind in TEAMS:
                    if iso:
                        _, head = to_screen((obj["x"], obj["y"] + 180, obj["z"]))
                        canvas.create_line(x, y, x, head, width=2, fill=color, tags=hit)
                    else:
                        angle = math.radians(obj["yaw"])
                        canvas.create_line(x, y, x + 13 * math.sin(angle), y + 13 * math.cos(angle),
                                           arrow="last", fill=color, tags=hit)
        filename = self.path.name if self.path else self.title
        self.status.set(f"{filename}   |   Centimetres   |   16 cm drag snap"
                        + ("   |   180 cm height guide at spawns" if iso else ""))

    def press(self, event):
        top = self.canvas.gettags("current")
        if not top or not top[0].startswith("object"):
            return
        self.index = int(top[0][6:])
        obj = self.objects[self.index]
        if self.view.get() == "Floor plan":
            self.drag = (event.x, event.y, obj["x"], obj["z"], (self.scale, self.ox, self.oy))
        self.refresh()

    def move(self, event):
        if self.drag:
            x, y, origin_x, origin_z, _ = self.drag
            obj = self.objects[self.index]
            obj["x"] = origin_x + GRID * round((event.x - x) / (GRID * self.scale))
            obj["z"] = origin_z + GRID * round((event.y - y) / (GRID * self.scale))
            self.draw()

    def release(self, _):
        if self.drag:
            self.drag = None
            self.detail()
            self.draw()

    def project_data(self):
        return json.dumps({"title": self.title, "objects": self.objects}, indent=2) + "\n"

    def can_discard(self):
        if self.project_data() == self.saved:
            return True
        return messagebox.askyesno("Unsaved changes", "Discard the changes to this map?")

    def close(self):
        if self.can_discard():
            self.root.destroy()

    def new(self):
        if self.can_discard():
            title = simpledialog.askstring("New map", "Map title")
            if title:
                self.title, self.path, self.objects, self.index = title, None, [], None
                self.saved = self.project_data()
                self.refresh()
                self.status.set(title)

    def open(self):
        if not self.can_discard():
            return
        path = filedialog.askopenfilename(filetypes=(("Map projects", "*.json"),))
        if path:
            try:
                title, objects = read_project(Path(path))
            except (OSError, KeyError, ValueError) as exc:
                messagebox.showerror("Could not open project", str(exc))
                return
            self.path, self.title, self.objects = Path(path), title, objects
            self.index = None
            self.saved = self.project_data()
            self.refresh()

    def save(self):
        if self.path is None:
            self.save_as()
            return
        try:
            validate(self.objects)
            data = self.project_data()
            self.path.write_text(data, encoding="utf-8")
            self.saved = data
            self.status.set(f"Saved {self.path.name}")
        except (OSError, ValueError) as exc:
            messagebox.showerror("Could not save project", str(exc))

    def save_as(self):
        path = filedialog.asksaveasfilename(defaultextension=".json", filetypes=(("Map projects", "*.json"),))
        if path:
            self.path = Path(path)
            self.save()

    def export(self):
        path = filedialog.asksaveasfilename(defaultextension=".World00a", filetypes=(("FEAR SDK world", "*.World00a"),))
        if path:
            try:
                Path(path).write_text(sdk_world(self.title, self.objects), encoding="ascii")
                self.status.set(f"Exported {Path(path).name}")
            except (OSError, ValueError) as exc:
                messagebox.showerror("Could not export world", str(exc))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("project", type=Path, nargs="?", default=HERE / "compile_room.json")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--export", type=Path, help="Write the SDK world without opening the editor")
    mode.add_argument("--build", type=Path, help="Build Online files under this folder")
    parser.add_argument("--sdk", type=Path, help="FEAR SDK directory containing Tools and Runtime")
    parser.add_argument("--world-path", help="Game-relative world path for --build")
    parser.add_argument("--material", default=DEFAULT_MATERIAL, help="Existing Online material used with --build")
    args = parser.parse_args()
    if args.export:
        title, objects = read_project(args.project)
        args.export.write_text(sdk_world(title, objects), encoding="ascii")
    elif args.build:
        if not args.sdk:
            parser.error("--build requires --sdk")
        try:
            title, objects = read_project(args.project)
            print(build_online(title, objects, args.sdk, args.build, args.world_path, args.material))
        except (ValueError, OSError, subprocess.TimeoutExpired) as exc:
            parser.error(str(exc))
    else:
        root = tk.Tk()
        Editor(root, args.project)
        root.mainloop()


if __name__ == "__main__":
    main()
