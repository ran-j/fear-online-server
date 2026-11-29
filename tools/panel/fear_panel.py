#!/usr/bin/env python3
"""FEAR Online admin panel: a small HTTPS site on the server PC.

Shows players online, rooms, match servers, host CPU / RAM and per-container
use; runs GM commands (kick, mute, ban, give, notice, gm add ...) through the
lobby's loopback-only /admin/* endpoints; restarts the match servers or the
lobby with optional warnings to players.

Python 3 standard library only. Runs as root under systemd (it needs docker
and nsenter). Accounts live in PASSWD_FILE as "name:scrypt$n$r$p$salt$hash".

usage:
  fear_panel.py serve
  fear_panel.py passwd <name>            set a password (asks for it)
  fear_panel.py passwd <name> --random   set a random one, written to stdout
  fear_panel.py deluser <name>
"""
import getpass
import hashlib
import hmac
import http.server
import json
import os
import re
import secrets
import socketserver
import ssl
import subprocess
import sys
import threading
import time
import urllib.parse

HERE = os.path.dirname(os.path.abspath(__file__))
STATIC = os.path.join(HERE, 'static')
CONF = os.environ.get('PANEL_CONF_DIR', '/etc/fear-panel')
PASSWD_FILE = os.path.join(CONF, 'passwd')
CERT = os.path.join(CONF, 'cert.pem')
KEY = os.path.join(CONF, 'key.pem')
PORT = int(os.environ.get('PANEL_PORT', '8443'))
LOG_FILE = os.environ.get('PANEL_LOG', '/var/log/fear-panel.log')
COMPOSE_DIR = os.environ.get('COMPOSE_DIR', '/opt/fear-online')
AUDIT_FILE = os.path.join(COMPOSE_DIR, 'state', 'audit.jsonl')
LOBBY = 'fear-online-fear-service-1'
WORKER_SERVICES = ['loki', 'loki-2', 'loki-3']
SESSION_HOURS = 12
MAX_CONNECTIONS = 48

# --------------------------------------------------------------------------- accounts

def hash_password(pw):
    salt = secrets.token_bytes(16)
    n, r, p = 2 ** 15, 8, 1
    h = hashlib.scrypt(pw.encode(), salt=salt, n=n, r=r, p=p, maxmem=64 << 20)
    return 'scrypt$%d$%d$%d$%s$%s' % (n, r, p, salt.hex(), h.hex())


def check_password(stored, pw):
    try:
        kind, n, r, p, salt, want = stored.split('$')
        if kind != 'scrypt':
            return False
        got = hashlib.scrypt(pw.encode(), salt=bytes.fromhex(salt), n=int(n), r=int(r), p=int(p), maxmem=64 << 20)
        return hmac.compare_digest(got, bytes.fromhex(want))
    except (ValueError, TypeError):
        return False


def read_accounts():
    out = {}
    try:
        with open(PASSWD_FILE) as f:
            for line in f:
                line = line.strip()
                if ':' in line and not line.startswith('#'):
                    name, h = line.split(':', 1)
                    out[name] = h
    except FileNotFoundError:
        pass
    return out


def write_accounts(accounts):
    os.makedirs(CONF, mode=0o700, exist_ok=True)
    tmp = PASSWD_FILE + '.tmp'
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, 'w') as f:
        for name in sorted(accounts):
            f.write('%s:%s\n' % (name, accounts[name]))
    os.replace(tmp, PASSWD_FILE)


NAME_RE = re.compile(r'^[A-Za-z0-9_.-]{1,24}$')

# --------------------------------------------------------------------------- logging

_log_lock = threading.Lock()


def log(ip, user, action):
    line = '%s %s %s %s\n' % (time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime()), ip, user or '-', action.replace('\n', ' ')[:500])
    with _log_lock:
        try:
            with open(LOG_FILE, 'a') as f:
                f.write(line)
        except OSError:
            pass


def tail(path, n):
    try:
        with open(path, 'rb') as f:
            f.seek(0, 2)
            size = f.tell()
            f.seek(max(0, size - 64 * 1024))
            data = f.read().decode('utf-8', 'replace')
    except OSError:
        return []
    return data.splitlines()[-n:]

# --------------------------------------------------------------------------- lobby

_lobby_pid = [None]


