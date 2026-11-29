'use strict';
// FEAR Online admin panel. Everything user-supplied goes into the page as
// text (textContent), never as HTML.

const $ = (id) => document.getElementById(id);
const el = (tag, cls, text) => {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text !== undefined && text !== null) e.textContent = String(text);
  return e;
};

let pollTimer = null;
let slowTimer = null;
let lastStatus = null;

async function api(path, body) {
  const opt = { credentials: 'same-origin', headers: { 'X-Panel': '1' } };
  if (body !== undefined) {
    opt.method = 'POST';
    opt.headers['Content-Type'] = 'application/json';
    opt.body = JSON.stringify(body);
  }
  const r = await fetch(path, opt);
  let data = {};
  try { data = await r.json(); } catch (_) { /* empty */ }
  if (r.status === 401) { showLogin(); throw new Error('Signed out.'); }
  if (!r.ok) throw new Error(data.error || ('HTTP ' + r.status));
  return data;
}

function toast(text, bad) {
  const t = $('toast');
  t.textContent = text;
  t.className = 'toast' + (bad ? ' err' : '');
  t.hidden = false;
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => { t.hidden = true; }, 3500);
}

// ---------------------------------------------------------------- formatting
const gb = (b) => (b / 1073741824).toFixed(b >= 10737418240 ? 0 : 1) + ' GB';
const mb = (b) => b >= 1073741824 ? gb(b) : Math.round(b / 1048576) + ' MB';
function dur(s) {
  s = Math.floor(s);
  const d = Math.floor(s / 86400), h = Math.floor(s % 86400 / 3600), m = Math.floor(s % 3600 / 60);
  return d ? `${d}d ${h}h` : h ? `${h}h ${m}m` : `${m}m`;
}
function setBar(id, pct) {
  const b = $(id);
  b.style.width = Math.max(0, Math.min(100, pct)) + '%';
  b.className = pct >= 90 ? 'bad' : pct >= 70 ? 'warn' : '';
}
function clock(iso) {
  const d = new Date(iso);
  if (isNaN(d)) return '';
  const today = new Date().toDateString() === d.toDateString();
  return today ? d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
    : d.toLocaleDateString([], { month: 'short', day: 'numeric' }) + ' ' + d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
}

// ---------------------------------------------------------------- login
function showLogin() {
  stopPolling();
  $('app-view').hidden = true;
  $('who').hidden = true;
  $('login-view').hidden = false;
  $('login-user').focus();
}
function showApp(user) {
  $('login-view').hidden = true;
  $('app-view').hidden = false;
  $('who').hidden = false;
  $('who-name').textContent = user;
  startPolling();
}
$('login-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const f = e.target;
  const btn = f.querySelector('button');
  btn.disabled = true;
  $('login-error').textContent = '';
  try {
    const r = await api('/api/login', { user: f.user.value, password: f.password.value });
    f.password.value = '';
    showApp(r.user);
  } catch (err) {
    $('login-error').textContent = err.message;
  } finally {
    btn.disabled = false;
  }
});
$('logout').addEventListener('click', async () => {
  try { await api('/api/logout', {}); } catch (_) { /* already out */ }
  showLogin();
});

// ---------------------------------------------------------------- polling
function startPolling() {
  stopPolling();
  refresh();
  refreshSlow();
  pollTimer = setInterval(() => { if (!document.hidden) refresh(); }, 4000);
  slowTimer = setInterval(() => { if (!document.hidden) refreshSlow(); }, 30000);
}
function stopPolling() {
  clearInterval(pollTimer);
  clearInterval(slowTimer);
}
document.addEventListener('visibilitychange', () => { if (!document.hidden && !$('app-view').hidden) refresh(); });

async function refresh() {
  try {
    const s = await api('/api/status');
    lastStatus = s;
    renderHost(s.host || {});
    renderLobby(s.lobby, s.lobbyError);
    renderServers(s.host || {}, s.lobby);
    renderJob(s.job);
    $('live-dot').className = 'dot ' + (s.lobby ? 'on' : 'off');
  } catch (err) {
    $('live-dot').className = 'dot off';
  }
}
async function refreshSlow() {
  try {
    const r = await api('/api/reports');
    renderReports(r.reports || []);
    const a = await api('/api/activity');
    renderActivity(a);
  } catch (_) { /* shown next time */ }
}

