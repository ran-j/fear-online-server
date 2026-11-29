#!/bin/sh
# Scenario scan fixes (2026-11-28):
#   workers: ZNetwork.dll f5b8c8f9 (restart keeps the round's area, Act01Ms02 fail timers put
#            back on a restart, Runaway02 fire reset, bomb-site soldier watch)
#   lobby:   9b15dc3c (says a restart is coming, Run Away plays the level's 5 rounds, fire notice
#            for Runaway02 rounds 2/4/6)
# Workers first: the old proxy does not know the lobby's new command.
set -eu
STAGE=/root/fear-scan-20261128
TAG=scan-20261128
LIVE_LOBBY=441bfca6
LIVE_PROXY=f92fb41d
GAME=/opt/fear-online/map-test-release/game
cd /opt/fear-online
P=$(docker inspect -f '{{.State.Pid}}' fear-online-fear-service-1)
status=$(nsenter -t "$P" -n curl -s -m 5 http://127.0.0.1:8080/admin/status)
case "$status" in
*'"rooms":[]'*) ;;
*) echo "ABORT: a room exists (workers may be in use)"; exit 2 ;;
esac
case "$status" in *'"busy":true'*) echo "ABORT: a worker is busy"; exit 2 ;; esac
(cd "$STAGE" && sha256sum -c --quiet release.sha256)
[ "$(sha256sum "$GAME/Game/ZNetwork.dll" | cut -c1-8)" = "$LIVE_PROXY" ] || { echo "the live ZNetwork.dll is not $LIVE_PROXY"; exit 6; }
mkdir -p "$STAGE/previous"
cp -p "$GAME/Game/ZNetwork.dll" "$STAGE/previous/ZNetwork.dll"
put() { install -m 0644 "$1" "$2.staged-scan" && mv "$2.staged-scan" "$2"; }
put "$STAGE/ZNetwork.dll" "$GAME/Game/ZNetwork.dll"
proxy_back() {
	echo "$1: restoring the previous proxy"
	put "$STAGE/previous/ZNetwork.dll" "$GAME/Game/ZNetwork.dll"
	docker compose --profile dedicated restart loki loki-2 loki-3
}
since=$(date -u +%Y-%m-%dT%H:%M:%SZ)
docker compose --profile dedicated restart loki loki-2 loki-3
sleep 25
joined=$(docker logs --since "$since" fear-online-fear-service-1 2>&1 | grep -c 'dedi: server [0-9]* joined' || true)
echo "workers joined with the new proxy: $joined"
if [ "$joined" -lt 3 ]; then
	proxy_back "ONLY $joined WORKER(S) JOINED"
	exit 5
fi

for c in fear-online-loki-1 fear-online-loki-2-1 fear-online-loki-3-1; do
	printf '%s: ' "$c"
	docker exec "$c" sh -c 'cd /work/Game && sha256sum ZNetwork.dll | cut -c1-16' || echo "NOT RUNNING"
done
echo "DEPLOYED scan proxy"