def run(args, data=None, timeout=15, cwd=None):
    return subprocess.run(args, input=data, capture_output=True, timeout=timeout, cwd=cwd)


def lobby_pid(refresh=False):
    if refresh or not _lobby_pid[0]:
        r = run(['docker', 'inspect', '-f', '{{.State.Pid}}', LOBBY], timeout=10)
        pid = r.stdout.decode().strip()
        _lobby_pid[0] = pid if r.returncode == 0 and pid.isdigit() and pid != '0' else None
    return _lobby_pid[0]


PENDING = ('The lobby update for the panel is not installed yet: it goes in by itself the next time '
           'the server is empty. Until then the player list and the console do not work; notices and '
           'restarts do.')


def lobby(method, path, body=None, timeout=10):
    """Calls the lobby's loopback-only admin endpoint from inside its network namespace."""
    for attempt in (0, 1):
        pid = lobby_pid(refresh=attempt == 1)
        if not pid:
            continue
        args = ['nsenter', '-t', pid, '-n', 'curl', '-s', '-m', str(timeout), '-w', '\n%{http_code}']
        if method == 'POST':
            args += ['-X', 'POST', '--data-binary', '@-']
        args.append('http://127.0.0.1:8080' + path)
        try:
            r = run(args, data=(body or '').encode() if method == 'POST' else None, timeout=timeout + 5)
        except subprocess.TimeoutExpired:
            return None, 'lobby did not answer'
        if r.returncode != 0:
            continue
        text, _, code = r.stdout.decode('utf-8', 'replace').rpartition('\n')
        if code == '404' and path.startswith('/admin/') and path != '/admin/notice':
            return None, PENDING
        if code != '200':
            return None, 'lobby answered %s: %s' % (code, text.strip()[:200])
        return text, None
    return None, 'lobby is not running'


def lobby_json(path):
    text, err = lobby('GET', path)
    if err:
        return None, err
    try:
        return json.loads(text), None
    except ValueError:
        return None, 'lobby sent bad JSON (an older lobby without this endpoint?)'

# --------------------------------------------------------------------------- host stats


class Stats:
    """Samples host and container CPU every 2 s while someone is looking."""

    def __init__(self):
        self.lock = threading.Lock()
        self.last_view = 0
        self.prev_cpu = None
        self.prev_ct = {}
        self.containers = {}  # name -> {id, status}
        self.containers_at = 0
        self.cores = os.cpu_count() or 1
        self.snapshot = {}
        threading.Thread(target=self.loop, daemon=True).start()

    def viewed(self):
        self.last_view = time.time()

    def loop(self):
        while True:
            if time.time() - self.last_view < 90:
                try:
                    self.sample()
                except Exception as e:  # keep sampling whatever one read did
                    with self.lock:
                        self.snapshot['error'] = str(e)
            time.sleep(2)

    @staticmethod
    def cpu_times():
        with open('/proc/stat') as f:
            v = [int(x) for x in f.readline().split()[1:]]
        idle = v[3] + v[4]
        return sum(v[:8]), idle

    def refresh_containers(self):
        r = run(['docker', 'ps', '-a', '--no-trunc', '--filter', 'label=com.docker.compose.project=fear-online',
                 '--format', '{{.ID}}\t{{.Names}}\t{{.Status}}\t{{.State}}'], timeout=10)
        out = {}
        for line in r.stdout.decode().splitlines():
            parts = line.split('\t')
            if len(parts) == 4:
                out[parts[1]] = {'id': parts[0], 'status': parts[2], 'state': parts[3]}
        self.containers = out
        self.containers_at = time.time()

    def sample(self):
        now = time.time()
        total, idle = self.cpu_times()
        cpu = None
        if self.prev_cpu:
            dt, di = total - self.prev_cpu[0], idle - self.prev_cpu[1]
            cpu = round(100.0 * (dt - di) / dt, 1) if dt > 0 else 0.0
        self.prev_cpu = (total, idle)

        mem = {}
        with open('/proc/meminfo') as f:
            for line in f:
                k, v = line.split(':', 1)
                mem[k] = int(v.split()[0]) * 1024
        with open('/proc/loadavg') as f:
            load = [float(x) for x in f.read().split()[:3]]
        with open('/proc/uptime') as f:
            uptime = float(f.read().split()[0])
        st = os.statvfs('/')
        disk_total = st.f_blocks * st.f_frsize
        disk_free = st.f_bavail * st.f_frsize

        if now - self.containers_at > 15:
            self.refresh_containers()
        cts = []
        for name, c in sorted(self.containers.items()):
            entry = {'name': name, 'status': c['status'], 'state': c['state'], 'cpu': None, 'mem': None}
            base = '/sys/fs/cgroup/system.slice/docker-%s.scope' % c['id']
            try:
                with open(base + '/cpu.stat') as f:
                    usage = int(f.readline().split()[1])  # usage_usec
                with open(base + '/memory.current') as f:
                    current = int(f.read())
                inactive = 0
                with open(base + '/memory.stat') as f:
                    for line in f:
                        if line.startswith('inactive_file '):
                            inactive = int(line.split()[1])
                            break
                entry['mem'] = max(0, current - inactive)
                prev = self.prev_ct.get(c['id'])
                if prev:
                    entry['cpu'] = round(100.0 * (usage - prev[0]) / ((now - prev[1]) * 1e6) / self.cores, 1)
                self.prev_ct[c['id']] = (usage, now)
            except (OSError, ValueError, IndexError):
                pass
            cts.append(entry)

        snap = {
            'cpu': cpu, 'cores': self.cores, 'load': load, 'uptime': uptime,
            'memTotal': mem.get('MemTotal', 0), 'memUsed': mem.get('MemTotal', 0) - mem.get('MemAvailable', 0),
            'swapTotal': mem.get('SwapTotal', 0), 'swapUsed': mem.get('SwapTotal', 0) - mem.get('SwapFree', 0),
            'diskTotal': disk_total, 'diskUsed': disk_total - disk_free,
            'containers': cts, 'at': now,
        }
        with self.lock:
            self.snapshot = snap

    def get(self):
        self.viewed()
        with self.lock:
            return dict(self.snapshot)


