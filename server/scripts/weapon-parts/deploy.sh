#!/bin/sh
# Lobby only: weapon parts come off and go back on (the client sends the part serial
# alone), parts pushed out of a slot stay with their weapon, /help names the new modes.
# Run as root on the VPS. Aborts if a player is on, unless FORCE=1 (after an
# announced restart).
set -eu
STAGE=/root/fear-parts-20261126
TAG=parts-20261126
cd /opt/fear-online

P=$(docker inspect -f '{{.State.Pid}}' fear-online-fear-service-1)
players=$(nsenter -t "$P" -n ss -Htn state established '( sport = :30003 )' | awk '{print $4}' | grep -vc '172\.18\.' || true)
if [ "$players" -ne 0 ] && [ "${FORCE:-0}" != 1 ]; then
	echo "ABORT: $players player connection(s) open"
	exit 2
fi
echo "players online at the restart: $players"

(cd "$STAGE" && sha256sum -c release.sha256)

mkdir -p -m 700 /opt/fear-online/log-archive
docker logs fear-online-fear-service-1 > "/opt/fear-online/log-archive/lobby-$(date -u +%Y%m%dT%H%M%SZ).log" 2>&1

docker tag server-fear-service:latest "server-fear-service:before-$TAG"
docker build -q -t "server-fear-service:$TAG" "$STAGE"
docker tag "server-fear-service:$TAG" server-fear-service:latest

if ! docker compose --profile dedicated up -d fear-service; then
	echo "UP FAILED: restoring the previous image"
	docker tag "server-fear-service:before-$TAG" server-fear-service:latest
	docker compose --profile dedicated up -d fear-service
	docker compose --profile dedicated restart loki loki-2 loki-3
	exit 3
fi
if ! timeout 180 sh -c 'until [ "$(docker inspect -f "{{.State.Health.Status}}" fear-online-fear-service-1)" = healthy ]; do sleep 2; done'; then
	echo "NOT HEALTHY after 180 s: restoring the previous image"
	docker logs --tail 30 fear-online-fear-service-1 2>&1 | cut -c1-300
	docker tag "server-fear-service:before-$TAG" server-fear-service:latest
	docker compose --profile dedicated up -d fear-service
	docker compose --profile dedicated restart loki loki-2 loki-3
	exit 4
fi
echo "lobby: $(docker inspect -f '{{.State.Health.Status}}' fear-online-fear-service-1) image $(docker inspect -f '{{.Image}}' fear-online-fear-service-1 | cut -c8-19)"
docker compose --profile dedicated restart loki loki-2 loki-3
sleep 25
docker logs --since 2m fear-online-fear-service-1 2>&1 | grep -o 'dedi: server [0-9]* joined, hosting at [0-9.:]*' || echo "NO WORKER JOINED"
echo "DEPLOYED $TAG"
# Rollback: docker tag server-fear-service:before-$TAG server-fear-service:latest;
# docker compose --profile dedicated up -d fear-service; restart the workers.
