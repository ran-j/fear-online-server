#!/bin/sh
# Scenario restart fade-in + fall damage:
#  - lobby: when a scenario round restarts after a wipe it tells the worker;
#  - worker proxy: then runs "msg player (fadein 1.0);msg player (showhud 1)"
#    (a round-1 restart left the screen black: the client fades back in only
#    for rounds > 1, round 1 relies on the intro script);
#  - game database (workers and clients): fall damage from 8 m (was 5 m),
#    5..100 up to 25 m (was 5..200 up to 12 m).
# Server side first, the client package after. Run as root on the VPS.
# Aborts if a player is on, unless FORCE=1 (after an announced restart).
set -eu
STAGE=/root/fear-fallrestart-20261126
CLIENT=/opt/fear-online/fallrestart-20261126
TAG=fallrestart-20261126
GAME=/opt/fear-online/map-test-release/game
OVERLAY=/opt/fear-online/map-test-release/patch
LIVE_MANIFEST=af04454d37b5084877463ddfd37941c223a8457d2c934dffea6288c56da12721
LIVE_PROXY=b4d25cb04320d480
LIVE_DB=ce3f77cf63ca80f44cabbde363c185c2
cd /opt/fear-online
P=$(docker inspect -f '{{.State.Pid}}' fear-online-fear-service-1)
players=$(nsenter -t "$P" -n ss -Htn state established '( sport = :30003 )' | awk '{print $4}' | grep -vc '172\.18\.' || true)
if [ "$players" -ne 0 ] && [ "${FORCE:-0}" != 1 ]; then
	echo "ABORT: $players player connection(s) open"
	exit 2
fi
echo "players online at the restart: $players"
(cd "$STAGE" && sha256sum -c release.sha256)
(cd "$CLIENT" && sha256sum -c release.sha256)
[ "$(sha256sum "$GAME/Game/ZNetwork.dll" | cut -c1-16)" = "$LIVE_PROXY" ] || { echo "worker proxy is not the expected one"; exit 6; }
echo "$LIVE_DB  $GAME/Game/database/Loki.gamedb" | md5sum -c -
echo "$LIVE_MANIFEST  $OVERLAY/PrerequisiteList.xml" | sha256sum -c -
mkdir -p -m 700 /opt/fear-online/log-archive
docker logs fear-online-fear-service-1 > "/opt/fear-online/log-archive/lobby-$(date -u +%Y%m%dT%H%M%SZ).log" 2>&1
docker tag server-fear-service:latest "server-fear-service:before-$TAG"
docker build -q -t "server-fear-service:$TAG" "$STAGE"
docker tag "server-fear-service:$TAG" server-fear-service:latest
cp -p "$GAME/Game/ZNetwork.dll" "$STAGE/ZNetwork.before-fallrestart.dll"
cp -p "$GAME/Game/database/Loki.gamedb" "$STAGE/Loki.before-fallrestart.gamedb"
put() { install -m 0644 "$1" "$2.staged-fallrestart" && mv "$2.staged-fallrestart" "$2"; }
put "$STAGE/ZNetwork.dll" "$GAME/Game/ZNetwork.dll"
put "$STAGE/Loki.gamedb" "$GAME/Game/database/Loki.gamedb"
back() {
	echo "$1: restoring the previous image, proxy and database"
	docker tag "server-fear-service:before-$TAG" server-fear-service:latest
	put "$STAGE/ZNetwork.before-fallrestart.dll" "$GAME/Game/ZNetwork.dll"
	put "$STAGE/Loki.before-fallrestart.gamedb" "$GAME/Game/database/Loki.gamedb"
	docker compose --profile dedicated up -d fear-service
	docker compose --profile dedicated restart loki loki-2 loki-3
}
if ! docker compose --profile dedicated up -d fear-service; then
	back "UP FAILED"
	exit 3
fi
if ! timeout 180 sh -c 'until [ "$(docker inspect -f "{{.State.Health.Status}}" fear-online-fear-service-1)" = healthy ]; do sleep 2; done'; then
	docker logs --tail 30 fear-online-fear-service-1 2>&1 | cut -c1-300
	back "NOT HEALTHY after 180 s"
	exit 4
fi
echo "lobby: $(docker inspect -f '{{.State.Health.Status}}' fear-online-fear-service-1) image $(docker inspect -f '{{.Image}}' fear-online-fear-service-1 | cut -c8-19)"
docker compose --profile dedicated restart loki loki-2 loki-3
sleep 25
joined=$(docker logs --since 2m fear-online-fear-service-1 2>&1 | grep -c 'dedi: server [0-9]* joined' || true)
echo "workers joined: $joined"
if [ "$joined" -lt 3 ]; then
	back "ONLY $joined WORKER(S) JOINED"
	exit 5
fi
for c in fear-online-loki-1 fear-online-loki-2-1 fear-online-loki-3-1; do
	printf '%s: ' "$c"
	docker exec "$c" sh -c 'echo "$(sha256sum /work/Game/ZNetwork.dll | cut -c1-16) $(md5sum /work/Game/database/Loki.gamedb | cut -c1-12)"' || echo "NOT RUNNING"
done
python3 "$CLIENT/publish.py" "$CLIENT" "$OVERLAY" "$LIVE_MANIFEST"
sha256sum "$OVERLAY/PrerequisiteList.xml" | cut -c1-16
echo "DEPLOYED $TAG"
# Rollback: client: copy $CLIENT/previous/* back (manifest last). Server: docker
# tag server-fear-service:before-$TAG server-fear-service:latest; put
# ZNetwork.before-fallrestart.dll and Loki.before-fallrestart.gamedb back; up
# -d fear-service; restart the workers.