STATS = None

# --------------------------------------------------------------------------- restart jobs


class Job:
    """One restart at a time: optional warnings, the restart, then a check that the workers rejoined."""
    WARN_AT = [300, 180, 60, 10]

    def __init__(self):
        self.lock = threading.Lock()
        self.state = None  # dict: target, user, started, lines, done, ok
        self.cancel = threading.Event()

    def get(self):
        with self.lock:
            return None if self.state is None else json.loads(json.dumps(self.state))

    def say(self, line):
        with self.lock:
            self.state['lines'].append('%s  %s' % (time.strftime('%H:%M:%S', time.gmtime()), line))

    def start(self, target, warn, user, ip):
        with self.lock:
            if self.state and not self.state['done']:
                return 'A restart is already running.'
            self.cancel.clear()
            self.state = {'target': target, 'user': user, 'started': time.time(), 'lines': [], 'done': False, 'ok': None,
                          'cancellable': warn}
        log(ip, user, 'restart %s warn=%s' % (target, warn))
        threading.Thread(target=self.work, args=(target, warn), daemon=True).start()
        return None

    def finish(self, ok):
        with self.lock:
            self.state['done'], self.state['ok'] = True, ok

    def affected(self, target):
        """Players a restart would interrupt: everyone for the lobby, those in a match for the match servers."""
        status, _ = lobby_json('/admin/status')
        if not status:
            return None
        return sum(1 for p in status['players'] if target == 'lobby' or p.get('inMatch'))

    def warn(self, target):
        what = 'Match server restart' if target == 'workers' else 'Server restart'
        n = self.affected(target)
        if n == 0:
            self.say('Nobody would be interrupted, skipping the warnings.')
            return True
        self.say('%s player(s) would be interrupted, warning everyone online.' % (n if n is not None else '?'))
        end = time.time() + self.WARN_AT[0]
        for left in self.WARN_AT:
            wait = end - left - time.time()
            if wait > 0 and self.cancel.wait(wait):
                return False
            text = '%s in %s. You can log back in right after.' % (
                what, '%d minute%s' % (left // 60, 's' if left >= 120 else '') if left >= 60 else '%d seconds' % left)
            lobby('POST', '/admin/notice', text)
            self.say('Notice sent: ' + text)
        return not self.cancel.wait(10)

    def no_cancel(self):
        with self.lock:
            self.state['cancellable'] = False

    def compose(self, *args):
        r = run(['docker', 'compose', '--profile', 'dedicated'] + list(args), timeout=300, cwd=COMPOSE_DIR)
        out = (r.stdout + r.stderr).decode('utf-8', 'replace').strip()
        for line in out.splitlines()[-8:]:
            self.say(line)
        return r.returncode == 0

    def workers_joined(self, since):
        deadline = time.time() + 90
        joined = 0
        while time.time() < deadline:
            r = run(['docker', 'logs', '--since', since, LOBBY], timeout=20)
            joined = len(re.findall(r'dedi: server \d+ joined', (r.stdout + r.stderr).decode('utf-8', 'replace')))
            if joined >= len(WORKER_SERVICES):
                break
            time.sleep(3)
        return joined

    def work(self, target, warn):
        ok = False
        try:
            if warn and not self.warn(target):
                self.say('Cancelled.')
                lobby('POST', '/admin/notice', 'The restart was cancelled.')
                return
            self.no_cancel()
            if target == 'lobby':
                self.say('Restarting the lobby (everyone is disconnected)...')
                if not self.compose('restart', 'fear-service'):
                    self.say('The lobby restart FAILED.')
                    return
                deadline = time.time() + 180
                while time.time() < deadline:
                    r = run(['docker', 'inspect', '-f', '{{.State.Health.Status}}', LOBBY], timeout=10)
                    if r.stdout.decode().strip() == 'healthy':
                        break
                    time.sleep(2)
                else:
                    self.say('The lobby is NOT healthy after 3 minutes. Check it over SSH.')
                    return
                _lobby_pid[0] = None
                self.say('Lobby is up.')
            since = time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime())
            self.say('Restarting the match servers...')
            if not self.compose('restart', *WORKER_SERVICES):
                self.say('The match server restart FAILED.')
                return
            joined = self.workers_joined(since)
            self.say('%d of %d match servers joined the lobby.' % (joined, len(WORKER_SERVICES)))
            ok = joined >= len(WORKER_SERVICES)
            self.say('Done.' if ok else 'Not every match server came back. Check them over SSH.')
        except Exception as e:
            self.say('Error: %s' % e)
        finally:
            self.finish(ok)


JOB = Job()

# --------------------------------------------------------------------------- web

SESSIONS = {}  # token -> (user, expires)
SESSIONS_LOCK = threading.Lock()
FAILS = {}  # ip -> [times]
FAILS_LOCK = threading.Lock()
LOCK_WINDOW, LOCK_AFTER = 900, 5

STATIC_TYPES = {'.html': 'text/html; charset=utf-8', '.js': 'text/javascript; charset=utf-8',
                '.css': 'text/css; charset=utf-8', '.svg': 'image/svg+xml'}
CSP = "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"


def locked_out(ip):
    now = time.time()
    with FAILS_LOCK:
        recent = [t for t in FAILS.get(ip, []) if now - t < LOCK_WINDOW]
        FAILS[ip] = recent
        return len(recent) >= LOCK_AFTER


def failed(ip):
    with FAILS_LOCK:
        FAILS.setdefault(ip, []).append(time.time())


class Handler(http.server.BaseHTTPRequestHandler):
    server_version = 'fear-panel'
    sys_version = ''
    timeout = 20
    protocol_version = 'HTTP/1.1'

    def log_message(self, fmt, *args):
        pass

    # ---- helpers
    def ip(self):
        return self.client_address[0]

    def send(self, code, body=b'', ctype='application/json', headers=None):
        if isinstance(body, (dict, list)):
            body = json.dumps(body).encode()
        elif isinstance(body, str):
            body = body.encode()
        self.send_response(code)
        self.send_header('Content-Type', ctype)
        self.send_header('Content-Length', str(len(body)))
        self.send_header('Cache-Control', 'no-store')
        self.send_header('X-Content-Type-Options', 'nosniff')
        self.send_header('Referrer-Policy', 'no-referrer')
        self.send_header('Strict-Transport-Security', 'max-age=31536000')
        self.send_header('Content-Security-Policy', CSP)
        for k, v in (headers or {}).items():
            self.send_header(k, v)
        self.end_headers()
        self.wfile.write(body)

    def user(self):
        cookie = self.headers.get('Cookie', '')
        for part in cookie.split(';'):
            k, _, v = part.strip().partition('=')
            if k == 'fp_session' and v:
                with SESSIONS_LOCK:
                    s = SESSIONS.get(v)
                    if s and s[1] > time.time() and s[0] in read_accounts():
                        return s[0], v
                    SESSIONS.pop(v, None)
        return None, None

    def body_json(self):
        n = int(self.headers.get('Content-Length') or 0)
        if n > 8192:
            raise ValueError('too large')
        data = self.rfile.read(n) if n else b'{}'
        out = json.loads(data or b'{}')
        if not isinstance(out, dict):
            raise ValueError('not an object')
        return out

    def same_origin(self):
        # Every write needs the panel's own header (a form on another site cannot
        # send it) and, when the browser says, our own origin.
        if self.headers.get('X-Panel') != '1':
            return False
        origin = self.headers.get('Origin')
        if origin:
            host = self.headers.get('Host', '')
            if urllib.parse.urlparse(origin).netloc != host:
                return False
        return True

    # ---- routing
    def do_GET(self):
        path = urllib.parse.urlparse(self.path).path
        if path == '/':
            path = '/index.html'
        if not path.startswith('/api/'):
            return self.static(path)
        user, _ = self.user()
        if path == '/api/me':
            return self.send(200, {'user': user})
        if not user:
            return self.send(401, {'error': 'log in'})
        if path == '/api/status':
            status, err = lobby_json('/admin/status')
            return self.send(200, {'host': STATS.get(), 'lobby': status, 'lobbyError': err, 'job': JOB.get(), 'user': user})
        if path == '/api/reports':
            reports, err = lobby_json('/admin/reports')
            return self.send(200, {'reports': reports or [], 'error': err})
        if path == '/api/activity':
            audit = []
            for line in tail(AUDIT_FILE, 40):
                try:
                    audit.append(json.loads(line))
                except ValueError:
                    pass
            audit.reverse()
            return self.send(200, {'audit': audit, 'panel': list(reversed(tail(LOG_FILE, 40)))})
        return self.send(404, {'error': 'not found'})

    def do_POST(self):
        path = urllib.parse.urlparse(self.path).path
        ip = self.ip()
        if not self.same_origin():
            return self.send(403, {'error': 'bad origin'})
        try:
            data = self.body_json()
        except ValueError:
            return self.send(400, {'error': 'bad request'})
        if path == '/api/login':
            return self.login(ip, data)
        user, token = self.user()
        if not user:
            return self.send(401, {'error': 'log in'})
        if path == '/api/logout':
            with SESSIONS_LOCK:
                SESSIONS.pop(token, None)
            log(ip, user, 'logout')
            return self.send(200, {'ok': True}, headers={'Set-Cookie': 'fp_session=; Path=/; Max-Age=0; Secure; HttpOnly; SameSite=Strict'})
        if path == '/api/command':
            text = str(data.get('text', '')).strip()
            if not text or len(text) > 500:
                return self.send(400, {'error': 'Type a command.'})
            log(ip, user, 'command ' + text)
            out, err = lobby('POST', '/admin/command?by=' + urllib.parse.quote('panel:' + user), text)
            if err:
                return self.send(502, {'error': err})
            try:
                return self.send(200, json.loads(out))
            except ValueError:
                return self.send(502, {'error': 'lobby sent bad JSON'})
        if path == '/api/notice':
            text = str(data.get('text', '')).strip()
            if not text or len(text) > 300:
                return self.send(400, {'error': 'Type a notice.'})
            log(ip, user, 'notice ' + text)
            out, err = lobby('POST', '/admin/notice', text)
            if err:
                return self.send(502, {'error': err})
            try:
                sent = json.loads(out).get('sent')
            except (ValueError, AttributeError):
                sent = '?'
            return self.send(200, {'lines': ['Notice sent to %s players.' % sent]})
        if path == '/api/restart':
            target = data.get('target')
            if target not in ('workers', 'lobby'):
                return self.send(400, {'error': 'bad target'})
            err = JOB.start(target, bool(data.get('warn')), user, ip)
            if err:
                return self.send(409, {'error': err})
            return self.send(200, {'ok': True})
        if path == '/api/restart/cancel':
            job = JOB.get()
            if not job or job['done'] or not job.get('cancellable'):
                return self.send(409, {'error': 'Too late to cancel: the restart is under way.'})
            JOB.cancel.set()
            log(ip, user, 'restart cancel')
            return self.send(200, {'ok': True})
        return self.send(404, {'error': 'not found'})

    def login(self, ip, data):
        if locked_out(ip):
            log(ip, None, 'login refused (locked out)')
            return self.send(429, {'error': 'Too many wrong passwords. Try again in 15 minutes.'})
        name, pw = str(data.get('user', '')).strip(), str(data.get('password', ''))
        accounts = read_accounts()
        stored = accounts.get(name)
        # Hash even for an unknown name, so timing does not show which names exist.
        ok = check_password(stored or hash_password('x'), pw) and stored is not None
        if not ok:
            failed(ip)
            log(ip, name[:24], 'login FAILED')
            time.sleep(1)
            return self.send(403, {'error': 'Wrong name or password.'})
        token = secrets.token_urlsafe(32)
        with SESSIONS_LOCK:
            now = time.time()
            for k in [k for k, v in SESSIONS.items() if v[1] < now]:
                del SESSIONS[k]
            SESSIONS[token] = (name, now + SESSION_HOURS * 3600)
        log(ip, name, 'login')
        cookie = 'fp_session=%s; Path=/; Max-Age=%d; Secure; HttpOnly; SameSite=Strict' % (token, SESSION_HOURS * 3600)
        return self.send(200, {'user': name}, headers={'Set-Cookie': cookie})

    def static(self, path):
        name = os.path.basename(path)
        ext = os.path.splitext(name)[1]
        full = os.path.join(STATIC, name)
        if path != '/' + name or ext not in STATIC_TYPES or not os.path.isfile(full):
            return self.send(404, 'not found', 'text/plain')
        with open(full, 'rb') as f:
            return self.send(200, f.read(), STATIC_TYPES[ext])


class Server(socketserver.ThreadingMixIn, http.server.HTTPServer):
    daemon_threads = True
    allow_reuse_address = True
    request_queue_size = 32

    def __init__(self, *a, **kw):
        super().__init__(*a, **kw)
        self.slots = threading.BoundedSemaphore(MAX_CONNECTIONS)

    def process_request(self, request, client_address):
        if not self.slots.acquire(blocking=False):
            self.shutdown_request(request)
            return
        super().process_request(request, client_address)

    def handle_error(self, request, client_address):
        # A browser that has not accepted the self-signed certificate yet, or a
        # dropped connection: normal, not worth a traceback in the journal.
        err = sys.exc_info()[1]
        if isinstance(err, (ssl.SSLError, ConnectionError, TimeoutError)):
            return
        super().handle_error(request, client_address)

    def process_request_thread(self, request, client_address):
        try:
            super().process_request_thread(request, client_address)
        finally:
            self.slots.release()


def serve():
    global STATS
    if not read_accounts():
        sys.exit('no accounts in %s: run "fear_panel.py passwd <name>" first' % PASSWD_FILE)
    STATS = Stats()
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    ctx.minimum_version = ssl.TLSVersion.TLSv1_2
    ctx.load_cert_chain(CERT, KEY)
    httpd = Server(('0.0.0.0', PORT), Handler)
    # The TLS handshake happens in the request's own thread, so one slow
    # client cannot hold up accept().
    httpd.socket = ctx.wrap_socket(httpd.socket, server_side=True, do_handshake_on_connect=False)
    log('-', None, 'panel started on port %d' % PORT)
    httpd.serve_forever()


def main():
    if len(sys.argv) >= 2 and sys.argv[1] == 'serve':
        return serve()
    if len(sys.argv) >= 3 and sys.argv[1] in ('passwd', 'deluser'):
        name = sys.argv[2]
        if not NAME_RE.match(name):
            sys.exit('names are 1-24 letters, digits, _ . -')
        accounts = read_accounts()
        if sys.argv[1] == 'deluser':
            if accounts.pop(name, None) is None:
                sys.exit('no account %s' % name)
            write_accounts(accounts)
            print('removed %s' % name)
            return
        if '--random' in sys.argv:
            pw = secrets.token_urlsafe(15)
            print(pw)
        else:
            pw = getpass.getpass('New password for %s: ' % name)
            if len(pw) < 10:
                sys.exit('use at least 10 characters')
            if getpass.getpass('Again: ') != pw:
                sys.exit('the two did not match')
        accounts[name] = hash_password(pw)
        write_accounts(accounts)
        if '--random' not in sys.argv:
            print('password set for %s' % name)
        return
    sys.exit(__doc__)


if __name__ == '__main__':
    main()
