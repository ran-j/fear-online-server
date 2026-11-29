#!/bin/sh
# King of the Hill on the host screen. Server side first (the lobby learns the
# King of the Hill map entries, 7xxx, and the dedicated servers get the same
# map table), then the client packages (map table and both menu files), so no
# client can pick an entry the lobby does not know yet.
# Run as root on the VPS. Aborts if a player is on, unless FORCE=1 (after an
# announced restart).
set -eu
STAGE=/root/fear-kothmenu-20261126
CLIENT=/opt/fear-online/kothmenu-20261126
TAG=kothmenu-20261126
GAME=/opt/fear-online/map-test-release/game
OVERLAY=/opt/fear-online/map-test-release/patch
LIVE_MANIFEST=bdd6fd6ad7e713982d456e24e049825f30fa64bff0b439c64ec006bdb1b65b85
cd /opt/fear-online

P=$(docker inspect -f '{{.State.Pid}}' fear-online-fear-service-1)
players=$(nsenter -t "$P" -n ss -Htn state established '( sport = :30003 )' | awk '{print $4}' | grep -vc '172\.18\.' || true)
if [ "$players" -ne 0 ] && [ "${FORCE:-0}" != 1 ]; then
	echo "ABORT: $players player connection(s) open"
	exit 2
fi
echo "players online at the restart: $players"

(cd "$STAGE" && sha256sum -c release.sha256)
echo "79255083abc4c51e8d8ebfb92df5b35b  $GAME/e3.Arch01" | md5sum -c -
echo "$LIVE_MANIFEST  $OVERLAY/PrerequisiteList.xml" | sha256sum -c -

mkdir -p -m 700 /opt/fear-online/log-archive
docker logs fear-online-fear-service-1 > "/opt/fear-online/log-archive/lobby-$(date -u +%Y%m%dT%H%M%SZ).log" 2>&1

docker tag server-fear-service:latest "server-fear-service:before-$TAG"
docker build -q -t "server-fear-service:$TAG" "$STAGE"
docker tag "server-fear-service:$TAG" server-fear-service:latest

# Map table for the workers: keep the current one, swap in place atomically.
cp "$GAME/e3.Arch01" "$STAGE/e3.before-kothmenu.Arch01"
install -m 0644 "$STAGE/e3.Arch01" "$GAME/.e3.Arch01.staged"
mv "$GAME/.e3.Arch01.staged" "$GAME/e3.Arch01"

if ! docker compose --profile dedicated up -d fear-service; then
	echo "UP FAILED: restoring the previous image and map table"
	docker tag "server-fear-service:before-$TAG" server-fear-service:latest
	install -m 0644 "$STAGE/e3.before-kothmenu.Arch01" "$GAME/.e3.Arch01.staged"
	mv "$GAME/.e3.Arch01.staged" "$GAME/e3.Arch01"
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
	docker exec "$c" sh -c 'md5sum /work/e3.Arch01 | cut -c1-12' || echo "NOT RUNNING"
done

# Client side: packages first, the manifest last (publish.py).
python3 "$CLIENT/publish.py" "$CLIENT" "$OVERLAY" "$LIVE_MANIFEST"
sha256sum "$OVERLAY/PrerequisiteList.xml" | cut -c1-16
echo "DEPLOYED $TAG"
# Rollback: client: copy $CLIENT/previous/* back into the overlay (manifest
# last). Server: docker tag server-fear-service:before-$TAG
# server-fear-service:latest; put e3.before-kothmenu.Arch01 back; up -d
# fear-service; restart the workers.
