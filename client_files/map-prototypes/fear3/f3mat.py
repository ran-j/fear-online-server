# F.E.A.R. 3 materials -> F.E.A.R. Online materials and textures.
#
# A F.E.A.R. 3 material (.dsMaterial) is a shader graph; its ComponentTexture
# nodes name the textures. The converter keeps the colour (diffuse) and normal
# textures and writes a plain F.E.A.R. Online material for them:
#   opaque      shaders\solid\diffuse.fxo             (template: grass01.mat)
#   cut-out     shaders\solid\specular_alphatest.fxo  (template: grass02.mat)
# Shared template materials (Assets\templates\...) name no textures; for those
# the textures next to the model (<model folder>\*_dif.tif, *_nor.tif) are used.
#
# Textures: DXT1/3/5, 8888 and L8 images are copied into a DDS as they are.
# Normal maps: F.E.A.R. Online and F.E.A.R. 3 both keep X in alpha and Y in
# green of a DXT5 ("DXT5nm"); other normal maps are re-encoded that way.
#
# Output paths: materials\f3\<F.E.A.R. 3 path without extension>.mat / .tex
import io
import os
import re
import struct

import numpy as np

import assets
import f3graph
import ltmi
import rorf
import texconv

BS = chr(92)
TEMPLATE_OPAQUE = BS.join(('materials', '-botton', 'graund', 'grass01.mat'))
TEMPLATE_CLIP = BS.join(('materials', '-botton', 'graund', 'grass02.mat'))
TEMPLATE_SKY = BS.join(('materials', '_global', 'alma', 'almafakesky01.mat'))  # emissive_hdr_scale.fxo
FLAT_NORMAL = BS.join(('materials', '_global', 'solids', 'flat_normal_map.tex'))
FLAT_BLACK = BS.join(('materials', '_global', 'solids', 'flat_black.tex'))
PREFIX = BS.join(('materials', 'f3'))
# colour textures computed from the F.E.A.R. 3 material graph (f3graph); env BAKE_GRAPHS=0: off
BAKE_GRAPHS = os.environ.get('BAKE_GRAPHS', '1') != '0'
BAKE_AVOID = ('MeshAttribute', 'ColorEnhance2')  # graphs with these keep their plain texture
MASK_CUTOUTS = os.environ.get('MASK_CUTOUTS', '1') != '0'  # Opacity Mask materials become cut-outs
BAKE_DARK = 60.0  # mean below which a plain diffuse counts as too dark
BAKE_MAX = 200.0  # a computed colour brighter than this on average is taken as wrong
BAKE_GAIN = 1.4  # the computed colour is used where it is this much brighter than the plain texture
# Converted levels have no baked lighting (the stock maps' light volumes), so
# every surface glows with a darker copy of its colour texture; lights add on top.
# Glow brightness (0..255 average of the glow copy): tests on 2026-11-27 -
# a fixed 50% was blinding white, a fixed 15% (about 21 on Tarmac, 13 on
# Lockdown) was too bright on Tarmac and too dark on Lockdown / Oil Rig.
GLOW_TARGET = 18.0
# paint colours for materials named after one (F.E.A.R. 3 takes them from named colours in the graph)
TINTS = [('red', (150, 48, 38)), ('blue', (44, 74, 118)), ('green', (56, 92, 58)), ('grey', (118, 118, 114)),
         ('gray', (118, 118, 114)), ('black', (46, 46, 50)), ('yellow', (176, 142, 44)), ('orange', (178, 92, 34)),
         ('white', (190, 190, 184))]
GLOW = os.environ.get('GLOW', '1') != '0'  # off once baked light volumes light the level
GLOW_MIN, GLOW_MAX = 0.06, 0.40
SKY_GAIN = 3.0