// ---------------------------------------------------------------- render
function renderHost(h) {
  if (h.cpu !== undefined && h.cpu !== null) {
    $('t-cpu').textContent = h.cpu.toFixed(0) + '%';
    setBar('b-cpu', h.cpu);
  }
  if (h.load) $('t-cpu-sub').textContent = `${h.cores} cores · load ${h.load.map((x) => x.toFixed(2)).join(' ')}`;
  if (h.memTotal) {
    const pct = 100 * h.memUsed / h.memTotal;
    $('t-mem').textContent = pct.toFixed(0) + '%';
    setBar('b-mem', pct);
    $('t-mem-sub').textContent = `${gb(h.memUsed)} of ${gb(h.memTotal)}` + (h.swapTotal ? ` · swap ${mb(h.swapUsed)}` : '');
  }
  if (h.diskTotal) {
    const pct = 100 * h.diskUsed / h.diskTotal;
    $('t-disk').textContent = pct.toFixed(0) + '%';
    setBar('b-disk', pct);
  }
  if (h.uptime) $('t-up').textContent = `${h.diskTotal ? gb(h.diskUsed) + ' of ' + gb(h.diskTotal) + ' · ' : ''}up ${dur(h.uptime)}`;
}

function renderLobby(lobby, err) {
  const banner = $('lobby-error');
  if (!lobby) {
    banner.textContent = 'Lobby: ' + (err || 'no answer');
    banner.hidden = false;
    $('t-players').textContent = '–';
    return;
  }
  banner.hidden = true;
  const players = lobby.players || [];
  const rooms = lobby.rooms || [];
  const inMatch = players.filter((p) => p.inMatch).length;
  $('t-players').textContent = players.length;
  $('t-players-sub').textContent = `${inMatch} in a match · ${rooms.length} room${rooms.length === 1 ? '' : 's'}`;
  $('p-count').textContent = players.length ? `${players.length} online` : '';

  const roomName = {};
  rooms.forEach((r) => { roomName[r.number] = r; });

  const body = $('players').querySelector('tbody');
  body.replaceChildren();
  players.forEach((p) => {
    const tr = el('tr');
    const name = el('td');
    name.append(el('strong', null, p.name));
    if (p.gm) name.append(el('span', 'tag gm', 'GM'));
    if (p.muted) name.append(el('span', 'tag muted', 'muted'));
    tr.append(name, el('td', null, p.level || ''));
    const where = el('td');
    if (p.room) {
      const r = roomName[p.room];
      where.append(document.createTextNode(`Room ${p.room}` + (r && r.map ? ` · ${r.map}` : '')));
      if (p.inMatch) where.append(el('span', 'tag match', 'in match'));
    } else {
      where.textContent = 'Lobby';
    }
    tr.append(where);
    const act = el('td', 'actions');
    act.append(
      button('Kick', 'small', () => confirmRun(`Kick ${p.name}?`, 'They are dropped from the server and can log back in.', `/kick ${p.name}`)),
      button(p.muted ? 'Unmute' : 'Mute', 'small', () => run(p.muted ? `/mute ${p.name} off` : `/mute ${p.name}`)),
      button('Ban', 'small danger', () => openBan(p.name)),
    );
    if (!p.gm) act.append(button('Make GM', 'small ghost', () => confirmRun(`Make ${p.name} a GM?`, 'GMs can kick, mute, ban and give items in game.', `/gm add ${p.name}`)));
    else act.append(button('Remove GM', 'small ghost', () => confirmRun(`Remove ${p.name} as GM?`, 'Owners from the server config cannot be removed here.', `/gm remove ${p.name}`)));
    tr.append(act);
    body.append(tr);
  });
  $('players-empty').hidden = players.length > 0;

  const list = $('rooms');
  list.replaceChildren();
  rooms.forEach((r) => {
    const li = el('li');
    const left = el('div');
    left.append(el('div', 'title', `#${r.number} ${r.title || ''}`));
    left.append(el('div', 'meta', `${r.map || '?'} · ${(r.players || []).join(', ') || 'empty'}`));
    const right = el('div', 'meta', `${(r.players || []).length}/${r.max}` + (r.locked ? ' · locked' : ''));
    if (r.inMatch) right.append(el('span', 'tag match', r.dedicated ? 'match · server' : 'match'));
    li.append(left, right);
    list.append(li);
  });
  $('r-count').textContent = rooms.length ? String(rooms.length) : '';
  $('rooms-empty').hidden = rooms.length > 0;
}

