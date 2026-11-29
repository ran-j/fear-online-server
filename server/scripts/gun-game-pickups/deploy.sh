#!/bin/sh
# Worker proxy only: in Gun Game, weapons lying in the map cannot be picked
# up, and the weapon check runs from the start of the match (it used to wait
# for the first kill). No lobby restart and nothing for clients.
# The file is swapped in place; a worker that is hosting a match keeps the
# old one until it exits after the match (workers restart after every match),
# idle workers are restarted now.
# Run as root on the VPS.
set -eu
STAGE=/root/fear-ggonly-20261126
GAME=/opt/fear-online/map-test-release/game
LIVE_PROXY=602173109530c9ebd26062581b2757fc1881aa0ca08e8afda45768310721f1a2
cd /opt/fear-online

(cd "$STAGE" && sha256sum -c release.sha256)
echo "$LIVE_PROXY  $GAME/Game/ZNetwork.dll" | sha256sum -c -
cp -p "$GAME/Game/ZNetwork.dll" "$STAGE/ZNetwork.before-ggonly.dll"
install -m 0644 "$STAGE/ZNetwork.dll" "$GAME/Game/ZNetwork.dll.staged-ggonly"
mv "$GAME/Game/ZNetwork.dll.staged-ggonly" "$GAME/Game/ZNetwork.dll"

for c in fear-online-loki-1 fear-online-loki-2-1 fear-online-loki-3-1; do
	if docker exec "$c" grep -q 'On_HOST_GAME_START map=' /work/Game/znetwork_proxy.log 2>/dev/null; then
		echo "$c: hosting a match, takes the new proxy when it restarts after the match"
	else
		docker restart -t 5 "$c" >/dev/null
		echo "$c: idle, restarted"
	fi
done
sleep 25
docker logs --since 1m fear-online-fear-service-1 2>&1 | grep -o 'dedi: server [0-9]* joined, hosting at [0-9.:]*' || echo "no worker joined in the last minute"
for c in fear-online-loki-1 fear-online-loki-2-1 fear-online-loki-3-1; do
	printf '%s: ' "$c"
	docker exec "$c" sh -c 'sha256sum /work/Game/ZNetwork.dll | cut -c1-16' || echo "NOT RUNNING"
done
echo "DEPLOYED ggonly-20261126"
# Rollback: put ZNetwork.before-ggonly.dll back over $GAME/Game/ZNetwork.dll
# and restart the idle workers.