# Surface ids (SurfaceFlags) of stock materials, by kind
SURFACES = [
    (('chainlink', 'chain_link', 'chainfence', 'netting'), 240),  # Chainfence (stock Kill House's fences)
    (('catwalk', 'grating'), 27),  # Metal_Catwalk
    (('barrel',), 28),  # Metal_Barrel
    (('glass', 'window'), 40),
    (('fabric', 'cloth', 'carpet', 'tarp', 'canvas', 'seat'), 81),
    (('plastic', 'cone', 'rubber', 'tire'), 57),
    (('wood', 'crate_wood', 'pallet', 'plywood'), 30),
    (('tile',), 43),
    (('brick',), 10),
    (('metal', 'container', 'crate', 'airplane', 'plane', 'truck', 'trolley', 'ladder', 'crane', 'fence', 'railing',
      'jetway', 'pipe', 'vent', 'barrel', 'car', 'vehicle', 'door', 'light', 'pole', 'sign', 'gate', 'stair', 'rail',
      'generator', 'helipad', 'boiler', 'tank', 'forklift', 'cart', 'steel', 'tower', 'hangar'), 20),
]
SURFACE_DEFAULT = 35  # concrete


def surface_of(name):
    n = name.lower()
    for keys, sid in SURFACES:
        if any(k in n for k in keys):
            return sid
    return SURFACE_DEFAULT


def game_path(f3_path, ext):
    p = assets.norm(f3_path).rsplit('.', 1)[0].replace('/', BS)
    return PREFIX + BS + p + ext


def _coverage_mips(levels, ref=128):
    """Mip levels of a cut-out with the alpha of each smaller level scaled so that as many texels pass
    the alpha test (ref) as in the full-size image. Plain averaging thinned a chain-link fence from
    20% coverage to 0 at 32x32: fences and gates vanished a few metres away."""
    if not levels:
        return levels
    want = float((levels[0][..., 3] >= ref).mean())
    out = [levels[0]]
    for lv in levels[1:]:
        a = lv[..., 3].astype(np.float32)
        lv = lv.copy()
        if want <= 0.0 or want >= 1.0 or a.max() <= 0:
            out.append(lv)
            continue
        cut = float(np.quantile(a, 1.0 - want))  # this level's alpha that the wanted share of texels reaches
        if cut > 0:
            lv[..., 3] = np.clip(a * (ref / cut), 0, 255).round().astype(np.uint8)
        out.append(lv)
    return out


def texture_kind(path):
    base = assets.norm(path).rsplit('/', 1)[-1].rsplit('.', 1)[0]
    if re.search(r'(_|^)(nor|nrm|normal|norm|n)\d*$', base) or base.endswith('_nor') or 'normal' in base:
        return 'normal'
    if re.search(r'(_|^)(dif|diff|diffuse|col|color|d)\d*$', base):
        return 'diffuse'
    if re.search(r'(_|^)(det|detail|spc|spec|ref|cub|cm|env|em|emi|mask|msk|gradient|noise)', base) or 'noisetile' in base:
        return 'other'
    return 'maybe'


