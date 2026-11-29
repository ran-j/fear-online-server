# F.E.A.R. 3 material graphs: the colour a material really shows.
#
# A F.E.A.R. 3 material builds its Diffuse Albedo from nodes: textures (or
# single channels of them), tint colours, scalars, add / multiply / blend.
# F.E.A.R. Online's diffuse shader takes one colour texture, so copying the
# first texture showed the wrong thing whenever the graph did more than
# "texture RGBA": the grey door of Lockdown's cell block (Doors_D_Grey:
# 0.75 x detail.Green + diffuse, its diffuse alone mean 41/255) drew nearly
# black.
#
# evaluate() runs the Diffuse Albedo part of the graph per texel, in the UV
# space of its main texture, and returns the colour image. Inputs that do not
# live in that UV space are taken as constants: textures on other UVs (tiled
# detail maps, second UV set) as their mean colour, view-dependent ones
# (reflection / cube maps, fresnel) as 0, vertex colour as white. A graph with
# a node it does not know gives None (the caller keeps its old behaviour).
import io
import re

import numpy as np

import rorf
import texconv

MAX_SIDE = 1024


def parse(text):
    """Nodes (list of dicts: type + scalar props + file / palette / value) and edges of a graph dump."""
    nodes, edges = [], []
    sec = cur = None
    for line in text.splitlines():
        if line.startswith('Nodes:'):
            sec = 'n'
            continue
        if line.startswith('Edges:'):
            sec = 'e'
            continue
        if line and not line.startswith(' '):
            sec = None
            continue
        if sec == 'n':
            m = re.match(r'^    (\w+):\s*$', line)
            if m:
                cur = {'type': m.group(1)}
                nodes.append(cur)
                continue
            if cur is None:
                continue
            m = re.match(r'^        (\w+) = (.*)$', line)
            if m:
                cur[m.group(1)] = m.group(2)
            m = re.match(r"^            file = '(.*)'", line)
            if m:
                cur['file'] = m.group(1)
            m = re.match(r'^                Value = (\[[-0-9., e]*\])', line)
            if m and cur['type'] == 'ComponentRandomColor':
                cur.setdefault('palette', []).append([float(v) for v in m.group(1)[1:-1].split(',')])
        elif sec == 'e':
            if re.match(r'^    edge:', line):
                cur = {}
                edges.append(cur)
                continue
            m = re.match(r"^        (\w+) = '?([^']*)'?$", line)
            if m and cur is not None:
                cur[m.group(1)] = int(m.group(2)) if m.group(1).endswith('node') else m.group(2)
    return nodes, edges


def _floats(s, n=4):
    try:
        v = [float(x) for x in s.strip()[1:-1].split(',')]
    except (ValueError, AttributeError):
        return None
    return (v + [0.0] * n)[:n]


class Unsupported(Exception):
    pass


