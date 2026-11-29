#!/bin/bash
# converts the three F.E.A.R. 3 maps into $OUT and installs them into the test runtime
S='C:/fear-work/f3'
OUT=${OUT:-$S/maps5}
RT="C:/Program Files (x86)/Steam/steamapps/common/FEAR Online/SoulKingTestRuntime"
B='\'
cd /c/fear-online-server/client_files/map-prototypes/fear3
export GLOW=${GLOW:-0}
run() {
  name=$1; shift
  LSV_DUMP="$OUT/$name.bake.pkl" WORLD_PATH="worlds${B}mp${B}f3${B}${name}${B}${name}" timeout 3000 python convert_level.py "$S/cache" "$OUT/$name" $name "$@" > "$OUT.$name.log" 2>&1 || { echo "$name FAILED"; tail -5 "$OUT.$name.log"; return; }
  grep -E "lsv:|render:|start points" "$OUT.$name.log"
  D="$RT/Game/worlds/mp/f3/$name"
  cp "$OUT/$name"/$name.* "$D/" && cp -r "$OUT/$name/Game"/. "$RT/Game/"
}
[ -z "$ONLY" -o "$ONLY" = tarmac ] && LSV_SUN=1.6 run tarmac DLC/MP1/Worlds/Multiplayer/MP_DLC_tarmac/mp_dlc_infection_tarmac_env.dsworld DLC/MP1/Worlds/Multiplayer/MP_DLC_tarmac/mp_dlc_infection_tarmac_design.dsworld DLC/MP1/Worlds/Multiplayer/MP_DLC_tarmac/mp_dlc_infection_tarmac_base.dsworld
[ -z "$ONLY" -o "$ONLY" = lockdown ] && FILL_MAT="materials${B}f3${B}assets${B}prison${B}_env${B}floors${B}floor_cement_b${B}floor_cement_b.mat" LSV_CELL=60 LSV_FLOOR=0.12 LSV_SUN=1.4 LSV_SKY=0.55,0.52,0.6 LSV_LIGHT_GAIN=2.8 LSV_ALBEDO=0.55 run lockdown worlds/multiplayer/mp_lockdown/soulhunter/mp_slums_hunter_lockdown_env.dsworld worlds/multiplayer/mp_lockdown/soulhunter/mp_slums_hunter_lockdown_design.dsworld worlds/multiplayer/mp_lockdown/soulhunter/mp_slums_hunter_lockdown_base.dsworld
[ -z "$ONLY" -o "$ONLY" = oilrig ] && KILL_Y='-4500,-7000' LSV_SUN=0.35 LSV_SKY=0.55,0.62,0.68 run oilrig worlds/multiplayer/mp_oil/mp_oil_env.dsworld worlds/multiplayer/mp_oil/soulhunter/mp_oil_hunter_design.dsworld worlds/multiplayer/mp_oil/soulhunter/mp_oil_hunter_base.dsworld
true
