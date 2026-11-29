#!/bin/sh
# Announces a restart to everybody online (5 minutes, 3 minutes, 1 minute,
# 10 seconds), then runs the staged deploy. Run as root on the VPS.
set -u
N=/root/fear-kothmenu-20261126/notice.sh
say() { sh "$N" "$1" || echo "notice failed: $1"; }
say "Server restart in 5 minutes for an update. Please finish your match. After it, close the game and start it again from Steam to get the update."
sleep 120
say "Server restart in 3 minutes for an update."
sleep 120
say "Server restart in 1 minute. Close the game and start it again from Steam afterwards."
sleep 50
say "Server restart in 10 seconds."
sleep 10
FORCE=1 sh /root/fear-sounds-20261126/deploy.sh 2>&1 | tail -45
