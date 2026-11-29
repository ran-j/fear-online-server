#!/bin/sh
# Collision surfaces + Tarmac player blockers. Every converted polygon had
# surface 0 (Unknown, shoot-through 10000): each bullet passed through the
# whole map until DoVector's 20-pass limit ("Infinite loop encountered",
# hundreds a match) and the converted maps' servers lagged. Polygons now carry
# their object's surface; Tarmac's 105 PlayerBlocker boxes are Invisible-surface
# walls (players fell off the upper walkways). Workers get the three .wld files
# and restart; the client packages follow. Aborts if a player is on, unless FORCE=1.
set -eu
STAGE=/root/fear-surf-20261128
CLIENT=/opt/fear-online/surf-20261128
GAME=/opt/fear-online/map-test-release/game
OVERLAY=/opt/fear-online/map-test-release/patch
LIVE_MANIFEST=5a27a654b616ee9a07d94883b693886bd7c452c3b4d12ecf07d0b86eb1273edb
W=$GAME/Game/worlds/mp/f3
cd /opt/fear-online
P=$(docker inspect -f '{{.State.Pid}}' fear-online-fear-service-1)
players=$(nsenter -t "$P" -n ss -Htn state established '( sport = :30003 )' | awk '{print $4}' | grep -vc '172\.18\.' || true)
if [ "$players" -ne 0 ] && [ "${FORCE:-0}" != 1 ]; then echo "ABORT: $players player connection(s) open"; exit 2; fi
echo "players online at the restart: $players"
(cd "$STAGE" && sha256sum -c --quiet release.sha256)
(cd "$CLIENT" && sha256sum -c --quiet release.sha256)
echo "$LIVE_MANIFEST  $OVERLAY/PrerequisiteList.xml" | sha256sum -c -
for f in lockdown:6006416b78341af9 oilrig:719d363e790a54da tarmac:fe9d724fc05adaa0; do
	m=${f%%:*}; [ "$(sha256sum "$W/$m/$m.wld" | cut -c1-16)" = "${f#*:}" ] || { echo "live $m.wld is not ${f#*:}"; exit 6; }
done
mkdir -p "$STAGE/previous"
put() { install -m 0644 "$1" "$2.staged-surf" && mv "$2.staged-surf" "$2"; }
for m in lockdown oilrig tarmac; do cp -p "$W/$m/$m.wld" "$STAGE/previous/$m.wld"; put "$STAGE/$m.wld" "$W/$m/$m.wld"; done
since=$(date -u +%Y-%m-%dT%H:%M:%SZ)
docker compose --profile dedicated restart loki loki-2 loki-3
sleep 25
joined=$(docker logs --since "$since" fear-online-fear-service-1 2>&1 | grep -c 'dedi: server [0-9]* joined' || true)
echo "workers joined: $joined"
if [ "$joined" -lt 3 ]; then
	echo "ONLY $joined WORKER(S) JOINED: restoring the previous worlds"
	for m in lockdown oilrig tarmac; do put "$STAGE/previous/$m.wld" "$W/$m/$m.wld"; done
	docker compose --profile dedicated restart loki loki-2 loki-3
	exit 5
fi
python3 "$CLIENT/publish_release.py" "$CLIENT" "$OVERLAY" "$LIVE_MANIFEST"
sha256sum "$OVERLAY/PrerequisiteList.xml" | cut -c1-16
echo "DEPLOYED surf"