class Graph:
    def __init__(self, data, read):
        r = rorf.Rorf(data)
        buf = io.StringIO()
        r.dump(out=buf)
        self.nodes, self.edges = parse(buf.getvalue())
        self.read = read  # f3 path -> bytes or None
        self.images = {}
        self.memo = {}
        self.shape = None
        # (tile u, tile v, offset u, offset v) the converted mesh's UVs get (main_uv): textures
        # behind that same UV transform are in the main UV space, plain UV Channel 1 ones are not
        self.main_xf = None

    def inputs(self, k):
        return {e['input_name']: (e['output_node'], e['output_name']) for e in self.edges if e['input_node'] == k}

    def root_input(self, name):
        e = next((e for e in self.edges if e['input_node'] == 0 and e['input_name'] == name), None)
        return (e['output_node'], e['output_name']) if e else None

    def feeds(self, a, k, seen=None):
        """Whether node a is part of the graph feeding node k."""
        seen = seen if seen is not None else set()
        if a == k:
            return True
        if k in seen:
            return False
        seen.add(k)
        return any(self.feeds(a, src[0], seen) for src in self.inputs(k).values())

    def uses(self, k, types, seen=None):
        """Whether the part of the graph feeding node k has a node of one of these types (no 'Component')."""
        seen = seen if seen is not None else set()
        if k in seen:
            return False
        seen.add(k)
        if self.nodes[k]['type'][9:] in types:
            return True
        return any(self.uses(src[0], types, seen) for name, src in self.inputs(k).items() if name != 'UVs')

    # textures ------------------------------------------------------------
    def image(self, path):
        if path not in self.images:
            data = self.read(path)
            img = None
            if data:
                try:
                    info, raw = texconv.read_tif(data)
                    if info.get('frames', 1) == 1 and info.get('depth', 1) == 1:
                        img = np.asarray(texconv.decode(info['mode'], info['width'], info['height'], raw), np.float32)
                        if img.ndim == 2:
                            img = np.repeat(img[..., None], 4, -1)
                            img[..., 3] = 255.0
                        elif img.shape[-1] == 3:
                            img = np.concatenate([img, np.full(img.shape[:2] + (1,), 255.0, np.float32)], -1)
                        img /= 255.0
                except (ValueError, AssertionError, KeyError, TypeError):
                    img = None
            self.images[path] = img
        return self.images[path]

    def uv_space(self, k):
        """'main': the mesh's first UV set as it is; 'other': anything else (tiled, second set,
        reflection...); 'view': view-dependent (constant 0)."""
        src = self.inputs(k).get('UVs')
        if not src:
            return 'main'
        n = self.nodes[src[0]]['type'][9:]
        if n == 'MeshAttribute' and src[1] == 'UV Channel 1':
            return 'main' if self.main_xf is None else 'other'
        if n == 'TransformUVs2' and self.main_xf is not None and self.uv_xf(src[0]) == self.main_xf:
            return 'main'
        if n in ('ReflectionVectorViewspace', 'RefractionVector', 'ScreenUVs', 'TransformVectorFromViewToWorld',
                 'TransformVectorFromModelToView'):
            return 'view'
        return 'other'

    def uv_xf(self, k):
        """(tile u, tile v, offset u, offset v) of TransformUVs2 node k when it transforms UV Channel 1
        by constants without rotation, else None."""
        n = self.nodes[k]
        if n['type'] != 'ComponentTransformUVs2':
            return None
        src = self.inputs(k).get('uvs')
        if not src or self.nodes[src[0]]['type'] != 'ComponentMeshAttribute' or src[1] != 'UV Channel 1':
            return None
        try:
            off = self.arg(k, 'offset', 0.0).reshape(-1, 4)
            tile = self.arg(k, 'tiling', 1.0).reshape(-1, 4)
            rot = self.arg(k, 'rotation', 0.0).reshape(-1, 4)
        except (Unsupported, ValueError):
            return None
        if len(off) != 1 or len(tile) != 1 or len(rot) != 1 or abs(float(rot[0, 0])) > 1e-6:
            return None
        xf = tuple(round(float(v), 5) for v in (tile[0, 0], tile[0, 1], off[0, 0], off[0, 1]))
        return xf if xf[0] > 0 and xf[1] > 0 else None

    def pick_shape(self, k, seen=None):
        """Size of the largest main-UV texture feeding node k."""
        seen = seen if seen is not None else set()
        if k in seen:
            return
        seen.add(k)
        n = self.nodes[k]
        if n['type'] in ('ComponentTexture', 'ComponentNamedTexture') and self.uv_space(k) == 'main' and n.get('file'):
            img = self.image(n['file'])
            if img is not None and (self.shape is None or img.shape[0] * img.shape[1] > self.shape[0] * self.shape[1]):
                self.shape = img.shape[:2]
        for src in self.inputs(k).values():
            self.pick_shape(src[0], seen)

    def texture(self, k, out):
        n = self.nodes[k]
        space = self.uv_space(k)
        if space == 'view' or not n.get('file'):
            return np.zeros((1, 1, 4), np.float32)
        img = self.image(n['file'])
        if img is None:
            raise Unsupported('texture ' + n.get('file', '?'))
        if space == 'other' or img.shape[:2] != self.shape:
            if space == 'main':
                from PIL import Image
                img = np.stack([np.asarray(Image.fromarray(img[..., c]).resize((self.shape[1], self.shape[0]), Image.BILINEAR))
                                for c in range(4)], -1)
            else:
                img = img.reshape(-1, 4).mean(0).reshape(1, 1, 4)
        return self.channel(img, out)

    @staticmethod
    def channel(v, out):
        c = {'Red': 0, 'Red / U': 0, 'Green': 1, 'Green / V': 1, 'Blue': 2, 'Alpha': 3}.get(out)
        if c is None:
            return v
        return np.repeat(v[..., c:c + 1], 4, -1)

    # evaluation ----------------------------------------------------------
    def value(self, k, out):
        key = (k, out)
        if key not in self.memo:
            self.memo[key] = self._value(k, out)
        return self.memo[key]

    def arg(self, k, name, default):
        src = self.inputs(k).get(name)
        if not src:
            return np.full((1, 1, 4), default, np.float32) if np.isscalar(default) else np.asarray(default, np.float32).reshape(1, 1, 4)
        return self.value(*src)

    def _value(self, k, out):
        n = self.nodes[k]
        t = n['type'][9:]
        if t in ('Texture', 'NamedTexture'):
            return self.texture(k, out)
        if t in ('Scalar', 'NamedScalar'):
            try:
                return np.full((1, 1, 4), float(n.get('value', '0')), np.float32)
            except ValueError:
                raise Unsupported('scalar')
        if t in ('NamedColor', 'SolidColor'):
            v = _floats(n.get('value') or n.get('color'))
            if v is None:
                raise Unsupported('colour')
            v[3] = 1.0
            return self.channel(np.asarray(v, np.float32).reshape(1, 1, 4), out)
        if t == 'RandomColor':
            pal = n.get('palette') or [[0.5, 0.5, 0.5, 0.0]]
            v = np.mean(np.asarray(pal, np.float32), 0)
            v[3] = 1.0
            return v.reshape(1, 1, 4)
        if t == 'MeshAttribute':
            if out == 'Vertex Color 1':
                return np.ones((1, 1, 4), np.float32)
            raise Unsupported('mesh attribute ' + out)
        if t == 'Add':
            return self.arg(k, 'A', 0.0) + self.arg(k, 'B', 0.0)
        if t == 'Multiply':
            return self.arg(k, 'A', 1.0) * self.arg(k, 'B', 1.0)
        if t == 'Negate':
            return -self.arg(k, 'A', 0.0)
        if t == 'Reciprocal':
            a = self.arg(k, 'A', 1.0)
            return 1.0 / np.where(np.abs(a) < 1e-3, 1e-3, a)
        if t == 'SquareRoot':
            return np.sqrt(np.maximum(self.arg(k, 'A', 0.0), 0.0))
        if t in ('PassThrough', 'PixelOptimize'):
            return self.arg(k, 'A', 0.0)
        if t == 'Clamp2':
            return np.clip(self.arg(k, 'A', 0.0), self.arg(k, 'Min', 0.0), self.arg(k, 'Max', 1.0))
        if t == 'BlendLinear':
            a, b, m = self.arg(k, 'A', 0.0), self.arg(k, 'B', 0.0), self.arg(k, 'Mix Amount', 0.5)
            return a + (b - a) * m
        if t == 'BlendOverlay':
            a, b = self.arg(k, 'A', 0.0), self.arg(k, 'B', 0.5)
            return np.where(a < 0.5, 2 * a * b, 1 - 2 * (1 - a) * (1 - b))
        if t == 'Splitter':
            return self.channel(self.arg(k, 'RGBA / UV', 0.0), out)
        if t == 'Combiner':
            parts = [self.arg(k, nm, d)[..., :1] for nm, d in (('Red / U', 0.0), ('Green / V', 0.0), ('Blue', 0.0), ('Alpha', 1.0))]
            shape = np.broadcast_shapes(*[p.shape for p in parts])
            return np.concatenate([np.broadcast_to(p, shape) for p in parts], -1)
        if t == 'DotProduct3':
            d = (self.arg(k, 'A', 0.0)[..., :3] * self.arg(k, 'B', 0.0)[..., :3]).sum(-1, keepdims=True)
            return np.repeat(d, 4, -1)
        if t == 'ColorEnhance2':
            a = self.arg(k, 'A', 0.0)
            b, c, s = self.arg(k, 'Brightness', 0.0), self.arg(k, 'Contrast', 1.0), self.arg(k, 'Saturation', 1.0)
            v = (a - 0.5) * c + 0.5 + b
            grey = v[..., :3].mean(-1, keepdims=True)
            rgb = grey + (v[..., :3] - grey) * s[..., :1]
            return np.concatenate([rgb, np.broadcast_to(a[..., 3:], rgb.shape[:-1] + (1,))], -1)
        if t == 'Threshold':
            a, th = self.arg(k, 'A', 0.0), self.arg(k, 'Threshold', 0.5)
            return np.where(a >= th, a, 0.0)
        if t == 'SplitNumber':
            a = self.arg(k, 'Number', 0.0)
            return a - np.floor(a)
        if t in ('Animate', 'Animate2', 'FastFresnel2', 'IsFrontFace'):
            return np.zeros((1, 1, 4), np.float32)
        raise Unsupported(t)


