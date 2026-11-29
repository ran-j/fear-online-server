#!/bin/sh
# Smoke: host a match on a real LokiServer with the staged proxy. With
# RESTART=1 the lobby then ends the round the way a PvE wipe does and waits
# for the host to begin it again.
# usage: smoke-cp.sh <stage dir> <map> <restart 0|1>
set -eu
STAGE=$1; MAP=$2; RESTART=$3
LIVE=/opt/fear-online/map-test-release/game
cd /opt/fear-online-map-test
compose() { docker compose -p fear-online-map-test -f compose.yaml "$@"; }
service=$(compose ps -q fear-service)
[ -n "$service" ]

# The live game dir with only the proxy replaced (hard links, nothing copied).
if [ ! -d "$STAGE/game" ]; then
	cp -al "$LIVE" "$STAGE/game"
	rm -f "$STAGE/game/Game/ZNetwork.dll"
	install -m 0644 "$STAGE/ZNetwork.dll" "$STAGE/game/Game/ZNetwork.dll"
fi

docker cp "$STAGE/loki-smoke.test" "$service:/tmp/loki-smoke-cp.test"
docker exec -u 0 "$service" chmod 755 /tmp/loki-smoke-cp.test
worker=fear-online-cp-smoke
docker rm -f "$worker" >/dev/null 2>&1 || true
docker exec -e LOKI_SMOKE=1 -e LOKI_SMOKE_PORT=31004 -e LOKI_SMOKE_MAP="$MAP" -e LOKI_SMOKE_HOLD=70s -e LOKI_SMOKE_ROUND_RESTART="$RESTART" \
	"$service" timeout 110s /tmp/loki-smoke-cp.test -test.v -test.run '^TestLokiSmoke$' >"$STAGE/smoke-$MAP-go.log" 2>&1 &
test_pid=$!
sleep 1
docker run -d --init --name "$worker" --network "container:$service" \
	--mount "type=bind,src=$STAGE/game,dst=/game,readonly" --device /dev/ntsync:/dev/ntsync \
	-e TZ=UTC -e LOKI_PORT=27922 -e LOKI_PUBLIC_IP=127.0.0.1 -e LOKI_LOBBY_IP=127.0.0.1 -e LOKI_LOBBY_PORT=31004 \
	--entrypoint /bin/sh fear-loki-wine:wine11-resolute /usr/local/bin/fear-loki >/dev/null
for attempt in $(seq 1 75); do
	sleep 1
	docker exec "$worker" cat /work/Game/znetwork_proxy.log >"$STAGE/smoke-$MAP-loki.log" 2>/dev/null || true
	if grep -q 'ROUND RESTART\|still connected\|disconnected' "$STAGE/smoke-$MAP-go.log" 2>/dev/null; then sleep 2; break; fi
	if [ "$RESTART" = 0 ] && grep -Fq 'World loaded' "$STAGE/smoke-$MAP-loki.log"; then sleep 5; break; fi
done
docker exec "$worker" cat /work/Game/znetwork_proxy.log >"$STAGE/smoke-$MAP-loki.log" 2>/dev/null || true
alive=$(docker inspect -f '{{.State.Running}}' "$worker" 2>/dev/null || echo gone)
docker logs "$worker" >"$STAGE/smoke-$MAP-wine.log" 2>&1 || true
docker stop -t 2 "$worker" >/dev/null 2>&1 || true
docker rm "$worker" >/dev/null 2>&1 || true
kill "$test_pid" 2>/dev/null || true
wait "$test_pid" 2>/dev/null || true
docker exec "$service" pkill -f loki-smoke-cp.test 2>/dev/null || true
echo "== map $MAP: worker running at the end: $alive"
grep -a -i -F "Loading world: " "$STAGE/smoke-$MAP-loki.log" | tail -1 || true
echo "world loaded lines: $(grep -a -c 'World loaded' "$STAGE/smoke-$MAP-loki.log" || true)"
grep -a -E 'ffa:|xception|crash|ROUND_END|BEGIN_ROUND|RoundEnd|BeginRound' "$STAGE/smoke-$MAP-loki.log" | tail -12 || echo "no ffa/round lines in the worker log"
grep -a -E 'ROUND RESTART|sent Notify|round [0-9]+ begins|PASS|FAIL|hosts room|panic' "$STAGE/smoke-$MAP-go.log" || true
