# nav generation experiments: python navexp.py <map> <cell> <radius>
import os, sys, pickle, time, struct, collections
sys.path.insert(0, r'C:/fear-online-server/client_files/map-prototypes/fear3')
import navgen, navmesh, navspots
S = r'C:/fear-work/f3'
WORLDS = {
 'tarmac': ['DLC/MP1/Worlds/Multiplayer/MP_DLC_tarmac/mp_dlc_infection_tarmac_env.dsworld', 'DLC/MP1/Worlds/Multiplayer/MP_DLC_tarmac/mp_dlc_infection_tarmac_design.dsworld', 'DLC/MP1/Worlds/Multiplayer/MP_DLC_tarmac/mp_dlc_infection_tarmac_base.dsworld'],
 'lockdown': ['worlds/multiplayer/mp_lockdown/soulhunter/mp_slums_hunter_lockdown_env.dsworld', 'worlds/multiplayer/mp_lockdown/soulhunter/mp_slums_hunter_lockdown_design.dsworld', 'worlds/multiplayer/mp_lockdown/soulhunter/mp_slums_hunter_lockdown_base.dsworld'],
 'oilrig': ['worlds/multiplayer/mp_oil/mp_oil_env.dsworld', 'worlds/multiplayer/mp_oil/soulhunter/mp_oil_hunter_design.dsworld', 'worlds/multiplayer/mp_oil/soulhunter/mp_oil_hunter_base.dsworld'],
}
name, cell, radius = sys.argv[1], float(sys.argv[2]), float(sys.argv[3])
cache = os.path.join(S, 'coll_%s.pkl' % name)
if not os.path.exists(cache):
    import assets, world, convert_level as cl
    lv = world.Level(assets.Assets(cl.F3, S + '/cache'))
    objs = []
    for w in WORLDS[name]: objs += lv.objects(w)
    tris, _ = world.collision(lv, objs)
    pickle.dump(tris, open(cache, 'wb'))
tris = pickle.load(open(cache, 'rb'))
starts = navspots.start_points(os.path.join(S, 'maps6', name, name + '.wldsrvr'))
xs = [s[0] for s in starts]; zs = [s[2] for s in starts]
area = (min(xs) - 1500, min(zs) - 1500, max(xs) + 1500, max(zs) + 1500)
navgen.CELL, navgen.AGENT_RADIUS = cell, radius
t = time.time()
nav, stats, _ = navgen.build(tris, area)
mm = navmesh.parse(nav)
P = [struct.unpack('<5I3f6f7I', p) for p in mm['polys']]
ar = collections.Counter()
for p in P: ar[p[2]] += (p[11] - p[8]) * (p[13] - p[10]) / 1e4
tot = sum(ar.values())
def nearest(s): return min(P, key=lambda q: (q[5]-s[0])**2 + (q[7]-s[2])**2 + 4*(q[6]-s[1])**2)[2]
sc = collections.Counter(nearest(s) for s in starts)
big = ar.most_common(1)[0]
print(name, 'cell', cell, 'radius', radius, stats['polys'], 'polys', len(ar), 'pieces; largest %.0f%% of %.0f m2;' % (100 * big[1] / tot, tot),
      'starts in largest %d/%d; start pieces %d; %.0fs; %d bytes' % (sc.get(big[0], 0), len(starts), len(sc), time.time() - t, len(nav)))