def _mips(rgba, count):
    out = [rgba]
    a = rgba.astype(np.float32)
    for _ in range(count - 1):
        h, w = a.shape[:2]
        if h < 2 and w < 2:
            break
        h2, w2 = max(1, h // 2), max(1, w // 2)
        a = a[:h2 * 2 if h > 1 else 1, :w2 * 2 if w > 1 else 1]
        if h > 1:
            a = (a[0::2] + a[1::2]) / 2
        if w > 1:
            a = (a[:, 0::2] + a[:, 1::2]) / 2
        out.append(a.round().clip(0, 255).astype(np.uint8))
    return out


def encode_dxt5nm(xy):
    """DXT5 blocks of a normal map: X (0..255) in alpha, Y in green. xy: (h, w, 2) uint8."""
    h, w = xy.shape[:2]
    ph, pw = (h + 3) // 4 * 4, (w + 3) // 4 * 4
    pad = np.zeros((ph, pw, 2), np.uint8)
    pad[:h, :w] = xy
    if ph > h:
        pad[h:, :w] = xy[h - 1:h]
    if pw > w:
        pad[:, w:] = pad[:, w - 1:w]
    blk = pad.reshape(ph // 4, 4, pw // 4, 4, 2).transpose(0, 2, 1, 3, 4).reshape(-1, 16, 2).astype(np.int32)
    x, y = blk[:, :, 0], blk[:, :, 1]
    # alpha (X): a0 > a1, 8 levels
    a0, a1 = x.max(1), x.min(1)
    same = a0 == a1
    a0 = np.where(same & (a0 < 255), a0 + 1, a0)
    a1 = np.where(same & (a0 == a1), a1 - 1, a1)
    levels = np.stack([a0, a1] + [((8 - k) * a0 + (k - 1) * a1) // 7 for k in range(2, 8)], 1)
    asel = np.abs(x[:, :, None] - levels[:, None, :]).argmin(2).astype(np.uint64)
    abits = np.zeros(len(blk), np.uint64)
    for i in range(16):
        abits |= asel[:, i] << np.uint64(3 * i)
    # colour (Y in green, 6 bits): c0 > c1 for the 4-colour mode
    g0, g1 = (y.max(1) * 63 + 127) // 255, (y.min(1) * 63 + 127) // 255
    eq = g0 == g1
    g0 = np.where(eq & (g0 < 63), g0 + 1, g0)
    g1 = np.where(eq & (g0 == g1), g1 - 1, g1)
    c0, c1 = g0 << 5, g1 << 5
    v0, v1 = g0 * 255 // 63, g1 * 255 // 63
    pal = np.stack([v0, v1, (2 * v0 + v1) // 3, (v0 + 2 * v1) // 3], 1)
    csel = np.abs(y[:, :, None] - pal[:, None, :]).argmin(2).astype(np.uint32)
    cbits = np.zeros(len(blk), np.uint32)
    for i in range(16):
        cbits |= csel[:, i] << np.uint32(2 * i)
    out = np.zeros((len(blk), 16), np.uint8)
    out[:, 0] = a0
    out[:, 1] = a1
    for i in range(6):
        out[:, 2 + i] = ((abits >> np.uint64(8 * i)) & np.uint64(255)).astype(np.uint8)
    out[:, 8] = c0 & 255
    out[:, 9] = c0 >> 8
    out[:, 10] = c1 & 255
    out[:, 11] = c1 >> 8
    for i in range(4):
        out[:, 12 + i] = (cbits >> np.uint32(8 * i)) & 255
    return out.tobytes()


class Converter:
    def __init__(self, store, online):
        """store: F.E.A.R. 3 assets.Assets; online: ltar.Game of the F.E.A.R. Online install."""
        self.store = store
        self.templates = {'opaque': online.read(TEMPLATE_OPAQUE), 'clip': online.read(TEMPLATE_CLIP),
                          'sky': online.read(TEMPLATE_SKY)}
        self.files = {}  # game path -> bytes
        self.clip_out = set()  # alpha-tested materials written
        self.two_sided = set()  # materials F.E.A.R. 3 draws from both sides (fences, nets, thin walls)
        self.uv_xf = {}  # material -> (tile u, tile v, offset u, offset v) for the mesh UVs (f3graph.main_uv)
        self.materials = {}  # (material, model) -> game path or None
        self.textures = {}  # (f3 path, kind) -> game path or None
        self.notes = {'materials': 0, 'fallback': 0, 'textures': 0, 'reencoded': 0, 'bad_textures': 0, 'skipped': 0}

    def texture(self, path, kind):
        key = (assets.norm(path), kind)
        if key in self.textures:
            return self.textures[key]
        out = None
        data = self.store.read(path)
        if data:
            try:
                info, img = texconv.read_tif(data)
                mode = info['mode']
                if kind == 'normal':
                    w, h = info['width'], info['height']
                    rgba = texconv.decode(mode, w, h, img) if (texconv.block_bytes(mode) or mode == b'8888') else None
                    if rgba is not None and mode == b'DXT5' and rgba[..., 0].mean() < 8:
                        tex = texconv.tex(info, img)  # already X in alpha, Y in green
                    elif rgba is not None:
                        levels = _mips(rgba, max(1, info['mips']))
                        blocks = b''.join(encode_dxt5nm(np.stack([lv[..., 0], lv[..., 1]], -1)) for lv in levels)
                        tex = texconv.tex(dict(info, mode=b'DXT5', mips=len(levels)), blocks)
                        self.notes['reencoded'] += 1
                    else:
                        tex = None
                elif kind == 'emissive':
                    # a darker half-size copy of the colour texture: the glow
                    # that keeps the surface visible without baked lighting
                    # the glow aims at the same brightness on every surface:
                    # a fixed fraction made bright concrete (Tarmac) glare and
                    # dark metal (Lockdown, Oil Rig) stay dark
                    rgb = texconv.decode(mode, info['width'], info['height'], img)[..., :3]
                    mean = float(rgb.mean()) or 1.0
                    factor = min(max(GLOW_TARGET / mean, GLOW_MIN), GLOW_MAX)
                    tex = texconv.tex(*texconv.dimmed(info, img, factor))
                elif kind == 'sky':
                    # an opaque colour copy, brightened (the sky textures are dark)
                    w, h = info['width'], info['height']
                    rgba = texconv.decode(mode, w, h, img)
                    rgb = np.clip(rgba[..., :3].astype(np.float32) * SKY_GAIN, 0, 255).astype(np.uint8)
                    from PIL import Image
                    small = np.asarray(Image.fromarray(rgb).resize((max(4, w // 2), max(4, h // 2)), Image.LANCZOS))
                    tex = texconv.tex_dxt1(np.ascontiguousarray(small), 6)
                else:
                    tex = texconv.tex(info, img)
                if tex:
                    out = game_path(path, {'emissive': '_e.tex', 'sky': '_sky.tex'}.get(kind, '.tex'))
                    self.files[out] = tex
                    self.notes['textures'] += 1
            except (ValueError, AssertionError, KeyError) as e:
                self.notes['bad_textures'] += 1
                print('texture %s: %s' % (path, e))
        self.textures[key] = out
        return out

    def mean_rgb(self, path):
        """Average colour of a texture's top mip, or None."""
        try:
            info, img = texconv.read_tif(self.store.read(path))
            return texconv.decode(info['mode'], info['width'], info['height'], img)[..., :3].reshape(-1, 3).mean(0)
        except Exception:  # noqa: BLE001
            return None

    def tinted(self, det, material, tint):
        """Diffuse for materials whose colour comes from a named colour in the F.E.A.R. 3 material graph
        (Oil Rig's cargo containers: a near-black grime map, the paint a tint over a detail texture):
        the detail texture's shading times the tint (or the detail texture itself without one)."""
        key = (assets.norm(det), 'tint', tint)
        if key in self.textures:
            return self.textures[key]
        out = None
        try:
            info, img = texconv.read_tif(self.store.read(det))
            rgb = texconv.decode(info['mode'], info['width'], info['height'], img)[..., :3].astype(np.float32)
            if tint:
                lum = rgb.mean(-1, keepdims=True)
                rgb = np.asarray(tint, np.float32) * (lum / max(float(lum.mean()), 1.0))
            else:
                rgb = rgb * 0.85
            out = game_path(material, '_tint.tex')
            self.files[out] = texconv.tex_dxt1(np.ascontiguousarray(np.clip(rgb, 0, 255).astype(np.uint8)), 8)
            self.notes['textures'] += 1
        except Exception as e:  # noqa: BLE001
            print('tinted %s: %s' % (det, e))
        self.textures[key] = out
        return out

    def graph(self, material):
        """(texture paths, clip, blending) of a F.E.A.R. 3 material, or None."""
        data = self.store.read(material) if material else None
        if not data:
            return None
        r = rorf.Rorf(data)
        buf = io.StringIO()
        r.dump(out=buf)
        text = buf.getvalue()
        files = re.findall(r"file = '([^']+\.tif)'", text, re.I)
        blending = (re.search(r"blending = '(\w+)'", text) or [None, 'None'])[1]
        clip = 'clip' in material.lower() or 'ComponentThreshold' in text or "alphaTest = True" in text
        self._two = 'two_sided = True' in text
        return files, clip, blending

    def convert(self, material, model):
        """Game path of the F.E.A.R. Online material for a model part; None: use a stock one;
        'skip': leave the part out (blended decals, glows, fog)."""
        key = (assets.norm(material or ''), assets.norm(model or ''))
        if key in self.materials:
            return self.materials[key]
        self._two = False
        g = self.graph(material)
        two = self._two
        files, clip, blending = g if g else ([], 'clip' in (material or '').lower(), 'None')
        # F.E.A.R. 3 cut-outs that say so only through the graph: no blending, an Opacity Mask
        # (Lockdown's catwalk grating, floor papers, laundry carts, chain-link fence drew solid)
        mask_cut = bool(g) and not clip and blending == 'None' and MASK_CUTOUTS and f3graph.masked(self.store.read(material), self.store.read)
        clip = clip or mask_cut
        # template materials carry placeholder textures (a colour ramp, a flat
        # normal map): never use those
        files = [f for f in files if not assets.norm(f).startswith('assets/templates/')]
        if not any(texture_kind(f) in ('diffuse', 'maybe') for f in files):
            # shared template material, or one that names only detail maps: the
            # textures next to the material and the model
            for owner in (material, model):
                if not owner:
                    continue
                folder = assets.norm(owner).rsplit('/', 1)[0] + '/'
                if folder.startswith('assets/templates/'):
                    continue
                files = files + sorted(k for k in self.store.index
                                       if k.startswith(folder) and k.endswith('.tif') and '/' not in k[len(folder):])
        diffuse = normal = None
        for f in files:
            kind = texture_kind(f)
            if kind == 'diffuse' and not diffuse:
                diffuse = f
            elif kind == 'normal' and not normal:
                normal = f
        if not diffuse:
            diffuse = next((f for f in files if texture_kind(f) == 'maybe'), None)
        out = None
        # invisible shadow-caster meshes drew as opaque black boxes
        leaf = assets.norm(material or '').rsplit('/', 1)[-1]
        # Soul King portal markers (additive glows; alpha-tested they drew as black squares with a blob)
        if blending != 'None' and not clip or 'shadow' in leaf or 'portal_indicator' in leaf:
            self.notes['skipped'] += 1
            self.materials[key] = 'skip'
            return 'skip'
        tinted = None
        if diffuse:
            det = next((f for f in files if '_det' in assets.norm(f).rsplit('/', 1)[-1]), None)
            mean = self.mean_rgb(diffuse) if det else None
            if mean is not None and float(mean.mean()) < 20.0:
                low = (material or '').lower().rsplit(chr(92), 1)[-1].rsplit('/', 1)[-1]
                tint = next((c for k, c in TINTS if k in low), None)
                tinted = self.tinted(det, material or model, tint)
        # a tiled / offset diffuse (TransformUVs2): the mesh UVs get the transform, the textures stay
        xf = f3graph.main_uv(self.store.read(material), self.store.read, diffuse) if g and diffuse else None
        if xf == (1.0, 1.0, 0.0, 0.0):
            xf = None
        if diffuse:
            # the colour the F.E.A.R. 3 graph computes (tints, detail channels, blends) where it is
            # more than one texture; cut-outs keep their texture (the shader's alpha test needs it)
            baked = self.baked(material, diffuse, xf) if g and not clip and not tinted and BAKE_GRAPHS else None
            d = tinted or baked or self.texture(diffuse, 'diffuse')
            if mask_cut:
                d = self.cutout(material, diffuse, xf) or d
            n = self.texture(normal, 'normal') if normal else None
            if d:
                kind = 'clip' if clip else 'opaque'
                e = self.texture(diffuse, 'emissive') if GLOW and self._glow_ok(diffuse) else None
                tex = {'tDiffuseMap': d, 'tNormalMap': n or FLAT_NORMAL, 'tEmissiveMap': e or FLAT_BLACK}
                if kind == 'clip':
                    tex['tSpecularMap'] = FLAT_BLACK
                m = ltmi.parse(self.templates[kind])
                for p in m['params']:
                    if p[0] == 1 and p[2] in tex:
                        p[3] = tex[p[2]]
                    elif p[2] == 'SurfaceFlags':
                        p[3] = struct.pack('<I', surface_of((material or '') + ' ' + (model or '') + ' ' + diffuse))
                if g and 'templates' not in assets.norm(material):
                    base = material
                else:
                    # a shared template material is named after the model, plus the template's name: a
                    # model with two template parts (Tarmac's light pole: Standard_NvReflective_Static
                    # and Emissive) wrote one file twice and the pole drew with the lamp's texture
                    leaf = assets.norm(material or '').rsplit('/', 1)[-1].rsplit('.', 1)[0]
                    base = (model or material).rsplit('.', 1)[0] + ('_' + leaf if leaf and model else '') + '.x'
                out = game_path(base, '.mat')
                self.files[out] = ltmi.build(m)
                self.notes['materials'] += 1
                if kind == 'clip':
                    self.clip_out.add(out)
                if two:
                    self.two_sided.add(out)
                if xf:
                    self.uv_xf[out] = xf
        if not out:
            self.notes['fallback'] += 1
        self.materials[key] = out
        return out

    def baked(self, material, diffuse, xf=None):
        """Game path of a colour texture computed from the material's graph (f3graph), or None.
        Used only where the plain diffuse texture is clearly too dark for what the graph shows
        (Lockdown's grey cell-block door: texture mean 41/255, graph 117); graphs that blend by
        vertex colour or adjust colour (ColorEnhance2) are left alone: evaluated without the
        mesh's vertex colours, block walls lost their grime and went pale."""
        key = (assets.norm(material), 'baked')
        if key in self.textures:
            return self.textures[key]
        out = None
        data = self.store.read(material)
        r = f3graph.diffuse(data, self.store.read, avoid=BAKE_AVOID, xf=xf) if data else None
        plain = self.mean_rgb(diffuse)
        ok = r and r[0] is not None and plain is not None
        if ok:
            got, was = float(r[0].mean()), float(plain.mean())
            blown = float((r[0] >= 250).all(-1).mean())
            # only a too-dark plain texture is replaced, and never by a washed-out result
            # (Tarmac's airplane evaluated to flat white: an input taken as constant 1)
            ok = was < BAKE_DARK and BAKE_GAIN * was < got < BAKE_MAX and blown < 0.1
        if ok:
            rgb = r[0]
            mips = max(1, int(np.log2(max(rgb.shape[:2]))) - 1)
            out = game_path(material, '_col.tex')
            self.files[out] = texconv.tex_dxt1(rgb, mips)
            self.notes['baked'] = self.notes.get('baked', 0) + 1
        self.textures[key] = out
        return out

    def cutout(self, material, diffuse, xf=None):
        """Game path of an uncompressed RGBA copy of the diffuse texture whose alpha is the material's
        evaluated Opacity Mask (the clip shader tests the diffuse alpha), or None."""
        key = (assets.norm(material), 'cutout')
        if key in self.textures:
            return self.textures[key]
        out = None
        try:
            info, img = texconv.read_tif(self.store.read(diffuse))
            rgba = np.array(texconv.decode(info['mode'], info['width'], info['height'], img), np.uint8)
        except Exception:  # noqa: BLE001
            rgba = None
        if rgba is not None:
            while max(rgba.shape[:2]) > 1024:
                rgba = rgba[::2, ::2]
            a = f3graph.opacity(self.store.read(material), self.store.read, rgba.shape[:2], xf)
            if a is not None:
                rgba[..., 3] = a
                levels = _coverage_mips(_mips(rgba, max(1, int(np.log2(max(rgba.shape[:2]))) - 1)))
                raw = b''.join(lv[..., [2, 1, 0, 3]].tobytes() for lv in levels)
                h, w = rgba.shape[:2]
                out = game_path(material, '_cut.tex')
                self.files[out] = texconv.tex(dict(mode=b'8888', width=w, height=h, mips=len(levels)), raw)
                self.notes['cutouts'] = self.notes.get('cutouts', 0) + 1
        self.textures[key] = out
        return out

    def _glow_ok(self, path):
        """Glow copies only of plain DXT1/DXT5 textures with power-of-two sides."""
        data = self.store.read(path)
        try:
            info, _ = texconv.read_tif(data)
        except (ValueError, AssertionError, KeyError, TypeError):
            return False
        w, h = info['width'], info['height']
        return (info['mode'] in (b'DXT1', b'DXT5') and w & (w - 1) == 0 and h & (h - 1) == 0
                and info.get('frames', 1) == 1 and info.get('depth', 1) == 1)

    def sky(self, texture):
        """Material for a sky dome: black colour, the (brightened) sky as the
        glow of the plain opaque template, so no lighting is needed."""
        t = self.texture(texture, 'sky')
        if not t:
            return None
        m = ltmi.parse(self.templates['opaque'])
        for p in m['params']:
            if p[0] == 1 and p[2] == 'tEmissiveMap':
                p[3] = t
            elif p[0] == 1 and p[2] == 'tDiffuseMap':
                p[3] = FLAT_BLACK
            elif p[0] == 1 and p[2] == 'tNormalMap':
                p[3] = FLAT_NORMAL
            elif p[2] == 'SurfaceFlags':
                p[3] = struct.pack('<I', 1)
        out = game_path(texture, '_sky.mat')
        self.files[out] = ltmi.build(m)
        return out

    def write(self, root):
        """Writes the converted files under root (the folder that holds 'materials')."""
        for path, data in self.files.items():
            local = os.path.join(root, *path.split(BS))
            os.makedirs(os.path.dirname(local), exist_ok=True)
            open(local, 'wb').write(data)