const SERVER_NAMES = {
  'fear-online-fear-service-1': 'Lobby',
  'fear-online-loki-1': 'Match server 1',
  'fear-online-loki-2-1': 'Match server 2',
  'fear-online-loki-3-1': 'Match server 3',
  'fear-online-mongo-1': 'Database',
};
const WORKER_PORT = { 'fear-online-loki-1': 27901, 'fear-online-loki-2-1': 27902, 'fear-online-loki-3-1': 27903 };

function renderServers(h, lobby) {
  const list = $('servers');
  list.replaceChildren();
  const workers = (lobby && lobby.workers) || [];
  (h.containers || []).filter((c) => SERVER_NAMES[c.name]).forEach((c) => {
    const li = el('li');
    const left = el('div');
    left.append(el('div', 'name', SERVER_NAMES[c.name]));
    const up = c.state === 'running';
    let note = up ? c.status : c.status || c.state;
    if (WORKER_PORT[c.name] && up && lobby) {
      const w = workers.find((x) => x.port === WORKER_PORT[c.name]);
      note = !w ? 'not joined to the lobby' : w.room ? `hosting room ${w.room}` : w.busy ? 'finishing a match' : 'idle, ready';
    }
    left.append(el('div', 'stat ' + (up ? 'state-up' : 'state-down'), note));
    const right = el('div', 'stat');
    right.append(el('div', null, c.cpu === null || c.cpu === undefined ? '' : `CPU ${c.cpu.toFixed(1)}%`));
    right.append(el('div', null, c.mem ? mb(c.mem) : ''));
    li.append(left, right);
    list.append(li);
  });
}

function renderJob(job) {
  const box = $('job');
  if (!job) { box.hidden = true; return; }
  box.hidden = false;
  const what = job.target === 'workers' ? 'Match server restart' : 'Full restart';
  const state = job.done ? (job.ok ? 'done' : 'stopped') : 'running';
  $('job-title').textContent = `${what} · ${state} · by ${job.user}`;
  $('job-cancel').hidden = job.done || !job.cancellable;
  const pre = $('job-lines');
  const atBottom = pre.scrollTop + pre.clientHeight >= pre.scrollHeight - 4;
  pre.textContent = (job.lines || []).join('\n');
  if (atBottom) pre.scrollTop = pre.scrollHeight;
  document.querySelectorAll('[data-restart]').forEach((b) => { b.disabled = !job.done; });
}

function renderReports(reports) {
  const list = $('reports');
  list.replaceChildren();
  reports.slice(0, 30).forEach((r) => {
    const li = el('li');
    li.append(el('time', null, clock(r.at)));
    li.append(el('strong', null, r.reporter), document.createTextNode(' reported '), el('strong', null, r.target));
    if (r.text) li.append(document.createTextNode(': ' + r.text));
    list.append(li);
  });
  $('reports-empty').hidden = reports.length > 0;
}

const AUDIT_WORDS = {
  ban: (a) => `${a.by} banned ${a.player} (${a.days === -1 ? 'permanent' : a.days + 'd'}): ${a.reason}`,
  unban: (a) => `${a.by} unbanned ${a.player}`,
  ban_expired: (a) => `${a.player}'s ban ended`,
  gm_add: (a) => `${a.by} made ${a.player} a GM`,
  gm_remove: (a) => `${a.by} removed GM ${a.player}`,
  gm_give: (a) => `gave ${a.what} ${a.amount} to ${a.to}`,
  gm_giveall: (a) => `gave ${a.count} ${a.category} to ${a.to}`,
};
function renderActivity(a) {
  const list = $('activity');
  list.replaceChildren();
  const rows = [];
  (a.panel || []).forEach((line) => {
    const [at, ip, user, ...rest] = line.split(' ');
    if (!rest.length) return;
    rows.push({ at, text: `panel · ${user} ${rest.join(' ')}`, ip });
  });
  (a.audit || []).forEach((e) => {
    const f = AUDIT_WORDS[e.event];
    if (f) rows.push({ at: e.at, text: f(e) });
  });
  rows.sort((x, y) => (x.at < y.at ? 1 : -1));
  rows.slice(0, 40).forEach((r) => {
    const li = el('li');
    li.append(el('time', null, clock(r.at)), document.createTextNode(r.text));
    if (r.ip && r.ip !== '-') li.title = r.ip;
    list.append(li);
  });
}

