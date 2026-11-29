#!/bin/sh
# Smoke: host a Soul King match on a real LokiServer (test lobby, Wine worker)
# with the staged proxy, map table and soldier files. FEAR_SOULKING_TEST makes
# the proxy create the soldiers with nobody in the match and log where they
# are. usage: smoke-sk.sh <stage dir> <map>
set -eu
STAGE=$1; MAP=$2
LIVE=/opt/fear-online/map-test-release/game
cd /opt/fear-online-map-test
compose() { docker compose -p fear-online-map-test -f compose.yaml "$@"; }
compose up -d fear-service >/dev/null 2>&1
service=$(compose ps -q fear-service)
[ -n "$service" ]

# The live game dir with only the release's files replaced or added (hard
# links, nothing else copied).
rm -rf "$STAGE/game"
cp -al "$LIVE" "$STAGE/game"
rm -f "$STAGE/game/Game/ZNetwork.dll" "$STAGE/game/e3.Arch01"
install -m 0644 "$STAGE/ZNetwork.dll" "$STAGE/game/Game/ZNetwork.dll"
install -m 0644 "$STAGE/e3.Arch01" "$STAGE/game/e3.Arch01"
install -m 0644 "$STAGE/soulking.gamedb" "$STAGE/game/Game/soulking.gamedb"
install -m 0644 "$STAGE/soulking.txt" "$STAGE/game/Game/soulking.txt"

docker cp "$STAGE/loki-smoke.test" "$service:/tmp/loki-smoke-sk.test"
docker exec -u 0 "$service" chmod 755 /tmp/loki-smoke-sk.test
worker=fear-online-sk-smoke
docker rm -f "$worker" >/dev/null 2>&1 || true
docker exec -e LOKI_SMOKE=1 -e LOKI_SMOKE_PORT=31004 -e LOKI_SMOKE_MAP="$MAP" -e LOKI_SMOKE_HOLD=45s \
	"$service" timeout 110s /tmp/loki-smoke-sk.test -test.v -test.run '^TestLokiSmoke$' >"$STAGE/smoke-$MAP-go.log" 2>&1 &
test_pid=$!
sleep 1
docker run -d --init --name "$worker" --network "container:$service" \
	--mount "type=bind,src=$STAGE/game,dst=/game,readonly" --device /dev/ntsync:/dev/ntsync \
	-e TZ=UTC -e FEAR_SOULKING_TEST=1 -e LOKI_PORT=27922 -e LOKI_PUBLIC_IP=127.0.0.1 -e LOKI_LOBBY_IP=127.0.0.1 -e LOKI_LOBBY_PORT=31004 \
	--entrypoint /bin/sh fear-loki-wine:wine11-resolute /usr/local/bin/fear-loki >/dev/null
for attempt in $(seq 1 90); do
	sleep 1
	docker exec "$worker" cat /work/Game/znetwork_proxy.log >"$STAGE/smoke-$MAP-loki.tmp" 2>/dev/null && [ -s "$STAGE/smoke-$MAP-loki.tmp" ] && mv "$STAGE/smoke-$MAP-loki.tmp" "$STAGE/smoke-$MAP-loki.log" || true
	if grep -q 'still connected\|disconnected\|^--- \|^FAIL\|^PASS' "$STAGE/smoke-$MAP-go.log" 2>/dev/null; then break; fi
done
docker exec "$worker" cat /work/Game/znetwork_proxy.log >"$STAGE/smoke-$MAP-loki.tmp" 2>/dev/null && [ -s "$STAGE/smoke-$MAP-loki.tmp" ] && mv "$STAGE/smoke-$MAP-loki.tmp" "$STAGE/smoke-$MAP-loki.log" || true
alive=$(docker inspect -f '{{.State.Running}}' "$worker" 2>/dev/null || echo gone)
docker logs "$worker" >"$STAGE/smoke-$MAP-wine.log" 2>&1 || true
docker stop -t 2 "$worker" >/dev/null 2>&1 || true
docker rm "$worker" >/dev/null 2>&1 || true
kill "$test_pid" 2>/dev/null || true
wait "$test_pid" 2>/dev/null || true
docker exec "$service" pkill -f loki-smoke-sk.test 2>/dev/null || true
compose stop fear-service >/dev/null 2>&1 || true
echo "== map $MAP: worker running at the end: $alive"
grep -a -i -F "Loading world: " "$STAGE/smoke-$MAP-loki.log" | tail -1 || true
echo "world loaded lines: $(grep -a -c 'World loaded' "$STAGE/smoke-$MAP-loki.log" || true)"
grep -a -E 'soul king: (level|soldier|[0-9]+ soldier|faulted|no |a |kind|test)|gun game:|ffa:|xception|crash|Assert' "$STAGE/smoke-$MAP-loki.log" | tail -30 || echo "no soul king lines in the worker log"
grep -a -E 'PASS|FAIL|hosts room|panic' "$STAGE/smoke-$MAP-go.log" || true
