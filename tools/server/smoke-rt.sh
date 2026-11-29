#!/bin/sh
# usage: smoke-rt.sh <tag> [hold] [map]
# Runs the Go smoke lobby and a LokiServer from the separate test runtime
# folder (so the game that is open is not touched), then prints the soul king
# lines of that server's own proxy log.
SC="C:/fear-work"
RT="/f/SteamLibrary/steamapps/common/FEAR Online/SoulKingTestRuntime"
tag=$1; hold=${2:-90s}; map=${3:-618}
rm -f "$RT/Game/znetwork_proxy.log"
(cd /c/fear-online-server/server && LOKI_SMOKE_ROUND_RESTART=${LOKI_SMOKE_ROUND_RESTART:-} LOKI_SMOKE_RESTART_ROUND=${LOKI_SMOKE_RESTART_ROUND:-} LOKI_SMOKE_COMING_ROUND=${LOKI_SMOKE_COMING_ROUND:-} LOKI_SMOKE_RESTART_WAIT=${LOKI_SMOKE_RESTART_WAIT:-} LOKI_SMOKE=1 LOKI_SMOKE_PORT=30014 LOKI_SMOKE_HOLD=$hold LOKI_SMOKE_MAP=$map go test ./internal/proudnet/ -run TestLokiSmoke -count=1 -v -timeout 10m > "$SC/sk/smoke_$tag.log" 2>&1) &
sleep 6
(cd "$RT" && ./LokiServer.exe -port 27913 +GAMEIP 127.0.0.1 +GAMEPORT 30014 +DEDIIP 127.0.0.1:27913 -optionsfile 'DediOptions\Dedi.txt' +errorlog 1 +alwaysflushlog 1 $LOKI_EXTRA &)
wait
echo "== lobby"; tail -3 "$SC/sk/smoke_$tag.log"
echo "== proxy"; grep -a "soul king\|Loading world\|World loaded\|faulted\|Error\|ERROR\|Assert\|assert" "$RT/Game/znetwork_proxy.log" | cut -c1-220 | tail -${TAIL:-60}
echo "== dumps"; ls "$RT"/*.dmp "$RT"/DumpFiles 2>/dev/null | tail -5
