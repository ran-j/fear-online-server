# Region boxes (RegionComponent kBox) of F.E.A.R. 3 worlds: name, template, position, rotation, L/W/H.
import sys
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
import assets, world, rorf, convert_level as cl


def regions(store, lv, worlds, want=('playerboundary', 'killregion')):
    out = []
    for wp in worlds:
        r = rorf.Rorf(store.read(wp))
        for n, obj in world.children(r, r.root_at):
            if n != 'EmpireObject':
                continue
            name = world.attrs(r, obj).get('name') or ''
            comps = lv.components(r, obj)
            if 'RegionComponent' not in comps:
                continue
            parent = ''
            parents = world.child(r, obj, 'parents')
            for _, item in world.children(r, parents) if parents is not None else []:
                for _, value in world.children(r, item):
                    parent = world.file_ref(r, value) or parent
            if not any(w in (name + ' ' + parent).lower() for w in want):
                continue
            rr, ro = comps['RegionComponent']
            a = world.attrs(rr, ro)
            info = world.child(rr, ro, 'pRegionInfo')
            dims = world.attrs(rr, info) if info is not None else {}
            pos, rot = (0.0, 0.0, 0.0), world.IDENTITY3
            if 'PosRotComponent' in comps:
                pa = world.attrs(*comps['PosRotComponent'])
                pos, rot = tuple(pa.get('position', pos)), pa.get('rotation', rot)
            out.append((name, parent, a.get('enRegionType'), pos, rot, dims))
    return out


if __name__ == '__main__':
    store = assets.Assets(cl.F3, sys.argv[1]); lv = world.Level(store)
    for x in regions(store, lv, sys.argv[2:]):
        print(x[0], x[2], [round(c, 2) for c in x[3]], {k: round(v, 2) for k, v in x[5].items()})
