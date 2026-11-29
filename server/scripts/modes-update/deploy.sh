#!/bin/sh
# Modes update: King of the Hill hill placement (middle, fair to both spawns,
# towards the team behind), Gun Game last step keeps no gun, chat lines carry
# their sender, King of the Hill / Gun Game named as modes, mode switch from
# inside a room. Server side first (lobby, worker map table, worker proxy),
# then the client packages (map table and both menu files).
# Run as root on the VPS. Aborts if a player is on, unless FORCE=1 (after an
# announced restart).
set -eu
STAGE=/root/fear-modes-20261126
CLIENT=/opt/fear-online/modes-20261126
TAG=modes-20261126
GAME=/opt/fear-online/map-test-release/game
OVERLAY=/opt/fear-online/map-test-release/patch
LIVE_MANIFEST=c0991507080d07c2501e33f67b9fdf68a66f0f27001c935fd4e13c8698bda1e0
LIVE_PROXY=5990a6c3e16620364ef96be69bf95e921269aaa54c91036cfd4f0a66ee1aa52c
LIVE_E3=0a625b03eaa5d44869a40a5c2605ebf2
cd /opt/fear-online

P=$(docker inspect -f '{{.State.Pid}}' fear-online-fear-service-1)
players=$(nsenter -t "$P" -n ss -Htn state established '( sport = :30003 )' | awk '{print $4}' | grep -vc '172\.18\.' || true)
if [ "$players" -ne 0 ] && [ "${FORCE:-0}" != 1 ]; then
	echo "ABORT: $players player connection(s) open"
	exit 2
fi
echo "players online at the restart: $players"

(cd "$STAGE" && sha256sum -c release.sha256)
echo "$LIVE_PROXY  $GAME/Game/ZNetwork.dll" | sha256sum -c -
echo "$LIVE_E3  $GAME/e3.Arch01" | md5sum -c -
echo "$LIVE_MANIFEST  $OVERLAY/PrerequisiteList.xml" | sha256sum -c -

mkdir -p -m 700 /opt/fear-online/log-archive
docker logs fear-online-fear-service-1 > "/opt/fear-online/log-archive/lobby-$(date -u +%Y%m%dT%H%M%SZ).log" 2>&1

docker tag server-fear-service:latest "server-fear-service:before-$TAG"
docker build -q -t "server-fear-service:$TAG" "$STAGE"
docker tag "server-fear-service:$TAG" server-fear-service:latest

# Worker files: keep the current ones, swap in place atomically.
cp "$GAME/e3.Arch01" "$STAGE/e3.before-modes.Arch01"
cp "$GAME/Game/ZNetwork.dll" "$STAGE/ZNetwork.before-modes.dll"
put() { install -m 0644 "$1" "$2.staged-modes" && mv "$2.staged-modes" "$2"; }
put "$STAGE/e3.Arch01" "$GAME/e3.Arch01"
put "$STAGE/ZNetwork.dll" "$GAME/Game/ZNetwork.dll"

if ! docker compose --profile dedicated up -d fear-service; then
	echo "UP FAILED: restoring the previous image, map table and proxy"
	docker tag "server-fear-service:before-$TAG" server-fear-service:latest
	put "$STAGE/e3.before-modes.Arch01" "$GAME/e3.Arch01"
	put "$STAGE/ZNetwork.before-modes.dll" "$GAME/Game/ZNetwork.dll"
	docker compose --profile dedicated up -d fear-service
	docker compose --profile dedicated restart loki loki-2 loki-3
	exit 3
fi
timeout 180 sh -c 'until [ "$(docker inspect -f "{{.State.Health.Status}}" fear-online-fear-service-1)" = healthy ]; do sleep 2; done'
echo "lobby: $(docker inspect -f '{{.State.Health.Status}}' fear-online-fear-service-1) image $(docker inspect -f '{{.Image}}' fear-online-fear-service-1 | cut -c8-19)"
docker compose --profile dedicated restart loki loki-2 loki-3
sleep 25
docker logs --since 2m fear-online-fear-service-1 2>&1 | grep -o 'dedi: server [0-9]* joined, hosting at [0-9.:]*' || echo "NO WORKER JOINED"
docker logs --since 2m fear-online-fear-service-1 2>&1 | grep -o 'advertising [0-9]* open map(s)' | tail -1 || true
for c in fear-online-loki-1 fear-online-loki-2-1 fear-online-loki-3-1; do
	printf '%s: ' "$c"
	docker exec "$c" sh -c 'echo "$(md5sum /work/e3.Arch01 | cut -c1-12) $(sha256sum /work/Game/ZNetwork.dll | cut -c1-16)"' || echo "NOT RUNNING"
done

# Client side: packages first, the manifest last (publish.py).
python3 "$CLIENT/publish.py" "$CLIENT" "$OVERLAY" "$LIVE_MANIFEST"
sha256sum "$OVERLAY/PrerequisiteList.xml" | cut -c1-16
echo "DEPLOYED $TAG"
# Rollback: client: copy $CLIENT/previous/* back into the overlay (manifest
# last). Server: docker tag server-fear-service:before-$TAG
# server-fear-service:latest; put e3.before-modes.Arch01 and
# ZNetwork.before-modes.dll back; up -d fear-service; restart the workers.
