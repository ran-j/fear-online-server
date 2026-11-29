# F.E.A.R. 3 maps → F.E.A.R. Online

Converts F.E.A.R. 3 multiplayer levels into F.E.A.R. Online worlds, registers them as maps, and builds a launcher + worker release.
First map: DLC Tarmac, as `FEAR3_WU4_Tarmac`: map 544 (TDM) and 9544 (FFA).

## Steps

```
# 1. convert (world, render, server objects, materials + textures under <out>/Game)
WORLD_PATH='worlds\mp\f3\tarmac\tarmac' python convert_level.py <cache> <out> tarmac \
    DLC/MP1/Worlds/Multiplayer/MP_DLC_tarmac/mp_dlc_infection_tarmac_env.dsworld \
    DLC/MP1/Worlds/Multiplayer/MP_DLC_tarmac/mp_dlc_infection_tarmac_design.dsworld \
    DLC/MP1/Worlds/Multiplayer/MP_DLC_tarmac/mp_dlc_infection_tarmac_base.dsworld
python texpreview.py <out> tarmac preview.png          # textured top-down check of the written files

# 2. register (on the LIVE Loki.gamedb / e3.Arch01 from the VPS worker folder)
python register_map.py maps/tarmac.json <live Loki.gamedb> <live e3.Arch01> ../../../server/internal/catalog/data/MapInfo.csv <reg out>
#    then copy <reg out>/MapInfo.csv into server/internal/catalog/data, add the key to
#    installedOpenMaps in catalog.go, bump the map count in catalog_test.go

# 3. client packages (+ manifest) from <client root> = e3.Arch01 + Game\database\Loki.gamedb + Game\worlds\... + Game\materials\f3\...
python package_release.py <live dir: PrerequisiteList.xml, e3.arch01.pd, loki.gamedb.pd> <client root> <stage>
#    publish_release.py <stage> <overlay> <live manifest sha256> runs on the VPS (deploy.sh calls it)
```

Use Windows paths for arguments in Git Bash (or MSYS_NO_PATHCONV=1 turns /c/... into C:\c\...).

## Modules

| file | what |
|---|---|
| dspack.py, lzd.py | `.dsPack` archives, Day 1 "Lzd" compression |
| rorf.py | RORF containers (levels, objects, models, materials) |
| assets.py | file lookup over the packs (Patch, DLCs, Resource, ...) with an extraction cache |
| world.py | level objects (template chains, PosRot, Model, Physics), DSMODEL meshes with all vertex streams (position, half2 UV, normal, short4 tangent) |
| hkx.py, hkcoll.py | Havok 2010.2 packfiles → collision triangles |
| mopp.py | MOPP interpreter and encoder (F.E.A.R. Online has no MOPP compiler) |
| wldwrite.py | `.wld` (WLDP 126): BSP + Havok mesh shape + MOPP |
| render.py | `.global.wldmsh` + `.wldclnt` (sections ≤ 60000 vertices, one material each) |
| f3mat.py, texconv.py, ltmi.py | materials: F.E.A.R. 3 `.tif` (tagged header + DXT/8888/L8 data) → `.tex` (TEXR + DDS); normal maps kept or re-encoded as DXT5 X-in-alpha/Y-in-green; `.mat` (LTMI 4) from stock templates (`diffuse.fxo` / `specular_alphatest.fxo`); blended decals, glows and fog are left out |
| ltar.py | F.E.A.R. Online `.Arch01` (LTAR 3) reader |
| gadb_write.py | per-level object database (`.gamedb`) |
| convert_level.py | all of the above; start points from `PlayerSpawnLocation*` templates (alternating Team0/Team1, GameMode0 TeamDeathMatch as on stock maps) |
| register_map.py | MPLevels/MPMissions records (cloned from TAM_Mansion) + map table rows (cloned from 522/9522). New keys must hash above the last record (0xfec817ca before Tarmac) |
| package_release.py, publish_release.py | launcher packages + manifest; atomic publish with rollback copies |

## Checks done for Tarmac

- The engine's own parsers (Engine.exe render-data, visibility and mesh readers, run with Frida) read the `.wldclnt` and the 27 MB `.wldmsh` to the last byte.
- A local LokiServer started map 544 from the new registry: "Loading world: worlds\mp\f3\tarmac\tarmac.wld" / "World loaded.", and the smoke match passed.
- All 5,872 stock `.mat` files that use only the parameter types the writer knows rebuild byte for byte.
- Both games use the same winding and tangent conventions: front = cross(b−a, c−a), tangent = dP/du, binormal = w·cross(n, t) = dP/dv.
- Not yet seen: the map drawn by a real client in a match (offline `+runworld` shows a black window even for stock maps).

## Lighting, sky, menu art

