#!/bin/sh
# Options and robot sounds update:
#  - lobby: every account is told it is adult (NotifyUserAdult), so the game
#    options list lines up with what a click changes (the Gore row);
#  - game database (workers and clients): the Sound records the robot's
#    animations ask for in Armored Front;
#  - worker proxy: the Gun Game weapon check no longer gives up on a player
#    (it kept "removing" a stale slot entry), and names what it removes.
# Server side first (lobby, worker database), then the client package.
# Run as root on the VPS. Aborts if a player is on, unless FORCE=1 (after an
# announced restart).
set -eu
STAGE=/root/fear-sounds-20261126
CLIENT=/opt/fear-online/sounds-20261126
TAG=sounds-20261126
GAME=/opt/fear-online/map-test-release/game
OVERLAY=/opt/fear-online/map-test-release/patch
LIVE_MANIFEST=4409f78f356c5a7a931904c77748f41bc03660b81c53cd4fa885755f47adb204
LIVE_DB=19cb282f863cb4a9053cb819375a1d23
LIVE_PROXY=2bbdd5fb62349ed3d21b0142dc4f918338bb1d1d9f837f8c856ff7c222b3990b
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
echo "$LIVE_DB  $GAME/Game/database/Loki.gamedb" | md5sum -c -
echo "$LIVE_PROXY  $GAME/Game/ZNetwork.dll" | sha256sum -c -
echo "$LIVE_MANIFEST  $OVERLAY/PrerequisiteList.xml" | sha256sum -c -

mkdir -p -m 700 /opt/fear-online/log-archive
docker logs fear-online-fear-service-1 > "/opt/fear-online/log-archive/lobby-$(date -u +%Y%m%dT%H%M%SZ).log" 2>&1

docker tag server-fear-service:latest "server-fear-service:before-$TAG"
docker build -q -t "server-fear-service:$TAG" "$STAGE"
docker tag "server-fear-service:$TAG" server-fear-service:latest

cp -p "$GAME/Game/database/Loki.gamedb" "$STAGE/Loki.before-sounds.gamedb"
put() { install -m 0644 "$1" "$2.staged-sounds" && mv "$2.staged-sounds" "$2"; }
cp -p "$GAME/Game/ZNetwork.dll" "$STAGE/ZNetwork.before-sounds.dll"
put "$STAGE/Loki.gamedb" "$GAME/Game/database/Loki.gamedb"
put "$STAGE/ZNetwork.dll" "$GAME/Game/ZNetwork.dll"

back() {
	echo "$1: restoring the previous image and database"
	docker tag "server-fear-service:before-$TAG" server-fear-service:latest
	put "$STAGE/Loki.before-sounds.gamedb" "$GAME/Game/database/Loki.gamedb"
	put "$STAGE/ZNetwork.before-sounds.dll" "$GAME/Game/ZNetwork.dll"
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
	# A worker that cannot read the database does not come up: go back.
	back "ONLY $joined WORKER(S) JOINED"
	sleep 25
	docker logs --since 1m fear-online-fear-service-1 2>&1 | grep -o 'dedi: server [0-9]* joined, hosting at [0-9.:]*' || echo "NO WORKER JOINED AFTER THE ROLLBACK"
	exit 5
fi
for c in fear-online-loki-1 fear-online-loki-2-1 fear-online-loki-3-1; do
	printf '%s: ' "$c"
	docker exec "$c" sh -c 'echo "$(md5sum /work/Game/database/Loki.gamedb | cut -c1-12) $(sha256sum /work/Game/ZNetwork.dll | cut -c1-16)"' || echo "NOT RUNNING"
done

# Client side: the package first, the manifest last (publish.py).
python3 "$CLIENT/publish.py" "$CLIENT" "$OVERLAY" "$LIVE_MANIFEST"
sha256sum "$OVERLAY/PrerequisiteList.xml" | cut -c1-16
echo "DEPLOYED $TAG"
# Rollback: client: copy $CLIENT/previous/* back into the overlay (manifest
# last). Server: docker tag server-fear-service:before-$TAG
# server-fear-service:latest; put Loki.before-sounds.gamedb and
# ZNetwork.before-sounds.dll back; up -d fear-service; restart the workers.