// ---------------------------------------------------------------- actions
function button(text, cls, fn) {
  const b = el('button', cls, text);
  b.type = 'button';
  b.addEventListener('click', fn);
  return b;
}

function consoleLine(text, cls) {
  const pre = $('console');
  pre.append(el('div', cls, text));
  while (pre.childNodes.length > 400) pre.removeChild(pre.firstChild);
  pre.scrollTop = pre.scrollHeight;
}

async function run(cmd) {
  consoleLine('> ' + cmd, 'cmd');
  try {
    const r = await api('/api/command', { text: cmd });
    (r.lines || []).forEach((l) => consoleLine(l));
    if (r.lines && r.lines.length) toast(r.lines[r.lines.length - 1]);
    setTimeout(refresh, 600);
    setTimeout(refreshSlow, 1200);
  } catch (err) {
    consoleLine(err.message, 'err');
    toast(err.message, true);
  }
}

function ask(title, text, okLabel) {
  return new Promise((resolve) => {
    const d = $('confirm-dialog');
    $('confirm-title').textContent = title;
    $('confirm-text').textContent = text || '';
    $('confirm-ok').textContent = okLabel || 'OK';
    d.returnValue = '';
    d.addEventListener('close', () => resolve(d.returnValue === 'ok'), { once: true });
    d.showModal();
  });
}
async function confirmRun(title, text, cmd) {
  if (await ask(title, text, 'Yes')) run(cmd);
}

function openBan(name) {
  const d = $('ban-dialog');
  $('ban-name').textContent = name;
  $('ban-reason').value = '';
  d.returnValue = '';
  d.addEventListener('close', () => {
    if (d.returnValue !== 'ok') return;
    const reason = $('ban-reason').value.trim().replace(/\s+/g, ' ');
    if (!reason) return toast('Give a reason.', true);
    run(`/ban ${name} ${$('ban-days').value} ${reason}`);
  }, { once: true });
  d.showModal();
  $('ban-reason').focus();
}

$('console-form').addEventListener('submit', (e) => {
  e.preventDefault();
  const i = $('console-input');
  const cmd = i.value.trim();
  if (!cmd) return;
  i.value = '';
  run(cmd.startsWith('/') ? cmd : '/' + cmd);
});
document.querySelectorAll('[data-cmd]').forEach((b) => b.addEventListener('click', () => run(b.dataset.cmd)));

$('notice-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const i = $('notice-input');
  const text = i.value.trim();
  if (!text) return;
  if (!(await ask('Send this notice to everyone online?', text, 'Send'))) return;
  try {
    const r = await api('/api/notice', { text });
    i.value = '';
    (r.lines || []).forEach((l) => consoleLine(l));
    toast(r.lines ? r.lines[0] : 'Sent.');
  } catch (err) {
    toast(err.message, true);
  }
});

document.querySelectorAll('[data-restart]').forEach((b) => b.addEventListener('click', async () => {
  const target = b.dataset.restart;
  const warn = $('warn').checked;
  const n = lastStatus && lastStatus.lobby ? lastStatus.lobby.players.length : '?';
  const title = target === 'workers' ? 'Restart the match servers?' : 'Restart everything (lobby + match servers)?';
  const text = `${n} player(s) online. ` + (warn
    ? 'They get notices at 5, 3 and 1 minute and 10 seconds first (skipped if nobody would be interrupted). You can cancel during the countdown.'
    : (target === 'workers' ? 'Running matches end right away.' : 'Everyone is disconnected right away.'));
  if (!(await ask(title, text, 'Restart'))) return;
  try {
    await api('/api/restart', { target, warn });
    toast('Restart started.');
    refresh();
  } catch (err) {
    toast(err.message, true);
  }
}));
$('job-cancel').addEventListener('click', async () => {
  try { await api('/api/restart/cancel', {}); toast('Cancelling…'); } catch (err) { toast(err.message, true); }
});

document.querySelectorAll('dialog [data-close]').forEach((b) => b.addEventListener('click', () => b.closest('dialog').close('cancel')));

// ---------------------------------------------------------------- start
(async () => {
  try {
    const r = await api('/api/me');
    if (r.user) showApp(r.user); else showLogin();
  } catch (_) {
    showLogin();
  }
})();