def diffuse(data, read, avoid=(), xf=None):
    """(rgb uint8 image, plain) for a material: plain = the Diffuse Albedo is one main-UV
    texture's RGBA (nothing to compute; image None). None: the graph can't be evaluated, or
    its Diffuse Albedo uses a node type named in avoid (e.g. 'MeshAttribute')."""
    try:
        g = Graph(data, read)
    except Exception:  # noqa: BLE001 - an unreadable graph: the caller keeps its old way
        return None
    g.main_xf = xf
    src = g.root_input('Diffuse Albedo')
    if not src:
        return None
    n = g.nodes[src[0]]
    if n['type'] in ('ComponentTexture', 'ComponentNamedTexture') and src[1] == 'RGBA' and g.uv_space(src[0]) == 'main':
        return None, True
    if avoid and g.uses(src[0], avoid):
        return None
    g.pick_shape(src[0])
    if g.shape is None:
        return None
    h, w = g.shape
    while max(h, w) > MAX_SIDE:
        h, w = max(4, h // 2), max(4, w // 2)
    if (h, w) != g.shape:
        g.shape = (h, w)
    try:
        v = g.value(*src)
    except (Unsupported, ValueError):
        return None
    v = np.broadcast_to(v, (h, w, 4))[..., :3]
    return np.ascontiguousarray((np.clip(v, 0.0, 1.0) * 255.0 + 0.5).astype(np.uint8)), False


OPACITY_EDGE = 0.01  # F.E.A.R. 3 draws a masked texel where its Opacity Mask is above 0 (masks are
OPACITY_GAIN = 2.0   # authored as "alpha - 0.5", "green - 0.5", "alpha - 0.9"); the alpha-test shader
                     # here draws alpha >= 128: mask m -> 0.5 + GAIN * (m - EDGE), so soft edges stay soft


def opacity(data, read, shape, xf=None):
    """The Opacity Mask of a material as a uint8 (h, w) alpha image in its main UV space (resized to
    shape), for an alpha test at 128; or None when it has none / can't be evaluated (vertex colour,
    unknown nodes)."""
    try:
        g = Graph(data, read)
    except Exception:  # noqa: BLE001
        return None
    g.main_xf = xf
    src = g.root_input('Opacity Mask')
    if not src or g.uses(src[0], ('MeshAttribute',)):
        return None
    g.shape = tuple(shape)
    try:
        v = g.value(*src)
    except (Unsupported, ValueError):
        return None
    v = np.broadcast_to(v, tuple(shape) + (4,))[..., 0]
    a = 0.5 + OPACITY_GAIN * (v - OPACITY_EDGE)
    return np.ascontiguousarray((np.clip(a, 0.0, 1.0) * 255.0 + 0.5).astype(np.uint8))


def main_uv(data, read, diffuse_file):
    """(tile u, tile v, offset u, offset v) of the UV transform in front of the material's diffuse
    texture (Lockdown's cement floor: 3 x 3 tiles; the converted mesh drew it once, stretched),
    or None when it is read on the mesh's UVs as they are."""
    try:
        g = Graph(data, read)
    except Exception:  # noqa: BLE001
        return None
    want = _norm(diffuse_file)
    hits = [k for k, n in enumerate(g.nodes) if n['type'] in ('ComponentTexture', 'ComponentNamedTexture')
            and _norm(n.get('file') or '') == want]
    src = g.root_input('Diffuse Albedo')
    feeding = [k for k in hits if src and g.feeds(k, src[0])]
    for k in feeding or hits:
        uv = g.inputs(k).get('UVs')
        if not uv:
            return None
        return g.uv_xf(uv[0])
    return None


def _norm(p):
    p = p.replace(chr(92), '/').lower()
    while '//' in p:
        p = p.replace('//', '/')
    return p.lstrip('/')


def masked(data, read):
    """Whether a material is a cut-out in F.E.A.R. 3: no blending, an Opacity Mask fed by the graph."""
    try:
        g = Graph(data, read)
    except Exception:  # noqa: BLE001
        return False
    root = g.nodes[0] if g.nodes else {}
    return root.get('blending', "'None'").strip("'") == 'None' and g.root_input('Opacity Mask') is not None
