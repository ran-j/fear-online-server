#!/bin/sh
# PvE checkpoints: a team wipe restarts the round from its checkpoint (lobby),
# and the worker's 13-minute round time applies to Free for All maps only.
# Run as root on the VPS from the stage directory. Aborts if a player is on.
set -eu
STAGE=/root/fear-pve-checkpoint-20261125
TAG=pve-checkpoint-20261125
GAME=/opt/fear-online/map-test-release/game/Game
cd /opt/fear-online

# 1. Nobody may be connected (only the Loki workers, 172.18.x, are allowed).
P=$(docker inspect -f '{{.State.Pid}}' fear-online-fear-service-1)
players=$(nsenter -t "$P" -n ss -Htn state established '( sport = :30003 )' | awk '{print $4}' | grep -vc '172\.18\.' || true)
if [ "$players" -ne 0 ]; then
	echo "ABORT: $players player connection(s) open"
	exit 2
fi

# 2. The files must be the ones this change was built against.
(cd "$STAGE" && sha256sum -c release.sha256)
echo "6eef855891c47dcff17dfc7e072fa9464f71486c79f35942c2aa16e0d278555f  $GAME/ZNetwork.dll" | sha256sum -c -

# 3. Keep the current lobby log: recreating the container discards it.
mkdir -p -m 700 /opt/fear-online/log-archive
docker logs fear-online-fear-service-1 > "/opt/fear-online/log-archive/lobby-$(date -u +%Y%m%dT%H%M%SZ).log" 2>&1

# 4. New lobby image on top of the current one; keep a rollback tag.
docker tag server-fear-service:latest "server-fear-service:before-$TAG"
docker build -q -t "server-fear-service:$TAG" "$STAGE"
docker tag "server-fear-service:$TAG" server-fear-service:latest

# 5. Worker proxy: keep the current one, then swap in place atomically.
cp "$GAME/ZNetwork.dll" "$STAGE/ZNetwork.before-pve-checkpoint.dll"
install -m 0644 "$STAGE/ZNetwork.dll" "$GAME/.ZNetwork.dll.staged"
mv "$GAME/.ZNetwork.dll.staged" "$GAME/ZNetwork.dll"

# 6. Recreate the lobby, restart the workers so they load the new proxy.
if ! docker compose --profile dedicated up -d fear-service; then
	echo "UP FAILED: restoring the previous image and proxy"
	docker tag "server-fear-service:before-$TAG" server-fear-service:latest
	install -m 0644 "$STAGE/ZNetwork.before-pve-checkpoint.dll" "$GAME/.ZNetwork.dll.staged"
	mv "$GAME/.ZNetwork.dll.staged" "$GAME/ZNetwork.dll"
	docker compose --profile dedicated up -d fear-service
	docker compose --profile dedicated restart loki loki-2 loki-3
	exit 3
fi
timeout 180 sh -c 'until [ "$(docker inspect -f "{{.State.Health.Status}}" fear-online-fear-service-1)" = healthy ]; do sleep 2; done'
echo "lobby: $(docker inspect -f '{{.State.Health.Status}}' fear-online-fear-service-1) image $(docker inspect -f '{{.Image}}' fear-online-fear-service-1 | cut -c8-19)"
docker compose --profile dedicated restart loki loki-2 loki-3
sleep 25

# 7. Check: workers back in the pool and running the new proxy.
docker logs --since 2m fear-online-fear-service-1 2>&1 | grep -o 'dedi: server [0-9]* joined, hosting at [0-9.:]*' || echo "NO WORKER JOINED"
for c in fear-online-loki-1 fear-online-loki-2-1 fear-online-loki-3-1; do
	printf '%s: ' "$c"
	docker exec "$c" sh -c 'sha256sum /work/Game/ZNetwork.dll | cut -c1-16' || echo "NOT RUNNING"
done
echo "DEPLOYED $TAG"
# Rollback: docker tag server-fear-service:before-$TAG server-fear-service:latest;
# put ZNetwork.before-pve-checkpoint.dll back; up -d fear-service; restart the workers.
