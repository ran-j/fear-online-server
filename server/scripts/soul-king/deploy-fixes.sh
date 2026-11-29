#!/bin/sh
# Soul King fixes: players go in as specters (lobby sends the specter character
# and its attack), the wait room shows everyone (one team), and the worker
# proxy also puts soldiers where players have been and reports whether they
# move. Lobby image and worker proxy only. Run as root on the VPS. Aborts if a
# player is on, unless FORCE=1 (after an announced restart).
set -eu
STAGE=/root/fear-soulking2-20261126
TAG=soulking2-20261126
GAME=/opt/fear-online/map-test-release/game
LIVE_PROXY=14b47781c3922ef67295a65f3a52dfddd5017f5fcc3676a298fc57ffab1b025f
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
mkdir -p -m 700 /opt/fear-online/log-archive
docker logs fear-online-fear-service-1 > "/opt/fear-online/log-archive/lobby-$(date -u +%Y%m%dT%H%M%SZ).log" 2>&1
docker tag server-fear-service:latest "server-fear-service:before-$TAG"
docker build -q -t "server-fear-service:$TAG" "$STAGE"
docker tag "server-fear-service:$TAG" server-fear-service:latest
cp -p "$GAME/Game/ZNetwork.dll" "$STAGE/ZNetwork.before-soulking2.dll"
put() { install -m 0644 "$1" "$2.staged-soulking2" && mv "$2.staged-soulking2" "$2"; }
put "$STAGE/ZNetwork.dll" "$GAME/Game/ZNetwork.dll"
back() {
	echo "$1: restoring the previous image and proxy"
	docker tag "server-fear-service:before-$TAG" server-fear-service:latest
	put "$STAGE/ZNetwork.before-soulking2.dll" "$GAME/Game/ZNetwork.dll"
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
	docker exec "$c" sh -c 'sha256sum /work/Game/ZNetwork.dll | cut -c1-16' || echo "NOT RUNNING"
done
echo "DEPLOYED $TAG"
# Rollback: docker tag server-fear-service:before-$TAG server-fear-service:latest;
# put ZNetwork.before-soulking2.dll back; up -d fear-service; restart the workers.