- Stock maps light their static geometry from **LightStaticVolume** objects (Kill House is nearly black without them): a box (position = centre, `DIMS` = half size in cm, attribute `0xd134d137` = scale) with six R5G6B5 volume textures `<world>.<object name>{px,nx,py,ny,pz,nz}.tex`, one per world direction (an ambient cube). Texel (i, j, k) of a w×h×d volume: x = min x + (i+.5)·size/w, z = min z + (j+.5)·size/h, y = max y − (k+.5)·size/d (slice 0 at the top; fitted against Kill House). The `.slvd` / `.slvs` files beside stock volumes are editor data: the game draws the same without them.
- `lsvbake.py` bakes one volume per map over the start points' area (about 1 m texels, at most 256×256×64): a numba BVH raytracer over the render geometry (plus F.E.A.R. 3's invisible shadow-caster meshes, minus alpha-tested ones), with the sun (F.E.A.R. 3's huge `kLightCylinder`), sky, two bounce passes, the level's omni / spot lights and a light at every lamp model without one. Cells inside geometry are filled from their neighbours.
- With a volume, WorldProperties ambient is stock Kill House's (0xFF0A0A0A), the directional light is `SkeletonOnly` (characters), the omni / spot lights are only baked, and the glow maps are off (`GLOW=0`).
- Per-map settings (env): `LSV_SUN` (sun scale), `LSV_SKY`, `LSV_GROUND` ("r,g,b"), `LSV_ALBEDO`, `LSV_LIGHT_GAIN`; `LSV=0` gives the old flat ambient + dynamic lights. Used: Tarmac `LSV_SUN=1.6`; Lockdown (F.E.A.R. 3's "Fresh Fish", warm dusk) `LSV_SUN=1.4 LSV_SKY=0.55,0.52,0.6 LSV_LIGHT_GAIN=2.2 LSV_ALBEDO=0.55`; Oil Rig ("Black Gold", overcast mist) `LSV_SUN=0.35 LSV_SKY=0.55,0.62,0.68`.
- Sky: F.E.A.R. 3's stormy sky dome around the play area, upper half only (through a gap in the level the lower half glared white), drawn unlit.
- Map picker and loading screen: `server/scripts/f3-map/patch_minimap_f3.py` adds frames to the live `Icon_Minimap.gfx` / `loadbar.gfx`. The texture is a 512×1024 portrait; the menu shows its centred 2:1 band. Tarmac's comes from F.E.A.R. 3's `dlc1_fd` loading screen.

## Geometry fixes

- Start points are put 25 cm above the collision floor under them (some of Oil Rig's sat inside it).
- `/Assets/MP_Prison/shadow.dsMaterial` meshes are invisible shadow casters (drawn, they were black boxes over the containers): left out of the render, kept as bake occluders. `mp_portal_indicator` cards (Soul King portal glows) are left out.
- Some floors exist only as a blended layer (Lockdown's cell block: `Stains_A`, a near-white detail map tinted in the material graph). Their triangles are split into pieces of at most 60 cm (`CAP_EDGE`); a piece is drawn where nothing drawn and nothing filled before (this part's own pieces included) lies within 8 cm along its normal at its centre and corners, and collision is under it; a piece covered at only some of those points (a real floor's ragged edge) is drawn too, sunk 4 cm (`FILL_DEEP`) so the real floor hides it without a depth tie (dropping it left holes). Caps likewise unless covered at all four points. Pieces get their own normal (floors face up), a tangent along u, mapping by position (2 m per repeat), 1.5 cm back along the normal, and the material `FILL_MAT` (env; Lockdown uses its own `floor_cement_b`) or a stock one. Parts go largest area first. Walkable, nearly flat collision is split the same way; open pieces get a cap 5 cm below, merged back up the split tree where all four children are open. Fills and caps are drawn in triangles of at most 2 m (`DRAW_EDGE`). (Every earlier shortcut z-fought: a fill tested at its centre only lay under real floor 0.7 cm away, pieces of one part overlapped, and overlapping fills with different vertex normals were lit differently, so the fight showed as moving stripes and wedges in lit areas.) The light volume bake gives cells just under an upward floor the light of the cell above.
- Ladders (`Ladder_*` models, Tarmac has two): no collision of their own (Soul King specters got caught on the rungs) and a `Ladder` volume over each, as stock Kill House has (box world model + `Ladder` object, `SurfaceFlagsOverride = Ladder`), at least 80 cm deep and 30 cm past the top.
- `f3graph.py` evaluates a material graph per texel in its main texture's UV space (textures and their channels, NamedTexture, Scalar, NamedColor/SolidColor, RandomColor = palette mean, Add, Multiply, Negate, Reciprocal, Clamp2, BlendLinear, BlendOverlay, Splitter, Combiner, DotProduct3, ColorEnhance2, Threshold; textures on other UVs = their mean, view-dependent inputs = 0, vertex colour = white; anything else → not evaluated). Two uses in `f3mat.py`: (1) **cut-outs**: a material with no blending whose graph feeds the root's `Opacity Mask` is alpha-tested, with an 8888 copy of its diffuse whose alpha is the evaluated mask (`*_cut.tex`; env `MASK_CUTOUTS=0` turns it off). Lockdown's catwalk grating, floor papers, laundry carts, wire mesh and chain-link were drawn solid (black grids, solid squares on floors). Its mip levels keep the full-size alpha coverage (`_coverage_mips`: each level's alpha scaled so the same share of texels passes 128); plain averaging thinned chain-link from 20% to 0 at 32×32 and fences/gates vanished a few metres away. (2) **computed colour**: where the plain diffuse texture is dark (mean < 60, `BAKE_DARK`), the evaluated Diffuse Albedo is over 1.4× brighter (`BAKE_GAIN`) but below 200 on average with under 10% white texels (`BAKE_MAX`; Tarmac's airplane evaluated to flat white), no name tint applies (the tuned container tints win: computed, Oil Rig's containers came out dark or grey), and the graph uses neither vertex colour nor ColorEnhance2 (`BAKE_AVOID`; evaluated without them, block walls lost their grime), a DXT1 `*_col.tex` of it is used (Lockdown's grey cell-block door `Doors_D_Grey` = 0.75 × detail.Green + diffuse: 41/255 → 117). Env `BAKE_GRAPHS=0` turns it off.
- Materials whose diffuse map is near black but have a `_det` map (Oil Rig's cargo containers, coloured by named colours in the graph) get the detail map's shading tinted by the colour in the material's name.

## Seeing a map

The test runtime can start a world offline (`+runworld`, launcher-style arguments, login pointed at a dead address, the proxy's `FEAR_LOCAL_FADEIN`); window captures are black, so `tools/grabframe.py` hooks `IDirect3DDevice9::Present` with Frida and saves the back buffer with `D3DXSaveSurfaceToFileA`. `tools/views.py` moves every start point onto start N in the runtime's `.wldsrvr` for a frame from there; `tools/lookat.py` puts the player at any x,z facing a point (env `STEPS` passes grabframe steps, e.g. `grab;Light_ShadowVolume 0;1;grab`).

## AI navigation

- `navmesh.py` reads and writes the nav mesh blind data (type 0x83F47C31, version 22). The layout is checked against tam_killhouse.
- `navgen.py` generates it from the collision triangles over the start-point area, in these steps:
  1. A 20 cm height grid (40 cm cells with a 40 cm agent ring erased every doorway: Lockdown fell apart into 126 pieces).
  2. Walkable tops with 1.8 m of headroom.
  3. Steps of up to 45 cm.
  4. Erosion by one 20 cm ring.
  5. Islands smaller than 12 cells dropped.
  6. The rest merged into rectangles, with shared edges cut to match.
- `convert_level.py` stores the mesh as blind entry 1 and adds an `AINavMesh` object with `BlindDataIndex` 1.1 (entry 0 is a placeholder, because the index must be above 0).
- `navspots.py` writes Soul King soldier spots for `Game\soulking.txt`: polygon centres in the pieces of the mesh that hold a start point.
- Checked with Frida in a local LokiServer: `InitNavMesh` loads the generated data (loaded flag 1, counts as written), and the soldiers' own polygon lookups (`sub_102F5EC0`) find a polygon at every spot on Lockdown.
- Not shown: AI walking. In a match without players the AI never ticks after spawning, on stock Kill House as well.

- Stock maps: `renav_stock.py <in .wld> <out .wld> <owner AINavMesh> <points> [margin]` replaces a stock nav mesh with a generated one over the points' area, keeping the stock AINavMesh table. Kill House's own mesh is 166 polygons in the basement (y −1880); the generated one (margin 2500) is 3479 polygons over the whole map, loaded by GameServer (all 6 nav objects, quadtree) with 71/72 lookups found. `NAVSPOTS_DROP=250 navspots.py` then picks soldier spots (stock start points float 2.3 m above the floor).
- Soldiers stand until they sense somebody (no patrol nodes on these maps). The proxy sends a soldier with no target (CAI +3840 blackboard, +92 target) `msg SoulKingAI<n> (TARGET RandPlayer)` every 6 s (GameServer sub_1036BBE0 also takes Player1..Player4 or an object name). Checked offline with `FEAR_SOULKING_LOCAL=1 FEAR_SOULKING_TEST=...` in the test client (`tools/grabframe.py`): soldiers from across Tarmac came and killed an idle player twice in 100 s; without it they never moved.

## Kill zones

`KILL_Y="top,bottom"` (cm) adds an `EndlessFall` box over the whole map: a box world model, an empty mesh collision shape (so it is not solid) and smm_downfall's EndlessFall settings. Oil Rig uses `-4500,-7000`, which is clipped to the world: from −45 m to just above the sea at −58 m. The world loads with it; whether it kills is untested.

## Registered maps (maps/fear3.json)

| map | key | TDM | FFA | Soul King |
|---|---|---|---|---|
| Tarmac | FEAR3_WU4_Tarmac | 544 | 9544 | 619 |
| Lockdown | FEAR3_57_Lockdown | 547 | 9547 | 620 |
| Oil Rig | FEAR3_AR_OilRig | 548 | 9548 | 621 |

Map pictures: `server/scripts/f3-map/make_preview.py` (from the F.E.A.R. 3 loading screens) and `patch_minimap_f3.py`.

## Not done

- Ladders and other volume types.
- Stock non-mesh collision shape records (they vary in size).
