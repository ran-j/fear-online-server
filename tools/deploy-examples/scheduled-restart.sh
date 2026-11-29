#!/bin/sh
# Owner, 2026-11-28: restart at the announced reboot (16:40 UTC) with notices at 30, 10 and 1 minute.
# If the server is empty at a check, the update goes in right away instead.
cd /opt/fear-online
D=/root/fear-panel-20261128/deploy.sh
N=/root/fear-kothmenu-20261126/notice.sh
AT=$(date -u -d "today 16:40" +%s)
count() { P=$(docker inspect -f "{{.State.Pid}}" fear-online-fear-service-1); nsenter -t "$P" -n ss -Htn state established "( sport = :30003 )" | awk "{print \$4}" | grep -vc "172\.18\." || true; }
until_left() {  # sleep until $1 seconds before AT, deploying early if everyone leaves
  while [ $(( AT - $(date -u +%s) )) -gt "$1" ]; do
    if [ "$(count)" -eq 0 ]; then echo "$(date -u +%T) empty: deploying now"; exec $D; fi
    s=$(( AT - $(date -u +%s) - $1 )); [ $s -gt 30 ] && s=30; sleep $s
  done
}
echo "$(date -u +%T) restart at $(date -u -d @$AT +%T), players: $(count)"
until_left 1800; $N "Server restart in 30 minutes for an update. You can log back in right after."; echo "$(date -u +%T) 30 min notice, players: $(count)"
until_left 600;  $N "Server restart in 10 minutes."; echo "$(date -u +%T) 10 min notice, players: $(count)"
until_left 60;   $N "Server restart in 1 minute. Finish up!"; echo "$(date -u +%T) 1 min notice, players: $(count)"
until_left 0
echo "$(date -u +%T) restarting, players: $(count)"
FORCE=1 exec $D
