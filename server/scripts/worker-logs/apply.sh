#!/bin/sh
# Applies keep-worker-logs.py and recreates the three match workers (not the
# lobby). Run as root on the VPS from the folder holding both files. Aborts if
# a player is on, or if a worker is hosting a match.
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
cd /opt/fear-online

P=$(docker inspect -f '{{.State.Pid}}' fear-online-fear-service-1)
players=$(nsenter -t "$P" -n ss -Htn state established '( sport = :30003 )' | awk '{print $4}' | grep -vc '172\.18\.' || true)
if [ "$players" -ne 0 ]; then
	echo "ABORT: $players player connection(s) open"
	exit 2
fi

backup="compose.override.before-worker-logs.$(date -u +%Y%m%d-%H%M%S).yaml"
cp -p compose.override.yaml "$backup"
install -d -m 0750 -o 10002 -g 10002 /opt/fear-online/worker-logs
python3 "$HERE/keep-worker-logs.py" compose.override.yaml
if ! docker compose --profile dedicated config -q; then
	echo "CONFIG INVALID: restoring $backup"
	cp -p "$backup" compose.override.yaml
	exit 3
fi
lobby_before=$(docker inspect -f '{{.Id}} {{.State.StartedAt}}' fear-online-fear-service-1)
if ! docker compose --profile dedicated up -d --no-deps loki loki-2 loki-3; then
	echo "UP FAILED: restoring $backup"
	cp -p "$backup" compose.override.yaml
	docker compose --profile dedicated up -d --no-deps loki loki-2 loki-3
	exit 4
fi
sleep 30
lobby_after=$(docker inspect -f '{{.Id}} {{.State.StartedAt}}' fear-online-fear-service-1)
[ "$lobby_before" = "$lobby_after" ] && echo "lobby untouched" || echo "WARNING: the lobby container changed"
docker ps --format '{{.Names}} {{.Status}}' | grep loki
docker logs --since 2m fear-online-fear-service-1 2>&1 | grep -o 'dedi: server [0-9]* joined, hosting at [0-9.:]*' || echo "NO WORKER JOINED"
ls -la /opt/fear-online/worker-logs
for c in fear-online-loki-1 fear-online-loki-2-1 fear-online-loki-3-1; do
	printf '%s: ' "$c"
	docker exec "$c" sh -c 'readlink /work/Game/znetwork_proxy.log; wc -l < /work/Game/znetwork_proxy.log' | tr '\n' ' '
	echo
done
echo "APPLIED (backup: $backup)"
