#!/bin/sh
# Deploys only once nobody is connected. Never warns, never forces (owner, 2026-11-28:
# "Don't turn the server off with 10 people on"). Gives up after 24 h.
cd /opt/fear-online
D=/root/fear-panel-20261128/deploy.sh
count() { P=$(docker inspect -f "{{.State.Pid}}" fear-online-fear-service-1); nsenter -t "$P" -n ss -Htn state established "( sport = :30003 )" | awk "{print \$4}" | grep -vc "172\.18\." || true; }
i=0
while [ $i -lt 2880 ]; do
  n=$(count)
  [ $((i % 20)) -eq 0 ] && echo "$(date -u +%T) players: $n"
  if [ "$n" -eq 0 ]; then
    sleep 20
    [ "$(count)" -eq 0 ] && exec $D
  fi
  sleep 30; i=$((i+1))
done
echo "gave up: the server was never empty in 24 h"
