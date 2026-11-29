#!/bin/sh
# Installs or updates the admin panel on the VPS. Run from the folder that
# holds fear_panel.py, static/ and fear-panel.service.
#   first install: makes a self-signed certificate for the server IP and an
#   "admin" account with a random password in /root/fear-panel-admin-password
#   (read it once, then change it: python3 /opt/fear-panel/fear_panel.py passwd admin).
set -eu
IP=${PANEL_IP:-203.0.113.10}
SRC=$(cd "$(dirname "$0")" && pwd)

install -d -m 755 /opt/fear-panel /opt/fear-panel/static
install -d -m 700 /etc/fear-panel
for f in fear_panel.py; do install -m 644 "$SRC/$f" "/opt/fear-panel/$f.new" && mv "/opt/fear-panel/$f.new" "/opt/fear-panel/$f"; done
for f in index.html app.js style.css; do install -m 644 "$SRC/static/$f" "/opt/fear-panel/static/$f.new" && mv "/opt/fear-panel/static/$f.new" "/opt/fear-panel/static/$f"; done
install -m 644 "$SRC/fear-panel.service" /etc/systemd/system/fear-panel.service
mkdir -p /root/.docker

if [ ! -s /etc/fear-panel/cert.pem ]; then
	openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 3650 \
		-subj "/CN=$IP" -addext "subjectAltName=IP:$IP" \
		-keyout /etc/fear-panel/key.pem -out /etc/fear-panel/cert.pem 2>/dev/null
	chmod 600 /etc/fear-panel/key.pem
	echo "made a self-signed certificate for $IP"
fi
if [ ! -s /etc/fear-panel/passwd ]; then
	umask 077
	python3 -I /opt/fear-panel/fear_panel.py passwd admin --random > /root/fear-panel-admin-password
	echo "made account admin; its password is in /root/fear-panel-admin-password"
fi
touch /var/log/fear-panel.log && chmod 600 /var/log/fear-panel.log

systemctl daemon-reload
systemctl enable fear-panel >/dev/null 2>&1
systemctl restart fear-panel
sleep 2
systemctl is-active fear-panel
echo "certificate SHA-256: $(openssl x509 -in /etc/fear-panel/cert.pem -noout -fingerprint -sha256 | cut -d= -f2)"
echo "panel: https://$IP:${PANEL_PORT:-8443}/"
