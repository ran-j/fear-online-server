# Keep the match workers' proxy logs. Each worker's /work is a tmpfs that is
# emptied whenever the worker restarts (after every match), so
# Game/znetwork_proxy.log, the only record of what the engine side did in a
# match, was lost. The entrypoint now points that file at a dated file under
# /logs (host: /opt/fear-online/worker-logs), and drops files older than 14
# days. Edits compose.override.yaml in place; the caller keeps a backup.
# usage: keep-worker-logs.py <compose.override.yaml>
import sys

path = sys.argv[1]
s = open(path, encoding='utf-8').read()

if '/logs/znetwork_proxy-' in s:
    print('already applied')
    sys.exit(0)

old_exec = '''    exec /bin/sh -ec "$$script"
'''
new_exec = '''    # Keep this run's proxy log: /work is emptied on every restart.
    if [ -d /logs ] && [ -w /logs ]; then
      find /logs -name 'znetwork_proxy-*.log' -mtime +14 -delete 2>/dev/null || true
      log="/logs/znetwork_proxy-$${LOKI_PORT:-27901}-$$(date -u +%Y%m%dT%H%M%SZ).log"
      mkdir -p /work/Game && : > "$$log" && ln -sf "$$log" /work/Game/znetwork_proxy.log
    fi
    exec /bin/sh -ec "$$script"
'''
assert s.count(old_exec) == 1, s.count(old_exec)
s = s.replace(old_exec, new_exec)

old_vol = '''      - "/opt/fear-online/map-test-release/game:/game:ro"
'''
new_vol = old_vol + '''      - "/opt/fear-online/worker-logs:/logs"
'''
assert s.count(old_vol) == 3, s.count(old_vol)
s = s.replace(old_vol, new_vol)
open(path, 'w', encoding='utf-8').write(s)
print('edited')
