#!/bin/sh
# Game database only (no lobby restart): the Armored Front mission record
# now lists the map's sound bank. Worker file first, then the client package
# and the manifest. A worker that is hosting a match keeps the old file until
# it exits after the match; idle workers are restarted now. The client update
# notice timer tells online players to restart their game.
# Run as root on the VPS.
set -eu
STAGE=/opt/fear-online/missionsound-20261126
GAME=/opt/fear-online/map-test-release/game
OVERLAY=/opt/fear-online/map-test-release/patch
LIVE_MANIFEST=e2770897b7b50a634f042a60955b8d0840d46f80e6b1aca99b8046c740cd1dec
LIVE_DB=8cd00e2fed7fc5d5c9ecc2c8699b89e2
cd /opt/fear-online

(cd "$STAGE" && sha256sum -c release.sha256)
echo "$LIVE_DB  $GAME/Game/database/Loki.gamedb" | md5sum -c -
echo "$LIVE_MANIFEST  $OVERLAY/PrerequisiteList.xml" | sha256sum -c -

cp -p "$GAME/Game/database/Loki.gamedb" "$STAGE/Loki.before-missionsound.gamedb"
install -m 0644 "$STAGE/Loki.gamedb" "$GAME/Game/database/Loki.gamedb.staged-missionsound"
mv "$GAME/Game/database/Loki.gamedb.staged-missionsound" "$GAME/Game/database/Loki.gamedb"

for c in fear-online-loki-1 fear-online-loki-2-1 fear-online-loki-3-1; do
	if docker exec "$c" grep -q 'On_HOST_GAME_START map=' /work/Game/znetwork_proxy.log 2>/dev/null; then
		echo "$c: hosting a match, takes the new database when it restarts after the match"
	else
		docker restart -t 5 "$c" >/dev/null
		echo "$c: idle, restarted"
	fi
done
sleep 25
docker logs --since 1m fear-online-fear-service-1 2>&1 | grep -o 'dedi: server [0-9]* joined, hosting at [0-9.:]*' || echo "no worker joined in the last minute"
for c in fear-online-loki-1 fear-online-loki-2-1 fear-online-loki-3-1; do
	printf '%s: ' "$c"
	docker exec "$c" sh -c 'md5sum /work/Game/database/Loki.gamedb | cut -c1-12' || echo "NOT RUNNING"
done

python3 "$STAGE/publish.py" "$STAGE" "$OVERLAY" "$LIVE_MANIFEST"
sha256sum "$OVERLAY/PrerequisiteList.xml" | cut -c1-16
echo "DEPLOYED missionsound-20261126"
# Rollback: copy $STAGE/previous/* back into the overlay (manifest last), put
# Loki.before-missionsound.gamedb back over the worker file, restart the idle
# workers.
