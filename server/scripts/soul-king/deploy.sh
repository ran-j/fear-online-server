#!/bin/sh
# Soul King (the game's "Ghost" mode) on Kill House:
#  - lobby: map table row 618 (MapMode 6 on TAM_Killhouse), the match ends on
#    the host's time-out for the Soul King, results per player;
#  - workers: the same map table, the proxy that keeps the mode's soldiers
#    alive, and its two data files (Game/soulking.gamedb, Game/soulking.txt);
#  - clients: the map table package.
# Server side first, the client package after. Run as root on the VPS. Aborts
# if a player is on, unless FORCE=1 (after an announced restart).
set -eu
STAGE=/root/fear-soulking-20261126
CLIENT=/opt/fear-online/soulking-20261126
TAG=soulking-20261126
GAME=/opt/fear-online/map-test-release/game
OVERLAY=/opt/fear-online/map-test-release/patch
LIVE_MANIFEST=dfdce4ff3962098859beb7984b599e8d08f669bd0675a6e78a7457b1ee18758e
LIVE_PROXY=451b859810d5973ea5c4645bccb2f60b1a2577d9f030809ebe391a5f87f0da8a
LIVE_E3=066c63a9b3407d007c1da5b4fb781cd4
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
echo "$LIVE_PROXY  $GAME/Game/ZNetwork.dll" | sha256sum -c -
echo "$LIVE_E3  $GAME/e3.Arch01" | md5sum -c -
echo "$LIVE_MANIFEST  $OVERLAY/PrerequisiteList.xml" | sha256sum -c -

mkdir -p -m 700 /opt/fear-online/log-archive
docker logs fear-online-fear-service-1 > "/opt/fear-online/log-archive/lobby-$(date -u +%Y%m%dT%H%M%SZ).log" 2>&1

docker tag server-fear-service:latest "server-fear-service:before-$TAG"
docker build -q -t "server-fear-service:$TAG" "$STAGE"
docker tag "server-fear-service:$TAG" server-fear-service:latest

# Worker files: keep the current ones, swap in place atomically.
cp -p "$GAME/e3.Arch01" "$STAGE/e3.before-soulking.Arch01"
cp -p "$GAME/Game/ZNetwork.dll" "$STAGE/ZNetwork.before-soulking.dll"
put() { install -m 0644 "$1" "$2.staged-soulking" && mv "$2.staged-soulking" "$2"; }
put "$STAGE/soulking.gamedb" "$GAME/Game/soulking.gamedb"
put "$STAGE/soulking.txt" "$GAME/Game/soulking.txt"
put "$STAGE/e3.Arch01" "$GAME/e3.Arch01"
put "$STAGE/ZNetwork.dll" "$GAME/Game/ZNetwork.dll"

back() {
	echo "$1: restoring the previous image, map table and proxy"
	docker tag "server-fear-service:before-$TAG" server-fear-service:latest
	put "$STAGE/e3.before-soulking.Arch01" "$GAME/e3.Arch01"
	put "$STAGE/ZNetwork.before-soulking.dll" "$GAME/Game/ZNetwork.dll"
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
	sleep 25
	docker logs --since 1m fear-online-fear-service-1 2>&1 | grep -o 'dedi: server [0-9]* joined, hosting at [0-9.:]*' || echo "NO WORKER JOINED AFTER THE ROLLBACK"
	exit 5
fi
docker logs --since 2m fear-online-fear-service-1 2>&1 | grep -o 'advertising [0-9]* open map(s)' | tail -1 || true
for c in fear-online-loki-1 fear-online-loki-2-1 fear-online-loki-3-1; do
	printf '%s: ' "$c"
	docker exec "$c" sh -c 'echo "$(md5sum /work/e3.Arch01 | cut -c1-12) $(sha256sum /work/Game/ZNetwork.dll | cut -c1-16) $(ls /work/Game/soulking.gamedb /work/Game/soulking.txt 2>/dev/null | wc -l) soul king file(s)"' || echo "NOT RUNNING"
done

# Client side: the package first, the manifest last (publish.py).
python3 "$CLIENT/publish.py" "$CLIENT" "$OVERLAY" "$LIVE_MANIFEST"
sha256sum "$OVERLAY/PrerequisiteList.xml" | cut -c1-16
echo "DEPLOYED $TAG"
# Rollback: client: copy $CLIENT/previous/* back into the overlay (manifest
# last). Server: docker tag server-fear-service:before-$TAG
# server-fear-service:latest; put e3.before-soulking.Arch01 and
# ZNetwork.before-soulking.dll back; up -d fear-service; restart the workers.
# The two soulking files can stay: only the new proxy reads them.
