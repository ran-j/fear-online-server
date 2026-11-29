#!/bin/sh
# 28 Nov evening fixes.
# Workers: ZNetwork.dll (Soul King soldiers appear >= 15 m from players; one
# stuck out of sight for a minute is REMOVEd and its spot dropped) and the
# three .wld files (volumes - ladders, the Oil Rig kill box - get a valid 1 cm
# collision triangle + MOPP: the empty one crashed clients and a worker;
# Lockdown props settled onto the floor). Then the client packages (props on
# the floor, fences / nets drawn and two-sided, tiled floors, the .wld files).
# Aborts if a player is on, unless FORCE=1.
set -eu
STAGE=/root/fear-fix1128
CLIENT=/opt/fear-online/fix1128
GAME=/opt/fear-online/map-test-release/game
OVERLAY=/opt/fear-online/map-test-release/patch
LIVE_MANIFEST=a3c0aca5b7913d532880834aac9770806635c156b9d8d18913862eec3d857d25
W=$GAME/Game/worlds/mp/f3
cd /opt/fear-online
P=$(docker inspect -f '{{.State.Pid}}' fear-online-fear-service-1)
players=$(nsenter -t "$P" -n ss -Htn state established '( sport = :30003 )' | awk '{print $4}' | grep -vc '172\.18\.' || true)
if [ "$players" -ne 0 ] && [ "${FORCE:-0}" != 1 ]; then echo "ABORT: $players player connection(s) open"; exit 2; fi
echo "players online at the restart: $players"
(cd "$STAGE" && sha256sum -c --quiet release.sha256)
(cd "$CLIENT" && sha256sum -c --quiet release.sha256)
echo "$LIVE_MANIFEST  $OVERLAY/PrerequisiteList.xml" | sha256sum -c -
[ "$(sha256sum "$GAME/Game/ZNetwork.dll" | cut -c1-16)" = 276479901af8a4ec ] || { echo "live ZNetwork.dll is not 27647990"; exit 6; }
for f in lockdown:601032bd6d727f25 oilrig:ae9decd3b1061406 tarmac:b5419ebfa17b8431; do
	m=${f%%:*}; [ "$(sha256sum "$W/$m/$m.wld" | cut -c1-16)" = "${f#*:}" ] || { echo "live $m.wld is not ${f#*:}"; exit 6; }
done
mkdir -p "$STAGE/previous"
put() { install -m 0644 "$1" "$2.staged-fix1128" && mv "$2.staged-fix1128" "$2"; }
cp -p "$GAME/Game/ZNetwork.dll" "$STAGE/previous/ZNetwork.dll"
for m in lockdown oilrig tarmac; do cp -p "$W/$m/$m.wld" "$STAGE/previous/$m.wld"; done
put "$STAGE/ZNetwork.dll" "$GAME/Game/ZNetwork.dll"
for m in lockdown oilrig tarmac; do put "$STAGE/$m.wld" "$W/$m/$m.wld"; done
since=$(date -u +%Y-%m-%dT%H:%M:%SZ)
docker compose --profile dedicated restart loki loki-2 loki-3
sleep 25
joined=$(docker logs --since "$since" fear-online-fear-service-1 2>&1 | grep -c 'dedi: server [0-9]* joined' || true)
echo "workers joined: $joined"
if [ "$joined" -lt 3 ]; then
	echo "ONLY $joined WORKER(S) JOINED: restoring the previous proxy and worlds"
	put "$STAGE/previous/ZNetwork.dll" "$GAME/Game/ZNetwork.dll"
	for m in lockdown oilrig tarmac; do put "$STAGE/previous/$m.wld" "$W/$m/$m.wld"; done
	docker compose --profile dedicated restart loki loki-2 loki-3
	exit 5
fi
for c in fear-online-loki-1 fear-online-loki-2-1 fear-online-loki-3-1; do
	printf '%s: ' "$c"
	docker exec "$c" sh -c 'cd /work/Game && sha256sum ZNetwork.dll | cut -c1-16' || echo "NOT RUNNING"
done
python3 "$CLIENT/publish_release.py" "$CLIENT" "$OVERLAY" "$LIVE_MANIFEST"
sha256sum "$OVERLAY/PrerequisiteList.xml" | cut -c1-16
echo "DEPLOYED fix1128"
