#!/bin/sh
# Lobby only: rejoining a running match. A player joining a room whose match is# running gets NotifyRoomGame [1] (START becomes join-in-progress); one who was in# that match may rejoin even where the room does not allow joining.
set -eu
STAGE=/root/fear-rejoin-20261128
TAG=rejoin-20261128
LIVE_LOBBY=0b5eb9a4e70aab8e
cd /opt/fear-online
P=$(docker inspect -f '{{.State.Pid}}' fear-online-fear-service-1)
players=$(nsenter -t "$P" -n ss -Htn state established '( sport = :30003 )' | awk '{print $4}' | grep -vc '172\.18\.' || true)
if [ "$players" -ne 0 ] && [ "${FORCE:-0}" != 1 ]; then
	echo "ABORT: $players player connection(s) open"
	exit 2
fi
echo "players online at the restart: $players"
(cd "$STAGE" && sha256sum -c --quiet release.sha256)
[ "$(docker exec fear-online-fear-service-1 sha256sum /usr/local/bin/go-service | cut -c1-16)" = "$LIVE_LOBBY" ] || { echo "the live lobby is not $LIVE_LOBBY"; exit 6; }
mkdir -p /opt/fear-online/log-archive
docker logs fear-online-fear-service-1 > "/opt/fear-online/log-archive/lobby-$(date -u +%Y%m%dT%H%M%SZ).log" 2>&1
docker tag server-fear-service:latest "server-fear-service:before-$TAG"
# scp from Windows drops the exec bit: without this the new lobby fails "permission denied".
chmod 755 "$STAGE/fear-online-server"
docker build -q -t "server-fear-service:$TAG" "$STAGE"
docker tag "server-fear-service:$TAG" server-fear-service:latest
lobby_back() {
	echo "$1: restoring the previous lobby image"
	docker tag "server-fear-service:before-$TAG" server-fear-service:latest
	docker compose --profile dedicated up -d fear-service
}
if ! docker compose --profile dedicated up -d fear-service; then
	lobby_back "UP FAILED"
	exit 3
fi
if ! timeout 180 sh -c 'until [ "$(docker inspect -f "{{.State.Health.Status}}" fear-online-fear-service-1)" = healthy ]; do sleep 2; done'; then
	docker logs --tail 30 fear-online-fear-service-1 2>&1 | cut -c1-300
	lobby_back "NOT HEALTHY after 180 s"
	exit 4
fi
echo "lobby: healthy, binary $(docker exec fear-online-fear-service-1 sha256sum /usr/local/bin/go-service | cut -c1-16)"
since=$(date -u +%Y-%m-%dT%H:%M:%SZ)
docker compose --profile dedicated restart loki loki-2 loki-3
sleep 25
joined=$(docker logs --since "$since" fear-online-fear-service-1 2>&1 | grep -c 'dedi: server [0-9]* joined' || true)
echo "workers joined: $joined"
if [ "$joined" -lt 3 ]; then
	echo "ONLY $joined WORKER(S) JOINED: restoring the previous lobby"
	lobby_back "WORKERS"
	docker compose --profile dedicated restart loki loki-2 loki-3
	exit 5
fi
echo "DEPLOYED rejoin"
# Rollback: docker tag server-fear-service:before-$TAG server-fear-service:latest;
# docker compose --profile dedicated up -d fear-service; restart the workers.
