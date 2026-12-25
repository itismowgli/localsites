/* LocalSites desktop UI. Plain JS, no framework, no build step.
   Everything is inside this function: nothing leaks into window (Wails owns window.go / window.runtime). */
(() => {
'use strict';

/* ------------------------------------------------------------------ bridge */
const bridge = {
  async call(method, params = {}) {
    if (window.go?.main?.App) {
      try { return JSON.parse(await window.go.main.App.Call(method, JSON.stringify(params)) || 'null'); }
      catch (e) { const m = String(e?.message || e); const fields = parseFieldErrors(m); throw Object.assign(new Error(m), fields ? { fields } : {}); }
    }
    if (!location.protocol.startsWith('http')) throw new Error('The app could not reach its background service. Please restart LocalSites.');
    const r = await fetch('/__call/' + method, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(params) });
    const j = await r.json();
    if (!r.ok) throw Object.assign(new Error(j.error || r.statusText), { fields: j.fields });
    return j;
  },
  copy(text) { return window.go?.main?.App ? window.go.main.App.CopyText(text) : navigator.clipboard.writeText(text); },
};
const inApp = !!window.go?.main?.App;
// Desktop errors arrive as text ("field: message; field: message"); turn them back into field errors.
function parseFieldErrors(msg) {
  const parts = msg.split('; ').map(p => p.match(/^([a-z_]+(?:\.[a-z0-9_.]+)?): (.+)$/));
  return parts.length && parts.every(Boolean) && parts.every(p => /^(sites_root|roots(\.\d+)?|front_door|[a-z]+_port|default_php|php_ini\..+|start_at_login)$/.test(p[1])) ? parts.map(p => ({ field: p[1], message: p[2] })) : null;
}

/* --------------------------------------------------------------- debugging */
function reportError(where, err) {
  const msg = `[ui] ${where}: ${err?.message || err}${err?.stack ? '\n' + err.stack : ''}`;
  console.error(msg);
  try { window.runtime?.LogError?.(msg); } catch (_) { /* never throw from logging */ }
  try { window.go?.main?.App?.LogUI?.(msg); } catch (_) { /* ignore */ }
}
window.addEventListener('error', (e) => reportError('error', e.error || e.message));
window.addEventListener('unhandledrejection', (e) => reportError('promise', e.reason));

const isMac = /Mac/.test(navigator.platform) || /Mac OS/.test(navigator.userAgent);
const MOD = isMac ? '⌘' : 'Ctrl+';
const OS_NAME = isMac ? 'Mac' : 'computer';
const FILES_APP = isMac ? { id: 'finder', name: 'Finder' } : { id: 'files', name: 'Files' };

/* ------------------------------------------------------------------- icons */
const TRI = '<svg viewBox="0 0 10 10" aria-hidden="true"><path d="M1.5 3h7L5 7.5z" fill="currentColor"/></svg>';
// Lucide icons (tools/build-assets.mjs → icons.js). icon.name returns an inline SVG string.
const icon = new Proxy({}, { get: (_, name) => name === 'tri' ? TRI : (window.LS_ICONS && window.LS_ICONS[name]
  ? `<svg class="svg-i" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${window.LS_ICONS[name]}</svg>` : '') });

const brand = (name, color) => window.LS_BRANDS?.[name]
  ? `<svg class="svg-i brand" viewBox="0 0 24 24" aria-hidden="true" style="${color ? `color:${color}` : ''}"><path fill="currentColor" d="${window.LS_BRANDS[name]}"/></svg>` : '';
// Project types: label, icon and brand colour (colours only on the small type badge)
const TYPES = {
  php: { label: 'PHP', icon: () => brand('php', '#8892BF') },
  laravel: { label: 'Laravel', icon: () => brand('laravel', '#FF2D20') },
  wordpress: { label: 'WordPress', icon: () => brand('wordpress', '#3E8BB8') },
  static: { label: 'Static', icon: () => brand('html5', '#E8693C') },
  nextjs: { label: 'Next.js', icon: () => brand('nextdotjs') },
  node: { label: 'Node', icon: () => brand('nodedotjs', '#5FA04E') },
  command: { label: 'Custom', icon: () => icon.terminal },
  docker: { label: 'Docker', icon: () => brand('docker', '#2496ED') },
  other: { label: 'Not a website', icon: () => icon.folder },
};
const typeOf = (s) => TYPES[s.type] || TYPES.other;
function hostIcon(host = '') {
  const h = host.toLowerCase();
  if (h.includes('gitlab')) return brand('gitlab', '#E24329');
  if (h.includes('bitbucket')) return brand('bitbucket', '#2684FF');
  if (h.includes('github')) return brand('github');
  return brand('git', '#F05033');
}
// Empty state: icon tile, title, one sentence, actions, optional keyboard hint
// fig: a Hairline figure (vendor/hairline.js) shown instead of the icon, for the empty states it explains
function emptyState({ ic = 'inbox', fig = '', title, text = '', actions = '', hint = '' }) {
  return `<div class="empty-state">${fig ? `<div class="es-fig" data-fig="${fig}" aria-hidden="true"></div>` : `<div class="es-icon">${icon[ic] || ic}</div>`}<h3>${esc(title)}</h3>${text ? `<p>${text}</p>` : ''}
    ${actions ? `<div class="es-actions">${actions}</div>` : ''}${hint ? `<div class="es-hint">${hint}</div>` : ''}</div>`;
}

/* --------------------------------------------------- Hairline figures */
// Line figures that answer the pointer (vendor/hairline.js, MIT). Any element with data-fig is mounted when it
// appears and destroyed when it leaves the page; the module is only loaded the first time one is needed.
const figures = new Map(); // element -> figure
let hairline = null;
function mountFigures() {
  for (const [el, f] of figures) if (!el.isConnected) { f.destroy(); figures.delete(el); }
  const fresh = [...document.querySelectorAll('[data-fig]')].filter(el => !figures.has(el));
  if (!fresh.length) return;
  (hairline ||= import('./vendor/hairline.js')).then(HL => {
    for (const el of fresh) if (el.isConnected && !figures.has(el) && HL[el.dataset.fig]) figures.set(el, HL[el.dataset.fig](el, { intensity: 0.5 }));
  }).catch(() => {});
}
new MutationObserver(() => mountFigures()).observe(document.documentElement, { childList: true, subtree: true });

/* --------------------------------------------------- design system (docs/DESIGN.md) */
// Shared building blocks. Screens compose these instead of writing one-off markup, so every service looks the same.
const UI = {
  section: ({ title, note = '', right = '' }) => `<div class="c-section"><div><h2>${esc(title)}</h2>${note ? `<p class="note">${note}</p>` : ''}</div>${right ? `<div class="c-section-r">${right}</div>` : ''}</div>`,
  status: (state, label) => `<span class="c-status ${state}">${esc(label)}</span>`, // state: on | off | warn | err | busy
  tag: (text) => `<span class="c-tag">${esc(text)}</span>`,
  kv: (label, value) => `<div class="c-kv"><span>${esc(label)}</span><span>${value}</span></div>`,
  btn: (label, { ic = '', kind = '', sm = true, attrs = '', title = '' } = {}) =>
    `<button class="btn ${kind} ${sm ? 'sm' : ''}" ${attrs} ${title ? `title="${esc(title)}"` : ''}>${ic ? icon[ic] || ic : ''}${label ? esc(label) : ''}</button>`,
  iconBtn: (ic, title, attrs = '') => `<button class="icon-btn" title="${esc(title)}" ${attrs}>${icon[ic] || ic}</button>`,
  toggle: (on, attrs, label = '') => `<label class="switch" title="${esc(label)}"><input type="checkbox" ${on ? 'checked' : ''} ${attrs} aria-label="${esc(label)}"><span></span></label>`,
  code: (text, shown = text) => `<pre class="c-code">${esc(shown)}<button class="btn ghost sm" data-copy="${esc(text)}">${icon.copy}Copy</button></pre>`,
  tabs: (items, active, attr) => `<div class="c-tabs" role="tablist">${items.map(([id, label, ic]) => `<button ${attr}="${esc(id)}" class="${id === active ? 'on' : ''}" role="tab" aria-selected="${id === active}">${ic || ''}${esc(label)}</button>`).join('')}</div>`,
  card: ({ ic, title, tags = '', sub = '', status = '', body = '', foot = '', on = false, attrs = '' }) =>
    `<article class="c-card ${on ? 'on' : ''}" ${attrs}><div class="c-card-h"><span class="c-ic">${ic}</span><div style="min-width:0;flex:1"><div class="c-title">${esc(title)}${tags}</div>${sub ? `<div class="c-sub">${sub}</div>` : ''}</div>${status}</div>
      ${body ? `<div class="c-card-b">${body}</div>` : ''}${foot ? `<div class="c-card-f">${foot}</div>` : ''}</article>`,
  field: (label, control, hint = '') => `<label class="c-field"><span>${esc(label)}</span>${control}${hint ? `<span class="hint">${hint}</span>` : ''}</label>`,
};

/* ------------------------------------------------------------- persistence */
const store = {
  get(k, def) { try { const v = localStorage.getItem('ls.' + k); return v === null ? def : JSON.parse(v); } catch (_) { return def; } },
  set(k, v) { try { localStorage.setItem('ls.' + k, JSON.stringify(v)); } catch (_) { /* storage may be blocked */ } },
};

// The LocalSites logo (folder and globe), the same artwork as the app and menu bar icons
const LOGO = '<svg viewBox="0 0 24 24" aria-hidden="true"><path fill="currentColor" d="M1.5 6.75C1.5 5.75544 1.89509 4.80161 2.59835 4.09835C3.30161 3.39509 4.25544 3 5.25 3H8.379C8.97554 3.00053 9.54745 3.23792 9.969 3.66L12 5.688L8.91 8.778C8.84029 8.84832 8.75734 8.90415 8.66595 8.94225C8.57455 8.98035 8.47652 8.99998 8.3775 9H1.5V6.75ZM1.5 10.5V17.25C1.5 18.2446 1.89509 19.1984 2.59835 19.9016C3.30161 20.6049 4.25544 21 5.25 21H9.9C9.0367 19.3101 8.7824 17.3742 9.17994 15.5186C9.57747 13.663 10.6026 12.0013 12.0824 10.8133C13.5623 9.62538 15.4064 8.98393 17.304 8.99708C19.2017 9.01023 21.0367 9.67717 22.5 10.8855V9.75C22.5 8.75544 22.1049 7.80161 21.4016 7.09835C20.6984 6.39509 19.7446 6 18.75 6H13.8105L9.9705 9.84C9.76141 10.0493 9.51308 10.2154 9.23973 10.3287C8.96638 10.4419 8.67338 10.5001 8.3775 10.5H1.5ZM15.825 12.225C15.39 13.3155 15.0855 14.808 15.015 16.5H19.485C19.4145 14.808 19.11 13.3155 18.675 12.225C18.4245 11.5995 18.1455 11.142 17.8725 10.854C17.6025 10.569 17.3925 10.5 17.25 10.5C17.1075 10.5 16.8975 10.569 16.6275 10.854C16.3545 11.142 16.0755 11.5995 15.825 12.225ZM14.745 10.98C14.629 11.2041 14.5244 11.4339 14.4315 11.6685C13.9155 12.96 13.584 14.649 13.515 16.5H10.5405C10.676 15.2855 11.1387 14.1305 11.8791 13.1584C12.6196 12.1862 13.6101 11.4333 14.745 10.98ZM19.755 10.98C19.867 11.198 19.971 11.4275 20.067 11.6685C20.5845 12.9615 20.9145 14.649 20.985 16.5H23.958C23.8226 15.2857 23.3602 14.1308 22.62 13.1587C21.8798 12.1865 20.8896 11.4335 19.755 10.98ZM23.958 18H20.985C20.9145 19.851 20.5845 21.54 20.067 22.8315C19.971 23.0715 19.867 23.301 19.755 23.52C20.8896 23.0665 21.8798 22.3135 22.62 21.3413C23.3602 20.3692 23.8226 19.2143 23.958 18ZM17.25 24C17.391 24 17.6025 23.931 17.8725 23.646C18.1455 23.358 18.4245 22.9005 18.675 22.275C19.11 21.1845 19.4145 19.692 19.485 18H15.015C15.0855 19.692 15.39 21.1845 15.825 22.275C16.0755 22.9005 16.3545 23.358 16.6275 23.646C16.8975 23.931 17.1075 24 17.25 24ZM14.745 23.52C13.6099 23.0669 12.619 22.3141 11.8783 21.3419C11.1375 20.3697 10.6746 19.2147 10.539 18H13.515C13.5855 19.851 13.917 21.54 14.433 22.8315C14.53 23.0715 14.634 23.301 14.745 23.52Z"/></svg>';

/* ------------------------------------------------------------------- state */
const VIEWS = {
  overview: { title: 'Overview', icon: 'overview', key: 'o' },
  projects: { title: 'Projects', icon: 'projects', key: 'p' },
  databases: { title: 'Databases', icon: 'db', key: 'd' },
  data: { title: 'Data', icon: 'table', key: 't' },
  agent: { title: 'Agent', icon: 'agent', key: 'a' },
  services: { title: 'Services', icon: 'services', key: 's' },
  logs: { title: 'Logs', icon: 'logs', key: 'l' },
  doctor: { title: 'Doctor', icon: 'doctor', key: 'h' },
  import: { title: 'Import', icon: 'import', key: 'i' },
  settings: { title: 'Settings', icon: 'settings', key: ',' },
};
const newEdits = () => ({ upd: {}, del: new Set(), ins: [] });
const S = {
  sites: [], status: null, dbs: null, dbErr: null, activity: [], doctor: null, doctorBusy: false, checks: {}, exe: '',
  filter: '', ptab: ['all', 'running', 'attention'].includes(store.get('ptab', 'all')) ? store.get('ptab', 'all') : 'all',
  groupBy: store.get('groupBy', 'folder'), order: store.get('order', 'status'),
  pf: store.get('pf', {}), props: new Set(store.get('props', ['domain', 'branch', 'database', 'account', 'version', 'type'])),
  log: { kind: 'apache', folder: '' }, logAuto: true, logText: '',
  tabs: store.get('tabs', [{ view: 'overview', sel: null }]).map(t => ({ ...t, back: [], fwd: [] })), tab: store.get('tab', 0),
  closed: store.get('closed', {}), expanded: new Set(store.get('expanded', ['nav:projects'])), favs: new Set(store.get('favs', [])),
  sideHidden: store.get('sideHidden', false), sidePeek: false,
  theme: store.get('theme', 'system'), version: null, seenVersion: store.get('seenVersion', ''),
  settings: null, setSec: 'general', setDraft: {}, setErrors: {}, setSaving: false,
  agent: { text: '', sel: 0, result: null, busy: false },
  git: {},
  wtOpen: new Set(store.get('wtOpen', [])), wtc: {}, wtEdit: new Set(),
  data: { conns: null, conn: store.get('dataConn', ''), info: null, err: '', needPw: false, schemas: [], schema: '', tables: [], tfilter: '',
    table: '', tab: 'rows', page: 0, size: 100, order: '', desc: false, filter: { column: '', op: 'contains', value: '', idx: -1 }, filters: [],
    result: null, structure: null, sql: '', qres: null, qerr: '', allowWrite: false, busy: false,
    mode: 'view', ed: newEdits(), cols: {}, ac: null },
  imp: { source: 'mamp-pro', user: 'root', password: '', dbs: null, chosen: new Set(), reports: {}, running: false, err: '' },
};
if (!S.tabs.length || !S.tabs.every(t => VIEWS[t.view])) S.tabs = [{ view: 'overview', sel: null, back: [], fwd: [] }];
if (S.tab >= S.tabs.length) S.tab = 0;
const cur = () => S.tabs[S.tab];
const $ = (s) => document.querySelector(s);
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const site = (f) => S.sites.find(s => s.folder === f);
const uniq = (a) => [...new Set(a)];
// Worktrees live inside their project: the project is the one without worktree_of
const mainOf = (s) => (s?.worktree_of && site(s.worktree_of)) || s;
// MAMP or MAMP PRO is installed (the same detection the Import page uses)
const mampFound = () => (S.status?.import_sources || []).some(x => x.found && /^mamp/.test(x.id));
const wtsOf = (folder) => S.sites.filter(w => w.worktree_of === folder);
const topSites = () => S.sites.filter(s => !s.worktree_of);
const wtLabel = (w) => w.branch || w.name;
const wtSlug = (n) => (String(n).toLowerCase().replace(/[^a-z0-9-]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 63).replace(/-+$/, '')) || 'site';
const byAgent = (w) => !!w.created_by && !['app', 'cli'].includes(w.created_by);
const plural = (n, word) => `${n} ${word}${n === 1 ? '' : 's'}`;
function saveUI() {
  store.set('tabs', S.tabs.map(t => ({ view: t.view, sel: t.sel })));
  store.set('tab', S.tab); store.set('closed', S.closed); store.set('expanded', [...S.expanded]);
  store.set('favs', [...S.favs]); store.set('sideHidden', S.sideHidden); store.set('theme', S.theme); store.set('ptab', S.ptab); store.set('groupBy', S.groupBy);
  store.set('seenVersion', S.seenVersion); store.set('pf', S.pf); store.set('props', [...S.props]); store.set('order', S.order);
  store.set('wtOpen', [...S.wtOpen]);
}
// Open a web page: the desktop app hands it to the default browser
function openWeb(url) {
  if (!/^https?:\/\//.test(url || '')) return;
  if (window.go?.main?.App?.OpenURL) return act(() => window.go.main.App.OpenURL(url));
  window.open(url, '_blank', 'noopener');
}

/* ------------------------------------------------------------------ toasts */
// A deck: the newest toast on top, older ones tucked behind it. Hovering fans them out and pauses their
// timers; each one closes with its x or a swipe to the right.
const TOAST_MAX = 6;
// action: an optional button, { label, attrs } (attrs are data-* the click router knows, e.g. data-menu="whatsnew")
// opts.sticky: stays until dismissed (errors of long operations)
function toast(text, kind = 'ok', action = null, opts = {}) {
  const t = document.createElement('div');
  t.className = 'toast';
  t.setAttribute('role', kind === 'err' ? 'alert' : 'status');
  const act = action ? `<button class="btn sm toast-act" ${action.attrs}>${esc(action.label)}</button>` : '';
  t.innerHTML = `<span class="dot ${kind === 'err' ? 'err' : kind === 'warn' ? 'warn' : 'on'}"></span><pre>${esc(text)}</pre>${act}<button class="toast-x" title="Dismiss">${icon.x}</button>`;
  t._left = opts.sticky ? 0 : kind === 'err' ? 9000 : action ? 9000 : 4200;
  $('#toasts').append(t);
  const all = [...$('#toasts').querySelectorAll('.toast:not(.out)')];
  for (const old of all.filter(x => !x.classList.contains('op')).slice(0, Math.max(0, all.length - TOAST_MAX))) dropToast(old);
  armToast(t); layoutToasts();
  return t;
}
// Long operations (imports, exports, backups, installs, new worktrees): one toast with a spinner and the
// time so far stays until the work is done, then the result replaces it. Errors stay until dismissed.
// run() returns { text, kind?, action? } for the result toast, or nothing to just close the progress one.
// opts.action: a button on the progress toast, { label, attrs } (it stays while the work runs)
async function longOp(label, run, opts = {}) {
  const t = document.createElement('div');
  t.className = 'toast op'; t.setAttribute('role', 'status');
  t.innerHTML = `${SPIN}<pre>${esc(label)}</pre><span class="note op-time" data-elapsed="${Date.now()}">0:00</span>${opts.action ? `<button class="btn sm op-act" ${opts.action.attrs}>${esc(opts.action.label)}</button>` : ''}`;
  $('#toasts').append(t); layoutToasts();
  let res;
  try { res = await run(); } catch (e) {
    if (!unloading) { reportError(label, e); res = { text: `${label}: ${e.message || e}`, kind: 'err' }; }
  }
  dropToast(t);
  if (res?.text) toast(res.text, res.kind || 'ok', res.action || null, { sticky: res.kind === 'err' });
  return res;
}
function armToast(t) {
  if (!t._left || t.id === 'updAsk') return; // the update question waits for an answer
  clearTimeout(t._timer); t._from = Date.now();
  t._timer = setTimeout(() => dropToast(t), t._left);
}
function dropToast(t, dx = 0) {
  if (t.classList.contains('out')) return;
  clearTimeout(t._timer); t.classList.add('out');
  if (dx) t.style.setProperty('--dx', dx + 'px');
  setTimeout(() => { t.remove(); layoutToasts(); }, 180);
}
// Collapsed: each older toast sits 8px higher and a little smaller. Open: stacked with gaps, newest at the bottom.
function layoutToasts() {
  const box = $('#toasts'), list = [...box.querySelectorAll('.toast:not(.out)')].reverse(), open = box.matches(':hover') || box.contains(document.activeElement);
  let y = 0;
  list.forEach((t, i) => {
    t.style.zIndex = String(100 - i);
    if (open) { t.style.transform = `translateY(${-y}px)`; t.style.opacity = '1'; y += t.offsetHeight + 8; }
    else { t.style.transform = `translateY(${-i * 8}px) scale(${1 - i * 0.04})`; t.style.opacity = i > 2 ? '0' : '1'; }
    t.classList.toggle('behind', !open && i > 0);
  });
  box.style.height = (!list.length ? 0 : open ? Math.max(0, y - 8) : list[0].offsetHeight + Math.min(2, list.length - 1) * 8) + 'px';
}
{
  const box = $('#toasts');
  box.addEventListener('mouseenter', () => { for (const t of box.querySelectorAll('.toast')) { clearTimeout(t._timer); if (t._from) t._left = Math.max(1200, t._left - (Date.now() - t._from)); } layoutToasts(); });
  box.addEventListener('mouseleave', () => { for (const t of box.querySelectorAll('.toast:not(.out)')) armToast(t); layoutToasts(); });
  box.addEventListener('click', (e) => { const x = e.target.closest('.toast-x, .toast-act'); if (x) dropToast(x.closest('.toast')); });
  let drag = null;
  box.addEventListener('pointerdown', (e) => { const t = e.target.closest('.toast'); if (!t || e.target.closest('button, a, input')) return; drag = { t, x: e.clientX }; t.setPointerCapture(e.pointerId); t.classList.add('dragging'); });
  box.addEventListener('pointermove', (e) => { if (!drag) return; const dx = Math.max(0, e.clientX - drag.x); drag.t.style.translate = dx + 'px 0'; drag.t.style.opacity = String(Math.max(0.2, 1 - dx / 240)); });
  const end = (e) => { if (!drag) return; const { t, x } = drag, dx = e.clientX - x; drag = null; t.classList.remove('dragging');
    if (dx > 80) dropToast(t, dx); else { t.style.translate = ''; t.style.opacity = ''; } };
  box.addEventListener('pointerup', end); box.addEventListener('pointercancel', end);
}
/* ------------------------------------------------------------------ timers */
// One clock for every countdown on the page: [data-remain=ISO] counts down, [data-elapsed=ms since epoch]
// counts up, [data-bar-from][data-bar-to] is a bar that empties as the time runs out.
function fmtLeft(ms) {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return s + 's';
  const m = Math.round(s / 60);
  return m < 60 ? m + ' min' : `${Math.floor(m / 60)} h ${m % 60} min`;
}
function fmtClock(ms) {
  const s = Math.max(0, Math.floor(ms / 1000)), h = Math.floor(s / 3600), m = Math.floor(s / 60) % 60, ss = String(s % 60).padStart(2, '0');
  return h ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`;
}
function tickTimes() {
  const now = Date.now();
  const put = (el, t) => { if (el.textContent !== t) el.textContent = t; }; // unchanged text: no DOM change, so no new tick
  for (const el of document.querySelectorAll('[data-remain]')) put(el, fmtLeft(new Date(el.dataset.remain) - now));
  for (const el of document.querySelectorAll('[data-elapsed]')) put(el, fmtClock(now - Number(el.dataset.elapsed)));
  for (const el of document.querySelectorAll('[data-bar-to]')) {
    const a = new Date(el.dataset.barFrom).getTime(), b = new Date(el.dataset.barTo).getTime();
    el.style.transform = `scaleX(${b > a ? Math.max(0, Math.min(1, (b - now) / (b - a))) : 0})`;
  }
}
setInterval(() => { if (!document.hidden) tickTimes(); }, 1000);
new MutationObserver(() => { clearTimeout(tickTimes.q); tickTimes.q = setTimeout(tickTimes, 0); }).observe(document.body, { childList: true, subtree: true });

function logToast(res) {
  const lines = res?.log || [];
  if (lines.length) toast(lines.join('\n'), lines.some(l => /fail|error|could not|not ready/i.test(l)) ? 'err' : 'ok');
}
// Requests cancelled because the page is reloading or closing are not errors
let unloading = false;
addEventListener('pagehide', () => { unloading = true; });
addEventListener('beforeunload', () => { unloading = true; });
async function act(fn, label) {
  try { return await fn(); } catch (e) {
    if (unloading) return;
    reportError(label || 'action', e);
    if (S.offline && !label) return; // the banner already says the service isn't answering
    toast((label ? label + ': ' : '') + (e.message || e), 'err');
  }
}

/* ------------------------------------------------------- dialogs (in-app) */
function dialog(html) {
  return new Promise((resolve) => {
    const ov = $('#keysOverlay'), box = $('#keysDialog');
    box.innerHTML = html; ov.classList.add('open');
    const done = (v) => { ov.classList.remove('open'); ov.onmousedown = null; box.onkeydown = null; resolve(v); };
    ov.onmousedown = (e) => { if (e.target === ov) done(null); };
    box.onkeydown = (e) => { if (e.key === 'Escape') { e.preventDefault(); done(null); } };
    box.querySelectorAll('[data-dlg]').forEach(b => { b.onclick = () => done(b.dataset.dlg === 'ok' ? (box.querySelector('input')?.value.trim() ?? true) : b.dataset.dlg === 'cancel' ? null : b.dataset.dlg); });
    const inp = box.querySelector('input');
    if (inp) { inp.focus(); inp.onkeydown = (e) => { if (e.key === 'Enter') done(inp.value.trim()); }; } else box.querySelector('[data-dlg="ok"]')?.focus();
  });
}
const askText = (title, placeholder, okLabel = 'Create') => dialog(`<h3>${esc(title)}</h3>
  <input class="input" style="width:100%" placeholder="${esc(placeholder)}" spellcheck="false">
  <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn ghost" data-dlg="cancel">Cancel</button><button class="btn primary" data-dlg="ok">${esc(okLabel)}</button></div>`);
const confirmBox = (title, text, okLabel) => dialog(`<h3>${esc(title)}</h3><p class="note">${esc(text)}</p>
  <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn ghost" data-dlg="cancel">Cancel</button><button class="btn primary" data-dlg="ok">${esc(okLabel)}</button></div>`);
// Stopping a share kills its link for good, so it asks first. Returns the result, or null when cancelled.
async function stopSharing(id) {
  const live = (S.status?.shares || []).find(x => x.id === id);
  if (!await confirmBox(`Stop sharing ${live?.folder || 'this project'}?`, 'The link stops working now. Sharing again gives a new link.', 'Stop sharing')) return null;
  return act(() => bridge.call('share.stop', { id }), 'Stop sharing');
}
// Shortcut Sheet: every shortcut, grouped, with a search box (opens with ? or Cmd+/)
function shortcutGroups() {
  return [
    ['General', [['Command launcher', [MOD + 'K']], ['Keyboard shortcuts', [MOD + '/', '?']], ['Close a panel, menu or dialog', ['Esc']]]],
    ['Go to', Object.values(VIEWS).map(v => [v.title, ['G', v.key.toUpperCase()]])],
    ['Window', [['New tab', [MOD + 'T']], ['Close tab', [MOD + 'W']], ['Switch to tab 1 to 9', [MOD + '1…9']], ['Back', [MOD + '[']], ['Forward', [MOD + ']']], ['Show or hide the sidebar', [MOD + '\\']]]],
    ['Projects', [['Search projects', ['/']], ['Filter by type, folder, branch…', ['F']], ['Next / previous project', ['J', 'K']], ['Switch the selected project on or off', ['E']], ['Open it in the browser', ['O']], ['Open it in a terminal', ['T']], ['Switch branch or worktree', ['B']], ['Git menu for the selected project', ['⇧G']], ['Move between a project’s places', ['↑', '↓']], ['Open a place', ['↵']], ['Back out of a place', ['Esc', MOD + '[']]]],
    ['Data', [['Run the SQL', [MOD + '↵']], ['Accept a suggestion', ['Tab']]]],
  ];
}
function keysHTML(q = '') {
  q = q.trim().toLowerCase();
  const groups = shortcutGroups().map(([g, list]) => [g, list.filter(([l, keys]) => !q || (g + ' ' + l + ' ' + keys.join(' ')).toLowerCase().includes(q))]).filter(([, l]) => l.length);
  return groups.length ? groups.map(([g, list]) => `<div class="keys-g"><div class="keys-h">${esc(g)}</div>${list.map(([l, keys]) =>
    `<div class="keys-r"><span>${esc(l)}</span><span>${keys.map(k => k === 'then' ? '<span class="note">then</span>' : `<kbd>${esc(k)}</kbd>`).join(' ')}</span></div>`).join('')}</div>`).join('')
    : `<div class="menu-empty">No shortcut matches “${esc(q)}”.</div>`;
}
function showKeys() {
  const p = dialog(`<div class="keys-top"><h3>Keyboard shortcuts</h3><label class="qbox">${icon.search}<input class="input sm" id="keysQ" placeholder="Search shortcuts" spellcheck="false" autocomplete="off" aria-label="Search shortcuts"></label></div>
    <div class="keys-sheet" id="keysList">${keysHTML()}</div>
    <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn" data-dlg="ok">Done</button></div>`);
  const qi = $('#keysQ'); qi.onkeydown = null;
  qi.oninput = () => { $('#keysList').innerHTML = keysHTML(qi.value); };
  return p;
}

/* -------------------------------------------------------------------- data */
async function loadStatus() { S.status = await bridge.call('status'); recheckDoctor(); }
// Doctor results taken while services were still starting are stale once they are up: on Overview, check again
// (quietly) when any service's running state differs from when Doctor last ran, at most once every 10 s.
const serviceSig = () => { const s = S.status; return s ? JSON.stringify([s.front_door_running, s.apache?.running, s.mysql?.running, s.nginx?.running, (s.php || []).map(p => p.running)]) : ''; };
function recheckDoctor() {
  if (cur().view !== 'overview' || !S.doctor || S.doctorBusy || S.doctorSig == null || serviceSig() === S.doctorSig) return;
  const wait = 10000 - (Date.now() - (S.doctorAt || 0));
  if (wait > 0) { clearTimeout(recheckDoctor.t); recheckDoctor.t = setTimeout(recheckDoctor, wait); return; }
  command('doctor', { quiet: true });
}
async function loadSites() { S.sites = await bridge.call('sites.list') || []; }
async function loadSetup() {
  const was = S.setup?.running, prev = S.setup;
  try { S.setup = await bridge.call('setup.status'); } catch { S.setup = null; }
  trackSetup(prev, S.setup);
  if (was && S.setup && !S.setup.running) { // a fix just finished: say how it went and check again
    const bad = Object.entries(S.setup.results || {}).filter(([, v]) => v !== 'ok' && v !== 'opened');
    if (S.setup.stopped) toast('Setup stopped'); else toast(bad.length ? `Setup finished, but ${bad.map(([k, v]) => setupCancelled(v) ? v : `${k} didn’t work`).join(', ')}; see Overview` : 'Everything is installed and repaired', bad.length ? 'warn' : 'ok');
    command('doctor', { quiet: true });
  }
}
async function loadActivity() { S.activity = await bridge.call('activity') || []; }
async function loadNotices() { try { S.notices = await bridge.call('notices.list'); } catch (_) { S.notices = S.notices || null; /* an older service */ } }
async function loadVersion() { S.version = await bridge.call('version'); }
async function loadSettings() { S.settings = await bridge.call('settings.get'); S.settingsErr = null; }
let settingsLoading = false;
async function loadSettingsSafe() {
  if (settingsLoading) return;
  settingsLoading = true;
  try { await loadSettings(); } catch (e) { S.settingsErr = e.message?.includes('unknown method') ? 'The background service is an older version. Restart services (Services → Restart all) to update it.' : e.message; }
  settingsLoading = false; render();
}
function applyTheme() {
  if (S.theme === 'system') document.documentElement.removeAttribute('data-theme'); else document.documentElement.dataset.theme = S.theme;
  if (typeof applyLook === 'function' && S.look) applyLook(); // the accent's text colour depends on the mode
  syncWindowColour();
}
// The native window shows its own colour while it resizes; keep it equal to the page background
function syncWindowColour() {
  const c = getComputedStyle(document.documentElement).getPropertyValue('--win').trim();
  try { window.go?.main?.App?.SetWindowColour?.(c); } catch (_) { /* not in the desktop app */ }
}
try { matchMedia('(prefers-color-scheme: dark)').addEventListener('change', syncWindowColour); } catch (_) { /* old engines */ }
let dbsInFlight = null;
function loadDBs() {
  dbsInFlight ??= (async () => {
    try { S.dbs = await bridge.call('db.list') || []; S.dbErr = null; } catch (e) { S.dbs = []; S.dbErr = e.message; } finally { dbsInFlight = null; }
    // the PostgreSQL add-on's databases (only when it is on)
    if ((S.status?.addons || []).some(a => a.id === 'postgres' && a.enabled)) {
      try { S.pgdbs = await bridge.call('pg.list') || []; S.pgErr = null; } catch (e) { S.pgdbs = []; S.pgErr = /unknown method/i.test(e.message) ? null : e.message; }
    } else { S.pgdbs = null; S.pgErr = null; }
  })();
  return dbsInFlight;
}
async function refresh() {
  await act(() => Promise.all([loadStatus(), loadSites(), loadActivity(), loadSetup(), loadNotices()]));
  render();
}
// Projects being switched on or off: their address isn't ready until the call returns, even if a background
// refresh already shows the new state, so they show as starting and can't be opened yet.
const switching = new Set();
async function updateSite(folder, patch) {
  if (patch.enabled === false) {
    const running = wtsOf(folder).filter(w => w.enabled);
    if (running.length) {
      const name = site(folder)?.name || folder;
      const pick = await dialog(`<h3>Also switch off its ${plural(running.length, 'worktree')}?</h3><p class="note">${esc(running.map(wtLabel).join(', '))} ${running.length === 1 ? 'is' : 'are'} still running.</p>
        <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn ghost" data-dlg="cancel">Cancel</button><button class="btn" data-dlg="only">Only ${esc(name)}</button><button class="btn primary" data-dlg="all">All</button></div>`);
      if (!pick) { render(); return null; }
      if (pick === 'all') for (const w of running) await updateSite(w.folder, { enabled: false });
    }
  }
  const sw = 'enabled' in patch;
  if (sw) { switching.add(folder); render(); }
  const res = await act(() => bridge.call('sites.update', { folder, ...patch })).finally(() => sw && switching.delete(folder));
  if (res) { S.sites = res.sites; logToast(res); await act(() => Promise.all([loadStatus(), loadActivity()])); }
  render();
  if (res && patch.enabled === true && cur().sel === folder) autoCheck(folder, true);
  return res;
}

/* ------------------------------------------------------------- navigation */
function navigate(view, sel = null, opts = {}) {
  const t0 = cur(), changed = opts.newTab || t0.view !== view;
  // a jump from one place in the app to another leaves a way back; picking a view yourself does not
  const snap = !opts.own && !opts.newTab && !opts.restore && t0.view !== view ? originSnapshot() : null;
  if (opts.newTab) { S.tabs.push({ view, sel, back: [], fwd: [] }); S.tab = S.tabs.length - 1; }
  else {
    const t = cur();
    if (t.view !== view || t.sel !== sel) { t.back.push({ view: t.view, sel: t.sel }); t.fwd = []; }
    t.view = view; t.sel = sel;
  }
  cur().origin = snap ? { ...snap, dest: { view, sel } } : null;
  if (S.sidePeek) { S.sidePeek = false; }
  onEnter(view); saveUI(); render();
  if (changed) animateView();
}
function originSnapshot() {
  const t = cur(), pane = t.view === 'projects' && t.sel, fr = pgTop(), s = t.sel && site(t.sel);
  const place = pane && fr ? (fr.page === 'diff' ? fr.arg.split('/').pop() : fr.page === 'ini' ? 'php.ini' : fr.page === 'keys' ? 'Keys' : PLACES[fr.page]?.[0]) : '';
  return { view: t.view, sel: t.sel, own: PG.own, stack: PG.stack.map(f => ({ ...f })), scroll: (pane ? $('#detail .db') : $('#view'))?.scrollTop || 0,
    label: s ? `${s.name}${place ? ' · ' + place : ''}` : VIEWS[t.view].title };
}
function restoreOrigin() {
  const o = cur().origin; if (!o) return;
  navigate(o.view, o.sel, { own: true, restore: true });
  if (o.view === 'projects' && o.sel) { PG.own = o.own; PG.stack = o.stack; PG.dir = 0; renderDetail(); }
  const el = () => o.view === 'projects' && o.sel ? $('#detail .db') : $('#view');
  requestAnimationFrame(() => requestAnimationFrame(() => { const e = el(); if (e) e.scrollTop = o.scroll; }));
}
function renderBackPill() {
  const t = cur(), o = t.origin, el = $('#backpill');
  if (o && (t.view !== o.dest.view || t.sel !== o.dest.sel)) t.origin = null;
  const html = t.origin ? `<button class="bp" data-backorigin title="Go back to where you were">${icon.back}<span>Back to ${esc(t.origin.label)}</span></button>` : '';
  el.hidden = !html; setHTML(el, html);
}
// A short fade when the view changes (never on background refreshes)
function animateView() {
  const v = $('#view'); if (!v) return;
  v.classList.remove('enter'); void v.offsetWidth; v.classList.add('enter');
  clearTimeout(animateView.t); animateView.t = setTimeout(() => v.classList.remove('enter'), 220);
}
function onEnter(view) {
  if (view === 'databases' || view === 'import') loadDBs().then(render);
  if ((view === 'databases' || view === 'services') && !S.settings) loadSettingsSafe();
  if (view === 'settings') loadSettingsSafe();
  if (view === 'data') dataInit();
  if (view === 'logs') loadLog();
  if (view === 'doctor' && !S.doctor && !S.doctorBusy) command('doctor');
  if (view === 'overview' && !S.doctor && !S.doctorBusy) command('doctor', { quiet: true });
  if (view === 'overview') recheckDoctor();
  if (view === 'overview') act(async () => { await loadProblems(); if (cur().view === 'overview') renderView(); });
  if (view === 'overview') { loadUptime(); if (!S.agents) act(async () => { S.agents = await bridge.call('agents.list') || []; if (cur().view === 'overview') renderView(); }); }
  if (view === 'agent') setTimeout(() => $('#agentInput')?.focus(), 30);
}
function goHistory(dir) {
  const t = cur(), from = dir < 0 ? t.back : t.fwd, to = dir < 0 ? t.fwd : t.back;
  if (!from.length) return;
  to.push({ view: t.view, sel: t.sel });
  const view = t.view;
  Object.assign(t, from.pop()); t.origin = null;
  onEnter(t.view); saveUI(); render();
  if (view !== t.view) animateView();
}
function closeTab(i) {
  if (S.tabs.length === 1) S.tabs[0] = { view: 'overview', sel: null, back: [], fwd: [] };
  else { S.tabs.splice(i, 1); if (S.tab >= i && S.tab > 0) S.tab--; }
  onEnter(cur().view); saveUI(); render(); animateView();
}
const narrowWin = () => innerWidth <= 760;
function toggleSidebar() {
  if (narrowWin()) { S.sidePeek = !S.sidePeek; $('#body').classList.toggle('peek', S.sidePeek); return; }
  S.sideHidden = !S.sideHidden; saveUI(); $('#body').classList.toggle('collapsed', S.sideHidden);
}

/* ------------------------------------------------------------------ render */
// Replace a region only when its content changed: background refreshes then cost nothing and never
// swap out a button under the pointer. Any click or typing invalidates, so direct DOM changes get redrawn.
// While a mouse button is held inside a region, its redraw waits until just after the click: replacing
// the element under the pointer between mousedown and mouseup would lose the click.
let pressedIn = null;
const deferred = new Map();
document.addEventListener('pointerdown', (e) => { pressedIn = e.target; }, true);
// The click itself is being delivered: catch up on held redraws first, so the click's own redraws happen in order
function releasePress() {
  pressedIn = null;
  for (const [el, html] of deferred) { deferred.delete(el); setHTML(el, html); }
}
document.addEventListener('click', releasePress, true);
document.addEventListener('pointerup', () => setTimeout(releasePress, 0), true); // a press that didn't end in a click
document.addEventListener('pointercancel', releasePress, true);
function setHTML(el, html) {
  if (el._html === html) return false;
  if (pressedIn && el.contains(pressedIn)) { deferred.set(el, html); return false; }
  // a refresh that was already under way must not take the cursor out of the field the person is in
  const ae = document.activeElement, field = el.contains(ae) && ae.matches('input,textarea,select') ? (ae.id ? '#' + CSS.escape(ae.id) : ae.dataset.setting ? `[data-setting="${CSS.escape(ae.dataset.setting)}"]` : '') : '';
  const at = field && ae.selectionStart != null ? [ae.selectionStart, ae.selectionEnd] : null;
  el.innerHTML = html; el._html = html;
  const again = field && el.querySelector(field);
  if (again) { again.focus({ preventScroll: true }); if (at) again.setSelectionRange(...at); }
  return true;
}
function invalidateRenders() { for (const id of ['side', 'ph', 'statusbar', 'tabs', 'view', 'detail']) { const el = document.getElementById(id); if (el) el._html = null; } }
for (const type of ['click', 'input', 'change', 'keydown']) document.addEventListener(type, invalidateRenders, true);
function render() { renderTop(); renderSide(); renderHead(); renderBackPill(); renderView(); renderDetail(); renderStatus(); labelIconButtons(); }
// Every button needs a name a screen reader can say: its text, an aria-label, or its title (shortcut hint
// dropped). An icon-only button with none of these is a bug: it is reported and gets a generic name.
function labelIconButtons() {
  document.querySelectorAll('button:not([aria-label]), [role="button"]:not([aria-label])').forEach(b => {
    if (b.title) return b.setAttribute('aria-label', b.title.replace(/\s*\(.*\)$/, ''));
    if (b.textContent.trim() || b.getAttribute('aria-labelledby')) return;
    b.setAttribute('aria-label', 'Button');
    (window.__unlabeled ||= []).push(b.outerHTML.slice(0, 120));
  });
}

function tabLabel(t) { return t.sel ? t.sel : VIEWS[t.view].title; }
function renderTop() {
  $('#topbar').classList.toggle('mac', isMac && inApp);
  $('#tbSidebar').innerHTML = icon.sidebar; $('#tbActivity').innerHTML = icon.clock;
  $('#tbBack').innerHTML = icon.back; $('#tbFwd').innerHTML = icon.fwd; $('#tbNewTab').innerHTML = icon.plus;
  $('#tbBack').disabled = !cur().back.length; $('#tbFwd').disabled = !cur().fwd.length;
  setHTML($('#tabs'), S.tabs.map((t, i) => `<div class="tab ${i === S.tab ? 'on' : ''}" data-tab="${i}" title="${esc(tabLabel(t))}">
    ${t.sel ? icon.site : icon[VIEWS[t.view].icon]}<span>${esc(tabLabel(t))}</span><button class="x" data-closetab="${i}" title="Close tab (${MOD}W)">${icon.x}</button></div>`).join(''));
}

// Sidebar: sections, items with nested trees (folders → groups, databases), favorites, running
function renderSide() {
  const body = $('#body');
  body.classList.toggle('collapsed', S.sideHidden); body.classList.toggle('peek', S.sidePeek);
  const on = topSites().filter(s => s.enabled), t = cur(), roots = S.status?.roots || [];
  const pfKey = JSON.stringify(S.pf), plain = !Object.keys(S.pf).length;
  const link = (view, count = '') => `<a data-view="${view}" class="${t.view === view && !t.sel && (view !== 'projects' || plain) ? 'on' : ''}">${icon[VIEWS[view].icon]}<span class="lbl">${VIEWS[view].title}</span><span class="count">${count}</span></a>`;
  const sect = (id, title, body) => `<div class="sect ${S.closed[id] ? 'closed' : ''}" data-sect="${id}">${title}${icon.tri}</div><div class="sect-body ${S.closed[id] ? 'closed' : ''}"><div class="sb-in nav">${body}</div></div>`;
  // An item with children: the chevron opens/closes the tree, the label navigates
  const node = (key, a, kids) => {
    if (!kids) return a;
    const open = S.expanded.has(key);
    return `<div class="node ${open ? 'open' : ''}" data-node="${esc(key)}">${a.replace(/<\/a>$/, `<button class="twist" data-twist="${esc(key)}" title="Show or hide">${icon.chevronR}</button></a>`)}<div class="kids"><div class="kids-in">${kids}</div></div></div>`;
  };
  const scoped = (k, v) => t.view === 'projects' && !t.sel && pfKey === JSON.stringify({ [k]: [v] });
  const rootKids = roots.map(r => {
    const list = topSites().filter(s => s.root === r.label);
    const groups = uniq(list.map(s => s.group).filter(Boolean)).sort((a, b) => a.localeCompare(b));
    const a = `<a data-scope="root" data-val="${esc(r.label)}" class="${scoped('root', r.label) ? 'on' : ''}" title="${esc(r.path)}">${icon.folder}<span class="lbl">${esc(r.label)}</span><span class="count">${list.length}</span></a>`;
    const kids = groups.map(g => { const v = r.label + '/' + g;
      return `<a data-scope="group" data-val="${esc(v)}" class="leaf ${scoped('group', v) ? 'on' : ''}"><span class="lbl">${esc(g)}</span><span class="count">${list.filter(s => s.group === g).length}</span></a>`; }).join('');
    return node('root:' + r.label, a, kids);
  }).join('');
  const mamp = (S.status?.import_sources || []).find(s => s.id === 'mamp-pro' && s.found);
  const dbKids = (S.dbs === null ? '<a class="leaf note" style="cursor:default">Loading…</a>'
    : S.dbErr ? '<a class="leaf note" style="cursor:default">MySQL is not running</a>'
    : S.dbs.map(d => `<a data-dbopen="${esc(d.name)}" class="leaf ${t.view === 'data' && S.data.conn === 'localsites' && S.data.schema === d.name ? 'on' : ''}" title="Open ${esc(d.name)} in the data browser">${icon.table}<span class="lbl">${esc(d.name)}</span><span class="count">${d.tables}</span></a>`).join('') || '<a class="leaf note" style="cursor:default">No databases yet</a>')
    + (mamp ? `<a data-dataconn="mamp-pro" class="leaf" title="Browse MAMP PRO databases (read-only)">${icon.db}<span class="lbl">MAMP PRO MySQL</span></a>` : '');
  const favs = topSites().filter(s => S.favs.has(s.folder));
  const fails = S.doctor ? S.doctor.filter(c => c.status === 'fail').length : 0;
  const projLink = (s) => {
    const wts = wtsOf(s.folder), anyOn = s.enabled || wts.some(w => w.enabled);
    const open = S.expanded.has(s.folder) && anyOn;
    const tgt = t.sel && site(t.sel)?.worktree_of === s.folder ? t.sel : s.folder, f = esc(tgt);
    const a = `<a data-proj="${esc(s.folder)}" class="${t.view === 'projects' && (t.sel === s.folder || tgt !== s.folder) ? 'on' : ''}"><span class="dot ${s.enabled ? 'on' : 'off'}"></span><span class="lbl">${esc(s.name)}</span></a>`;
    if (!anyOn) return a;
    const wk = wts.map(w => `<a data-proj="${esc(w.folder)}" class="leaf ${t.view === 'projects' && t.sel === w.folder ? 'on' : ''}" title="Worktree ${esc(wtLabel(w))}"><span class="dot ${w.enabled ? 'on' : 'off'}"></span><span class="lbl">${esc(wtLabel(w))}</span></a>`).join('');
    const kids = `${wk}<a data-proj="${f}" class="leaf"><span class="lbl">Details</span></a><a data-projgit="${f}" class="leaf"><span class="lbl">Git</span></a><a data-projlog="${f}" class="leaf"><span class="lbl">Logs</span></a><a data-projcheck="${f}" class="leaf"><span class="lbl">Health check</span></a><a data-openurl="${f}" class="leaf"><span class="lbl">Open in browser</span>${icon.external}</a>`;
    return `<div class="node ${open ? 'open' : ''}" data-node="${esc(s.folder)}">${a.replace(/<\/a>$/, `<button class="twist" data-twist="${esc(s.folder)}" title="Shortcuts">${icon.chevronR}</button></a>`)}<div class="kids"><div class="kids-in">${kids}</div></div></div>`;
  };
  const runSites = topSites().filter(s => s.enabled || wtsOf(s.folder).some(w => w.enabled));
  setHTML($('#side'), `<div class="side-in">
    <div class="switcher"><button class="ws" id="wsBtn"><span class="logo">${LOGO}</span><span class="lbl">LocalSites</span>${icon.caret}</button><span class="spacer"></span>
      <button class="tb-btn" data-cmd="palette" title="Search (${MOD}K)">${icon.search}</button>
      <button class="tb-btn compose" data-cmd="newproject" title="New project">${icon.compose}</button></div>
    <div class="side-scroll">
      <nav class="nav">${link('overview')}${link('agent')}</nav>
      ${sect('workspace', 'Workspace', node('nav:projects', link('projects', on.length + '/' + topSites().length), rootKids) + node('nav:databases', link('databases', S.dbs ? S.dbs.length : ''), dbKids) + link('data') + link('import'))}
      ${sect('system', 'System', node('nav:services', link('services'), (S.status?.addons || []).filter(a => a.enabled).map(a =>
        `<a data-view="services" class="leaf"><span class="dot ${a.running ? 'on' : 'off'}"></span><span class="lbl">${esc(a.name)}</span></a>`).join('')) + link('logs') + link('doctor', fails || '') + link('settings'))}
      ${sect('favorites', 'Favorites', favs.length ? favs.map(projLink).join('') : '<a class="note" style="cursor:default">Star a project to pin it here</a>')}
      ${sect('running', 'Running', runSites.length ? runSites.map(projLink).join('') : '<a class="note" style="cursor:default">No projects running</a>')}
    </div>
    <div class="side-foot"><button class="help" data-cmd="helpmenu" title="${updPending() ? 'Help (an update is available)' : "Help and what's new"}">?${(S.version && S.version.version !== S.seenVersion) || updPending() ? '<span class="unread"></span>' : ''}</button></div></div>`);
}
// Open or close a tree / section in place so the height animates (no re-render)
function toggleNode(key) {
  const open = !S.expanded.has(key);
  open ? S.expanded.add(key) : S.expanded.delete(key); saveUI();
  document.querySelectorAll(`#side .node[data-node="${CSS.escape(key)}"]`).forEach(n => n.classList.toggle('open', open));
  if (open && key === 'nav:databases' && S.dbs === null) loadDBs().then(renderSide);
}
function toggleSect(id) {
  S.closed[id] = !S.closed[id]; saveUI();
  const h = document.querySelector(`#side .sect[data-sect="${CSS.escape(id)}"]`);
  h?.classList.toggle('closed', S.closed[id]); h?.nextElementSibling?.classList.toggle('closed', S.closed[id]);
}

function renderHead() {
  const t = cur(), v = VIEWS[t.view];
  let sub = '', right = '';
  if (t.view === 'projects') {
    sub = `${topSites().filter(s => s.enabled).length} running · ${topSites().length} total`;
    right = `<label class="search"><input class="input filter" id="filter" placeholder="Search" value="${esc(S.filter)}" spellcheck="false" aria-label="Search projects">${S.filter ? '' : '<kbd>/</kbd>'}</label>
      <button class="btn" data-cmd="newproject" title="New project">${icon.plus}<span class="lbl">New project</span></button>`;
  } else if (t.view === 'databases') {
    sub = S.settings ? `LocalSites MySQL 8.4 · 127.0.0.1:${S.settings.mysql_port}` : 'LocalSites MySQL 8.4';
    right = `<button class="btn" data-cmd="adminer" title="Adminer: manage databases in the browser">${icon.globe}<span class="lbl">Adminer</span></button><button class="btn" data-cmd="mysqlconnect" title="Connection settings">${icon.plugZap}<span class="lbl">Connect</span></button><button class="btn primary" data-cmd="newdb" title="New database">${icon.plus}<span class="lbl">New database</span></button>`;
  } else if (t.view === 'services') {
    right = `<button class="btn" data-cmd="restart" title="Restart all">${icon.refresh}<span class="lbl">Restart all</span></button><button class="btn danger" data-cmd="stop" title="Stop all">${icon.stop}<span class="lbl">Stop all</span></button>`;
  } else if (t.view === 'logs') {
    const opts = [['apache', '', 'Apache'], ['mysql', '', 'MySQL'], ['setup', '', 'Setup (Homebrew)']];
    for (const a of (S.status?.addons || []).filter(a => a.installed || a.installing)) opts.push(['addon', a.id, a.name], ['addon-install', a.id, `${a.name} · install`]);
    if (!opts.some(([k, f]) => k === S.log.kind && f === S.log.folder) && S.log.kind.startsWith('addon')) opts.push([S.log.kind, S.log.folder, S.log.folder]);
    for (const s of S.sites.filter(s => s.enabled)) opts.push(['site-error', s.folder, `${s.folder} · errors`], ['site-php', s.folder, `${s.folder} · PHP`], ['site-access', s.folder, `${s.folder} · visits`]);
    right = `<select class="input" id="logSrc" aria-label="Log">${opts.map(([k, f, l]) => `<option value="${k}|${esc(f)}" ${S.log.kind === k && S.log.folder === f ? 'selected' : ''}>${esc(l)}</option>`).join('')}</select>
      <button class="btn icon-only" data-cmd="reloadlog" title="Reload">${icon.refresh}</button>`;
  } else if (t.view === 'doctor') {
    const fails = (S.doctor || []).filter(c => c.status === 'fail').length;
    sub = S.doctor ? (fails ? plural(fails, 'problem') : 'All good') : '';
    right = `<button class="btn" data-cmd="bundle" title="Debug bundle">${icon.bug}<span class="lbl">Debug bundle</span></button><button class="btn primary" data-cmd="doctor" ${S.doctorBusy ? 'disabled' : ''}>${icon.doctor}${S.doctorBusy ? 'Checking…' : 'Run checks'}</button>`;
  }
  const crumb = t.view === 'projects' && Object.keys(S.pf).length === 1 && (S.pf.root || S.pf.group)?.length === 1 ? (S.pf.root || S.pf.group)[0] : '';
  setHTML($('#ph'), `<button class="title" data-cmd="palette" title="Go to… (${MOD}K)">${esc(v.title)}${icon.caret}</button>${crumb ? `<span class="crumb">${icon.chevronR}${esc(crumb)}</span>` : ''}<span class="sub">${esc(sub)}</span><span class="spacer"></span>${right}`);
}

function renderStatus() {
  const st = S.status;
  const dot = (on, label) => `<span class="item" data-view="services"><span class="dot ${on ? 'on' : 'off'}"></span>${esc(label)}</span>`;
  const php = st ? st.php.filter(p => p.running).map(p => p.version).join(', ') : '';
  const left = st ? dot(st.front_door_running, 'Domains') + dot(st.apache.running, 'Apache') + dot(st.mysql.running, 'MySQL') + dot(!!php, 'PHP ' + php)
    : '<span class="item"><span class="spinner" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i></span>Connecting…</span>';
  const agentCalls = S.activity.filter(a => a.client === 'mcp').length;
  const shares = st?.shares || [];
  const sharing = shares.length ? `<button class="item sharing" data-proj="${esc(shares[0].folder)}" title="${esc(shares.map(x => `${x.folder}: ${x.url}`).join('\n'))}"><span class="dot on"></span>Sharing ${shares.length > 1 ? shares.length + ' projects' : esc(shares[0].folder)}</button>` : '';
  setHTML($('#statusbar'), `${left}${sharing}<span class="spacer"></span>
    ${(S.grants || []).length ? `<button class="item pass-item" data-cmd="passmenu" title="Agent actions allowed without asking">${icon.ticket}${S.grants.length === 1 ? '1 pass' : S.grants.length + ' passes'} · <span data-remain="${esc(S.grants[0].until)}">${fmtLeft(new Date(S.grants[0].until) - Date.now())}</span></button>` : ''}
    <button class="item" data-view="agent">${icon.agent}Agent${agentCalls ? ` · ${agentCalls}` : ''}</button>
    ${bellButton()}
    <button class="item" data-cmd="activitymenu" title="Recent activity">${icon.clock}</button>`);
}

// The saved passwords can't be read (see desktop/vault.go): one note above every page until the person unlocks them.
function vaultNote() {
  const st = S.vault;
  if (st !== 'locked' && st !== 'denied') return '';
  const locked = st === 'locked';
  return `<div class="callout warn" style="margin:12px 20px 0">${icon.lock}<div><b>${locked ? 'Your saved passwords are locked' : 'Your saved passwords are still locked'}</b><br>${locked
    ? 'This copy of LocalSites can’t open them yet. That happens after installing it by hand. When you press Unlock, macOS asks once for your Mac login password: choose Always Allow. LocalSites never sees what you type.'
    : 'macOS didn’t give the OK, so nothing was changed. You can try again whenever you like.'}
    ${S.vaultErr ? `<p class="note" role="alert">${esc(S.vaultErr)}</p>` : ''}
    <div style="margin-top:8px">${S.vaultBusy ? UI.btn('Waiting for macOS…', { attrs: 'disabled' }) : UI.btn(locked ? 'Unlock…' : 'Try again', { attrs: 'data-vaultunlock' })}</div></div></div>`;
}
async function unlockVault() {
  S.vaultBusy = true; S.vaultErr = ''; render();
  try {
    await window.go.main.App.UnlockVault();
    S.vault = ''; toast('Saved passwords unlocked');
  } catch (e) { S.vaultErr = String(e?.message || e); }
  S.vaultBusy = false; render();
}
function renderView() {
  const fn = { overview: viewOverview, projects: viewProjects, databases: viewDatabases, data: viewData, agent: viewAgent, services: viewServices,
    logs: viewLogs, doctor: viewDoctor, import: viewImport, settings: viewSettings }[cur().view];
  const el = $('#view'), scroll = el.scrollTop, focusId = document.activeElement?.id, rbKeep = rbFocusKey();
  const sum = d => d.querySelector('summary')?.textContent, open = new Map([...el.querySelectorAll('details')].map(d => [sum(d), d.open]));
  if (!setHTML(el, vaultNote() + fn())) return;
  el.querySelectorAll('details').forEach(d => { if (open.has(sum(d))) d.open = open.get(sum(d)); }); // what the person unfolded stays so
  el.scrollTop = scroll;
  rbRefocus(rbKeep, true); // rows reloading must not take the focus, or anything typed, from a rule
  if (focusId === 'agentInput') { const a = $('#agentInput'); if (a) { a.focus(); a.setSelectionRange(a.value.length, a.value.length); } }
}

/* --- overview --- */
function ago(t) {
  const sec = Math.max(1, Math.round((Date.now() - new Date(t)) / 1000));
  if (sec < 60) return 'just now';
  const m = Math.round(sec / 60); if (m < 60) return m + 'm ago';
  const h = Math.round(m / 60); if (h < 24) return h + 'h ago';
  return Math.round(h / 24) + 'd ago';
}
// Activity in plain words: "Switched on primec", "Changed shop to PHP 8.3"
function describe(a) {
  let p = {}; try { p = JSON.parse(a.summary || '{}'); } catch (_) { /* summary may be empty */ }
  const name = p.folder ? (site(p.folder)?.name || p.folder) : '';
  switch (a.method) {
    case 'sites.update':
      if (p.enabled === true) return `Switched on ${name}`;
      if (p.enabled === false) return `Switched off ${name}`;
      if (p.php) return `Changed ${name} to PHP ${p.php}`;
      if (p.kind !== undefined) return `Set ${name} type to ${TYPES[p.kind]?.label || 'detected'}`;
      return `Changed ${name}`;
    case 'sites.create': return `Created project ${name}`;
    case 'sites.install': return `Installed dependencies for ${name}`;
    case 'sites.connect_db': return `Connected ${name} to ${p.name}`;
    case 'sites.fix_app_url': return `Fixed APP_URL for ${name}`;
    case 'sites.restore_env': return `Restored .env for ${name}`;
    case 'settings.update': return 'Changed settings';
    case 'db.create': return `Created database ${p.name}`;
    case 'db.backup': return `Backed up ${p.name}`;
    case 'import.database': return `Copied database ${p.name}`;
    case 'connections.allow': return 'Use LocalSites';
    case 'restart': return 'Restarted services';
    case 'stop': return 'Stopped services';
    case 'data.query': return 'Ran a query';
    case 'data.readonly': return 'Changed a connection’s write access';
    case 'tools.adminer': return p.enabled === false ? 'Switched off Adminer' : 'Switched on Adminer';
    case 'sites.takeover': return `Took over ${name} from Valet`;
    case 'db.drop': case 'pg.drop': return `Deleted database ${p.name || ''}`.trim();
    case 'db.empty': case 'pg.empty': return `Emptied database ${p.name || ''}`.trim();
    case 'db.import': case 'pg.import': case 'data.import': return 'Imported data';
    case 'db.export': case 'pg.export': case 'data.export': return 'Exported data';
    case 'db.restore': case 'pg.restore': return 'Restored a backup';
    case 'data.save': return 'Saved table changes';
    case 'share.start': return `Shared ${name || 'a project'}`;
    case 'share.stop': return 'Stopped sharing';
    case 'addons.install': return 'Installed an add-on';
    case 'git.pull': return `Pulled ${name}`;
    case 'worktree.add': return p.pr ? `Check out pull request #${p.pr} of ${name}${p.enabled ? ', switched on' : ''}${p.copy_env ? `${p.enabled ? ' and' : ','} with its .env` : ''}` : `Added a worktree to ${name}`;
    case 'git.checkout': return `Switched branch in ${name}`;
    case 'update.install': return 'Installed an update';
    case 'agents.connect': return 'Connected an AI agent';
    case 'agents.disconnect': return 'Disconnected an AI agent';
    case 'storage.clean': return 'Cleaned up storage';
    case 'problems.send': return 'Sent a problem report';
  }
  return a.method;
}
// The same words for something still to be decided: "Deleted database shop" → "delete database shop"
const TO_DO = { Switched: 'switch', Changed: 'change', Set: 'set', Created: 'create', Installed: 'install', Connected: 'connect', Disconnected: 'disconnect', Fixed: 'fix', Restored: 'restore', Backed: 'back', Copied: 'copy',
  Restarted: 'restart', Stopped: 'stop', Ran: 'run', Took: 'take', Deleted: 'delete', Emptied: 'empty', Imported: 'import', Exported: 'export', Saved: 'save', Shared: 'share', Pulled: 'pull', Added: 'add', Cleaned: 'clean', Sent: 'send', Check: 'check', Use: 'use' };
function wantsTo(a) {
  const t = describe({ method: a.method, summary: a.summary }), w = t.split(' ')[0];
  return TO_DO[w] ? TO_DO[w] + t.slice(w.length) : `use ${toolName(a.method)}`;
}
const askTitle = (a) => { const t = wantsTo(a); return t[0].toUpperCase() + t.slice(1); };
// Back-to-back identical entries (a double click, a retry) show once, with a count.
function collapseActivity(items) {
  const out = [];
  for (const a of items) {
    const prev = out[out.length - 1];
    if (prev && prev.client === a.client && prev.method === a.method && prev.summary === a.summary && !prev.error === !a.error) prev.n++;
    else out.push({ ...a, n: 1 });
  }
  return out;
}
const CLIENTS = { app: ['A', 'App'], cli: ['>', 'CLI'], 'cli-script': ['>', 'Script'], mcp: ['✦', 'AI agent'], devui: ['D', 'Dev'], unknown: ['?', 'Unknown'] };
function activityRows(items, empty) {
  if (!items.length) return `<div class="ov-empty">${esc(empty)}</div>`;
  return collapseActivity(items).slice(0, 10).map(a => { const [ch, who] = CLIENTS[a.client] || CLIENTS.unknown;
    return `<div class="ov-row"><span class="avatar ${a.client}" title="${who}">${ch}</span><span class="ov-title">${esc(describe(a))}${a.n > 1 ? ` ×${a.n}` : ''}</span>
      <span class="note">${who}</span>${a.error ? '<span class="chip warn">failed</span>' : ''}<span class="spacer"></span><span class="note" title="${esc(new Date(a.time).toLocaleString())}">${ago(a.time)}</span></div>`; }).join('');
}
const setupCancelled = (r) => /password prompt was cancelled/.test(r || '');
// Setup: what LocalSites needs from Homebrew and isn't there or is broken, fixed with one click.
function setupCard() {
  const su = S.setup; if (!su) return '';
  const res = su.results || {}, failed = Object.entries(res).filter(([k, v]) => v !== 'ok' && v !== 'opened');
  if (su.running) { const at = S.setupRun?.at || Date.now();
    return `<section class="ov-sec setup"><div class="setup-h"><span class="spinner" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i></span><div><h2>Getting LocalSites ready</h2>
    <p class="note">${esc(su.step || 'Working…')}</p></div><span class="spacer"></span><span class="pl-total note" title="Time so far"><span data-elapsed="${at}">${fmtClock(Date.now() - at)}</span></span>${UI.btn('Stop', { ic: 'x', kind: 'ghost', attrs: 'data-cmd="setupstop"' + (su.step?.startsWith('Stopping') ? ' disabled' : '') })}${UI.btn('Log', { ic: 'logs', kind: 'ghost', attrs: 'data-cmd="setuplog"' })}</div>
    ${setupPipeline(su)}
    <p class="note">This can take a few minutes. You can keep using LocalSites; projects restart by themselves when it’s done.</p></section>`; }
  if (!su.homebrew) return `<section class="ov-sec setup"><div class="setup-h"><span class="st-ic">${icon.download2}</span><div><h2>One step before your projects run</h2>
    <p class="note">${isMac ? 'LocalSites runs Apache, MySQL and PHP from Homebrew, the free installer most Mac developers use. LocalSites downloads Homebrew’s official installer, checks Apple has verified it, and opens it: click Continue and enter your Mac password.'
      : 'LocalSites runs Apache, MySQL and PHP from Homebrew, a free package manager that keeps them separate from your system’s own packages. LocalSites installs it for you: enter your password once, then it takes a few minutes.'}</p></div></div>
    ${res.homebrew === 'opened' ? '<p class="note">Finish the Homebrew installer, then come back here: the next step appears by itself.</p>' : res.homebrew && res.homebrew !== 'ok' ? `<p class="note warn">${esc(res.homebrew)}</p>` : ''}
    <div class="form-row">${UI.btn(res.homebrew === 'opened' ? 'Open the installer again' : 'Install Homebrew', { ic: 'download2', kind: 'primary', attrs: 'data-cmd="setuphomebrew"' })}</div>
    ${su.items.filter(i => i.kind === 'system').map(i => `<div class="ov-row"><span class="chip">Set up</span><span class="ov-title">${esc(i.title)}</span><span class="note ellipsis" title="${esc(i.why)}">${esc(i.why)}</span>
      <button class="btn sm" data-setupfix="${esc(i.id)}">${icon.wrench}Set up</button></div>`).join('')}</section>`;
  if (!su.items.length) return failed.length ? `<section class="ov-sec setup"><div class="setup-h"><span class="bad">${icon.alertCircle}</span><div><h2>Some fixes didn’t finish</h2>
    ${failed.map(([k, v]) => `<p class="note">${esc(k)}: ${esc(v)}</p>`).join('')}</div><span class="spacer"></span>${UI.btn('Log', { ic: 'logs', kind: 'ghost', attrs: 'data-cmd="setuplog"' })}</div>
    <div class="form-row">${failed.map(([k, v]) => `<button class="btn sm" data-setupfix="${esc(k)}">${icon.rotateCcw}${setupCancelled(v) ? 'Try again' : `Retry ${esc(k)}`}</button>`).join('')}</div></section>` : '';
  const need = su.items.filter(i => i.required).length, pw = su.items.some(i => i.password);
  const title = need ? `${need === 1 ? 'One thing needs' : `${need} things need`} fixing before every project can run` : 'LocalSites can fix these for you';
  return `<section class="ov-sec setup"><div class="setup-h"><span class="${need ? 'bad' : 'note'}">${icon.alertCircle}</span><div><h2>${esc(title)}</h2>
    ${su.stopped ? `<p class="note setup-stopped">Stopped. Installed: ${esc((su.done || []).join(', ') || 'nothing')}.</p>` : ''}
    <p class="note">${su.items.every(i => i.kind === 'system') ? 'One click sets this up' : 'One click installs or repairs everything below with Homebrew'}${pw ? (isMac ? '. macOS asks for your Mac password once' : '. It asks for your password once') : ''}.</p></div></div>
    ${su.items.map(i => `<div class="ov-row su-row"><span class="su-t"><span class="ov-title">${esc(i.title)}</span><span class="note">${setupCancelled(res[i.id]) ? '<span class="bad">Not set up: the password prompt was cancelled</span>' : esc(i.why)}</span></span>
      ${res[i.id] && res[i.id] !== 'ok' ? `${setupCancelled(res[i.id]) ? '' : `<span class="bad note" title="${esc(res[i.id])}">failed last time</span>`}<button class="btn sm" data-setupfix="${esc(i.id)}">${icon.rotateCcw}${setupCancelled(res[i.id]) ? 'Try again' : 'Retry'}</button>` : ''}</div>`).join('')}
    <details class="setup-cmds"><summary class="note">Commands it runs</summary><pre class="mini">${esc(su.items.flatMap(i => i.steps).join('\n'))}</pre></details>
    <div class="form-row">${UI.btn(need ? 'Fix everything' : 'Fix these', { ic: 'wrench', kind: 'primary', attrs: 'data-cmd="setuprun"' })}${failed.length ? UI.btn('Log', { ic: 'logs', kind: 'ghost', attrs: 'data-cmd="setuplog"' }) : ''}</div></section>`;
}
/* --- Launch List: what's left to set up, with a ring that fills as it gets done --- */
function launchSteps() {
  const su = S.setup, b = (label, attrs) => `<button class="btn sm" ${attrs}>${esc(label)}</button>`;
  return [
    ['Your projects', [
      { title: 'Apache, MySQL and PHP installed', text: 'What serves your projects, from Homebrew.', done: !!(su && su.homebrew && !su.items.some(i => i.required && i.kind !== 'system')),
        action: '' }, // the card above has the button
      { title: 'Your projects folder added', text: 'Every folder inside becomes a project.', done: S.sites.length > 0, action: b('Add a folder', 'data-cmd="addfolder"') },
      { title: 'A project switched on', text: 'It gets its own https://name.test address.', done: S.sites.some(s => s.enabled), action: b('Choose one', 'data-view="projects"') }]],
    ['Optional', [
      { title: 'A database of your own', text: 'Each one gets its own login.', done: !!(S.dbs || []).length || S.sites.some(s => s.database), action: b('New database', 'data-cmd="newdb"') },
      { title: 'An AI agent connected', text: 'Claude, Cursor and others use LocalSites over MCP.', done: (S.agents || []).some(a => a.connected), action: b('Connect', 'data-cmd="agentsetup"') }]],
  ];
}
function ring(done, total) {
  const r = 9, c = 2 * Math.PI * r, f = total ? done / total : 0;
  return `<svg class="ring-p" viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="${r}" class="rp-bg"/><circle cx="12" cy="12" r="${r}" class="rp-fg" stroke-dasharray="${(c * f).toFixed(2)} ${c.toFixed(2)}" transform="rotate(-90 12 12)"/></svg>`;
}
function launchList() {
  // wait until every step can be judged (setup and agents load after the page), so a finished setup never flashes
  if (store.get('hide.launch', false) || !S.status || !S.setup || !Array.isArray(S.agents)) return '';
  // Only the required steps count. Once a project runs there is nothing left to set up, so the list goes
  // away by itself; Help > Show the setup checklist brings it back.
  const groups = launchSteps(), all = groups[0][1], done = all.filter(x => x.done).length;
  if (done === all.length && !store.get('show.launch', false)) return '';
  return `<section class="launch" aria-label="Set up LocalSites"><div class="launch-h">${ring(done, all.length)}<div><h2>Set up LocalSites</h2><p class="note">${done} of ${all.length} done</p></div>
      <span class="spacer"></span><button class="icon-btn" data-launchhide="1" title="Hide this list">${icon.x}</button></div>
    ${groups.map(([g, list]) => `<div class="launch-g"><div class="label2">${esc(g)}${g === 'Optional' ? ' · not needed to get going' : ''}</div>${list.map(x => `<div class="launch-i ${x.done ? 'done' : ''}">
      <span class="li-c">${x.done ? icon.check : ''}</span><span class="li-t"><span class="li-title">${esc(x.title)}</span><span class="note">${esc(x.text)}</span></span>${x.done ? '' : x.action}</div>`).join('')}</div>`).join('')}</section>`;
}

/* --- Deploy Pipeline: a running fix, one stage per thing it installs, with timers --- */
// The list of stages is kept from when the fix started: finished items drop out of setup.status.
function trackSetup(prev, su) {
  if (!su?.running) { S.setupRun = null; return; }
  const R = S.setupRun ||= { at: Date.now(), items: [], started: {}, ended: {} };
  for (const i of [...(prev?.items || []), ...su.items]) if (!R.items.some(x => x.id === i.id)) R.items.push({ id: i.id, title: i.title });
  const now = Date.now(), res = su.results || {};
  for (const i of R.items) {
    if ((su.step || '').startsWith(i.title + ':') && !R.started[i.id]) R.started[i.id] = now;
    if (res[i.id] && !R.ended[i.id]) { R.ended[i.id] = now; R.started[i.id] ||= now; }
  }
  if (su.step === 'Starting projects' && !R.started.apply) R.started.apply = now;
}
function setupPipeline(su) {
  const R = S.setupRun || { at: Date.now(), items: su.items.map(i => ({ id: i.id, title: i.title })), started: {}, ended: {} };
  const res = su.results || {}, step = su.step || '';
  const took = (id) => R.started[id] && R.ended[id] ? fmtClock(R.ended[id] - R.started[id]) : '';
  return pipelineHTML([...R.items.map(i => {
    const r = res[i.id], running = step.startsWith(i.title + ':');
    return { title: i.title, state: r === 'ok' ? 'done' : r ? 'fail' : running ? 'run' : 'wait', since: R.started[i.id], took: r === 'ok' ? took(i.id) : '',
      sub: running ? step.slice(i.title.length + 1).trim() : r && r !== 'ok' ? r : '' };
  }), { title: 'Start projects again', state: step === 'Starting projects' ? 'run' : 'wait', since: R.started.apply }]);
}

/* --- Uptime Bars: was each switched-on project served, hour by hour, for the last day --- */
async function loadUptime() {
  try { S.uptime = await bridge.call('uptime'); } catch (_) { S.uptime = null; return; } // an older service
  if (cur().view === 'overview') renderView();
}
function uptimeRow(s, hours) {
  const now = new Date(Math.floor(Date.now() / 3600000) * 3600000); // the service's hours start on the UTC hour (half-hour time zones too)
  let up = 0, down = 0;
  const bars = Array.from({ length: 24 }, (_, i) => {
    const t = new Date(now.getTime() - (23 - i) * 3600000), h = hours.find(x => new Date(x.hour).getTime() === t.getTime());
    const at = t.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
    if (!h) return `<i class="ub none" title="${at}: switched off or no data"></i>`;
    up += h.up; down += h.down;
    const cls = !h.down ? 'ok' : !h.up ? 'down' : 'part';
    return `<i class="ub ${cls}" title="${at}: ${h.down ? `down ${h.down} min, served ${h.up} min` : `served the whole time it was on (${h.up} min)`}"></i>`;
  }).join('');
  const pct = up + down ? (100 * up / (up + down)) : 100;
  return { down, html: `<div class="ov-row up-row link" data-proj="${esc(s.folder)}"><span class="ov-title">${esc(s.name)}</span><span class="spacer"></span><span class="ubars" aria-label="Last 24 hours">${bars}</span>
    <span class="up-pct ${down ? 'warnc' : ''}">${pct >= 99.95 ? '100' : pct.toFixed(1)}%</span></div>` };
}
function uptimeSection(running) {
  if (!S.uptime) return '';
  const rows = running.map(s => ({ s, hours: S.uptime[s.folder] || [] })).filter(x => x.hours.length).map(x => ({ ...uptimeRow(x.s, x.hours), s: x.s }));
  if (!rows.length) return '';
  const hit = rows.filter(r => r.down);
  const sum = hit.length ? `${hit.map(r => `${esc(r.s.name)} was down ${r.down} min`).join(', ')} in the last day.` : 'Every switched-on project answered the whole time.';
  return ovSection('Uptime', '', `<p class="note ov-why">${sum} Checked once a minute; switched-off time doesn’t count.</p>${rows.map(r => r.html).join('')}`);
}

function ovSection(title, count, body, link) {
  return `<section class="ov-sec"><div class="ov-sec-h"><h2>${esc(title)}</h2>${count !== '' ? `<span class="n">${count}</span>` : ''}<span class="spacer"></span>${link || ''}</div>${body}</section>`;
}
// Things outside a project that need the person. Together with the items above them in "Needs attention"
// they make up the number on the Dock icon (the service counts the same things for the badge).
function needsYou() {
  const out = [], pr = probNew(), u = S.upd;
  for (const a of S.approvals || []) out.push({ ic: a.destructive ? 'shieldAlert' : 'agent', title: askTitle(a), text: `${whoAsks(a)} is waiting${a.method === 'connections.allow' ? '' : ` · ${toolName(a.method)}`}`, action: `<span class="ov-acts">${approvalActions(a, true)}</span>` });
  if (pr) { const last = (S.prob?.problems || []).find(p => !p.sent && p.kind !== 'ui');
    out.push({ ic: 'alertCircle', title: pr === 1 ? 'A problem to look at' : `${pr} problems to look at`, text: last?.title || 'Something went wrong, such as a crash or a failed install.', action: `<button class="btn sm" data-cmd="openproblems">Review</button>` }); }
  if (u?.latest && !u.skipped && ['available', 'ready'].includes(u.phase))
    out.push({ ic: 'sparkles', title: u.phase === 'ready' ? `LocalSites ${u.latest.version} is ready to install` : `LocalSites ${u.latest.version} is available`, text: u.latest.title || 'A new version of LocalSites.', action: `<button class="btn sm" data-cmd="whatsnew">See update</button>` });
  return out;
}
// One sentence that says what the Dock number is made of, e.g. "The 3 on the Dock icon: 2 failed Doctor
// checks and 1 problem to look at."
function badgeWhy(total, c) {
  if (!isMac) return ''; // only macOS shows a number on the app icon
  const u = S.upd, parts = [
    [c.access, 'folder waiting for macOS access', 'folders waiting for macOS access'],
    [c.checks, 'failed Doctor check', 'failed Doctor checks'],
    [c.sites, 'running project with a problem', 'running projects with a problem'],
    [(S.approvals || []).length, 'agent request', 'agent requests'],
    [probNew(), 'problem to look at', 'problems to look at'],
    [u?.latest && !u.skipped && ['available', 'ready'].includes(u.phase) ? 1 : 0, 'update', 'updates'],
  ].filter(([n]) => n).map(([n, one, many]) => `${n} ${n === 1 ? one : many}`);
  const list = parts.length > 1 ? parts.slice(0, -1).join(', ') + ' and ' + parts.at(-1) : parts[0] || '';
  return `The ${total} on the LocalSites icon in the Dock: ${list}. It goes down as you deal with each one.`;
}
function viewOverview() {
  const st = S.status, d = S.doctor;
  const running = S.sites.filter(s => s.enabled);
  const valetCount = S.sites.filter(s => s.served_by === 'valet').length;
  const fails = d ? d.filter(c => c.status === 'fail') : [];
  const attention = [
    ...(st?.waiting_for_access || []).map(p => ({ ic: 'lock', title: 'Waiting for folder access', text: `macOS is asking whether LocalSites may read ${p}. Click Allow in the macOS prompt, or turn LocalSites on in System Settings → Privacy & Security → Files and Folders.`, action: '' })),
    ...fails.filter(c => c.name !== 'Folder access').map(c => ({ ic: 'alertCircle', title: c.name, text: c.detail, action: `<button class="btn sm" data-view="doctor">Details</button>` })),
    ...S.sites.filter(s => s.enabled && s.problems?.length).map(s => ({ ic: 'alertCircle', title: s.name, text: s.problems[0], action: `<button class="btn sm" data-proj="${esc(s.folder)}">Open</button>` })),
    ...needsYou(),
  ];
  // the title says where things stand, not hello
  const greet = !S.sites.length ? 'No projects yet' : running.length ? `${running.length} of ${S.sites.length} ${S.sites.length === 1 ? 'project' : 'projects'} running` : 'Nothing running';
  const summary = `${valetCount ? `${valetCount} on Valet · ` : ''}${S.sites.length} projects in ${(st?.roots || []).length || 1} folder${(st?.roots || []).length === 1 ? '' : 's'}`;
  const runRows = running.map(s => `<div class="ov-row link" data-proj="${esc(s.folder)}"><span class="tbadge">${typeOf(s).icon()}</span><span class="ov-title">${esc(s.name)}</span>
      ${s.group ? `<span class="note">${esc(s.group)}</span>` : ''}<span class="spacer"></span>
      ${s.git?.branch ? branchChip(s.git.branch) : ''}<span class="chip mono">${s.runtime === 'php' ? 'PHP ' + esc(s.php) : esc(typeOf(s).label)}</span>
      <a class="note" data-openurl="${esc(s.folder)}">${esc(s.domain)} ↗</a></div>`).join('');
  const byType = {};
  for (const s of S.sites) byType[s.type] = (byType[s.type] || 0) + 1;
  const side = `<aside class="ov-side">
    <div class="ov-prop-h">Services</div>
    ${st ? [['domains', 'Domains', st.front_door_running, st.front_door === 'valet' ? 'via Valet' : 'built-in'], ['apache', 'Apache', st.apache.running, ''], ['mysql', 'MySQL 8.4', st.mysql.running, ''],
      ...st.php.filter(p => p.running || p.sites > 0).map(p => ['php-' + p.version, 'PHP ' + p.version, p.running, p.running ? `${p.sites} project${p.sites === 1 ? '' : 's'}` : ''])].map(([id, n, ok, x]) =>
      `<button class="ov-prop" data-svc="${id}" aria-haspopup="menu" title="Restart, stop or see the logs of ${esc(n)}"><span class="dot ${ok ? 'on' : 'off'}"></span><span>${esc(n)}</span><span class="spacer"></span><span class="note">${esc(x || (ok ? 'Running' : 'Stopped'))}</span></button>`).join('') : '<span class="skeleton" style="width:60%"></span>'}
    <div class="ov-prop-h">Health</div>
    <div class="ov-prop" data-view="doctor">${d ? `<span class="${fails.length ? 'bad' : 'ok'}">${fails.length ? icon.alertCircle : icon.status}</span><span>${fails.length ? `${fails.length} problem${fails.length > 1 ? 's' : ''}` : 'All good'}</span><span class="spacer"></span><span class="note">${d.length} checks</span>` : '<span class="spinner" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i></span><span class="note">Checking…</span>'}</div>
    <div class="ov-prop-h">Projects</div>
    ${Object.entries(byType).sort((a, b) => b[1] - a[1]).map(([k, n]) => `<div class="ov-prop" data-ptabgo="${k}"><span class="tbadge">${(TYPES[k] || TYPES.other).icon()}</span><span>${esc((TYPES[k] || TYPES.other).label)}</span><span class="spacer"></span><span class="note">${n}</span></div>`).join('')}
    <div class="ov-prop-h">Folders<span class="spacer"></span><button class="icon-btn" data-cmd="addfolder" title="Add a folder">${icon.plus}</button></div>
    ${(st?.roots || []).map(r => `<div class="ov-prop" title="${esc(r.path)}">${icon.folder}<span>${esc(r.label)}</span><span class="spacer"></span><span class="note">${S.sites.filter(s => s.root === r.label).length}</span></div>`).join('')}
  </aside>`;
  return `<div class="ov"><div class="ov-main">
    <header class="ov-head"><h1>${greet}</h1><p class="note">${esc(summary)}</p></header>
    ${setupCard()}
    ${launchList()}
    ${attention.length ? ovSection('Needs attention', attention.length, `<p class="note ov-why">${esc(badgeWhy(attention.length, {
        access: (st?.waiting_for_access || []).length, checks: fails.filter(c => c.name !== 'Folder access').length,
        sites: S.sites.filter(s => s.enabled && s.problems?.length).length }))}</p>` + attention.map(a => `<div class="ov-row"><span class="bad">${icon[a.ic]}</span><span class="ov-title">${esc(a.title)}</span><span class="note ellipsis">${esc(a.text || '')}</span><span class="spacer"></span>${a.action}</div>`).join('')) : ''}
    ${ovSection('Running', running.length, running.length ? runRows : `<div class="ov-empty">Nothing is running. <a data-view="projects">Switch a project on</a> to give it a <code>.test</code> address.</div>`,
      `<button class="btn ghost sm" data-view="projects">All projects</button>`)}
    ${uptimeSection(running)}
    ${ovSection('Recent activity', '', activityRows(S.activity, 'Changes from the app, the command line and AI agents show up here.'))}
  </div>${side}</div>`;
}

/* --- projects --- */
const PTABS = [['all', 'All projects'], ['running', 'Running'], ['attention', 'Needs attention']];
function inTab(s, tab) {
  if (tab === 'running') return s.enabled || s.served_by === 'valet';
  if (tab === 'attention') return !!s.problems?.length;
  return true;
}
// Filter properties ("Type is Laravel"): values are [value, label, icon]; get(s) lists a project's values
const PF = {
  status: { label: 'Status', ic: 'circleDot',
    vals: () => [['running', 'Running', '<span class="dot on"></span>'], ['off', 'Off', '<span class="dot off"></span>'], ['valet', 'Served by Valet', '<span class="dot valet"></span>'],
      ['attention', 'Needs attention', icon.alertCircle], ['none', 'Not a website', icon.circleDashed]],
    get: s => [s.served_by === 'valet' ? 'valet' : s.runtime === 'none' ? 'none' : s.enabled ? 'running' : 'off', ...(s.problems?.length ? ['attention'] : [])] },
  type: { label: 'Type', ic: 'layers', vals: () => Object.keys(TYPES).filter(k => S.sites.some(s => s.type === k)).map(k => [k, TYPES[k].label, TYPES[k].icon()]), get: s => [s.type] },
  root: { label: 'Folder', ic: 'folder', vals: () => (S.status?.roots || []).map(r => [r.label, r.label, icon.folder]), get: s => [s.root] },
  group: { label: 'Group', ic: 'folderTree', vals: () => uniq(S.sites.filter(s => s.group).map(s => s.root + '/' + s.group)).sort().map(v => [v, v.replace('/', ' / '), icon.folderOpen]),
    get: s => s.group ? [s.root + '/' + s.group] : [] },
  account: { label: 'Git account', ic: 'user', vals: () => [...uniq(S.sites.map(s => s.git?.account).filter(Boolean)).sort().map(a => [a, a, hostIcon(S.sites.find(s => s.git?.account === a)?.git?.host)]),
    ...(S.sites.some(s => !s.git?.account) ? [['', 'No git remote', icon.circleDashed]] : [])], get: s => [s.git?.account || ''] },
  php: { label: 'PHP version', ic: 'php', vals: () => uniq(S.sites.filter(s => s.runtime === 'php' && s.php).map(s => s.php)).sort().map(v => [v, 'PHP ' + v, icon.php]),
    get: s => s.runtime === 'php' ? [s.php] : [] },
};
const activePF = () => Object.entries(S.pf).filter(([k, v]) => PF[k] && v?.length);
const matchPF = (s) => activePF().every(([k, vals]) => PF[k].get(s).some(v => vals.includes(v)));
// Top-level rows only: a worktree shows inside its project. A project also matches through a worktree
// (its branch or address), and then that worktree is shown.
const wtMatch = (w, q) => [w.branch, w.domain].some(v => (v || '').toLowerCase().includes(q));
function filteredSites() {
  const q = S.filter.trim().toLowerCase();
  const own = (s) => !q || [s.name, s.folder, s.domain, s.php, s.group, s.git?.account, s.git?.branch, typeOf(s).label].some(v => (v || '').toLowerCase().includes(q));
  return topSites().filter(s => (inTab(s, S.ptab) && matchPF(s) && own(s)) || wtsOf(s.folder).some(w => inTab(w, S.ptab) && matchPF(w) && (q ? wtMatch(w, q) && !own(s) : true)));
}
// The worktrees to show under a project, and whether they are open
function wtRows(s) {
  const q = S.filter.trim().toLowerCase(), all = wtsOf(s.folder);
  if (!all.length) return { list: [], open: false };
  const own = !q || [s.name, s.folder, s.domain, s.git?.branch].some(v => (v || '').toLowerCase().includes(q));
  if (q && !own) { const m = all.filter(w => wtMatch(w, q)); if (m.length) return { list: m, open: true }; }
  return { list: all, open: S.wtOpen.has(s.folder) };
}
function groupKey(s) {
  if (S.groupBy === 'none') return '';
  if (S.groupBy === 'account') return s.git?.account ? `${s.git.account}` : 'No git remote';
  if (S.groupBy === 'type') return typeOf(s).label;
  return s.group ? `${s.root} / ${s.group}` : s.root;
}
const ORDERS = {
  status: (a, b) => ((b.enabled || !!b.served_by) - (a.enabled || !!a.served_by)) || a.name.localeCompare(b.name),
  name: (a, b) => a.name.localeCompare(b.name),
  type: (a, b) => typeOf(a).label.localeCompare(typeOf(b).label) || a.name.localeCompare(b.name),
};
// Rows in the order they are shown (used by J/K too)
function groupedSites() {
  const groups = new Map();
  for (const s of filteredSites()) { const k = groupKey(s); if (!groups.has(k)) groups.set(k, []); groups.get(k).push(s); }
  for (const list of groups.values()) list.sort(ORDERS[S.order] || ORDERS.status);
  return groups;
}
function visibleSites() { const out = []; for (const [k, l] of groupedSites()) if (!S.closed['g:' + k]) for (const s of l) { out.push(s); const w = wtRows(s); if (w.open) out.push(...w.list); } return out; }
function filterChips() {
  const list = activePF();
  if (!list.length) return '';
  return `<div class="fchips">${list.map(([k, vals]) => {
    const p = PF[k], all = p.vals(), names = vals.map(v => (all.find(x => x[0] === v) || [v, v || 'none'])[1]);
    return `<span class="fchip"><button class="fc-k" data-fopen="${k}">${icon[p.ic]}${esc(p.label)}</button><span class="fc-op">${vals.length > 1 ? 'is any of' : 'is'}</span>
      <button class="fc-v" data-fopen="${k}" title="${esc(names.join(', '))}">${esc(names.length > 2 ? names.length + ' values' : names.join(', '))}</button><button class="fc-x" data-fclear="${k}" title="Remove filter">${icon.x}</button></span>`;
  }).join('')}<button class="btn ghost sm icon-only" data-cmd="filtermenu" title="Add filter">${icon.plus}</button><span class="spacer"></span><button class="btn ghost sm" data-cmd="clearpf">Clear</button></div>`;
}
// Filter menu: properties first, then values with checkboxes; typing searches every value
const FM = { prop: null, q: '' };
function filterMenuHTML() {
  const q = FM.q.trim().toLowerCase();
  const valBtn = (k, v, l, ic, withProp) => {
    const on = (S.pf[k] || []).includes(v), n = S.sites.filter(s => PF[k].get(s).includes(v)).length;
    return `<button data-fprop="${k}" data-fval="${esc(v)}" class="fv ${on ? 'on' : ''}" role="menuitemcheckbox" aria-checked="${on}"><span class="cbox">${on ? icon.check : ''}</span>${ic || ''}<span>${withProp ? `<span class="note">${esc(PF[k].label)}:</span> ` : ''}${esc(l)}</span><span class="kb">${n}</span></button>`;
  };
  let items = [];
  if (!FM.prop) {
    if (q) for (const [k, p] of Object.entries(PF)) for (const [v, l, ic] of p.vals()) { if (l.toLowerCase().includes(q) || p.label.toLowerCase().includes(q)) items.push(valBtn(k, v, l, ic, true)); }
    else items = Object.entries(PF).filter(([, p]) => p.vals().length).map(([k, p]) => `<button data-fprop="${k}">${icon[p.ic]}<span>${esc(p.label)}</span>${S.pf[k]?.length ? `<span class="badge">${S.pf[k].length}</span>` : ''}<span class="kb">${icon.chevronR}</span></button>`);
  } else {
    items = PF[FM.prop].vals().filter(([, l]) => !q || l.toLowerCase().includes(q)).map(([v, l, ic]) => valBtn(FM.prop, v, l, ic, false));
  }
  return `${FM.prop ? `<button class="menu-back" data-fback="1">${icon.back}<span>${esc(PF[FM.prop].label)}</span></button>` : ''}
    <input class="menu-q" id="fmQ" placeholder="${FM.prop ? 'Search ' + esc(PF[FM.prop].label.toLowerCase()) + '…' : 'Filter…'}" value="${esc(FM.q)}" spellcheck="false" autocomplete="off" aria-label="Filter">
    <div class="menu-list">${items.join('') || '<div class="menu-empty">No matches</div>'}</div>`;
}
function showFilterMenu(anchor, prop = null) {
  FM.prop = prop; FM.q = '';
  menuAt(anchor, filterMenuHTML(), 'fmenu');
  setTimeout(() => $('#fmQ')?.focus(), 0);
}
function refreshFilterMenu() {
  const m = $('#menu'), pos = $('#fmQ')?.selectionStart;
  m.innerHTML = filterMenuHTML();
  const q = $('#fmQ'); if (q) { q.focus(); if (pos !== undefined) q.setSelectionRange(pos, pos); }
}
function displayMenuHTML() {
  const sel = (id, value, opts) => `<select class="input sm" id="${id}">${opts.map(([v, l]) => `<option value="${v}" ${value === v ? 'selected' : ''}>${l}</option>`).join('')}</select>`;
  return `<div class="dm">
    <div class="dm-row"><span>${icon.rows}Grouping</span>${sel('groupBy', S.groupBy, [['folder', 'Folder'], ['account', 'Git account'], ['type', 'Type'], ['none', 'No grouping']])}</div>
    <div class="dm-row"><span>${icon.sort}Ordering</span>${sel('orderBy', S.order, [['status', 'Running first'], ['name', 'Name'], ['type', 'Type']])}</div>
    <div class="dm-h">Display properties</div>
    <div class="dm-props">${[['type', 'Type icon'], ['domain', 'Address'], ['branch', 'Branch'], ['database', 'Database'], ['account', 'Git account'], ['version', 'Version']].map(([k, l]) =>
      `<button data-dprop="${k}" class="pp ${S.props.has(k) ? 'on' : ''}" aria-pressed="${S.props.has(k)}">${S.props.has(k) ? icon.check : ''}${l}</button>`).join('')}</div></div>`;
}
function startCards(title, cards, dismiss = '') {
  if (dismiss && store.get('hide.' + dismiss, false)) return '';
  return `<div class="starts">${title ? `<div class="starts-h">${esc(title)}${dismiss ? `<button class="icon-btn" data-hidecards="${dismiss}" title="Hide examples">${icon.x}</button>` : ''}</div>` : ''}<div class="starts-grid">${cards.map(c =>
    `<button class="start" ${c.attrs}><span class="st-ic">${icon[c.ic] || c.ic}</span><span class="st-t">${esc(c.title)}</span><span class="st-d">${esc(c.text)}</span></button>`).join('')}</div></div>`;
}
/* --- No Results: what was searched, a likely spelling, and which filter is hiding things --- */
function editDistance(a, b) {
  const d = Array.from({ length: b.length + 1 }, (_, i) => i);
  for (let i = 1; i <= a.length; i++) { let prev = d[0]; d[0] = i;
    for (let j = 1; j <= b.length; j++) { const t = d[j]; d[j] = Math.min(d[j] + 1, d[j - 1] + 1, prev + (a[i - 1] === b[j - 1] ? 0 : 1)); prev = t; } }
  return d[b.length];
}
function noResults() {
  const q = S.filter.trim(), ql = q.toLowerCase();
  // close spellings of project names, from every project (any tab, any filter)
  const dist = (x) => Math.min(editDistance(ql, x.name.toLowerCase()), ...x.name.toLowerCase().split(/[-_.]/).map(w => editDistance(ql, w)));
  const near = q ? S.sites.map(x => ({ name: x.name, d: dist(x) })).filter(o => o.d > 0 && o.d <= Math.max(1, Math.floor(ql.length / 3)))
    .sort((a, b) => a.d - b.d).slice(0, 3).map(o => o.name) : [];
  // the same search in every tab, without the filters
  const hit = (x) => !ql || [x.name, x.folder, x.domain, x.php, x.group, x.git?.account, x.git?.branch, typeOf(x).label].some(v => (v || '').toLowerCase().includes(ql));
  const inAll = S.sites.filter(hit).length, filtered = activePF().length || S.ptab !== 'all';
  const hints = [];
  if (S.ptab !== 'all' && inAll) hints.push(`<button class="nr-hint" data-ptab="all">${icon.search}<span>${inAll === 1 ? '1 match' : inAll + ' matches'} in All projects</span></button>`);
  for (const [k, vals] of activePF()) {
    const p = PF[k], names = vals.map(v => (p.vals().find(x => x[0] === v) || [v, v || 'none'])[1]).join(', ');
    hints.push(`<button class="nr-hint" data-fclear="${k}">${icon.x}<span>Remove <b>${esc(p.label)} is ${esc(names)}</b></span></button>`);
  }
  return `<div class="empty-state nr"><div class="es-icon">${icon.search2}</div><h3>No matching projects</h3>
    <p>${q ? `Nothing matches <b>“${esc(q)}”</b>${filtered ? ' with these filters' : ''}.` : 'No projects match these filters.'}</p>
    ${near.length ? `<p class="nr-near">Did you mean ${near.map(n => `<button class="linkish" data-suggest="${esc(n)}">${esc(n)}</button>`).join(', ')}?</p>` : ''}
    ${hints.length ? `<div class="nr-hints">${hints.join('')}</div>` : ''}
    <div class="es-actions"><button class="btn" data-cmd="clearfilter">Clear search and filters</button></div>
    <div class="es-hint">Search looks at names, addresses, PHP versions, branches and git accounts.</div></div>`;
}
function viewProjects() {
  if (!S.status) return Array.from({ length: 6 }, (_, i) => `<div class="skel-row"><span class="skeleton" style="width:14px;height:14px;border-radius:50%"></span><span class="skeleton" style="width:${120 + (i * 37) % 90}px"></span><span class="skeleton" style="width:140px;margin-left:auto"></span></div>`).join('');
  const counts = Object.fromEntries(PTABS.map(([id]) => [id, topSites().filter(s => inTab(s, id) || wtsOf(s.folder).some(w => inTab(w, id))).length]));
  const nf = activePF().length;
  const bar = `<div class="vtabs"><div class="vt-tabs" role="tablist">${PTABS.filter(([id]) => id === 'all' || counts[id] || S.ptab === id).map(([id, l]) =>
      `<button data-ptab="${id}" class="${S.ptab === id ? 'on' : ''}" role="tab" aria-selected="${S.ptab === id}">${l}<span>${counts[id]}</span></button>`).join('')}</div>
    <span class="spacer"></span>
    <button class="btn ghost sm ${nf ? 'active' : ''}" data-cmd="filtermenu" title="Filter (F)">${icon.listFilter}<span class="lbl">Filter</span>${nf ? `<span class="badge">${nf}</span>` : ''}</button>
    <button class="btn ghost sm" data-cmd="displaymenu" title="Display options">${icon.sliders}<span class="lbl">Display</span></button></div>${filterChips()}`;
  if (!S.sites.length) return bar + emptyState({ fig: 'rail', ic: 'projects', title: 'No projects yet', text: 'Add a folder that holds your projects, or create a new one. LocalSites detects PHP, Laravel, WordPress, Next.js and Node projects.',
    actions: `<button class="btn primary" data-cmd="newproject">${icon.plus}New project</button><button class="btn" data-cmd="addfolder">${icon.folderPlus}Add a folder</button>` })
    + startCards('Get started', [
      { ic: 'folderPlus', title: 'Add a projects folder', text: 'Every project inside shows up here.', attrs: 'data-cmd="addfolder"' },
      ...(mampFound() ? [{ ic: 'import', title: 'Move from MAMP PRO', text: 'Bring over PHP versions and databases.', attrs: 'data-view="import"' }] : []),
      { ic: 'compose', title: 'Start a new project', text: 'From scratch, from Git or from a folder.', attrs: 'data-cmd="newproject"' }]);
  const groups = groupedSites();
  if (!groups.size) return bar + noResults();
  const vis = visibleSites();
  rowStopFolder = vis.some(x => x.folder === cur().sel) ? cur().sel : vis[0]?.folder || '';
  let h = bar + (S.status?.waiting_for_access || []).map(p => `<div class="callout warn" style="margin:12px 20px 0">${icon.lock}<div><b>macOS hasn't let LocalSites read ${esc(p)} yet.</b> Projects there appear as soon as you click <b>Allow</b> in the macOS prompt (or turn LocalSites on in System Settings → Privacy &amp; Security → Files and Folders). Projects already running keep running.</div></div>`).join('');
  h += '<div class="plist" role="listbox" aria-label="Projects">';
  for (const [k, list] of groups) {
    const closed = S.closed['g:' + k], on = list.filter(s => s.enabled || s.served_by).length;
    if (S.groupBy !== 'none') h += `<div class="group" role="presentation" data-sect="g:${esc(k)}"><span class="caret ${closed ? 'closed' : ''}">${icon.tri}</span>${S.groupBy === 'account' && list[0].git ? hostIcon(list[0].git.host) : ''}<span class="gname">${esc(k)}</span><span class="n">${list.length}</span>${on ? `<span class="n">· ${on} running</span>` : ''}</div>`;
    if (!closed || S.groupBy === 'none') h += list.map(s => row(s) + wtChildren(s)).join('');
  }
  return h + '</div>';
}
// A branch as a quiet chip: the usual base branches (main, master…) stay muted so feature branches stand out.
function branchChip(name, attrs = '') {
  const base = /^(main|master|trunk|develop|dev)$/.test(name);
  const tag = attrs ? 'button' : 'span';
  return `<${tag} class="chip mono br ${base ? 'base' : ''}" title="Git branch ${esc(name)}${attrs ? ' · open Git' : ''}" ${attrs}>${icon.branch}<span class="bn">${esc(name)}</span></${tag}>`;
}
// Roving tabindex: the selected row is the one Tab stops on; with none selected, the first row is
let rowStopFolder = '';
const rowStop = (folder) => folder === rowStopFolder;
function row(s) {
  const err = s.problems?.length, valet = s.served_by === 'valet', t = typeOf(s), P = S.props;
  const ver = s.runtime === 'php' ? `PHP ${s.php}` : s.framework?.version ? `${t.label} ${s.framework.version.split('.').slice(0, 2).join('.')}` : '';
  // One quiet line of facts (docs/DESIGN.md "Lists"): the ring already says running / off / needs attention,
  // so no status chips; plain muted text joined by dots; actions take this place on hover
  const meta = [];
  const wts = wtsOf(s.folder), wr = wtRows(s);
  if (wts.length) meta.push(`<button class="rm-b wtpill" data-wtx="${esc(s.folder)}" aria-expanded="${wr.open}" title="${wr.open ? 'Hide' : 'Show'} its worktrees">${icon.branch}<span>${esc(s.git?.branch || 'detached')}</span><span class="rm-n">+${wts.length}</span></button>`);
  else if (P.has('branch') && s.git?.branch) meta.push(`<span class="rm-t" title="Git branch">${icon.branch}<span>${esc(s.git.branch)}</span></span>`);
  if (P.has('version') && ver) meta.push(`<span class="rm-t mono">${esc(ver)}</span>`);
  const dbn = s.database || s.env?.database || s.wp_database;
  if (P.has('database') && dbn) meta.push(`<button class="rm-b mono dbc" ${s.db_server === 'mamp' ? `data-dbmamp="${esc(dbn)}"` : `data-dbopen="${esc(dbn)}"`} title="Database ${esc(dbn)}${s.db_server === 'mamp' ? ' on MAMP PRO MySQL' : ''}: open it">${icon.db}<span>${esc(dbn)}</span></button>`);
  const marks = [];
  if (valet) marks.push(`<span class="rm-i" title="Served by Laravel Valet${s.valet_down ? ', whose PHP is off' : ''}">Valet</span>`);
  if (P.has('account') && s.git?.account && S.groupBy !== 'account') marks.push(`<span class="rm-i acct" title="${esc(s.git.account + (s.git.remote ? ' · ' + s.git.remote : ''))}">${hostIcon(s.git.host)}</span>`);
  const chips = [`<span class="rmeta">${marks.join('')}${meta.join('<span class="rm-sep" aria-hidden="true">·</span>')}</span>`];
  const busy = switching.has(s.folder);
  const live = (s.enabled || valet && !s.valet_down) && !busy;
  const state = s.runtime === 'none' ? 'Not a website' : busy ? 'Starting' : err || s.valet_down ? (live ? 'Running, needs attention' : 'Error') : live ? 'Running' : 'Off';
  const hid = `<span class="sr-only">${state}</span>`;
  const ring = s.runtime === 'none' ? `<span class="ring off" title="Not a website">${hid}</span>`
    : busy ? `<span class="ring busy" title="Switching…">${hid}</span>`
    : `<span class="ring ${live ? 'on' : ''} ${err || s.valet_down ? 'err' : ''} ${valet ? 'valet' : ''}" ${valet ? `title="${esc(err ? 'Needs attention: ' + s.problems.join('; ') : 'Served by Laravel Valet')}"` : `data-toggle="${esc(s.folder)}" title="${esc((err ? 'Needs attention: ' + s.problems.join('; ') + '\n' : '') + (s.enabled ? 'Switch off' : 'Switch on') + ' (E)')}"`}>${hid}</span>`;
  const wtOn = wts.some(w => w.enabled);
  return `<div class="row ${cur().sel === s.folder ? 'sel' : ''}" data-row="${esc(s.folder)}" role="option" aria-selected="${cur().sel === s.folder}" tabindex="${rowStop(s.folder) ? 0 : -1}" aria-label="${esc(s.name + ', ' + state)}">
    <span class="ringw">${ring}${wtOn ? '<span class="wtdot" title="A worktree is running"></span>' : ''}</span>${P.has('type') ? `<span class="tbadge" title="${esc(t.label)}">${t.icon()}</span>` : ''}
    <span class="name" title="${esc(s.name)}">${esc(s.name)}</span>${S.favs.has(s.folder) ? '<span class="fav">★</span>' : ''}
    ${P.has('domain') ? `<span class="meta">${live && s.url ? `<a data-openurl="${esc(s.folder)}">${esc(s.domain)}</a>` : esc(s.runtime === 'none' ? (s.group || s.root) : s.domain)}</span>` : '<span class="meta"></span>'}
    <div class="right"><div class="hover-actions">
      ${live ? `<button class="icon-btn" title="Open in browser (O)" data-openurl="${esc(s.folder)}">${icon.globe}</button>` : ''}
      <button class="icon-btn" title="Show in ${FILES_APP.name}" data-app="${FILES_APP.id}" data-folder="${esc(s.folder)}">${icon.folder}</button>
      <button class="icon-btn" title="${prefApp('editor') ? 'Open in ' + esc(prefApp('editor').name) : 'Open in your code editor'}" data-openwith="editor" data-folder="${esc(s.folder)}">${icon.code}</button>
      <button class="icon-btn" title="${prefApp('terminal') ? 'Open in ' + esc(prefApp('terminal').name) : 'Open in a terminal'} (T)" data-openwith="terminal" data-folder="${esc(s.folder)}">${icon.terminal}</button>
    </div>${chips.join('')}</div></div>`;
}

// Worktree rows under their project
function wtChildren(s) {
  const { list, open } = wtRows(s);
  return open ? list.map(wtRow).join('') : '';
}
function wtRow(w) {
  const busy = switching.has(w.folder), live = w.enabled && !busy, err = w.problems?.length;
  const state = busy ? 'Starting' : err ? (live ? 'Running, needs attention' : 'Error') : live ? 'Running' : 'Off';
  const ring = busy ? `<span class="ring busy" title="Switching…"><span class="sr-only">${state}</span></span>` : `<span class="ring ${live ? 'on' : ''} ${err ? 'err' : ''}" data-toggle="${esc(w.folder)}" title="${w.enabled ? 'Switch off' : 'Switch on'} (E)"><span class="sr-only">${state}</span></span>`;
  return `<div class="row wt ${cur().sel === w.folder ? 'sel' : ''}" data-row="${esc(w.folder)}" role="option" aria-selected="${cur().sel === w.folder}" tabindex="${rowStop(w.folder) ? 0 : -1}" aria-label="${esc(wtLabel(w) + ', worktree, ' + state)}"><span class="ringw">${ring}</span>
    <span class="name" title="${esc(wtLabel(w))}">${icon.branch}${esc(wtLabel(w))}</span>
    <span class="meta">${live && w.url ? `<a data-openurl="${esc(w.folder)}">${esc(w.domain)}</a>` : esc(w.domain)}</span>
    <div class="right"><div class="hover-actions">${live ? `<button class="icon-btn" title="Open in browser (O)" data-openurl="${esc(w.folder)}">${icon.globe}</button>` : ''}</div>
    ${byAgent(w) ? `<span class="chip" title="Made by ${esc(w.created_by)}">agent</span>` : ''}</div></div>`;
}

/* --- detail panel --- */
const statusIcon = { ok: '<span class="ok">✓</span>', warn: '<span class="warnc">!</span>', fail: '<span class="bad">✗</span>', skip: '<span class="note">-</span>' };
// The setup item that fixes a Doctor check (Apache, MySQL or a PHP version), when there is one.
function setupFor(c) {
  if (c.status === 'ok' || !S.setup || S.setup.running) return null;
  const m = /^PHP (\d+\.\d+|latest)$/.exec(c.name);
  const domains = /^\.[a-z]+ addresses$/.test(c.name) || c.name === 'Web ports 80 and 443' || (c.area === 'Certificates' && /^LocalSites Development CA/.test(c.name));
  const id = domains ? 'domains' : { 'Apache installed': 'httpd', 'MySQL 8.4 installed': 'mysql@8.4', PHP: 'php' }[c.name] || (m && (m[1] === 'latest' ? 'php' : 'php@' + m[1]));
  return (S.setup.items || []).find(i => i.id === id) || null;
}
function checksTable(checks, withArea = true) {
  let area = '', h = '';
  for (const c of checks) {
    if (withArea && c.area !== area) { area = c.area; h += `<tr id="${areaId(area)}"><td colspan="3" class="note" style="height:32px;padding-top:12px"><b>${esc(area)}</b></td></tr>`; }
    const copyable = /^(sudo|brew|valet|localsites) /.test(c.fix || '');
    const su = setupFor(c);
    const fix = su ? `<div class="note" style="margin:2px 0 6px"><button class="btn sm primary" data-setupfix="${esc(su.id)}">${icon.wrench}${{ repair: 'Repair', system: 'Set up' }[su.kind] || 'Install'} ${esc(su.title)}</button>${su.password ? ' <span class="note">asks for your Mac password once</span>' : ''}</div>`
      : c.fix && c.status !== 'ok' ? `<div class="note" style="margin:2px 0 6px">${esc(c.fix)}${copyable ? ` <button class="btn ghost" data-copy="${esc(c.fix)}" style="height:22px">${icon.copy}Copy</button>` : ''}</div>` : '';
    h += `<tr><td style="width:30px;text-align:center">${statusIcon[c.status] || ''}</td><td style="width:38%"><span style="font-weight:500">${esc(c.name)}</span></td><td class="note">${esc(c.detail || '')}${fix}</td></tr>`;
  }
  return `<table class="t checks"><tbody>${h}</tbody></table>`;
}
/* --- health check that runs by itself: when a project's page opens and after it is switched on, once, one
   project at a time, and not again for a minute --- */
const HC = { at: {}, q: Promise.resolve(), pending: new Set() };
function autoCheck(folder, force = false) {
  const s = site(folder);
  if (!s || !s.enabled || s.served_by || s.runtime === 'none' || switching.has(folder) || HC.pending.has(folder)) return;
  if (!force && Date.now() - (HC.at[folder] || 0) < 60000) return;
  HC.pending.add(folder);
  setTimeout(() => { HC.q = HC.q.then(async () => {
    const cs = site(folder);
    if (cs && cs.enabled && !switching.has(folder)) {
      // wait until the address answers first: right after start or switch-on the front door is still setting
      // it up, and checking then reported problems that weren't real (they vanished on the next check)
      try { await bridge.call('sites.ready', { folder, timeout_ms: force ? 20000 : 8000 }); } catch (_) { /* check anyway */ }
      try { S.checks[folder] = await bridge.call('sites.check', { folder }); } catch (_) { /* the chip stays as it was */ }
      HC.at[folder] = Date.now();
    }
    HC.pending.delete(folder);
    if (cur().view === 'projects') { renderDetail(); renderView(); }
  }); }, force ? 800 : 300); // debounce: switching on settles first
}
// A compact result of the last health check: green when every test passed, red with the count when not
function hcSummary(s) {
  const c = S.checks[s.folder];
  if (!c || !s.enabled || HC.pending.has(s.folder) && !HC.at[s.folder]) return null;
  const bad = c.filter(x => x.status === 'fail').length, warn = c.filter(x => x.status === 'warn').length;
  return { bad, warn, text: bad ? plural(bad, 'problem') : warn ? plural(warn, 'warning') : 'Healthy', tone: bad ? 'bad' : warn ? 'warn' : 'ok' };
}
function hcChip(s, tag = 'button') {
  const h = hcSummary(s); if (!h) return '';
  const attrs = tag === 'button' ? `data-check="${esc(s.folder)}" title="Health check: ${esc(h.text)}. Run it again"` : `title="Health check: ${esc(h.text)}"`;
  return `<${tag} class="chip hc ${h.tone}" ${attrs}>${h.tone === 'ok' ? icon.status : icon.alertCircle}<span class="lbl">${esc(h.text)}</span></${tag}>`;
}
/* --- the project pane: a root of places; each place is a page that slides in, and Back slides it out --- */
const PG = { stack: [], own: '', edit: null, dir: 0, restore: null, focusField: '' };
const PLACES = { settings: ['Settings', 'sliders'], database: ['Database', 'db'], git: ['Git', 'branch'], logs: ['Logs', 'logs'], requests: ['Requests', 'arrowUD'], share: ['Share', 'globe'], worktrees: ['Worktrees', 'layers'] }; // icon tile colours: styles.css .place-i.t-<id>
const pgTop = () => PG.stack[PG.stack.length - 1] || null;
function placesOf(s) {
  const valet = s.served_by === 'valet', out = ['settings'];
  if (s.runtime === 'php' && !valet) out.push('database');
  if (s.git) out.push('git');
  if (!valet) out.push('logs');
  if (!valet && s.runtime === 'php') out.push('requests'); // dev servers keep no request log
  if (s.runtime !== 'none' && !valet) out.push('share');
  if (mainOf(s).git && (s.worktree_of || wtsOf(s.folder).length)) out.push('worktrees');
  return out;
}
const focusKey = (el) => el ? el.dataset.push + '|' + (el.dataset.parg || '') : '';
function pgPush(page, arg = '', from = null) {
  // from: the row that was clicked (WebKit doesn't focus buttons on a mouse click, so the focused element can't say)
  const db = $('#detail .db'), f = from || document.activeElement?.closest?.('[data-push]');
  PG.stack.push({ page, arg, ret: { scroll: db ? db.scrollTop : 0, focus: focusKey(f) } });
  PG.dir = 1; PG.edit = null; renderDetail();
}
function pgPop() {
  if (!PG.stack.length) return false;
  const fr = PG.stack.pop(); PG.dir = -1; PG.restore = fr.ret; PG.edit = null; renderDetail();
  return true;
}
// Open a project straight on one of its pages (palette, notices, links)
function pgOpen(folder, page, arg = '') {
  navigate('projects', folder);
  const s = site(folder); if (!s) return;
  PG.own = mainOf(s).folder; PG.stack = page ? [{ page, arg, ret: { scroll: 0, focus: '' } }] : []; PG.dir = 0;
  renderDetail();
}
// Back: leave an open field, then the page, then (as before) the browser-style history
function backNav() {
  if (PG.edit) {
    PG.edit = null;
    const ae = document.activeElement;
    if ($('#detail')?.contains(ae)) { if (ae.matches?.('input[data-field]')) ae.value = ae.defaultValue; ae.blur(); } // Esc cancels: blurring a changed field would save it
    renderDetail(); return true;
  }
  if (cur().view === 'projects' && PG.stack.length) return pgPop();
  return false;
}
const pgTitle = (s, fr) => `${mainOf(s).name} · ${fr.page === 'diff' ? fr.arg.split('/').pop() : fr.page === 'ini' ? 'php.ini' : fr.page === 'keys' ? 'Keys' : PLACES[fr.page]?.[0] || ''}`;

/* status ring: the on/off switch, with the state in words */
function ringState(s) {
  if (s.served_by === 'valet') return s.valet_down ? ['err', 'Error'] : ['on', 'Running'];
  if (s.runtime === 'none') return ['off', 'Not a website'];
  if (switching.has(s.folder) || s.installing) return ['busy', 'Starting'];
  if (!s.enabled) return ['off', 'Off'];
  if (s.php_missing) return ['err', 'Error']; // broken: it can't run
  if (s.problems?.length || hcSummary(s)?.tone === 'bad') return ['err', 'Needs attention']; // runs, with something to fix (listed below)
  return ['on', 'Running'];
}
function summaryLine(s) {
  let h = '';
  const hs = hcSummary(s);
  if (hs && hs.tone !== 'ok') return ''; // problems are listed once, in Needs attention
  if (hs) h = `<button class="hcl ${hs.tone}" data-check="${esc(s.folder)}" title="${HC.at[s.folder] ? 'Checked ' + esc(ago(HC.at[s.folder])) + '. ' : ''}Run the health check again">${hs.tone === 'ok' ? icon.status : icon.alertCircle}<span>${esc(hs.text)}</span></button>`;
  return h ? `<span class="sep">·</span>${h}` : '';
}
function gitLine(s) {
  if (!s.git) return '';
  const st = S.git[s.folder]?.st, br = st?.branch || s.git.branch || 'no branch yet';
  const chip = (cls, ic, n, title) => n ? `<button class="gl-c ${cls}" data-push="git" title="${title}">${ic}${n}</button>` : '';
  const n = wtsOf(mainOf(s).folder).length;
  return `<div class="gline"><button class="gl-b" data-gmenu="${esc(s.folder)}" title="Branches, worktrees and Git actions (⇧G)" aria-haspopup="menu">${icon.branch}<span>${esc(br)}</span>${n ? `<span class="gl-n">+${n}</span>` : ''}${icon.chevronD}</button>
    ${st ? chip('', icon.up, st.ahead, 'Commits to push') + chip('', icon.down, st.behind, 'Commits to pull') + chip('dirty', '<span class="dotc"></span>', st.files?.length, 'Uncommitted changes') : ''}</div>`;
}
function rootHeader(s) {
  const m = mainOf(s), [state, word] = ringState(s), valet = s.served_by === 'valet', can = !valet && s.runtime !== 'none';
  const live = (s.enabled || valet && !s.valet_down) && !switching.has(s.folder);
  return `<div class="dh"><button class="icon-btn back-btn" data-cmd="closedetail" title="Back to projects">${icon.back}</button><span class="tbadge">${typeOf(s).icon()}</span><h2 title="${esc(s.folder)}">${esc(m.name)}</h2>
      <button class="star ${S.favs.has(m.folder) ? 'on' : ''}" data-fav="${esc(m.folder)}" title="Favorite">${icon.star}</button><span style="flex:1"></span>
      <button class="icon-btn" data-pmore="${esc(s.folder)}" title="More" aria-label="More" aria-haspopup="menu">⋯</button>
      <button class="icon-btn" data-cmd="closedetail" title="Close (Esc)">${icon.x}</button></div>
    <div class="ihead"><div class="irow">
      <button class="ring ${state}" data-ring="${esc(s.folder)}" role="switch" aria-checked="${!!s.enabled}" aria-label="Running" ${can ? '' : 'disabled'} title="${can ? (s.enabled ? 'Switch off' : 'Switch on') : word}"></button>
      <span class="rstate">${esc(word)}</span>${state === 'on' ? summaryLine(s) : ''}<span style="flex:1"></span>${openSplit(s, true)}</div>
      <div class="irow"><span class="addr">${live ? `<button class="link ellipsis" data-openurl="${esc(s.folder)}" title="Open in the browser">${esc(s.domain)}</button>` : `<span class="note ellipsis">${esc(s.domain)}</span>`}
        <button class="icon-btn sm" data-copy="https://${esc(s.domain)}" title="Copy the address" aria-label="Copy the address">${icon.copy}</button></span></div>
      ${s.git ? `<div class="irow">${gitLine(s)}${gitSmartBtn(s)}</div>` : ''}
      </div>`;
}
function subHeader(s, fr) {
  return `<div class="dh"><button class="icon-btn pback" data-pback title="Back (Esc)" aria-label="Back">${icon.back}</button><h2 class="pgt" title="${esc(pgTitle(s, fr))}"><span>${esc(mainOf(s).name)}</span><span>${esc(pgTitle(s, fr).slice(mainOf(s).name.length))}</span></h2><span style="flex:1"></span>
      <button class="icon-btn" data-cmd="closedetail" title="Close">${icon.x}</button></div>`;
}

/* needs attention: every problem with the button that fixes it */
function attention(s) {
  const items = [], f = esc(s.folder);
  const btn = (label, attrs, ic = '') => UI.btn(label, { ic, sm: true, attrs });
  for (const p of s.problems || []) {
    let b = '';
    if (/composer\.json needs PHP/.test(p) && s.php_suggest) b = btn('Switch to PHP ' + s.php_suggest, `data-phpswitch="${f}" data-phpto="${esc(s.php_suggest)}"`, 'php');
    else if (/Valet's PHP isn't running/.test(p)) b = btn('Serve with LocalSites', `data-takeover="${f}"`);
    else if (/APP_URL in \.env/.test(p) && s.app_url_fix) b = btn('Use ' + s.app_url_fix, `data-cmd="fixappurl" data-folder="${f}"`);
    else if (/not installed \(node_modules|Composer packages/.test(p)) b = `<button class="btn sm" data-install="${f}" ${s.installing ? 'disabled' : ''}>${s.installing ? SPIN + 'Installing…' : icon.download + 'Install dependencies'}</button>`;
    items.push([p, b]);
  }
  const hs = hcSummary(s);
  if (hs && hs.bad) items.push([`The health check found ${plural(hs.bad, 'problem')}`, btn('See details', 'data-push="logs"')]);
  if (!s.worktree_of) for (const w of S.wtc[s.folder]?.list || []) {
    if (w.missing) items.push([`${w.branch}’s folder is gone`, btn('Clean up', `data-wtprune="${f}"`)]);
    else if (w.merged && w.dirty === 0 && (w.ahead || w.behind)) items.push([`${w.branch} is merged into ${w.base || s.git?.branch || 'the project'}`, btn('Remove', `data-wtremove="${esc(w.id)}"`)]);
  }
  if (!items.length) return '';
  return `<section class="attn" aria-label="Needs attention"><h3>Needs attention</h3>${items.map(([t, b]) => `<div class="attn-i">${icon.alertCircle}<span>${esc(t)}</span>${b}</div>`).join('')}</section>`;
}

/* the places */
function errorsLastHour(text, s) {
  let n = 0, prev = null;
  for (const r of String(text || '').split('\n').filter(l => l.trim())) {
    const x = parseLogLine(r, s.runtime === 'app' ? 'app' : 'apache', prev); prev = x.ts;
    if (x.level === 'error' && (!x.ts || Date.now() - new Date(x.ts) < 3600000)) n++;
  }
  return n;
}
// A project just made keeps showing its install output ("View log" in the new project wizard) until the person switches to errors
const INSTALL_LOG = new Set();
const logKind = (s) => s.installing || INSTALL_LOG.has(s.folder) ? 'site-install' : s.runtime === 'app' ? 'site-app' : 'site-error';
const logKey = (s) => s.folder + logKind(s);
function placeSummary(s, id) {
  const g = S.git[s.folder]?.st, name = s.database || s.env?.database || s.wp_database;
  switch (id) {
    case 'settings': return s.served_by === 'valet' ? 'Served by Valet' : s.runtime === 'none' ? 'Not a website' : s.runtime === 'php' ? `PHP ${s.php} · ${s.web_server === 'nginx' ? 'Nginx' : 'Apache'}` : typeOf(s).label + (s.port ? ` · port ${s.port}` : '');
    case 'database': { if (!name) return 'None yet'; const d = s.db_server === 'mamp' ? null : (S.dbs || []).find(x => x.name === name); return d ? `${name} · ${plural(d.tables, 'table')}` : name; }
    case 'git': return g ? ([g.files?.length ? plural(g.files.length, 'change') : '', g.ahead ? `↑${g.ahead} to push` : '', g.behind ? `↓${g.behind} to pull` : ''].filter(Boolean).join(' · ') || 'Up to date') : '';
    case 'logs': { const t = miniLogAt[logKey(s)]; if (!t) return ''; const n = errorsLastHour(t.text, s); return s.runtime === 'app' ? (n ? plural(n, 'error') + ' in the last hour' : 'No errors') : n ? plural(n, 'error') + ' in the last hour' : 'No errors'; }
    case 'requests': { const l = REQS[s.folder]?.list; if (!l) return ''; const bad = l.filter(x => x.status >= 500 && x.ts > Date.now() - 3600e3).length; return bad ? plural(bad, 'failure') + ' in the last hour' : l.length ? 'Last ' + ago(l[0].ts) : 'None yet'; }
    case 'share': { const live = (S.status?.shares || []).find(x => x.folder === s.folder); return live ? live.url.replace(/^https?:\/\//, '') : 'Off'; }
    case 'worktrees': return plural(wtsOf(mainOf(s).folder).length, 'worktree');
  }
  return '';
}
function gitSmart(s) {
  const st = S.git[s.folder]?.st; if (!st || !s.git) return null;
  if (st.behind > 0) return ['pull', 'Pull', icon.pull];
  if (!st.detached && (st.ahead > 0 || (!st.upstream && st.has_remote))) return ['push', st.upstream ? 'Push' : 'Publish', icon.up];
  if (st.files?.length) return ['commit', 'Commit…', icon.commit];
  return null;
}
function gitSmartBtn(s) {
  const b = gitSmart(s), op = S.git[s.folder]?.op;
  return b ? `<button class="btn sm primary gsmart" data-gsmart="${b[0]}" data-gfolder="${esc(s.folder)}" ${op ? 'disabled' : ''}>${op ? SPIN : b[2]}${b[1]}</button>` : '';
}
function rootBody(s) {
  const rows = placesOf(s).map(id => `<div class="prow"><button class="place" data-push="${id}" id="place-${id}"><span class="place-i t-${id}" aria-hidden="true">${icon[PLACES[id][1]]}</span><span class="place-l">${PLACES[id][0]}</span><span class="place-s">${esc(placeSummary(s, id))}</span><span class="place-c">${icon.chevronR}</span></button></div>`).join('');
  return `${attention(s)}<div class="igroup places" role="list" aria-label="Project places">${rows}</div>`;
}

/* settings: rows read like text ("Label  value ▾") and become the control on click, Enter or focus */
const OVERRIDABLE = new Set(['domain', 'php', 'docroot', 'db_server', 'kind', 'command', 'port', 'env_vars', 'php_ini', 'xdebug', 'web_server']);
function provenance(s, f) {
  if (!s.worktree_of || !OVERRIDABLE.has(f)) return '';
  const p = mainOf(s), own = (s.overrides || []).includes(f) || (s.overridden && !s.per_field);
  return own ? `<span class="prov ov">Overridden</span><button class="lnk" data-wtfield="${f}" data-wtact="reset" title="Follow ${esc(p.name)} again">Reset</button>`
    : `<span class="prov">from ${esc(p.name)}</span><button class="lnk" data-wtfield="${f}" data-wtact="override" title="Use a different value in this worktree only">Override</button>`;
}
function srow(s, { f, label, value, ctl, plain, lock }) {
  const editing = PG.edit === s.folder + '|' + f;
  const lockWhy = s.served_by === 'valet' ? 'managed by Valet' : s.managed_by ? `set in ${s.managed_by}` : '';
  let val;
  if (plain) val = plain;
  else if (lockWhy || lock) val = `<span class="sv locked">${esc(value)}</span><span class="lk" title="${esc(lockWhy || lock)}">${icon.lock}<span>${esc(lockWhy || lock)}</span></span>`;
  else if (editing) val = ctl;
  else val = `<button class="sv" data-edit="${esc(f)}" aria-label="${esc(label)}: ${esc(value)}. Edit"><span>${esc(value || 'Not set')}</span>${icon.caret}</button>`;
  return `<div class="srow ${editing ? 'editing' : ''}"><span class="sl">${esc(label)}</span><div class="sc">${val}${plain || lockWhy || lock ? '' : provenance(s, f)}</div></div>`;
}
function settingsPage(s) {
  const valet = s.served_by === 'valet', php = s.runtime === 'php', app = s.runtime === 'app', f = esc(s.folder);
  const detected = TYPES[s.framework?.kind]?.label || 'Not a website';
  const kinds = [['', `Detected: ${detected}`], ['php', 'PHP'], ['laravel', 'Laravel'], ['wordpress', 'WordPress'], ['static', 'Static HTML'], ['nextjs', 'Next.js'], ['node', 'Node (npm run dev)'], ['command', 'Custom command'], ['docker', 'Docker / any command'], ['other', 'Not a website']];
  const select = (field, opts, cur0) => `<select class="input sm" data-field="${field}" aria-label="${field}">${opts.map(([v, l]) => `<option value="${esc(v)}" ${v === cur0 ? 'selected' : ''}>${esc(l)}</option>`).join('')}</select>`;
  const text = (field, v, ph = '', cls = '') => `<input class="input sm ${cls}" data-field="${field}" value="${esc(v)}" placeholder="${esc(ph)}" spellcheck="false" aria-label="${field}">`;
  const phpOpts = (S.status?.php || []).map(p => [p.version, `PHP ${p.version} (${p.full})`]);
  const mampOpt = mampFound() || s.db_server === 'mamp';
  const iniCount = Object.keys(s.php_ini || {}).length, envCount = Object.keys(s.env_vars || {}).length;
  const sect = (title, rows, cls = '') => rows.filter(Boolean).length ? `<section class="sg ${cls}"><h3>${title}</h3><div class="igroup">${rows.filter(Boolean).join('')}</div></section>` : '';
  const general = [
    srow(s, { f: 'domain', label: 'Address', value: s.domain, ctl: text('domain', s.domain) }),
    srow(s, { f: 'kind', label: 'Type', value: typeOf(s).label, ctl: select('kind', kinds, s.kind || '') }),
  ];
  const phpRows = php ? [
    srow(s, { f: 'php', label: 'Version', value: `PHP ${s.php}`, ctl: select('php', phpOpts, s.php) }),
    valet ? '' : srow(s, { f: 'xdebug', label: 'Xdebug', plain: `${UI.toggle(!!s.xdebug, 'data-field="xdebug"', 'Xdebug')}<span class="note">${s.xdebug ? 'Debugging on port 9003' : 'Off'}</span>${provenance(s, 'xdebug')}` }),
    valet ? '' : srow(s, { f: 'php_ini', label: 'php.ini overrides', plain: `<button class="sv" data-push="ini" id="row-ini"><span>${iniCount ? plural(iniCount, 'override') : 'None'}</span>${icon.chevronR}</button>${provenance(s, 'php_ini')}` }),
    srow(s, { f: 'docroot', label: 'Web root', value: s.docroot || '(project folder)', ctl: text('docroot', s.docroot, '(project folder)') }),
    mampOpt ? srow(s, { f: 'db_server', label: 'Database server', value: s.db_server === 'mamp' ? 'MAMP PRO MySQL' : 'LocalSites MySQL', ctl: select('db_server', [['mamp', 'MAMP PRO MySQL'], ['localsites', 'LocalSites MySQL 8.4']], s.db_server) }) : '',
  ] : [];
  const cmd = s.type === 'command' || s.type === 'docker';
  const serverRows = [
    php && !valet ? srow(s, { f: 'web_server', label: 'Web server', value: s.web_server === 'nginx' ? 'Nginx' : 'Apache', ctl: select('web_server', [['apache', 'Apache (.htaccess works)'], ['nginx', 'Nginx']], s.web_server === 'nginx' ? 'nginx' : 'apache') }) : '',
    php && s.web_server === 'nginx' ? '<p class="note srow-note">Nginx ignores .htaccess files. Pretty URLs fall back to index.php, like Laravel and WordPress expect.</p>' : '',
    cmd ? srow(s, { f: 'command', label: 'Command', value: s.command || '', ctl: text('command', s.command || '', s.type === 'docker' ? 'docker compose up' : 'python manage.py runserver {port}', 'mono') }) : '',
    s.type === 'docker' ? srow(s, { f: 'port', label: 'Port', value: s.port ? String(s.port) : '', ctl: text('port', s.port || '', '8080', 'mono') }) : '',
    cmd ? `<p class="note srow-note">Runs in the project folder. <code>{port}</code> is replaced; <code>PORT</code> is also set. Listen on 127.0.0.1.</p>` : '',
    app ? srow(s, { f: 'devserver', label: 'Dev server', plain: `<span class="note">${s.port ? `127.0.0.1:${s.port}` : 'Port assigned when switched on'}${s.framework?.package_manager ? ` · ${esc(s.framework.package_manager)}` : ''}${s.framework?.node_version ? ` · Node ${esc(s.framework.node_version)}` : ''}</span>` }) : '',
  ];
  const envRows = !valet && s.runtime !== 'none' ? [
    s.env?.file ? srow(s, { f: 'env', label: '.env', plain: `<button class="btn sm ghost" data-openwith="editor" data-folder="${f}" data-file=".env">${icon.key}<span>Open ${esc(baseName(s.env.file))}</span></button>` }) : '',
    php && s.env_file ? srow(s, { f: 'keys', label: 'Keys', plain: `<button class="sv" data-push="keys" id="row-keys"><span>${s.secret_names?.length ? `${s.secret_names.length} protected` : 'In .env, readable by AI agents'}</span>${icon.chevronR}</button>` }) : '',
    app ? srow(s, { f: 'env_vars', label: 'Extra variables', plain: `<button class="btn sm" data-envedit="${f}">${icon.key}<span>Edit${envCount ? ` (${envCount})` : ''}</span></button>${provenance(s, 'env_vars')}` }) : '',
  ] : [];
  const danger = valet ? '<p class="note">Served by Laravel Valet: rename or remove it in Valet.</p>'
    : `<div class="form-row">${UI.btn('Rename…', { ic: 'edit', kind: 'ghost lead', attrs: `data-projrename="${f}"` })}${UI.btn('Hide', { ic: 'eyeOff', kind: 'ghost', attrs: `data-projhide="${f}"`, title: 'Stop listing and serving it; the folder stays' })}
      ${UI.btn('Move to Trash…', { ic: 'trash', kind: 'ghost danger', attrs: `data-projtrash="${f}"` })}</div>`;
  const imported = s.imported_from ? `<p class="note">Was <b>${esc(s.imported_from.name)}</b> in ${s.imported_from.source === 'mamp-pro' ? 'MAMP PRO' : esc(s.imported_from.source)}${s.imported_from.php ? ' · PHP ' + esc(s.imported_from.php) : ''}.</p>` : '';
  const valetBox = valet ? `<div class="callout">${icon.info}<div>Served by <b>Laravel Valet</b> at ${s.valet_down ? esc(s.domain) : `<a data-openurl="${f}">${esc(s.domain)}</a>`}${s.php ? ` with PHP ${esc(s.php)}` : ''}. Valet keeps managing it.
      <div style="margin-top:8px"><button class="btn sm" data-takeover="${f}">${icon.login}Serve with LocalSites instead…</button></div></div></div>` : '';
  const composer = php && s.framework?.php_requirement ? `<p class="note srow-note">composer.json needs PHP <code>${esc(s.framework.php_requirement)}</code>.</p>` : '';
  return `${valetBox}${imported}${sect('General', general)}${sect('PHP', [...phpRows, composer].filter(Boolean))}${sect('Server', serverRows)}${sect('Environment', envRows)}${sect('Danger zone', [danger], 'danger')}`;
}
function iniPage(s) {
  const e = Object.entries(s.php_ini || {});
  return `<section class="sg"><h3>php.ini overrides for this project</h3>${e.length ? e.map(([k, v]) => `<div class="srow"><span class="sl mono">${esc(k)}</span><div class="sc"><code>${esc(v)}</code></div></div>`).join('') : '<p class="note">No overrides. Global defaults are in Settings → PHP.</p>'}
    <div class="form-row" style="margin-top:12px">${UI.btn('Edit overrides…', { ic: 'sliders', attrs: `data-iniedit="${esc(s.folder)}"` })}</div>${provenance(s, 'php_ini') ? `<div class="srow"><span class="sl">Source</span><div class="sc">${provenance(s, 'php_ini')}</div></div>` : ''}</section>`;
}
/* Keys: names from .env and which are protected. Values never come to this page. */
const KEYS = {};
async function keysLoad(folder, force) {
  const k = KEYS[folder] ||= { chosen: new Set() };
  if (!force && Date.now() - (k.at || 0) < 4000) return;
  k.at = Date.now();
  const was = JSON.stringify(k.data), first = !k.data;
  try { k.data = await bridge.call('env.keys', { folder }); k.err = ''; } catch (e) { k.err = e.message; }
  if (first || force) k.chosen = new Set((k.data?.keys || []).filter(x => x.suggested).map(x => x.name));
  if ((was !== JSON.stringify(k.data) || k.err) && cur().sel === folder) renderDetail();
}
async function keysChange(folder, method, params) {
  const r = await act(() => bridge.call(method, { folder, ...params }), 'Keys');
  if (r) { toast(r.log[0]); for (const l of r.log.slice(1)) toast(l, 'warn'); }
  await act(loadSites); await keysLoad(folder, true); renderDetail();
}
async function keyReplace(folder, name) {
  const p = dialog(`<h3>New value for ${esc(name)}</h3><p class="note">Make a new key at the service it belongs to, then paste it here. It goes straight into LocalSites’ encrypted store. Delete the old key there afterwards.</p>
    <input class="input" type="password" id="newKey" aria-label="New value" autocomplete="off" spellcheck="false" style="width:100%">
    <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn ghost" data-dlg="cancel">Cancel</button><button class="btn primary" data-dlg="ok">Replace</button></div>`);
  const input = $('#newKey'); input.focus();
  const v = await p; input.value = ''; // nothing stays in the page
  if (!v) return;
  await keysChange(folder, 'env.replace', { name, new_key: v });
}
function keysPage(s) {
  const k = KEYS[s.folder], d = k?.data;
  if (k?.err) return `<p class="note">${esc(k.err)}</p>`;
  if (!d) return '<p class="note">Loading…</p>';
  if (d.unavailable) return `<p class="note">${esc(d.unavailable)}</p>`;
  if (!d.keys.length) return '<p class="note">There are no values in .env.</p>';
  const row = (x) => x.protected
    ? `<div class="kr"><span class="kr-c">${icon.lock}</span><span class="kr-n" title="${esc(x.name)}">${esc(x.name)}</span><span class="kr-r">${UI.iconBtn('refresh', `Replace ${x.name}`, `data-keynew="${esc(x.name)}"`)}${UI.iconBtn('undo', `Put ${x.name} back in .env`, `data-keyback="${esc(x.name)}"`)}</span></div>`
    : `<label class="kr ${x.reason ? 'off' : ''}"><span class="kr-c"><input type="checkbox" data-keypick="${esc(x.name)}" ${k.chosen.has(x.name) ? 'checked' : ''} ${x.reason ? 'disabled' : ''}></span><span class="kr-n" title="${esc(x.name)}">${esc(x.name)}</span>${x.reason ? `<span class="kr-r note" title="Stays in .env: ${esc(x.reason)}">${esc(x.reason)}</span>` : ''}</label>`;
  const done = d.keys.filter(x => x.protected), rest = d.keys.filter(x => !x.protected), n = rest.filter(x => k.chosen.has(x.name)).length;
  return `<p class="note" style="margin-top:0">AI agents can open .env. A protected key leaves that file, and LocalSites gives it only to the running site. If a page tries to show it, visitors see ****.</p>
    ${done.length ? `<div class="st">Protected</div><div class="igroup env-keys">${done.map(row).join('')}</div>` : ''}
    ${rest.length ? `<div class="st">In .env</div><div class="igroup env-keys">${rest.map(row).join('')}</div>
    <div class="form-row" style="margin-top:12px"><button class="btn sm primary" data-keyprotect="${esc(s.folder)}" ${n ? '' : 'disabled'}>${icon.lock}${n ? `Protect ${plural(n, 'key')}` : 'Protect'}</button></div>` : ''}
    ${d.config_cache && n ? '<p class="note">Laravel’s config cache holds the same keys. It is cleared too.</p>' : ''}
    <p class="note">Commands such as <code>php artisan</code> don’t get protected keys. Leave out keys a page is meant to show, such as Stripe’s publishable key. Code written on purpose to leak a key still can. Replace any key an AI chat has already seen.</p>`;
}
function logsPage(s) {
  const app = s.runtime === 'app', k = logKey(s);
  const inst = k === s.folder + 'site-install';
  return `<div class="st">${app ? 'Dev server output' : inst ? 'Install output' : 'Recent errors'}<span class="spacer"></span>${INSTALL_LOG.has(s.folder) && !s.installing ? `<button class="btn ghost sm" data-instlog="off:${esc(s.folder)}">Show errors</button>` : ''}<button class="btn ghost sm" data-projlog="${esc(s.folder)}">${icon.logs}All logs</button></div>
    <div class="ml" id="miniLog">${miniLogHTML(miniLogAt[k]?.text, s)}</div>
    ${s.runtime !== 'none' ? `<div class="st">Health check<span class="spacer"></span><button class="btn ghost sm" data-check="${esc(s.folder)}" ${s.enabled ? '' : 'disabled'}>${icon.doctor}Run</button></div>
    <div id="siteChecks">${S.checks[s.folder] ? checksTable(S.checks[s.folder], false) : '<p class="note" style="margin:0">Tests DNS, the server, the database connection and HTTPS, like a browser would.</p>'}</div>` : ''}`;
}
/* Requests: what the project was asked for, read from the access log its web server already keeps. Nothing new is
   recorded: no headers, cookies or bodies. Values in addresses are hidden, they can hold tokens. */
const REQS = {};
function parseRequest(line) {
  const m = line.match(/^\S+ \S+ \S+ \[(\d\d)\/(\w{3})\/(\d{4}):(\d\d:\d\d:\d\d) ([+-]\d\d)(\d\d)\] "([A-Z]+) (.+?)(?: HTTP\/[\d.]+)?" (\d{3}) .*?(?: (\d+)| rt=([\d.]+))?$/);
  if (!m) return null;
  const month = String(MON[m[2]] + 1).padStart(2, '0');
  return { ts: Date.parse(`${m[3]}-${month}-${m[1]}T${m[4]}${m[5]}:${m[6]}`), method: m[7], path: m[8], status: +m[9], ms: m[10] ? m[10] / 1000 : m[11] ? m[11] * 1000 : null };
}
const hideValues = (path) => path.replace(/([?&][^=&]*)=[^&]*/g, '$1=…');
const tookText = (ms) => ms == null ? '' : ms < 1000 ? `${Math.max(1, Math.round(ms))} ms` : `${(ms / 1000).toFixed(1)} s`;
function requestsEnsure(s) {
  if (!placesOf(s).includes('requests') || Date.now() - (REQS[s.folder]?.at || 0) < 4000) return;
  const q = REQS[s.folder] ||= {}; q.at = Date.now();
  act(async () => {
    const r = await bridge.call('logs', { kind: 'site-access', folder: s.folder, lines: 200 });
    if (r.text === q.text) return;
    q.text = r.text; q.list = String(r.text || '').split('\n').map(parseRequest).filter(Boolean).reverse();
    if (cur().sel === s.folder) renderDetail();
  });
}
function requestsPage(s) {
  const list = REQS[s.folder]?.list;
  if (!list) return '<p class="note">Loading…</p>';
  if (!list.length) return `<p class="note">No requests yet. ${s.enabled ? 'Open the site and they show up here.' : 'Switch the project on and open it.'}</p>`;
  return `<div class="rq-list">${list.slice(0, 100).map(x => { const again = x.method === 'GET' && s.enabled && x.path[0] === '/' && !x.path.includes('[secret '), shown = hideValues(x.path);
    return `<${again ? `button data-reqopen="${esc(x.path)}"` : 'div'} class="rq" title="${esc(`${x.method} ${shown}\n${new Date(x.ts).toLocaleString()}${again ? '\nClick to open it again' : ''}`)}"><span class="rq-s ${x.status >= 500 ? 'bad' : x.status >= 400 ? 'warn' : ''}">${x.status}</span><span class="rq-m">${esc(x.method)}</span><span class="rq-p">${esc(shown)}</span><span class="rq-t">${tookText(x.ms)}</span></${again ? 'button' : 'div'}>`; }).join('')}</div>
    <p class="note">Newest first, from the web server’s own log on this ${isMac ? 'Mac' : 'computer'}. Values in addresses are hidden.</p>`;
}
function worktreesPage(s) {
  const p = mainOf(s), list = [p, ...wtsOf(p.folder)];
  const rows = list.map(w => { const st = w === p ? null : wtState(w);
    return `<button class="wtrow ${w.folder === s.folder ? 'cur' : ''}" data-wtgo="${esc(w.folder)}"><span class="dot ${w.enabled ? 'on' : 'off'}"></span><span class="wl">${esc(w === p ? (p.git?.branch || 'main') : wtLabel(w))}</span><span class="note">${w === p ? 'the project' : st && !st.error ? `↑${st.ahead} ↓${st.behind}${st.dirty ? ` ●${st.dirty}` : ''}` : ''}</span>${icon.chevronR}</button>`; }).join('');
  return `${wtLine(s)}${wtHints(s)}<div class="wtlist">${rows}</div><div class="form-row" style="margin-top:12px">${UI.btn('New worktree…', { ic: 'plus', attrs: `data-wtnew="${esc(p.folder)}"` })}
    ${s.worktree_of ? UI.btn('Remove this worktree…', { ic: 'trash', kind: 'ghost danger', attrs: `data-wtremove="${esc(s.folder)}"` }) : ''}</div>`;
}
function diffPage(s, file) {
  const g = S.git[s.folder] || {}, d = g.diff && g.diff.file === file ? g.diff : null;
  if (!d || (!d.text && !d.err && d.loading !== false)) return '<p class="note">Loading…</p>';
  if (d.err) return `<p class="note">${esc(d.err)}</p>`;
  if (!d.text) return '<p class="note">No changes to show.</p>';
  return `<div class="dfile">${esc(file)}</div><pre class="diff" tabindex="0" aria-label="Changes in ${esc(file)}">${d.text.split('\n').map(l => `<span class="dl ${l.startsWith('+') && !l.startsWith('+++') ? 'add' : l.startsWith('-') && !l.startsWith('---') ? 'del' : l.startsWith('@@') ? 'hunk' : ''}">${esc(l)}\n</span>`).join('')}</pre>${d.truncated ? '<p class="note">Shortened: the file has more changes than fit here.</p>' : ''}`;
}
async function diffLoad(folder, file) {
  const g = S.git[folder] ||= {};
  if (g.diff?.file === file) return;
  g.diff = { file, loading: true };
  try { Object.assign(g.diff, await bridge.call('git.diff', { folder, file })); } catch (e) { g.diff.err = e.message; }
  g.diff.loading = false;
  if (cur().sel === folder) renderDetail();
}
function pageHTML(s, fr) {
  switch (fr.page) {
    case 'settings': return settingsPage(s);
    case 'ini': return iniPage(s);
    case 'keys': keysLoad(s.folder); return keysPage(s);
    case 'database': return projectDB(s);
    case 'git': return gitPane(s);
    case 'diff': diffLoad(s.folder, fr.arg); return diffPage(s, fr.arg);
    case 'logs': return logsPage(s);
    case 'requests': return requestsPage(s);
    case 'share': return sharePane(s);
    case 'worktrees': return worktreesPage(s);
  }
  return '';
}

/* the pane itself */
let detailOpen = false, miniLogAt = {};
function miniLogEnsure(s) {
  if (s.served_by === 'valet') return;
  const kind = logKind(s), k = s.folder + kind;
  if (miniLogAt[k] && Date.now() - miniLogAt[k].at < 4000) return;
  miniLogAt[k] = { at: Date.now(), text: miniLogAt[k]?.text };
  act(async () => {
    const r = await bridge.call('logs', { kind, folder: s.folder, lines: 60 });
    const text = r.text || (s.runtime === 'app' ? 'No output yet.' : 'No errors logged.'), was = miniLogAt[k]?.text;
    miniLogAt[k] = { at: Date.now(), text };
    if (was !== text && cur().sel === s.folder) renderDetail();
  });
}
function renderDetail() {
  const d = $('#detail'), t = cur();
  const s = t.view === 'projects' && t.sel ? site(t.sel) : null;
  if (!!s !== detailOpen) { // animate only when the panel opens or closes
    detailOpen = !!s;
    if (s) { d.classList.add('entering'); setTimeout(() => d.classList.remove('entering'), 220); }
  }
  d.classList.toggle('open', !!s);
  $('.pm').classList.toggle('has-detail', !!s);
  if (!s) { d.innerHTML = ''; d._html = null; PG.own = ''; PG.stack = []; PG.edit = null; return; }
  const own = mainOf(s).folder;
  if (PG.own !== own) { PG.own = own; PG.stack = []; PG.edit = null; PG.dir = 0; } // a project opens on its root; another worktree keeps the place
  if (PG.edit && !PG.edit.startsWith(s.folder + '|')) PG.edit = null;
  if (mainOf(s).git && (s.worktree_of || wtsOf(s.folder).length)) wtEnsure(mainOf(s).folder);
  if (s.git) gitEnsure(s.folder);
  autoCheck(s.folder);
  miniLogEnsure(s);
  requestsEnsure(s);
  let fr = pgTop();
  if (fr && PLACES[fr.page] && !placesOf(s).includes(fr.page)) { PG.stack = []; fr = null; }
  const ae = document.activeElement;
  if (ae && d.contains(ae) && (ae.id === 'gitMsg' || ae.matches?.('input[data-field], select[data-field]'))) return; // never pull a field out from under the typing
  const cls = PG.dir > 0 ? 'pg-in' : PG.dir < 0 ? 'pg-back' : '';
  const keep = !cls && ae && d.contains(ae) && ae.matches?.('[data-push]') ? focusKey(ae) : null; // a background refresh keeps keyboard focus where it was
  const changed = setHTML(d, `<div class="pgwrap">${fr ? subHeader(s, fr) : rootHeader(s)}<div class="db" data-page="${fr ? esc(fr.page) : 'root'}">${fr ? pageHTML(s, fr) : rootBody(s)}</div></div>`);
  if (!changed) return;
  PG.dir = 0;
  if (cls) $('#detail .pgwrap')?.classList.add(cls);
  const db = $('#detail .db');
  if (PG.restore) {
    const r = PG.restore; PG.restore = null;
    if (db) db.scrollTop = r.scroll;
    const el = [...d.querySelectorAll('[data-push]')].find(x => focusKey(x) === r.focus);
    if (el) el.focus({ preventScroll: true });
  } else if (keep) {
    const el = [...d.querySelectorAll('[data-push]')].find(x => focusKey(x) === keep);
    if (el) el.focus({ preventScroll: true });
  }
  if (PG.focusField) { const f = PG.focusField; PG.focusField = ''; const el = d.querySelector(`[data-field="${f}"]`); if (el) { el.focus(); if (el.select) el.select(); } }
  if (cls) setTimeout(() => $('#detail .pgwrap')?.classList.remove('pg-in', 'pg-back'), 260);
}
// Recent log lines in a project's panel: newest last, one per row with time and level, repeats folded,
// paths shortened to the project (./) or your home folder (~)
// The first place in the project that a message names ("… in /sites/shop/a.php:12", "… on line 12").
function failingLine(msg, s) {
  const i = msg.indexOf(s.path + '/');
  const m = i < 0 ? null : msg.slice(i + s.path.length + 1).match(/^([^:\n()'"]+?\.\w+)(?: on line |:|\()(\d+)/);
  return m && { file: m[1], line: +m[2] };
}
function miniLogHTML(text, s) {
  if (text === undefined) return '<p class="note ml-empty">Loading…</p>';
  const raw = String(text).split('\n').filter(l => l.trim());
  if (!raw.length || /^No (errors logged|output yet)/.test(raw[0])) return `<p class="note ml-empty">${esc(raw[0] || 'Nothing logged yet.')}</p>`;
  const short = (m) => m.split(s.path + '/').join('./').replace(/\/(Users|home)\/[^/\s]+\//g, '~/');
  let prev = null; const rows = [];
  for (const r of raw) {
    const x = parseLogLine(r, s.runtime === 'app' ? 'app' : 'apache', prev); prev = x.ts;
    const key = x.level + '|' + lsTemplate(x.message), last = rows[rows.length - 1];
    if (last && last.key === key) { last.n++; last.x = x; continue; }
    rows.push({ key, x, n: 1 });
  }
  const today = new Date().toDateString();
  return rows.slice(-8).map(({ x, n }) => { const d = x.ts ? new Date(x.ts) : null;
    const when = d ? (d.toDateString() === today ? lsClock(d).slice(0, 8) : d.toLocaleDateString([], { day: 'numeric', month: 'short' })) : ''; // 24 hours, as in Logs
    const full = short(x.message), msg = full.replace(/^AH\d{5}: /, ''); // Apache's message codes only on hover
    const at = failingLine(x.message, s), [tag, end] = at ? [`button data-openwith="editor" data-folder="${esc(s.folder)}" data-file="${esc(at.file)}" data-line="${at.line}"`, 'button'] : ['span', 'span'];
    return `<div class="ml-row lv-${x.level}"><span class="ml-t">${esc(when)}</span><span class="ml-lv">${{ error: 'ERR', warn: 'WRN', info: 'INF', debug: 'DBG' }[x.level]}</span><${tag} class="ml-m" title="${esc(full)}${at ? `\nClick to open ${esc(at.file)} at line ${at.line}` : ''}">${esc(msg)}${n > 1 ? `<span class="ml-n">×${n}</span>` : ''}</${end}></div>`; }).join('');
}
// The database a project uses: its own, the one named in .env, or WordPress' wp-config.php
function projectDB(s) {
  const name = s.database || s.env?.database || s.wp_database;
  const from = s.database ? 'its own database' : s.env?.database ? `from ${baseName(s.env.file)}` : s.wp_database ? 'from wp-config.php' : '';
  if (!name) return `<div class="st">Database</div><p class="note pdb-none">No database named in .env or wp-config.php.</p>${UI.btn('New database', { ic: 'plus', kind: 'ghost lead', attrs: 'data-cmd="newdb"' })}`;
  const mamp = s.db_server === 'mamp';
  if (!mamp && S.dbs === null && !dbsInFlight) loadDBs().then(() => renderDetail());
  const d = !mamp ? (S.dbs || []).find(x => x.name === name) : null, missing = !mamp && S.dbs && !d;
  const facts = d ? `${plural(d.tables, 'table')} · ${d.size_mb.toFixed(1)} MB${d.owner ? ` · login <code>${esc(d.owner)}</code>` : ''}` : mamp ? 'on MAMP PRO MySQL (read-only here)' : missing ? 'not in LocalSites MySQL yet' : '';
  const open = mamp ? `data-dbmamp="${esc(name)}"` : missing ? 'disabled' : `data-dbopen="${esc(name)}"`;
  return `<div class="st">Database</div>
    <div class="pdb"><button class="pdb-main" ${open} title="${missing ? 'Copy it from MAMP PRO in Import first' : 'Open in the data browser'}"><span class="pdb-ic">${icon.db}</span>
      <span class="pdb-t"><span class="pdb-n">${esc(name)}</span><span class="note">${esc(from)}${facts ? ' · ' : ''}${facts}</span></span>${missing ? '' : icon.chevronR}</button>
      <div class="pdb-acts">${missing ? UI.btn('Copy from MAMP PRO', { ic: 'import', kind: 'ghost', attrs: 'data-view="import"' })
        : !mamp ? `${d?.owner ? UI.btn('Connect', { ic: 'plugZap', kind: 'ghost', attrs: `data-mysqlconnect="${esc(name)}"`, title: 'Settings for .env and other apps' }) : ''}${UI.btn('Backups', { ic: 'backup', kind: 'ghost', attrs: `data-dbbackups="${esc(name)}"` })}` : ''}</div></div>`;
}
/* --- worktrees inside a project --- */
// worktree.status for a project, cached for 20 seconds (it runs git)
function wtEnsure(parent, force = false) {
  const c = S.wtc[parent] ||= {};
  if (c.busy || (!force && c.at && Date.now() - c.at < 20000)) return;
  c.busy = true;
  bridge.call('worktree.status', { folder: parent }).then(l => { c.list = l || []; c.err = ''; }).catch(e => { c.err = e.message; })
    .finally(() => { c.busy = false; c.at = Date.now(); const t = cur().sel && site(cur().sel); if (t && mainOf(t).folder === parent) renderDetail(); });
}
const wtState = (w) => (S.wtc[mainOf(w).folder]?.list || []).find(x => x.id === w.folder);
function wtSwitcher(s) {
  const p = mainOf(s);
  if (!p.git || p.worktree_of) return '';
  const wts = wtsOf(p.folder);
  const btn = (x, label) => `<button data-proj="${esc(x.folder)}" class="${x.folder === s.folder ? 'on' : ''}" role="tab" aria-selected="${x.folder === s.folder}" title="${esc(x.folder === p.folder ? 'The project itself' : 'Worktree ' + label)}">${x.folder === p.folder ? '' : `<span class="dot ${x.enabled ? 'on' : 'off'}"></span>`}<span class="bn">${esc(label)}</span></button>`;
  return `<div class="wtbar"><div class="seg wtseg" role="tablist" aria-label="Branch">${btn(p, p.git.branch || 'main')}${wts.map(w => btn(w, wtLabel(w))).join('')}
    <button data-wtnew="${esc(p.folder)}" title="New worktree (B)">${icon.plus}New</button></div></div>`;
}
function wtMenu() {
  const s = cur().sel && site(cur().sel), anchor = $('#detail .wtseg');
  if (!s || !anchor) return;
  const p = mainOf(s);
  menuAt(anchor, [p, ...wtsOf(p.folder)].map(x => `<button data-wtgo="${esc(x.folder)}" class="${x.folder === s.folder ? 'cur' : ''}">${x.folder === s.folder ? icon.check : icon.branch}<span>${esc(x.folder === p.folder ? p.git?.branch || p.name : wtLabel(x))}</span></button>`).join('')
    + `<hr><button data-wtnew="${esc(p.folder)}">${icon.plus}<span>New worktree…</span></button>`, 'fmenu');
}
// One line on a worktree's page: whose settings it uses, and how far it is from the project's branch
function wtLine(s) {
  if (!s.worktree_of) return '';
  const p = mainOf(s), st = wtState(s), editing = S.wtEdit.has(s.folder);
  const dbn = s.database || s.env?.database || s.wp_database;
  const facts = [s.runtime === 'php' ? `PHP ${s.php}` : '', s.runtime === 'php' ? `web root ${s.docroot || 'project folder'}` : '', dbn ? `database ${dbn}` : ''].filter(Boolean).join(' · ');
  const settings = s.overridden ? `<div class="wtline"><span>Has its own settings${facts ? ': ' + esc(facts) : ''}</span>${UI.btn(`Use ${p.name}’s settings again`, { kind: 'ghost', attrs: `data-wtreset="${esc(s.folder)}"` })}</div>`
    : `<div class="wtline"><span>Uses ${esc(p.name)}’s settings${facts ? ': ' + esc(facts) : ''}</span>${UI.btn(editing ? 'Cancel' : 'Override', { kind: 'ghost', attrs: `data-wtoverride="${esc(s.folder)}"` })}</div>`;
  const sync = st && !st.error ? `<div class="wtline note">ahead ${st.ahead} · behind ${st.behind}${st.base ? ' vs ' + esc(st.base) : ''} · ${st.dirty} uncommitted</div>` : '';
  return settings + sync;
}
// Gentle hints on the project page: merged branches and worktrees whose folder is gone
function wtHints(s) {
  if (s.worktree_of) return '';
  const list = S.wtc[s.folder]?.list || [];
  return list.map(w => {
    if (w.missing) return `<div class="callout">${icon.info}<div>${esc(w.branch)}’s folder is gone. Clean up? ${UI.btn('Clean up', { attrs: `data-wtprune="${esc(s.folder)}"` })}</div></div>`;
    if (w.merged && w.dirty === 0 && (w.ahead || w.behind)) return `<div class="callout">${icon.info}<div>${esc(w.branch)} is merged into ${esc(w.base || s.git?.branch || 'the project')}. Remove it? ${UI.btn('Remove', { attrs: `data-wtremove="${esc(w.id)}"` })}</div></div>`;
    return '';
  }).join('');
}

const closeDlg = () => $('#keysOverlay').classList.remove('open');
const SPIN = '<span class="spinner" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i></span>';
// New worktree: pick or type a branch, see the address, choose what to copy, watch it get ready
async function newWorktree(folder, prefill = '') {
  const p = mainOf(site(folder));
  if (!p) return;
  const [br] = await Promise.all([act(() => bridge.call('worktree.branches', { folder: p.folder }), 'New worktree'), act(loadDBs)]);
  if (!br) return;
  const byName = new Map();
  for (const b of br.branches || []) { // one entry per branch name; a local branch wins over its remote copy
    const o = byName.get(b.name);
    if (!o || (o.remote && !b.remote)) byName.set(b.name, { ...b, worktree: b.worktree || o?.worktree || '' });
    else if (b.worktree && !o.worktree) o.worktree = b.worktree;
  }
  const opts = [...byName.values()], locals = opts.filter(b => !b.remote);
  const dbn = p.database || p.env?.database || p.wp_database;
  const hasDB = !!dbn && p.db_server !== 'mamp' && ((S.dbs || []).some(d => d.name === dbn) || (S.pgdbs || []).some(d => d.name === dbn));
  const ghost = p.git?.host || '', onGitHub = ghost === 'github.com' || !!ghost && !ghost.includes('.'); // an SSH alias counts as GitHub, as in the service
  let prs = null; // the open pull requests, once asked for
  const token = String(Date.now());
  const done = dialog(`<h3>New worktree</h3><p class="note">Check a branch${onGitHub ? ' or pull request' : ''} out into its own folder and address, next to ${esc(p.name)}.</p>
    <div id="wtForm">
      <label class="c-field"><span>Branch</span><input class="input" id="wtBranch" style="width:100%" placeholder="feature/login" spellcheck="false" autocomplete="off" aria-label="Branch"></label>
      <div class="wt-list" id="wtList"></div>
      ${onGitHub ? `<button class="wt-opt" id="wtPRs">${icon.merge}<span>Pull requests…</span></button>` : ''}
      <div class="note wt-new" id="wtNewBox" hidden>New branch from <select class="input sm" id="wtBase" aria-label="Start from">${locals.filter(b => !b.pull_request).map(b => `<option value="${esc(b.name)}" ${b.current || b.name === br.current ? 'selected' : ''}>${esc(b.name)}</option>`).join('')}</select></div>
      <p class="note" style="margin:8px 0">Address <code id="wtAddr"></code></p>
      <p class="note" id="wtWhose" hidden></p>
      <div id="wtOnBox" hidden><label class="form-row note"><input type="checkbox" id="wtOn"> Switch it on</label></div>
      <label class="form-row note"><input type="checkbox" id="wtEnv" ${p.env ? 'checked' : 'disabled'}> Copy .env${p.env ? '' : ' (this project has none)'}</label>
      <label class="form-row note"><input type="checkbox" id="wtInstall" checked> Install dependencies</label>
      ${hasDB ? `<div class="note" style="margin-top:8px">Database</div>
        <label class="form-row note"><input type="radio" name="wtdb" value="share" checked> Share ${esc(dbn)}</label>
        <label class="form-row note"><input type="radio" name="wtdb" value="copy"> Copy it as a new database</label>` : ''}
      <p class="note wt-err" id="wtErr" role="alert" hidden></p>
      <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn ghost" data-dlg="cancel">Cancel</button><button class="btn primary" id="wtCreate">Create</button></div>
    </div>`);
  const box = $('#keysDialog'); box.dataset.wt = token;
  const inp = $('#wtBranch'), list = $('#wtList'), err = $('#wtErr'), q = (id) => document.getElementById(id);
  const current = () => byName.get(inp.value.trim());
  const prNo = () => onGitHub ? +((prs ? /^#?(\d{1,9})$/ : /^#(\d{1,9})$/).exec(inp.value.trim())?.[1] || 0) : 0; // with the list open, 12 means #12
  let chosen = 0, usual = [!!p.env, true]; // the boxes as the person left them for a branch
  // A pull request from a fork (or one we know nothing about) starts with every box empty
  const updPR = () => {
    const n = prNo(), pr = prs?.find(x => x.number === n), own = pr?.isCrossRepository === false;
    if (n !== chosen || q('wtWhose').dataset.own !== String(own)) {
      if (!chosen) usual = [q('wtEnv').checked, q('wtInstall').checked];
      chosen = n; q('wtWhose').dataset.own = own;
      [q('wtEnv').checked, q('wtInstall').checked] = n ? [!!p.env && own, own] : usual; q('wtOn').checked = own && p.enabled;
    }
    q('wtOnBox').hidden = !n;
    q('wtWhose').hidden = !n || own;
    q('wtWhose').textContent = `${pr?.isCrossRepository ? `From a fork by ${pr.author?.login || 'someone else'}.` : 'LocalSites doesn’t know who wrote this.'} Read the changes before you switch it on: code that runs can read your files.`;
  };
  const upd = () => {
    const v = inp.value.trim(), m = current(), low = v.toLowerCase(), n = prNo();
    updPR();
    if (n || prs && (!v || /^#?\d*$/.test(v))) {
      const shownPRs = n && prs?.some(x => x.number === n) ? [] : (prs || []).filter(x => `#${x.number}`.startsWith(v && '#' + v.replace('#', ''))).slice(0, 50);
      list.innerHTML = shownPRs.map(x => { const open = byName.get(`pr-${x.number}`)?.worktree; return `<button class="wt-opt" data-wtpick="#${x.number}" ${open ? 'disabled' : ''}>${icon.merge}<span title="${esc(x.title)}">#${x.number} ${esc(x.title)}</span><span class="note">${open ? 'already open' : x.isCrossRepository ? 'fork' : x.isDraft ? 'draft' : ''}</span></button>`; }).join('');
      q('wtNewBox').hidden = true;
      q('wtAddr').textContent = `https://${n ? `pr-${n}` : 'pr-<number>'}.${p.domain}`;
      err.hidden = true;
      return;
    }
    const shown = opts.filter(b => !low || b.name.toLowerCase().includes(low)).slice(0, 8);
    list.innerHTML = v && m && !m.worktree && shown.length === 1 ? '' : shown.map(b => `<button class="wt-opt" data-wtpick="${esc(b.name)}" ${b.worktree ? 'disabled' : ''}>${icon.branch}<span>${esc(b.name)}</span><span class="note">${b.worktree ? 'already open' : b.remote ? 'remote' : b.current ? 'current' : ''}</span></button>`).join('');
    q('wtNewBox').hidden = !v || !!m;
    q('wtAddr').textContent = v ? `https://${wtSlug(v)}.${p.domain}` : `https://<branch>.${p.domain}`;
    err.hidden = true;
  };
  inp.oninput = upd;
  if (prefill) { inp.value = prefill; upd(); }
  inp.onkeydown = (e) => { if (e.key === 'Enter') { e.preventDefault(); create(); } };
  list.onclick = (e) => { const b = e.target.closest('[data-wtpick]'); if (b && !b.disabled) { inp.value = b.dataset.wtpick; upd(); inp.focus(); } };
  upd();
  const fail = (m) => { err.textContent = m; err.hidden = false; };
  if (onGitHub) q('wtPRs').onclick = async (e) => {
    const b = e.currentTarget, typed = inp.value; b.disabled = true;
    const r = await bridge.call('git.pull_requests', { folder: p.folder }).catch(x => ({ problem: x.message }));
    if (box.dataset.wt !== token || !b.isConnected) return;
    b.disabled = false;
    if (r.problem) return fail(`${r.problem}. You can also type a pull request’s number, such as #12.`);
    if (!r.pull_requests?.length) return fail('There are no open pull requests.');
    prs = r.pull_requests; b.remove(); if (inp.value === typed) inp.value = ''; upd(); inp.focus();
  };
  q('wtCreate').onclick = () => create();

  async function create() {
    const n = prNo(), m = n ? byName.get(`pr-${n}`) : current(), name = n ? `Pull request #${n}` : inp.value.trim();
    if (!name) return fail('Type a branch name.');
    if (!n && name.startsWith('#')) return fail('Type a pull request’s number, such as #12.');
    if (m?.worktree) return fail(`${name} is already open as a worktree.`);
    const env = q('wtEnv').checked, install = q('wtInstall').checked, db = document.querySelector('input[name="wtdb"]:checked')?.value || 'share';
    const params = { folder: p.folder, branch: m ? m.ref : name, copy_env: env, install, database: db };
    if (n) { delete params.branch; params.pr = n; params.enabled = q('wtOn').checked; }
    else if (!m) params.base = q('wtBase').value;
    const plan = [['worktree', 'Creating worktree'], ...(env ? [['env', 'Copying .env']] : []), ...(db === 'copy' ? [['database', 'Copying database']] : []), ...(install ? [['install', 'Installing packages']] : []), ['start', 'Starting'], ['ready', 'Ready']];
    const st = Object.fromEntries(plan.map(([id]) => [id, { s: 'wait', d: '' }]));
    const live = () => box.dataset.wt === token && $('#keysOverlay').classList.contains('open');
    let foot = `<button class="btn ghost" data-dlg="cancel">Close</button>`;
    const draw = (head = n ? `Opening pull request #${n}` : `Creating ${name}`) => {
      if (!live()) return;
      box.innerHTML = `<h3>${esc(head)}</h3><ul class="wt-steps">${plan.map(([id, label]) => { const x = st[id];
        return `<li class="${x.s}"><span class="wt-ic">${x.s === 'run' ? SPIN : x.s === 'done' ? icon.check : x.s === 'warn' ? icon.alertCircle : x.s === 'skip' ? '–' : ''}</span><span>${esc(label)}${x.d ? `<span class="note"> · ${esc(x.d)}</span>` : ''}</span></li>`; }).join('')}</ul>
        <p class="note">You can close this. It keeps working.</p><div class="form-row" style="justify-content:flex-end;margin-top:16px">${foot}</div>`;
      box.querySelectorAll('[data-dlg]').forEach(b => { b.onclick = closeDlg; });
      box.querySelector('[data-wtopen]')?.addEventListener('click', (e) => { closeDlg(); openWeb(e.currentTarget.dataset.wtopen); });
    };
    await longOp(`Creating worktree ${name}`, async () => {
    st.worktree.s = 'run'; draw();
    let res;
    try { res = await bridge.call('worktree.add', params); } catch (e) {
      if (live()) { st.worktree = { s: 'warn', d: e.message }; draw('Could not create the worktree'); return null; }
      return { text: 'New worktree: ' + e.message, kind: 'err' };
    }
    S.wtc = {}; S.wtOpen.add(p.folder); saveUI();
    for (const x of res.steps || []) {
      if (!st[x.step]) continue;
      st[x.step] = { s: x.ok ? 'done' : /^skipped|nothing to install/.test(x.detail) ? 'skip' : 'warn', d: x.step === 'worktree' ? '' : x.detail };
    }
    st.start.s = 'run'; draw();
    let w = null;
    const sawInstall = st.install?.s === 'done'; // the install started in the background
    for (let i = 0; i < 600; i++) {
      await act(loadSites); w = site(res.folder);
      const installing = !!w?.installing;
      if (sawInstall) st.install.s = installing ? 'run' : 'done';
      if (w?.enabled) st.start = { s: 'done', d: '' };
      else if (w) st.start = { s: 'skip', d: n ? 'off until you switch it on' : `off, like ${p.name}` };
      if (w && !installing) break;
      draw(); await new Promise(r => setTimeout(r, 1000));
    }
    let on = !!w?.enabled && !!w.url;
    if (on) {
      st.ready.s = 'run'; draw();
      on = !!(await bridge.call('sites.ready', { folder: res.folder, timeout_ms: 20000 }).catch(() => null))?.ready;
    }
    st.ready = { s: on ? 'done' : 'skip', d: on ? '' : w?.enabled ? 'not answering yet' : `switch it on to open it` };
    foot = `<button class="btn ghost" data-dlg="cancel">Done</button>${on ? `<button class="btn primary" data-wtopen="${esc(w.url)}">Open ${esc(w.url)}</button>` : ''}`;
    draw(`${name} is ready`);
    await refresh();
    return live() ? null : { text: `${name} is ready`, action: on ? { label: 'Open', attrs: `data-openurl="${esc(res.folder)}"` } : null };
    });
  }
  return done;
}

/* ------------------------------------------------------- New project wizard */
// Step 1: where does the project come from? Step 2: what that needs. Step 3: the steps the service takes
// (projects.new_status). Closing the dialog keeps the work going as an ordinary progress toast.
const NP_KINDS = [['laravel', 'Laravel'], ['wordpress', 'WordPress'], ['nextjs', 'Next.js'], ['php', 'PHP'], ['static', 'Static HTML']];
const NP_PHP_MIN = { laravel: [8, 2], wordpress: [7, 4] };
const NP_CHOICES = [
  ['new', 'plus', 'New project', 'Laravel, WordPress, Next.js, PHP or plain HTML.'],
  ['git', 'branch', 'From Git', 'Clone a repository.'],
  ['folder', 'folder', `A folder on this ${OS_NAME}`, 'Add a project that already exists.'],
  ['import', 'import', 'Import from MAMP or Valet', 'Bring projects and databases over.'],
];
const NP_URL = /^(https:\/\/[^\s/]+\/\S+|ssh:\/\/\S+|[\w.-]+@[\w.-]+:\S+|\/\S+)$/;
let NP = null;
const npFresh = () => ({ open: true, step: 1, choice: 'new', kind: 'laravel', name: '', php: '', phpTouched: false, db: true, dbTouched: false,
  wpUser: 'admin', wpEmail: '', root: 0, gitUrl: '', branch: '', probe: null, probing: false, folder: '', job: null, jobId: '', err: '', busy: false });
const npRoots = () => { const st = S.status; return st?.roots?.length ? st.roots : [{ path: st?.sites_root || '', label: 'localhost' }]; };
const npRootOK = () => npRoots().map((r, i) => [r, i]).filter(([r]) => r.layout !== 'groups');
const npTilde = (p) => String(p || '').replace(/^\/(?:Users|home)\/[^/]+/, '~');
const npTLD = () => S.settings?.tld || (S.sites[0]?.domain || '').split('.').pop() || 'test';
const npVer = (v) => String(v).split('.').map(Number);
function npDefaultPHP(kind) {
  const min = NP_PHP_MIN[kind] || [0, 0];
  const ok = (S.status?.php || []).map(p => p.version).filter(v => { const [a, b] = npVer(v); return a > min[0] || a === min[0] && b >= min[1]; });
  ok.sort((x, y) => { const a = npVer(x), b = npVer(y); return b[0] - a[0] || b[1] - a[1]; });
  return ok[0] || '';
}
const npUsesPHP = (n) => n.choice === 'new' && ['laravel', 'wordpress', 'php'].includes(n.kind);
function npKind(kind) { // the type changed: what was not typed by hand follows it
  NP.kind = kind;
  if (!NP.phpTouched) NP.php = npDefaultPHP(kind);
  if (!NP.dbTouched) NP.db = kind === 'laravel' || kind === 'wordpress';
}
function npName() { return NP.choice === 'git' ? (NP.name || npRepoName(NP.gitUrl)) : NP.choice === 'folder' ? (NP.name || NP.folder.split('/').filter(Boolean).pop() || '') : NP.name; }
const npRepoName = (u) => String(u || '').trim().replace(/\/+$/, '').replace(/\.git$/, '').split(/[/:]/).pop();
function npNameProblem() {
  const n = npName().trim();
  if (!n || NP.choice === 'folder') return { err: '' };
  if (NP.choice === 'new' && NP.kind === 'nextjs' && !/^[a-z0-9][a-z0-9._-]*$/.test(n)) return { err: 'For a Next.js project use lowercase letters, digits, dashes and dots.' };
  if (!/^[A-Za-z0-9][A-Za-z0-9._ -]{0,79}$/.test(n) || n.endsWith('.')) return { err: 'Use letters, digits, spaces, dots, dashes and underscores.' };
  const r = npRoots()[NP.root];
  if (r && S.sites.some(s => s.path === `${r.path}/${n}`)) return { err: `A project called ${n} is already there.` };
  return { err: '' };
}
function npPreview() {
  const n = npName().trim(), r = npRoots()[NP.root];
  if (!n || !r) return '';
  return `${npTilde(r.path)}/${n} → https://${npSlug(n)}.${npTLD()}`;
}
const npSlug = (n) => n.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 63) || 'site';
function npReady() { // can step 2 go on?
  if (NP.choice === 'new') return !!NP.name.trim() && !npNameProblem().err && !(NP.kind === 'wordpress' && npWPProblem());
  if (NP.choice === 'git') return NP_URL.test(NP.gitUrl.trim()) && NP.probe?.ok === true && !npNameProblem().err;
  if (NP.choice === 'folder') return !!NP.folder.trim().startsWith('/');
  return false;
}
function npWPProblem() {
  if (!/^[A-Za-z0-9_.-]{1,60}$/.test(NP.wpUser)) return 'The admin username may use letters, digits, dots, dashes and underscores.';
  if (NP.wpEmail && !/^[^\s@<>"]+@[^\s@<>"]+\.[^\s@<>"]+$/.test(NP.wpEmail)) return 'Enter a valid email address.';
  return '';
}
function npOpen() {
  NP = npFresh();
  NP.php = npDefaultPHP('laravel');
  NP.root = (npRootOK()[0] || [0, 0])[1];
  return npShow();
}
// A window closed while its job runs can be opened again on the same job, from the progress toast.
const npJobs = new Map();
function npReopen(id) {
  const n = npJobs.get(id);
  if (!n || (NP?.open && NP !== n)) return;
  NP = n; n.open = true;
  return npShow();
}
function npShow() {
  const p = dialog('<div id="npBody"></div>');
  const box = $('#keysDialog'); box.classList.add('np'); box.tabIndex = -1;
  box.onclick = npClick; box.oninput = npInput; box.onchange = npChange; box.addEventListener('keydown', npKey);
  p.then(() => npClosed());
  npRender();
  return p;
}
function npClosed() { const box = $('#keysDialog'); box.classList.remove('np'); box.onclick = null; box.oninput = null; box.onchange = null; box.removeEventListener('keydown', npKey); if (NP) { NP.open = false; clearTimeout(NP.probeT); } }
function npClose() { closeDlg(); npClosed(); }
function npSelect(id, list, val, attr) { return `<select class="input" id="${id}" ${attr} aria-label="${esc(id)}">${list.map(([v, l]) => `<option value="${esc(v)}" ${String(v) === String(val) ? 'selected' : ''}>${esc(l)}</option>`).join('')}</select>`; }
function npRender(keep = true) {
  const box = $('#npBody'); if (!box || !NP || !NP.open) return;
  const ae = document.activeElement, inBody = !!ae && box.contains(ae) && ae !== box, pos = inBody && ae.selectionStart != null ? [ae.selectionStart, ae.selectionEnd] : null;
  const key = !keep || !inBody ? '' : ae.id ? '#' + ae.id : ae.dataset.np ? `[data-np="${ae.dataset.np}"]` : ae.dataset.npchoice ? `[data-npchoice="${ae.dataset.npchoice}"]` : ae.dataset.npkind ? `[data-npkind="${ae.dataset.npkind}"]` : ae.dataset.npretry ? `[data-npretry="${ae.dataset.npretry}"]` : '';
  const n = NP, head = (t, sub = '') => `<div class="np-top"><h3>${esc(t)}</h3><span class="note">Step ${n.step} of 3</span></div>${sub ? `<p class="note">${esc(sub)}</p>` : ''}`;
  let body, foot;
  if (n.step === 1) {
    body = `${head('What are you starting from?')}<div class="np-choices" role="radiogroup" aria-label="What are you starting from?">${NP_CHOICES.map(([id, ic, t, d]) =>
      `<button class="start" role="radio" aria-checked="${n.choice === id}" data-npchoice="${id}"><span class="st-ic">${icon[ic]}</span><span class="st-t">${esc(t)}</span><span class="st-d">${esc(d)}</span></button>`).join('')}</div>`;
    foot = `<button class="btn ghost" data-np="close">Cancel</button>`;
  } else if (n.step === 2) {
    const title = { new: 'New project', git: 'From Git', folder: `A folder on this ${OS_NAME}`, import: 'Import from MAMP or Valet' }[n.choice];
    body = head(title) + npStep2();
    foot = `<button class="btn ghost" data-np="back">${icon.back}Back</button>${n.choice === 'import' ? '' : `<button class="btn primary" id="npGo" data-np="create" ${npReady() && !n.busy ? '' : 'disabled'}>${n.choice === 'folder' ? 'Add project' : 'Create project'}</button>`}`;
  } else {
    body = head(n.job?.state === 'done' ? `${n.job.folder || npName()} is ready` : n.job?.state === 'failed' ? 'Could not finish' : `Creating ${npName() || 'your project'}`) + npProgress();
    foot = npFoot();
  }
  const html = `${body}<div class="form-row np-foot">${foot}</div>`;
  if (box._html === html) return;
  box.innerHTML = html; box._html = html;
  const def = () => n.step === 1 ? box.querySelector(`[data-npchoice="${n.choice}"]`) : n.step === 2 ? box.querySelector('#npName, #npUrl, #npFolder') : box.querySelector('.btn.primary') || box.querySelector('[data-np="close"]');
  const el = (key && box.querySelector(key)) || def() || $('#keysDialog');
  el.focus({ preventScroll: true });
  if (key && pos && el.setSelectionRange) try { el.setSelectionRange(...pos); } catch (_) { /* not a text field */ }
}
function npStep2() {
  const n = NP, roots = npRootOK(), prob = npNameProblem(), pv = npPreview();
  const field = (label, ctl, hint = '', tag = 'label') => `<${tag} class="c-field"><span>${esc(label)}</span>${ctl}${hint ? `<span class="hint">${hint}</span>` : ''}</${tag}>`;
  const rootRow = roots.length > 1 ? field('Projects folder', npSelect('npRoot', roots.map(([r, i]) => [i, `${r.label} (${npTilde(r.path)})`]), n.root, '')) : '';
  const nameRow = (ph) => `${field('Name', `<input class="input ${prob.err ? 'invalid' : ''}" id="npName" value="${esc(n.name || (n.choice === 'git' ? npRepoName(n.gitUrl) : ''))}" placeholder="${esc(ph)}" spellcheck="false" autocomplete="off">`, esc(pv))}${prob.err ? `<p class="note wt-err" role="alert">${esc(prob.err)}</p>` : ''}`;
  const phpList = (S.status?.php || []).map(p => [p.version, `PHP ${p.version}`]);
  const dbRow = (locked) => field('Database', `<span class="form-row">${UI.toggle(n.db, `id="npDb" ${locked ? 'disabled' : ''}`, 'Make a database')}<span class="note">${locked ? 'WordPress always has one.' : n.db ? 'A MySQL database and login are made.' : 'No database.'}</span></span>`, '', 'div');
  let h = '';
  if (n.choice === 'new') {
    h += `<div class="np-kinds" role="radiogroup" aria-label="Type">${NP_KINDS.map(([id, l]) => `<button class="np-kind ${n.kind === id ? 'on' : ''}" role="radio" aria-checked="${n.kind === id}" data-npkind="${id}">${(TYPES[id === 'static' ? 'static' : id]?.icon() || '')}<span>${esc(l)}</span></button>`).join('')}</div>`;
    h += nameRow('shop');
    if (npUsesPHP(n)) h += field('PHP', phpList.length ? npSelect('npPhp', phpList, n.php, '') : '<span class="note">No PHP installed yet.</span>', n.php ? '' : (NP_PHP_MIN[n.kind] ? `${TYPES[n.kind].label} needs PHP ${NP_PHP_MIN[n.kind].join('.')} or newer.` : ''));
    h += dbRow(n.kind === 'wordpress');
    if (n.kind === 'wordpress') {
      const wp = npWPProblem();
      h += field('Admin user', `<input class="input" id="npWpUser" value="${esc(n.wpUser)}" spellcheck="false" autocomplete="off">`);
      h += field('Admin email', `<input class="input" id="npWpEmail" value="${esc(n.wpEmail)}" placeholder="admin@${esc(npSlug(n.name || 'site'))}.${esc(npTLD())}" spellcheck="false" autocomplete="off">`, 'The password is made for you and kept in the keychain.');
      if (wp) h += `<p class="note wt-err" role="alert">${esc(wp)}</p>`;
    }
    h += rootRow;
  } else if (n.choice === 'git') {
    const pr = n.probe, line = n.probing ? `${SPIN} Checking the repository…` : !pr ? '' : pr.ok ? `Found: ${pr.branches.length} branch${pr.branches.length === 1 ? '' : 'es'}, default ${esc(pr.default_branch || pr.branches[0] || '')}` : `<span class="wt-err">${esc(pr.needs_auth ? 'Couldn’t access the repo. Check your SSH key or token.' : pr.error || 'Couldn’t reach the repository.')}</span>`;
    h += field('Repository', `<input class="input mono" id="npUrl" value="${esc(n.gitUrl)}" placeholder="git@github.com:you/shop.git" spellcheck="false" autocomplete="off">`, '');
    h += `<p class="note np-probe" id="npProbe" role="status">${line}</p>`;
    if (pr?.ok && pr.branches.length) h += field('Branch', npSelect('npBranch', pr.branches.map(b => [b, b]), n.branch || pr.default_branch || pr.branches[0], ''));
    h += nameRow('shop');
    h += dbRow(false);
    h += field('PHP', '<span class="note">Picked from composer.json after cloning.</span>');
    h += rootRow;
  } else if (n.choice === 'folder') {
    h += field('Folder', `<span class="form-row" style="flex-wrap:nowrap"><input class="input mono" id="npFolder" style="flex:1" value="${esc(n.folder)}" placeholder="/Users/you/code/shop" spellcheck="false" autocomplete="off">${inApp ? `<button class="btn" data-np="pick">Choose…</button>` : ''}</span>`);
    const known = n.folder && S.sites.find(s => s.path === n.folder.replace(/\/+$/, ''));
    if (n.folder.startsWith('/')) h += `<p class="note">${known ? `${esc(known.name)} is already a project here (${esc(typeOf(known).label)}).` : `It is added in place and served at <code>https://${esc(npSlug(npName()))}.${esc(npTLD())}</code>. LocalSites finds out whether it is Laravel, WordPress, Next.js, PHP or plain HTML.`}</p>`;
  } else {
    const valet = S.sites.filter(s => s.served_by === 'valet');
    h += `<div class="np-imp">${mampFound() ? `<div class="np-imp-row"><span><b>MAMP PRO</b><span class="note"> PHP versions and databases</span></span><button class="btn sm" data-np="mamp">Open the import</button></div>` : ''}
      ${valet.slice(0, 8).map(s => `<div class="np-imp-row"><span><b>${esc(s.name)}</b><span class="note"> served by Valet</span></span><button class="btn sm" data-nptake="${esc(s.folder)}">Serve with LocalSites</button></div>`).join('')}
      ${valet.length > 8 ? `<p class="note">and ${valet.length - 8} more in Projects.</p>` : ''}
      ${!mampFound() && !valet.length ? `<p class="note">No MAMP or Valet projects were found. You can still look at the import page.</p><div class="np-imp-row"><span></span><button class="btn sm" data-np="mamp">Open the import page</button></div>` : ''}</div>`;
  }
  if (n.err) h += `<p class="note wt-err" role="alert">${esc(n.err)}</p>`;
  return h;
}
function npProgress() {
  const j = NP.job;
  if (!j) return `<p class="note">${SPIN} Starting…</p>`;
  const cls = { pending: 'wait', running: 'run', done: 'done', failed: 'err', skipped: 'skip' };
  const items = j.steps.map(s => `<li class="${cls[s.state] || 'wait'}"><span class="wt-ic">${s.state === 'running' ? SPIN : s.state === 'done' ? icon.check : s.state === 'failed' ? icon.alertCircle : s.state === 'skipped' ? '–' : ''}</span>
    <span class="np-st">${esc(s.label)}${s.detail ? `<span class="note"> · ${esc(s.detail)}</span>` : ''}</span>${s.state === 'failed' ? `<button class="btn sm" data-npretry="${esc(s.id)}">Retry</button>` : ''}</li>`).join('');
  let extra = '';
  if (j.state === 'done' && NP.kind === 'wordpress' && NP.choice === 'new' && j.steps.some(s => s.id === 'wpinstall' && s.state === 'done')) {
    const user = NP.wpUser || 'admin';
    extra = `<div class="callout">${icon.info}<div>WordPress admin: <b>${esc(user)}</b><div class="form-row" style="margin-top:6px"><span class="mono np-pw" aria-label="Password hidden">••••••••••••••••</span><button class="btn sm" data-np="copypw">${icon.copy}Copy password</button></div></div></div>`;
  }
  if (NP.err) extra += `<p class="note wt-err" role="alert">${esc(NP.err)}</p>`;
  return `<ul class="wt-steps">${items}</ul>${extra}${j.state === 'running' ? '<p class="note">You can close this. It keeps working.</p>' : ''}`;
}
function npFoot() {
  const j = NP.job, f = j?.folder;
  const log = f ? `<button class="btn ghost" data-np="viewlog">${icon.logs}View log</button>` : '';
  const back = `<button class="btn ghost" data-np="back" ${j?.state === 'running' || !j ? 'disabled' : ''}>${icon.back}Back</button>`;
  if (j?.state === 'done') return `${log}<span class="spacer"></span><button class="btn" data-np="show">Show project</button>${j.url ? `<button class="btn primary" data-np="open">Open ${esc(j.url.replace(/^https?:\/\//, 'https://'))}</button>` : ''}`;
  return `${back}${log}<span class="spacer"></span><button class="btn ghost" data-np="close">${j?.state === 'running' || !j ? 'Close' : 'Done'}</button>`;
}
function npKey(e) {
  if (!NP?.open) return;
  if (NP.step === 1 && /^Arrow/.test(e.key)) {
    const ids = NP_CHOICES.map(c => c[0]), i = ids.indexOf(NP.choice), d = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -2, ArrowDown: 2 }[e.key];
    const next = Math.max(0, Math.min(ids.length - 1, i + d));
    e.preventDefault(); NP.choice = ids[next]; npRender(false);
    $('#npBody').querySelector(`[data-npchoice="${NP.choice}"]`)?.focus();
  } else if (e.key === 'Enter' && NP.step === 2 && e.target.matches?.('input') && !e.target.closest('.switch') && npReady() && !NP.busy) { e.preventDefault(); npCreate(); }
}
function npProbeSoon() {
  clearTimeout(NP.probeT);
  const url = NP.gitUrl.trim(); NP.probe = null; NP.branch = ''; NP.probing = false;
  if (!NP_URL.test(url)) { npRender(); return; }
  NP.probing = true; NP.probeT = setTimeout(() => npProbe(url), 500);
  npRender();
}
async function npProbe(url) {
  const n = NP; n.probeSeq = (n.probeSeq || 0) + 1; const seq = n.probeSeq;
  let r;
  try { r = await bridge.call('projects.probe_git', { url }); } catch (e) { r = { ok: false, branches: [], error: e.message || String(e) }; }
  if (NP !== n || n.probeSeq !== seq || n.gitUrl.trim() !== url) return;
  n.probing = false; n.probe = r;
  if (r.ok) n.branch = r.default_branch || r.branches[0] || '';
  npRender();
}
function npInput(e) {
  const t = e.target, n = NP; if (!n) return;
  if (t.id === 'npName') { n.name = t.value; npRender(); }
  else if (t.id === 'npUrl') { n.gitUrl = t.value; npProbeSoon(); }
  else if (t.id === 'npFolder') { n.folder = t.value; npRender(); }
  else if (t.id === 'npWpUser') { n.wpUser = t.value; npRender(); }
  else if (t.id === 'npWpEmail') { n.wpEmail = t.value; npRender(); }
}
function npChange(e) {
  const t = e.target, n = NP; if (!n) return;
  if (t.id === 'npPhp') { n.php = t.value; n.phpTouched = true; }
  else if (t.id === 'npBranch') n.branch = t.value;
  else if (t.id === 'npRoot') n.root = +t.value;
  else if (t.id === 'npDb') { n.db = t.checked; n.dbTouched = true; }
  npRender();
}
async function npClick(e) {
  const n = NP, t = e.target.closest('[data-np], [data-npchoice], [data-npkind], [data-npretry], [data-nptake]');
  if (!n || !t) return;
  const d = t.dataset;
  if (d.npchoice) { n.choice = d.npchoice; n.step = 2; n.err = ''; if (!n.dbTouched) n.db = n.choice === 'new' && (n.kind === 'laravel' || n.kind === 'wordpress'); return npRender(false); }
  if (d.npkind) { npKind(d.npkind); return npRender(); }
  if (d.nptake) { npClose(); return command('takeover', { folder: d.nptake }); }
  if (d.npretry) return npRetry(d.npretry);
  switch (d.np) {
    case 'close': return npClose();
    case 'back': n.step = n.step === 3 ? 2 : 1; n.err = ''; n.job = null; n.jobId = ''; return npRender(false);
    case 'pick': { const p = await act(() => window.go.main.App.ChooseFolder()); if (p && NP === n) { n.folder = p; n.name = ''; npRender(); } return; }
    case 'create': return npCreate();
    case 'mamp': npClose(); return navigate('import');
    case 'show': { const f = n.job?.folder; npClose(); await act(loadSites); return navigate('projects', f || null); }
    case 'open': return openWeb(n.job?.url);
    case 'viewlog': { const f = n.job?.folder; if (f) npViewLog(f); return; }
    case 'copypw': {
      const f = n.job?.folder; if (!f) return;
      const r = await act(() => bridge.call('projects.wp_admin_password', { folder: f }), 'Copy password');
      if (r?.password) { await act(() => bridge.copy(r.password), 'Copy password'); toast('Admin password copied'); }
      return;
    }
  }
}
function npViewLog(folder) { INSTALL_LOG.add(folder); npClose(); pgOpen(folder, 'logs'); }
function npRequest() {
  const n = NP, name = npName().trim(), r = { root_index: n.root, name, database: n.db };
  if (n.choice === 'new') {
    r.source = 'empty'; r.kind = n.kind;
    if (npUsesPHP(n) && n.php) r.php = n.php;
    if (n.kind === 'wordpress') r.wp_admin = { user: n.wpUser.trim(), email: n.wpEmail.trim() || `admin@${npSlug(name)}.${npTLD()}` };
  } else if (n.choice === 'git') { r.source = 'git'; r.git_url = n.gitUrl.trim(); r.branch = n.branch; }
  else { r.source = 'folder'; r.folder_path = n.folder.trim().replace(/\/+$/, ''); r.database = false; delete r.root_index; delete r.name; }
  return r;
}
async function npCreate() {
  const n = NP; if (!n || n.busy) return;
  n.busy = true; n.err = ''; npRender();
  let res;
  try { res = await bridge.call('projects.new', npRequest()); } catch (e) { n.busy = false; n.err = e.message || String(e); return npRender(); }
  n.busy = false; n.step = 3; n.job = null; n.jobId = res.id; n.label = `Creating ${npName() || 'project'}`; npJobs.set(res.id, n); npRender(false);
  npWatch(res.id, n);
}
async function npRetry(step, n = NP) {
  if (!n?.jobId) return;
  n.err = '';
  try { await bridge.call('projects.new_retry', { id: n.jobId, step }); } catch (e) { n.err = e.message || String(e); return npRender(); }
  if (n.job) { n.job.state = 'running'; n.job.steps = n.job.steps.map(s => s.id === step ? { ...s, state: 'running', detail: '' } : s); }
  npRender(); npWatch(n.jobId, n);
}
// Follows one job. One progress toast shows while it runs; when the dialog is open it gets the result instead.
function npWatch(id, n) {
  const label = n.label, live = () => NP === n && n.open && n.jobId === id;
  return longOp(label, async () => {
    let j = null;
    for (let i = 0; i < 3600; i++) {
      try { j = await bridge.call('projects.new_status', { id }); } catch (e) {
        if (live()) { n.err = e.message || String(e); npRender(); return null; }
        return { text: `${label}: ${e.message || e}`, kind: 'err' };
      }
      n.job = j; if (live()) npRender();
      if (j.state !== 'running') break;
      await new Promise(r => setTimeout(r, 1000));
    }
    await act(loadSites); render();
    const failed = j?.state !== 'done';
    if (live()) return null;
    if (failed) { const bad = j?.steps?.find(x => x.state === 'failed');
      return { text: `${j?.folder || label} stopped${bad ? ` at "${bad.label}"${bad.detail ? `: ${bad.detail}` : ''}` : ''}. The log has the details.`, kind: 'err',
        action: bad ? { label: 'Retry', attrs: `data-npretrybg="${esc(id)}|${esc(bad.id)}"` } : j?.folder ? { label: 'View log', attrs: `data-npviewlog="${esc(j.folder)}"` } : null }; }
    return { text: `${j.folder} is ready`, action: { label: 'Show project', attrs: `data-npshowbg="${esc(j.folder)}"` } };
  }, { action: { label: 'Show progress', attrs: `data-npreopen="${esc(id)}"` } });
}

// Remove a worktree: say what would be lost, then ask
async function removeWorktree(id) {
  const w = site(id);
  if (!w) return;
  const p = mainOf(w);
  const st = ((await act(() => bridge.call('worktree.status', { folder: p.folder }), 'Remove worktree')) || []).find(x => x.id === id);
  if (!st) return;
  const files = st.dirty_files || [], dirty = st.dirty > 0, label = esc(st.branch || wtLabel(w));
  const asked = dialog(`<h3>Remove the worktree ${label}?</h3>
    <p class="note">Its folder and address are removed. The branch and its databases stay unless you tick them.</p>
    ${dirty ? `<div class="callout warn">${icon.alertCircle}<div><b>${plural(st.dirty, 'uncommitted file')}</b> will be lost:<ul class="wt-files">${files.slice(0, 20).map(f => `<li><code>${esc(f)}</code></li>`).join('')}</ul>${st.dirty > 20 ? `<span class="note">and ${st.dirty - 20} more</span>` : ''}</div></div>` : ''}
    ${st.unpushed > 0 ? `<div class="callout warn">${icon.alertCircle}<div>${plural(st.unpushed, 'commit')} on ${label} ${st.unpushed === 1 ? 'is' : 'are'} not pushed yet.</div></div>` : ''}
    <label class="form-row note"><input type="checkbox" id="wtDelBranch" ${st.merged ? 'checked' : ''}> Delete the branch ${label} too</label>
    ${w.worktree_db_copy ? `<label class="form-row note"><input type="checkbox" id="wtDelDb"> Delete its copied database (a backup is made first)</label>` : ''}
    ${dirty ? `<label class="form-row note"><input type="checkbox" id="wtForce"> I know uncommitted changes will be lost</label>` : ''}
    <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn ghost" data-dlg="cancel">Cancel</button>
      ${dirty ? '<button class="btn danger" id="wtGo" data-dlg="force" disabled>Remove anyway</button>' : '<button class="btn primary" data-dlg="remove">Remove</button>'}</div>`);
  if (dirty) { const f = document.getElementById('wtForce'), go = document.getElementById('wtGo'); if (f && go) f.onchange = () => { go.disabled = !f.checked; }; }
  const pick = await asked;
  const delBranch = !!document.getElementById('wtDelBranch')?.checked, delDb = !!document.getElementById('wtDelDb')?.checked;
  if (pick !== 'remove' && pick !== 'force') return;
  const r = await act(() => bridge.call('worktree.remove', { folder: id, force: pick === 'force', delete_branch: delBranch, delete_database: delDb }), 'Remove worktree');
  if (!r) return;
  logToast(r); S.wtc = {}; S.wtEdit.delete(id);
  if (cur().sel === id) cur().sel = p.folder;
  saveUI(); await refresh();
}

/* --- PHP details --- */
async function loadPHPInfo() { if (S.phpInfo || loadPHPInfo.busy) return; loadPHPInfo.busy = true; S.phpInfo = await act(() => bridge.call('php.info')) || []; loadPHPInfo.busy = false; render(); }
function xdebugHint(ver) {
  if (!S.phpInfo) { loadPHPInfo(); return ''; }
  const i = S.phpInfo.find(x => x.version === ver);
  if (!i || i.xdebug_loaded || i.xdebug_file) return '<p class="note">Listen in your editor on port 9003 (VS Code: PHP Debug, PhpStorm: Start Listening).</p>';
  const cmd = `${i.xdebug_install.replace('pecl install', 'pecl -d php_ini= install')}`;
  return `<div class="callout">${icon.info}<div>Xdebug isn't installed for PHP ${esc(ver)} yet. Run this once in Terminal (it doesn't change your php.ini; LocalSites loads it only for projects that turn it on):${UI.code(cmd)}</div></div>`;
}

/* --- open in the apps you use --- */
// The person chooses their code editor and terminal; nothing is guessed. The choice is saved in LocalSites
// settings, so the CLI and agents use it too. "ask" means show the chooser every time.
const KIND_NAME = { editor: 'code editor', terminal: 'terminal' };
const appsOf = (kind) => (S.apps || []).filter(a => a.kind === kind);
// The chosen app for a kind, or null when nothing (usable) is chosen.
function prefApp(kind) {
  const id = (S.appDefaults || {})[kind];
  return id && id !== 'ask' ? appsOf(kind).find(a => a.id === id) || null : null;
}
// Button label: the chosen app's name, or a prompt to choose one.
const prefLabel = (kind) => prefApp(kind)?.name || (kind === 'editor' ? 'Code editor' : 'Terminal');
async function loadApps() {
  const r = await bridge.call('apps.list').catch(() => null);
  S.apps = Array.isArray(r) ? r : r?.apps || []; // an older service returns a plain list
  S.appDefaults = Array.isArray(r) ? {} : r?.defaults || {};
  // A choice saved by an older version in this window's storage moves to settings once.
  for (const kind of ['editor', 'terminal']) {
    const old = store.get('app.' + kind, '');
    if (!old) continue;
    store.set('app.' + kind, '');
    if (!S.appDefaults[kind] && appsOf(kind).some(a => a.id === old)) {
      try { await bridge.call('apps.default', { kind, app: old }); S.appDefaults[kind] = old; } catch (_) { /* kept unchosen */ }
    }
  }
}
async function setDefaultApp(kind, id, quiet) {
  await bridge.call('apps.default', { kind, app: id });
  S.appDefaults = { ...S.appDefaults }; if (id) S.appDefaults[kind] = id; else delete S.appDefaults[kind];
  if (!quiet) toast(id === 'ask' ? `LocalSites will ask which ${KIND_NAME[kind]} to use each time` : id ? `${appsOf(kind).find(a => a.id === id)?.name || id} is now your ${KIND_NAME[kind]}` : `No default ${KIND_NAME[kind]}`);
  render();
}
// Open a project in the chosen editor or terminal; ask first when nothing is chosen.
async function openWith(kind, folder, file, line) {
  const a = prefApp(kind), extra = file ? { file, line: +line || 0 } : {};
  if (a) return act(() => bridge.call('open', { folder, app: a.id, ...extra }), 'Open');
  const list = appsOf(kind);
  if (!list.length) return toast(`No ${KIND_NAME[kind]} found on this ${OS_NAME}. Install one, then try again.`, 'warn');
  const saved = (S.appDefaults || {})[kind], ask = saved === 'ask';
  const gone = saved && !ask ? `<p class="note">The ${KIND_NAME[kind]} you chose before (${esc(saved)}) isn’t installed anymore.</p>` : '';
  const pick = await dialog(`<h3>Which ${KIND_NAME[kind]} do you want to use?</h3>${gone}
    <div class="app-pick">${list.map(x => `<button class="btn" data-dlg="${esc(x.id)}">${kind === 'editor' ? icon.code : icon.terminal}${esc(x.name)}</button>`).join('')}</div>
    <label class="form-row app-remember"><input type="checkbox" id="appRemember" ${ask ? '' : 'checked'}> Remember my choice</label>
    <p class="note">You can change it any time in Settings → General.</p>
    <div class="form-row" style="justify-content:flex-end;margin-top:12px"><button class="btn ghost" data-dlg="cancel">Cancel</button></div>`);
  const chosen = list.find(x => x.id === pick);
  if (!chosen) return;
  const remember = !!$('#appRemember')?.checked;
  await act(async () => {
    await bridge.call('open', { folder, app: chosen.id, remember, ...extra });
    if (remember) { S.appDefaults = { ...S.appDefaults, [kind]: chosen.id }; toast(`${chosen.name} is now your ${KIND_NAME[kind]}`); render(); }
  }, 'Open');
}
// Split Button: the way you last opened a project is the big button; the arrow lists the others, and
// picking one makes it the big button next time.
function openTargets(s) {
  const live = s.enabled || s.served_by === 'valet' && !s.valet_down, f = esc(s.folder);
  return {
    browser: { ic: icon.globe, label: 'Browser', attrs: `data-openurl="${f}"`, off: !live && 'Switch the project on first' },
    files: { ic: icon.folder, label: FILES_APP.name, attrs: `data-app="${FILES_APP.id}" data-folder="${f}"` },
    terminal: { ic: icon.terminal, label: prefLabel('terminal'), attrs: `data-openwith="terminal" data-folder="${f}"` },
    editor: { ic: icon.code, label: prefLabel('editor'), attrs: `data-openwith="editor" data-folder="${f}"` },
    ...(s.database ? { database: { ic: icon.table, label: 'Data browser', attrs: `data-dbopen="${esc(s.database)}"`, hint: s.database } } : {}),
  };
}
function openPrimary(s) {
  const T = openTargets(s), want = store.get('openPrimary', '');
  return T[want] && !T[want].off ? want : !T.browser.off ? 'browser' : 'editor';
}
function openSplit(s, short = false) { // short: "Open" with the app's icon (the header has little room); the tooltip names the app
  const k = openPrimary(s), t = openTargets(s)[k];
  return `<div class="split" role="group" aria-label="Open"><button class="btn split-main" ${t.attrs} title="Open in ${esc(t.label)}" aria-label="Open in ${esc(t.label)}">${t.ic}<span>${short ? 'Open' : `Open in ${esc(t.label)}`}</span></button><button class="btn split-caret" data-openmore="${esc(s.folder)}" title="Other ways to open it" aria-haspopup="menu">${icon.caret}</button></div>`;
}
const APP_KINDS = [['editor', 'Editors'], ['terminal', 'Terminals'], ['git', 'Git apps'], ['browser', 'Browsers']];
function showOpenMenu(anchor, folder) {
  const s = site(folder), live = s.enabled || s.served_by === 'valet' && !s.valet_down, T = openTargets(s), main = openPrimary(s);
  const top = `<div class="label2">Open in</div>` + Object.entries(T).map(([k, t]) => `<button data-openuse="${k}" ${t.attrs} ${t.off ? `disabled title="${esc(t.off)}"` : ''}>${t.ic}<span>${esc(t.label)}${t.hint ? ` <span class="note">${esc(t.hint)}</span>` : ''}</span>${k === main ? `<span class="kb">${icon.check}</span>` : ''}</button>`).join('') + '<hr>';
  const groups = APP_KINDS.map(([k, label]) => { const list = appsOf(k); if (!list.length) return '';
    return `<div class="label2">${label}</div>` + list.map(a => {
      const def = (k === 'editor' || k === 'terminal') && prefApp(k)?.id === a.id;
      const mk = (k === 'editor' || k === 'terminal') && !def ? `<span class="kb mkdef" data-mkdefault="${k}:${esc(a.id)}" title="Use ${esc(a.name)} for the Open buttons">Make default</span>` : '';
      return `<button data-app="${a.id}" data-folder="${esc(folder)}" ${k === 'browser' && !live ? 'disabled title="Switch the project on first"' : ''}><span>${esc(a.name)}</span>${def ? '<span class="kb">default</span>' : mk}</button>`;
    }).join(''); }).join('');
  menuAt(anchor, top + (groups || `<div class="menu-empty">No other apps found on this ${OS_NAME}.</div>`));
}

/* --- AI agents: connect and approve --- */
async function loadAgents() { if (loadAgents.busy) return; loadAgents.busy = true; S.agents = await act(() => bridge.call('agents.list')) || []; loadAgents.busy = false; if (cur().view === 'settings') renderView(); }
const AGENT_IC = { 'claude-desktop': () => icon.agent, 'claude-code': () => icon.cli, cursor: () => icon.code, vscode: () => icon.code, windsurf: () => icon.code, zed: () => icon.code };
function agentCard(c) {
  const foot = c.manual ? UI.btn('Copy settings', { ic: 'copy', attrs: `data-copy="${esc(c.manual)}"` }) + '<span class="note">Paste into Zed settings</span>'
    : c.problem ? `<span class="note warn">${esc(c.problem)}</span>`
    : c.connected ? UI.btn('Disconnect', { kind: 'ghost', attrs: `data-agentoff="${c.id}"` })
    : UI.btn('Connect', { ic: 'plugZap', kind: 'primary', attrs: `data-agenton="${c.id}"` });
  return UI.card({ ic: (AGENT_IC[c.id] || (() => icon.agent))(), title: c.name, status: c.manual ? UI.status('off', 'Manual') : UI.status(c.connected ? 'on' : 'off', c.connected ? 'Connected' : 'Not connected'),
    sub: c.config ? `<code title="${esc(c.config)}">${esc(c.config.replace(/^\/Users\/[^/]+/, '~')).replace(/\//g, '/<wbr>')}</code>` : c.id === 'claude-code' ? 'Uses <code>claude mcp add</code>' : '', foot, on: c.connected, attrs: `data-agent="${c.id}"` });
}
/* --- Go / No-go: an agent's risky request, shown as exactly what will run --- */
const whoAsks = (a) => a.named && a.agent ? a.agent : a.client === 'mcp' ? (a.agent || 'An AI agent') : { cli: 'A command in the terminal', 'unproven-app': 'A program calling itself LocalSites' }[a.client] || 'A script or command (no terminal)';
const toolName = (m) => m.replace(/\./g, '_'); // the name agents know it by (MCP tool names)
const scopeLabel = (sc = '') => { const i = sc.indexOf(':'); return i < 0 ? sc : sc.slice(i + 1); };
// How much is at stake, from the method list (not guessed from the name); nothing for an ordinary request
function riskWord(a) {
  if (!a.destructive) return '';
  return /backed up first|backup is made first|exported first/i.test(a.description || '') ? UI.status('warn', 'Backed up first') : UI.status('err', 'Can’t be undone');
}
// The request's parameters as readable lines (the service already masked secrets)
function paramLines(summary) {
  let p = {}; try { p = JSON.parse(summary || '{}'); } catch (_) { /* summary may be empty */ }
  return Object.entries(p).map(([k, v]) => `<div class="ap-kv"><span>${esc(k)}</span><code>${esc(typeof v === 'string' ? v : JSON.stringify(v))}</code></div>`).join('');
}
// A request that can't be undone needs the button held for a moment, so a stray click or Enter can't approve it.
const needsHold = (a) => a.destructive && !a.grantable;
function approvalActions(a, compact = false) {
  const grant = a.grantable && !compact ? UI.btn('Approve for 10 min', { sm: false, attrs: `data-approve="${a.id}|1|w"`, title: `Also allow ${a.method.replace('.', ' ')} by ${whoAsks(a)} on this ${a.scope?.startsWith('folder:') ? 'project' : 'item'} for 10 minutes without asking` }) : '';
  const ok = needsHold(a) ? `<button class="btn primary ${compact ? 'sm' : ''} hold" data-hold="${a.id}" title="Hold to approve"><span class="hold-fill" aria-hidden="true"></span><span class="hold-t">Hold to approve</span></button>`
    : UI.btn(a.method === 'connections.allow' ? 'Allow' : 'Approve', { kind: 'primary', sm: compact, attrs: `data-approve="${a.id}|1"` });
  return `${UI.btn('Deny', { sm: compact, attrs: `data-approve="${a.id}|0"` })}${grant}${ok}`;
}
function approvalCard(a) {
  const conn = a.method === 'connections.allow';
  let p = {}; if (conn) try { p = JSON.parse(a.summary || '{}'); } catch (_) { /* summary may be empty */ }
  const facts = conn ? (p.path ? `<span>${p.signed_by && p.signed_by !== 'not verified' ? 'Verified' : 'Not verified'} · <code>${esc(p.path)}</code></span>` : '') : `${riskWord(a)}<code>${esc(toolName(a.method))}</code>`;
  const text = !conn ? (a.description ? a.description + '.' : '')
    : p.path ? 'It can read your projects and ask for changes. Risky changes still ask you each time.'
      : 'LocalSites can’t tell which program this is, so it asks every time. Deny it unless you just started something that uses LocalSites.';
  return `<div class="approval ${a.destructive ? 'risky' : ''}" role="alertdialog" aria-label="${esc(askTitle(a))}" data-ap="${a.id}">
    <div class="ap-h">${a.destructive ? icon.shieldAlert : conn ? icon.plugZap : icon.agent}<b class="ap-what">${esc(whoAsks(a))} wants to ${esc(wantsTo(a))}</b><span class="ap-left" title="Time left to answer">${icon.timer}<span data-remain="${esc(a.expires)}">${fmtLeft(new Date(a.expires) - Date.now())}</span></span></div>
    <div class="ap-body">${facts ? `<div class="ap-facts">${facts}</div>` : ''}${conn ? '' : paramLines(a.summary)}${text ? `<p class="note ap-desc">${esc(text)}</p>` : ''}</div>
    <div class="ap-acts">${approvalActions(a)}</div></div>`;
}
let approvalsShown = '';
function renderApprovals(list) {
  const key = JSON.stringify(list.map(a => a.id));
  if (key === approvalsShown) return;
  approvalsShown = key; S.approvals = list;
  if (cur().view === 'overview' || cur().view === 'agent') setTimeout(renderView);
  $('#approvals').innerHTML = list.map(approvalCard).join('');
  if ($('#menu').classList.contains('open') && $('#menu').classList.contains('notices')) $('#menu').innerHTML = noticeMenuHTML();
}
async function pollApprovals() {
  const [list, grants] = await Promise.all([bridge.call('approvals.list').catch(() => []), bridge.call('approvals.grants').catch(() => null)]);
  renderApprovals(list || []);
  setGrants(grants);
}
// Hold to approve: the fill runs while the press lasts; letting go early cancels it.
const HOLD_MS = 900;
let holding = null;
function holdStart(btn) {
  if (holding || btn.disabled) return;
  btn.classList.add('holding');
  holding = { btn, t: setTimeout(() => { const id = btn.dataset.hold; holdEnd(); btn.disabled = true; decideApproval(id, true, false); }, HOLD_MS) };
}
function holdEnd() { if (!holding) return; clearTimeout(holding.t); holding.btn.classList.remove('holding'); holding = null; }
document.addEventListener('pointerdown', (e) => { const b = e.target.closest('[data-hold]'); if (b && e.button === 0) { e.preventDefault(); holdStart(b); } });
document.addEventListener('pointerup', holdEnd, true);
document.addEventListener('pointercancel', holdEnd, true);
document.addEventListener('pointerout', (e) => { if (holding && e.target === holding.btn && !holding.btn.contains(e.relatedTarget)) holdEnd(); }, true);
document.addEventListener('keydown', (e) => { const b = e.target.closest?.('[data-hold]'); if (b && (e.key === 'Enter' || e.key === ' ')) { e.preventDefault(); e.stopPropagation(); if (!e.repeat) holdStart(b); } }, true);
document.addEventListener('keyup', (e) => { if (e.key === 'Enter' || e.key === ' ') holdEnd(); }, true);
async function decideApproval(id, ok, forAWhile) {
  const conn = (S.approvals || []).find(a => a.id === id)?.method === 'connections.allow';
  await act(() => bridge.call('approvals.decide', { id, approve: ok, for_a_while: forAWhile }), 'Approval');
  if (conn) { toast(ok ? 'Allowed. It can use LocalSites now.' : 'Denied. It can’t use LocalSites.', ok ? 'ok' : 'warn', { label: 'Change in Settings', attrs: 'data-cnsettings="1"' }); approvalsShown = ''; return pollApprovals(); }
  toast(!ok ? 'Denied. Nothing was done.' : forAWhile ? 'Approved. The same request is allowed for 10 minutes.' : 'Approved. The agent carries on.', ok ? 'ok' : 'warn');
  approvalsShown = ''; return pollApprovals();
}

/* --- Access Pass: an "approve for 10 minutes", shown as a pass you can end early --- */
let grantsTimer = 0;
function setGrants(list) {
  if (!Array.isArray(list)) return; // an older service
  const now = Date.now(), live = list.filter(g => new Date(g.until) > now);
  const changed = JSON.stringify(live.map(g => g.id)) !== JSON.stringify((S.grants || []).map(g => g.id));
  S.grants = live;
  clearTimeout(grantsTimer); // look again right after the next one runs out
  if (live.length) grantsTimer = setTimeout(pollApprovals, Math.max(1000, Math.min(...live.map(g => new Date(g.until) - now)) + 500));
  if (!changed) return;
  renderStatus();
  if (cur().view === 'agent') renderView();
  const m = $('#menu');
  if (m.classList.contains('open') && m.classList.contains('passes')) m.innerHTML = passMenuHTML();
}
function passCard(g) {
  const action = describe({ method: g.method, summary: '{}' });
  const what = action === g.method ? g.method.replace('.', ' ') : action.trim();
  const from = new Date(new Date(g.until) - 10 * 60000).toISOString();
  return `<div class="pass" data-pass="${esc(g.id)}"><div class="pass-l">${icon.ticket}</div>
    <div class="pass-m"><div class="pass-t"><b>${esc(g.agent || whoAsks(g))}</b> may <code>${esc(toolName(g.method))}</code>${g.scope ? ` on <b>${esc(scopeLabel(g.scope))}</b>` : ''}</div>
      <div class="note">${esc(what)} without asking · until ${new Date(g.until).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })}, <span data-remain="${esc(g.until)}">${fmtLeft(new Date(g.until) - Date.now())}</span> left</div>
      <div class="pass-bar" aria-hidden="true"><i data-bar-from="${from}" data-bar-to="${esc(g.until)}"></i></div></div>
    <div class="pass-r"><button class="btn sm" data-revoke="${esc(g.id)}" title="The next request of this kind asks again">End now</button></div></div>`;
}
function passMenuHTML() {
  const list = S.grants || [];
  return `<div class="notice-h"><b>Allowed for a while</b><span class="spacer"></span><span class="note">${list.length} ${list.length === 1 ? 'pass' : 'passes'}</span></div>
    ${list.length ? `<div class="passes">${list.map(passCard).join('')}</div>` : '<div class="menu-empty">Nothing is allowed without asking right now. “Approve for 10 min” on a request adds a pass here.</div>'}`;
}

/* --- sharing a site on the internet --- */
const SF = { prov: '', mins: 60, pw: '', open: false }; // share form, kept across refreshes
// The password of a share started from this window, by share id: memory only, never saved. The service never
// hands passwords back, so after a restart the panel can only give the hint.
const SHARE_PW = {};
// four of 256 words and a number: about 39 bits, far beyond what the gateway's guess limits allow in a day
const SHARE_WORDS = ['acorn', 'actor', 'agent', 'album', 'alarm', 'alpha', 'amber', 'angle', 'apple', 'apron', 'arena', 'arrow', 'aspen', 'atlas', 'attic', 'autumn', 'badge', 'bagel', 'baker', 'bamboo', 'banjo', 'barley', 'basil', 'basin', 'beach', 'beacon', 'berry', 'bison', 'blade', 'blaze', 'bloom', 'board', 'bonus', 'brave', 'bread', 'brick', 'bridge', 'brook', 'brush', 'bucket', 'bugle', 'cabin', 'cable', 'cactus', 'camel', 'canal', 'candle', 'canoe', 'canvas', 'carbon', 'cargo', 'carrot', 'castle', 'cedar', 'cello', 'chalk', 'charm', 'cherry', 'chess', 'chief', 'cider', 'cinema', 'circle', 'citrus', 'clay', 'cliff', 'cloud', 'clover', 'coast', 'cobalt', 'cocoa', 'comet', 'copper', 'coral', 'cotton', 'crane', 'crater', 'cricket', 'crown', 'crystal', 'cube', 'daisy', 'dance', 'delta', 'denim', 'desert', 'diesel', 'dolphin', 'domino', 'dragon', 'drum', 'dune', 'eagle', 'earth', 'echo', 'ember', 'engine', 'falcon', 'fable', 'feather', 'fern', 'fiddle', 'field', 'fig', 'flame', 'flint', 'flute', 'forest', 'fossil', 'fox', 'frost', 'fudge', 'galaxy', 'garden', 'garnet', 'gecko', 'ginger', 'glacier', 'globe', 'gold', 'grape', 'gravel', 'grove', 'guitar', 'habit', 'harbor', 'harvest', 'hazel', 'helmet', 'heron', 'hiking', 'honey', 'horizon', 'hotel', 'husky', 'igloo', 'indigo', 'iris', 'island', 'ivory', 'jacket', 'jaguar', 'jasmine', 'jelly', 'jewel', 'jungle', 'kayak', 'kelp', 'kettle', 'kiwi', 'koala', 'ladder', 'lagoon', 'lantern', 'lava', 'lemon', 'lily', 'linen', 'lion', 'lobster', 'lotus', 'lumen', 'lunar', 'magnet', 'mango', 'maple', 'marble', 'meadow', 'melon', 'mesa', 'meteor', 'mint', 'mirror', 'mocha', 'moon', 'mosaic', 'moss', 'motor', 'mountain', 'muffin', 'nectar', 'needle', 'nickel', 'noodle', 'nova', 'oak', 'oasis', 'ocean', 'olive', 'onyx', 'opal', 'orbit', 'orchid', 'otter', 'owl', 'paddle', 'palm', 'panda', 'paper', 'parrot', 'pastel', 'peach', 'pearl', 'pebble', 'pepper', 'piano', 'pilot', 'pine', 'pixel', 'planet', 'plum', 'polar', 'pony', 'poppy', 'prism', 'pumpkin', 'quartz', 'quill', 'rabbit', 'radar', 'radio', 'rain', 'raven', 'reef', 'ribbon', 'river', 'robin', 'rocket', 'rose', 'ruby', 'saddle', 'saffron', 'salmon', 'sand', 'sapphire', 'satin', 'scarf', 'shell', 'sierra', 'silk', 'silver', 'sketch', 'sky', 'slate', 'snow', 'solar', 'spark', 'spice', 'spruce', 'squid', 'star', 'stone', 'storm', 'sugar', 'summit', 'sunset'];
function newSharePassword() {
  const r = crypto.getRandomValues(new Uint32Array(5)), w = i => SHARE_WORDS[r[i] % 256];
  return `${w(0)}-${w(1)}-${w(2)}-${w(3)}-${10 + r[4] % 90}`; }
const SHARE_MINUTES = [[15, '15 minutes'], [60, '1 hour'], [240, '4 hours'], [1440, '24 hours']];
function minsLeft(t) { const m = Math.max(0, Math.round((new Date(t) - Date.now()) / 60000)); return m >= 60 ? `${Math.floor(m / 60)} h ${m % 60} min` : `${m} min`; }
function sharePane(s) {
  const st = S.status || {}, live = (st.shares || []).find(x => x.folder === s.folder), provs = st.share_providers || [];
  if (live) return `<div class="st">Shared on the internet</div>
    <div class="share-live"><div class="form-row" style="gap:6px;flex-wrap:nowrap">${UI.status('on', 'Live')}<a class="link ellipsis" data-openweb="${esc(live.url)}" title="${esc(live.url)}">${esc(live.url.replace(/^https?:\/\//, ''))}</a></div>
      <p class="note" style="margin:6px 0">Stops in ${minsLeft(live.expires)}${live.password ? ' · password protected' : ' · anyone with the address can open it'} · ${plural(live.requests || 0, 'visit')}${live.blocked ? ` · ${live.blocked} refused` : ''}</p>
      ${live.password ? `<p class="note" style="margin:0 0 8px">Visitors see a sign-in box: they leave the username empty and type the password${SHARE_PW[live.id] ? `: <code>${esc(SHARE_PW[live.id])}</code>` : '.'}</p>` : ''}
      <div class="form-row">${UI.btn('Copy link', { ic: 'copy', attrs: `data-copy="${esc(live.url)}"` })}${live.password && SHARE_PW[live.id] ? UI.btn('Copy password', { ic: 'key', attrs: `data-copy="${esc(SHARE_PW[live.id])}"` }) : ''}${UI.btn('Open', { ic: 'external', kind: 'ghost', attrs: `data-openweb="${esc(live.url)}"` })}<span class="spacer"></span>${UI.btn('Stop sharing', { ic: 'stop', kind: 'danger', attrs: `data-sharestop="${esc(live.id)}"` })}</div></div>`;
  const ready = provs.filter(p => p.installed);
  const what = `<p class="note" style="margin:0 0 10px">A public https link with a password, for a limited time. Only this project is reachable; <code>.env</code> and <code>.git</code> are never served.</p>`;
  const chosen = ready.find(p => p.id === SF.prov) || ready[0];
  // the tunnels, laid out like the Open buttons: pick one, or install one that isn't here yet
  const short = (p) => ({ cloudflared: 'Cloudflare' })[p.id] || p.name;
  const tag = (p) => p.installing ? 'installing…' : !p.installed ? 'install' : p.id === 'tunnl' ? 'nothing to install' : !p.https ? 'http only' : 'installed';
  const tunnels = `<div class="grid2 tunnels" role="radiogroup" aria-label="Tunnel">${provs.map(p => p.installed
    ? `<button class="btn tunnel ${chosen?.id === p.id ? 'on' : ''}" role="radio" aria-checked="${chosen?.id === p.id}" data-shareprov="${p.id}" title="${esc(p.description)}">${icon.globe}<span class="tw"><span class="tn">${esc(short(p))}</span><span class="tt">${tag(p)}</span></span></button>`
    : `<button class="btn tunnel" data-shareinstall="${p.id}" title="${esc(p.install_command || p.description)}" ${p.installing ? 'disabled' : ''}>${p.installing ? '<span class="spinner" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i></span>' : icon.download2}<span class="tw"><span class="tn">${esc(short(p))}</span><span class="tt">${tag(p)}</span></span></button>`).join('')}</div>`;
  if (!ready.length) return `<div class="st">Share on the internet</div>${what}${tunnels}
    <p class="note" style="margin:8px 0 0">tunnl.gg needs the <code>ssh</code> that comes with your computer, and it wasn't found here. Install one of the others to share.</p>`;
  if (!s.enabled && s.served_by !== 'valet') return `<div class="st">Share on the internet</div>${what}<p class="note" style="margin:0">Switch the project on to share it.</p>`;
  if (!SF.pw && !SF.open) SF.pw = newSharePassword(); // a password by default
  return `<div class="st">Share on the internet</div>${what}${tunnels}
    <div class="share-form" style="margin-top:6px">
      <select class="input sm" id="shareMins" aria-label="For how long" style="grid-column:1/-1">${SHARE_MINUTES.map(([m, l]) => `<option value="${m}" ${m === SF.mins ? 'selected' : ''}>For ${l}</option>`).join('')}</select>
      <label class="form-row note" style="gap:6px;grid-column:1/-1"><input type="checkbox" id="shareOpen" ${SF.open ? 'checked' : ''}> No password (anyone with the address can open it)</label>
      <div class="form-row" style="gap:6px;flex-wrap:nowrap;${SF.open ? 'display:none' : ''}"><input class="input sm" id="sharePw" value="${esc(SF.pw)}" placeholder="Password" autocomplete="off" spellcheck="false" style="flex:1;min-width:0" aria-label="Password">
        ${UI.iconBtn('key', 'Make up a password', 'data-cmd="sharegenpw"')}</div>
      ${UI.btn('Share', { ic: 'globe', kind: 'primary', attrs: `data-sharestart="${esc(s.folder)}" data-shareprov-use="${chosen.id}"` })}
    </div><p class="note" style="margin:8px 0 0">${esc(chosen.description || '')}</p>`;
}


/* --- git: one smart button, a menu, and safety flows that never lose work --- */
function gitEnsure(folder) {
  const g = S.git[folder];
  if (!g || (!g.busy && Date.now() - (g.at || 0) > 30000)) gitLoad(folder);
}
const gitHost = (web = '') => /github\.com/.test(web) ? 'GitHub' : /gitlab/.test(web) ? 'GitLab' : /bitbucket/.test(web) ? 'Bitbucket' : (web.replace(/^https?:\/\//, '').split('/')[0] || 'the web');
function prUrl(web, branch) {
  const b = encodeURI(branch);
  if (/github\.com/.test(web)) return `${web}/compare/${b}?expand=1`;
  if (/gitlab/.test(web)) return `${web}/-/merge_requests/new?merge_request%5Bsource_branch%5D=${encodeURIComponent(branch)}`;
  if (/bitbucket/.test(web)) return `${web}/pull-requests/new?source=${encodeURIComponent(branch)}`;
  return '';
}
async function gitBusy(folder, method, fn) {
  const g = S.git[folder] ||= {};
  g.op = method; renderDetail();
  try { return await fn(); }
  catch (e) { toast(e.message, 'err'); }
  finally { g.op = ''; }
}
async function gitRefresh(folder) { S.wtc = {}; await Promise.all([gitLoad(folder), act(loadSites)]); render(); }
async function gitPull(folder, stash = false) {
  const r = await gitBusy(folder, 'git.pull', () => bridge.call('git.pull', { folder, stash }));
  if (r?.needs_stash) {
    S.git[folder].op = ''; renderDetail();
    if (await confirmBox('Stash, pull, then restore?', 'You have uncommitted changes. LocalSites puts them aside, pulls, then restores them.', 'Stash and pull')) return gitPull(folder, true);
    return;
  }
  if (r) toast(r.log || 'Pulled', r.conflicts ? 'warn' : 'ok');
  return gitRefresh(folder);
}
async function gitPush(folder) {
  const r = await gitBusy(folder, 'git.push', () => bridge.call('git.push', { folder }));
  if (r?.rejected) {
    S.git[folder].op = ''; renderDetail();
    if (await confirmBox('The remote has newer commits. Pull first?', 'Your push was not sent. Pull their commits, then push again.', 'Pull')) return gitPull(folder);
    return;
  }
  if (r) toast(r.log || 'Pushed');
  return gitRefresh(folder);
}
async function gitCommit(folder, andPush) {
  const g = S.git[folder] ||= {}, files = g.st?.files || [], msg = ($('#gitMsg')?.value ?? g.msg ?? '').trim();
  const chosen = files.filter(f => !g.unsel?.has(f.path)).map(f => f.path);
  if (!msg) return toast('Write a message for the commit', 'warn');
  if (!chosen.length) return toast('Choose at least one file', 'warn');
  const r = await gitBusy(folder, 'git.commit', () => bridge.call('git.commit', { folder, message: msg, files: chosen.length === files.length ? [] : chosen }));
  if (!r) return;
  g.msg = ''; g.unsel = new Set(); toast('Committed');
  if (andPush) { await gitLoad(folder); return gitPush(folder); }
  return gitRefresh(folder);
}
async function gitSmartRun(folder, kind) {
  if (kind === 'pull') return gitPull(folder);
  if (kind === 'push') return gitPush(folder);
  pgOpen(folder, 'git'); setTimeout(() => $('#gitMsg')?.focus(), 80);
}
function gitMenu(anchor, folder) {
  if (!anchor) return;
  const st = S.git[folder]?.st;
  const me = site(folder), p = me ? mainOf(me) : null, wts = p ? wtsOf(p.folder) : [];
  const wtItems = p ? `<div class="mlabel">${wts.length ? 'Worktrees' : 'Worktree'}</div>${[p, ...wts].map(x => `<button data-proj="${esc(x.folder)}" ${x.folder === folder ? 'aria-current="true"' : ''}>${x.folder === folder ? icon.check : icon.branch}${esc(x === p ? (x.git?.branch || x.name) : x.branch)}${x === p && wts.length ? '<span class="mnote">the project</span>' : ''}</button>`).join('')}
    <button data-gm="newwt" data-gfolder="${esc(folder)}">${icon.plus}New worktree…</button><hr>` : '';
  if (!st) { // open at once with what is known; the Git actions follow when the status arrives
    menuAt(anchor, `${wtItems}<div class="mlabel">Loading Git status…</div>`, 'fmenu');
    const key = menuKey;
    Promise.resolve(gitLoad(folder)).then(() => {
      const a = document.body.contains(anchor) ? anchor : $(`#detail [data-gmenu="${CSS.escape(folder)}"]`); // the pane may have re-rendered
      if (menuKey === key && $('#menu').classList.contains('open') && S.git[folder]?.st && a) { menuKey = ''; gitMenu(a, folder); }
    });
    return;
  }
  const web = st.web_url, pr = web && st.upstream && !st.detached ? prUrl(web, st.branch) : '', n = st.files?.length || 0;
  menuAt(anchor, `${wtItems}<button data-gm="pull" data-gfolder="${esc(folder)}">${icon.pull}Pull</button>
    <button data-gm="push" data-gfolder="${esc(folder)}" ${st.has_remote ? '' : 'disabled'}>${icon.up}${st.upstream ? 'Push' : 'Publish branch'}</button>
    <button data-gm="fetch" data-gfolder="${esc(folder)}">${icon.fetch}Fetch</button><hr>
    <button data-gm="switch" data-gfolder="${esc(folder)}">${icon.branch}Switch branch…</button>
    <button data-gm="newbranch" data-gfolder="${esc(folder)}">${icon.plus}New branch…</button><hr>
    <button data-gm="stash" data-gfolder="${esc(folder)}" ${n ? '' : 'disabled'}>Stash changes</button>
    <button data-gm="pop" data-gfolder="${esc(folder)}" ${st.stashes ? '' : 'disabled'}>Pop stash</button><hr>
    <button data-gm="copy" data-gtext="${esc(st.branch)}">${icon.copy}Copy branch name</button>
    ${web ? `<button data-gm="web" data-gtext="${esc(web)}">${hostIcon(web)}Open on ${esc(gitHost(web))}</button>` : ''}
    ${pr ? `<button data-gm="web" data-gtext="${esc(pr)}">${icon.merge}Open a pull request</button>` : ''}`, 'fmenu');
}
async function gitMenuRun(t) {
  const d = t.dataset, f = d.gfolder; $('#menu').classList.remove('open');
  switch (d.gm) {
    case 'pull': return gitPull(f);
    case 'push': return gitPush(f);
    case 'fetch': return gitAction(f, 'git.fetch', {}, 'Fetch');
    case 'switch': return switchBranchDialog(f);
    case 'newbranch': { const name = await askText('New branch', 'feature/my-change'); if (name) gitAction(f, 'git.branch', { name }, 'New branch'); return; }
    case 'newwt': return newWorktree(f);
    case 'stash': return gitAction(f, 'git.stash', {}, 'Stash');
    case 'pop': return gitAction(f, 'git.stash_pop', {}, 'Restore stash');
    case 'copy': await act(() => bridge.copy(d.gtext)); return toast('Copied');
    case 'web': return openWeb(d.gtext);
  }
}
async function switchBranchDialog(folder) {
  if (!S.git[folder]?.br) await gitLoad(folder);
  const br = S.git[folder]?.br || [], locals = new Set(br.filter(b => !b.remote).map(b => b.name));
  const opts = br.filter(b => !(b.remote && locals.has(b.name.replace(/^[^/]+\//, '')) || /\/HEAD$/.test(b.name)));
  const list = (q) => opts.filter(b => !q || b.name.toLowerCase().includes(q.toLowerCase())).slice(0, 50)
    .map(b => `<button class="wt-opt" data-gpick="${esc(b.name)}" ${b.current ? 'disabled' : ''}>${icon.branch}<span>${esc(b.name)}</span><span class="note">${b.current ? 'current' : b.remote ? 'remote' : ''}</span></button>`).join('') || '<p class="note">No branch matches.</p>';
  const done = dialog(`<h3>Switch branch</h3><input class="input" id="gbq" style="width:100%" placeholder="Search branches" spellcheck="false" autocomplete="off" aria-label="Search branches"><div class="wt-list" id="gbl">${list('')}</div>
    <div class="form-row" style="justify-content:flex-end;margin-top:12px"><button class="btn ghost" data-dlg="cancel">Cancel</button></div><button id="gbpick" data-dlg="" hidden aria-hidden="true" tabindex="-1"></button>`);
  const q = $('#gbq'); q.focus(); q.oninput = () => { $('#gbl').innerHTML = list(q.value.trim()); };
  $('#gbl').onclick = (e) => { const b = e.target.closest('[data-gpick]'); if (b && !b.disabled) { const p = $('#gbpick'); p.dataset.dlg = b.dataset.gpick; p.click(); } };
  const pick = await done;
  if (pick && pick !== 'cancel') return switchBranch(folder, pick, opts.find(b => b.name === pick)?.remote);
}
async function switchBranch(folder, name, remote) {
  const st = S.git[folder]?.st;
  if (st?.files?.length) {
    const short = remote ? name.replace(/^[^/]+\//, '') : name;
    const c = await dialog(`<h3>You have uncommitted changes</h3><p class="note">Switching to ${esc(name)} would change your files. Choose what to do with your ${plural(st.files.length, 'change')}.</p>
      <div class="form-row" style="justify-content:flex-end;margin-top:16px;flex-wrap:wrap"><button class="btn ghost" data-dlg="cancel">Cancel</button><button class="btn" data-dlg="wt">Open ${esc(short)} as a worktree instead</button><button class="btn primary" data-dlg="stash">Stash and switch</button></div>`);
    if (c === 'wt') return newWorktree(folder, short);
    if (c !== 'stash') return;
    const ok = await gitBusy(folder, 'git.stash', () => bridge.call('git.stash', { folder, message: 'LocalSites: before switching to ' + name }));
    if (!ok) return;
  }
  return gitAction(folder, 'git.checkout', { name }, 'Switch branch');
}
async function gitDiscard(folder, path) {
  if (!await confirmBox(`Discard changes to ${path.split('/').pop()}?`, 'The file goes back to its last commit. This can’t be undone.', 'Discard')) return;
  return gitAction(folder, 'git.discard', { files: [path] }, 'Discard');
}

/* --- git panel --- */
async function gitLoad(folder) {
  const g = S.git[folder] = { ...(S.git[folder] || {}), busy: true, err: '' };
  try {
    const [st, br, log, stashes] = await Promise.all([bridge.call('git.status', { folder }), bridge.call('git.branches', { folder }), bridge.call('git.log', { folder, lines: 60 }), bridge.call('git.stash_list', { folder }).catch(() => [])]);
    Object.assign(g, { st, br, log, stashes: stashes || [], at: Date.now() });
  } catch (e) { g.err = e.message; g.at = Date.now(); }
  g.busy = false;
  if (cur().sel === folder) renderDetail();
  if (g.st?.web_url?.includes('github.com') && pgTop()?.page === 'git') { // pull requests and CI: separate, so a slow GitHub never delays the panel
    g.host = await bridge.call('git.hosting', { folder }).catch(e => ({ problem: e.message }));
    if (cur().sel === folder) renderDetail();
  }
}
async function gitAction(folder, method, params = {}, label = '') {
  const g = S.git[folder] || (S.git[folder] = {});
  g.op = method; renderDetail();
  try { const r = await bridge.call(method, { folder, ...params }); if (r?.log) toast(r.log); }
  catch (e) { toast((label ? label + ': ' : '') + e.message, 'err'); }
  g.op = ''; S.wtc = {};
  await Promise.all([gitLoad(folder), act(loadSites)]);
  render();
}
const GS = { modified: ['M', 'mod'], added: ['A', 'add'], deleted: ['D', 'del'], renamed: ['R', 'ren'], untracked: ['U', 'unt'], conflict: ['!', 'con'] };
function branchTree(list, folder, dirty) {
  const root = { dirs: new Map(), items: [] };
  for (const b of list) {
    const parts = b.name.split('/'); let n = root;
    for (const p of parts.slice(0, -1)) { if (!n.dirs.has(p)) n.dirs.set(p, { dirs: new Map(), items: [] }); n = n.dirs.get(p); }
    n.items.push({ ...b, leaf: parts[parts.length - 1] });
  }
  const count = (n) => n.items.length + [...n.dirs.values()].reduce((a, c) => a + count(c), 0);
  const draw = (n) => [...n.dirs.entries()].map(([name, c]) => `<details class="gdir" open><summary>${icon.chevronR}${icon.folder}<span>${esc(name)}</span><span class="n">${count(c)}</span></summary><div class="gkids">${draw(c)}</div></details>`).join('')
    + n.items.map(b => `<button class="gbr ${b.current ? 'cur' : ''}" data-gbranch="${esc(b.name)}" data-gfolder="${esc(folder)}" data-remote="${b.remote ? 1 : ''}" title="${esc(b.subject || '')}">
        ${b.current ? '<span class="dot on"></span>' : icon.branch}<span class="gname">${esc(b.leaf)}</span>${b.track ? `<span class="chip mono">${esc(b.track)}</span>` : ''}<span class="spacer"></span><span class="note">${esc(b.when || '')}</span></button>`).join('');
  return draw(root);
}
function gitPane(s) {
  const g = S.git[s.folder];
  if (!g || (!g.st && !g.err)) return '<div class="gskel"><span class="skeleton" style="width:60%"></span><span class="skeleton" style="width:40%"></span><span class="skeleton" style="width:80%"></span></div>';
  const acct = s.git?.account ? `<p class="note" style="margin:0 0 8px">${hostIcon(s.git.host)} ${esc(s.git.account)}${s.git.host && !/\./.test(s.git.host) ? ` (SSH alias ${esc(s.git.host)})` : ''}${s.git.repo ? ' · ' + esc(s.git.repo) : ''}</p>` : '';
  if (g.err && !g.st) return acct + emptyState({ ic: 'branch', title: 'Git is not available here', text: esc(g.err), actions: `<button class="btn sm" data-gitreload="${esc(s.folder)}">${icon.refresh}Try again</button>` });
  const st = g.st, files = st.files || [], dirty = files.length > 0, op = g.op || '';
  const pullWhy = !st.upstream ? 'This branch has no upstream to pull from' : st.behind === 0 ? 'Already up to date' : '';
  const local = (g.br || []).filter(b => !b.remote), remote = (g.br || []).filter(b => b.remote);
  const head = `<div class="ghead">
      <div class="gtitle">${st.detached ? icon.commit : icon.branch}<code>${esc(st.detached ? 'detached HEAD' : st.branch)}</code>${st.upstream ? `<span class="note">tracks ${esc(st.upstream)}</span>` : '<span class="note">no upstream</span>'}</div>
      <div class="gsync">${st.upstream ? `<span class="chip ${st.ahead ? 'accent' : ''}" title="Commits to push">${icon.up}${st.ahead}</span><span class="chip ${st.behind ? 'accent' : ''}" title="Commits to pull">${icon.down}${st.behind}</span>` : ''}
        ${dirty ? `<span class="chip warn">${plural(files.length, 'change')}</span>` : '<span class="chip ok">' + icon.check + 'Clean</span>'}${st.stashes ? `<span class="chip">${plural(st.stashes, 'stash')}</span>` : ''}</div>
      <div class="gacts">
        <button class="btn sm" data-gitop="fetch" data-gfolder="${esc(s.folder)}" ${op ? 'disabled' : ''} title="Download new commits from the remote. Your files are not changed.">${op === 'git.fetch' ? '<span class="spinner" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i></span>' : icon.fetch}Fetch</button>
        <button class="btn sm" data-gitop="pull" data-gfolder="${esc(s.folder)}" ${op || pullWhy ? 'disabled' : ''} title="${esc(pullWhy || 'Fast-forward to ' + st.upstream + ' (never merges or rewrites)')}">${op === 'git.pull' ? '<span class="spinner" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i></span>' : icon.pull}Pull${st.behind ? ` ${st.behind}` : ''}</button>
        <button class="btn sm" data-gitop="push" data-gfolder="${esc(s.folder)}" ${op || !st.has_remote ? 'disabled' : ''} title="${esc(st.has_remote ? (st.upstream ? 'Send your commits to ' + st.upstream : 'Publish this branch to the remote') : 'This project has no remote')}">${op === 'git.push' ? SPIN : icon.up}${st.upstream ? 'Push' : 'Publish'}</button>
        <button class="btn sm" data-gitop="branch" data-gfolder="${esc(s.folder)}" ${op ? 'disabled' : ''}>${icon.plus}Branch</button>
        ${s.worktree_of ? `<button class="btn sm" data-wtremove="${esc(s.folder)}" ${op ? 'disabled' : ''} title="Remove this worktree's folder and address">Remove worktree</button>`
          : `<button class="btn sm" data-wtnew="${esc(s.folder)}" ${op ? 'disabled' : ''} title="Check a branch out into its own folder and address">${icon.plus}New worktree</button>`}
        <span class="spacer"></span>
        ${st.web_url ? `<button class="icon-btn" data-openweb="${esc(st.web_url)}" title="Open repository on the web">${hostIcon(st.web_url)}</button>` : ''}
        <button class="icon-btn" data-gitreload="${esc(s.folder)}" title="Refresh">${g.busy ? '<span class="spinner" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i></span>' : icon.refresh}</button></div>
      ${st.last_fetch ? `<p class="note" style="margin:6px 0 0">Last fetched ${esc(ago(st.last_fetch))}</p>` : ''}${s.git?.account ? `<p class="note" style="margin:6px 0 0">${hostIcon(s.git.host)} ${esc(s.git.account)}${s.git.host && !/\./.test(s.git.host) ? ` (SSH alias ${esc(s.git.host)})` : ''}${s.git.repo ? ' · ' + esc(s.git.repo) : ''}</p>` : ''}${hostingRow(g.host)}</div>`;
  const shown = g.allFiles ? files : files.slice(0, 12), unsel = g.unsel || (g.unsel = new Set());
  const nSel = files.filter(f => !unsel.has(f.path)).length;
  const changes = `<div class="st">Changes<span class="n">${files.length || ''}</span></div>${files.length ? `<div class="gfiles">${shown.map(f => { const [, cls] = GS[f.status] || ['?', 'unt'];
      const i = f.path.lastIndexOf('/'), p = esc(f.path); return `<div class="gfile" title="${p}"><input type="checkbox" data-gsel="${p}" ${unsel.has(f.path) ? '' : 'checked'} aria-label="Include ${p}"><span class="gs ${cls}">${esc(f.code || '?')}</span><span class="gp">${i >= 0 ? `<span class="note">${esc(f.path.slice(0, i + 1))}</span>` : ''}${esc(f.path.slice(i + 1))}</span>${f.staged ? '<span class="note">staged</span>' : ''}
        <span class="gfa"><button class="icon-btn sm" data-openwith="editor" data-folder="${esc(s.folder)}" data-file="${p}" title="Open in editor" aria-label="Open ${p} in editor">${icon.code}</button>${f.status === 'deleted' ? '' : `<button class="icon-btn sm" data-push="diff" data-parg="${p}" title="View diff" aria-label="View diff of ${p}">${icon.fileDiff}</button>`}<button class="icon-btn sm" data-gdiscard="${p}" title="Discard…" aria-label="Discard changes to ${p}">${icon.trash}</button></span></div>`; }).join('')}
      ${files.length > shown.length ? `<button class="btn ghost sm" data-gitall="${esc(s.folder)}">Show all ${files.length}</button>` : ''}</div>
      <div class="gcommit"><textarea class="input" id="gitMsg" rows="3" placeholder="Commit message" aria-label="Commit message" writingsuggestions="false" autocorrect="off" autocapitalize="sentences">${esc(g.msg || '')}</textarea>
        <div class="form-row"><button class="btn sm primary" data-gcommit="commit" ${op || !nSel ? 'disabled' : ''}>${op === 'git.commit' ? SPIN : icon.commit}Commit</button><button class="btn sm" data-gcommit="push" ${op || !nSel || !st.has_remote ? 'disabled' : ''}>Commit &amp; Push</button><span class="note">${nSel} of ${files.length} selected</span></div></div>`
    : '<p class="note" style="margin:0">Working tree clean. Nothing to commit.</p>'}`;
  const stashes = `<div class="st">Stashes<span class="n">${(g.stashes || []).length || ''}</span><span class="spacer"></span><button class="btn ghost sm" data-gitop="stash" data-gfolder="${esc(s.folder)}" ${op || !dirty ? 'disabled' : ''}>Stash changes</button><button class="btn ghost sm" data-gitop="pop" data-gfolder="${esc(s.folder)}" ${op || !(g.stashes || []).length ? 'disabled' : ''}>Pop</button></div>
    ${(g.stashes || []).length ? `<div class="gfiles">${g.stashes.map(x => `<div class="gfile"><span class="gp">${esc(x.message)}</span><span class="note">${esc(x.when)}</span></div>`).join('')}</div>` : '<p class="note" style="margin:0">Nothing stashed.</p>'}`;
  const branches = `<div class="st">Branches<span class="n">${local.length}</span></div><div class="gtree">${branchTree(local, s.folder, dirty) || '<p class="note">No local branches</p>'}</div>
    ${remote.length ? `<details class="gdir remote"><summary>${icon.chevronR}${icon.globe}<span>Remote branches</span><span class="n">${remote.length}</span></summary><div class="gkids">${branchTree(remote, s.folder, dirty)}</div></details>` : ''}`;
  return head + changes + stashes + branches + (branchGraph(s.folder, g.log || [], st, st.web_url) || '<div class="st">History</div><p class="note">No commits yet</p>');
}
/* --- Branch Graph. Each branch gets its
   own coloured lane, merges sweep in on curves, refs and tags sit on their commits, and hovering a row slides a
   detail card along with you. Colours are the --lane tokens. --- */
const BG = { ROW: 48, LANE: 16, PAD: 14, R: 4, MAXL: 8 }; // two lines per commit: message and hash, then refs, author and date
const bgTone = (i) => `var(--lane-${[6, 1, 2, 4, 5, 3][i % 6]})`; // sky, violet, emerald, amber, rose, orange
function bgLayout(commits) {
  const row = new Map(commits.map((c, i) => [c.sha, i]));
  const lanes = [], laneOf = [], pending = [];
  const free = (skip = -1) => { const i = lanes.findIndex((l, k) => l === null && k !== skip); return i === -1 ? lanes.length : i; };
  commits.forEach((c, i) => {
    let lane = lanes.indexOf(c.sha);
    if (lane === -1) lane = free();
    lanes.forEach((l, k) => { if (l === c.sha && k !== lane) lanes[k] = null; });
    laneOf[i] = lane;
    lanes[lane] = c.parents[0] ?? null;
    if (c.parents[0]) pending.push({ from: i, parent: c.parents[0], route: lane });
    for (const p of c.parents.slice(1)) {
      let j = lanes.indexOf(p);
      if (j === -1) { j = free(lane); lanes[j] = p; }
      pending.push({ from: i, parent: p, route: j });
    }
    while (lanes.length && lanes[lanes.length - 1] === null) lanes.pop();
  });
  const edges = pending.map((e) => { const to = row.get(e.parent);
    return to === undefined ? { from: e.from, to: commits.length, fromLane: laneOf[e.from], toLane: e.route, route: e.route }
      : { from: e.from, to, fromLane: laneOf[e.from], toLane: laneOf[to], route: e.route }; });
  const width = Math.min(BG.MAXL, Math.max(0, ...laneOf, ...edges.map(e => e.route)) + 1);
  return { laneOf, edges, width };
}
const bgX = (lane) => BG.PAD + Math.min(lane, BG.MAXL - 1) * BG.LANE;
const bgY = (r) => r * BG.ROW + BG.ROW / 2;
const bgCurve = (x1, y1, x2, y2) => { const m = (y2 - y1) / 2; return `C ${x1} ${y1 + m} ${x2} ${y2 - m} ${x2} ${y2}`; };
function bgEdgePath(e) {
  const x1 = bgX(e.fromLane), y1 = bgY(e.from), xr = bgX(e.route), x2 = bgX(e.toLane), y2 = bgY(e.to);
  if (e.to - e.from === 1) return `M ${x1} ${y1} ${x1 === x2 ? `L ${x2} ${y2}` : bgCurve(x1, y1, x2, y2)}`;
  let d = `M ${x1} ${y1} `, cy = y1;
  if (xr !== x1) { d += `${bgCurve(x1, y1, xr, y1 + BG.ROW)} `; cy = y1 + BG.ROW; }
  if (xr !== x2) { if (y2 - BG.ROW > cy) d += `L ${xr} ${y2 - BG.ROW} `; d += bgCurve(xr, y2 - BG.ROW, x2, y2); }
  else d += `L ${x2} ${y2}`;
  return d;
}
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
const bgShort = (iso) => { const d = new Date(iso); return isNaN(d) ? '' : `${MONTHS[d.getMonth()]} ${d.getDate()}`; };
const bgLong = (iso) => { const d = new Date(iso); return isNaN(d) ? '' : `${MONTHS[d.getMonth()]} ${d.getDate()}, ${d.getFullYear()} · ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`; };
const bgInitials = (n) => n.split(/\s+/).map(p => p[0] || '').join('').slice(0, 2).toUpperCase();
const bgAuthorTone = (n) => bgTone([...n].reduce((a, ch) => a + ch.charCodeAt(0), 0));
const bgAvatar = (name, size = 'sm') => `<span class="bg-av ${size}" style="--t:${bgAuthorTone(name)}" aria-hidden="true">${esc(bgInitials(name))}</span>`;
// A local branch and its remote copy on the same commit show as one ref, marked as in sync
function bgRefs(list, st) {
  const tags = list.filter(r => r.startsWith('tag: ')).map(r => ({ name: r.slice(5), type: 'tag' }));
  const br = list.filter(r => !r.startsWith('tag: ') && !/\/HEAD$/.test(r));
  const remoteName = (r) => { const i = r.indexOf('/'); return i > 0 ? r.slice(i + 1) : null; }; // origin/main -> main
  const out = br.filter(r => !br.includes(remoteName(r))) // origin/main next to main: folded into main
    .map(r => ({ name: r, type: 'branch', current: r === st?.branch, synced: br.some(x => remoteName(x) === r) }));
  return [...out, ...tags];
}
// Our log (git.log) in the component's shape
function bgCommits(log, st) {
  return log.map(c => ({ sha: c.hash, message: c.subject, body: c.body || '', author: c.author, date: c.date || '', parents: c.parents || [],
    refs: bgRefs(c.refs || [], st),
    stats: c.files ? { files: c.files, additions: c.added || 0, deletions: c.removed || 0 } : null }));
}
const bgState = { folder: '', commits: [], laneOf: [], graphW: 0, hover: null, shown: null, warm: false, delay: 0, cool: 0, focus: 0, drawn: new Set() };
function branchGraph(folder, log, st, web) {
  const commits = bgCommits(log, st);
  if (!commits.length) return '';
  const { laneOf, edges, width } = bgLayout(commits), graphW = BG.PAD * 2 + (width - 1) * BG.LANE;
  Object.assign(bgState, { folder, commits, laneOf, graphW, web });
  const anim = !bgState.drawn.has(folder) && !matchMedia('(prefers-reduced-motion: reduce)').matches; // draw in once per project
  bgState.drawn.add(folder);
  const branches = new Set(commits.flatMap(c => c.refs.filter(r => r.type === 'branch').map(r => r.name.replace(/^[^/]+\//, '')))).size;
  const merges = commits.filter(c => c.parents.length > 1).length;
  const paths = edges.map(e => `<path d="${bgEdgePath(e)}" stroke="${bgTone(e.route)}" stroke-width="2" stroke-linecap="round" pathLength="1" ${anim ? `class="bg-draw" style="animation-delay:${(e.from * 0.035).toFixed(3)}s"` : ''}/>`).join('');
  const dots = commits.map((c, i) => { const merge = c.parents.length > 1, t = bgTone(laneOf[i]);
    return `<g transform="translate(${bgX(laneOf[i])} ${bgY(i)})" data-bgdot="${i}" style="--t:${t}"><circle class="bg-ring" r="9" fill="none" stroke-width="3"/>
      <circle class="bg-node ${anim ? 'bg-pop' : ''}" ${anim ? `style="animation-delay:${(i * 0.035).toFixed(3)}s"` : ''} r="${merge ? BG.R + 0.5 : BG.R}" fill="${merge ? 'var(--card)' : t}" stroke="${t}" stroke-width="${merge ? 2.5 : 0}"/></g>`; }).join('');
  const rows = commits.map((c, i) => { const t = bgTone(laneOf[i]);
    // the current branch first; at most two refs, the rest as +N
    const sorted = [...c.refs].sort((a, b) => (b.current - a.current) || (a.type === 'tag') - (b.type === 'tag'));
    const refs = sorted.slice(0, 2).map(r => `<span class="bg-ref ${r.type}${r.current ? ' cur' : ''}" style="--t:${t}" title="${esc(r.name)}">${r.type === 'tag' ? icon.tag : icon.branch}<span>${esc(r.name)}</span>${r.synced ? `<span class="bg-sync" title="Same commit on the remote">${icon.fetch}</span>` : ''}</span>`).join('')
      + (sorted.length > 2 ? `<span class="bg-more" title="${esc(sorted.slice(2).map(r => r.name).join(', '))}">+${sorted.length - 2}</span>` : '');
    return `<div class="bg-row" role="listitem" data-bgrow="${i}" tabindex="${i === 0 ? 0 : -1}" style="padding-inline-start:${graphW + 4}px" aria-label="${esc(`${c.message}, ${c.author}, ${bgShort(c.date)}, ${c.sha.slice(0, 7)}`)}">
      <span class="bg-l1"><span class="bg-msg ${c.parents.length > 1 ? 'merge' : ''}">${esc(c.message)}</span><code class="bg-sha">${esc(c.sha.slice(0, 7))}</code></span>
      <span class="bg-l2">${refs}${bgAvatar(c.author)}${refs ? '' : `<span class="bg-who">${esc(c.author)}</span>`}<span class="bg-date">${esc(bgShort(c.date))}</span></span></div>`; }).join('');
  return `<div class="bg" data-bgfolder="${esc(folder)}"><div class="bg-h"><h3>History</h3><span>${icon.branch}${plural(branches, 'branch').replace('branchs', 'branches')}</span><span>${icon.merge}${plural(merges, 'merge')}</span></div>
    <div class="bg-body"><svg class="bg-svg" aria-hidden="true" fill="none" width="${graphW}" height="${commits.length * BG.ROW}">${paths}${dots}</svg>
      <div role="list" aria-label="Commits">${rows}</div><div class="bg-card" aria-hidden="true"></div></div></div>`;
}
// Hover: the first card waits a moment, then follows the pointer from row to row straight away
function bgSetHover(i) {
  const S2 = bgState; clearTimeout(S2.delay);
  document.querySelectorAll('.bg-row.hov').forEach(r => r.classList.remove('hov'));
  document.querySelectorAll('.bg [data-bgdot].on').forEach(g => g.classList.remove('on'));
  S2.hover = i;
  if (i === null) { S2.cool = setTimeout(() => { S2.shown = null; S2.warm = false; bgShowCard(); }, 120); return; }
  clearTimeout(S2.cool);
  document.querySelector(`.bg-row[data-bgrow="${i}"]`)?.classList.add('hov');
  document.querySelector(`.bg [data-bgdot="${i}"]`)?.classList.add('on');
  if (S2.warm) { S2.shown = i; bgShowCard(); }
  else S2.delay = setTimeout(() => { S2.shown = i; S2.warm = true; bgShowCard(); }, 380);
}
function bgShowCard() {
  const el = document.querySelector('.bg .bg-card'), S2 = bgState, i = S2.shown;
  if (!el) return;
  if (i === null || !S2.commits[i]) { el.classList.remove('open'); return; }
  const c = S2.commits[i], below = i < S2.commits.length - 3;
  el.innerHTML = `<div class="bg-card-in ${below ? '' : 'up'}"><div class="bg-card-top">${bgAvatar(c.author, 'md')}<div><p class="bg-card-msg">${esc(c.message)}</p><p class="bg-card-meta">${esc(c.author)} · ${esc(bgLong(c.date))}</p></div></div>
    ${c.body ? `<p class="bg-card-body">${esc(c.body)}</p>` : ''}
    <div class="bg-card-foot"><span class="bg-dot" style="background:${bgTone(S2.laneOf[i])}"></span><span class="bg-card-sha">${esc(c.sha.slice(0, 10))}</span>
      ${c.parents.length > 1 ? `<span class="bg-card-merge">merges ${c.parents.map(p => p.slice(0, 7)).join(' + ')}</span>`
        : c.stats ? `<span class="bg-card-stats"><span class="add">+${c.stats.additions}</span><span class="del">−${c.stats.deletions}</span><span class="files">· ${plural(c.stats.files, 'file')}</span></span>` : ''}</div></div>`;
  el.style.left = (S2.graphW + 2) + 'px';
  el.style.maxWidth = `calc(100% - ${S2.graphW + 14}px)`;
  el.style.transform = `translateY(${below ? bgY(i) + BG.ROW / 2 + 6 : bgY(i) - BG.ROW / 2 - 6}px)`;
  el.classList.add('open');
}
document.addEventListener('mouseover', (e) => { const r = e.target.closest?.('.bg-row'); if (r && +r.dataset.bgrow !== bgState.hover) bgSetHover(+r.dataset.bgrow); });
document.addEventListener('mouseout', (e) => { const b = e.target.closest?.('.bg-body'); if (b && !b.contains(e.relatedTarget)) bgSetHover(null); });
document.addEventListener('focusin', (e) => { const r = e.target.closest?.('.bg-row'); if (r) bgSetHover(+r.dataset.bgrow); });
document.addEventListener('focusout', (e) => { if (e.target.closest?.('.bg-row') && !e.relatedTarget?.closest?.('.bg-row')) bgSetHover(null); });
document.addEventListener('keydown', (e) => {
  const r = e.target.closest?.('.bg-row'); if (!r) return;
  const i = +r.dataset.bgrow, n = bgState.commits.length;
  const next = e.key === 'ArrowDown' ? i + 1 : e.key === 'ArrowUp' ? i - 1 : e.key === 'Home' ? 0 : e.key === 'End' ? n - 1 : -1;
  if (next >= 0 && next < n) { e.preventDefault(); e.stopPropagation(); r.tabIndex = -1; const t = document.querySelector(`.bg-row[data-bgrow="${next}"]`); t.tabIndex = 0; t.focus(); }
  else if (e.key === 'Enter') { e.preventDefault(); bgSelect(i); }
  else if (e.key === 'Escape') bgSetHover(null);
}, true);
// Clicking a commit opens it on GitHub or GitLab, or copies its hash
function bgSelect(i) {
  const c = bgState.commits[i]; if (!c) return;
  if (/github\.com|gitlab\.com/.test(bgState.web || '')) return openWeb(`${bgState.web.replace(/\/$/, '')}/commit/${c.sha}`);
  act(() => bridge.copy(c.sha)).then(() => toast(`Copied ${c.sha.slice(0, 10)}`));
}
document.addEventListener('click', (e) => { const r = e.target.closest?.('.bg-row'); if (r) bgSelect(+r.dataset.bgrow); });

const CI = { success: ['on', 'passed'], failure: ['err', 'failed'], cancelled: ['off', 'cancelled'], skipped: ['off', 'skipped'], timed_out: ['err', 'timed out'], action_required: ['warn', 'needs action'] };
function hostingRow(h) {
  if (!h) return '';
  if (h.problem) return `<p class="note" style="margin:8px 0 0">${icon.info} ${esc(h.problem)}</p>`;
  const prs = (h.pull_requests || []).map(p => `<a class="hchip" data-openweb="${esc(p.url)}" title="${esc(p.title)}">${brand('github')}#${p.number} ${esc(p.title.length > 34 ? p.title.slice(0, 34) + '…' : p.title)}${p.isDraft ? ' · draft' : p.reviewDecision === 'APPROVED' ? ' · approved' : p.reviewDecision === 'CHANGES_REQUESTED' ? ' · changes requested' : ''}</a>`).join('');
  const r = (h.runs || [])[0];
  const ci = r ? (() => { const [state, word] = r.status !== 'completed' ? ['busy', 'running'] : (CI[r.conclusion] || ['off', r.conclusion]); return `<a class="hchip" data-openweb="${esc(r.url)}" title="${esc(r.workflowName)}">${UI.status(state, `CI ${word}`)}<span class="ellipsis">${esc(r.workflowName)}</span></a>`; })() : '';
  return prs || ci ? `<div class="hrow">${prs}${ci}</div>` : `<p class="note" style="margin:8px 0 0">No open pull request for this branch on GitHub.</p>`;
}
function showBranchMenu(anchor, folder, name, remote) {
  const st = S.git[folder]?.st, dirty = (st?.files || []).length > 0;
  const current = !remote && st?.branch === name;
  menuAt(anchor, `${current ? `<button disabled>${icon.check}<span>Current branch</span></button>` : `<button data-gswitch="${esc(name)}" data-gfolder="${esc(folder)}">${icon.branch}<span>${remote ? 'Check out' : 'Switch to'} ${esc(name)}</span></button>`}
    <button data-copy="${esc(name)}">${icon.copy}<span>Copy name</span></button>`);
}

/* --- databases --- */
/* --- database tools: export, import, backups, duplicate, empty, delete, for every kind of database --- */
const MORE = '<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="5" cy="12" r="1.6" fill="currentColor"/><circle cx="12" cy="12" r="1.6" fill="currentColor"/><circle cx="19" cy="12" r="1.6" fill="currentColor"/></svg>';
const pgConnID = (db) => 'localsites-pg-' + db.toLowerCase().replace(/_/g, '-').slice(0, 26); // same as engine.PGConnID
const fileStamp = () => new Date().toISOString().slice(0, 16).replace(/[-:]/g, '').replace('T', '-');
const baseName = (p) => String(p).split('/').pop();
// A dialog with its own buttons (data-r): resolves with collect(box) on OK, null on cancel
function formDialog(html, collect, okLabel) {
  return new Promise((resolve) => {
    const ov = $('#keysOverlay'), box = $('#keysDialog');
    box.innerHTML = html + `<div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn ghost" data-r="cancel">Cancel</button><button class="btn primary" data-r="ok">${esc(okLabel)}</button></div>`;
    ov.classList.add('open');
    const done = (v) => { ov.classList.remove('open'); ov.onmousedown = null; box.onkeydown = null; resolve(v); };
    ov.onmousedown = (e) => { if (e.target === ov) done(null); };
    box.onkeydown = (e) => { if (e.key === 'Escape') { e.preventDefault(); done(null); } if (e.key === 'Enter' && e.target.tagName === 'INPUT' && e.target.type === 'text') done(collect(box)); };
    box.querySelector('[data-r="cancel"]').onclick = () => done(null);
    box.querySelector('[data-r="ok"]').onclick = () => done(collect(box));
    (box.querySelector('input[type="text"]') || box.querySelector('[data-r="ok"]')).focus();
  });
}
async function pickSavePath(name) {
  if (window.go?.main?.App?.ChooseSaveSQL) return (await window.go.main.App.ChooseSaveSQL(name)) || null;
  return askText('Save the export as (full path)', '/tmp/' + name, 'Export'); // the browser preview has no file dialog
}
async function pickOpenPath() {
  if (window.go?.main?.App?.ChooseOpenSQL) return (await window.go.main.App.ChooseOpenSQL()) || null;
  return askText('SQL file to import (full path)', '/path/to/dump.sql', 'Choose');
}
async function exportFlow(label, base, call) {
  const opt = await formDialog(`<h3>Export ${esc(label)}</h3><p class="note">Saves a .sql file you can import anywhere: here, on a server, or in another app.</p>
    <div class="choice" role="radiogroup" aria-label="What to export" style="margin-top:12px">${[['full', 'Structure and data', 'Tables, rows, views and routines.'], ['structure', 'Structure only', 'Tables and views without rows. Good for a fresh copy.'], ['data', 'Data only', 'Rows only, for tables that already exist.']].map(([v, l, d], i) =>
      `<label class="choice-row ${i ? '' : 'on'}"><input type="radio" name="xmode" value="${v}" ${i ? '' : 'checked'}><span><span class="label">${l}</span><span class="desc">${d}</span></span></label>`).join('')}</div>
    <label class="form-row note" style="gap:8px;margin-top:12px"><input type="checkbox" id="xgz" checked> Compress (.sql.gz), usually 5 to 10 times smaller</label>`,
    (box) => ({ mode: box.querySelector('input[name="xmode"]:checked').value, gz: box.querySelector('#xgz').checked }), 'Choose where to save');
  if (!opt) return;
  const file = await pickSavePath(`${base}-${fileStamp()}${opt.mode === 'full' ? '' : '-' + opt.mode}.sql${opt.gz ? '.gz' : ''}`);
  if (!file) return;
  await longOp(`Exporting ${label}`, async () => {
    const r = await call({ file, mode: opt.mode, overwrite: true });
    return { text: `${label} exported to ${baseName(r.file)} (${r.bytes >= 1 << 20 ? (r.bytes / (1 << 20)).toFixed(1) + ' MB' : Math.max(1, Math.round(r.bytes / 1024)) + ' KB'})` };
  });
}
async function importFlow(label, backedUp, call) {
  const file = await pickOpenPath(); if (!file) return false;
  if (!await confirmBox(`Import ${baseName(file)} into ${label}?`, `${backedUp} Tables in the file replace tables with the same names; other tables stay. Lines that would create or switch to another database are skipped, so everything lands in ${label}.`, 'Import')) return false;
  const r = await longOp(`Importing ${baseName(file)} (large files can take a few minutes)`, async () => {
    const out = await call(file), lines = out?.log || [];
    return { text: lines.join('\n') || 'Imported', kind: lines.some(l => /fail|error|could not|not ready/i.test(l)) ? 'err' : 'ok' };
  });
  return r?.kind !== 'err' && !!r;
}
const sizeOf = (b) => b >= 1 << 20 ? (b / (1 << 20)).toFixed(1) + ' MB' : Math.max(1, Math.round(b / 1024)) + ' KB';
// Replace a database with one of its backups, after asking
async function restoreBackup(kind, name, file, time) {
  if (!await confirmBox(`Restore ${name}?`, `${name} goes back to how it was on ${new Date(time).toLocaleString()}. Every change since then is undone, including what your site saved. What is there now is backed up first.`, 'Restore')) return;
  const r = await longOp(`Restoring ${name}`, async () => { const out = await bridge.call(kind === 'pg' ? 'pg.restore' : 'db.restore', { name, file }); return { text: (out?.log || []).join('\n') || `${name} restored` }; });
  if (r?.kind === 'err') return;
  await loadDBs(); render();
  if (cur().view === 'data' && D().table) await dataLoadRows();
}
async function backupsDialog(name, kind = 'mysql') {
  const pre = kind === 'pg' ? 'pg' : 'db';
  const list = await act(() => bridge.call(pre + '.backups', { name }), 'Backups'); if (!list) return;
  const ov = $('#keysOverlay'), box = $('#keysDialog');
  box.innerHTML = `<h3>Backups of ${esc(name)}</h3><p class="note">Made with Back up now, and automatically before imports, restores, emptying, deleting, row edits and queries that change data. Those for row edits and queries are kept for up to 7 days. Restoring backs up what is there first.</p>
    ${list.length ? `<div class="bk-list">${list.map(b => `<div class="bk"><div><div>${esc(new Date(b.time).toLocaleString())}</div><div class="note">${esc(sizeOf(b.bytes))}${b.note ? ' · ' + esc(b.note) : ''}</div></div>${UI.btn('Restore', { attrs: `data-r="restore" data-file="${esc(b.file)}"` })}</div>`).join('')}</div>` : '<p class="note">No backups yet.</p>'}
    <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn" data-r="now">${icon.backup}Back up now</button><button class="btn primary" data-r="close">Close</button></div>`;
  ov.classList.add('open');
  const close = () => { ov.classList.remove('open'); ov.onmousedown = null; box.onkeydown = null; };
  ov.onmousedown = (e) => { if (e.target === ov) close(); };
  box.onkeydown = (e) => { if (e.key === 'Escape') { e.preventDefault(); close(); } };
  box.querySelector('[data-r="close"]').onclick = close;
  box.querySelector('[data-r="now"]').onclick = async () => { close(); const r = await longOp(`Backing up ${name}`, async () => ({ text: 'Backup saved: ' + baseName((await bridge.call(pre + '.backup', { name })).file) })); if (r?.kind !== 'err') backupsDialog(name, kind); };
  box.querySelectorAll('[data-r="restore"]').forEach(b => { b.onclick = async () => {
    close();
    await restoreBackup(kind, name, b.dataset.file, list.find(x => x.file === b.dataset.file).time);
  }; });
  box.querySelector('[data-r="close"]').focus();
}
function showDbMenu(anchor, kind, name) {
  const d = (kind === 'pg' ? S.pgdbs : S.dbs).find(x => x.name === name); if (!d) return;
  const apps = kind === 'mysql' && d.owner ? (S.apps || []).filter(a => a.kind === 'database') : [];
  const item = (act, ic, label, extra = '') => `<button data-dbact="${act}|${kind}|${esc(name)}" ${extra}>${icon[ic] || ic}${label}</button>`;
  menuAt(anchor, [
    kind === 'mysql' && d.owner ? item('connect', 'plugZap', 'Connect settings…') : '',
    kind === 'mysql' && d.owner ? item('renew', 'key', 'Renew login…') : '',
    ...apps.map(a => `<button data-dbopenin="${esc(name)}|${esc(a.id)}">${icon.external}Open in ${esc(a.name)}</button>`),
    kind === 'pg' ? item('copyurl', 'copy', 'Copy connection URL') : '',
    '<hr>',
    item('export', 'download2', 'Export…'), item('import', 'import', 'Import SQL file…'),
    item('backups', 'history2', 'Backups and restore…'),
    '<hr>',
    item('duplicate', 'copy', 'Duplicate…'), item('empty', 'eraser', 'Empty…'), item('drop', 'trash', 'Delete…', 'class="danger"'),
  ].join('').replace(/^<hr>|<hr>(?=<hr>)/g, ''));
}
// Renew a database's login: asks first, can write the new login into a project's .env, then shows it
async function renewLoginDialog(name) {
  const opts = ['<option value="">No project</option>', ...topSites().map(x => `<option value="${esc(x.folder)}">${esc(x.folder)}</option>`)].join('');
  const p = dialog(`<h3>Renew the login for ${esc(name)}?</h3>
    <p class="note">The login gets a new password and the old one stops working. A site that still uses the old one can’t reach the database until its settings have the new one.</p>
    <label class="note" for="rnProj">Write it into a project’s .env</label>
    <select class="input" id="rnProj" style="width:100%;margin-top:6px">${opts}</select>
    <p class="note" id="rnErr" role="alert" hidden style="margin-top:10px;color:var(--danger)"></p>
    <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn ghost" data-dlg="cancel">Cancel</button><button class="btn primary" data-rn="go">Renew login</button></div>`);
  const box = $('#keysDialog');
  box.querySelector('[data-rn]').onclick = async (e) => {
    const b = e.currentTarget, folder = $('#rnProj').value, err = $('#rnErr'); err.hidden = true; b.disabled = true;
    try {
      const r = await bridge.call('db.renew_login', folder ? { name, folder } : { name });
      box.querySelector('[data-dlg="cancel"]').click();
      toast([`New login for ${name} saved`, r.changed?.length ? '.env updated (a backup was made)' : '', r.note || ''].filter(Boolean).join('\n'));
      return mysqlConnectDialog(name);
    } catch (x) { err.textContent = x.message || String(x); err.hidden = false; b.disabled = false; }
  };
  return p;
}
async function dbAction(action, kind, name) {
  const api = kind === 'pg' ? 'pg' : 'db', label = name, after = async () => { await loadDBs(); render(); };
  switch (action) {
    case 'connect': return mysqlConnectDialog(name);
    case 'renew': return renewLoginDialog(name);
    case 'copyurl': { const port = (S.status?.addons || []).find(a => a.id === 'postgres')?.port || 5433; await act(() => bridge.copy(`postgresql://postgres@127.0.0.1:${port}/${name}`)); return toast('Connection URL copied'); }
    case 'export': return exportFlow(label, name, (o) => bridge.call(api + '.export', { name, ...o }));
    case 'import': if (await importFlow(label, `A backup of ${name} is made first, so you can undo this from Backups.`, (file) => bridge.call(api + '.import', { name, file }))) await after(); return;
    case 'backups': return backupsDialog(name, kind);
    case 'duplicate': {
      const nn = await askText(`Duplicate ${name}`, `${name}_copy`, 'Duplicate'); if (!nn) return;
      const r = await act(() => bridge.call(api + '.duplicate', { name, new_name: nn }), 'Duplicate'); if (r) { logToast(r); await after(); } return;
    }
    case 'empty': {
      if (!await confirmBox(`Empty ${name}?`, `Every table in ${name} is removed. The database${kind === 'mysql' ? ' and its login stay' : ' stays'}. A backup is made first.`, 'Empty database')) return;
      const r = await act(() => bridge.call(api + '.empty', { name }), 'Empty'); if (r) { logToast(r); await after(); } return;
    }
    case 'drop': {
      const typed = await askText(`Delete ${name}? Type its name to confirm`, name, 'Delete database');
      if (typed === null) return;
      if (typed !== name) return toast('The name didn’t match, so nothing was deleted', 'warn');
      const r = await act(() => bridge.call(api + '.drop', { name }), 'Delete'); if (r) { logToast(r); await after(); } return;
    }
  }
}
function viewDatabases() {
  if (S.dbs === null) return emptyState({ ic: '<span class="spinner" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i></span>', title: 'Starting LocalSites MySQL…', text: 'This takes a few seconds. The very first start sets up MySQL and can take up to a minute.' });
  if (S.dbErr) return emptyState({ ic: 'alertCircle', title: 'MySQL 8.4 is not available', text: esc(S.dbErr), actions: `<button class="btn" data-view="doctor">${icon.doctor}Run Doctor</button>` });
  if (!S.dbs.length) return emptyState({ fig: 'drawer', ic: 'db', title: 'No databases in LocalSites MySQL', text: mampFound() ? 'Your projects can keep using MAMP PRO’s MySQL. Create a database here when a project should have its own, or copy one from MAMP PRO.' : 'Create a database here when a project should have its own.',
    actions: `<button class="btn primary" data-cmd="newdb">${icon.plus}New database</button>` }) + startCards('Or start from', [
      ...(mampFound() ? [{ ic: 'import', title: 'Copy from MAMP PRO', text: 'Read-only copy, verified row by row.', attrs: 'data-view="import"' },
        { ic: 'table', title: 'Browse MAMP PRO data', text: 'Look through your existing databases without changing them.', attrs: 'data-dataconn="mamp-pro"' }] : []),
      { ic: 'plus', title: 'Connect another server', text: 'MySQL or PostgreSQL (also over SSH), or a SQLite file.', attrs: 'data-cmd="dnewconnview"' }]);
  const row = (kind, d) => `<tr class="link" data-${kind === 'pg' ? 'pgopen' : 'dbopen'}="${esc(d.name)}" title="Open in the data browser">
      <td class="c-name"><span class="dbn">${icon.db}<b title="${esc(d.name)}">${esc(d.name)}</b></span></td><td class="num c-tables">${d.tables}</td><td class="num nowrap">${d.size_mb.toFixed(1)} MB</td>
      <td class="c-login">${kind === 'pg' ? '<span class="chip mono">postgres</span>' : d.owner ? `<span class="chip mono" title="${esc(d.owner)}">${esc(d.owner)}</span>` : '<span class="note">root only</span>'}</td>
      <td class="c-acts"><div class="acts"><button class="btn sm" data-${kind === 'pg' ? 'pgopen' : 'dbopen'}="${esc(d.name)}" title="Open in the data browser">${icon.table}<span class="lbl">Open</span></button>${UI.iconBtn(MORE, `More for ${d.name}: export, import, backups, duplicate, delete`, `data-dbmore="${kind}|${esc(d.name)}"`)}</div></td></tr>`;
  const table = (kind, list) => `<div class="flat"><table class="t dbt"><thead><tr><th>Database</th><th class="num c-tables">Tables</th><th class="num">Size</th><th class="c-login">Login</th><th><span class="sr">Actions</span></th></tr></thead><tbody>${list.map(d => row(kind, d)).join('')}</tbody></table></div>`;
  const pg = S.pgdbs === null || S.pgdbs === undefined ? '' : `<div class="db-sect">${UI.section({ title: 'PostgreSQL', note: S.pgErr ? `<span role="alert">${esc(S.pgErr)}</span>` : 'The PostgreSQL add-on. Log in as postgres from this Mac, no password.',
      right: UI.btn('New database', { ic: 'plus', attrs: 'data-cmd="pgnew"' }) })}${S.pgdbs.length ? table('pg', S.pgdbs) : S.pgErr ? '' : '<p class="note">No databases yet.</p>'}</div>`;
  return `<div class="pad">${pg ? UI.section({ title: 'LocalSites MySQL 8.4', note: 'Each database has its own login that can only see that database. Passwords live in the system keychain.' }) : ''}${table('mysql', S.dbs)}
    <p class="note" style="margin-top:12px">Click a database to browse it (read-only until you switch to Edit). Use ⋯ to export, import a .sql file, restore a backup, duplicate, empty or delete. Anything that removes data is backed up first.</p>${pg}</div>`;
}

/* --- data (database browser) --- */
const D = () => S.data;
const dcall = (m, p = {}) => bridge.call(m, { id: D().conn, ...p });
// LocalSites backs up its own databases before a change; on other servers there is no backup, and the window says so
const ownServer = () => D().conn === 'localsites' || D().conn.startsWith('localsites-pg-');
const backupNote = () => ownServer() ? 'A backup is made first.' : 'No backup is made for this server.';
// A change that gets a backup first. When the backup fails nothing was changed, and the person may go on without it.
async function dchange(method, p) {
  try { return await dcall(method, p); } catch (e) {
    if (!/^Nothing was changed, because the backup/.test(e.message) || !await confirmBox('Go on without a backup?', `${e.message}. Without a backup this change can’t be undone.`, 'Change without a backup')) throw e;
    return dcall(method, { ...p, no_backup: true });
  }
}
const putBack = (res) => { const b = res.backups?.find(x => D().conn !== 'localsites' || x.database === D().schema); return b ? { label: 'Put it back', attrs: `data-dbputback="${esc([b.kind, b.database, b.file].join('|'))}"` } : null; };
const pending = () => { const e = D().ed; return Object.keys(e.upd).length + e.del.size + e.ins.length; };
// Ask before throwing away staged edits (table switch, paging, sort, filter, leaving Edit)
async function guardEdits() {
  const n = pending();
  if (!n) return true;
  if (!await confirmBox(`Discard ${plural(n, 'unsaved change')}?`, 'Nothing has been written to the database yet. Discarding keeps the data exactly as it is.', 'Discard')) return false;
  D().ed = newEdits(); return true;
}
async function dataInit() {
  const d = D();
  if (!d.conns) { d.conns = await act(() => bridge.call('data.connections')) || []; }
  if (!d.conns.some(c => c.id === d.conn)) d.conn = d.conns[0]?.id || '';
  if (d.conn && !d.info && !d.err) await dataConnect();
  render();
}
// Open a database (from Databases or the sidebar) in the data browser
async function openDatabase(connId, schema) {
  const d = D();
  if (!await guardEdits()) return;
  if (schema) store.set('dataSchema.' + connId, schema);
  if (d.conn === connId && d.info && schema) { d.schema = schema; navigate('data'); await act(dataLoadTables); return renderView(); }
  d.conn = connId; d.info = null; d.err = ''; d.mode = 'view';
  navigate('data');
}
async function dataConnect() {
  const d = D();
  Object.assign(d, { info: null, err: '', needPw: false, schemas: [], tables: [], table: '', result: null, structure: null, qres: null, qerr: '', mode: 'view', ed: newEdits() });
  store.set('dataConn', d.conn);
  renderView();
  try {
    d.info = await dcall('data.test');
    d.schemas = await dcall('data.schemas');
    const remembered = store.get('dataSchema.' + d.conn, '');
    d.schema = d.schemas.includes(remembered) ? remembered : (d.schemas.find(x => x === 'public') || d.schemas[0] || '');
    if (d.schema) await dataLoadTables();
  } catch (e) {
    d.err = e.message;
    d.needPw = /refused the login|password/i.test(e.message);
  }
  renderView(); renderSide();
}
async function dataLoadTables() {
  const d = D();
  store.set('dataSchema.' + d.conn, d.schema);
  d.tables = await act(() => dcall('data.tables', { schema: d.schema })) || [];
  d.table = ''; d.result = null; d.structure = null; d.ed = newEdits(); d.cols = {};
}
async function dataOpenTable(name) {
  const d = D();
  if (!await guardEdits()) return;
  Object.assign(d, { table: name, page: 0, order: '', desc: false, filters: [], result: null, structure: null, ed: newEdits(), rb: null }); rbApplied = '';
  if (d.tab === 'sql') d.tab = 'rows';
  renderView();
  d.structure = await act(() => dcall('data.structure', { schema: d.schema, table: name }));
  if (d.structure) d.cols[name] = d.structure.columns.map(c => c.name);
  if (d.mode === 'edit' && !pkCols().length) d.mode = 'view';
  await dataLoadRows();
}
async function dataLoadRows() {
  const d = D();
  if (!d.table) return;
  d.busy = true; renderView();
  const where = d.rb ? rbWire(d.rb.root) : null, seq = d.rowsSeq = (d.rowsSeq || 0) + 1;
  let res, ok = true;
  try { res = await dcall('data.rows', { schema: d.schema, table: d.table, limit: d.size, offset: d.page * d.size, order_by: d.order, desc: d.desc, filters: d.filters, ...(where ? { where } : {}) }); }
  catch (e) { res = { error: e.message }; ok = false; }
  if (seq !== d.rowsSeq) return; // a newer request is out: an older answer must not replace its rows
  d.result = res; if (ok) d.err = '';
  d.busy = false; d.ed = newEdits(); renderView();
}
const SQLHIST = 60;
async function dataRunSQL() {
  const d = D();
  if (!d.sql.trim() || d.busy) return;
  d.busy = true; d.qerr = ''; d.ac = null; renderView();
  try {
    d.qres = await dchange('data.query', { schema: d.schema, sql: d.sql, allow_write: d.allowWrite });
    if (d.qres.backups) toast(`The query ran. The backup from ${new Date(d.qres.backups[0].time).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })} is kept.`, 'ok', putBack(d.qres));
    const h = store.get('sqlHistory', []).filter(x => x.sql !== d.sql.trim());
    h.unshift({ sql: d.sql.trim(), conn: d.conn, schema: d.schema, at: Date.now() }); store.set('sqlHistory', h.slice(0, SQLHIST));
  } catch (e) { d.qres = null; d.qerr = e.message; }
  d.busy = false; renderView();
  if (d.allowWrite && d.qres && !d.qres.columns) { d.tables = await act(() => dcall('data.tables', { schema: d.schema })) || d.tables; renderView(); }
}
function grid(res, sortable) {
  if (!res) return '';
  if (res.error) return `<p class="note warn" role="alert" style="padding:16px 20px">${esc(res.error)}</p>`;
  if (!res.columns) return `<p class="note" style="padding:16px 20px">${res.affected ?? 0} row${res.affected === 1 ? '' : 's'} changed · ${res.ms} ms</p>`;
  const d = D();
  const head = res.columns.map(c => {
    const on = sortable && d.order === c;
    return `<th ${sortable ? `data-sortcol="${esc(c)}" style="cursor:pointer"` : ''} title="${esc(c)}">${esc(c)}${on ? (d.desc ? ' ↓' : ' ↑') : ''}</th>`;
  }).join('');
  const body = res.rows.map((r, i) => `<tr><td class="rn">${(sortable ? d.page * d.size : 0) + i + 1}</td>${r.map(v => v === null ? '<td class="null">NULL</td>' : `<td title="${esc(v.length > 80 ? v.slice(0, 500) : '')}">${esc(v.length > 200 ? v.slice(0, 200) + '…' : v)}</td>`).join('')}</tr>`).join('');
  return `<div class="grid-wrap"><table class="grid"><thead><tr><th class="rn">#</th>${head}</tr></thead><tbody>${body || `<tr><td colspan="${res.columns.length + 1}" class="note" style="padding:16px">No rows</td></tr>`}</tbody></table></div>`;
}
/* Edit mode: cells change only in this grid until "Review & save" shows the SQL and saves it in one transaction */
const pkCols = () => (D().structure?.columns || []).filter(c => c.key === 'PRI').map(c => c.name);
const MAXCELL = 4000;
function colLocked(name) {
  const c = (D().structure?.columns || []).find(x => x.name === name);
  return !c || /blob|binary|bytea|\bbit\b|geometry|point|polygon/i.test(c.type) || /generated|virtual|stored/i.test(c.extra || '');
}
const cellLocked = (v) => typeof v === 'string' && (v.length > MAXCELL || /^0x[0-9a-f]{0,128}…/.test(v));
function cellHTML(v, ref, changed, editable) {
  const txt = v === null || v === undefined ? '<span class="nul">NULL</span>' : esc(v.length > 200 ? v.slice(0, 200) + '…' : v);
  return `<td class="${v === null || v === undefined ? 'null' : ''} ${changed ? 'changed' : ''} ${editable ? 'ed' : 'lockc'}" ${editable ? `data-cell="${ref}"` : 'title="This value can’t be edited here (binary, generated or too long)"'}>${txt}</td>`;
}
function rowsGrid() {
  const d = D(), r = d.result;
  if (!r) return '<div class="pad"><span class="skeleton" style="width:50%"></span></div>';
  if (r.error) return `<p class="note warn" role="alert" style="padding:16px 20px">${esc(r.error)}</p>`;
  const edit = d.mode === 'edit', cols = r.columns, e = d.ed;
  const head = cols.map(c => `<th data-sortcol="${esc(c)}" style="cursor:pointer" title="${esc(c)}">${pkCols().includes(c) ? icon.keyIcon : ''}${esc(c)}${d.order === c ? (d.desc ? ' ↓' : ' ↑') : ''}</th>`).join('');
  const ins = edit ? e.ins.map((o, k) => `<tr class="ins"><td class="rn"><button class="rowx" data-insdel="${k}" title="Remove this new row">${icon.x}</button></td>${cols.map((c, j) => cellHTML(c in o ? o[c] : undefined, `i:${k}:${j}`, c in o, !colLocked(c))).join('')}</tr>`).join('') : '';
  const body = r.rows.map((row, i) => {
    const del = e.del.has(i), up = e.upd[i] || {};
    return `<tr class="${del ? 'del' : ''}"><td class="rn">${edit ? `<button class="rowx" data-rowdel="${i}" title="${del ? 'Keep this row' : 'Delete this row'}">${del ? icon.undo : icon.trash}</button>` : ''}<span>${d.page * d.size + i + 1}</span></td>${row.map((v, j) => {
      const c = cols[j], ch = c in up;
      return edit ? cellHTML(ch ? up[c] : v, `r:${i}:${j}`, ch, !del && !colLocked(c) && !cellLocked(v)) : (v === null ? '<td class="null">NULL</td>' : `<td title="${esc(v.length > 80 ? v.slice(0, 500) : '')}">${esc(v.length > 200 ? v.slice(0, 200) + '…' : v)}</td>`);
    }).join('')}</tr>`;
  }).join('');
  return `<div class="grid-wrap"><table class="grid ${edit ? 'editing' : ''}"><thead><tr><th class="rn">#</th>${head}</tr></thead><tbody>${ins}${body || (ins ? '' : `<tr><td colspan="${cols.length + 1}" class="note" style="padding:16px">No rows</td></tr>`)}</tbody></table></div>`;
}
// Start editing a cell in place
function editCell(td) {
  const d = D(), [kind, a, j] = td.dataset.cell.split(':'), i = +a, col = d.result.columns[+j];
  const cur0 = kind === 'i' ? d.ed.ins[i][col] : (col in (d.ed.upd[i] || {}) ? d.ed.upd[i][col] : d.result.rows[i][+j]);
  td.classList.add('editing');
  td.innerHTML = `<span class="cell-was">${td.innerHTML}</span><div class="cell-ed"><input class="cell-in" spellcheck="false" value="${esc(cur0 ?? '')}" placeholder="${cur0 === null || cur0 === undefined ? 'NULL' : ''}" aria-label="${esc(col)}"><button class="nullbtn" title="Set to NULL" tabindex="-1">NULL</button></div>`;
  const inp = td.querySelector('input'); inp.focus(); inp.select();
  let done = false;
  const commit = (val, move) => {
    if (done) return; done = true;
    if (val !== false) {
      if (kind === 'i') { if (val === undefined) delete d.ed.ins[i][col]; else d.ed.ins[i][col] = val; }
      else {
        const orig = d.result.rows[i][+j], up = d.ed.upd[i] || (d.ed.upd[i] = {});
        if (val === orig || (val === '' && orig === null && cur0 === null)) delete up[col]; else up[col] = val;
        if (!Object.keys(up).length) delete d.ed.upd[i];
      }
    }
    renderView();
    if (move) { const cells = [...document.querySelectorAll('td[data-cell]')], k = cells.findIndex(c => c.dataset.cell === td.dataset.cell); const n = cells[k + move]; if (n) editCell(n); }
  };
  inp.onkeydown = (ev) => {
    if (ev.key === 'Enter') { ev.preventDefault(); commit(inp.value); }
    else if (ev.key === 'Escape') { ev.preventDefault(); ev.stopPropagation(); commit(false); }
    else if (ev.key === 'Tab') { ev.preventDefault(); commit(inp.value, ev.shiftKey ? -1 : 1); }
  };
  inp.onblur = () => setTimeout(() => commit(inp.value), 120);
  td.querySelector('.nullbtn').onmousedown = (ev) => { ev.preventDefault(); commit(null); };
}
function buildChanges() {
  const d = D(), r = d.result, pk = pkCols(), e = d.ed;
  const keyOf = (i) => Object.fromEntries(pk.map(c => [c, r.rows[i][r.columns.indexOf(c)]]));
  return { schema: d.schema, table: d.table,
    updates: Object.entries(e.upd).filter(([i]) => !e.del.has(+i)).map(([i, set]) => ({ key: keyOf(+i), set })),
    deletes: [...e.del].map(keyOf), inserts: e.ins.filter(o => Object.keys(o).length) };
}
async function reviewAndSave() {
  const ch = buildChanges();
  if (!ch.updates.length && !ch.deletes.length && !ch.inserts.length) return toast('Nothing to save: new rows are empty', 'warn');
  const sql = await act(() => dcall('data.preview', ch), 'Review');
  if (!sql) return;
  const n = ch.updates.length + ch.deletes.length + ch.inserts.length;
  const ok = await dialog(`<h3>Save ${plural(n, 'change')} to ${esc(D().table)}?</h3>
    <p class="note">These statements run in one transaction. If any row changed or disappeared since you loaded it, nothing is saved. ${backupNote()}</p>
    <pre class="mini sqlprev">${esc(sql.join('\n'))}</pre>
    ${ch.deletes.length ? `<p class="note warn">${icon.alert} ${plural(ch.deletes.length, 'row')} will be deleted.</p>` : ''}
    <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn ghost" data-dlg="cancel">Keep editing</button><button class="btn primary ${ch.deletes.length ? 'danger-fill' : ''}" data-dlg="ok">Save ${plural(n, 'change')}</button></div>`);
  if (!ok) return;
  const res = await act(() => dchange('data.save', ch), 'Save');
  if (!res) return;
  toast(`Saved to ${D().table}: ${[res.updated && res.updated + ' updated', res.inserted && res.inserted + ' added', res.deleted && res.deleted + ' deleted'].filter(Boolean).join(', ')} · ${res.ms} ms`, 'ok', putBack(res));
  D().ed = newEdits();
  await dataLoadRows();
  D().tables = await act(() => dcall('data.tables', { schema: D().schema })) || D().tables; renderView();
}
/* --- Rule Builder. A nested filter that
   reads like a sentence: Where, and, or, groups inside groups, drag or arrow-key rules into place, undo
   anything, and watch the SQL, JSON and plain English rewrite themselves. The service runs it with every
   value bound and every column checked (dbclient treeSQL).  --- */
const RB_MAX_DEPTH = 2;
let rbSeq = 0;
const rbId = () => 'n' + (++rbSeq);
// What kind of field a column is, from its SQL type
function rbKind(col) {
  const t = (col.type || '').toLowerCase();
  if (/^enum\(/.test(t)) return 'enum';
  if (/^(tinyint\(1\)|bool|boolean)/.test(t)) return 'boolean';
  if (/int|decimal|numeric|float|double|real|serial|money/.test(t)) return 'number';
  if (/date|time|year/.test(t)) return 'date';
  return 'text';
}
const rbEnumOptions = (col) => [...(col.type || '').matchAll(/'((?:[^']|'')*)'/g)].map(m => m[1].replace(/''/g, "'"));
const RB_OPS = {
  text: [['contains', 'contains'], ['notcontains', 'doesn’t contain'], ['=', 'equals'], ['!=', 'doesn’t equal'], ['starts', 'starts with'], ['ends', 'ends with'], ['in', 'is any of'], ['empty', 'is empty'], ['notempty', 'is not empty']],
  number: [['=', 'equals'], ['!=', 'doesn’t equal'], ['>', 'more than'], ['>=', 'at least'], ['<', 'less than'], ['<=', 'at most'], ['between', 'between'], ['in', 'is any of'], ['null', 'is empty'], ['notnull', 'is not empty']],
  date: [['=', 'is on'], ['>', 'is after'], ['<', 'is before'], ['between', 'is between'], ['null', 'is empty'], ['notnull', 'is not empty']],
  enum: [['=', 'equals'], ['!=', 'doesn’t equal'], ['in', 'is any of'], ['notin', 'is none of'], ['null', 'is empty']],
  boolean: [['=', 'is'], ['null', 'is empty']],
};
const RB_ICON = { text: 'textCursor', number: 'hash', date: 'calendar', enum: 'list', boolean: 'circleDot' };
const rbArity = (op) => ['null', 'notnull', 'empty', 'notempty'].includes(op) ? 'none' : op === 'between' ? 'two' : ['in', 'notin'].includes(op) ? 'list' : 'one';
const RB = () => D().rb;
function rbFields() { return (D().structure?.columns || []).map(c => ({ name: c.name, kind: rbKind(c), options: rbEnumOptions(c) })); }
const rbField = (name) => rbFields().find(f => f.name === name);
function rbNewRule() { const f = rbFields()[0]; return { id: rbId(), kind: 'rule', column: f?.name || '', op: RB_OPS[f?.kind || 'text'][0][0], value: '', values: [] }; }
function rbInit() { D().rb = { root: { id: rbId(), kind: 'group', combinator: 'and', not: false, children: [] }, past: [], future: [], tab: store.get('rbTab', 'sql'), open: true }; }
function rbFind(id, n = RB().root, parent = null, depth = 0) {
  if (n.id === id) return { node: n, parent, depth };
  if (n.kind === 'group') for (const ch of n.children) { const r = rbFind(id, ch, n, depth + 1); if (r) return r; }
  return null;
}
const rbClone = (n) => n.kind === 'group' ? { ...n, id: rbId(), children: n.children.map(rbClone) } : { ...n, id: rbId(), values: [...n.values] };
// Every change goes through here: history for undo, then the view and the rows
function rbChange(fn, { redraw = true } = {}) {
  const rb = RB();
  rb.past.push(JSON.stringify(rb.root)); if (rb.past.length > 60) rb.past.shift();
  rb.future = [];
  fn();
  rbAfter(redraw);
}
function rbUndo(dir = -1) {
  const rb = RB(), from = dir < 0 ? rb.past : rb.future, to = dir < 0 ? rb.future : rb.past;
  if (!from.length) return;
  to.push(JSON.stringify(rb.root)); rb.root = JSON.parse(from.pop());
  rbAfter(true);
}
function rbAfter(redraw) {
  if (redraw) rbRedraw(); else rbRedrawOut();
  clearTimeout(rbAfter.t); rbAfter.t = setTimeout(rbApply, 350);
}
// The tree the service runs: only complete rules (incomplete ones are skipped, as the output says)
function rbComplete(r) { const a = rbArity(r.op); return a === 'none' || (a === 'one' && r.value !== '') || (a === 'two' && r.values[0] && r.values[1]) || (a === 'list' && r.values.length > 0); }
function rbWire(n) {
  if (n.kind === 'rule') return rbComplete(n) ? { kind: 'rule', column: n.column, op: n.op, value: n.value, values: n.values.filter(v => v !== '') } : null;
  const children = n.children.map(rbWire).filter(Boolean);
  return children.length ? { kind: 'group', combinator: n.combinator, not: n.not, children } : null;
}
let rbApplied = '';
async function rbApply() {
  const w = JSON.stringify(rbWire(RB().root));
  if (w === rbApplied) return;
  if (!await guardEdits()) return;
  rbApplied = w; D().page = 0; dataLoadRows();
}
/* output: SQL (with the connection's own placeholders), JSON and plain English */
function rbDialect() { const c = D().conns?.find(x => x.id === D().conn); return c?.driver || 'mysql'; }
function rbEncode(n, params, dialect) {
  const qi = (c) => dialect === 'mysql' ? '`' + c.replace(/`/g, '``') + '`' : '"' + c.replace(/"/g, '""') + '"';
  const ph = (v) => { params.push(v); return dialect === 'postgres' ? '$' + params.length : '?'; };
  if (n.kind === 'group') {
    const parts = n.children.map(ch => rbEncode(ch, params, dialect)).filter(Boolean);
    if (!parts.length) return '';
    const s = parts.length === 1 && !n.not ? parts[0] : '(' + parts.join(n.combinator === 'or' ? ' OR ' : ' AND ') + ')';
    return n.not ? 'NOT ' + (parts.length === 1 ? '(' + parts[0] + ')' : s) : s;
  }
  if (!rbComplete(n)) return '';
  const q = qi(n.column), vs = n.values.filter(v => v !== '');
  switch (n.op) {
    case 'contains': return `${q} LIKE ${ph('%' + n.value + '%')}`;
    case 'notcontains': return `${q} NOT LIKE ${ph('%' + n.value + '%')}`;
    case 'starts': return `${q} LIKE ${ph(n.value + '%')}`;
    case 'ends': return `${q} LIKE ${ph('%' + n.value)}`;
    case 'in': return `${q} IN (${vs.map(ph).join(', ')})`;
    case 'notin': return `${q} NOT IN (${vs.map(ph).join(', ')})`;
    case 'between': return `${q} BETWEEN ${ph(vs[0])} AND ${ph(vs[1])}`;
    case 'null': return `${q} IS NULL`;
    case 'notnull': return `${q} IS NOT NULL`;
    case 'empty': return `(${q} IS NULL OR ${q} = '')`;
    case 'notempty': return `(${q} IS NOT NULL AND ${q} <> '')`;
    default: return `${q} ${n.op === '!=' ? '<>' : n.op} ${ph(n.value)}`;
  }
}
// The top-level AND and OR each start a new line
function rbPretty(sql) {
  let depth = 0, quoted = false, out = '';
  for (let i = 0; i < sql.length; i++) {
    const ch = sql[i];
    if (ch === "'") quoted = !quoted;
    if (!quoted && ch === '(') depth++;
    if (!quoted && ch === ')') depth--;
    if (!quoted && depth === 0) { const rest = sql.slice(i), j = rest.startsWith(' AND ') ? 'AND' : rest.startsWith(' OR ') ? 'OR' : null; if (j) { out += `\n  ${j} `; i += j.length + 1; continue; } }
    out += ch;
  }
  return out;
}
function rbOutput() {
  const d = D(), params = [], dialect = rbDialect(), root = RB().root;
  const where = rbEncode({ ...root, children: root.children }, params, dialect).replace(/^\((.*)\)$/s, (m, inner) => root.not ? m : inner);
  const table = (dialect === 'mysql' ? '`' + d.table + '`' : '"' + d.table + '"');
  return { sql: where ? `SELECT * FROM ${table}\nWHERE ${rbPretty(where)}` : `SELECT * FROM ${table}`, params, json: JSON.stringify(rbWire(root) || { kind: 'group', combinator: 'and', children: [] }, null, 2), text: rbEnglish(root) || 'Every row' };
}
// The same filter with its values written in, for the SQL tab
function rbInlined() {
  const o = rbOutput(), lit = (v) => /^-?\d+(\.\d+)?$/.test(v) ? v : "'" + String(v).replace(/'/g, "''") + "'";
  let i = 0;
  return o.sql.replace(/\$\d+|\?/g, (m) => lit(o.params[m === '?' ? i++ : +m.slice(1) - 1])) + '\nLIMIT 100';
}
function rbEnglish(n, top = true) {
  if (n.kind === 'group') {
    const parts = n.children.map(ch => rbEnglish(ch, false)).filter(Boolean);
    if (!parts.length) return '';
    const s = parts.join(n.combinator === 'or' ? ', or ' : ', and ');
    return n.not ? `none of (${s})` : top || parts.length === 1 ? s : `(${s})`;
  }
  if (!rbComplete(n)) return '';
  const op = (RB_OPS[rbField(n.column)?.kind || 'text'].find(o => o[0] === n.op) || [n.op, n.op])[1];
  const vs = n.values.filter(v => v !== ''), a = rbArity(n.op);
  return `${n.column} ${op}${a === 'none' ? '' : a === 'two' ? ` ${vs[0]} and ${vs[1]}` : a === 'list' ? ` ${vs.join(', ')}` : ` ${n.value}`}`;
}
const rbHiSQL = (sql) => esc(sql).replace(/(\$\d+|\?)|(&#39;(?:[^&]|&(?!#39;))*&#39;)|\b(SELECT|FROM|WHERE|AND|OR|NOT|IN|LIKE|BETWEEN|IS|NULL)\b/g,
  (m, p, s, k) => p ? `<span class="rb-p">${p}</span>` : s ? `<span class="rb-s">${s}</span>` : `<span class="rb-k">${k}</span>`);
const rbHiJSON = (j) => esc(j).replace(/(&quot;(?:[^&]|&(?!quot;))*&quot;)(\s*:)?|\b(-?\d+(?:\.\d+)?|true|false|null)\b/g,
  (m, s, colon, lit) => s ? (colon ? `<span class="rb-key">${s}${colon}</span>` : `<span class="rb-s">${s}</span>`) : `<span class="rb-p">${lit}</span>`);
/* view */
const RB_SEL = (attrs, opts, cur, cls = '') => `<label class="rb-sel ${cls}"><select ${attrs}>${opts.map(([v, l]) => `<option value="${esc(v)}" ${String(cur) === String(v) ? 'selected' : ''}>${esc(l)}</option>`).join('')}</select>${icon.chevronsUD || ''}</label>`;
function rbValueEditor(r, f) {
  const a = rbArity(r.op), kind = f?.kind || 'text', type = kind === 'number' ? 'text" inputmode="decimal' : kind === 'date' ? 'date' : 'text';
  const inp = (attr, v, ph, lab) => `<input class="rb-in" type="${type}" ${attr} value="${esc(v)}" placeholder="${ph}" spellcheck="false" autocomplete="off" aria-label="${esc(lab)}">`;
  if (a === 'none') return '';
  if (a === 'two') return `<div class="rb-two">${inp(`data-rbv="${r.id}" data-i="0"`, r.values[0] || '', kind === 'number' ? '0' : 'From', r.column + ' from')}<span>and</span>${inp(`data-rbv="${r.id}" data-i="1"`, r.values[1] || '', kind === 'number' ? '0' : 'To', r.column + ' to')}</div>`;
  if (kind === 'boolean') return RB_SEL(`data-rbval="${r.id}" aria-label="${esc(r.column)}"`, [['', 'Choose…'], ['1', 'Yes'], ['0', 'No']], r.value);
  if (kind === 'enum' && a === 'one') return RB_SEL(`data-rbval="${r.id}" aria-label="${esc(r.column)}"`, [['', 'Choose…'], ...f.options.map(o => [o, o])], r.value);
  if (kind === 'enum' && a === 'list') return `<div class="rb-multi" role="group" aria-label="${esc(r.column)} values">${f.options.map(o => `<button class="${r.values.includes(o) ? 'on' : ''}" data-rbopt="${r.id}" data-v="${esc(o)}" aria-pressed="${r.values.includes(o)}">${esc(o)}</button>`).join('')}</div>`;
  if (a === 'list') return inp(`data-rblist="${r.id}"`, r.values.join(', '), 'Comma, separated', r.column + ' values');
  return inp(`data-rbval="${r.id}"`, r.value, kind === 'number' ? '0' : 'Value', r.column);
}
function rbConnector(g, i, node) {
  const grp = node.kind === 'group' ? ' grp' : '';
  if (i === 0) return `<span class="rb-con${grp}">Where</span>`;
  if (i === 1) return `<button class="rb-con rb-toggle${grp}" data-rbcomb="${g.id}" aria-label="Combine with ${g.combinator === 'and' ? 'or' : 'and'} instead"><span>${g.combinator}</span>${icon.chevronsUD || ''}</button>`;
  return `<span class="rb-con rb-word${grp}">${g.combinator}</span>`;
}
function rbRule(r) {
  const fields = rbFields(), f = rbField(r.column), kind = f?.kind || 'text';
  return `<div class="rb-rule" data-rbnode="${r.id}"><button class="rb-grip" draggable="true" data-rbgrip="${r.id}" aria-label="Move rule on ${esc(r.column)}. Drag, or use the arrow keys.">${icon.grip}</button>
    ${RB_SEL(`data-rbcol="${r.id}" aria-label="Field"`, fields.map(x => [x.name, x.name]), r.column, 'f')}${''}
    ${RB_SEL(`data-rbop="${r.id}" aria-label="Operator"`, RB_OPS[kind], r.op, 'o')}
    <div class="rb-val ${rbArity(r.op) === 'none' ? 'hide' : ''}">${rbValueEditor(r, f)}</div>
    <button class="rb-more" data-rbmenu="${r.id}" aria-label="Actions for rule on ${esc(r.column)}">${MORE}</button></div>`;
}
function rbGroup(g, depth) {
  const list = `<div class="rb-list">${g.children.map((ch, i) => `<div class="rb-item">${rbConnector(g, i, ch)}<div class="rb-node">${ch.kind === 'group' ? rbGroup(ch, depth + 1) : rbRule(ch)}</div></div>`).join('')}
    ${g.children.length ? '' : `<div class="rb-empty" data-rbzone="${g.id}">${depth === 0 ? 'No rules yet, so every row matches.' : 'Empty group. Add a rule or drop one here.'}</div>`}</div>`;
  if (depth === 0) return `${list}<div class="rb-adds ${g.children.length ? 'ind' : ''}"><button class="btn sm" data-rbadd="${g.id}">${icon.plus}Add rule</button><button class="btn ghost sm" data-rbaddg="${g.id}">${icon.folderPlus}Add group</button></div>`;
  const summary = g.not ? 'None of these' : g.combinator === 'and' ? 'All of these' : 'Any of these';
  return `<div class="rb-group" data-rbnode="${g.id}"><div class="rb-gh"><button class="rb-grip" draggable="true" data-rbgrip="${g.id}" aria-label="Move group. Drag, or use the arrow keys.">${icon.grip}</button><span class="rb-sum">${summary}</span>
      <button class="rb-more" data-rbadd="${g.id}" aria-label="Add rule to group" title="Add rule">${icon.plus}</button><button class="rb-more" data-rbmenu="${g.id}" aria-label="Group actions">${MORE}</button></div>
    <div class="rb-gb">${list}</div></div>`;
}
function rbOutHTML() {
  const rb = RB(), o = rbOutput(), incomplete = (function count(n) { return n.kind === 'rule' ? (rbComplete(n) ? 0 : 1) : n.children.reduce((a, c) => a + count(c), 0); })(rb.root);
  const tab = rb.tab, body = tab === 'sql' ? `<pre class="rb-code">${rbHiSQL(o.sql)}</pre>${incomplete ? `<p class="note">Skipping ${plural(incomplete, 'incomplete rule')} until ${incomplete === 1 ? 'it has' : 'they have'} a value.</p>` : ''}
      ${o.params.length ? `<div class="rb-params">${o.params.map((p, i) => `<span><b>${rbDialect() === 'postgres' ? '$' + (i + 1) : '?' + (i + 1)}</b>${esc(JSON.stringify(p))}</span>`).join('')}</div>` : ''}`
    : tab === 'json' ? `<pre class="rb-code">${rbHiJSON(o.json)}</pre>` : `<p class="rb-text">${esc(o.text)}</p>`;
  return `<div class="rb-oh"><div class="rb-tabs" role="tablist">${[['sql', 'SQL'], ['json', 'JSON'], ['text', 'Plain English']].map(([k, l]) => `<button role="tab" data-rbtab="${k}" class="${tab === k ? 'on' : ''}" aria-selected="${tab === k}">${l}</button>`).join('')}</div>
    <span class="spacer"></span><button class="btn ghost sm" data-rbtosql="1" title="Open this query in the SQL tab, values written in">${icon.code}Edit as SQL</button><button class="rb-more" data-rbcopy="1" aria-label="Copy">${icon.copy}</button></div>
    <div class="rb-ob">${body}</div>`;
}
function rbCountText() {
  const d = D(), r = d.result, rules = (function count(n) { return n.kind === 'rule' ? 1 : n.children.reduce((a, c) => a + count(c), 0); })(RB().root);
  const all = d.tables.find(t => t.name === d.table)?.rows;
  if (!rules) return all ? `${all.toLocaleString()} rows, no filter` : 'No filter';
  return r && !r.error && r.total >= 0 ? `${r.total.toLocaleString()}${all ? ` of ${all.toLocaleString()}` : ''} rows match` : plural(rules, 'rule');
}
function ruleBuilder() {
  const d = D(); if (!d.rb) rbInit();
  const rb = RB();
  return `<div class="rb" id="rb"><div class="rb-h"><div><h3>Filter ${esc(d.table)}</h3><p class="rb-count">${esc(rbCountText())}</p></div><span class="spacer"></span>
      <button class="rb-more" data-rbundo="-1" ${rb.past.length ? '' : 'disabled'} title="Undo (${MOD}Z)" aria-label="Undo">${icon.undo}</button><button class="rb-more" data-rbundo="1" ${rb.future.length ? '' : 'disabled'} title="Redo (⇧${MOD}Z)" aria-label="Redo">${icon.redo || icon.fwd}</button></div>
    <div class="rb-body">${rbGroup(rb.root, 0)}</div><div class="rb-out" id="rbOut">${rbOutHTML()}</div></div>`;
}
// The focused control inside the builder (found again after a redraw by its data-rb attributes) and its caret
function rbFocusKey() {
  const a = document.activeElement;
  return a && $('#rb')?.contains(a) ? { key: [...a.attributes].filter(x => x.name.startsWith('data-rb') || x.name === 'data-i').map(x => `[${x.name}="${CSS.escape(x.value)}"]`).join(''), pos: a.selectionStart, text: a.tagName === 'INPUT' ? a.value : null, snap: a._rbSnap } : null;
}
function rbRefocus(k, typing) {
  const n = k?.key && $('#rb ' + k.key); if (!n) return;
  n.focus();
  if (typing && k.text != null) { n.value = k.text; n._rbSnap = k.snap; } // the rule holds trimmed text: keep a space or comma just typed, and one undo step
  if (k.pos != null && n.setSelectionRange) try { n.setSelectionRange(k.pos, k.pos); } catch (_) { /* date inputs */ }
}
// Redraw the builder in place, keeping focus on the same control
function rbRedraw() {
  const el = $('#rb'); if (!el) return renderView();
  const keep = rbFocusKey();
  el.outerHTML = ruleBuilder();
  rbRefocus(keep);
  $('#view')._html = viewData();
}
function rbRedrawOut() { const o = $('#rbOut'); if (o) o.innerHTML = rbOutHTML(); const c = $('#rb .rb-count'); if (c) c.textContent = rbCountText(); }
/* events */
function rbMove(id, delta) {
  const f = rbFind(id); if (!f?.parent) return;
  const sib = f.parent.children, i = sib.indexOf(f.node), j = i + delta;
  if (j < 0 || j >= sib.length) return;
  rbChange(() => { sib.splice(i, 1); sib.splice(j, 0, f.node); });
  setTimeout(() => $(`#rb [data-rbgrip="${id}"]`)?.focus());
}
function rbMenu(anchor, id) {
  const f = rbFind(id), g = f.node.kind === 'group';
  menuAt(anchor, g ? `<button data-rbm="addg|${id}" ${f.depth >= RB_MAX_DEPTH ? 'disabled' : ''}>${icon.folderPlus}<span>Add nested group</span></button><button data-rbm="dup|${id}">${icon.copy}<span>Duplicate group</span></button>
      <button data-rbm="not|${id}">${f.node.not ? icon.check : '<span style="width:15px"></span>'}<span>Match none of these</span></button><hr><button data-rbm="del|${id}" class="danger">${icon.trash}<span>Delete group</span></button>`
    : `<button data-rbm="dup|${id}">${icon.copy}<span>Duplicate</span></button><hr><button data-rbm="del|${id}" class="danger">${icon.trash}<span>Delete rule</span></button>`);
}
async function rbClick(t, d) {
  if (d.rbadd !== undefined) { const g = rbFind(d.rbadd).node; const r = rbNewRule(); rbChange(() => g.children.push(r)); return setTimeout(() => $(`#rb [data-rbcol="${r.id}"]`)?.focus()); }
  if (d.rbaddg !== undefined) { const g = rbFind(d.rbaddg).node; return rbChange(() => g.children.push({ id: rbId(), kind: 'group', combinator: 'or', not: false, children: [rbNewRule()] })); }
  if (d.rbcomb) { const g = rbFind(d.rbcomb).node; return rbChange(() => { g.combinator = g.combinator === 'and' ? 'or' : 'and'; }); }
  if (d.rbmenu) return rbMenu(t, d.rbmenu);
  if (d.rbm) {
    $('#menu').classList.remove('open');
    const [what, id] = d.rbm.split('|'), f = rbFind(id); if (!f) return;
    if (what === 'del') return rbChange(() => f.parent.children.splice(f.parent.children.indexOf(f.node), 1));
    if (what === 'dup') return rbChange(() => f.parent.children.splice(f.parent.children.indexOf(f.node) + 1, 0, rbClone(f.node)));
    if (what === 'not') return rbChange(() => { f.node.not = !f.node.not; });
    if (what === 'addg') return rbChange(() => f.node.children.push({ id: rbId(), kind: 'group', combinator: 'or', not: false, children: [rbNewRule()] }));
  }
  if (d.rbopt) { const r = rbFind(d.rbopt).node, v = d.v; return rbChange(() => { r.values = r.values.includes(v) ? r.values.filter(x => x !== v) : [...r.values, v]; }); }
  if (d.rbundo) return rbUndo(+d.rbundo);
  if (d.rbtab) { RB().tab = d.rbtab; store.set('rbTab', d.rbtab); return rbRedrawOut(); }
  if (d.rbcopy) { const o = rbOutput(), tab = RB().tab; await act(() => bridge.copy(tab === 'sql' ? o.sql : tab === 'json' ? o.json : o.text)); return toast('Copied'); }
  if (d.rbtosql) { const D2 = D(); D2.sql = rbInlined(); D2.tab = 'sql'; renderView(); return setTimeout(() => $('#dSQL')?.focus(), 20); }
  if (d.rbtoggle) { const D2 = D(); if (!D2.rb) { rbInit(); D2.rb.open = false; D2.rb.root.children.push(rbNewRule()); } D2.rb.open = !D2.rb.open; renderView(); return setTimeout(() => { if (!$('#rb')?.contains(document.activeElement)) $('#rb [data-rbcol]')?.focus(); }, 30); } // not if the person has already clicked into a field
}
document.addEventListener('change', (e) => {
  const t = e.target, d = t.dataset;
  if (d.rbcol) { const r = rbFind(d.rbcol).node, from = rbField(r.column)?.kind, f = rbField(t.value);
    return rbChange(() => { r.column = t.value; if (from !== f.kind || !RB_OPS[f.kind].some(o => o[0] === r.op)) r.op = RB_OPS[f.kind][0][0]; r.value = ''; r.values = []; }); } // another kind of column: its own first condition
  if (d.rbop) { const r = rbFind(d.rbop).node, from = rbArity(r.op), to = rbArity(t.value); return rbChange(() => { r.op = t.value; if (from !== to) { if (to === 'list' && r.value) r.values = [r.value]; else if (to === 'one' && r.values[0]) r.value = r.values[0]; if (to === 'two') r.values = [r.value || '', '']; } }); }
  if (d.rbval && t.tagName === 'SELECT') { const r = rbFind(d.rbval).node; return rbChange(() => { r.value = t.value; }); }
});
// Typing updates the query and the output as you go; the history keeps one step per field you edit
document.addEventListener('focusin', (e) => { if (e.target.closest?.('#rb input')) e.target._rbSnap = JSON.stringify(RB().root); });
document.addEventListener('input', (e) => {
  const t = e.target, d = t.dataset;
  if (t._rbSnap && t.closest('#rb')) { const rb = RB(); rb.past.push(t._rbSnap); rb.future = []; t._rbSnap = null; } // one undo step per field edit
  if (d.rbval !== undefined && t.tagName === 'INPUT') { rbFind(d.rbval).node.value = t.value.trim(); return rbAfter(false); }
  if (d.rbv !== undefined) { const r = rbFind(d.rbv).node; r.values[+d.i] = t.value.trim(); return rbAfter(false); }
  if (d.rblist !== undefined) { rbFind(d.rblist).node.values = t.value.split(',').map(x => x.trim()).filter(Boolean); return rbAfter(false); }
});
document.addEventListener('keydown', (e) => {
  if (!e.target.closest?.('#rb')) return;
  const g = e.target.dataset?.rbgrip;
  if (g && (e.key === 'ArrowUp' || e.key === 'ArrowDown')) { e.preventDefault(); e.stopPropagation(); return rbMove(g, e.key === 'ArrowUp' ? -1 : 1); }
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'z' && !e.target.closest('input, textarea')) { e.preventDefault(); e.stopPropagation(); rbUndo(e.shiftKey ? 1 : -1); }
}, true);
// Drag a rule or group by its grip onto another rule (before or after it) or into an empty group
let rbDrag = null;
document.addEventListener('dragstart', (e) => { const g = e.target.closest?.('[data-rbgrip]'); if (!g) return; rbDrag = g.dataset.rbgrip; e.dataTransfer.effectAllowed = 'move'; e.dataTransfer.setData('text/plain', rbDrag); g.closest('[data-rbnode]')?.classList.add('dragging'); });
document.addEventListener('dragend', () => { rbDrag = null; document.querySelectorAll('#rb .dragging, #rb .drop-before, #rb .drop-after, #rb .drop-in').forEach(n => n.classList.remove('dragging', 'drop-before', 'drop-after', 'drop-in')); });
document.addEventListener('dragover', (e) => {
  if (!rbDrag) return;
  const zone = e.target.closest?.('[data-rbzone]'), node = e.target.closest?.('#rb [data-rbnode]');
  document.querySelectorAll('#rb .drop-before, #rb .drop-after, #rb .drop-in').forEach(n => n.classList.remove('drop-before', 'drop-after', 'drop-in'));
  if (zone) { e.preventDefault(); zone.classList.add('drop-in'); return; }
  if (!node || node.dataset.rbnode === rbDrag || node.closest(`[data-rbnode="${rbDrag}"]`)) return;
  e.preventDefault();
  const r = node.getBoundingClientRect(); node.classList.add(e.clientY < r.top + r.height / 2 ? 'drop-before' : 'drop-after');
});
document.addEventListener('drop', (e) => {
  if (!rbDrag) return;
  const zone = e.target.closest?.('[data-rbzone]'), node = e.target.closest?.('#rb [data-rbnode]'), id = rbDrag, src = rbFind(id);
  e.preventDefault(); rbDrag = null;
  if (!src) return;
  if (zone) { const g = rbFind(zone.dataset.rbzone).node; return rbChange(() => { src.parent.children.splice(src.parent.children.indexOf(src.node), 1); g.children.push(src.node); }); }
  if (!node || node.dataset.rbnode === id) return;
  const dst = rbFind(node.dataset.rbnode), before = e.clientY < node.getBoundingClientRect().top + node.getBoundingClientRect().height / 2;
  if (src.node.kind === 'group' && dst.depth > RB_MAX_DEPTH - 1) return toast('Groups can’t go that deep', 'warn');
  rbChange(() => { src.parent.children.splice(src.parent.children.indexOf(src.node), 1); const sib = dst.parent.children; sib.splice(sib.indexOf(dst.node) + (before ? 0 : 1), 0, src.node); });
});

/* SQL editor: autocomplete for keywords, tables and columns */
const SQLKW = 'SELECT FROM WHERE AND OR NOT NULL IS IN LIKE BETWEEN ORDER BY GROUP HAVING LIMIT OFFSET JOIN LEFT RIGHT INNER OUTER ON AS DISTINCT COUNT SUM AVG MIN MAX INSERT INTO VALUES UPDATE SET DELETE CREATE TABLE ALTER DROP INDEX DESC ASC UNION ALL EXISTS CASE WHEN THEN ELSE END WITH SHOW DESCRIBE EXPLAIN'.split(' ');
function acWords() {
  const d = D(), w = new Set(SQLKW);
  for (const t of d.tables) w.add(t.name);
  for (const list of Object.values(d.cols)) for (const c of list) w.add(c);
  return [...w];
}
function acUpdate(ta) {
  const d = D(), before = ta.value.slice(0, ta.selectionStart), m = before.match(/([A-Za-z_][\w]*)\.?([\w]*)$/);
  const dot = before.match(/([A-Za-z_]\w*)\.(\w*)$/);
  let word, list;
  if (dot) { // table.column: load that table's columns once
    const t = dot[1]; word = dot[2];
    if (!d.cols[t] && d.tables.some(x => x.name === t)) { d.cols[t] = []; act(async () => { const st = await dcall('data.structure', { schema: d.schema, table: t }); d.cols[t] = st.columns.map(c => c.name); acUpdate(ta); }); }
    list = (d.cols[t] || []).filter(c => c.toLowerCase().startsWith(word.toLowerCase()) && c !== word);
  } else if (m && m[1].length >= 2) {
    word = m[1]; const lw = word.toLowerCase();
    list = acWords().filter(x => x.toLowerCase().startsWith(lw) && x.toLowerCase() !== lw).sort((a, b) => a.length - b.length);
  }
  const box = $('#acBox');
  if (!list?.length) { d.ac = null; if (box) box.hidden = true; return; }
  d.ac = { word, list: list.slice(0, 8), sel: 0 };
  acDraw(ta);
}
function acDraw(ta) {
  const d = D(), box = $('#acBox'); if (!box || !d.ac) return;
  const p = caretXY(ta);
  box.hidden = false; box.style.left = Math.min(p.x, ta.clientWidth - 220) + 'px'; box.style.top = (p.y + 20) + 'px';
  box.innerHTML = d.ac.list.map((w, i) => `<div class="ac ${i === d.ac.sel ? 'sel' : ''}" data-ac="${i}">${SQLKW.includes(w) ? icon.code : d.tables.some(t => t.name === w) ? icon.table : icon.columns}<span>${esc(w)}</span></div>`).join('');
}
function acAccept(ta, i) {
  const d = D(); if (!d.ac) return;
  const w = d.ac.list[i ?? d.ac.sel], pos = ta.selectionStart, start = pos - d.ac.word.length;
  const ins = SQLKW.includes(w) ? w + ' ' : w;
  ta.value = ta.value.slice(0, start) + ins + ta.value.slice(pos);
  ta.selectionStart = ta.selectionEnd = start + ins.length;
  d.sql = ta.value; d.ac = null; $('#acBox').hidden = true; ta.focus();
}
// Pixel position of the caret inside a textarea (mirror element)
function caretXY(ta) {
  const m = document.createElement('div'), cs = getComputedStyle(ta);
  for (const p of ['font', 'padding', 'border', 'lineHeight', 'letterSpacing', 'whiteSpace', 'wordWrap', 'boxSizing']) m.style[p] = cs[p];
  Object.assign(m.style, { position: 'absolute', visibility: 'hidden', whiteSpace: 'pre-wrap', width: ta.clientWidth + 'px', top: 0, left: 0 });
  m.textContent = ta.value.slice(0, ta.selectionStart);
  const s = document.createElement('span'); s.textContent = '​'; m.append(s);
  ta.parentElement.append(m);
  const r = { x: s.offsetLeft, y: s.offsetTop - ta.scrollTop };
  m.remove(); return r;
}
function showSQLHistory(anchor) {
  const h = store.get('sqlHistory', []).filter(x => x.conn === D().conn);
  menuAt(anchor, h.length ? `<div class="menu-list" style="max-height:340px">${h.slice(0, 25).map((x, i) => `<button data-sqlh="${i}" title="${esc(x.sql)}"><span class="mono-s">${esc(x.sql.replace(/\s+/g, ' ').slice(0, 70))}</span><span class="kb">${ago(x.at)}</span></button>`).join('')}</div><hr><button data-sqlhclear="1">${icon.trash}<span>Clear history</span></button>`
    : '<div class="menu-empty">Queries you run on this connection appear here.</div>', 'wide');
}
function viewData() {
  const d = D();
  if (!d.conns) return '<div class="pad"><span class="skeleton" style="width:30%"></span></div>';
  if (!d.conns.length) return emptyState({ fig: 'plug', ic: 'table', title: 'No database connections', text: 'Browse MySQL, MariaDB, PostgreSQL or SQLite. Connections are read-only until you allow changes.',
    actions: `<button class="btn primary" data-cmd="dnewconn">${icon.plus}New connection</button>` });
  const conn = d.conns.find(c => c.id === d.conn);
  const lock = conn?.read_only
    ? `<button class="chip" data-cmd="dwrite" title="Read-only: changes are blocked by the server. Click to allow changes.">${icon.lock}Read-only</button>`
    : `<button class="chip warn" data-cmd="dreadonly" title="Changes allowed. Click to make read-only again.">${icon.unlock}Changes allowed</button>`;
  const tables = d.tables.filter(t => !d.tfilter || t.name.toLowerCase().includes(d.tfilter.toLowerCase()));
  const left = `<aside class="dpane">
    <div class="form-row" style="gap:6px;flex-wrap:nowrap"><select class="input" id="dConn" style="flex:1" aria-label="Connection">${d.conns.map(c => `<option value="${esc(c.id)}" ${c.id === d.conn ? 'selected' : ''}>${esc(c.name)}</option>`).join('')}</select>
      <button class="tb-btn" data-cmd="dnewconn" title="New connection">${icon.plus}</button>${conn && !conn.builtin ? `<button class="tb-btn" data-cmd="ddelconn" title="Remove connection">${icon.trash}</button>` : ''}</div>
    <div class="form-row dp-status" style="margin:8px 0;justify-content:space-between">${d.info ? `<span class="note dotted"><span class="dot on"></span><span class="ellipsis">${esc(d.info.server)}</span></span>` : d.err ? '<span class="note dotted"><span class="dot err"></span>Not connected</span>' : '<span class="note"><span class="spinner" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i></span></span>'}${lock}</div>
    ${d.schemas.length ? `<select class="input" id="dSchema" style="width:100%" aria-label="Database">${d.schemas.map(x => `<option ${x === d.schema ? 'selected' : ''}>${esc(x)}</option>`).join('')}</select>` : ''}
    ${conn && d.info ? `<div class="form-row dp-tools">${UI.btn('Export', { ic: 'download2', kind: 'ghost', attrs: 'data-cmd="dexport"', title: `Export ${d.schema || conn.name} to a .sql file` })}${UI.btn('Import', { ic: 'import', kind: 'ghost', attrs: 'data-cmd="dimport"', title: conn.read_only ? 'Read-only: allow changes first' : `Import a .sql file into ${d.schema || conn.name}` })}</div>` : ''}
    ${d.tables.length ? `<select class="input dtsel" id="dTableSel" aria-label="Table"><option value="">Choose a table…</option>${d.tables.map(t => `<option ${t.name === d.table ? 'selected' : ''}>${esc(t.name)}</option>`).join('')}</select>` : ''}
    ${d.tables.length ? `<input class="input filter" id="dTFilter" placeholder="Filter tables" value="${esc(d.tfilter)}" style="width:100%;margin-top:8px" spellcheck="false" aria-label="Filter tables">` : ''}
    <div class="tlist">${tables.map(t => `<a data-dtable="${esc(t.name)}" class="${t.name === d.table ? 'on' : ''}">${icon[t.type === 'view' ? 'list' : 'table']}<span>${esc(t.name)}</span><span class="count">${t.rows ? t.rows.toLocaleString() : ''}</span></a>`).join('')}</div>
  </aside>`;
  let main;
  if (d.err) {
    const firstTime = d.needPw && conn && !conn.has_password;
    main = emptyState({ ic: firstTime ? 'key' : 'plug', fig: firstTime ? '' : 'plug', title: firstTime ? `Connect to ${conn.name}` : `Can’t connect to ${conn?.name || ''}`,
      text: firstTime ? `Enter the ${esc(conn.user || 'root')} password for this server once. Browsing is read-only.` : `<span role="alert">${esc(d.err)}</span>`,
      actions: d.needPw ? `<input class="input" id="dPw" type="password" placeholder="${esc(conn?.user || 'root')} password" style="width:220px" aria-label="Password"><button class="btn primary" data-cmd="dsavepw">Connect</button>` : `<button class="btn" data-cmd="dretry">${icon.refresh}Try again</button>`,
      hint: d.needPw ? 'Saved in the system keychain.' : esc(conn?.note || '') });
  } else {
    const tabs = `<div class="dtabs">${[['rows', 'Rows', 'table'], ['structure', 'Structure', 'columns'], ['sql', 'SQL', 'code']].map(([id, l, ic]) =>
      `<button data-dtab="${id}" class="${d.tab === id ? 'on' : ''}" ${id !== 'sql' && !d.table ? 'disabled' : ''}>${icon[ic]}${l}</button>`).join('')}
      <span class="spacer"></span>${d.table && d.tab !== 'sql' ? `<span class="note ellipsis">${esc(d.schema)}.${esc(d.table)}</span>` : ''}</div>`;
    let body = '';
    if (d.tab === 'rows') {
      if (!d.table) {
        const big = [...d.tables].sort((a, b) => b.rows - a.rows).slice(0, 6);
        body = emptyState({ ic: 'table', title: d.tables.length ? 'Pick a table' : 'No tables here', text: d.tables.length ? 'Choose a table on the left to see its rows, or write a query.' : 'This database has no tables yet.',
          actions: `<button class="btn" data-dtab="sql">${icon.code}Write SQL</button>`, hint: `<kbd>${MOD}K</kbd> then “Open table”` })
          + (big.length ? startCards('Largest tables', big.map(t => ({ ic: 'table', title: t.name, text: `${(t.rows || 0).toLocaleString()} rows${t.size_kb ? ' · ' + (t.size_kb > 1024 ? (t.size_kb / 1024).toFixed(1) + ' MB' : t.size_kb + ' KB') : ''}`, attrs: `data-dtable="${esc(t.name)}"` }))) : '');
      } else {
        const r = d.result, total = r?.total ?? 0, from = total ? d.page * d.size + 1 : 0, to = Math.min(total, (d.page + 1) * d.size);
        const edit = d.mode === 'edit', n = pending(), noKey = d.structure && !pkCols().length;
        const modeSeg = `<div class="seg mode" role="group" aria-label="Mode"><button data-cmd="dview" class="${edit ? '' : 'on'}" title="Browse only: nothing can change">${icon.eye}View</button>
          <button data-cmd="dedit" class="${edit ? 'on' : ''}" ${noKey ? 'disabled title="This table has no primary key, so rows can’t be identified safely. Use SQL."' : 'title="Change, add and delete rows; nothing is saved until you review it"'}>${icon.edit}Edit</button></div>`;
        const rules = d.rb ? (function count(n) { return n.kind === 'rule' ? 1 : n.children.reduce((a, c) => a + count(c), 0); })(d.rb.root) : 0, rbOpen = d.rb?.open;
        body = `<div class="dbar">${modeSeg}<button class="btn ghost sm ${rbOpen || rules ? 'active' : ''}" data-rbtoggle="1" aria-expanded="${!!rbOpen}" title="Filter rows with rules (and, or, groups)">${icon.listFilter}<span class="lbl">Filter</span>${rules ? `<span class="badge">${rules}</span>` : ''}</button>
          <span class="spacer"></span>${d.busy ? '<span class="spinner" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i></span>' : ''}<span class="note">${r && !r.error ? `${from.toLocaleString()} to ${to.toLocaleString()} of ${total.toLocaleString()}${r.ms !== undefined ? ` · ${r.ms} ms` : ''}` : ''}</span>
          <button class="tb-btn" data-cmd="dprev" title="Previous page" ${d.page > 0 ? '' : 'disabled'}>${icon.back}</button><button class="tb-btn" data-cmd="dnext" title="Next page" ${to < total ? '' : 'disabled'}>${icon.fwd}</button>
          <button class="tb-btn" data-cmd="dexport" title="Export rows">${icon.download2}</button></div>
          ${edit ? `<div class="editbar" role="status"><span class="pill">${icon.edit}Editing</span><span class="note">Click a cell to change it. Nothing is written until you review and save.</span><span class="spacer"></span>
            <button class="btn ghost sm" data-cmd="dinsert">${icon.plus}Row</button>
            ${n ? `<span class="note"><b>${plural(n, 'change')}</b></span><button class="btn ghost sm" data-cmd="ddiscard">Discard</button><button class="btn primary sm" data-cmd="dreview">${icon.save}Review & save</button>` : ''}</div>` : ''}
          ${d.structure && d.rb?.open ? `<div class="rb-wrap">${ruleBuilder()}</div>` : ''}
          ${rowsGrid()}`;
      }
    } else if (d.tab === 'structure') {
      const st = d.structure;
      body = st ? `<div class="pad"><div class="flat"><table class="t"><thead><tr><th>Column</th><th>Type</th><th>Null</th><th>Default</th><th>Key</th><th>Extra</th></tr></thead><tbody>
        ${st.columns.map(c => `<tr><td><b style="font-weight:500">${esc(c.name)}</b></td><td><code>${esc(c.type)}</code></td><td>${c.nullable ? 'yes' : ''}</td><td class="note">${c.default === null ? '' : esc(c.default)}</td><td>${c.key ? `<span class="chip mono">${esc(c.key)}</span>` : ''}</td><td class="note">${esc(c.extra)}</td></tr>`).join('')}
        </tbody></table></div>${st.indexes?.length ? `${UI.section({ title: 'Indexes' })}<div class="flat"><table class="t"><tbody>${st.indexes.map(i => `<tr><td><b style="font-weight:500">${esc(i.name)}</b></td><td>${i.unique ? '<span class="chip">unique</span>' : ''}</td><td class="note">${i.columns.map(esc).join(', ')}</td></tr>`).join('')}</tbody></table></div>` : ''}</div>` : '<div class="pad"><span class="skeleton" style="width:50%"></span></div>';
    } else {
      body = `<div class="sqlbox"><div class="sqlwrap"><textarea id="dSQL" class="sql" spellcheck="false" autocomplete="off" placeholder="SELECT * FROM ${esc(d.table || 'table')} LIMIT 50   (${MOD}↵ to run, Tab to complete)">${esc(d.sql)}</textarea><div class="acbox" id="acBox" hidden></div></div>
        <div class="dbar"><button class="btn primary" data-cmd="drun" ${d.busy ? 'disabled' : ''}>${icon.play}Run</button><span class="note">${MOD}↵</span>
          <button class="btn ghost sm" data-cmd="dhistory">${icon.history2}History</button>
          ${conn && !conn.read_only ? `<label class="form-row note" style="gap:6px"><input type="checkbox" id="dAllowWrite" ${d.allowWrite ? 'checked' : ''}> Allow this query to change data</label><span class="note" id="dBackupNote">${backupNote()}</span>` : '<span class="note">Read-only: queries can’t change anything.</span>'}
          <span class="spacer"></span>${d.qres ? `<span class="note">${d.qres.columns ? `${d.qres.rows.length.toLocaleString()} row${d.qres.rows.length === 1 ? '' : 's'}${d.qres.truncated ? ' (first 1,000)' : ''}` : ''} · ${d.qres.ms} ms</span><button class="tb-btn" data-cmd="dexportq" title="Export result">${icon.download2}</button>` : ''}</div></div>
        ${d.qerr ? `<p class="note warn" role="alert" style="padding:12px 20px">${esc(d.qerr)}</p>` : grid(d.qres, false)}`;
    }
    main = tabs + `<div class="dbody">${body}</div>`;
  }
  return `<div class="dataview">${left}<section class="dmain">${main}</section></div>`;
}
function toCSV(res) {
  const q = (v) => v === null ? '' : /[",\n]/.test(v) ? `"${v.replace(/"/g, '""')}"` : v;
  return [res.columns.map(q).join(','), ...res.rows.map(r => r.map(q).join(','))].join('\n');
}
// INSERT statements, or a reason why not: a value this window shows cut off or as 0x… would be written wrong.
function toSQL(res, table, mysql) {
  if (res.rows.some(r => r.some(v => v !== null && (/^0x[0-9a-f]*(… \(\d+ bytes\))?$/.test(v) || v.length >= MAXCELL)))) return { why: 'Some values are binary or too long to show in full. Use Databases → Export instead.' };
  const id = (n) => mysql ? '`' + n.replace(/`/g, '``') + '`' : '"' + n.replace(/"/g, '""') + '"';
  const val = (v) => v === null ? 'NULL' : "'" + (mysql ? v.replace(/\\/g, '\\\\') : v).replace(/'/g, "''") + "'";
  const head = `INSERT INTO ${id(table)} (${res.columns.map(id).join(', ')}) VALUES\n`, out = [];
  for (let i = 0; i < res.rows.length; i += 200) out.push(head + res.rows.slice(i, i + 200).map(r => `(${r.map(val).join(', ')})`).join(',\n') + ';\n');
  return { sql: out.join('') };
}
function showExportMenu(anchor, res, name) {
  if (!res?.columns) return;
  menuAt(anchor, `<button data-export="copy">${icon.copy}<span>Copy as CSV</span><span class="kb">${plural(res.rows.length, 'row')}</span></button>
    <button data-export="file" data-ename="${esc(name)}">${icon.download2}<span>Save as CSV file…</span></button>
    <button data-export="sql" data-ename="${esc(name)}">${icon.download2}<span>Save as SQL file…</span></button>`);
  exportRes = res;
}
let exportRes = null;
async function exportCSV(kind, name) {
  if (!exportRes) return;
  const sql = kind === 'sql', ext = sql ? '.sql' : '.csv';
  let csv;
  if (sql) {
    const r = toSQL(exportRes, name, rbDialect() === 'mysql');
    if (r.why) return toast(r.why, 'warn');
    csv = r.sql;
  } else csv = toCSV(exportRes);
  if (kind === 'copy') { await bridge.copy(csv); return toast(`Copied ${plural(exportRes.rows.length, 'row')} as CSV`); }
  if (window.go?.main?.App?.SaveText) { const p = await act(() => window.go.main.App.SaveText(name + ext, csv)); if (p) toast('Saved ' + p); return; }
  const a = document.createElement('a'); a.href = URL.createObjectURL(new Blob([csv], { type: sql ? 'application/sql' : 'text/csv' })); a.download = name + ext; a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 1000);
}
function connectionDialog() {
  return dialog(`<h3>New connection</h3>
    <div class="cform">
      <label>Name<input class="input" id="cName" placeholder="Production copy"></label>
      <label>Type<select class="input" id="cDriver"><option value="mysql">MySQL / MariaDB</option><option value="postgres">PostgreSQL</option><option value="sqlite">SQLite file</option></select></label>
      <label class="net">Host<input class="input" id="cHost" value="127.0.0.1"></label>
      <label class="net">Port<input class="input" id="cPort" placeholder="3306 / 5432" inputmode="numeric"></label>
      <label class="net">User<input class="input" id="cUser" value="root"></label>
      <label class="net">Password<input class="input" id="cPass" type="password" placeholder="Saved in the keychain"></label>
      <label class="net">Database<input class="input" id="cDb" placeholder="optional for MySQL"></label>
      <label class="my">Socket<input class="input" id="cSock" placeholder="optional, e.g. /tmp/mysql.sock"></label>
      <label class="pg" hidden>Encryption<select class="input" id="cSSL"><option value="">Required for remote servers (recommended)</option><option value="require">Always required</option><option value="verify-full">Required, and check the certificate</option><option value="disable">Off (server without TLS)</option></select></label>
      <label class="lite" hidden>File<input class="input" id="cFile" placeholder="/path/to/database.sqlite"></label>
      <label class="net full"><span class="form-row" style="gap:6px"><input type="checkbox" id="cSSH"> Connect through an SSH tunnel</span></label>
      <label class="ssh" hidden>SSH host<input class="input" id="cSSHHost" placeholder="user@server.example.com"></label>
      <label class="ssh" hidden>SSH port<input class="input" id="cSSHPort" placeholder="22" inputmode="numeric"></label>
    </div>
    <p class="note ssh" hidden>Uses your own <code>ssh</code> and its keys/agent (no passwords stored). Host and port above are as seen from the SSH server, e.g. 127.0.0.1:3306.</p>
    <label class="form-row note" style="margin-top:12px;gap:6px"><input type="checkbox" id="cRO" checked> Read-only (recommended: the server blocks every change)</label>
    <p class="note warn" id="cErr" role="alert"></p>
    <div class="form-row" style="justify-content:flex-end;margin-top:8px"><button class="btn ghost" data-dlg="cancel">Cancel</button><button class="btn primary" id="cSave">Save & connect</button></div>`);
}

/* --- agent --- */
function parseIntent(text) {
  const q = text.toLowerCase().trim();
  if (!q) return [];
  const found = S.sites.filter(s => q.includes(s.folder.toLowerCase()) || q.includes(s.domain.split('.')[0])).sort((a, b) => b.folder.length - a.folder.length)[0];
  const php = (q.match(/\b(\d)\.(\d)\b/) || [])[0];
  const out = [];
  const add = (label, iconName, run) => out.push({ label, icon: iconName, run, hint: 'Enter' });
  if (found && php && S.status?.php.some(p => p.version === php)) add(`Switch ${found.folder} to PHP ${php}`, 'php', () => updateSite(found.folder, { php }));
  if (found && /\b(start|turn on|switch on|enable|run)\b/.test(q)) add(`Switch on ${found.folder}`, 'power', () => updateSite(found.folder, { enabled: true }));
  if (found && /\b(stop|turn off|switch off|disable)\b/.test(q)) add(`Switch off ${found.folder}`, 'power', () => updateSite(found.folder, { enabled: false }));
  if (found && /\b(check|broken|down|slow|wrong|working|why|health)\b/.test(q)) add(`Health check: ${found.folder}`, 'doctor', async () => ({ checks: await bridge.call('sites.check', { folder: found.folder }) }));
  if (found && /\b(log|logs|error|errors)\b/.test(q)) add(`Show logs for ${found.folder}`, 'logs', () => { S.log = { kind: 'site-error', folder: found.folder }; navigate('logs'); return { nav: true }; });
  if (found && /\bopen\b/.test(q)) add(`Open ${found.folder} in browser`, 'globe', () => bridge.call('open', { folder: found.folder, app: 'browser' }));
  const dbName = (q.match(/\b(?:database|db)\s+([a-z0-9_]+)/) || [])[1];
  if (dbName && /\b(create|new|make|add)\b/.test(q)) add(`Create database ${dbName}`, 'db', async () => { const r = await bridge.call('db.create', { name: dbName }); S.dbs = null; loadDBs(); return { log: [`Created ${r.database} with its own login ${r.user}`] }; });
  const projName = (q.match(/\b(?:project|site)\s+([a-z0-9_-]+)/) || [])[1];
  if (projName && /\b(create|new|make|add)\b/.test(q) && !site(projName)) add(`Create project ${projName}`, 'compose', async () => { await bridge.call('sites.create', { folder: projName }); await loadSites(); navigate('projects', projName); return { nav: true }; });
  if (/\b(doctor|health|wrong|diagnos)/.test(q) && !found) add('Run Doctor', 'doctor', async () => ({ checks: await bridge.call('doctor') }));
  if (/\brestart\b/.test(q) && !found) add('Restart all services', 'refresh', () => command('restart'));
  for (const c of commands().map(c => ({ ...c, s: score(c.label, q) })).filter(c => c.s > 0).sort((a, b) => b.s - a.s).slice(0, 6)) {
    if (!out.some(o => o.label === c.label)) out.push({ label: c.label, icon: c.icon, run: c.run, hint: c.hint });
  }
  return out.slice(0, 7);
}
/* --- Run List and Tool Receipts: what each AI agent did, call by call, with Undo where it can be undone --- */
const RUN_GAP = 10 * 60000; // calls from the same agent this close together are one run
function agentRuns() {
  const runs = [];
  for (const a of S.activity.filter(x => x.client === 'mcp').slice().reverse()) { // oldest first
    const t = new Date(a.time).getTime(), who = a.agent || 'An AI agent', r = runs[runs.length - 1];
    if (r && r.who === who && t - r.end <= RUN_GAP) { r.calls.push(a); r.end = t; }
    else runs.push({ who, start: t, end: t, calls: [a], key: who + '|' + a.time });
  }
  return runs.reverse();
}
const argsOf = (a) => { try { return JSON.parse(a.summary || '{}'); } catch (_) { return {}; } };
const callKey = (a) => a.time + '|' + a.method;
// Rewind: a change can be undone when the opposite action exists and nothing has changed it since.
const UNDO = {
  'sites.update': (p) => typeof p.enabled === 'boolean' && site(p.folder) && site(p.folder).enabled === p.enabled
    ? { label: p.enabled ? `Switch ${p.folder} off` : `Switch ${p.folder} on`, run: () => updateSite(p.folder, { enabled: !p.enabled }) } : null,
  'share.start': (p) => { const live = (S.status?.shares || []).find(x => x.folder === p.folder);
    return live ? { label: `Stop sharing ${p.folder}`, run: () => bridge.call('share.stop', { id: live.id }) } : null; },
  'tools.adminer': (p) => p.enabled && S.status?.adminer?.enabled ? { label: 'Switch Adminer off', run: () => setAdminer(false) } : null,
  'agents.connect': (p) => (S.agents || []).some(c => c.id === p.id && c.connected) ? { label: 'Disconnect it again', run: () => bridge.call('agents.disconnect', { id: p.id }) } : null,
  'data.readonly': (p) => p.read_only === false ? { label: 'Make the connection read-only again', run: () => bridge.call('data.readonly', { id: p.id, read_only: true }) } : null,
  'sites.fix_app_url': (p) => ({ label: `Put ${p.folder}’s .env back`, run: () => bridge.call('sites.restore_env', { folder: p.folder }) }),
  'sites.connect_db': (p) => ({ label: `Put ${p.folder}’s .env back`, run: () => bridge.call('sites.restore_env', { folder: p.folder }) }),
  'sites.hide': (p) => ({ label: `Show ${p.folder} again`, run: () => bridge.call('sites.unhide', { folder: p.folder }) }),
};
// Changes with no undo button: what to do instead
const LOCKED = {
  'db.drop': 'Backed up first: restore it from Databases → Backups', 'db.empty': 'Backed up first: restore it from Databases → Backups',
  'db.import': 'Backed up first: restore it from Databases → Backups', 'db.restore': 'What was there is in Databases → Backups',
  'pg.drop': 'Backed up first', 'pg.empty': 'Backed up first', 'pg.import': 'Backed up first', 'data.import': 'What was there was exported first',
  'pg.restore': 'What was there is in Databases → Backups',
  'data.save': 'LocalSites’ own databases are backed up first: Databases → Backups', 'data.query': 'LocalSites’ own databases are backed up before a query that changes data: Databases → Backups', 'storage.clean': 'Removed files can’t come back',
  'addons.flush': 'The cache is empty; projects refill it', 'restart': '', 'stop': 'Start services again from Services',
};
const undone = new Set();
let undoFns = {};
function receiptLine(a) {
  const p = argsOf(a), args = Object.entries(p).map(([k, v]) => `${k}=${typeof v === 'string' ? v : JSON.stringify(v)}`).join(' ');
  const u = !a.error && !undone.has(callKey(a)) && UNDO[a.method]?.(p), lock = !a.error && a.method in LOCKED;
  if (u) undoFns[callKey(a)] = u;
  const right = undone.has(callKey(a)) ? '<span class="note">undone</span>'
    : u ? `<button class="btn ghost sm" data-undo="${esc(callKey(a))}" title="${esc(u.label)}">${icon.undo}Undo</button>`
    : lock && /^db\.(drop|empty|import|restore)$/.test(a.method) && p.name ? `<button class="btn ghost sm" data-dbbackups="${esc(p.name)}" title="${esc(LOCKED[a.method])}">${icon.backup}Backups</button>`
    : lock ? `<span class="rc-lock" title="${esc(LOCKED[a.method] || 'Can’t be undone')}">${icon.lock}</span>` : '';
  return `<div class="rc-line ${a.error ? 'fail' : ''}"><span class="rc-time">${new Date(a.time).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit', second: '2-digit' })}</span>
    <span class="rc-call"><code>${esc(toolName(a.method))}</code>${args ? `<span class="rc-args" title="${esc(args)}">${esc(args)}</span>` : ''}</span>
    <span class="rc-ms">${a.ms ? a.ms + ' ms' : ''}</span><span class="rc-st">${a.error ? icon.x : icon.check}</span><span class="rc-r">${right}</span></div>
    ${a.error ? `<div class="rc-err">${esc(a.error)}</div>` : ''}`;
}
/* --- Run List. Every agent session in one calm
   list, with live clocks, counts by status and a click to see the last few steps or answer what it's waiting
   for. A run is the calls one agent made with no gap longer than 10 minutes. --- */
const RL_ORDER = { review: 0, failed: 1, running: 2, done: 3 };
const RL_META = { running: ['Running', 'info'], review: ['Needs review', 'warn'], failed: ['Failed', 'err'], done: ['Done', 'ok'] };
const RL_FILTERS = [['all', 'All'], ['running', 'Running'], ['review', 'Review'], ['failed', 'Failed'], ['done', 'Done']];
const RL_EMPTY = { all: ['No runs yet', 'When Claude, Cursor or another agent uses LocalSites over MCP, each session shows up here with a live clock.'],
  running: ['Nothing running', 'Every agent is idle. New runs appear here as they start.'], review: ['You’re all caught up', 'Nothing is waiting on your approval.'],
  failed: ['No failed runs', 'Every run finished or is still going.'], done: ['Nothing finished yet', 'Finished runs land here with their last steps.'] };
let rlFilter = 'all', rlOpen = '', rlReceipt = '';
function rlRuns() {
  const aps = S.approvals || [];
  return agentRuns().map(r => {
    const live = Date.now() - r.end < 2 * 60000, waiting = aps.filter(a => a.client === 'mcp' && (a.agent || 'An AI agent') === r.who);
    const last = r.calls.at(-1), status = waiting.length ? 'review' : live ? 'running' : last.error ? 'failed' : 'done';
    const folders = uniq(r.calls.map(c => argsOf(c).folder || argsOf(c).name).filter(Boolean));
    const changes = r.calls.filter(c => !c.error && (UNDO[c.method] || c.method in LOCKED || /\.(update|create|connect|start|install|backup|takeover|drop|empty|import)$/.test(c.method)));
    const title = changes.length ? describe(changes.at(-1)) + (changes.length > 1 ? ` and ${changes.length - 1} more` : '') : `Looked around: ${plural(r.calls.length, 'call')}`;
    return { ...r, status, waiting, folders, title };
  });
}
function rlIcon(status) {
  if (status === 'running') return '<svg class="rl-spin" viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="8" r="6" fill="none" stroke="currentColor" stroke-width="2" opacity=".2"/><path d="M8 2a6 6 0 0 1 6 6" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>';
  return { review: icon.alertCircle, failed: icon.circleX, done: icon.status }[status];
}
function runList() {
  const runs = rlRuns(); undoFns = {};
  const counts = { all: runs.length, running: 0, review: 0, failed: 0, done: 0 }; for (const r of runs) counts[r.status]++;
  const shown = runs.filter(r => rlFilter === 'all' || r.status === rlFilter).sort((a, b) => RL_ORDER[a.status] - RL_ORDER[b.status] || b.end - a.end).slice(0, 20);
  const rows = shown.map(r => {
    const open = rlOpen === r.key, [label, tone] = RL_META[r.status], el = r.status === 'running';
    const steps = r.calls.slice(-3).map((c, i, all) => { const lastStep = i === all.length - 1;
      return `<li class="${lastStep ? 'last' : ''} ${c.error ? 'err' : ''}"><span class="rl-sd"></span><span>${esc(describe(c) === c.method ? toolName(c.method) : describe(c))}${c.error ? ` <span class="warnc">failed</span>` : ''}</span>${lastStep && el ? '<span class="rl-dots"><i></i><i></i><i></i></span>' : ''}</li>`; }).join('');
    const acts = [
      ...r.waiting.map(a => `<span class="rl-ap"><span class="note">${esc(askTitle(a))}</span>${approvalActions(a, true)}</span>`),
      UI.btn(rlReceipt === r.key ? 'Hide calls' : 'Every call', { ic: 'receipt', kind: 'ghost', attrs: `data-rlreceipt="${esc(r.key)}"` }),
    ].join('');
    return `<li class="rl-item ${open ? 'open' : ''}"><button class="rl-row" data-rlopen="${esc(r.key)}" aria-expanded="${open}">
        <span class="rl-ic ${r.status}">${rlIcon(r.status)}</span>
        <span class="rl-main"><span class="rl-title">${esc(r.title)}</span><span class="rl-sub">${esc(r.who)}${r.folders.length ? ` · <span class="mono">${esc(r.folders.slice(0, 2).join(', '))}${r.folders.length > 2 ? '…' : ''}</span>` : ''}</span></span>
        <span class="rl-side"><span class="rl-clock ${el ? 'live' : ''}" ${el ? `data-elapsed="${r.start}"` : ''}>${fmtClock((el ? Date.now() : r.end) - r.start)}</span><span class="rl-badge ${tone}">${label}</span></span>
        <span class="rl-chev">${icon.caret}</span></button>
      ${open ? `<div class="rl-panel"><ol class="rl-steps">${steps}</ol><div class="rl-acts">${acts}</div>
        ${rlReceipt === r.key ? `<div class="receipt"><div class="rc-head"><span>${esc(r.who)}</span><span>${new Date(r.start).toLocaleDateString([], { day: 'numeric', month: 'short' })} · ${plural(r.calls.length, 'call')}</span></div>${r.calls.slice().reverse().map(receiptLine).join('')}</div>` : ''}</div>` : ''}</li>`;
  }).join('');
  const [et, eb] = RL_EMPTY[rlFilter];
  return `<div class="rl"><div class="rl-h"><h3>AI agents</h3><p class="rl-count"><span class="rl-pulse ${counts.running ? 'on' : ''}"></span>${counts.running} running · ${counts.review} waiting on you</p></div>
    <div class="rl-tabs" role="tablist" aria-label="Filter runs">${RL_FILTERS.map(([v, l]) => `<button role="tab" data-rlfilter="${v}" class="${rlFilter === v ? 'on' : ''}" aria-selected="${rlFilter === v}">${l}<span>${counts[v]}</span></button>`).join('')}</div>
    <ul class="rl-list">${rows || `<li class="rl-empty"><b>${et}</b><span>${eb}</span></li>`}</ul></div>`;
}
async function undoCall(key) {
  const u = undoFns[key]; if (!u) return;
  if (!await confirmBox(`${u.label}?`, 'This undoes what the agent did. It runs as you, from the app.', 'Undo')) return;
  const r = await act(() => u.run(), 'Undo');
  if (r === undefined) return;
  undone.add(key); logToast(r); toast('Undone');
  await act(() => Promise.all([loadStatus(), loadSites(), loadActivity()])); render();
}

function viewAgent() {
  const sug = parseIntent(S.agent.text);
  S.agent.sel = Math.min(S.agent.sel, Math.max(0, sug.length - 1));
  const res = S.agent.result;
  return `<div class="agent">
    <div class="glyph-fig" data-fig="hub" aria-hidden="true"></div>
    <div class="composer"><textarea id="agentInput" rows="1" placeholder="Ask LocalSites…  e.g. “switch primec to PHP 8.3” or “why is shop broken”">${esc(S.agent.text)}</textarea>
      <div class="composer-bar"><span class="note">Matched on this computer · nothing is sent anywhere</span><span class="spacer"></span>
        <button class="send" data-cmd="agentsend" ${sug.length ? '' : 'disabled'} title="Run (Enter)">${S.agent.busy ? '<span class="spinner" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i></span>' : icon.send}</button></div></div>
    ${sug.length ? `<div class="suggest">${sug.map((c, i) => `<div class="item ${i === S.agent.sel ? 'sel' : ''}" data-agentrun="${i}">${icon[c.icon] || ''}<span>${esc(c.label)}</span><span class="hint">${i === S.agent.sel ? '↵' : esc(c.hint || '')}</span></div>`).join('')}</div>` : ''}
    ${!S.agent.text && !res ? startCards('Get started with some examples', [
      { ic: 'php', title: 'Change a PHP version', text: `switch ${S.sites[0]?.folder || 'shop'} to php 8.3`, attrs: `data-agentex="switch ${esc(S.sites[0]?.folder || 'shop')} to php 8.3"` },
      { ic: 'doctor', title: 'Find out what’s broken', text: `why is ${S.sites.find(s => s.enabled)?.folder || 'shop'} broken`, attrs: `data-agentex="why is ${esc(S.sites.find(s => s.enabled)?.folder || 'shop')} broken"` },
      { ic: 'db', title: 'Create a database', text: 'create database shop', attrs: 'data-agentex="create database shop"' },
      { ic: 'compose', title: 'Start a new project', text: 'new project demo', attrs: 'data-agentex="new project demo"' }], 'agentEx') : ''}
    ${res ? `<div class="card" style="margin-top:14px"><div class="ch">${icon.info}<h3>${esc(res.title)}</h3></div>${res.checks ? checksTable(res.checks, res.checks.some(c => c.area !== res.checks[0].area)) : `<pre class="mini" style="border:0;max-height:300px">${esc(res.text)}</pre>`}</div>` : ''}
    ${(S.grants || []).length ? `<div class="card" style="margin-top:24px"><div class="ch">${icon.ticket}<h3>Allowed for a while</h3><span class="spacer"></span><span class="note">The next request after a pass ends asks again</span></div><div class="cb passes">${S.grants.map(passCard).join('')}</div></div>` : ''}
    <div style="margin-top:24px">${runList()}</div>
    <p class="note" style="text-align:center;margin-top:10px"><a class="link" data-cmd="agentsetup">Connect an agent</a> · Undo and backups are in each run’s calls.</p>
    <p class="note" style="text-align:center;margin-top:14px">For a real AI assistant, connect Claude or Cursor over MCP.</p>
  </div>`;
}
async function agentRun(i) {
  const c = parseIntent(S.agent.text)[i];
  if (!c || S.agent.busy) return;
  S.agent.busy = true; renderView();
  const out = await act(() => c.run());
  S.agent.busy = false;
  S.agent.result = out?.nav ? null : out?.checks ? { title: c.label, checks: out.checks } : { title: c.label, text: out?.log ? out.log.join('\n') : 'Done.' };
  S.agent.text = ''; S.agent.sel = 0;
  await act(loadActivity);
  render();
}

/* --- connecting to LocalSites MySQL --- */
// Ready-to-paste settings for every common stack. c: {host, port, socket, database, user, password}
function mysqlSnippets(c) {
  const db = c.database || 'your_database', u = c.user || 'root', pw = c.password ?? '', P = String(c.port);
  const url = `mysql://${encodeURIComponent(u)}:${encodeURIComponent(pw)}@127.0.0.1:${P}/${db}`;
  return [
    ['Laravel', '.env', `DB_CONNECTION=mysql\nDB_HOST=127.0.0.1\nDB_PORT=${P}\nDB_DATABASE=${db}\nDB_USERNAME=${u}\nDB_PASSWORD=${pw}\n# or use the socket instead of host and port:\n# DB_SOCKET=${c.socket}`],
    ['Node / Next.js', '.env.local (Prisma, Drizzle, mysql2)', `DATABASE_URL="${url}"\n# mysql2 options: { host: "127.0.0.1", port: ${P}, user: "${u}", password: "${pw}", database: "${db}" }`],
    ['Django', 'settings.py', `DATABASES = {\n    "default": {\n        "ENGINE": "django.db.backends.mysql",\n        "NAME": "${db}",\n        "USER": "${u}",\n        "PASSWORD": "${pw}",\n        "HOST": "127.0.0.1",\n        "PORT": "${P}",\n    }\n}`],
    ['Rails', 'config/database.yml', `development:\n  adapter: mysql2\n  host: 127.0.0.1\n  port: ${P}\n  database: ${db}\n  username: ${u}\n  password: "${pw}"`],
    ['WordPress', 'wp-config.php', `define('DB_NAME', '${db}');\ndefine('DB_USER', '${u}');\ndefine('DB_PASSWORD', '${pw}');\ndefine('DB_HOST', '127.0.0.1:${P}');`],
    ['PHP (PDO)', 'any .php file', `$pdo = new PDO('mysql:host=127.0.0.1;port=${P};dbname=${db};charset=utf8mb4', '${u}', '${pw}');\n// "localhost" also works in LocalSites projects: it uses the socket automatically`],
    ['Terminal', 'mysql command line', `mysql -h 127.0.0.1 -P ${P} -u ${u} -p ${db}\n# or through the socket:\nmysql -S ${c.socket} -u ${u} -p ${db}`],
    ['GUI apps', 'TablePlus, Sequel Ace, DBeaver', `Host: 127.0.0.1\nPort: ${P}\nUser: ${u}\nPassword: ${pw}\nDatabase: ${db}\nSocket (optional): ${c.socket}`],
  ];
}
async function mysqlConnectDialog(dbName = '') {
  if (!S.settings) await act(loadSettings);
  let c = { host: '127.0.0.1', port: S.settings?.mysql_port || 3306, socket: S.settings?.mysql_socket || '', database: '', user: '', password: '' };
  if (dbName) {
    try { c = { ...c, ...await bridge.call('db.credentials', { name: dbName }) }; } catch (e) {
      if (unloading) return;
      return void toast('Login: ' + (e.message || e), 'err', /no longer has the password/.test(e.message) ? { label: 'Renew login…', attrs: `data-dbrenew="${esc(dbName)}"` } : null);
    }
  }
  const items = mysqlSnippets(c);
  let curS = store.get('mysqlStack', 'Laravel'); if (!items.some(x => x[0] === curS)) curS = items[0][0];
  let reveal = false;
  const mask = (t) => reveal || !c.password ? t : t.split(c.password).join('•'.repeat(10)).split(encodeURIComponent(c.password)).join('•'.repeat(10));
  const draw = () => { const [, file, text] = items.find(x => x[0] === curS);
    return `${UI.tabs(items.map(([k]) => [k, k]), curS, 'data-stack')}<p class="note" style="margin:12px 0 6px">Paste into <code>${esc(file)}</code>:</p>${UI.code(text, mask(text))}
      ${c.password ? `<label class="form-row note" style="gap:6px;margin-top:8px"><input type="checkbox" id="revealPw" ${reveal ? 'checked' : ''}> Show password</label>` : ''}`; };
  const head = dbName ? `<p class="note">Database <code>${esc(dbName)}</code> with its own login <code>${esc(c.user)}</code>, which can only see this database. Copy keeps the real password.</p>`
    : `<p class="note">Fill in your database name, user and password. Each database you create in LocalSites gets its own login: open it in Databases → Connect to get settings with that login filled in.</p>`;
  const p = dialog(`<h3>Connect to LocalSites MySQL${dbName ? ' · ' + esc(dbName) : ''}</h3>${head}
    <div class="facts">${[['Host', '127.0.0.1'], ['Port', String(c.port)], ['Socket', c.socket]].map(([k, v]) => `<button class="fact" data-copy="${esc(v)}" title="Copy ${esc(v)}"><span>${k}</span><code>${esc(v)}</code></button>`).join('')}</div>
    <div id="stackBox">${draw()}</div>
    <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn primary" data-dlg="ok">Done</button></div>`);
  const box = $('#keysDialog');
  box.onclick = (e) => { const b = e.target.closest('[data-stack]'); if (!b) return; curS = b.dataset.stack; store.set('mysqlStack', curS); $('#stackBox').innerHTML = draw(); };
  box.onchange = (e) => { if (e.target.id === 'revealPw') { reveal = e.target.checked; $('#stackBox').innerHTML = draw(); } };
  return p;
}
// Every address LocalSites uses on this Mac, so nothing about ports is guesswork
function portsTable() {
  const st = S.status, set = S.settings;
  if (!set) { loadSettingsSafe(); return '<span class="skeleton" style="width:40%"></span>'; }
  const row = (what, addr, use, copy = addr) => `<tr><td class="pt-name">${esc(what)}</td><td><div class="pt-addr"><code title="${esc(addr)}">${esc(addr)}</code>${copy ? `<button class="icon-btn" data-copy="${esc(copy)}" title="Copy ${esc(addr)}">${icon.copy}</button>` : ''}</div></td><td class="note">${esc(use)}</td></tr>`;
  const valet = set.front_door_used === 'valet';
  const rows = [
    row('Your projects', `https://<name>.${set.tld}`, valet ? 'Ports 443/80 through Laravel Valet, forwarded to Apache or the dev server' : `Built-in front door on ports ${set.https_port}/${set.http_port}`, ''),
    row('Apache (internal)', `127.0.0.1:${set.apache_port}`, 'Serves PHP projects behind the front door. You never need to open this directly.'),
    ...(st?.nginx?.running ? [row('Nginx (internal)', `127.0.0.1:${set.nginx_port || 8746}`, 'Serves PHP projects that chose Nginx, behind the front door.')] : []),
    row('LocalSites MySQL', `127.0.0.1:${set.mysql_port}`, 'TCP for apps, GUI tools and Docker. Use the socket below for "localhost".'),
    row('LocalSites MySQL socket', set.mysql_socket, 'What "localhost" means to PHP in LocalSites projects set to LocalSites MySQL'),
    ...((st?.import_sources || []).filter(x => x.id === 'mamp-pro' && x.found).map(() => row('MAMP PRO MySQL', '127.0.0.1:8889', 'Your MAMP PRO databases (socket /Applications/MAMP/tmp/mysql/mysql.sock). Projects set to MAMP PRO use it for "localhost".'))),
    ...S.sites.filter(x => x.runtime === 'app' && x.port).map(x => row(`${x.name} dev server`, `127.0.0.1:${x.port}`, `${typeOf(x).label} · https://${x.domain}`)),
    ...(st?.addons || []).filter(a => a.installed).map(a => row(a.name, `127.0.0.1:${a.port}`, a.id === 'mailpit' ? `SMTP; inbox on 127.0.0.1:${a.ui_port} and ${a.ui_url}` : a.enabled ? 'Running when switched on' : 'Off')),
  ];
  return `<div class="flat"><table class="t ports"><thead><tr><th>Service</th><th>Address</th><th>Used for</th></tr></thead><tbody>${rows.join('')}</tbody></table></div>`;
}

/* --- services --- */
const ADDON_IC = { mailpit: () => icon.mail, valkey: () => icon.memory, redis: () => brand('redis', '#FF4438') || icon.memory, memcached: () => icon.memory,
  postgres: () => brand('postgresql', '#4169E1') || icon.db, meilisearch: () => icon.search, minio: () => icon.box2 };
function addonState(a) {
  if (a.installing) return ['busy', 'Installing…'];
  if (!a.installed) return ['off', 'Not installed'];
  if (a.problem) return ['err', 'Stopped'];
  if (a.running) return ['on', 'Running'];
  if (a.enabled) return ['warn', 'Starting…'];
  return ['off', 'Off'];
}
function addonCard(a) {
  const [state, label] = addonState(a);
  const clash = (S.status?.addons || []).find(o => o.id !== a.id && o.enabled && (a.conflicts || []).includes(o.id));
  let foot;
  if (!a.installed) foot = a.installing ? `<span class="note"><span class="spinner" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i></span> Installing with Homebrew…</span><span class="spacer"></span>${UI.btn('Log', { ic: 'logs', kind: 'ghost', attrs: `data-addonlog="${a.id}" data-install="1"` })}`
    : `${UI.btn('Install', { ic: 'download2', kind: 'primary', attrs: `data-addoninstall="${a.id}"`, title: a.install_command })}<span class="note mono-s">${esc(a.install_command || 'Homebrew is needed: brew.sh')}</span>`;
  else foot = `${UI.toggle(a.enabled, `data-addontoggle="${a.id}"`, a.enabled ? 'Switch off' : 'Switch on')}
    ${a.id === 'mailpit' && a.running ? UI.btn('Open inbox', { ic: 'inbox', attrs: `data-openweb="${esc(a.ui_url)}"` }) + UI.btn('Send test', { ic: 'mailCheck', kind: 'ghost', attrs: 'data-cmd="addontestmail"' }) : ''}
    ${a.id !== 'mailpit' && a.ui_url && a.running ? UI.btn('Open dashboard', { ic: 'external', attrs: `data-openweb="${esc(a.ui_url)}"` }) : ''}
    ${a.id === 'postgres' && a.running ? UI.btn('Browse', { ic: 'table', attrs: 'data-dataconn="localsites-pg"' }) : ''}
    ${a.kind === 'cache' && a.running ? UI.btn('Flush', { ic: 'eraser', kind: 'ghost', attrs: `data-addonflush="${a.id}"`, title: 'Empty the cache' }) : ''}
    <span class="spacer"></span>${UI.iconBtn('plugZap', 'Connect a project', `data-addonconnect="${a.id}"`)}${UI.iconBtn('gear', 'Options', `data-addonopts="${a.id}"`)}${UI.iconBtn('logs', 'Log', `data-addonlog="${a.id}"`)}`;
  const body = [
    a.installed ? UI.kv(a.id === 'mailpit' ? 'SMTP' : 'Address', `<code>127.0.0.1:${a.port}</code>`) : '',
    a.id === 'minio' && a.installed ? UI.kv('Login', '<code>localsites</code> / <code>localsites-dev</code>') : '',
    a.ui_url && a.installed ? UI.kv(a.id === 'mailpit' ? 'Inbox' : 'Dashboard', a.running ? `<a class="link" data-openweb="${esc(a.ui_url)}">${esc(a.ui_url.replace('https://', ''))}</a>` : '<span class="note">when running</span>') : '',
    a.problem ? `<div class="note warn">${esc(a.problem)}</div>` : '',
    clash && !a.enabled ? `<div class="note">${esc(clash.name)} is on and uses the same kind of service. Run one, or give this one another port.</div>` : '',
  ].join('');
  return UI.card({ ic: ADDON_IC[a.id]?.() || icon.box2, title: a.name, tags: UI.tag(a.license), sub: esc(a.description), status: UI.status(state, label), body, foot, on: a.running, attrs: `data-addon="${a.id}"` });
}
function adminerCard() {
  const a = S.status?.adminer || {};
  return UI.card({ ic: icon.db, title: 'Adminer', tags: UI.tag('Apache-2.0'), sub: 'Manage databases in the browser, like phpMyAdmin. Sign in with a database’s own login (Databases → Connect).',
    status: UI.status(a.enabled ? 'on' : 'off', a.enabled ? 'On' : 'Off'), on: a.enabled,
    body: a.enabled ? UI.kv('Address', `<a class="link" data-openweb="${esc(a.url)}">${esc((a.url || '').replace('https://', ''))}</a>`) : UI.kv('Version', esc(a.version || '')),
    foot: `${UI.toggle(a.enabled, 'data-adminertoggle="1"', a.enabled ? 'Switch off' : 'Switch on')}${a.enabled ? UI.btn('Open', { ic: 'external', attrs: `data-openweb="${esc(a.url)}"` }) : '<span class="note">Downloads a checked copy the first time</span>'}`,
    attrs: 'data-tool="adminer"' });
}
// One switch at a time: the first setup downloads Adminer (several seconds), and a second click
// while that runs used to start a second download.
async function setAdminer(on) {
  if (setAdminer.busy) return setAdminer.busy;
  if (on && !S.status?.adminer?.installed) toast('Setting up Adminer…');
  setAdminer.busy = (async () => {
    const r = await act(() => bridge.call('tools.adminer', { enabled: on }), 'Adminer');
    await act(loadStatus); render();
    if (r && on) { toast('Adminer is ready at ' + r.adminer.url); openWeb(r.adminer.url); }
    return r;
  })();
  try { return await setAdminer.busy; } finally { setAdminer.busy = null; }
}
function viewServices() {
  const st = S.status; if (!st) return '';
  const since = (p) => p.running && p.since ? 'since ' + new Date(p.since).toLocaleTimeString() : (p.last_error || '');
  const rows = [
    [st.front_door_running, 'Domains (*.test)', st.front_door === 'valet' ? 'Using Laravel Valet’s nginx; Valet projects keep working' : 'Built-in HTTPS proxy and DNS', ''],
    [st.apache.running, 'Apache', since(st.apache), st.apache.pid ? 'pid ' + st.apache.pid : ''],
    ...(st.nginx?.running ? [[true, 'Nginx', since(st.nginx), st.nginx.pid ? 'pid ' + st.nginx.pid : '']] : []),
    [st.mysql.running, 'MySQL 8.4 LTS', st.mysql_installed ? (since(st.mysql) || 'Starts when a project or database needs it') : 'Not installed: brew install mysql@8.4', st.mysql.pid ? 'pid ' + st.mysql.pid : ''],
    ...st.php.map(p => [p.running, 'PHP ' + p.version, `${p.full} · ${p.sites} project${p.sites === 1 ? '' : 's'}${p.warning ? ' · ' + p.warning : ''}`, '']),
  ];
  const core = `<div class="flat"><table class="t core"><tbody>` + rows.map(([on, name, detail, extra]) =>
    `<tr><td style="width:120px">${UI.status(on ? 'on' : 'off', on ? 'Running' : 'Stopped')}</td><td style="width:190px"><span style="font-weight:500">${esc(name)}</span></td><td class="note">${esc(detail)}</td><td class="note num">${esc(extra)}</td></tr>`).join('') + `</tbody></table></div>`;
  const ads = st.addons || [];
  return `<div class="c-page">
    ${UI.section({ title: 'Core', note: 'What serves your sites. These start and stop with the projects that need them.', right: UI.btn('Connect to MySQL', { ic: 'plugZap', attrs: 'data-cmd="mysqlconnect"' }) })}${core}
    ${UI.section({ title: 'Ports and addresses', note: 'Everything listens on 127.0.0.1, so only this Mac can reach it. Click to copy.' })}${portsTable()}
    ${UI.section({ title: 'Add-ons', note: 'Open-source services that work with any language: Laravel, Next.js, Django, Rails and more. Installed with Homebrew when you ask, and only reachable from this Mac.' })}
    <div class="c-grid">${ads.map(addonCard).join('')}</div>
    ${UI.section({ title: 'Web tools', note: 'Small tools LocalSites serves for you, only on this Mac.' })}
    <div class="c-grid">${adminerCard()}</div></div>`;
}
function addonConnectDialog(a) {
  const stacks = a.snippets || [];
  let cur0 = store.get('addonStack', 'Laravel');
  if (!stacks.some(x => x.stack === cur0)) cur0 = stacks[0]?.stack;
  const ic = { 'Laravel': brand('laravel', '#FF2D20'), 'Node / Next.js': brand('nodedotjs', '#5FA04E'), 'Django': brand('django', '#44B78B'), 'Rails': brand('rubyonrails', '#D30001'), 'Any language': icon.code };
  const draw = (k) => { const sn = stacks.find(x => x.stack === k);
    return `${UI.tabs(stacks.map(x => [x.stack, x.stack, ic[x.stack] || '']), k, 'data-stack')}<p class="note" style="margin:12px 0 6px">Add to <code>${esc(sn.file)}</code>:</p>${UI.code(sn.text)}`; };
  const p = dialog(`<h3>Connect a project to ${esc(a.name)}</h3><div id="stackBox">${draw(cur0)}</div>
    <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn primary" data-dlg="ok">Done</button></div>`);
  $('#keysDialog').onclick = (e) => { const b = e.target.closest('[data-stack]'); if (!b) return; store.set('addonStack', b.dataset.stack); $('#stackBox').innerHTML = draw(b.dataset.stack); };
  return p;
}
async function addonOptionsDialog(a) {
  const num = (id, v, ph) => `<input class="input" id="${id}" value="${esc(v || '')}" placeholder="${esc(ph)}" inputmode="numeric" style="width:120px">`;
  const fields = [UI.field(a.id === 'mailpit' ? 'SMTP port' : 'Port', num('aoPort', a.port, a.default_port), '127.0.0.1 only. Change it if another program already uses this port.')];
  if (a.id === 'mailpit') fields.push(UI.field('Inbox port', num('aoUI', a.ui_port, a.default_ui_port)), UI.field('Keep emails', `<span>${UI.toggle(a.keep_mail, 'id="aoKeep"', 'Keep emails')}</span>`, 'Off: the inbox empties when Mailpit restarts.'));
  if (a.kind === 'cache' && a.id !== 'memcached') fields.push(UI.field('Save to disk', `<span>${UI.toggle(a.persist, 'id="aoPersist"', 'Save to disk')}</span>`, 'Off: data lives in memory only, like a fresh cache after restarts.'));
  if (a.id === 'memcached') fields.push(UI.field('Memory (MB)', num('aoMem', a.memory_mb, 64)));
  const p = dialog(`<h3>${esc(a.name)} options</h3><div class="c-form">${fields.join('')}</div><p class="note warn" id="aoErr" role="alert"></p>
    <div class="form-row" style="justify-content:flex-end;margin-top:8px"><button class="btn ghost" data-dlg="cancel">Cancel</button><button class="btn primary" id="aoSave">Save</button></div>`);
  const box = $('#keysDialog');
  box.querySelector('#aoSave').onclick = async () => {
    const v = (id) => box.querySelector(id);
    const patch = { id: a.id, port: Number(v('#aoPort').value) || 0 };
    if (v('#aoUI')) patch.ui_port = Number(v('#aoUI').value) || 0;
    if (v('#aoKeep')) patch.keep_mail = v('#aoKeep').checked;
    if (v('#aoPersist')) patch.persist = v('#aoPersist').checked;
    if (v('#aoMem')) patch.memory_mb = Number(v('#aoMem').value) || 64;
    try { const r = await bridge.call('addons.update', patch); box.querySelector('[data-dlg="cancel"]').click(); logToast(r); await act(loadStatus); render(); }
    catch (e) { box.querySelector('#aoErr').textContent = e.message; }
  };
  return p;
}
async function pollShareInstall(id) {
  for (let i = 0; i < 300; i++) {
    await new Promise(r => setTimeout(r, 2000));
    await act(loadStatus); renderDetail();
    const p = (S.status?.share_providers || []).find(x => x.id === id);
    if (p && !p.installing) { render(); return { text: p.installed ? `${p.name} installed` : `${p.name} could not be installed`, kind: p.installed ? 'ok' : 'err' }; }
  }
}
async function pollAddonInstall(id) {
  for (let i = 0; i < 300; i++) {
    await new Promise(r => setTimeout(r, 2000));
    await act(loadStatus); if (cur().view === 'services') renderView();
    const a = (S.status?.addons || []).find(x => x.id === id);
    if (a && !a.installing) { render(); return { text: a.installed ? `${a.name} installed. Switch it on when you need it.` : `${a.name} could not be installed; see the log`, kind: a.installed ? 'ok' : 'err' }; }
  }
}

/* --- Log Stream. Level filters with counts,
   search that highlights as it filters, pause and follow with a "new lines" pill, and bursts of the same line
   folded into one "12 similar" row. Fed by the logs LocalSites already keeps. --- */
const LS_LEVELS = [['debug', 'Debug', 'DBG'], ['info', 'Info', 'INF'], ['warn', 'Warn', 'WRN'], ['error', 'Error', 'ERR']];
const LSV = { lines: [], seq: 0, levels: new Set(['debug', 'info', 'warn', 'error']), q: '', paused: false, shown: 0, follow: true, behind: 0, open: new Set(), seen: new Set(), arrivals: [], key: '' };
const MON = { Jan: 0, Feb: 1, Mar: 2, Apr: 3, May: 4, Jun: 5, Jul: 6, Aug: 7, Sep: 8, Oct: 9, Nov: 10, Dec: 11 };
// One line of any log LocalSites keeps (Apache, PHP, MySQL, access logs, dev servers, Homebrew) as
// { ts, level, service, message }. Lines without a time keep the one before them (stack traces).
function parseLogLine(text, source, prevTs) {
  let m, ts = null, level = '', service = source, msg = text;
  if ((m = text.match(/^\[(?:\w{3} )?(\w{3}) (\d{1,2}) (\d\d):(\d\d):(\d\d)(?:\.(\d+))? (\d{4})\] \[(?:([\w-]+):)?(\w+)\] (?:\[pid \d+(?::tid \d+)?\] )?(?:\[client [^\]]+\] )?(.*)$/))) { // Apache
    ts = new Date(+m[7], MON[m[1]], +m[2], +m[3], +m[4], +m[5], +(m[6] || '0').slice(0, 3).padEnd(3, '0')).getTime(); service = m[8] || 'apache'; level = m[9]; msg = m[10];
  } else if ((m = text.match(/^\[(\d{1,2})-(\w{3})-(\d{4}) (\d\d):(\d\d):(\d\d)(?: ([\w/+-]+))?\] (.*)$/))) { // PHP
    ts = new Date(+m[3], MON[m[2]], +m[1], +m[4], +m[5], +m[6]).getTime(); service = 'php'; msg = m[8];
    const k = msg.match(/^PHP (Fatal error|Parse error|Warning|Notice|Deprecated|Strict Standards)/); level = k ? k[1] : '';
  } else if ((m = text.match(/^(\d{4}-\d\d-\d\d[T ]\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:?\d\d)?)\s+(?:\d+\s+)?(?:\[(\w+)\]\s+)?(?:\[[A-Z]{2}-\d+\]\s+)?(?:\[(\w+)\]\s+)?(.*)$/))) { // MySQL, ISO stamps
    ts = Date.parse(m[1].replace(' ', 'T')); level = m[2] || ''; service = m[3] ? m[3].toLowerCase() : source; msg = m[4];
  } else if ((m = text.match(/^(\S+) \S+ \S+ \[(\d\d)\/(\w{3})\/(\d{4}):(\d\d):(\d\d):(\d\d) [^\]]+\] "([^"]*)" (\d{3}) (.*)$/))) { // access log
    ts = new Date(+m[4], MON[m[3]], +m[2], +m[5], +m[6], +m[7]).getTime(); service = 'http'; msg = `${m[8]} ${m[9]} ${m[10]}`;
    level = +m[9] >= 500 ? 'error' : +m[9] >= 400 ? 'warn' : 'info';
  }
  const l = (level || msg).toLowerCase();
  const lv = /^(error|err|fatal|crit|critical|emerg|alert|panic|fatal error|parse error)$/.test(level.toLowerCase()) || (!level && /\b(error|fatal|panic|exception|failed|denied)\b/.test(l)) ? 'error'
    : /^(warn|warning|deprecated|strict standards)$/.test(level.toLowerCase()) || (!level && /\b(warn|warning|deprecated)\b/.test(l)) ? 'warn'
    : /^(debug|trace\d*|note)$/.test(level.toLowerCase()) ? 'debug' : 'info';
  return { ts: Number.isFinite(ts) ? ts : prevTs, level: lv, service: String(service).slice(0, 12), message: msg };
}
const lsSource = () => ({ apache: 'apache', mysql: 'mysql', setup: 'brew', addon: S.log.folder, 'addon-install': S.log.folder, 'site-error': 'apache', 'site-php': 'php', 'site-access': 'http', 'site-app': 'app', 'site-install': 'install' }[S.log.kind] || S.log.kind);
// A new tail of the log: keep the lines we already have, append only what's new
function lsIngest(text) {
  const key = S.log.kind + '|' + S.log.folder, raw = text.split('\n').filter(l => l.trim());
  if (key !== LSV.key) Object.assign(LSV, { key, lines: [], shown: 0, open: new Set(), seen: new Set(), behind: 0, follow: true, arrivals: [] });
  const old = LSV.lines.map(l => l.raw);
  let start = 0;
  if (old.length) {
    const tail = old.slice(-3).join('\n');
    start = -1;
    for (let p = raw.length - 1; p >= 0; p--) if (raw.slice(Math.max(0, p - 2), p + 1).join('\n') === tail) { start = p + 1; break; }
    if (start === -1) { LSV.lines = []; start = 0; } // rotated or cut: start over
  }
  const fresh = raw.slice(start), first = !old.length;
  let prev = LSV.lines.at(-1)?.ts ?? null;
  for (const r of fresh) { const x = parseLogLine(r, lsSource(), prev); prev = x.ts; LSV.lines.push({ id: ++LSV.seq, raw: r, ...x }); if (first) LSV.seen.add(LSV.seq); }
  if (LSV.lines.length > 500) LSV.lines = LSV.lines.slice(-500);
  if (!first && fresh.length) { const now = Date.now(); for (let i = 0; i < fresh.length; i++) LSV.arrivals.push(now); }
  if (!LSV.paused) LSV.shown = LSV.lines.length;
  return fresh.length;
}
const lsTemplate = (m) => m.replace(/\b[0-9a-f]{6,}\b/gi, '#').replace(/\d+(\.\d+)?/g, '#');
const lsClock = (ts) => { if (ts == null) return ''; const d = new Date(ts), p = (n, w = 2) => String(n).padStart(w, '0'); return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}.${p(d.getMilliseconds(), 3)}`; };
const lsMark = (text, q) => { if (!q) return esc(text); let out = '', at = 0; const lower = text.toLowerCase(); let hit = lower.indexOf(q);
  while (hit !== -1) { out += esc(text.slice(at, hit)) + `<mark>${esc(text.slice(hit, hit + q.length))}</mark>`; at = hit + q.length; hit = lower.indexOf(q, at); }
  return out + esc(text.slice(at)); };
const lsVisible = () => LSV.paused ? LSV.lines.slice(0, LSV.shown) : LSV.lines;
function lsFiltered() { const q = LSV.q.trim().toLowerCase(); return lsVisible().filter(l => LSV.levels.has(l.level) && (!q || l.message.toLowerCase().includes(q) || l.service.includes(q))); }
function lsRow(l, q, nested) {
  const lv = LS_LEVELS.find(x => x[0] === l.level), fresh = !LSV.seen.has(l.id);
  return `<div class="ls-row lv-${l.level} ${nested ? 'nested' : ''} ${fresh ? 'fresh' : ''}"><span class="ls-ts">${lsClock(l.ts)}</span><span class="ls-lv">${lv[2]}</span><span class="ls-svc">${esc(l.service)}</span><span class="ls-msg">${lsMark(l.message, q)}</span></div>`;
}
function lsRowsHTML() {
  const q = LSV.q.trim().toLowerCase(), f = lsFiltered(), out = [];
  if (!f.length) return `<div class="ls-empty"><div><p>${q ? `No lines match “${esc(LSV.q.trim())}”` : 'Waiting for logs…'}</p><p class="note">${q ? 'Try fewer words or turn on more levels.' : 'New lines show up here as they arrive.'}</p></div></div>`;
  for (let i = 0; i < f.length;) {
    const k = (l) => `${l.level}|${l.service}|${lsTemplate(l.message)}`, key = k(f[i]);
    let j = i + 1; while (j < f.length && k(f[j]) === key) j++;
    if (j - i >= 3) {
      const g = f.slice(i, j), last = g.at(-1), id = g[0].id, open = LSV.open.has(id), lv = LS_LEVELS.find(x => x[0] === last.level);
      out.push(`<div class="ls-group lv-${last.level}"><button class="ls-row ls-gh" data-lsgroup="${id}" aria-expanded="${open}"><span class="ls-ts">${lsClock(last.ts)}</span><span class="ls-lv">${lv[2]}</span><span class="ls-svc">${esc(last.service)}</span>
        <span class="ls-msg ls-gmsg"><span class="ls-gtext">${lsMark(last.message, q)}</span><span class="ls-sim ${open ? 'open' : ''}">${icon.chevronR}${g.length} similar</span></span></button>
        ${open ? `<div class="ls-nest">${g.map(l => lsRow(l, q, true)).join('')}</div>` : ''}</div>`);
    } else for (let x = i; x < j; x++) out.push(lsRow(f[x], q, false));
    i = j;
  }
  return out.join('');
}
function lsToolbar() {
  const counts = { debug: 0, info: 0, warn: 0, error: 0 }; for (const l of lsVisible()) counts[l.level]++;
  return `<div class="ls-bar"><div class="ls-levels" role="group" aria-label="Levels">${LS_LEVELS.map(([id, label]) => { const on = LSV.levels.has(id);
      return `<button class="ls-lvbtn ${on ? 'on' : ''}" data-lslevel="${id}" aria-pressed="${on}"><span class="ls-dot lv-${id}"></span>${label}<span class="n">${counts[id]}</span></button>`; }).join('')}</div>
    <div class="ls-tools"><label class="ls-search">${icon.search}<input id="logQ" placeholder="Search" value="${esc(LSV.q)}" spellcheck="false" autocomplete="off" aria-label="Search logs">${LSV.q ? `<button class="ls-clear" data-lsclear="1" aria-label="Clear search">${icon.x}</button>` : ''}</label>
      <button class="ls-pause" data-lspause="1" aria-pressed="${LSV.paused}" aria-label="${LSV.paused ? 'Resume stream' : 'Pause stream'}">${LSV.paused ? icon.play : icon.pause}<span>${LSV.paused ? 'Resume' : 'Pause'}</span></button></div></div>`;
}
function lsFoot() {
  const now = Date.now(); LSV.arrivals = LSV.arrivals.filter(t => now - t < 5000);
  const q = LSV.q.trim(), f = lsFiltered().length, v = lsVisible().length;
  return `<span class="ls-live ${LSV.paused ? 'paused' : ''}"><span></span></span><span class="ls-state">${LSV.paused ? 'Paused · buffering' : LSV.follow ? 'Live · following' : 'Live · scrolled back'} · ${(LSV.arrivals.length / 5).toFixed(1)} lines/s</span>
    <span class="ls-count">${q ? `${f} of ${v}` : plural(LSV.lines.length, 'line')}</span>`;
}
function lsPill() {
  const n = LSV.paused ? Math.max(0, LSV.lines.length - LSV.shown) : LSV.behind;
  return n ? `<button class="ls-pill" data-lsjump="1">${icon.down}${n} new ${n === 1 ? 'line' : 'lines'}</button>` : '';
}
function viewLogs() {
  return `<div class="ls"><div class="ls-top">${lsToolbar()}</div><div class="ls-wrap"><div class="ls-list" id="logbox" role="log" aria-live="off" tabindex="0">${lsRowsHTML()}</div><div class="ls-pillbox">${lsPill()}</div></div><div class="ls-foot">${lsFoot()}</div></div>`;
}
// Redraw in place: the toolbar keeps its search box (and focus); the list follows new lines only while it's
// at the bottom; lines that arrived while scrolled back are counted on the pill.
function lsRedraw({ added = 0, bar = true } = {}) {
  const box = $('#logbox');
  if (!box || cur().view !== 'logs') return;
  if (bar) { const q = $('#logQ'), focused = document.activeElement === q, pos = q?.selectionStart; $('.ls-top').innerHTML = lsToolbar(); if (focused) { const n = $('#logQ'); n.focus(); n.setSelectionRange(pos, pos); } }
  box.innerHTML = lsRowsHTML();
  for (const l of LSV.lines) LSV.seen.add(l.id);
  if (LSV.follow && !LSV.paused) { box.scrollTop = box.scrollHeight; LSV.behind = 0; } else if (added && !LSV.paused) LSV.behind += added;
  $('.ls-pillbox').innerHTML = lsPill(); $('.ls-foot').innerHTML = lsFoot();
  $('#view')._html = viewLogs(); // matches the page: a background refresh leaves it alone
}
function lsJump() {
  LSV.paused = false; LSV.follow = true; LSV.behind = 0; LSV.shown = LSV.lines.length;
  lsRedraw();
  const box = $('#logbox'); if (box) box.scrollTo({ top: box.scrollHeight, behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' });
}
document.addEventListener('scroll', (e) => {
  if (e.target.id !== 'logbox') return;
  const el = e.target, at = el.scrollHeight - el.scrollTop - el.clientHeight < 12;
  if (at !== LSV.follow) { LSV.follow = at; if (at) LSV.behind = 0; $('.ls-pillbox').innerHTML = lsPill(); $('.ls-foot').innerHTML = lsFoot(); }
}, true);
setInterval(() => { if (cur().view === 'logs' && !document.hidden) { const f = $('.ls-foot'); if (f) f.innerHTML = lsFoot(); } }, 1000);
async function loadLog() {
  const r = await act(() => bridge.call('logs', { kind: S.log.kind, folder: S.log.folder, lines: 400 }));
  if (!r) return;
  const switched = LSV.key !== S.log.kind + '|' + S.log.folder, added = lsIngest(r.text || '');
  if (cur().view !== 'logs') return;
  if (switched || !$('#logbox')) { renderView(); const b = $('#logbox'); if (b) b.scrollTop = b.scrollHeight; return; }
  if (added) lsRedraw({ added });
}

/* --- doctor --- */
function viewDoctor() {
  if (!S.doctor) return emptyState({ ic: '<span class="spinner" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i></span>', title: 'Running checks…', text: 'Runtimes, services, domains, certificates and every running project.' });
  const when = S.doctorBusy ? '' : [S.doctorTook ? `took ${(S.doctorTook / 1000).toFixed(1)} s` : '', S.doctorWhen ? 'checked ' + ago(S.doctorWhen) : ''].filter(Boolean).join(' · ');
  return `<div class="pad">${UI.section({ title: S.doctorBusy ? 'Checking again…' : S.doctor.some(c => c.status === 'fail') ? 'Some checks failed' : 'Everything passed', right: when ? `<span class="note">${when}</span>` : '' })}
    ${doctorPipeline()}
    <div class="flat">${checksTable(S.doctor)}</div>
    <p class="note" style="margin-top:12px">Same checks from the terminal: <code>localsites doctor</code>. AI agents can run them with the <code>doctor</code> and <code>sites_check</code> tools.</p></div>`;
}

/* --- import --- */
function viewImport() {
  const st = S.status; if (!st) return '';
  const srcs = st.import_sources.filter(s => (s.found || s.mysql_running) && !s.same_mysql_as), im = S.imp;
  if (!srcs.length) return emptyState({ fig: 'loupe', ic: 'import', title: 'Nothing to import', text: 'LocalSites didn’t find MAMP, MAMP PRO or XAMPP on this computer. Projects in your folders are picked up automatically.',
    actions: `<button class="btn" data-cmd="addfolder">${icon.folderPlus}Add a projects folder</button>` });
  const srcChips = srcs.length ? srcs.map(s => `<div class="dotted"><span class="dot ${s.mysql_running ? 'on' : 'off'}"></span>${esc(s.name)}<span class="note">MySQL ${s.mysql_running ? 'running' : 'stopped'}</span></div>`).join('') : '<span class="note">No MAMP, MAMP PRO or XAMPP found.</span>';
  const hosts = S.sites.filter(s => s.imported_from).length;
  // MAMP and XAMPP keep projects in htdocs: offer to add it as a projects folder
  const htdocs = st.import_sources.filter(s => s.found && s.docroot && s.docroot_projects && !S.sites.some(x => x.path.startsWith(s.docroot + '/')));
  const htdocsPart = htdocs.map(s => `<div class="callout">${icon.folderPlus}<div><b>${s.docroot_projects === 1 ? '1 project' : s.docroot_projects + ' projects'} in ${esc(s.name)}’s htdocs folder</b>
    <p class="note">${esc(s.docroot)} isn’t one of your projects folders yet. Add it and LocalSites lists those projects, with the PHP version ${esc(s.name)} used. Nothing in it is changed.</p>
    <button class="btn sm" data-addroot="${esc(s.docroot)}" data-addrootlabel="${esc(s.id)}-htdocs">${icon.folderPlus}Add as a projects folder</button></div></div>`).join('');
  let dbPart = `<div class="form-row">
      <select class="input" id="impSource">${srcs.map(s => `<option value="${s.id}" ${s.id === im.source ? 'selected' : ''}>${esc(s.name)}</option>`).join('')}</select>
      <input class="input" id="impUser" value="${esc(im.user)}" placeholder="MySQL user" style="width:120px">
      <input class="input" id="impPass" type="password" placeholder="MySQL password" style="width:180px" value="${esc(im.password)}">
      <button class="btn" data-cmd="impconnect">Connect</button></div>
      <p class="note">The password is used only for this copy and is never saved.</p>${im.err ? `<p class="note warn">${esc(im.err)}</p>` : ''}`;
  if (im.dbs) {
    const existing = new Set((S.dbs || []).map(d => d.name));
    dbPart += `<div class="flat" style="margin-top:10px"><table class="t"><thead><tr><th></th><th>Database</th><th class="num">Tables</th><th class="num">Size</th><th>Result</th></tr></thead><tbody>` +
      im.dbs.map(d => {
        const rep = im.reports[d.name], already = existing.has(d.name) && !rep;
        let result = already ? '<span class="note">Already in LocalSites</span>' : '';
        if (rep?.running) result = '<span class="spinner" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i></span>';
        else if (rep?.error) result = `<span class="bad">${esc(rep.error)}</span>`;
        else if (rep) result = rep.ok ? `<span class="ok">✓ ${rep.tables.length} tables identical · ${esc(rep.duration)}</span>` : '<span class="bad">✗ differences found</span>';
        return `<tr><td style="width:30px"><input type="checkbox" data-impdb="${esc(d.name)}" ${im.chosen.has(d.name) ? 'checked' : ''} ${already || rep ? 'disabled' : ''}></td>
          <td><b>${esc(d.name)}</b></td><td class="num">${d.tables}</td><td class="num">${d.size_mb.toFixed(1)} MB</td><td>${result}</td></tr>`;
      }).join('') + `</tbody></table></div>
      <div class="form-row" style="margin-top:12px"><button class="btn primary" data-cmd="impcopy" ${im.chosen.size && !im.running ? '' : 'disabled'}>Copy & verify ${im.chosen.size || ''} database${im.chosen.size === 1 ? '' : 's'}</button>
      <span class="note">Read-only on the source. Every table is compared row by row after copying.</span></div>`;
  }
  return `<div class="pad">
    ${UI.section({ title: 'Found on this computer' })}${srcChips}
      <p class="note" style="margin-bottom:0">${hosts} project${hosts === 1 ? '' : 's'} picked up their PHP version and web root from these tools.</p>${htdocsPart}
    ${UI.section({ title: 'Copy databases to LocalSites MySQL 8.4' })}${dbPart}
    ${UI.section({ title: 'Connect projects to their copied database' })}${connectTable()}</div>`;
}

function connectTable() {
  const dbs = new Set((S.dbs || []).filter(d => d.owner).map(d => d.name));
  const rows = S.sites.filter(s => s.env?.database);
  if (!rows.length) return '<p class="note" style="margin:0">No project has database settings in a <code>.env</code> file. Use <b>Copy .env</b> in Databases to get a login for other setups.</p>';
  return `<div class="flat"><table class="t ct"><thead><tr><th>Project</th><th>Database in .env</th><th>Uses</th><th></th></tr></thead><tbody>${rows.map(s => {
    const connected = s.db_server === 'localsites' && s.database === s.env.database;
    let action;
    if (connected) action = `<span class="ok">${icon.check} Connected</span>${s.env.backups ? ` <button class="btn ghost" data-restoreenv="${esc(s.folder)}">${icon.undo}Undo</button>` : ''}`;
    else if (dbs.has(s.env.database)) action = `<button class="btn primary" data-connectdb="${esc(s.folder)}" data-db="${esc(s.env.database)}">${icon.plug}Connect</button>`;
    else action = '<span class="note">Copy this database first</span>';
    return `<tr><td><b>${esc(s.folder)}</b></td><td><code>${esc(s.env.database)}</code></td><td>${s.db_server === 'mamp' ? 'MAMP MySQL' : 'MySQL 8.4'}</td><td style="text-align:right;white-space:nowrap">${action}</td></tr>`;
  }).join('')}</tbody></table></div>
  <p class="note" style="margin:8px 0 0">Connect backs up <code>.env</code>, writes the database’s own login into it and switches the project to LocalSites MySQL. Undo puts everything back. Your MAMP databases are never changed.</p>`;
}

/* --- Env Editor: a project's variables (or php.ini overrides) as rows, values hidden until asked --- */
// Lines from a .env file: NAME=value, "export NAME=value", quotes and # comments
function parseEnv(text) {
  const out = [];
  for (let line of text.split('\n')) {
    line = line.trim().replace(/^export\s+/, '');
    if (!line || line.startsWith('#')) continue;
    const i = line.indexOf('=');
    if (i < 1) { out.push({ bad: line }); continue; }
    let v = line.slice(i + 1).trim();
    const q = v[0];
    if ((q === '"' || q === "'") && v.lastIndexOf(q) > 0) v = v.slice(1, v.lastIndexOf(q));
    else v = v.replace(/\s+#.*$/, '');
    out.push({ k: line.slice(0, i).trim(), v });
  }
  return out;
}
function kvEditor(s, env) {
  let rows = Object.entries((env ? s.env_vars : s.php_ini) || {}).map(([k, v]) => ({ k, v })), show = !env;
  if (!rows.length) rows.push({ k: '', v: '' });
  const nameOK = env ? /^[A-Za-z_][A-Za-z0-9_]*$/ : /^[a-z0-9_.]+$/i;
  const dup = (i) => rows[i].k && rows.findIndex(r => r.k === rows[i].k) !== i;
  const rowsHTML = () => rows.map((r, i) => `<div class="kv-row"><input class="input mono sm ${(r.k && !nameOK.test(r.k)) || dup(i) ? 'invalid' : ''}" data-kvk="${i}" value="${esc(r.k)}" placeholder="${env ? 'NAME' : 'memory_limit'}" spellcheck="false" autocomplete="off" aria-label="Name">
      <span class="kv-eq">=</span><input class="input mono sm" data-kvv="${i}" type="${show ? 'text' : 'password'}" value="${esc(r.v)}" placeholder="${env ? 'value' : '512M'}" spellcheck="false" autocomplete="off" aria-label="Value">
      <button class="icon-btn" data-kvdel="${i}" title="Remove">${icon.trash}</button></div>`).join('');
  const p = dialog(`<h3>${env ? 'Environment variables' : 'php.ini overrides'} · ${esc(s.name)}</h3>
    <p class="note">${env ? 'Set for the dev server when it starts. Your <code>.env</code> file is not changed.' : 'For this project only, on top of Settings → PHP.'}</p>
    <div class="kv-tools">${UI.btn('Add', { ic: 'plus', attrs: 'data-kvadd="1"' })}${UI.btn(env ? 'Paste .env' : 'Paste lines', { ic: 'copy', kind: 'ghost', attrs: 'data-kvpaste="1"' })}<span class="spacer"></span>
      ${env ? `<label class="form-row note" style="gap:6px"><input type="checkbox" id="kvShow"> Show values</label>` : ''}</div>
    <div class="kv-paste" id="kvPaste" hidden><textarea class="input mono" id="kvPasteText" rows="5" spellcheck="false" placeholder="${env ? 'API_URL=http://127.0.0.1:8000\nexport DEBUG=true' : 'memory_limit=512M\nmax_execution_time=120'}"></textarea>
      <div class="form-row" style="justify-content:flex-end">${UI.btn('Add these', { kind: 'primary', attrs: 'data-kvimport="1"' })}</div></div>
    <div class="kv-head"><span>Name</span><span></span><span>Value</span><span></span></div>
    <div class="kv-rows" id="kvRows">${rowsHTML()}</div>
    <p class="note warn" id="kvErr" role="alert"></p>
    <div class="form-row" style="justify-content:flex-end;margin-top:8px"><button class="btn ghost" data-dlg="cancel">Cancel</button><button class="btn primary" id="kvSave">Save</button></div>`);
  const box = $('#keysDialog'), draw = (focus) => { box.querySelector('#kvRows').innerHTML = rowsHTML(); if (focus) box.querySelector(focus)?.focus(); };
  const first = box.querySelector('input'); if (first) first.onkeydown = null; // Enter in a field must not close the editor
  box.querySelector('[data-kvk="0"]')?.focus();
  box.oninput = (e) => { const t = e.target;
    if (t.dataset.kvk !== undefined) { rows[+t.dataset.kvk].k = t.value.trim(); const pos = t.selectionStart; draw(`[data-kvk="${t.dataset.kvk}"]`); box.querySelector(`[data-kvk="${t.dataset.kvk}"]`).setSelectionRange(pos, pos); }
    if (t.dataset.kvv !== undefined) rows[+t.dataset.kvv].v = t.value; };
  box.onchange = (e) => { if (e.target.id === 'kvShow') { show = e.target.checked; draw(); } };
  box.onclick = (e) => { const t = e.target.closest('[data-kvadd],[data-kvdel],[data-kvpaste],[data-kvimport]'); if (!t) return;
    if (t.dataset.kvadd) { rows.push({ k: '', v: '' }); draw(`[data-kvk="${rows.length - 1}"]`); }
    if (t.dataset.kvdel !== undefined) { rows.splice(+t.dataset.kvdel, 1); if (!rows.length) rows.push({ k: '', v: '' }); draw(); }
    if (t.dataset.kvpaste) { const pz = box.querySelector('#kvPaste'); pz.hidden = !pz.hidden; if (!pz.hidden) box.querySelector('#kvPasteText').focus(); }
    if (t.dataset.kvimport) {
      const got = parseEnv(box.querySelector('#kvPasteText').value), bad = got.filter(x => x.bad);
      let added = 0, updated = 0;
      rows = rows.filter(r => r.k || r.v);
      for (const { k, v } of got.filter(x => !x.bad)) { const r = rows.find(x => x.k === k); if (r) { r.v = v; updated++; } else { rows.push({ k, v }); added++; } }
      if (!rows.length) rows.push({ k: '', v: '' });
      box.querySelector('#kvPasteText').value = ''; box.querySelector('#kvPaste').hidden = true; draw();
      box.querySelector('#kvErr').textContent = [added || updated ? `Added ${added}, updated ${updated}.` : '', bad.length ? `Skipped ${plural(bad.length, 'line')} without NAME=value: ${bad[0].bad}` : ''].filter(Boolean).join(' ');
    } };
  box.querySelector('#kvSave').onclick = async () => {
    const list = rows.filter(r => r.k || r.v), err = box.querySelector('#kvErr');
    const bad = list.find(r => !nameOK.test(r.k)), twice = list.find((r, i) => list.findIndex(x => x.k === r.k) !== i);
    if (bad) { err.textContent = bad.k ? `“${bad.k}” isn’t a valid name${env ? ': letters, digits and _, not starting with a digit' : ''}.` : 'A value has no name.'; return; }
    if (twice) { err.textContent = `${twice.k} is there twice.`; return; }
    try {
      const r = await bridge.call('sites.update', { folder: s.folder, [env ? 'env_vars' : 'php_ini']: Object.fromEntries(list.map(x => [x.k, x.v])) });
      box.querySelector('[data-dlg="cancel"]').click();
      S.sites = r.sites; logToast(r); render();
    } catch (e) { err.textContent = e.message; }
  };
  p.then(() => { box.oninput = box.onchange = box.onclick = null; });
  return p;
}

/* --- settings --- */
function snippet(title, text) {
  return `<div class="st">${esc(title)}<span class="spacer"></span><button class="btn ghost" data-copy="${esc(text)}" style="height:24px">${icon.copy}Copy</button></div><pre class="mini" style="max-height:none">${esc(text)}</pre>`;
}
const SETTING_SECTIONS = [
  ['general', 'General', 'sliders'], ['folders', 'Projects folders', 'folder'], ['domains', 'Domains & ports', 'network'], ['php', 'PHP', 'php'], ['mysql', 'MySQL', 'db'],
  ['agents', 'AI agents (MCP)', 'agent'], ['connections', 'Connections', 'plugZap'], ['storage', 'Storage', 'hardDrive'], ['problems', 'Problems', 'alertCircle'], ['notifications', 'Notifications', 'bell'], ['updates', 'Updates', 'sparkles'], ['advanced', 'Advanced', 'cpu'],
];
function setVal(key) { return key in S.setDraft ? S.setDraft[key] : S.settings?.[key]; }
function iniVal(key) { const k = 'php_ini.' + key; return k in S.setDraft ? S.setDraft[k] : (S.settings?.php_ini?.[key] ?? ''); }
function settingRow(label, help, control, field) {
  const err = field && S.setErrors[field];
  return `<div class="setting"><div><div class="label">${esc(label)}</div>${help ? `<div class="desc">${help}</div>` : ''}</div><div class="control">${control}</div>${err ? `<div class="field-error" role="alert">${esc(err)}</div>` : ''}</div>`;
}
function textInput(field, value, attrs = '') {
  return `<input class="input ${S.setErrors[field] ? 'invalid' : ''}" data-setting="${field}" value="${esc(value ?? '')}" spellcheck="false" ${attrs}>`;
}
function saveBar() {
  const dirty = Object.keys(S.setDraft).length;
  return `<div class="save-bar">${dirty ? '<span class="note">Unsaved changes</span>' : ''}
    <button class="btn ghost" data-cmd="setrevert" ${dirty ? '' : 'disabled'}>Discard</button>
    <button class="btn primary" data-cmd="setsave" ${dirty && !S.setSaving ? '' : 'disabled'}>${S.setSaving ? 'Saving…' : 'Save changes'}</button></div>`;
}
/* --- updates: opt-in checks, signed downloads, install on restart or quit, switch back --- */
const UPD_MODES = [
  ['notify', 'Tell me', 'A notification and a note here. You choose when to install.'],
  ['download', 'Download it, install when I quit', 'Downloads in the background. Installs the next time you quit LocalSites, or when you click Restart and install.'],
  ['auto', 'Install automatically', 'Same, and if LocalSites is still open it installs itself between 2 and 5 am and comes back in the menu bar.'],
];
function updPending() { const u = S.upd; return !!(u?.latest && !u.skipped && ['available', 'downloading', 'ready'].includes(u.phase)); }
const mb = (b) => b >= 1 << 20 ? (b / (1 << 20)).toFixed(1) + ' MB' : Math.max(1, Math.round(b / 1024)) + ' KB';
async function loadUpdate() { S.upd = await bridge.call('update.status'); }
function pollUpdate() {
  clearTimeout(pollUpdate.t);
  if (!['checking', 'downloading', 'installing'].includes(S.upd?.phase)) return;
  pollUpdate.t = setTimeout(async () => {
    const before = S.upd?.phase;
    try { await loadUpdate(); } catch (_) { /* the service may be restarting for the update */ }
    if (S.updAfter && before === 'downloading' && S.upd?.phase === 'ready') { S.updAfter = false; installUpdate(); }
    if (S.upd?.phase === 'error' && before === 'downloading') toast(S.upd.error, 'err');
    if (before === 'downloading' && S.upd?.phase === 'ready') promptUpdateReady();
    if (cur().view === 'settings' && S.setSec === 'updates') renderView();
    renderSide(); pollUpdate();
  }, 600);
}
// When an update has finished downloading and the person hasn't said when to install it, ask once.
async function promptUpdateReady() {
  const u = S.upd, v = u?.latest?.version;
  if (!v || u.phase !== 'ready' || u.skipped || u.on_quit || S.updAfter || S.updPrompted === v || !window.go?.main?.App?.InstallUpdate) return;
  S.updPrompted = v;
  const items = (u.latest.notes || []).slice(0, 3).map(i => `<li>${esc(i)}</li>`).join('');
  const r = await dialog(`<h3>LocalSites ${esc(v)} is ready to install</h3>${items ? `<ul class="upd-notes">${items}</ul>` : ''}
    <p class="note">Restarting takes a few seconds and your projects keep their settings. If you choose later, it installs the next time you quit LocalSites.</p>
    <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn ghost" data-dlg="cancel">Not now</button><button class="btn" data-dlg="later">When I quit</button><button class="btn primary" data-dlg="ok">Restart now</button></div>`);
  if (r === true) return command('updinstall');
  if (r === 'later') return command('updlater');
}
async function installUpdate(rollback = false) {
  if (!window.go?.main?.App?.InstallUpdate) return toast('Install updates from the LocalSites app.', 'warn');
  S.upd = { ...S.upd, phase: 'installing' }; renderView();
  try { await (rollback ? window.go.main.App.RollbackUpdate() : window.go.main.App.InstallUpdate()); }
  catch (e) { toast(String(e?.message || e), 'err'); await act(loadUpdate); renderView(); }
}
async function setUpdSetting(k, v) {
  const r = await act(() => bridge.call('settings.update', { [k]: v }), 'Updates');
  if (r) { await act(loadSettings); renderView(); }
  return r;
}
function updCard(u) {
  const notes = (m) => m?.notes?.length ? `<ul class="upd-notes">${m.notes.map(i => `<li>${esc(i)}</li>`).join('')}</ul>` : '';
  const head = (ic, title, sub, status = '') => `<div class="upd-h"><span class="c-ic">${icon[ic]}</span><div class="upd-t"><div class="c-title">${title}</div>${sub ? `<div class="c-sub">${sub}</div>` : ''}</div>${status}</div>`;
  const checked = u.last_check ? `Checked ${ago(u.last_check)}.` : '';
  const m = u.latest, ver = esc(m?.version || '');
  const facts = m ? [m.security ? UI.status('warn', 'Security fix') : '', m.date ? UI.tag(m.date) : '', u.size ? UI.tag(mb(u.size)) : '', m.channel === 'beta' ? UI.tag('beta') : ''].join('') : '';
  const page = u.release_url ? UI.btn('Release page', { ic: 'external', kind: 'ghost', attrs: `data-openweb="${esc(u.release_url)}"` }) : '';
  const canInstall = u.supported && u.signed;
  const again = UI.btn('Check again', { kind: 'ghost', ic: 'refresh', attrs: 'data-cmd="updcheck"' });
  if (u.phase === 'checking') return `<div class="upd">${head('refresh', 'Checking for updates…', 'Reading the list of releases.', UI.status('busy', 'Checking'))}</div>`;
  if (u.phase === 'installing') return `<div class="upd">${head('rocket', 'Installing…', 'LocalSites quits, swaps the app and opens again. Projects pause for a few seconds.', UI.status('busy', 'Installing'))}${m ? updPipeline(u) : ''}</div>`;
  if (m && u.phase === 'downloading') {
    const pct = u.size ? Math.min(100, Math.round(100 * (u.done || 0) / u.size)) : 0;
    return `<div class="upd">${head('download2', `Downloading LocalSites ${ver}`, `${mb(u.done || 0)} of ${mb(u.size || 0)}`, UI.status('busy', pct + '%'))}
      <div class="bar" role="progressbar" aria-valuenow="${pct}" aria-valuemin="0" aria-valuemax="100" aria-label="Download progress"><span style="width:${pct}%"></span></div>${updPipeline(u)}
      <div class="upd-f"><span class="note">When it's downloaded:</span><div class="seg" role="group" aria-label="When it's downloaded">${[['updnow', 'Restart and install', S.updAfter], ['updquit', 'Install when I quit', !S.updAfter && u.on_quit]].map(([c, l, on]) => `<button data-cmd="${c}" class="${on ? 'on' : ''}">${l}</button>`).join('')}</div></div>
      <p class="note">${S.updAfter ? 'LocalSites restarts as soon as the update is downloaded and checked.' : u.on_quit ? 'You can keep working. It installs the next time you quit LocalSites.' : 'You can keep working. Nothing changes until you install it.'}</p></div>`;
  }
  if (m && u.phase === 'ready') {
    const later = u.on_quit;
    return `<div class="upd ready">${head('rocket', `LocalSites ${ver} is ready to install`, m.title ? esc(m.title) : '', `<span class="upd-facts">${facts}</span>${later ? UI.status('on', 'Installs when you quit') : ''}`)}${updPipeline(u)}${notes(m)}
      <div class="upd-f">${UI.btn('Restart now', { kind: 'primary', ic: 'refresh', attrs: 'data-cmd="updinstall"' })}${later ? '' : UI.btn('Install when I quit', { attrs: 'data-cmd="updlater"' })}<span class="spacer"></span>${again}${UI.btn('Skip this version', { kind: 'ghost', attrs: 'data-cmd="updskip"' })}</div>
      <p class="note">Projects pause for a few seconds while LocalSites restarts. Settings are backed up first. ${checked}${later ? ' If you don’t restart now, it installs the next time you quit LocalSites.' : ''}</p></div>`;
  }
  if (m && (u.phase === 'available' || (u.phase === 'error' && m))) {
    const err = u.phase === 'error' ? `<p class="upd-err" role="alert">${esc(u.error)}</p>` : '';
    if (u.skipped) return `<div class="upd">${head('sparkles', `LocalSites ${ver} is available`, 'You chose to skip this version. Automatic checks won’t mention it again.', `<span class="upd-facts">${facts}</span>`)}
      <div class="upd-f">${UI.btn('Show it again', { attrs: 'data-cmd="updunskip"' })}${page}<span class="spacer"></span>${again}</div></div>`;
    const main = canInstall ? UI.btn(u.phase === 'error' ? 'Try again' : 'Download and install', { kind: 'primary', ic: 'download2', attrs: 'data-cmd="updget"' })
      : UI.btn('Download from the release page', { kind: 'primary', ic: 'external', attrs: `data-openweb="${esc(u.release_url || '')}"` });
    return `<div class="upd">${head('sparkles', `LocalSites ${ver} is available`, m.title ? esc(m.title) : '', `<span class="upd-facts">${facts}</span>`)}${notes(m)}${err}
      <div class="upd-f">${main}${canInstall ? UI.btn('Download only', { attrs: 'data-cmd="upddl"' }) : ''}<span class="spacer"></span>${again}${UI.btn('Skip this version', { kind: 'ghost', attrs: 'data-cmd="updskip"' })}</div>
      ${canInstall ? `<p class="note">You’re on ${esc(u.current)}. ${u.size ? mb(u.size) + ' download. ' : ''}LocalSites restarts to install it; projects pause for a few seconds. ${checked}${u.release_url ? ` <a class="link" data-openweb="${esc(u.release_url)}">Release page</a>` : ''}</p>`
        : `<p class="note">${u.supported ? 'This build has no update key, so it can’t install updates itself.' : (isMac ? 'Installing from inside the app works on macOS for now.' : 'This copy wasn’t installed from the .deb or .rpm package, so it can’t update itself. Install the package from the release page; after that, updates also arrive with your system updates.')}</p>`}</div>`;
  }
  if (u.phase === 'error') return `<div class="upd">${head('alert', 'Couldn’t check for updates', esc(u.error), UI.status('err', 'Problem'))}<div class="upd-f">${UI.btn('Try again', { ic: 'refresh', attrs: 'data-cmd="updcheck"' })}</div></div>`;
  const auto = setVal('update_auto_check');
  return `<div class="upd">${head('check', u.last_check ? 'You’re up to date' : 'Not checked yet', u.last_check ? `LocalSites ${esc(u.current)} is the newest version. ${checked}` : auto ? 'The first check runs within the hour.' : 'Automatic checks are off. You can check at any time.', u.last_check ? UI.status('on', 'Up to date') : '')}
    <div class="upd-f">${UI.btn('Check now', { ic: 'refresh', attrs: 'data-cmd="updcheck"' })}</div></div>`;
}
function updatesPage() {
  const v = S.version, u = S.upd, mode = setVal('update_mode') || 'notify', chan = setVal('update_channel') || 'stable';
  if (!u) act(async () => { await loadUpdate(); pollUpdate(); renderView(); });
  const ask = S.settings && !setVal('update_asked') ? `<div class="upd ask"><div class="upd-h"><span class="c-ic">${icon.sparkles}</span><div class="upd-t"><div class="c-title">Check for updates automatically?</div>
      <div class="c-sub">Once a day LocalSites reads the public list of releases on GitHub. Nothing about you, this Mac or your projects is sent. You decide what happens when there’s a new version.</div></div></div>
      <div class="upd-f">${UI.btn('Turn on', { kind: 'primary', attrs: 'data-cmd="updoptin"' })}${UI.btn('Not now', { kind: 'ghost', attrs: 'data-cmd="updoptout"' })}</div></div>` : '';
  const choice = `<div class="choice" role="radiogroup" aria-label="When there’s an update">${UPD_MODES.map(([id, label, desc]) => `<label class="choice-row ${mode === id ? 'on' : ''}">
      <input type="radio" name="updmode" value="${id}" data-updset="update_mode" ${mode === id ? 'checked' : ''}><span><span class="label">${esc(label)}</span><span class="desc">${esc(desc)}</span></span></label>`).join('')}</div>`;
  return `<h2>Updates</h2><p class="lead">You’re on LocalSites ${esc(v?.version || u?.current || '')}${chan === 'beta' ? ' (beta channel)' : ''}.</p>
    ${u?.result ? `<p class="upd-result">${icon.check}${esc(u.result)}</p>` : ''}
    ${ask}
    ${u ? updCard(u) : '<div class="upd"><span class="skeleton" style="width:40%"></span></div>'}
    <h3 class="sub">How updates work</h3>
    ${settingRow('Check automatically', 'Once a day, only while LocalSites is running. Off means LocalSites only contacts GitHub when you check for, download or install an update.', UI.toggle(!!setVal('update_auto_check'), 'data-updset="update_auto_check"', 'Check automatically'))}
    <div class="setting col"><div><div class="label">When there’s an update</div><div class="desc">Applies to automatic checks and to updates you download.</div></div>${choice}</div>
    ${settingRow('Channel', 'Beta gets new features a few days early and may have rough edges.', `<div class="seg" role="group" aria-label="Channel">${[['stable', 'Stable'], ['beta', 'Beta']].map(([id, l]) => `<button data-updchan="${id}" class="${chan === id ? 'on' : ''}">${l}</button>`).join('')}</div>`)}
    ${settingRow('Switch back', u?.kept ? `LocalSites ${esc(u.kept)} is kept from before the last update.` : 'After an update, the previous version is kept here so you can go back in one click.',
      UI.btn(u?.kept ? `Switch to ${u.kept}` : 'Nothing kept yet', { ic: 'history2', attrs: `data-cmd="updrollback" ${u?.kept && u?.supported ? '' : 'disabled'}` }))}
    <p class="note upd-safety">${icon.shield}<span>Every update is signed. Before installing, LocalSites checks the signature against the key built into this app, the download’s checksum, and that the new app starts on this Mac. If any check fails, the download is deleted and nothing changes.</span></p>
    <h3 class="sub">What's new</h3>
    ${releaseList(v?.changelog || [])}`;
}
// The version this app is stays open; the next few are one line each; the rest sit behind one more line.
function releaseList(cl, shown = 6) {
  const rel = (r, open) => `<details class="release"${open ? ' open' : ''}><summary>${icon.chevronR}<b>${esc(r.version)}</b><span class="rel-t">${esc(r.title)}</span><span class="rel-d">${esc(r.date)}</span></summary><ul>${r.items.map(i => `<li>${esc(i)}</li>`).join('')}</ul></details>`;
  return cl.slice(0, shown).map((r, i) => rel(r, i === 0)).join('')
    + (cl.length > shown ? `<details class="release older"><summary>${icon.chevronR}<span class="rel-t">Older releases</span><span class="rel-d">${cl.length - shown}</span></summary>${cl.slice(shown).map(r => rel(r, false)).join('')}</details>` : '');
}
/* --- problems: what went wrong on this Mac, and opt-in reports (cleaned, reviewed before sending) --- */
const PROB_KIND = { crash: ['Crash', 'err'], service: ['Service', 'warn'], update: ['Update', 'warn'], install: ['Install', 'warn'], ui: ['App', 'off'] };
const REPORT_MODES = [['off', 'Off'], ['ask', 'Ask me'], ['auto', 'Automatic']];
async function loadProblems() { // an older service doesn't know problems yet: stay quiet until it restarts
  try { S.prob = await bridge.call('problems.list'); } catch (e) { if (!/unknown method/i.test(String(e?.message || e))) throw e; S.prob = { problems: [], report: { mode: 'off', can_send: false }, old: true }; }
}
async function loadGone() { try { S.probGone = (await bridge.call('problems.list', { dismissed: true })).problems || []; } catch (_) { S.probGone = []; } }
function probNew() { return (S.prob?.problems || []).filter(p => !p.sent && p.kind !== 'ui').length; }
async function reviewProblem(id) {
  const p = (S.prob?.problems || []).find(x => x.id === id); if (!p) return;
  const canSend = S.prob?.report?.can_send;
  const ov = $('#keysOverlay'), box = $('#keysDialog');
  let bundle = false, text = '';
  const load = async () => {
    const r = await act(() => bridge.call('problems.preview', { id, bundle }), 'Report'); text = r?.text || '';
    const files = r?.bundle_files?.length ? `\n\nFiles in the debug bundle (cleaned the same way; saved connections and web access logs are left out):\n${r.bundle_files.map(f => '  ' + f).join('\n')}` : '';
    const pre = box.querySelector('pre'); if (pre) pre.textContent = text + files; };
  box.innerHTML = `<h3>${canSend ? 'Send a problem report?' : 'Problem report'}</h3>
    <p class="note">This is exactly what ${canSend ? 'will be sent' : 'you can copy'}. Passwords, tokens, e-mail addresses, IP addresses and your user name were removed; project names are replaced with codes.</p>
    <pre class="report-preview" tabindex="0" aria-label="Report">Loading…</pre>
    ${canSend ? `<label class="form-row note" style="gap:8px;margin-top:10px"><input type="checkbox" id="repBundle"> Attach a debug bundle (logs and settings, cleaned the same way; its files are listed above)</label>` : '<p class="note">This build can’t send reports. Copy it into a GitHub issue instead.</p>'}
    <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn ghost" data-r="cancel">Cancel</button><button class="btn" data-r="copy">${icon.copy}Copy</button>${canSend ? `<button class="btn primary" data-r="send">${icon.send}Send report</button>` : ''}</div>`;
  ov.classList.add('open');
  const close = () => { ov.classList.remove('open'); ov.onmousedown = null; box.onkeydown = null; };
  ov.onmousedown = (e) => { if (e.target === ov) close(); };
  box.onkeydown = (e) => { if (e.key === 'Escape') { e.preventDefault(); close(); } };
  box.querySelector('#repBundle')?.addEventListener('change', (e) => { bundle = e.target.checked; load(); });
  box.querySelector('[data-r="cancel"]').onclick = close;
  box.querySelector('[data-r="copy"]').onclick = async () => { await act(() => bridge.copy(text)); toast('Report copied'); };
  const send = box.querySelector('[data-r="send"]');
  if (send) {
    send.focus();
    send.onclick = async () => {
      send.disabled = true; send.textContent = 'Sending…';
      const r = await act(() => bridge.call('problems.send', { id, bundle }), 'Report');
      close(); if (r) { toast('Report sent. Thank you'); await act(loadProblems); renderView(); }
    };
  }
  await load();
}
function problemsPage() {
  if (!S.prob) act(async () => { await loadProblems(); renderView(); });
  const list = S.prob?.problems || [], info = S.prob?.report || { mode: 'off', can_send: false }, mode = setVal('report_mode') || info.mode || 'off';
  const gone = S.probShowGone ? S.probGone || [] : [], goneN = S.prob?.dismissed || 0;
  if (S.probShowGone && !S.probGone) act(async () => { await loadGone(); renderView(); });
  const row = (p, back) => { const [label, st] = PROB_KIND[p.kind] || [p.kind, 'off'];
    return `<div class="prob ${p.sent ? 'sent' : ''}"><div class="prob-main">
      <div class="prob-t">${UI.status(st, label)}<span class="prob-title">${esc(p.title)}</span></div>
      <div class="note">${p.count > 1 ? `${p.count} times · last ` : ''}${ago(p.last)} · LocalSites ${esc(p.version)}${p.sent ? ` · ${icon.check} Report sent ${ago(p.sent)}` : ''}</div></div>
      <div class="prob-a">${back ? UI.btn('Restore', { ic: 'rotateCcw', attrs: `data-probrestore="${esc(p.id)}"` })
        : UI.btn(p.sent ? 'View report' : info.can_send ? 'Review and send' : 'View report', { attrs: `data-probreview="${esc(p.id)}"` }) + UI.iconBtn('x', 'Dismiss', `data-probdismiss="${esc(p.id)}"`)}</div></div>`; };
  return `<h2>Problems</h2><p class="lead">Things that went wrong on this Mac: crashes, services that stopped, failed updates and installs, and app errors. They stay here unless you choose to send a report.</p>
    ${settingRow('Send problem reports', 'Reports help fix bugs. Each report is cleaned first: passwords, tokens, e-mail and IP addresses and your user name are removed, project names become codes. Off means nothing is ever sent; with Ask me, you review each report first.',
      `<div class="seg" role="group" aria-label="Send problem reports">${REPORT_MODES.map(([id, l]) => `<button data-repmode="${id}" class="${mode === id ? 'on' : ''}">${l}</button>`).join('')}</div>`)}
    ${info.can_send ? '' : '<p class="note">This build has no report address yet, so reports can be copied (for a GitHub issue) but not sent.</p>'}
    <h3 class="sub">On this Mac${list.length ? ` · ${list.length}` : ''}</h3>
    ${!S.prob ? '<span class="skeleton" style="width:40%"></span>' : list.length ? list.map(p => row(p)).join('') + `<div class="form-row" style="justify-content:flex-end;margin-top:12px">${UI.btn('Clear all', { kind: 'ghost', attrs: 'data-probdismiss=""' })}</div>`
      : `<div class="prob-empty">${icon.check}<div><div class="label">No problems</div><div class="note">When something goes wrong, it appears here with the details needed to fix it.</div></div></div>`}
    ${goneN ? `<div class="form-row" style="margin-top:12px"><button class="btn ghost" data-probgone="1">${S.probShowGone ? 'Hide dismissed' : `Show dismissed (${goneN})`}</button><span class="note">Kept for 30 days, then removed.</span></div>` : ''}
    ${gone.map(p => row(p, true)).join('')}`;
}
/* --- Theme Studio. Pick an accent hue,
   drag the corner radius, watch a sample card restyle as you go, then copy the CSS variables. Saved on this
   computer only; fonts stay the same. --- */
const ACCENT_PRESETS = [['Default', null], ['Violet', 300], ['Rose', 12], ['Amber', 62], ['Emerald', 158], ['Sky', 230]];
const LOOK_DEFAULT = { palette: 'default', hue: null, radius: 6 };
S.look = (() => { const v = { ...LOOK_DEFAULT, ...store.get('look', {}) }; if (typeof v.radius !== 'number') v.radius = 6; if (typeof v.hue !== 'number') v.hue = null; return v; })();
const isDarkNow = () => S.theme === 'dark' || (S.theme !== 'light' && matchMedia('(prefers-color-scheme: dark)').matches);
// One lightness and chroma per mode keeps every hue readable with its button text
const accentOf = (hue, dark) => `oklch(${dark ? 0.7 : 0.56} ${dark ? 0.15 : 0.18} ${Math.round(hue)})`;
function lum([r, g, b]) { const f = (c) => { c /= 255; return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4; }; return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b); }
const contrast = (a, b) => { const [x, y] = [lum(a), lum(b)].sort((m, n) => n - m); return (x + 0.05) / (y + 0.05); };
// Paint a colour onto a 1px canvas to read it back as sRGB (works for oklch in every engine)
function srgb(value) {
  const c = (srgb.c ||= document.createElement('canvas')); c.width = c.height = 1;
  const x = c.getContext('2d', { willReadFrequently: true }); x.clearRect(0, 0, 1, 1); x.fillStyle = '#000'; x.fillStyle = value; x.fillRect(0, 0, 1, 1);
  return [...x.getImageData(0, 0, 1, 1).data.slice(0, 3)];
}
const hexOf = (rgb) => '#' + rgb.map(v => Math.round(v).toString(16).padStart(2, '0')).join('');
function applyLook() {
  const root = document.documentElement, L = S.look, st = root.style;
  if (L.palette === 'mono') root.dataset.palette = 'mono'; else delete root.dataset.palette;
  for (const v of ['--brand', '--primary', '--ring', '--primary-foreground', '--radius', '--radius-xl']) st.removeProperty(v);
  if (L.hue !== null) {
    const a = accentOf(L.hue, isDarkNow()), rgb = srgb(a);
    st.setProperty('--brand', a); st.setProperty('--primary', a); st.setProperty('--ring', a);
    // the text on it: whichever of the near-white and near-black ink reads better on this exact colour
    st.setProperty('--primary-foreground', contrast(rgb, srgb(cssVar('--paper-ffffff'))) >= contrast(rgb, srgb(cssVar('--ink-0b0b0c'))) ? 'var(--paper-ffffff)' : 'var(--ink-0b0b0c)');
  }
  if (L.radius !== LOOK_DEFAULT.radius) { st.setProperty('--radius', L.radius + 'px'); st.setProperty('--radius-xl', Math.round(L.radius * 4 / 3) + 'px'); }
}
try { matchMedia('(prefers-color-scheme: dark)').addEventListener('change', applyLook); } catch (_) { /* old engines */ }
function setLook(patch, redraw = true) { S.look = { ...S.look, ...patch }; store.set('look', S.look); applyLook(); syncWindowColour(); if (redraw) renderView(); else tsLive(); }
const lookChanged = () => S.look.palette !== LOOK_DEFAULT.palette || S.look.hue !== LOOK_DEFAULT.hue || S.look.radius !== LOOK_DEFAULT.radius;
const cssVar = (v) => getComputedStyle(document.documentElement).getPropertyValue(v).trim();
// WCAG 2 contrast of the colours actually on screen (custom properties are read resolved, then painted to sRGB)
function lookChecks() {
  const get = (v) => srgb(cssVar(v));
  const btn = contrast(get('--primary'), get('--primary-foreground')), link = contrast(get('--brand'), get('--background'));
  const tag = (n, min) => `<span class="${n >= min ? 'ok' : 'warnc'}">${n.toFixed(1)}:1</span>`;
  return `Button text ${tag(btn, 4.5)} · links ${tag(link, 3)}${btn < 4.5 || link < 3 ? ' · may be hard to read' : ''}`;
}
function lookCSS() {
  const L = S.look, lines = [], dark = [];
  if (L.hue !== null) {
    const fg = (dark) => { const rgb = srgb(accentOf(L.hue, dark)), w = srgb(cssVar('--paper-ffffff')), k = srgb(cssVar('--ink-0b0b0c')); return hexOf(contrast(rgb, w) >= contrast(rgb, k) ? w : k); };
    lines.push(`  --primary: ${accentOf(L.hue, false)};`, `  --primary-foreground: ${fg(false)};`);
    dark.push(`  --primary: ${accentOf(L.hue, true)};`, `  --primary-foreground: ${fg(true)};`);
  }
  if (L.radius !== LOOK_DEFAULT.radius) lines.push(`  --radius: ${L.radius}px;`, `  --radius-xl: ${Math.round(L.radius * 4 / 3)}px;`);
  return `:root${L.palette === 'mono' ? '[data-palette="mono"]' : ''} {\n${lines.join('\n') || '  /* the default theme */'}\n}${dark.length ? `\n\n[data-theme="dark"] {\n${dark.join('\n')}\n}` : ''}`;
}
const tsCssHTML = () => esc(lookCSS()).split('\n').map(l => { const m = l.match(/^(\s*)(--[\w-]+)(:\s*)(.+)(;)$/); return `<span class="ts-l">${m ? `${m[1]}<span class="ts-var">${m[2]}</span>${m[3]}<span class="ts-val">${m[4]}</span>${m[5]}` : l || ' '}</span>`; }).join('');
let tsView = 'preview';
function themeStudio() {
  const L = S.look, preset = ACCENT_PRESETS.find(([, h]) => h === L.hue || (h !== null && L.hue !== null && Math.abs(h - L.hue) < 2));
  const dark = isDarkNow(), seg = (attr, cur, opts) => `<div class="ts-seg" role="radiogroup">${opts.map(([v, l]) => `<button role="radio" data-${attr}="${v}" class="${cur === v ? 'on' : ''}" aria-checked="${cur === v}">${l}</button>`).join('')}</div>`;
  const swatches = ACCENT_PRESETS.map(([name, h]) => { const on = preset?.[0] === name;
    return `<button class="ts-sw ${on ? 'on' : ''}" role="radio" aria-checked="${on}" aria-label="${name}" data-tshue="${h === null ? 'none' : h}" style="--sw:${h === null ? 'var(--indigo-5e6ad2)' : accentOf(h, dark)}">${on ? icon.check : ''}</button>`; }).join('');
  const grad = Array.from({ length: 13 }, (_, i) => accentOf(i * 30, dark)).join(', ');
  return `<h3 style="margin-top:28px">Theme</h3><p class="note">Saved on this computer only. Fonts stay the same.</p>
  <div class="ts">
    <div class="ts-ctl">
      <div class="ts-f"><div class="ts-fh"><span>Colours</span></div>${seg('themepal', L.palette, [['default', 'Default'], ['mono', 'Mono']])}</div>
      <div class="ts-f"><div class="ts-fh"><span>Accent</span><span class="ts-v" id="tsHueV">${preset ? preset[0] : Math.round(L.hue) + '°'}</span></div>
        <div class="ts-sws" role="radiogroup" aria-label="Accent presets">${swatches}</div>
        <input type="range" class="ts-hue" id="tsHue" min="0" max="360" value="${L.hue ?? 268}" aria-label="Accent hue" style="--grad:linear-gradient(to right, ${grad});--thumb:${L.hue === null ? 'var(--indigo-5e6ad2)' : accentOf(L.hue, dark)}"></div>
      <div class="ts-f"><div class="ts-fh"><span>Corners</span><span class="ts-v">${L.radius}px</span></div>
        ${seg('tsrad', String(L.radius), [['3', 'Sharp'], ['6', 'Default'], ['9', 'Round']])}</div>
      <p class="note ts-check" id="tsCheck">${lookChecks()}</p>
    </div>
    <div class="ts-out">
      <div class="ts-oh">${seg('tsview', tsView, [['preview', 'Preview'], ['css', 'CSS']])}<span class="spacer"></span>
        <button class="ts-act" data-themereset="1" ${lookChanged() ? '' : 'disabled'}>${icon.rotateCcw}Reset</button><button class="ts-act" data-themecopy="1">${icon.copy}Copy CSS</button></div>
      <div class="ts-stage">${tsView === 'css' ? `<pre class="ts-css"><code>${tsCssHTML()}</code></pre>` : `<div class="ts-card">
        <div class="ts-card-h"><span class="ts-ic">${TYPES.laravel.icon()}</span><div><p class="ts-t">shop</p><p class="note">Laravel · PHP 8.4</p></div><span class="ts-pill">Running</span></div>
        <label class="ts-field"><span>Address</span><span class="ts-inp"><span class="note">https://</span>shop.test</span></label>
        <div class="ts-row"><div><p class="ts-t2">Xdebug</p><p class="note">Port 9003</p></div><label class="switch"><input type="checkbox" checked tabindex="-1" aria-label="Preview switch"><span></span></label></div>
        <div><div class="ts-row note"><span>Disk used</span><span>68%</span></div><div class="ts-bar"><i></i></div></div>
        <div class="ts-btns"><button class="btn" tabindex="-1">Logs</button><button class="btn primary" tabindex="-1">${icon.globe}Open</button></div></div>`}</div>
    </div>
  </div>`;
}
// While a slider moves, restyle in place; a full redraw happens when it's let go
function tsLive() {
  const L = S.look, dark = isDarkNow(), hv = $('#tsHueV'), rv = $('#tsRadV'), hue = $('#tsHue'), rad = $('#tsRad'), ck = $('#tsCheck');
  if (hv) hv.textContent = (ACCENT_PRESETS.find(([, h]) => h === L.hue) || [L.hue === null ? 'Default' : Math.round(L.hue) + '°'])[0];
  if (hue) hue.style.setProperty('--thumb', L.hue === null ? 'var(--indigo-5e6ad2)' : accentOf(L.hue, dark));
  if (rv) rv.textContent = L.radius + 'px';
  if (rad) rad.style.setProperty('--pct', (L.radius / 14) * 100 + '%');
  if (ck) ck.innerHTML = lookChecks();
  document.querySelectorAll('.ts-sw').forEach(b => { const on = b.dataset.tshue === String(L.hue ?? 'none'); b.classList.toggle('on', on); b.setAttribute('aria-checked', on); b.innerHTML = on ? icon.check : ''; });
}
document.addEventListener('input', (e) => {
  if (e.target.id === 'tsHue') setLook({ hue: +e.target.value }, false);
  if (e.target.id === 'tsRad') setLook({ radius: +e.target.value }, false);
});
document.addEventListener('change', async (e) => {
  const id = e.target.dataset?.cnlook;
  if (!id) return;
  await act(() => bridge.call('connectors.update', { id, look: !!e.target.value }), 'Connections'); await loadConns(); renderView();
});
document.addEventListener('change', (e) => { if (e.target.id === 'tsHue' || e.target.id === 'tsRad') renderView(); });

/* --- AI agents: one list of agent apps, searchable, each a row with its config file and one action --- */
let agentQ = '';
// ~/Library/Application Support/Claude/claude_desktop_config.json → ~/…/Claude/claude_desktop_config.json
function shortPath(p = '') {
  const h = p.replace(/^\/Users\/[^/]+/, '~').replace(/^\/home\/[^/]+/, '~'), parts = h.split('/');
  return parts.length > 4 ? [parts[0], '…', ...parts.slice(-2)].join('/') : h;
}
function agentRow(c) {
  const ic = (AGENT_IC[c.id] || (() => icon.agent))();
  const where = c.config ? `<span class="ag-path" title="${esc(c.config)}"><code>${esc(shortPath(c.config))}</code>${UI.iconBtn('copy', 'Copy the full path', `data-copy="${esc(c.config)}"`)}</span>`
    : c.id === 'claude-code' ? '<span class="ag-path"><code>claude mcp add</code></span>' : c.manual ? '<span class="ag-path"><code>Paste the settings into the app</code></span>' : '';
  const [st, word] = !c.found ? ['off', 'Not installed'] : c.manual ? ['off', 'Set up by hand'] : c.problem ? ['warn', 'Needs a look'] : c.connected ? ['on', 'Connected'] : ['off', 'Not connected'];
  const state = `<span class="ag-st ${st}"><span class="dot ${st === 'on' ? 'on' : st === 'warn' ? 'warn' : 'off'}"></span>${word}</span>`;
  const action = !c.found ? '' : c.manual ? UI.btn('Disconnect', { kind: 'ghost', attrs: `data-agentoffmanual="${c.id}"` }) + UI.btn('Copy settings', { ic: 'copy', attrs: `data-copy="${esc(c.manual)}"` })
    : c.connected ? UI.btn('Disconnect', { kind: 'ghost', attrs: `data-agentoff="${c.id}"` })
    : UI.btn('Connect', { ic: 'plugZap', kind: 'primary', attrs: `data-agenton="${c.id}"`, title: c.config ? `Adds LocalSites to ${c.config} (a backup is saved next to it)` : '' });
  return `<div class="ag-row ${c.connected ? 'on' : ''} ${c.found ? '' : 'missing'}" ${c.found ? `data-agent="${c.id}"` : ''}><span class="ag-ic">${ic}</span>
    <div class="ag-m"><div class="ag-name">${esc(c.name)}${state}</div>${where}${c.problem ? `<div class="note warnc">${esc(c.problem)}</div>` : ''}</div>
    <div class="ag-a">${action}</div></div>`;
}
/* --- Connections: the programs that asked to use LocalSites, and what each may do --- */
async function loadValetSwitch() {
  S.valetSwitch = { to: '' }; // when asking fails: the plain setting, and no second try on every refresh
  S.valetSwitch = await bridge.call('domains.valet');
}
async function switchValet(to) {
  await act(loadValetSwitch, 'Domains'); // projects may have been switched on or off since
  const v = S.valetSwitch;
  if (v?.to !== to) return renderView();
  if (v.blocked) return dialog(`<h3>Another program is in the way</h3>
    <p class="note">${esc(v.blocked)}. LocalSites needs ports 80 and 443 for itself. Nothing was changed.</p>
    ${v.fix ? `<p class="note" style="margin:12px 0 6px">If you don’t use it, stop it in Terminal, then switch again. It stays off after a restart.</p>${UI.code(v.fix)}` : '<p class="note">Quit it, then switch again.</p>'}
    <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn primary" data-dlg="ok">Done</button></div>`);
  const tld = esc(S.settings.tld), them = v.served === 1 ? 'it' : 'each one';
  const items = to === 'localsites' ? [
    'macOS asks for your password. Some Macs ask a second time, to trust the certificate.',
    v.running.length ? `${plural(v.running.length, 'running project')} ${v.running.length === 1 ? 'keeps its address' : 'keep their addresses'}, and may not open for up to a minute.` : '',
    v.served ? `${plural(v.served, 'project')} that Valet serves ${v.served === 1 ? 'stays' : 'stay'} off until you switch ${them} on.${v.valet_down ? ' They don’t open now either, because Valet’s PHP isn’t running.' : ''}` : '',
    v.valet_only.length ? `These addresses belong to no project here and stop opening: ${v.valet_only.map(esc).join(', ')}.` : '',
    'If a running project doesn’t open afterwards, Valet takes over again by itself.',
    'Valet’s own files don’t change, and you can go back here.',
  ] : [
    'macOS asks for your password.',
    v.running.length ? `${plural(v.running.length, 'running project')} ${v.running.length === 1 ? 'keeps its address' : 'keep their addresses'}, and may not open for up to a minute.` : '',
    'If Valet’s web server doesn’t start, LocalSites keeps serving them.',
  ];
  const ok = await dialog(`<h3>${to === 'valet' ? 'Go back to Laravel Valet?' : 'Use LocalSites instead of Valet?'}</h3>
    <p class="note">${to === 'valet' ? `Valet’s web server and certificate serve your .${tld} addresses again.` : `LocalSites serves your .${tld} addresses itself. Its certificate only works for .${tld} and localhost, and only your account can read its key.`}</p>
    <ul class="upd-notes">${items.filter(Boolean).map(i => `<li>${i}</li>`).join('')}</ul>
    <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn ghost" data-dlg="cancel">Cancel</button><button class="btn primary" data-dlg="yes">${to === 'valet' ? 'Go back to Valet' : 'Use LocalSites'}</button></div>`);
  if (ok !== 'yes') return;
  S.valetSwitching = true; renderView();
  const r = await act(() => bridge.call('domains.switch', { to }), 'Domains');
  S.valetSwitching = false;
  if (r) toast(to === 'valet' ? 'Laravel Valet serves your addresses again' : 'LocalSites serves your addresses now');
  await act(async () => { await loadSettings(); await loadValetSwitch(); }, 'Domains');
  renderView();
}
async function loadConns() {
  try { S.conns = await bridge.call('connectors.list') || []; } catch (_) { S.conns = []; }
  try { S.connsChanged = (await bridge.call('connectors.changed'))?.at || ''; } catch (_) { S.connsChanged = ''; }
}
const cnWhat = (c) => !c.allowed ? 'Denied' : `<select class="input sm" data-cnlook="${esc(c.id)}" aria-label="What ${esc(c.name)} may do" title="Risky changes still ask you each time">${[['', 'Can make changes'], ['1', 'Can only look']].map(([v, l]) => `<option value="${v}" ${!!v === !!c.look ? 'selected' : ''}>${l}</option>`).join('')}</select>`;
function connectionsPage() {
  if (!S.conns) { act(async () => { await loadConns(); if (cur().view === 'settings') renderView(); }); return '<h2>Connections</h2><span class="skeleton" style="width:40%"></span>'; }
  const used = (c) => c.last_used && new Date(c.last_used).getFullYear() > 2000 ? ago(c.last_used) : 'not used yet';
  const changed = S.connsChanged && new Date(S.connsChanged).getFullYear() > 2000;
  const row = (c) => `<div class="cn-row" data-cn="${esc(c.id)}"><span class="cn-name ellipsis" title="${esc(c.path || c.name)}">${esc(c.name)}<span class="note"> ${c.verified ? 'verified' : 'not verified'}</span></span>
    <span class="cn-what ellipsis">${cnWhat(c)}</span><span class="cn-used note ellipsis">${esc(used(c))}</span>
    <span class="cn-acts">${c.allowed ? `<label class="cn-pw note" title="Let it read passwords without asking each time">Passwords<span class="switch"><input type="checkbox" data-cnsecrets="${esc(c.id)}" ${c.secrets ? 'checked' : ''} aria-label="Passwords for ${esc(c.name)}"><span></span></span></label>` : ''}
      ${UI.btn(c.allowed ? 'Deny' : 'Allow', { kind: 'ghost', attrs: `data-cnallow="${esc(c.id)}|${c.allowed ? 0 : 1}"` })}${UI.btn('Forget', { kind: 'ghost', attrs: `data-cnforget="${esc(c.id)}" title="Forget it: it asks again next time"` })}</span></div>`;
  return `<h2>Connections</h2><p class="lead">Programs that asked to use LocalSites. Anything not listed asks you the first time it connects.</p>
    ${changed ? `<p class="note" data-cnchanged>LocalSites emptied this list ${esc(ago(S.connsChanged))}: it was changed outside LocalSites, or came from an older version. Each program asks again.</p>` : ''}
    ${S.conns.length ? `<div class="cn-list">${S.conns.map(row).join('')}</div>
      <div class="form-row" style="margin-top:16px">${UI.btn('Reset connections', { attrs: 'data-cnreset="1"' })}<span class="note">Every program asks again.</span></div>`
      : changed ? '' : '<p class="note">No program has asked to use LocalSites yet.</p>'}`;
}
function agentsPage() {
  const list = S.agents || [], q = agentQ.trim().toLowerCase();
  const shown = list.filter(c => !q || c.name.toLowerCase().includes(q) || (c.config || '').toLowerCase().includes(q));
  const found = shown.filter(c => c.found).sort((a, b) => (b.connected - a.connected) || a.name.localeCompare(b.name)), missing = shown.filter(c => !c.found);
  const on = list.filter(c => c.connected).length;
  return `<h2>AI agents (MCP)</h2><p class="lead">Let Claude, Cursor and other agents list projects, switch PHP versions, read logs and run health checks.
      Risky actions (stopping services, sharing a project, saving data edits) wait for you to click Approve here. Tools that reveal passwords stay off unless you add <code>--allow-secrets</code>.</p>
    ${S.agents ? `<div class="ag-top"><label class="qbox">${icon.search}<input class="input sm" id="agentQ" placeholder="Find an agent app" value="${esc(agentQ)}" spellcheck="false" autocomplete="off" aria-label="Find an agent app"></label>
        <span class="spacer"></span><span class="note">${on ? `${on} connected` : 'None connected yet'} · ${plural(list.filter(c => c.found).length, 'app')} found on this ${OS_NAME}</span></div>
      <div class="ag-list">${found.map(agentRow).join('') || (q ? '' : `<div class="ag-none">${icon.agent}<span>No agent apps found on this ${OS_NAME}. Any MCP client works with the settings below.</span></div>`)}${missing.length ? `<div class="ag-sep">Not installed</div>${missing.map(agentRow).join('')}` : ''}
        ${!shown.length ? `<div class="ag-none">${icon.search2}<span>No agent app matches “${esc(agentQ)}”. Any MCP client works with the settings below.</span></div>` : ''}</div>`
      : '<span class="skeleton" style="width:40%"></span>'}
    ${(S.grants || []).length ? `<h3 style="margin-top:24px">Allowed for a while</h3><div class="passes">${S.grants.map(passCard).join('')}</div>` : ''}
    ${snippet('Any other MCP client (JSON)', JSON.stringify({ mcpServers: { localsites: { command: S.exe, args: ['mcp'] } } }, null, 2))}`;
}

/* --- Pipelines: one stage per step, each with its state and time (setup, update install, Doctor) --- */
// stage: { title, sub, state: done | run | fail | wait, since (ms, while running), took (text), extra (html) }
function pipelineHTML(stages) {
  const ic = { done: icon.check, fail: icon.x, run: '<span class="spinner" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i></span>', wait: '<span class="pl-wait"></span>' };
  return `<ol class="pipeline">${stages.map(x => `<li class="pl ${x.state}"><span class="pl-ic">${ic[x.state]}</span><span class="pl-t"><span class="pl-title">${x.titleHTML || esc(x.title)}</span>${x.sub ? `<span class="note">${esc(x.sub)}</span>` : ''}${x.extra || ''}</span>
    <span class="pl-time">${x.state === 'run' && x.since ? `<span data-elapsed="${x.since}">${fmtClock(Date.now() - x.since)}</span>` : esc(x.took || (x.state === 'fail' ? 'failed' : ''))}</span></li>`).join('')}</ol>`;
}
// Update install: download, check its signature, swap the app and restart
function updPipeline(u) {
  const T = S.updT ||= {};
  if (u.phase === 'downloading') T.dl ||= Date.now();
  if (u.phase === 'ready' && T.dl && !T.dlEnd) T.dlEnd = Date.now();
  if (u.phase === 'installing') T.inst ||= Date.now();
  const pct = u.size ? Math.min(100, Math.round(100 * (u.done || 0) / u.size)) : 0;
  const got = ['ready', 'installing'].includes(u.phase);
  return pipelineHTML([
    { title: 'Download', sub: got ? mb(u.size || 0) : `${mb(u.done || 0)} of ${mb(u.size || 0)} · ${pct}%`, state: got ? 'done' : 'run', since: T.dl, took: T.dl && T.dlEnd ? fmtClock(T.dlEnd - T.dl) : '' },
    { title: 'Check the signature', sub: got ? 'Signed with the LocalSites release key' : 'Before anything is installed', state: got ? 'done' : 'wait' },
    { title: 'Restart with the new version', sub: u.phase === 'installing' ? 'LocalSites quits, swaps the app and opens again' : 'Settings are backed up first; projects pause for a few seconds', state: u.phase === 'installing' ? 'run' : 'wait', since: T.inst },
  ]);
}
// Doctor: one stage per area, with how many checks passed
const areaId = (a) => 'area-' + String(a).toLowerCase().replace(/[^a-z0-9]+/g, '-');
function doctorPipeline() {
  const D = S.doctor || [], areas = uniq(D.map(c => c.area));
  if (S.doctorBusy) return pipelineHTML((areas.length ? areas : ['Runtimes', 'Services', 'Domains', 'Certificates', 'Projects']).map((a, i) => ({ title: a, sub: i ? 'Waiting' : 'Checking…', state: i ? 'wait' : 'run', since: i ? 0 : S.doctorAt })));
  return pipelineHTML(areas.map(a => {
    const list = D.filter(c => c.area === a), bad = list.filter(c => c.status === 'fail').length, warn = list.filter(c => c.status === 'warn').length;
    return { titleHTML: `<a class="link" data-goarea="${areaId(a)}">${esc(a)}</a>`, sub: bad ? `${bad} of ${list.length} failed` : warn ? `${list.length - warn} passed, ${plural(warn, 'warning')}` : `${plural(list.length, 'check')} passed`,
      state: bad ? 'fail' : 'done', took: bad ? 'failed' : '' };
  }));
}

function terminalRow() {
  if (!S.terminal) { S.terminal = { installed: [] }; act(async () => { S.terminal = await bridge.call('terminal.status'); renderView(); }); return settingRow('Terminal', '', '<span class="skeleton" style="width:120px"></span>'); }
  const t = S.terminal, done = t.installed?.length >= 3, line = t.path_line;
  const sub = done && t.on_path ? 'Ready: <code>php</code> and <code>composer</code> follow each project’s PHP version, and <code>localsites</code> works in any terminal.'
    : done ? 'Set up. One more step: add this line to <code>~/.zshrc</code>, then open a new terminal.'
    : 'Make <code>php</code>, <code>composer</code> and <code>localsites</code> work in the terminal, using each project’s PHP version.';
  const btn = UI.btn(done ? 'Set up again' : 'Set up php, composer and localsites in the terminal', { ic: 'cli', attrs: 'data-cmd="termsetup"' });
  const copy = done && !t.on_path ? `<pre class="mini" style="margin:8px 0">${esc(line)}</pre><div class="form-row">${UI.btn('Copy', { ic: 'copy', attrs: `data-copy="${esc(line)}"` })}</div>` : '';
  return settingRow('Terminal', sub, btn) + (copy ? `<div class="setting" style="display:block">${copy}</div>` : '');
}

function viewSettings() {
  if (S.settingsErr) return `<div class="empty"><h3>Settings could not be loaded</h3><p>${esc(S.settingsErr)}</p><button class="btn" data-cmd="setreload">${icon.refresh}Try again</button></div>`;
  if (!S.settings) { loadSettingsSafe(); return '<div class="pad"><span class="skeleton" style="width:40%"></span></div>'; }
  const st = S.settings, sec = S.setSec;
  const nav = SETTING_SECTIONS.map(([id, label, ic]) => `<a data-setsec="${id}" class="${sec === id ? 'on' : ''}">${icon[ic]}${esc(label)}${id === 'updates' && updPending() ? '<span class="unread" aria-label="Update available"></span>' : ''}${id === 'problems' && probNew() ? `<span class="nav-n" aria-label="${probNew()} new">${probNew()}</span>` : ''}</a>`).join('');
  let page = '';
  if (sec === 'general') {
    page = `<h2>General</h2><p class="lead">Where your projects live and how LocalSites starts.</p>
      ${settingRow('Start at login', st.start_at_login_supported ? 'Start Apache, PHP and MySQL when you log in, so projects are always ready.' : 'Available on macOS for now.',
        `<label class="switch"><input type="checkbox" data-setting="start_at_login" ${setVal('start_at_login') ? 'checked' : ''} ${st.start_at_login_supported ? '' : 'disabled'}><span></span></label>`, 'start_at_login')}
      ${settingRow('Fetch git remotes', 'Every 10 minutes LocalSites runs git fetch for projects that have a remote, so Pull and Push know where you stand. It never pulls or changes your files.',
        `<label class="switch"><input type="checkbox" data-setting="git_auto_fetch" ${setVal('git_auto_fetch') ? 'checked' : ''}><span></span></label>`, 'git_auto_fetch')}
      ${['editor', 'terminal'].map(k => { const list = appsOf(k), saved = (S.appDefaults || {})[k] || '', ok = saved === 'ask' || list.some(a => a.id === saved);
        return settingRow(k === 'editor' ? 'Code editor' : 'Terminal', list.length ? `Used by the Open buttons, <code>localsites open</code> and AI agents. ${list.length} found on this ${OS_NAME}.` : `None found on this ${OS_NAME}. Install one and it shows up here.`,
          list.length ? `<select class="input" data-prefapp="${k}">${!ok ? `<option value="" selected disabled>${saved ? 'Not installed anymore: choose' : 'Not chosen yet'}</option>` : ''}${list.map(a => `<option value="${a.id}" ${saved === a.id ? 'selected' : ''}>${esc(a.name)}</option>`).join('')}<option value="ask" ${saved === 'ask' ? 'selected' : ''}>Ask every time</option></select>` : ''); }).join('')}
      ${settingRow('Appearance', 'Saved on this computer only.', `<div class="seg" role="group" aria-label="Appearance">${[['system', 'System', 'monitor'], ['dark', 'Dark', 'moon'], ['light', 'Light', 'sun']]
        .map(([v, l, ic]) => `<button data-theme-set="${v}" class="${S.theme === v ? 'on' : ''}">${icon[ic]}${l}</button>`).join('')}</div>`)}
      ${themeStudio()}
      ${saveBar()}`;
  } else if (sec === 'folders') {
    const roots = setVal('roots') || [];
    page = `<h2>Projects folders</h2><p class="lead">Add every folder that holds projects, in any language and from any git account. LocalSites finds PHP, Laravel, WordPress, Next.js and Node projects; set a custom command for anything else in the project’s panel.</p>
      ${roots.map((r, i) => `<div class="root-row">
        <span class="root-idx" title="${i === 0 ? 'Main folder' : ''}">${i === 0 ? icon.star : icon.folder}</span>
        <input class="input" data-root="${i}" data-rootf="label" value="${esc(r.label || '')}" placeholder="Label" style="width:130px" aria-label="Label">
        <input class="input mono ${S.setErrors['roots.' + i] ? 'invalid' : ''}" data-root="${i}" data-rootf="path" value="${esc(r.path || '')}" placeholder="/Users/you/Projects" style="flex:1" aria-label="Path" spellcheck="false">
        ${inApp ? `<button class="btn sm" data-rootpick="${i}">Choose…</button>` : ''}
        <select class="input sm" data-root="${i}" data-rootf="layout" aria-label="Layout">${[['auto', 'Detect groups'], ['flat', 'Every folder is a project'], ['groups', 'Folders are groups']].map(([v, l]) => `<option value="${v}" ${(r.layout || (i === 0 ? 'flat' : 'auto')) === v ? 'selected' : ''}>${l}</option>`).join('')}</select>
        <button class="icon-btn" data-rootdel="${i}" title="Remove folder" ${roots.length === 1 ? 'disabled' : ''}>${icon.trash}</button>
        ${S.setErrors['roots.' + i] ? `<div class="field-error" role="alert">${esc(S.setErrors['roots.' + i])}</div>` : ''}</div>`).join('')}
      <div class="form-row" style="margin-top:12px"><button class="btn" data-cmd="rootadd">${icon.folderPlus}Add folder</button></div>
      ${(st.hidden_projects || []).length ? `<h3 style="margin-top:24px">Hidden projects</h3><p class="note">LocalSites doesn’t list or serve these. Their folders are untouched.</p>
        ${st.hidden_projects.map(f => `<div class="root-row"><span class="root-idx">${icon.eyeOff}</span><span class="mono" style="flex:1">${esc(f)}</span><button class="btn sm" data-unhide="${esc(f)}">Show again</button></div>`).join('')}` : ''}
      <p class="note" style="margin-top:16px"><b>Layouts.</b> “Detect groups” treats subfolders that only contain projects as groups (for example one folder per git account). The first folder is your main folder. Folders already served by Laravel Valet are shown as “Served by Valet”.</p>
      ${saveBar()}`;
  } else if (sec === 'domains') {
    const fd = setVal('front_door'), vs = S.valetSwitch;
    if (!vs) act(async () => { await loadValetSwitch(); if (cur().view === 'settings') renderView(); }, 'Domains');
    page = `<h2>Domains & ports</h2><p class="lead">Projects open at <code>https://name.${esc(st.tld)}</code>. Everything listens on 127.0.0.1 only.</p>
      ${vs?.to ? settingRow(vs.to === 'valet' ? 'Served by LocalSites' : 'Served by Laravel Valet',
        S.valetSwitching ? 'Waiting for your password, then up to a minute for the change. Projects may not open meanwhile.' : vs.to === 'valet' ? 'With its own certificate. Valet’s web server is off. If you stay, you can stop trusting Valet’s certificate too: delete “Laravel Valet CA Self Signed CN” in Keychain Access, under System.' : 'With Valet’s web server and certificate.',
        `<button class="btn" data-valetswitch="${esc(vs.to)}" ${S.valetSwitching ? 'disabled' : ''}>${S.valetSwitching ? 'Switching…' : vs.to === 'valet' ? 'Go back to Valet…' : 'Use LocalSites instead…'}</button>`)
      : settingRow('Serve addresses with', st.valet_found ? 'Automatic uses Laravel Valet when it is installed, so your Valet projects keep working.' : 'Built-in uses LocalSites’ own HTTPS proxy and DNS.',
        `<select class="input" data-setting="front_door">${[['auto', 'Automatic'], ['valet', 'Laravel Valet'], ['builtin', 'Built-in']].map(([v, l]) => `<option value="${v}" ${fd === v ? 'selected' : ''}>${l}</option>`).join('')}</select>`, 'front_door')}
      ${settingRow('Apache port', 'Internal; the front door forwards to it.', textInput('apache_port', setVal('apache_port'), 'inputmode="numeric"'), 'apache_port')}
      ${settingRow('Nginx port', 'Internal, for projects that use Nginx.', textInput('nginx_port', setVal('nginx_port') || 8746, 'inputmode="numeric"'), 'nginx_port')}
      ${st.front_door_used === 'builtin' || fd === 'builtin' ? settingRow('HTTPS port', 'Built-in front door.', textInput('https_port', setVal('https_port'), 'inputmode="numeric"'), 'https_port') +
        settingRow('HTTP port', 'Redirects to HTTPS.', textInput('http_port', setVal('http_port'), 'inputmode="numeric"'), 'http_port') +
        settingRow('DNS port', 'Answers for *.test only.', textInput('dns_port', setVal('dns_port'), 'inputmode="numeric"'), 'dns_port') : ''}
      ${vs?.to ? '' : `<p class="note">In use now: ${esc(st.front_door_used === 'valet' ? 'Laravel Valet' : 'Built-in')}.</p>`}${saveBar()}`;
  } else if (sec === 'php') {
    const vers = S.status?.php || [];
    page = `<h2>PHP</h2><p class="lead">Defaults for every project. Leave a field empty to use LocalSites’ default${mampFound() ? ', which matches MAMP PRO' : ''}.</p>
      ${settingRow('PHP for new projects', 'Existing projects keep their own version.',
        `<select class="input" data-setting="default_php"><option value="">Newest installed</option>${vers.map(p => `<option value="${p.version}" ${setVal('default_php') === p.version ? 'selected' : ''}>PHP ${p.version} (${p.full})</option>`).join('')}</select>`, 'default_php')}
      ${(st.php_ini_keys || []).map(k => settingRow(k, `Default: <code>${esc(st.php_defaults[k] ?? 'PHP default')}</code>`,
        `<input class="input ${S.setErrors['php_ini.' + k] ? 'invalid' : ''}" data-setting="php_ini.${k}" value="${esc(iniVal(k))}" placeholder="${esc(st.php_defaults[k] ?? '')}" spellcheck="false">`, 'php_ini.' + k)).join('')}
      ${saveBar()}
      <h2 style="margin-top:32px">Extensions</h2><p class="lead">What each installed PHP version has. Install more with <code>pecl</code> or Homebrew.</p>
      ${S.phpInfo ? S.phpInfo.map(i => `<div class="setting" style="grid-template-columns:120px 1fr"><div class="label">PHP ${esc(i.version)}</div><div class="ext-list">${i.extensions.map(x => `<span class="c-tag">${esc(x)}</span>`).join('')}
        ${i.xdebug_loaded || i.xdebug_file ? '<span class="c-tag ok">Xdebug available</span>' : ''}</div></div>`).join('') : (loadPHPInfo(), '<span class="skeleton" style="width:40%"></span>')}`;
  } else if (sec === 'mysql') {
    page = `<h2>MySQL</h2><p class="lead">LocalSites runs MySQL 8.4 LTS. Each project database has its own login; passwords live in the system keychain.</p>
      ${settingRow('Port', 'TCP on 127.0.0.1. Projects using “localhost” connect through the socket below.', textInput('mysql_port', setVal('mysql_port'), 'inputmode="numeric"'), 'mysql_port')}
      ${settingRow('Keep running', 'Off: LocalSites MySQL sleeps after 20 minutes nobody uses it and starts again by itself when a project, Databases or the data browser needs it. Saves about 170 MB of memory.',
        `<label class="switch"><input type="checkbox" data-setting="mysql_always_on" ${setVal('mysql_always_on') ? 'checked' : ''}><span></span></label>`, 'mysql_always_on')}
      ${settingRow('Socket', '', `<code style="word-break:break-all">${esc(st.mysql_socket)}</code>`)}
      ${settingRow('Backups', '', `<code style="word-break:break-all">${esc(st.backups_dir)}</code>`)}
      ${settingRow('Root password', 'Kept in the system keychain. LocalSites, the data browser and Adminer keep working after a change. Projects use their own logins, not root.', UI.btn('Change…', { attrs: 'data-cmd="rootpw"' }))}
      ${saveBar()}`;
  } else if (sec === 'connections') {
    page = connectionsPage();
  } else if (sec === 'agents') {
    if (!S.agents) { loadAgents(); }
    const list = S.agents || [];
    page = agentsPage();
  } else if (sec === 'storage') {
    if (!S.storage) { act(async () => { S.storage = await bridge.call('storage.list'); renderView(); }); }
    const list = S.storage || [], total = list.reduce((a, x) => a + x.bytes, 0);
    const size = (b) => b >= 1 << 30 ? (b / (1 << 30)).toFixed(1) + ' GB' : b >= 1 << 20 ? (b / (1 << 20)).toFixed(1) + ' MB' : Math.max(1, Math.round(b / 1024)) + ' KB';
    page = `<h2>Storage</h2><p class="lead">What LocalSites keeps on this Mac${S.storage ? `: ${size(total)} in total` : ''}. Clean-ups only remove files LocalSites made, and ask first.</p>
      ${S.storage ? list.map(x => settingRow(`${x.name} · ${size(x.bytes)}`, esc(x.detail), x.clean ? UI.btn(x.can_clean ? 'Clean up' : 'Nothing to clean', { attrs: `data-storageclean="${esc(x.id)}" ${x.can_clean ? '' : 'disabled'}`, title: x.clean }) : '<span class="note">Nothing to clean</span>')).join('') : '<span class="skeleton" style="width:40%"></span>'}`;
  } else if (sec === 'notifications') {
    if (!S.notices) { loadNotices().then(renderView); return '<div class="pad"><span class="skeleton" style="width:40%"></span></div>'; }
    const off = new Set(S.notices.off || []), q = quietUntil();
    page = `<h2>Notifications</h2><p class="lead">Everything LocalSites tells you is kept under the bell in the status bar for 30 days. Choose what also pops up on the screen.</p>
      ${Object.entries(NOTICE_KINDS).map(([k, [label]]) => settingRow(label, k === 'agent' ? 'Always on: an agent waits for your answer.' : '',
        `<label class="switch"><input type="checkbox" data-noticeoff="${k}" ${off.has(k) ? '' : 'checked'} ${k === 'agent' ? 'disabled' : ''}><span></span></label>`)).join('')}
      ${settingRow('Do Not Disturb', q ? `On ${esc(quietLabel(q))}. Notifications still go under the bell.` : 'Nothing pops up for a while, except agent requests. Everything still goes under the bell.',
        q ? '<button class="btn" data-quiet="0">Turn off</button>' : '<div class="form-row"><button class="btn" data-quiet="60">1 hour</button><button class="btn" data-quiet="tomorrow">Until tomorrow</button></div>')}`;
  } else if (sec === 'problems') {
    page = problemsPage();
  } else if (sec === 'updates') {
    page = updatesPage();
  } else if (sec === 'advanced') {
    page = `<h2>Advanced</h2><p class="lead">Files LocalSites keeps, and tools for troubleshooting.</p>
      ${settingRow('Data folder', '', `<code style="word-break:break-all">${esc(st.data_dir)}</code>`)}
      ${settingRow('Logs', '', `<code style="word-break:break-all">${esc(st.logs_dir)}</code>`)}
      ${settingRow('Doctor', 'Checks runtimes, services, domains, certificates and every running project.', `<button class="btn" data-view="doctor">${icon.doctor}Run Doctor</button>`)}
      ${settingRow('Debug bundle', 'Logs, configs and a health report, with passwords removed.', `<button class="btn" data-cmd="bundle">${icon.bug}Create</button>`)}
      ${terminalRow()}`;
  }
  return `<div class="settings"><nav aria-label="Settings sections">${nav}</nav><div class="page">${page}</div></div>`;
}

/* ------------------------------------------------------------------ events */
// Clicks inside the project pane. Returns true when it handled the click.
async function paneClick(t, d) {
  const sel = cur().sel, s = sel && site(sel);
  if (d.backorigin !== undefined) { restoreOrigin(); return true; }
  if (d.push) { pgPush(d.push, d.parg || '', t.closest?.('[data-push]')); return true; }
  if (d.pback !== undefined) { pgPop(); return true; }
  if (d.ring) { const x = site(d.ring); if (x) updateSite(x.folder, { enabled: !x.enabled }); return true; }
  if (d.edit && s) { PG.edit = s.folder + '|' + d.edit; PG.focusField = d.edit; renderDetail(); return true; }
  if (d.gmenu) { gitMenu(t, d.gmenu); return true; }
  if (d.gm) { gitMenuRun(t); return true; }
  if (d.gsmart) { gitSmartRun(d.gfolder, d.gsmart); return true; }
  if (d.gcommit && sel) { gitCommit(sel, d.gcommit === 'push'); return true; }
  if (d.gdiscard && sel) { gitDiscard(sel, d.gdiscard); return true; }
  if (d.pmore) { showMoreMenu(t, d.pmore); return true; }
  if (d.wtfield && s) {
    const f = d.wtfield;
    if (d.wtact === 'reset') {
      const r = await act(() => bridge.call('worktree.reset', { folder: s.folder, field: f }), 'Follow the project');
      if (r) { logToast(r); S.wtc = {}; await refresh(); }
      return true;
    }
    const now = { domain: s.domain, php: s.php, docroot: s.docroot, db_server: s.db_server, kind: s.kind || '', command: s.command || '', port: s.port || 0, env_vars: s.env_vars || {}, php_ini: s.php_ini || {}, xdebug: !!s.xdebug, web_server: s.web_server || 'apache' };
    await updateSite(s.folder, { [f]: now[f] });
    if (!['env_vars', 'php_ini', 'xdebug'].includes(f)) { PG.edit = s.folder + '|' + f; PG.focusField = f; renderDetail(); }
    return true;
  }
  return false;
}
function showMoreMenu(anchor, folder) {
  const s = site(folder); if (!s) return;
  const valet = s.served_by === 'valet', f = esc(folder);
  menuAt(anchor, `${valet ? '' : `<button data-pm data-projrename="${f}">${icon.edit}Rename…</button><button data-pm data-projhide="${f}">${icon.eyeOff}Hide</button><button data-pm data-projtrash="${f}">${icon.trash}Move to Trash…</button><hr>`}
    ${s.runtime !== 'none' && !valet ? `<button data-pm data-check="${f}" ${s.enabled ? '' : 'disabled'}>${icon.doctor}Health check</button>` : ''}
    ${s.env?.file ? `<button data-pm data-openwith="editor" data-folder="${f}" data-file=".env">${icon.key}Open .env</button>` : ''}
    <button data-pm data-copy="${esc(s.path)}">${icon.copy}Copy path</button>
    <button data-pm data-app="${FILES_APP.id}" data-folder="${f}">${icon.folder}Reveal in ${esc(FILES_APP.name)}</button>`, 'fmenu');
}
// Places list: arrow keys move between rows (before the project list sees them)
document.addEventListener('keydown', (e) => {
  const p = e.target.closest?.('.place'); if (!p || e.metaKey || e.ctrlKey || e.altKey) return;
  const all = [...document.querySelectorAll('#detail .place')], i = all.indexOf(p);
  const n = e.key === 'ArrowDown' ? i + 1 : e.key === 'ArrowUp' ? i - 1 : e.key === 'Home' ? 0 : e.key === 'End' ? all.length - 1 : -1;
  if (n >= 0) { e.preventDefault(); e.stopPropagation(); all[Math.max(0, Math.min(all.length - 1, n))].focus(); }
}, true);
// Leaving a field without choosing closes it
document.addEventListener('focusout', (e) => {
  if (!PG.edit || !e.target.dataset?.field) return;
  setTimeout(() => { if (PG.edit && !document.activeElement?.dataset?.field) { PG.edit = null; renderDetail(); } }, 0);
});
document.addEventListener('input', (e) => { if (e.target.id === 'gitMsg' && cur().sel) (S.git[cur().sel] ||= {}).msg = e.target.value; });
document.addEventListener('change', (e) => {
  const p = e.target.dataset?.gsel; if (p === undefined || !cur().sel) return;
  const g = S.git[cur().sel] ||= {}; g.unsel ||= new Set();
  if (e.target.checked) g.unsel.delete(p); else g.unsel.add(p);
  renderDetail();
});
// The mouse's back button goes back inside the pane first, like Esc
document.addEventListener('mouseup', (e) => { if (e.button === 3 && backNav()) e.preventDefault(); });

const CLICKABLE = ['valetswitch', 'keypick', 'keyprotect', 'keyback', 'keynew', 'reqopen', 'vaultunlock', 'openuse', 'dbmamp', 'rbadd', 'rbaddg', 'rbcomb', 'rbmenu', 'rbm', 'rbopt', 'rbundo', 'rbtab', 'rbcopy', 'rbtosql', 'rbtoggle', 'rlopen', 'rlfilter', 'rlreceipt', 'lslevel', 'lsclear', 'lspause', 'lsjump', 'lsgroup', 'goarea', 'dbbackups', 'dbputback', 'notice', 'revoke', 'ntab', 'undo', 'splitopen', 'splitmenu', 'tshue', 'tsview', 'tsrad', 'themepal', 'themereset', 'themecopy', 'launchhide', 'retry', 'suggest', 'nrdrop', 'noticeall', 'quiet', 'noticeoff', 'addroot', 'openwith', 'mkdefault', 'projrename', 'projhide', 'projtrash', 'unhide', 'twist', 'scope', 'dbopen', 'dataconn', 'fopen', 'fclear', 'fprop', 'fback', 'dprop', 'dpane', 'gitop', 'gitreload', 'gitall', 'gbranch', 'gswitch', 'openweb',
  'projgit', 'storageclean', 'agenton', 'agentoff', 'agentoffmanual', 'approve', 'openmore', 'dbopenin', 'adminer', 'sharestart', 'sharestop', 'shareinstall', 'mysqlconnect', 'hidecards', 'addoninstall', 'addonflush', 'addonconnect', 'addonopts', 'addonlog', 'cell', 'rowdel', 'insdel', 'export', 'sqlh', 'sqlhclear', 'ac', 'agentex', 'phpswitch', 'takeover', 'envedit', 'iniedit',
  'rootdel', 'rootpick', 'npreopen', 'npshowbg', 'npretrybg', 'setupfix', 'ptabgo', 'ptab', 'openurl', 'install', 'dtable', 'dtab', 'sortcol', 'setsec', 'theme-set', 'connectdb', 'restoreenv', 'tab', 'closetab', 'view', 'proj',
  'projlog', 'projcheck', 'sect', 'fav', 'toggle', 'app', 'row', 'cmd', 'dbbackup', 'dbcopy', 'impdb', 'copy', 'check', 'agentrun', 'menu', 'updchan', 'repmode', 'probreview', 'probdismiss', 'cnallow', 'cnsecrets', 'cnforget', 'cnreset', 'cnsettings', 'probgone', 'probrestore', 'dbmore', 'dbact', 'dbrenew', 'pgopen', 'wtx', 'wtnew', 'wtgo', 'wtoverride', 'wtreset', 'wtprune', 'wtremove', 'svc', 'push', 'pback', 'ring', 'edit', 'gmenu', 'gm', 'gsmart', 'gcommit', 'gdiscard', 'pmore', 'wtfield', 'backorigin', 'npviewlog', 'instlog'];
// Slide-over sidebar: a press outside it only closes it. The press, and the click that follows, never reach
// whatever is underneath (a row, a tab, a button).
let swallowClick = false;
document.addEventListener('pointerdown', (e) => {
  if (!S.sidePeek || e.target.closest('#side, #tbSidebar')) return;
  e.preventDefault(); e.stopPropagation();
  S.sidePeek = false; $('#body').classList.remove('peek');
  swallowClick = true; setTimeout(() => { swallowClick = false; }, 600);
}, true);
// Popups close as soon as the pointer goes down outside them. A click alone isn't enough: on the window's
// drag areas (sidebar, header, status bar) a press moves the window and no click ever arrives.
function closePopups() {
  $('#menu')?.classList.remove('open');
  const ac = $('#acBox'); if (ac && !ac.hidden) { ac.hidden = true; if (S.data) S.data.ac = null; }
}
document.addEventListener('pointerdown', (e) => {
  const m = $('#menu');
  if (m?.classList.contains('open') && !e.target.closest('#menu')) {
    m.classList.remove('open');
    const a = e.target.closest(CLICK_SEL);
    if (a && anchorKey(a) === menuKey) { reopenBlock = menuKey; setTimeout(() => { reopenBlock = ''; }, 600); }
  }
  const ac = $('#acBox');
  if (ac && !ac.hidden && !e.target.closest('#acBox, #dSQL')) { ac.hidden = true; if (S.data) S.data.ac = null; }
}, true);
window.addEventListener('blur', closePopups); // clicked another app or outside the window
window.addEventListener('resize', () => $('#menu')?.classList.remove('open')); // its position would be wrong
for (const type of ['mousedown', 'mouseup', 'click', 'dblclick']) {
  document.addEventListener(type, (e) => {
    if (!swallowClick || e.target.closest('#side')) return;
    e.preventDefault(); e.stopImmediatePropagation();
    if (type === 'click') swallowClick = false; // done: the next click is a normal one
  }, true);
}
const CLICK_SEL = CLICKABLE.map(a => `[data-${a}]`).join(',') + ',#wsBtn,#tbSidebar,#tbBack,#tbFwd,#tbNewTab,#tbActivity';
document.addEventListener('click', async (e) => {
  const inMenu = e.target.closest('#menu');
  if (!inMenu) $('#menu').classList.remove('open');
  const t = e.target.closest(CLICK_SEL);
  if (!t) return;
  const d = t.dataset;
  if (d.vaultunlock !== undefined) return unlockVault();
  if (t.id === 'tbSidebar') return toggleSidebar();
  if (t.id === 'tbBack') return goHistory(-1);
  if (t.id === 'tbFwd') return goHistory(1);
  if (t.id === 'tbNewTab') return navigate('overview', null, { newTab: true });
  if (t.id === 'tbActivity') return showActivityMenu(t);
  if (t.id === 'wsBtn') return showWorkspaceMenu(t);
  if (d.pm !== undefined) $('#menu').classList.remove('open');
  if (await paneClick(t, d)) return;
  if (Object.keys(d).some(k => /^rb[a-z]/.test(k) && k !== 'rbnode' && k !== 'rbzone')) return rbClick(t, d);
  if (d.openuse) { store.set('openPrimary', d.openuse); setTimeout(renderDetail); } // Open menu: remember it, then open it below
  // sidebar trees
  if (d.twist !== undefined) { e.stopPropagation(); return toggleNode(d.twist); }
  if (d.scope) { S.pf = { [d.scope]: [d.val] }; S.ptab = 'all'; saveUI(); return navigate('projects'); }
  if (d.dbopen) return openDatabase('localsites', d.dbopen);
  if (d.pgopen) { S.data.conns = await act(() => bridge.call('data.connections')) || S.data.conns; return openDatabase(pgConnID(d.pgopen), 'public'); }
  if (d.dbmore) { e.stopPropagation(); const [kind, name] = d.dbmore.split('|'); return showDbMenu(t, kind, name); }
  if (d.dbrenew) return renewLoginDialog(d.dbrenew);
  if (d.dbact) { $('#menu').classList.remove('open'); const [a, kind, name] = d.dbact.split('|'); return dbAction(a, kind, name); }
  if (d.dataconn) return openDatabase(d.dataconn, '');
  // project filters & display
  if (d.fopen) return showFilterMenu(t, d.fopen);
  if (d.fclear) { delete S.pf[d.fclear]; saveUI(); return render(); }
  if (d.fback) { FM.prop = null; FM.q = ''; return refreshFilterMenu(); }
  if (d.fprop && d.fval !== undefined) {
    const list = S.pf[d.fprop] || [], v = d.fval;
    S.pf[d.fprop] = list.includes(v) ? list.filter(x => x !== v) : [...list, v];
    if (!S.pf[d.fprop].length) delete S.pf[d.fprop];
    saveUI(); renderView(); renderHead(); renderSide(); return refreshFilterMenu();
  }
  if (d.fprop) { FM.prop = d.fprop; FM.q = ''; return refreshFilterMenu(); }
  if (d.dprop) { S.props.has(d.dprop) ? S.props.delete(d.dprop) : S.props.add(d.dprop); saveUI(); renderView(); $('#menu').innerHTML = displayMenuHTML(); return; }
  // project panel & git
  if (d.projgit) return pgOpen(d.projgit, 'git');
  if (d.gitreload) return gitLoad(d.gitreload);
  if (d.gitall) { S.git[d.gitall].allFiles = true; return renderDetail(); }
  if (d.gitop) {
    const f = d.gfolder;
    if (d.gitop === 'fetch') return gitAction(f, 'git.fetch', {}, 'Fetch');
    if (d.gitop === 'pull') return gitPull(f);
    if (d.gitop === 'push') return gitPush(f);
    if (d.gitop === 'stash') return gitAction(f, 'git.stash', {}, 'Stash');
    if (d.gitop === 'pop') return gitAction(f, 'git.stash_pop', {}, 'Restore stash');
    if (d.gitop === 'branch') { const name = await askText('New branch', 'feature/my-change'); if (name) gitAction(f, 'git.branch', { name }, 'New branch'); return; }
  }
  if (d.gbranch) return showBranchMenu(t, d.gfolder, d.gbranch, !!d.remote);
  if (d.gswitch) { $('#menu').classList.remove('open'); return switchBranch(d.gfolder, d.gswitch, !!S.git[d.gfolder]?.br?.find(b => b.name === d.gswitch)?.remote); }
  if (d.openweb) return openWeb(d.openweb);
  if (d.reqopen) { const s = site(cur().sel); return s && openWeb(`https://${s.domain}${d.reqopen}`); }
  if (d.phpswitch) return updateSite(d.phpswitch, { php: d.phpto });
  if (d.takeover) return command('takeover', { folder: d.takeover });
  if (d.envedit) return command('envedit', { folder: d.envedit });
  if (d.keypick) { const k = KEYS[cur().sel]; k.chosen.has(d.keypick) ? k.chosen.delete(d.keypick) : k.chosen.add(d.keypick); return renderDetail(); }
  if (d.keyprotect) return keysChange(d.keyprotect, 'env.protect', { names: [...KEYS[d.keyprotect].chosen], clear_cache: KEYS[d.keyprotect].data.config_cache });
  if (d.keyback) return keysChange(cur().sel, 'env.unprotect', { names: [d.keyback] });
  if (d.keynew) return keyReplace(cur().sel, d.keynew);
  if (d.iniedit) return command('iniedit', { folder: d.iniedit });
  // data browser
  if (d.cell && S.data.mode === 'edit' && !t.classList.contains('editing')) return editCell(t);
  if (d.rowdel !== undefined) { const i = +d.rowdel, del = S.data.ed.del; del.has(i) ? del.delete(i) : del.add(i); return renderView(); }
  if (d.insdel !== undefined) { S.data.ed.ins.splice(+d.insdel, 1); return renderView(); }
  if (d.export) { $('#menu').classList.remove('open'); return exportCSV(d.export, d.ename || 'export'); }
  if (d.sqlh !== undefined) { const h = store.get('sqlHistory', []).filter(x => x.conn === S.data.conn)[+d.sqlh]; $('#menu').classList.remove('open'); if (h) { S.data.sql = h.sql; renderView(); $('#dSQL')?.focus(); } return; }
  if (d.sqlhclear) { store.set('sqlHistory', store.get('sqlHistory', []).filter(x => x.conn !== S.data.conn)); $('#menu').classList.remove('open'); return toast('History cleared'); }
  if (d.ac !== undefined) return acAccept($('#dSQL'), +d.ac);
  if (d.setupfix) {
    const r = await act(() => bridge.call('setup.run', { ids: [d.setupfix] }), 'Setup');
    if (r) { S.setup = r; toast('Working on it in the background; Overview shows the progress'); render(); }
    return;
  }
  if (d.addoninstall) {
    const a = S.status.addons.find(x => x.id === d.addoninstall);
    if (!await confirmBox(`Install ${a.name}?`, `This runs “${a.install_command}” in the background. ${a.name} is open source (${a.license}). It only runs when you switch it on, and only this Mac can reach it.`, 'Install')) return;
    await longOp(`Installing ${a.name}`, async () => { await bridge.call('addons.install', { id: a.id }); await act(loadStatus); render(); return pollAddonInstall(a.id); });
    return;
  }
  if (d.addonflush) {
    const a = S.status.addons.find(x => x.id === d.addonflush);
    if (!await confirmBox(`Empty ${a.name}?`, 'Every cached value, session and queued job stored in it is removed. Your projects rebuild caches as they run.', 'Empty cache')) return;
    return logToast(await act(() => bridge.call('addons.flush', { id: a.id }), 'Flush'));
  }
  if (d.openmore) return showOpenMenu(t, d.openmore);
  if (d.storageclean) {
    const x = S.storage.find(i => i.id === d.storageclean);
    if (!await confirmBox(`${x.name}: clean up?`, x.clean + '. This can\'t be undone.', 'Clean up')) return;
    logToast(await act(() => bridge.call('storage.clean', { id: x.id }), 'Clean up'));
    S.storage = null; return renderView();
  }
  if (d.agenton) {
    const c = S.agents.find(x => x.id === d.agenton);
    const r = await act(() => bridge.call('agents.connect', { id: c.id }), 'Connect');
    if (r) { await dialog(`<h3>${esc(c.name)} is connected</h3><p class="note">${c.config ? `Added to <code>${esc(c.config.replace(/^\/Users\/[^/]+/, '~'))}</code> (a backup was saved next to it):` : 'Ran:'}</p>${UI.code(r.added)}
      <p class="note">Restart ${esc(c.name)} to pick it up, then ask it something like “list my LocalSites projects”.</p><div class="form-row" style="justify-content:flex-end;margin-top:12px"><button class="btn primary" data-dlg="ok">Done</button></div>`); }
    S.agents = null; return loadAgents();
  }
  if (d.agentoffmanual) { // settings kept by hand: show the lines to remove instead of failing
    const c = (S.agents || []).find(x => x.id === d.agentoffmanual); if (!c) return;
    await dialog(`<h3>Disconnect ${esc(c.name)}</h3><p class="note">${esc(c.name)}’s settings are kept by hand, so LocalSites doesn’t edit them. Remove these lines${c.config ? ` from <code>${esc(shortPath(c.config))}</code>` : ''}, then save:</p>
      <pre class="mini ag-manual">${esc(c.manual)}</pre>
      <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn" data-copy="${esc(c.manual)}">${icon.copy}Copy</button><button class="btn primary" data-dlg="ok">Done</button></div>`);
    return;
  }
  if (d.agentoff) { logToast(await act(() => bridge.call('agents.disconnect', { id: d.agentoff }), 'Disconnect')); S.agents = null; return loadAgents(); }
  if (d.approve) { const [id, ok, w] = d.approve.split('|'); t.disabled = true; return decideApproval(id, ok === '1', w === 'w'); }
  if (d.revoke) {
    const r = await act(() => bridge.call('approvals.revoke', { id: d.revoke }), 'End pass');
    if (r) toast('Ended. The next request of that kind asks again.');
    return pollApprovals();
  }
  if (d.dbopenin) {
    const [name, app] = d.dbopenin.split('|');
    const c = await act(() => bridge.call('db.credentials', { name }), 'Login'); if (!c) return;
    await act(() => bridge.copy(c.password));
    if (await act(() => bridge.call('db.open_in', { name, app }), 'Open')) toast(`Opening ${name}. The password is on your clipboard: paste it when asked.`);
    return;
  }
  if (d.shareprov) { SF.prov = d.shareprov; return renderDetail(); }
  if (d.sharestart) {
    const s = site(d.sharestart), prov = d.shareprovUse, mins = +$('#shareMins').value, pw = SF.open ? '' : $('#sharePw').value.trim();
    if (!pw && !SF.open) return toast('Enter a password, or tick “No password”', 'warn');
    const until = new Date(Date.now() + mins * 60000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
    if (!await confirmBox(`Share ${s.name} on the internet?`, `Anyone with the address can open ${s.domain} until ${until}${pw ? ' (they need the password)' : ', without a password'}. Only this project is reachable; your other projects and databases are not. You can stop it at any time.`, 'Share')) return;
    t.disabled = true; t.innerHTML = '<span class="spinner" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i></span>Connecting…';
    const r = await act(() => bridge.call('share.start', { folder: s.folder, provider: prov, password: pw, minutes: mins, no_password: SF.open }), 'Share');
    await act(loadStatus); render();
    if (r) {
      if (pw) SHARE_PW[r.id] = pw;
      await act(() => bridge.copy(r.url)); // the link only: send the password separately
      toast(`${s.name} is live at ${r.url} (link copied${pw ? '; copy the password with its own button' : ''})`); render(); // the form keeps this password, so sharing again doesn't switch to a new one
    }
    return;
  }
  if (d.sharestop) { const r = await stopSharing(d.sharestop); if (!r) return; logToast(r); await act(loadStatus); return render(); }
  if (d.shareinstall) {
    const p = S.status.share_providers.find(x => x.id === d.shareinstall);
    if (!await confirmBox(`Install ${p.name}?`, `This runs “${p.install_command}” in the background. ${p.name} is free and open source (${p.license}); it only runs while you share a site.`, 'Install')) return;
    await longOp(`Installing ${p.name}`, async () => { await bridge.call('share.install', { provider: p.id }); await act(loadStatus); render(); return pollShareInstall(p.id); });
    return;
  }
  if (d.mysqlconnect) return mysqlConnectDialog(d.mysqlconnect);
  if (d.addonconnect) return addonConnectDialog(S.status.addons.find(x => x.id === d.addonconnect));
  if (d.addonopts) return addonOptionsDialog(S.status.addons.find(x => x.id === d.addonopts));
  if (d.addonlog) { S.log = { kind: d.install ? 'addon-install' : 'addon', folder: d.addonlog }; return navigate('logs'); }
  if (d.hidecards) { store.set('hide.' + d.hidecards, true); return renderView(); }
  if (d.agentex) { S.agent.text = d.agentex; S.agent.sel = 0; renderView(); return $('#agentInput')?.focus(); }
  if (d.svc) return showServiceMenu(t, d.svc);
  if (d.menu !== undefined) { $('#menu').classList.remove('open'); return command(d.menu); }
  if (d.closetab !== undefined) { e.stopPropagation(); return closeTab(+d.closetab); }
  if (d.tab !== undefined) { const v0 = cur().view; S.tab = +d.tab; onEnter(cur().view); saveUI(); render(); if (v0 !== cur().view) animateView(); return; }
  if (d.view) return navigate(d.view, null, { own: true });
  if (d.wtx) { e.stopPropagation(); S.wtOpen.has(d.wtx) ? S.wtOpen.delete(d.wtx) : S.wtOpen.add(d.wtx); saveUI(); return renderView(); }
  if (d.wtnew) { $('#menu').classList.remove('open'); return newWorktree(d.wtnew); }
  if (d.wtgo) { $('#menu').classList.remove('open'); return navigate('projects', d.wtgo); }
  if (d.wtoverride) { S.wtEdit.has(d.wtoverride) ? S.wtEdit.delete(d.wtoverride) : S.wtEdit.add(d.wtoverride); return renderDetail(); }
  if (d.wtreset) {
    const r = await act(() => bridge.call('worktree.reset', { folder: d.wtreset }), 'Use project settings');
    if (r) { logToast(r); S.wtEdit.delete(d.wtreset); S.wtc = {}; await refresh(); }
    return;
  }
  if (d.wtprune) { const r = await act(() => bridge.call('worktree.prune', { folder: d.wtprune }), 'Clean up'); if (r) { logToast(r); S.wtc = {}; await refresh(); } return; }
  if (d.wtremove) return removeWorktree(d.wtremove);
  if (d.proj) { if (t.closest('#menu')) $('#menu').classList.remove('open'); return navigate('projects', d.proj, { own: !!t.closest('#side, #detail, #menu') }); }
  if (d.npviewlog) return npViewLog(d.npviewlog);
  if (d.npreopen) return npReopen(d.npreopen);
  if (d.npshowbg) { await act(loadSites); return navigate('projects', d.npshowbg); }
  if (d.npretrybg) { const [id, step] = d.npretrybg.split('|'); return npRetry(step, npJobs.get(id)); }
  if (d.instlog) { const [on, f] = [d.instlog.startsWith('on:'), d.instlog.slice(d.instlog.indexOf(':') + 1)]; if (on) INSTALL_LOG.add(f); else INSTALL_LOG.delete(f); return renderDetail(); }
  if (d.projlog) { S.log = { kind: 'site-error', folder: d.projlog }; return navigate('logs'); }
  if (d.projcheck) { pgOpen(d.projcheck, 'logs'); return runCheck(d.projcheck); }
  if (d.sect) { if (d.sect.startsWith('g:')) { S.closed[d.sect] = !S.closed[d.sect]; saveUI(); return renderView(); } return toggleSect(d.sect); }
  if (d.fav) { S.favs.has(d.fav) ? S.favs.delete(d.fav) : S.favs.add(d.fav); saveUI(); return render(); }
  if (d.toggle) { e.stopPropagation(); const s = site(d.toggle); return updateSite(s.folder, { enabled: !s.enabled }); }
  if (d.notice) { e.preventDefault(); return noticeClicked(d.notice); }
  if (d.suggest) { S.filter = d.suggest; renderHead(); renderView(); return $('#filter')?.focus(); }
  if (d.goarea) { document.getElementById(d.goarea)?.scrollIntoView({ behavior: 'smooth', block: 'start' }); return; }
  if (d.dbbackups) return backupsDialog(d.dbbackups);
  if (d.dbputback) {
    const [kind, name, ...f] = d.dbputback.split('|'), file = f.join('|');
    const b = (await act(() => bridge.call(kind === 'pg' ? 'pg.backups' : 'db.backups', { name }), 'Backups'))?.find(x => x.file === file);
    return b ? restoreBackup(kind, name, file, b.time) : toast('That backup is no longer there', 'err');
  }
  if (d.dbmamp) return openDatabase('mamp-pro', d.dbmamp);
  if (d.rlopen) { rlOpen = rlOpen === d.rlopen ? '' : d.rlopen; return renderView(); }
  if (d.rlfilter) { rlFilter = d.rlfilter; rlOpen = ''; return renderView(); }
  if (d.rlreceipt) { rlReceipt = rlReceipt === d.rlreceipt ? '' : d.rlreceipt; return renderView(); }
  if (d.undo) return undoCall(d.undo);
  if (d.launchhide) { store.set('hide.launch', true); store.set('show.launch', false); toast('Hidden. Help → Show the setup checklist brings it back.'); return renderView(); }
  if (d.lslevel) { const L = LSV.levels; if (L.has(d.lslevel) && L.size > 1) L.delete(d.lslevel); else L.add(d.lslevel); return lsRedraw(); }
  if (d.lsclear) { LSV.q = ''; lsRedraw(); return $('#logQ')?.focus(); }
  if (d.lspause) { if (LSV.paused) return lsJump(); LSV.paused = true; LSV.shown = LSV.lines.length; return lsRedraw(); }
  if (d.lsjump) return lsJump();
  if (d.lsgroup) { const id = +d.lsgroup; LSV.open.has(id) ? LSV.open.delete(id) : LSV.open.add(id); return lsRedraw({ bar: false }); }
  if (d.ntab) { e.preventDefault(); noticeTab = d.ntab; $('#menu').innerHTML = noticeMenuHTML(); return; }
  if (d.noticeall) {
    e.preventDefault();
    await act(() => bridge.call(d.noticeall === 'clear' ? 'notices.clear' : 'notices.read', {}), 'Notifications');
    await loadNotices(); renderStatus();
    if ($('#menu').classList.contains('open') && $('#menu').classList.contains('notices')) $('#menu').innerHTML = noticeMenuHTML(); // only the notifications menu, never another open menu
    return;
  }
  if (d.quiet !== undefined) {
    e.preventDefault();
    const minutes = d.quiet === 'tomorrow' ? minutesToMorning() : +d.quiet;
    const r = await act(() => bridge.call('notices.quiet', { minutes }), 'Do Not Disturb');
    if (r) { S.notices = r; toast(minutes ? `Do Not Disturb ${quietLabel(quietUntil())}` : 'Do Not Disturb is off'); }
    renderStatus(); if (cur().view === 'settings') renderView();
    if ($('#menu').classList.contains('open') && $('#menu').classList.contains('notices')) $('#menu').innerHTML = noticeMenuHTML(); // only the notifications menu, never another open menu
    return;
  }
  if (d.addroot) {
    const st = await act(() => bridge.call('settings.get'), 'Settings'); if (!st) return;
    const roots = [...(st.roots || []), { path: d.addroot, label: d.addrootlabel || 'htdocs' }];
    const r = await act(() => bridge.call('settings.update', { roots }), 'Add folder');
    if (r) { toast(`Added ${d.addroot} as a projects folder`); S.settings = null; await refresh(); render(); }
    return;
  }
  if (d.projrename) {
    const s = site(d.projrename); if (!s) return;
    const name = await dialog(`<h3>Rename ${esc(s.name)}</h3><p class="note">Renames the folder in ${esc(s.path.slice(0, s.path.length - s.name.length - 1))}. Settings and logs move along, and the address follows the new name unless you set your own. The database keeps its name.</p>
      <input class="input" style="width:100%" value="${esc(s.name)}" spellcheck="false" aria-label="New name">
      <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn ghost" data-dlg="cancel">Cancel</button><button class="btn primary" data-dlg="ok">Rename</button></div>`);
    if (!name || name === s.name) return;
    const r = await act(() => bridge.call('sites.rename', { folder: s.folder, new_name: name }), 'Rename');
    if (r) { logToast(r); await refresh(); const nf = s.folder.includes('/') ? s.folder.replace(/[^/]+$/, name) : name; if (site(nf)) navigate('projects', nf); }
    return;
  }
  if (d.projhide) {
    const s = site(d.projhide); if (!s) return;
    if (!await confirmBox(`Hide ${s.name}?`, 'LocalSites stops listing and serving it. The folder, its files and its database stay as they are. Settings → Projects folders can show it again.', 'Hide')) return;
    const r = await act(() => bridge.call('sites.hide', { folder: s.folder }), 'Hide');
    if (r) { logToast(r); cur().sel = null; await refresh(); render(); }
    return;
  }
  if (d.projtrash) {
    const s = site(d.projtrash); if (!s) return;
    const typed = await dialog(`<h3>Move ${esc(s.name)} to the Trash?</h3>
      <p class="note">The folder <code>${esc(s.path)}</code> goes to the Trash, where you can put it back.${s.database ? ` The database <b>${esc(s.database)}</b> is kept.` : ''}</p>
      <p class="note">Type <b>${esc(s.name)}</b> to confirm.</p>
      <input class="input" style="width:100%" spellcheck="false" autocomplete="off" aria-label="Project name">
      <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn ghost" data-dlg="cancel">Cancel</button><button class="btn danger" data-dlg="ok">Move to Trash</button></div>`);
    if (typed == null) return;
    if (typed !== s.name) return toast('The name didn’t match, so nothing was moved', 'warn');
    const r = await act(() => bridge.call('sites.trash', { folder: s.folder, name: typed }), 'Move to Trash');
    if (r) { logToast(r); cur().sel = null; await refresh(); render(); }
    return;
  }
  if (d.unhide) {
    const r = await act(() => bridge.call('sites.unhide', { folder: d.unhide }), 'Show');
    if (r) { logToast(r); await loadSettings(); await refresh(); render(); }
    return;
  }
  if (d.mkdefault) { e.preventDefault(); e.stopPropagation(); $('#menu').classList.remove('open'); const [k, id] = d.mkdefault.split(':'); return act(() => setDefaultApp(k, id), 'Save'); }
  if (d.openwith) { e.preventDefault(); e.stopPropagation(); $('#menu').classList.remove('open'); return openWith(d.openwith, d.folder, d.file, d.line); }
  if (d.app) { e.preventDefault(); e.stopPropagation(); $('#menu').classList.remove('open'); return act(() => bridge.call('open', { folder: d.folder, app: d.app }), 'Open'); }
  if (d.row) return navigate('projects', cur().sel === d.row ? null : d.row);
  if (d.dbbackup) { await longOp(`Backing up ${d.dbbackup}`, async () => ({ text: 'Backup saved:\n' + (await bridge.call('db.backup', { name: d.dbbackup })).file })); return; }
  if (d.dbcopy) {
    const c = await act(() => bridge.call('db.credentials', { name: d.dbcopy }));
    if (c) { await bridge.copy(`DB_HOST=localhost\nDB_NAME=${c.database}\nDB_USER=${c.user}\nDB_PASS=${c.password}\n`); toast(`.env lines for ${c.database} copied`); }
    return;
  }
  if (d.impdb !== undefined && t.type === 'checkbox') { t.checked ? S.imp.chosen.add(d.impdb) : S.imp.chosen.delete(d.impdb); return renderView(); }
  if (d.copy !== undefined) { $('#menu').classList.remove('open'); await act(() => bridge.copy(d.copy)); return toast('Copied'); }
  if (d.check) return runCheck(d.check);
  if (d.agentrun !== undefined) return agentRun(+d.agentrun);
  if (d.setsec) { S.setSec = d.setsec; S.valetSwitch = null; S.setErrors = {}; return renderView(); }
  if (d.repmode) { if (d.repmode !== (setVal('report_mode') || 'off')) { await setUpdSetting('report_mode', d.repmode); await act(loadProblems); renderView(); } return; }
  if (d.probreview) return reviewProblem(d.probreview);
  if (d.probdismiss !== undefined) { await act(() => bridge.call('problems.dismiss', { id: d.probdismiss })); await act(loadProblems); S.probGone = null; return renderView(); }
  if (d.cnallow) { const [id, v] = d.cnallow.split('|'); await act(() => bridge.call('connectors.update', { id, allowed: v === '1' }), 'Connections'); await loadConns(); return renderView(); }
  if (d.cnsecrets) { await act(() => bridge.call('connectors.update', { id: d.cnsecrets, secrets: t.checked }), 'Connections'); await loadConns(); return renderView(); }
  if (d.cnforget) { await act(() => bridge.call('connectors.remove', { id: d.cnforget }), 'Connections'); await loadConns(); return renderView(); }
  if (d.cnreset) {
    if (!await confirmBox('Forget every program?', 'Each one asks again the next time it connects.', 'Forget all')) return;
    await act(() => bridge.call('connectors.reset'), 'Connections'); await loadConns(); return renderView();
  }
  if (d.valetswitch) return switchValet(d.valetswitch);
  if (d.cnsettings) { S.setSec = 'connections'; S.conns = null; return navigate('settings'); }
  if (d.probgone) { S.probShowGone = !S.probShowGone; S.probGone = null; return renderView(); }
  if (d.probrestore) { await act(() => bridge.call('problems.restore', { id: d.probrestore })); await act(loadProblems); S.probGone = null; return renderView(); }
  if (d.updchan) { if (d.updchan !== (setVal('update_channel') || 'stable')) await setUpdSetting('update_channel', d.updchan); return; }
  if (d.rootdel !== undefined) { const r = rootsDraft(); r.splice(+d.rootdel, 1); setDraft('roots', r); return renderView(); }
  if (d.rootpick !== undefined) { const p = await act(() => window.go.main.App.ChooseFolder()); if (p) { const r = rootsDraft(); r[+d.rootpick].path = p; if (!r[+d.rootpick].label) r[+d.rootpick].label = p.split('/').pop(); setDraft('roots', r); renderView(); } return; }
  if (d.themeSet) { S.theme = d.themeSet; saveUI(); applyTheme(); return renderView(); }
  if (d.themepal) return setLook({ palette: d.themepal });
  if (d.tshue) return setLook({ hue: d.tshue === 'none' ? null : +d.tshue });
  if (d.tsview) { tsView = d.tsview; return renderView(); }
  if (d.tsrad) return setLook({ radius: +d.tsrad });
  if (d.themereset) { setLook({ ...LOOK_DEFAULT }); return toast('Back to the default theme'); }
  if (d.themecopy) { await act(() => bridge.copy(lookCSS())); return toast('Theme copied as CSS variables'); }
  if (d.connectdb) {
    if (!await confirmBox(`Connect ${d.connectdb} to ${d.db}?`, `Its .env is backed up, then the database name, user and password are replaced with ${d.db}'s own LocalSites login. You can undo this.`, 'Connect')) return;
    const r = await act(() => bridge.call('sites.connect_db', { folder: d.connectdb, name: d.db }), 'Connect');
    if (r) { S.sites = r.sites; logToast(r); render(); }
    return;
  }
  if (d.restoreenv) {
    const r = await act(() => bridge.call('sites.restore_env', { folder: d.restoreenv }), 'Undo');
    if (r) { S.sites = r.sites; logToast(r); render(); }
    return;
  }
  if (d.ptab) { S.ptab = d.ptab; saveUI(); return renderView(); }
  if (d.ptabgo) { S.pf = { type: [d.ptabgo] }; S.ptab = 'all'; saveUI(); return navigate('projects'); }
  if (d.openurl) { e.preventDefault(); e.stopPropagation(); return act(() => bridge.call('open', { folder: d.openurl, app: 'browser' })); }
  if (d.install) return installDeps(d.install);
  if (d.dtable) { if (cur().view !== 'data') navigate('data'); return dataOpenTable(d.dtable); }
  if (d.dtab) { S.data.tab = d.dtab; renderView(); if (d.dtab === 'sql') setTimeout(() => $('#dSQL')?.focus(), 20); return; }
  if (d.sortcol) { if (!await guardEdits()) return; const D2 = S.data; if (D2.order === d.sortcol) D2.desc = !D2.desc; else { D2.order = d.sortcol; D2.desc = false; } D2.page = 0; return dataLoadRows(); }
  if (d.cmd) return command(d.cmd, { anchor: t });
});
async function installDeps(f) {
  const name = site(f)?.name || f;
  await longOp(`Installing dependencies for ${name}`, async () => { await bridge.call('sites.install', { folder: f }); await act(loadSites); render(); return pollInstall(f); });
}
// Waits for a background install; returns the result for longOp
async function pollInstall(folder) {
  for (let i = 0; i < 600; i++) {
    await new Promise(r => setTimeout(r, 2000));
    await act(loadSites);
    const s = site(folder);
    if (cur().sel === folder) renderDetail();
    if (!s?.installing) { render(); return { text: s?.problems?.length ? `Install finished for ${s.name}; check the log` : `Dependencies installed for ${s?.name}`, kind: s?.problems?.length ? 'warn' : 'ok' }; }
  }
}
async function runCheck(folder) {
  const box = $('#siteChecks'); if (box) box.innerHTML = '<span class="spinner" aria-hidden="true"><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i><i></i></span>';
  S.checks[folder] = await act(() => bridge.call('sites.check', { folder })) || [];
  HC.at[folder] = Date.now();
  renderDetail(); renderView();
}
function rootsDraft() { return JSON.parse(JSON.stringify(setVal('roots') || [])); }
function setDraft(key, value) {
  if (key === 'roots') {
    if (JSON.stringify(value) === JSON.stringify(S.settings.roots)) delete S.setDraft.roots; else S.setDraft.roots = value;
    Object.keys(S.setErrors).filter(k => k.startsWith('roots')).forEach(k => delete S.setErrors[k]);
    const bar = document.querySelector('.save-bar'); if (bar) bar.outerHTML = saveBar();
    return;
  }
  const orig = key.startsWith('php_ini.') ? (S.settings.php_ini?.[key.slice(8)] ?? '') : S.settings[key];
  // While a save is in flight the saved values aren't known yet: keep every edit as a change
  if (!S.setSaving && String(value) === String(orig ?? '')) delete S.setDraft[key]; else S.setDraft[key] = value;
  delete S.setErrors[key];
  const bar = document.querySelector('.save-bar'); if (bar) bar.outerHTML = saveBar();
}
document.addEventListener('change', async (e) => {
  if (e.target.dataset.root !== undefined && e.target.tagName === 'SELECT') { const r = rootsDraft(); r[+e.target.dataset.root].layout = e.target.value; setDraft('roots', r); return; }
  if (e.target.dataset.updset) { const k = e.target.dataset.updset; return setUpdSetting(k, e.target.type === 'checkbox' ? e.target.checked : e.target.value); }
  if (e.target.dataset.setting && (e.target.type === 'checkbox' || e.target.tagName === 'SELECT')) {
    setDraft(e.target.dataset.setting, e.target.type === 'checkbox' ? e.target.checked : e.target.value); return;
  }
  const f = e.target.dataset.field, sel = cur().sel;
  if (f && sel) {
    let v = e.target.type === 'checkbox' ? e.target.checked : e.target.value.trim();
    if (f === 'port') v = Number(v) || 0;
    PG.edit = null; e.target.blur?.();
    if (site(sel)[f] !== v) updateSite(sel, { [f]: v }); else renderDetail();
    return;
  }
  if (e.target.id === 'logSrc') { const [k, f2] = e.target.value.split('|'); S.log = { kind: k, folder: f2 }; loadLog(); }
  if (e.target.id === 'logAuto') S.logAuto = e.target.checked;
  if (e.target.dataset.adminertoggle) { if (!await setAdminer(e.target.checked)) e.target.checked = !e.target.checked; return; }
  if (e.target.dataset.addontoggle) {
    const id = e.target.dataset.addontoggle, on = e.target.checked;
    const r = await act(() => bridge.call('addons.update', { id, enabled: on }), on ? 'Switch on' : 'Switch off');
    if (!r) e.target.checked = !on; else logToast(r);
    await act(loadStatus); render(); return;
  }
  if (e.target.id === 'impSource') S.imp.source = e.target.value;
  if (e.target.id === 'groupBy') { S.groupBy = e.target.value; saveUI(); return renderView(); }
  if (e.target.id === 'orderBy') { S.order = e.target.value; saveUI(); return renderView(); }
  if (e.target.id === 'dConn') { const v = e.target.value; if (!await guardEdits()) { e.target.value = S.data.conn; return; } S.data.conn = v; dataConnect(); }
  if (e.target.id === 'dSchema') { const v = e.target.value; if (!await guardEdits()) { e.target.value = S.data.schema; return; } S.data.schema = v; act(dataLoadTables).then(() => { renderView(); renderSide(); }); }
  if (e.target.dataset.prefapp) return act(() => setDefaultApp(e.target.dataset.prefapp, e.target.value), 'Save');
  if (e.target.dataset.noticeoff) {
    const off = new Set(S.notices?.off || []);
    if (e.target.checked) off.delete(e.target.dataset.noticeoff); else off.add(e.target.dataset.noticeoff);
    const r = await act(() => bridge.call('notices.off', { kinds: [...off] }), 'Notifications');
    if (r) S.notices = r; else e.target.checked = !e.target.checked;
    return;
  }
  if (e.target.id === 'shareOpen') { SF.open = e.target.checked; return renderDetail(); }
  if (e.target.id === 'shareMins') SF.mins = +e.target.value;
  if (e.target.id === 'dTableSel' && e.target.value) return dataOpenTable(e.target.value);
  if (e.target.id === 'dAllowWrite') S.data.allowWrite = e.target.checked;
});
document.addEventListener('input', (e) => {
  if (e.target.dataset.setting && e.target.type !== 'checkbox' && e.target.tagName !== 'SELECT') { setDraft(e.target.dataset.setting, e.target.value); return; }
  if (e.target.dataset.root !== undefined && e.target.tagName !== 'SELECT') { const r = rootsDraft(); r[+e.target.dataset.root][e.target.dataset.rootf] = e.target.value; setDraft('roots', r); return; }
  if (e.target.id === 'filter') { S.filter = e.target.value; renderView(); }
  if (e.target.id === 'fmQ') { FM.q = e.target.value; refreshFilterMenu(); }
  if (e.target.id === 'sharePw') SF.pw = e.target.value;
  if (e.target.id === 'agentQ') { agentQ = e.target.value; const pos = e.target.selectionStart; renderView(); const q = $('#agentQ'); if (q) { q.focus(); q.setSelectionRange(pos, pos); } }
  if (e.target.id === 'logQ') { const had = !!LSV.q; LSV.q = e.target.value; lsRedraw({ bar: had !== !!LSV.q }); }
  if (e.target.id === 'impUser') S.imp.user = e.target.value;
  if (e.target.id === 'impPass') S.imp.password = e.target.value;
  if (e.target.id === 'agentInput') { S.agent.text = e.target.value; S.agent.sel = 0; renderView(); }
  if (e.target.id === 'dTFilter') { S.data.tfilter = e.target.value; const pos = e.target.selectionStart; renderView(); const f = $('#dTFilter'); if (f) { f.focus(); f.setSelectionRange(pos, pos); } }
  if (e.target.id === 'dSQL') { S.data.sql = e.target.value; acUpdate(e.target); }
});

// Pressing the button that opened a menu closes it (the press already did); its click must not reopen it.
const anchorKey = (el) => el ? el.id || JSON.stringify(el.dataset) + el.className : '';
let menuKey = '', reopenBlock = '';
function menuAt(anchor, html, cls = '') {
  if (reopenBlock && reopenBlock === anchorKey(anchor)) { reopenBlock = ''; return; }
  const m = $('#menu'), r = anchor.getBoundingClientRect();
  menuKey = anchorKey(anchor);
  m.className = 'menu ' + cls;
  m.innerHTML = html;
  const w = cls.includes('wide') ? 420 : cls.includes('fmenu') ? 300 : 260;
  m.style.left = Math.max(8, Math.min(r.left, innerWidth - w - 8)) + 'px';
  if (r.bottom > innerHeight - 260) { m.style.top = ''; m.style.bottom = (innerHeight - r.top + 6) + 'px'; m.style.transformOrigin = 'bottom left'; }
  else { m.style.bottom = ''; m.style.top = (r.bottom + 6) + 'px'; m.style.transformOrigin = 'top left'; }
  void m.offsetWidth; // start the open animation from the closed state
  m.classList.add('open');
}

// Overview > Services: what you can do with a service. Restart, stop and start act on all services (that is
// what the service API offers), except that one service can be restarted or stopped; the logs open for that service.
function showServiceMenu(anchor, id) {
  const st = S.status; if (!st) return;
  const on = id.startsWith('php-') ? st.php.some(p => 'php-' + p.version === id && p.running) : { domains: st.front_door_running, apache: st.apache.running, mysql: st.mysql.running }[id] ?? true;
  const one = id === 'apache' || id === 'mysql' || id.startsWith('php-'), name = id.startsWith('php-') ? 'PHP ' + id.slice(4) : { apache: 'Apache', mysql: 'MySQL', domains: 'domains' }[id] || id;
  menuAt(anchor, `${one ? `<button data-menu="${on ? 'restartsvc' : 'startsvc1'}-${id}">${on ? icon.refresh : icon.play}${on ? 'Restart' : 'Start'} ${esc(name)}</button>`
    : `<button data-menu="restart">${icon.refresh}Restart services</button>`}
    ${on && one ? `<button data-menu="stopsvc-${id}">${icon.stop}Stop ${esc(name)}</button>` : ''}${on ? `<button data-menu="stop">${icon.stop}Stop all services</button>` : one ? '' : `<button data-menu="startsvc">${icon.play}Start services</button>`}<hr>
    <button data-menu="svclog-${id}">${icon.logs}View logs</button>`);
}
function showWorkspaceMenu(anchor) {
  menuAt(anchor, `<button data-menu="goto-settings">${icon.settings}Settings</button><button data-menu="goto-doctor">${icon.doctor}Doctor</button>
    <button data-menu="newproject">${icon.compose}New project</button><hr>
    <button data-menu="restart">${icon.refresh}Restart services</button><button data-menu="stop">${icon.stop}Stop services</button><hr>
    <button data-menu="keys">${icon.info}Keyboard shortcuts</button>`);
}
function showHelpMenu(anchor) {
  const fails = S.doctor ? S.doctor.filter(c => c.status === 'fail').length : null;
  const latest = S.version?.changelog?.[0];
  const u = S.upd, upd = updPending() ? `<button data-menu="whatsnew">${icon.sparkles}${u.phase === 'ready' ? `Restart to install ${esc(u.latest.version)}` : `LocalSites ${esc(u.latest.version)} is available`}${u.latest.security ? '<span class="kb"><span class="bad">Security fix</span></span>' : ''}</button><hr>` : '';
  menuAt(anchor, `${upd}<button data-menu="docs">${icon.docs}Docs</button>
    <button data-menu="bundle">${icon.flare}Send debug bundle</button>
    <button data-menu="keys">${icon.keyboard}Keyboard shortcuts<span class="kb">${MOD}/</span></button>
    <button data-menu="goto-doctor">${icon.status}LocalSites status<span class="kb">${fails === null ? '' : fails ? `<span class="bad">${fails} problem${fails > 1 ? 's' : ''}</span>` : '<span class="ok">All good</span>'}</span></button>
    <button data-menu="launchshow">${icon.listChecks}Show the setup checklist</button>
    <button data-menu="clihelp">${icon.cli}Command-line tool</button>
    <button data-menu="goto-settings">${icon.settings}Settings<span class="kb">G then ,</span></button>
    ${latest ? `<div class="label2">What's new</div><div class="timeline"><button data-menu="whatsnew" title="${esc(latest.title)}"><span>${esc(latest.version)} · ${esc(latest.title)}</span></button>
      <button data-menu="whatsnew">Full changelog</button></div>` : ''}`);
  if (S.version) { S.seenVersion = S.version.version; saveUI(); renderSide(); }
}
function showDocs() {
  return dialog(`<h3>Getting started</h3><div class="note" style="line-height:1.7">
    <p><b>Projects</b>: every folder in your projects folder is a project. Switch one on and open <code>https://folder.test</code>.</p>
    <p><b>PHP</b>: pick a version per project in its panel. Global php.ini defaults are in Settings → PHP.</p>
    <p><b>Databases</b>: each database gets its own login. Create a database in Databases, then <b>Connect</b> a project to it.</p>
    <p><b>Problems</b>: run Doctor, or Health check in a project’s panel. Send a debug bundle when reporting an issue.</p>
    <p><b>Keyboard</b>: ${MOD}K palette, ${MOD}T tabs, G then a letter to jump, ${MOD}/ all shortcuts.</p>
    <p><b>AI agents</b>: Settings → AI agents (MCP) shows how to connect Claude or Cursor.</p></div>
    <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn primary" data-dlg="ok">Done</button></div>`);
}
/* --- notification center: everything LocalSites showed, with Do Not Disturb --- */
const NOTICE_KINDS = { agent: ['AI agent requests', 'agent'], crash: ['Services that stopped', 'alertCircle'], install: ['Finished installs', 'download2'],
  setup: ['Setup finished', 'wrench'], share: ['Shares ending', 'globe'], site: ['Projects ready after switching on', 'globe'], update: ['Updates', 'sparkles'], problem: ['Problems', 'bug'] };
const quietUntil = () => S.notices?.quiet_until ? new Date(S.notices.quiet_until) : null;
function quietLabel(d) {
  if (!d) return '';
  if (d.getFullYear() > new Date().getFullYear() + 50) return 'until you turn it off';
  const sameDay = d.toDateString() === new Date().toDateString();
  return 'until ' + (sameDay ? '' : 'tomorrow ') + d.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
}
function bellButton() {
  const n = S.notices?.unread || 0, q = quietUntil();
  return `<button class="item bell" data-cmd="noticemenu" title="${q ? 'Do Not Disturb ' + esc(quietLabel(q)) : 'Notifications'}" aria-label="Notifications${n ? `, ${n} unread` : ''}">${q ? icon.bellOff : icon.bell}${n ? `<span class="nbadge">${n > 99 ? '99+' : n}</span>` : ''}</button>`;
}
function noticeDay(t) {
  const d = new Date(t), today = new Date(), y = new Date(); y.setDate(today.getDate() - 1);
  return d.toDateString() === today.toDateString() ? 'Today' : d.toDateString() === y.toDateString() ? 'Yesterday' : d.toLocaleDateString([], { weekday: 'long', day: 'numeric', month: 'short' });
}
// Tabs sort the list by what it's about; agent requests still waiting are answered right here.
const NOTICE_TABS = [['all', 'All', null], ['requests', 'Requests', ['agent']], ['problems', 'Problems', ['crash', 'problem']], ['updates', 'Updates', ['install', 'setup', 'share', 'update']]];
let noticeTab = 'all';
function noticeMenuHTML() {
  const v = S.notices || { notices: [], unread: 0 }, q = quietUntil(), aps = S.approvals || [];
  const kinds = (NOTICE_TABS.find(t => t[0] === noticeTab) || NOTICE_TABS[0])[2];
  const list = v.notices.filter(n => !kinds || kinds.includes(n.kind));
  const count = (k) => { const ks = NOTICE_TABS.find(t => t[0] === k)[2]; return v.notices.filter(n => !n.read && (!ks || ks.includes(n.kind))).length + (k === 'requests' || k === 'all' ? aps.length : 0); };
  const tabs = `<div class="ntabs" role="tablist">${NOTICE_TABS.map(([k, l]) => { const n = count(k);
    return `<button data-ntab="${k}" class="${noticeTab === k ? 'on' : ''}" role="tab" aria-selected="${noticeTab === k}">${l}${n ? `<span class="n">${n}</span>` : ''}</button>`; }).join('')}</div>`;
  const waiting = (!kinds || kinds.includes('agent')) && aps.length ? `<div class="label2">Waiting for you</div>${aps.map(a => `<div class="n-ap ${a.destructive ? 'risky' : ''}">
      ${a.destructive ? icon.shieldAlert : icon.agent}<span class="nt"><b>${esc(askTitle(a))}</b><span class="note">${esc(whoAsks(a))}${a.method === 'connections.allow' ? '' : ` · <code>${esc(toolName(a.method))}</code>`} · <span data-remain="${esc(a.expires)}">${fmtLeft(new Date(a.expires) - Date.now())}</span> left</span>
      <span class="n-acts">${approvalActions(a, true)}</span></span></div>`).join('')}` : '';
  let day = '', rows = '';
  for (const n of list.slice(0, 60)) {
    const d = noticeDay(n.time);
    if (d !== day) { day = d; rows += `<div class="label2">${esc(d)}</div>`; }
    const k = NOTICE_KINDS[n.kind] || ['', 'info'];
    rows += `<button class="notice ${n.read ? '' : 'unread'}" data-notice="${esc(n.id)}">${icon[k[1]] || icon.info}<span class="nt"><b>${esc(n.title)}</b>${n.text ? `<span class="note">${esc(n.text)}</span>` : ''}</span>
      <span class="kb">${new Date(n.time).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })}</span></button>`;
  }
  const head = `<div class="notice-h"><b>Notifications</b><span class="spacer"></span>${v.unread ? '<button class="linkish" data-noticeall="read">Mark all as read</button>' : ''}${v.notices.length ? '<button class="linkish" data-noticeall="clear">Clear</button>' : ''}</div>`;
  const dnd = q ? `<div class="notice-dnd on">${icon.bellOff}<span>Do Not Disturb ${esc(quietLabel(q))}</span><span class="spacer"></span><button class="linkish" data-quiet="0">Turn off</button></div>`
    : `<div class="notice-dnd">${icon.moonStar}<span>Do Not Disturb</span><span class="spacer"></span><button class="linkish" data-quiet="60">1 hour</button><button class="linkish" data-quiet="tomorrow">Until tomorrow</button><button class="linkish" data-quiet="-1">Until I turn it off</button></div>`;
  const empty = { all: 'Nothing yet. Services that stop, finished installs, agent requests, shares about to end, updates and problems show up here.',
    requests: 'No agent requests. When an AI agent asks to do something risky, it waits here for you.', problems: 'No problems. Services that stop unexpectedly and crashes show up here.',
    updates: 'Nothing here yet. Finished installs, setup, shares ending and new versions show up here.' }[noticeTab];
  return head + tabs + dnd + `<div class="n-list">${waiting + rows || `<div class="menu-empty">${empty}</div>`}</div>`;
}
function showNoticeMenu(anchor) { menuAt(anchor, noticeMenuHTML(), 'wide notices'); }
// Minutes until 8:00 tomorrow
function minutesToMorning() { const t = new Date(); t.setDate(t.getDate() + 1); t.setHours(8, 0, 0, 0); return Math.max(1, Math.round((t - new Date()) / 60000)); }
// Opens what a notice is about ("view:settings/updates", "proj:shop", "approval:<id>", "log:apache")
function openNotice(open) {
  if (!open) return;
  const [what, arg = ''] = [open.slice(0, open.indexOf(':')), open.slice(open.indexOf(':') + 1)];
  if (what === 'view') { const [view, sec] = arg.split('/'); if (sec) S.setSec = sec; return navigate(view); }
  if (what === 'proj') return site(arg) ? navigate('projects', arg) : navigate('projects');
  if (what === 'approval') return navigate('overview');
  if (what === 'site') return act(() => bridge.call('open', { folder: arg, app: 'browser' }));
  if (what === 'log') { if (['apache', 'mysql', 'nginx'].includes(arg)) S.log = { ...S.log, kind: arg, folder: '' }; return navigate('logs'); }
}
async function noticeClicked(id) {
  const n = (S.notices?.notices || []).find(x => x.id === id);
  $('#menu').classList.remove('open');
  if (n && !n.read) { n.read = true; S.notices.unread = Math.max(0, S.notices.unread - 1); bridge.call('notices.read', { id }).catch(() => {}); }
  renderStatus();
  if (n) openNotice(n.open);
}

function showActivityMenu(anchor) {
  const items = collapseActivity(S.activity).slice(0, 8);
  menuAt(anchor, items.length ? items.map(a => { const who = (CLIENTS[a.client] || CLIENTS.unknown)[1];
    return `<button class="act-row" data-menu="goto-overview" title="${esc(new Date(a.time).toLocaleString())}"><span class="act-time">${new Date(a.time).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })}</span><span class="act-what">${esc(describe(a))}${a.n > 1 ? ` ×${a.n}` : ''}</span>${a.error ? '<span class="chip warn">failed</span>' : ''}<span class="act-who">${who}</span></button>`; }).join('')
    : '<button disabled>No recent changes</button>', 'fmenu');
}

async function command(cmd, opts = {}) {
  if (cmd.startsWith('goto-')) return navigate(cmd.slice(5));
  if (cmd.startsWith('stopsvc-')) {
    const sv = cmd.slice(8), n = sv.replace('php-', 'PHP ');
    if (!await confirmBox(`Stop ${n}?`, `Projects that use ${n} go offline until you start it again.`, 'Stop')) return;
    toast(`Stopping ${n}…`, 'warn'); logToast(await act(() => bridge.call('services.stop', { service: sv }))); return refresh();
  }
  if (cmd.startsWith('restartsvc-') || cmd.startsWith('startsvc1-')) { const sv = cmd.slice(cmd.indexOf('-') + 1); toast(`${cmd[0] === 'r' ? 'Restarting' : 'Starting'} ${sv.replace('php-', 'PHP ')}…`, 'warn'); logToast(await act(() => bridge.call('services.restart', { service: sv }))); return refresh(); }
  if (cmd.startsWith('svclog-')) { const id = cmd.slice(7); if (id === 'apache' || id === 'mysql') S.log = { ...S.log, kind: id, folder: '' }; return navigate('logs'); }
  switch (cmd) {
    case 'filtermenu': return showFilterMenu(opts.anchor?.closest?.('.vtabs, .fchips') ? opts.anchor : $('[data-cmd="filtermenu"]'));
    case 'displaymenu': return menuAt(opts.anchor || $('[data-cmd="displaymenu"]'), displayMenuHTML(), 'fmenu');
    case 'clearpf': S.pf = {}; saveUI(); return render();
    case 'dview': if (!await guardEdits()) return; S.data.mode = 'view'; return renderView();
    case 'dedit': {
      const d = S.data, c = d.conns.find(x => x.id === d.conn);
      if (!pkCols().length) return toast('This table has no primary key, so rows can’t be identified safely. Use SQL instead.', 'warn');
      if (c.read_only) {
        if (!await confirmBox(`Allow changes to ${c.name}?`, 'Editing needs this connection to allow changes. In Edit mode nothing is written until you review the exact SQL and confirm. You can switch back to read-only at any time.', 'Allow changes & edit')) return;
        if (!await act(() => bridge.call('data.readonly', { id: c.id, read_only: false }))) return;
        d.conns = await act(() => bridge.call('data.connections')) || d.conns;
      }
      d.mode = 'edit'; return renderView();
    }
    case 'dinsert': { S.data.ed.ins.unshift({}); renderView(); const c = document.querySelector('tr.ins td[data-cell]'); if (c) editCell(c); return; }
    case 'ddiscard': S.data.ed = newEdits(); return renderView();
    case 'dreview': return reviewAndSave();
    case 'dexport': return showExportMenu(opts.anchor, S.data.result, S.data.table || 'rows');
    case 'dexportq': return showExportMenu(opts.anchor, S.data.qres, 'query');
    case 'dhistory': return showSQLHistory(opts.anchor);
    case 'takeover': {
      const s = site(opts.folder);
      if (!await confirmBox(`Serve ${s.name} with LocalSites?`, `Valet stops serving ${s.domain} (valet unlink / unpark for this folder only), and LocalSites switches it on at the same address with its own PHP. Other Valet projects keep working. Undo: switch it off here and run “valet link” in the folder.`, 'Take over')) return;
      const r = await act(() => bridge.call('sites.takeover', { folder: s.folder }), 'Take over');
      if (r) { S.sites = r.sites; logToast(r); render(); }
      return;
    }
    case 'fixappurl': {
      const r = await act(() => bridge.call('sites.fix_app_url', { folder: opts.anchor.dataset.folder }), 'Fix APP_URL');
      if (r) { S.sites = r.sites; logToast(r); render(); }
      return;
    }
    case 'envedit': case 'iniedit': return kvEditor(site(opts.folder), cmd === 'envedit');
    case 'palette': return openPalette();
    case 'keys': return showKeys();
    case 'helpmenu': return showHelpMenu(document.querySelector('.help'));
    case 'docs': return showDocs();
    case 'clihelp': S.setSec = 'advanced'; return navigate('settings'); // Settings → Advanced → Terminal sets up localsites, php and composer
    case 'openproblems': S.setSec = 'problems'; return navigate('settings');
    case 'whatsnew': S.seenVersion = S.version?.version || ''; saveUI(); S.setSec = 'updates'; return navigate('settings');
    case 'clearfilter': S.filter = ''; S.pf = {}; S.ptab = 'all'; saveUI(); return render();
    case 'addfolder': S.setSec = 'folders'; return navigate('settings');
    case 'drun': return dataRunSQL();
    case 'dretry': return dataConnect();
    case 'dprev': if (!await guardEdits()) return; S.data.page = Math.max(0, S.data.page - 1); return dataLoadRows();
    case 'dnext': if (!await guardEdits()) return; S.data.page++; return dataLoadRows();
    case 'dsavepw': {
      const pw = $('#dPw')?.value || '';
      if (!pw) return;
      await act(() => bridge.call('data.password', { id: S.data.conn, password: pw }));
      S.data.conns = await act(() => bridge.call('data.connections')) || S.data.conns;
      return dataConnect();
    }
    case 'dwrite': {
      const c = S.data.conns.find(x => x.id === S.data.conn);
      if (!await confirmBox(`Allow changes to ${c.name}?`, 'Queries you run with “Allow this query to change data” will be able to insert, update and delete rows, or drop tables. Browsing stays read-only. You can switch back at any time.', 'Allow changes')) return;
      await act(() => bridge.call('data.readonly', { id: c.id, read_only: false }));
      S.data.conns = await act(() => bridge.call('data.connections')) || S.data.conns; return renderView();
    }
    case 'dreadonly': {
      if (!await guardEdits()) return;
      S.data.mode = 'view';
      await act(() => bridge.call('data.readonly', { id: S.data.conn, read_only: true }));
      S.data.allowWrite = false; S.data.conns = await act(() => bridge.call('data.connections')) || S.data.conns; return renderView();
    }
    case 'ddelconn': {
      const c = S.data.conns.find(x => x.id === S.data.conn);
      if (!await confirmBox(`Remove ${c.name}?`, 'Only the saved connection and its password are removed. The database itself is not touched.', 'Remove')) return;
      await act(() => bridge.call('data.connection.delete', { id: c.id }));
      S.data.conns = null; S.data.conn = ''; return dataInit();
    }
    case 'dnewconn': {
      const p = connectionDialog();
      const box = $('#keysDialog');
      const sync = () => { const dr = box.querySelector('#cDriver').value, ssh = box.querySelector('#cSSH').checked && dr !== 'sqlite';
        box.querySelectorAll('.net').forEach(l => l.hidden = dr === 'sqlite'); box.querySelector('.my').hidden = dr !== 'mysql' || ssh; box.querySelector('.lite').hidden = dr !== 'sqlite'; box.querySelector('.pg').hidden = dr !== 'postgres';
        box.querySelectorAll('.ssh').forEach(l => l.hidden = !ssh); };
      box.querySelector('#cDriver').onchange = sync; box.querySelector('#cSSH').onchange = sync; sync();
      box.querySelector('#cName').onkeydown = null; // Enter must not submit the half-filled form
      box.querySelector('#cName').focus();
      box.querySelector('#cSave').onclick = async () => {
        const v = (id) => box.querySelector(id).value.trim();
        const conn = { name: v('#cName'), driver: v('#cDriver'), host: v('#cHost'), port: Number(v('#cPort')) || 0, user: v('#cUser'), database: v('#cDb'), socket: v('#cSock'), file: v('#cFile'), read_only: box.querySelector('#cRO').checked };
        if (conn.driver === 'postgres' && v('#cSSL')) conn.ssl_mode = v('#cSSL');
        if (box.querySelector('#cSSH').checked && conn.driver !== 'sqlite') { conn.ssh_host = v('#cSSHHost'); conn.ssh_port = Number(v('#cSSHPort')) || 0; conn.socket = ''; }
        try {
          const saved = await bridge.call('data.connection.save', { connection: conn, password: box.querySelector('#cPass').value || null });
          box.querySelector('[data-dlg="cancel"]').click();
          S.data.conns = await bridge.call('data.connections'); S.data.conn = saved.id; dataConnect();
        } catch (e) { box.querySelector('#cErr').textContent = e.message; }
      };
      return p;
    }
    case 'rootadd': { const r = rootsDraft(); r.push({ label: '', path: '', layout: 'auto' }); setDraft('roots', r); renderView(); setTimeout(() => document.querySelector(`[data-root="${r.length - 1}"][data-rootf="path"]`)?.focus(), 20); return; }
    case 'setreload': S.settingsErr = null; S.settings = null; return loadSettingsSafe();
    case 'setrevert': S.setDraft = {}; S.setErrors = {}; return renderView();
    case 'setsave': {
      const patch = {}, ini = {};
      for (const [k, v] of Object.entries(S.setDraft)) {
        if (k.startsWith('php_ini.')) ini[k.slice(8)] = v;
        else if (/_port$/.test(k)) patch[k] = Number(v);
        else patch[k] = v;
      }
      if (Object.keys(ini).length) patch.php_ini = ini;
      const sent = { ...S.setDraft };
      S.setSaving = true; renderView();
      try {
        const r = await bridge.call('settings.update', patch);
        S.settings = r.settings; S.setErrors = {};
        // Only clear what was saved: edits typed while saving stay as unsaved changes
        for (const [k, v] of Object.entries(sent)) if (S.setDraft[k] === v) delete S.setDraft[k];
        logToast(r); toast('Settings saved');
        await act(() => Promise.all([loadStatus(), loadSites()]));
      } catch (e) {
        S.setErrors = {};
        for (const f of e.fields || []) S.setErrors[f.field] = f.message;
        if (!e.fields) toast(e.message, 'err');
      }
      S.setSaving = false; return render();
    }
    case 'activitymenu': return showActivityMenu($('#statusbar [data-cmd="activitymenu"]'));
    case 'noticemenu': await loadNotices(); renderStatus(); return showNoticeMenu($('#statusbar [data-cmd="noticemenu"]'));
    case 'passmenu': return menuAt($('#statusbar [data-cmd="passmenu"]'), passMenuHTML(), 'wide passes');
    case 'reconnect': try { await bridge.call('status'); offlineBack(); } catch (_) { S.offlineNext = Date.now() + 5000; renderOffline(); toast('Still not answering. If it stays this way, quit and open LocalSites again.', 'warn'); } return;
    case 'restart': { toast('Restarting services…', 'warn'); logToast(await act(() => bridge.call('restart'))); return refresh(); }
    case 'launchshow': store.set('hide.launch', false); store.set('show.launch', true); navigate('overview'); return renderView();
    case 'startsvc': { toast('Starting services…', 'warn'); logToast(await act(() => bridge.call('apply'))); return refresh(); }
    case 'stop': {
      if (!await confirmBox('Stop all services?', 'Your projects go offline until you start them again.', 'Stop')) return;
      logToast(await act(() => bridge.call('stop'))); return refresh();
    }
    case 'closedetail': return navigate('projects', null);
    case 'togglesidebar': return toggleSidebar();
    case 'reloadlog': return loadLog();
    case 'logauto': S.logAuto = !S.logAuto; return renderHead();
    case 'newproject': return npOpen();
    case 'pgnew': {
      const name = await askText('New PostgreSQL database', 'app_dev', 'Create'); if (!name) return;
      const r = await act(() => bridge.call('pg.create', { name }), 'Create'); if (r) { logToast(r); await loadDBs(); render(); } return;
    }
    case 'dexport': { const dd = D(), c = dd.conns.find(x => x.id === dd.conn); if (!c) return;
      return exportFlow(dd.schema || c.name, (dd.schema || c.name).replace(/[^\w.-]+/g, '_'), (o) => bridge.call('data.export', { id: c.id, schema: dd.schema || '', ...o })); }
    case 'dimport': { const dd = D(), c = dd.conns.find(x => x.id === dd.conn); if (!c) return;
      if (c.read_only) return toast(`${c.name} is read-only. Click “Read-only” to allow changes first, then import.`, 'warn');
      if (await importFlow(dd.schema || c.name, 'What is there now is exported to the backups folder first.', (file) => bridge.call('data.import', { id: c.id, schema: dd.schema || '', file }))) { await act(dataLoadTables); renderView(); }
      return; }
    case 'newdb': {
      const name = await askText('New database', 'Name (letters, digits, _)');
      if (!name) return;
      const r = await act(() => bridge.call('db.create', { name }), 'New database');
      if (r) { toast(`Created ${r.database} with its own login ${r.user}`); await loadDBs(); render(); }
      return;
    }
    case 'doctor': {
      if (S.doctorBusy) return;
      S.doctorBusy = true; S.doctorAt = Date.now(); S.doctorSig = serviceSig(); if (cur().view === 'doctor') { renderHead(); if (S.doctor) renderView(); }
      S.doctor = await act(() => bridge.call('doctor')) || [];
      S.doctorBusy = false; S.doctorTook = Date.now() - S.doctorAt; S.doctorWhen = new Date().toISOString();
      const fails = S.doctor.filter(c => c.status === 'fail').length;
      if (!opts.quiet && cur().view !== 'doctor') toast(fails ? `Doctor found ${fails} problem(s)` : 'Doctor: all good', fails ? 'err' : 'ok');
      render(); return recheckDoctor();
    }
    case 'termsetup': { const r = await act(() => bridge.call('terminal.setup'), 'Terminal setup'); if (r) { S.terminal = await bridge.call('terminal.status'); renderView(); } return; }
    case 'bundle': { const r = await act(() => bridge.call('debug.bundle')); if (r) toast('Debug bundle saved (passwords removed):\n' + r.file); return; }
    case 'agentsend': return agentRun(S.agent.sel);
    case 'mysqlconnect': return mysqlConnectDialog('');
    case 'updcheck': { S.upd = { ...(S.upd || {}), phase: 'checking' }; renderView(); const r = await act(() => bridge.call('update.check'), 'Update check'); if (r) S.upd = r; else await act(loadUpdate); renderView(); renderSide(); if (r?.phase === 'idle') toast(r.message || 'You’re up to date.'); return; }
    case 'upddl': case 'updget': {
      S.updAfter = cmd === 'updget';
      const r = await act(() => bridge.call('update.download'), 'Download'); if (!r) { S.updAfter = false; return; }
      S.upd = r; renderView(); if (r.phase === 'ready' && S.updAfter) { S.updAfter = false; return installUpdate(); } pollUpdate(); return;
    }
    case 'updinstall': { // a newer version may be out since this one was downloaded; with no answer, install what's here
      const v = S.upd?.latest?.version; S.upd = { ...S.upd, phase: 'checking' }; renderView();
      const r = await act(() => bridge.call('update.check'), 'Update check'); if (r) S.upd = r; else await act(loadUpdate);
      if (S.upd?.phase === 'ready' && S.upd.latest?.version === v) return installUpdate();
      renderView(); renderSide();
      if (S.upd?.latest) toast(`LocalSites ${S.upd.latest.version} is out now, so ${v} wasn’t installed.`);
      return;
    }
    case 'updlater': if (S.upd?.latest && await setUpdSetting('update_later', S.upd.latest.version)) { await act(loadUpdate); renderView(); renderSide(); toast(`LocalSites ${S.upd.latest.version} installs the next time you quit.`); } return;
    case 'updnow': S.updAfter = true; if (S.upd?.latest) await setUpdSetting('update_later', ''); await act(loadUpdate); renderView(); return;
    case 'updquit': S.updAfter = false; if (S.upd?.latest) await setUpdSetting('update_later', S.upd.latest.version); await act(loadUpdate); renderView(); return;
    case 'updrollback': {
      if (!S.upd?.kept) return;
      if (!await confirmBox(`Switch to LocalSites ${S.upd.kept}?`, `LocalSites quits and opens again as ${S.upd.kept}. Projects pause for a few seconds. ${S.upd.current} is kept, so you can switch back the same way.`, `Switch to ${S.upd.kept}`)) return;
      return installUpdate(true);
    }
    case 'updskip': if (S.upd?.latest) { await setUpdSetting('update_skip', S.upd.latest.version); await act(loadUpdate); renderView(); renderSide(); } return;
    case 'updunskip': await setUpdSetting('update_skip', ''); await act(loadUpdate); renderView(); renderSide(); return;
    case 'updoptin': if (await setUpdSetting('update_auto_check', true)) { { const a = $('#updAsk'); if (a) dropToast(a); } toast('LocalSites checks for updates once a day. Change this in Settings → Updates.'); } return;
    case 'updoptout': if (await setUpdSetting('update_asked', true)) { { const a = $('#updAsk'); if (a) dropToast(a); } toast('Automatic checks stay off. You can check any time in Settings → Updates.'); } return;
    case 'checkupdate': {
      const u = await act(() => bridge.call('version.check'), 'Update check'); if (!u) return;
      if (u.newer) { if (await confirmBox(`LocalSites ${u.latest} is available`, `You're on ${u.current}. Open the release page to download it?`, 'Open release page')) openWeb(u.url); }
      else toast(u.message, 'ok');
      return;
    }
    case 'rootpw': {
      const pw = await dialog(`<h3>Change the MySQL root password</h3><p class="note">Leave empty for a strong random password. At least 12 characters; no quotes, backslashes or spaces.</p>
        <input class="input" type="password" placeholder="New password (optional)" style="width:100%" autocomplete="new-password">
        <div class="form-row" style="justify-content:flex-end;margin-top:16px"><button class="btn ghost" data-dlg="cancel">Cancel</button><button class="btn primary" data-dlg="ok">Change</button></div>`);
      if (pw === null) return;
      const r = await act(() => bridge.call('mysql.root_password', { password: pw }), 'Root password');
      if (r) await dialog(`<h3>Root password changed</h3><p class="note">Saved in the keychain. Copy it now if you need it elsewhere:</p>${UI.code(r.password, '•'.repeat(r.password.length))}<div class="form-row" style="justify-content:flex-end;margin-top:12px"><button class="btn primary" data-dlg="ok">Done</button></div>`);
      return;
    }
    case 'adminer': {
      const a = S.status?.adminer || {};
      if (a.enabled) return openWeb(a.url);
      if (setAdminer.busy) return toast('Adminer is still being set up…');
      if (!await confirmBox('Set up Adminer?', `Adminer ${a.version || ''} (open source) will be downloaded from its GitHub release, checked against its known fingerprint, and served at ${a.url || 'https://adminer.test'}, only on this Mac. Sign in with a database's own login.`, 'Set up')) return;
      return setAdminer(true);
    }
    case 'sharegenpw': { const w = ['amber', 'basil', 'cedar', 'delta', 'ember', 'fjord', 'grove', 'harbor', 'iris', 'juniper', 'kelp', 'lumen', 'maple', 'nova', 'orbit', 'pine'];
      void w; SF.pw = newSharePassword(); $('#sharePw').value = SF.pw; return; }
    case 'addontestmail': return logToast(await act(() => bridge.call('addons.test_mail'), 'Test email'));
    case 'agentsetup': S.setSec = 'agents'; return navigate('settings');
    case 'setuprun': {
      const r = await act(() => bridge.call('setup.run', {}), 'Setup');
      if (r) { S.setup = r; toast('Installing and repairing in the background'); render(); }
      return;
    }
    case 'setupstop': {
      const r = await act(() => bridge.call('setup.stop'), 'Setup');
      if (r) { S.setup = r; render(); }
      return;
    }
    case 'setuphomebrew': {
      const r = await act(() => bridge.call('setup.homebrew'), 'Homebrew');
      if (r) { await act(loadSetup); render(); }
      return;
    }
    case 'setuplog': S.log = { ...S.log, kind: 'setup', folder: '' }; return navigate('logs');
    case 'dnewconnview': navigate('data'); return command('dnewconn');
    case 'agentexamples': {
      const ex = ['switch primec to php 8.3', 'why is myproject broken', 'create database shop', 'new project demo', 'doctor'];
      S.agent.text = ex[(ex.indexOf(S.agent.text) + 1) % ex.length]; S.agent.sel = 0;
      return renderView();
    }
    case 'impconnect': {
      S.imp.err = ''; S.imp.dbs = null;
      try { S.imp.dbs = await bridge.call('import.databases', { source: S.imp.source, user: S.imp.user, password: S.imp.password }); } catch (e) { S.imp.err = e.message; }
      if (S.dbs === null) await loadDBs();
      return render();
    }
    case 'impcopy': {
      S.imp.running = true;
      await longOp('Copying databases', async () => {
        let n = 0, bad = 0;
        for (const name of [...S.imp.chosen]) {
          S.imp.reports[name] = { running: true }; renderView();
          try { S.imp.reports[name] = await bridge.call('import.database', { source: S.imp.source, user: S.imp.user, password: S.imp.password, name }); n++; }
          catch (e) { S.imp.reports[name] = { error: e.message }; bad++; }
          S.imp.chosen.delete(name); renderView();
        }
        return { text: bad ? `Copied ${plural(n, 'database')}; ${bad} failed (see the list)` : `Copied ${plural(n, 'database')}`, kind: bad ? 'err' : 'ok' };
      });
      S.imp.running = false; await loadDBs(); render(); return;
    }
  }
}

/* ---------------------------------------------------------------- keyboard */
let gPending = 0;
document.addEventListener('keydown', (e) => {
  const typing = e.target.matches('input, select, textarea');
  const mod = e.metaKey || e.ctrlKey, k = e.key.toLowerCase();
  if (mod && k === 'k') { e.preventDefault(); return openPalette(); }
  if ($('#overlay').classList.contains('open')) return paletteKey(e);
  if ($('#keysOverlay').classList.contains('open')) return;
  if (mod && e.key === '/') { e.preventDefault(); return showKeys(); }
  if (mod && k === 't') { e.preventDefault(); return navigate('overview', null, { newTab: true }); }
  if (mod && k === 'w') { e.preventDefault(); return closeTab(S.tab); }
  if (mod && e.key === '[') { e.preventDefault(); if (backNav()) return; return goHistory(-1); }
  if (mod && e.key === ']') { e.preventDefault(); return goHistory(1); }
  if (mod && e.key === '\\') { e.preventDefault(); return toggleSidebar(); }
  if (mod && /^[1-9]$/.test(e.key) && S.tabs[+e.key - 1]) { e.preventDefault(); S.tab = +e.key - 1; onEnter(cur().view); saveUI(); return render(); }
  if (e.target.id === 'dSQL') {
    const ac = S.data.ac, box = $('#acBox');
    if (ac && box && !box.hidden) {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); ac.sel = (ac.sel + (e.key === 'ArrowDown' ? 1 : ac.list.length - 1)) % ac.list.length; return acDraw(e.target); }
      if (e.key === 'Tab' || (e.key === 'Enter' && !mod)) { e.preventDefault(); return acAccept(e.target); }
      if (e.key === 'Escape') { e.preventDefault(); S.data.ac = null; box.hidden = true; return; }
    }
    if (mod && e.key === 'Enter') { e.preventDefault(); return dataRunSQL(); }
  }
  if ($('#menu').classList.contains('open') && e.key === 'Escape') { e.preventDefault(); $('#menu').classList.remove('open'); return; }
  if (e.target.id === 'fmQ' && e.key === 'Enter') { e.preventDefault(); return $('#menu .menu-list button')?.click(); }
  if (e.target.id === 'fmQ' && (e.key === 'ArrowDown')) { e.preventDefault(); return $('#menu .menu-list button')?.focus(); }
  if (e.target.id === 'dPw' && e.key === 'Enter') { e.preventDefault(); return command('dsavepw'); }
  if (e.target.id === 'agentInput') {
    const n = parseIntent(S.agent.text).length;
    if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); return agentRun(S.agent.sel); }
    if (e.key === 'ArrowDown' && n) { e.preventDefault(); S.agent.sel = Math.min(n - 1, S.agent.sel + 1); return renderView(); }
    if (e.key === 'ArrowUp' && n) { e.preventDefault(); S.agent.sel = Math.max(0, S.agent.sel - 1); return renderView(); }
    if (e.key === 'Escape') { S.agent.text = ''; return renderView(); }
    return;
  }
  if (e.target.id === 'logQ' && e.key === 'Escape' && LSV.q) { e.preventDefault(); LSV.q = ''; return lsRedraw(); }
  if (e.key === 'Escape' && S.sidePeek) { S.sidePeek = false; $('#body').classList.remove('peek'); return; }
  if (e.key === 'Escape' && cur().view === 'projects' && cur().sel && (PG.edit || PG.stack.length)) { e.preventDefault(); $('#menu').classList.remove('open'); return void backNav(); }
  if (e.key === 'Escape') { $('#menu').classList.remove('open'); if (typing) e.target.blur(); else if (cur().sel) navigate('projects', null); return; }
  if (e.key === 'Enter' && e.target.matches?.('.row[data-row]')) { e.preventDefault(); return navigate('projects', cur().sel === e.target.dataset.row ? null : e.target.dataset.row); }
  if (typing) { if (e.key === 'Enter' && e.target.dataset.field) e.target.blur(); return; }
  if (mod || e.altKey) return;
  if (e.key === '?') return showKeys();
  if (e.key === 'G' && cur().view === 'projects' && cur().sel && $('#detail [data-gmenu]')) { e.preventDefault(); return $('#detail [data-gmenu]').click(); } // same as B; works on worktree pages too
  if (gPending && Date.now() - gPending < 1200) {
    gPending = 0;
    const v = Object.entries(VIEWS).find(([, d]) => d.key === k);
    if (v) { e.preventDefault(); navigate(v[0]); }
    return;
  }
  if (k === 'g') { gPending = Date.now(); return; }
  if (k === '/' && cur().view === 'projects') { e.preventDefault(); $('#filter')?.focus(); return; }
  if (k === 'f' && cur().view === 'projects') { e.preventDefault(); return command('filtermenu'); }
  if (cur().view !== 'projects') return;
  const list = visibleSites();
  const i = list.findIndex(s => s.folder === cur().sel);
  if (k === 'j' || e.key === 'ArrowDown') { e.preventDefault(); selectRow(list[Math.min(list.length - 1, i + 1)]?.folder); }
  else if (k === 'k' || e.key === 'ArrowUp') { e.preventDefault(); selectRow(list[Math.max(0, i - 1)]?.folder); }
  else if (cur().sel && k === 'e' && site(cur().sel).runtime !== 'none' && !site(cur().sel).served_by) updateSite(cur().sel, { enabled: !site(cur().sel).enabled });
  else if (cur().sel && k === 'b' && $('#detail .gl-b')) { e.preventDefault(); $('#detail .gl-b').click(); }
  else if (cur().sel && k === 'o') act(() => bridge.call('open', { folder: cur().sel, app: 'browser' }));
  else if (cur().sel && k === 't') openWith('terminal', cur().sel);
});
function selectRow(folder) {
  if (!folder) return;
  const inList = !document.activeElement || document.activeElement === document.body || document.activeElement.closest?.('.row');
  cur().sel = folder; saveUI(); render();
  const el = document.querySelector('.row.sel');
  if (inList) el?.focus({ preventScroll: true });
  el?.scrollIntoView({ block: 'nearest' });
}


/* ---------------------------------------------------------- command palette */
let pItems = [], pSel = 0, pDrill = null; // pDrill: { folder, sub } while looking at one project's actions
// What can be done with one project. n is its name when the action is listed among other projects' (so that
// "switch on shop" can be found), or '' inside the project's own list.
function projectActions(s, n) {
  const A = (pre, post = '') => [pre, n, post].filter(Boolean).join(' ');
  const live = s.enabled || s.served_by === 'valet' && !s.valet_down, f = s.folder, c = [];
  const add = (label, ic, run, extra = {}) => c.push({ sect: n ? 'Projects' : s.name, label, icon: ic, run, ...extra });
  if (s.runtime !== 'none' && !s.served_by) add(A(s.enabled ? 'Switch off' : 'Switch on'), 'power', () => updateSite(f, { enabled: !s.enabled }));
  if (live) add(A('Open', 'in browser'), 'globe', () => bridge.call('open', { folder: f, app: 'browser' }), { hint: s.domain });
  add(A('Open', `in ${prefApp('editor')?.name || 'your code editor'}`), 'code', () => openWith('editor', f));
  add(A('Open', 'in a terminal'), 'terminal', () => openWith('terminal', f));
  add(A('Open', `in ${FILES_APP.name}`), 'folder', () => bridge.call('open', { folder: f, app: FILES_APP.id }));
  if (s.env?.file) add(n ? `Open ${n}’s .env` : 'Open .env', 'key', () => openWith('editor', f, '.env'));
  if (!s.served_by) add(n ? `Show logs for ${n}` : 'Logs', 'logs', () => { S.log = { kind: 'site-error', folder: f }; navigate('logs'); });
  if (live && s.runtime !== 'none' && !s.served_by) add(A('Health check'), 'doctor', () => { navigate('projects', f); return runCheck(f); });
  if (s.enabled && s.runtime === 'php') add(n ? `Restart PHP for ${n}` : 'Restart PHP', 'refresh', () => command('restartsvc-php-' + s.php), { hint: `PHP ${s.php} only` });
  if (s.git) {
    add(A('Git: Pull'), 'pull', () => gitPull(f));
    add(A('Git: Push'), 'up', () => gitPush(f));
    add(A('Git: Commit…'), 'commit', () => gitSmartRun(f, 'commit'));
    add(A('Git: Switch branch…'), 'branch', () => switchBranchDialog(f));
  }
  if ((s.problems || []).some(p => /not installed \(node_modules|Composer packages/.test(p)) && !s.installing)
    add(A(`Run ${s.runtime === 'app' ? s.framework?.package_manager || 'npm' : 'composer'} install`, n ? 'in' : ''), 'download', () => installDeps(f));
  if (s.runtime === 'php' && (S.status?.php || []).length > 1 && !s.served_by) add(n ? `Switch ${n} to another PHP version…` : 'Switch PHP…', 'php', () => { pDrill = { folder: f, sub: 'php' }; }, { hint: `PHP ${s.php}`, keep: true });
  if (s.database) add(A('Open database', `(${s.database})`), 'table', () => openDatabase('localsites', s.database));
  const shared = (S.status?.shares || []).find(x => x.folder === f);
  if (shared) add(A('Stop sharing'), 'stop', async () => { const r = await stopSharing(shared.id); if (r) { logToast(r); await refresh(); } }, { hint: shared.url.replace(/^https?:\/\//, '') });
  else if (s.enabled && s.runtime !== 'none') add(A('Share', 'on the internet…'), 'globe', () => pgOpen(f, 'share'));
  if (s.git && !s.worktree_of) add(A('New worktree in', '…'), 'branch', () => newWorktree(f));
  if (s.worktree_of) add(A('Remove worktree', '…'), 'trash', () => removeWorktree(f));
  add(A('Show'), 'site', () => navigate('projects', f));
  add(A('Open', 'in a new tab'), 'plus', () => navigate('projects', f, { newTab: true }));
  return c;
}
function commands() {
  if (pDrill) {
    const s = site(pDrill.folder); if (!s) { pDrill = null; return commands(); }
    const back = { sect: s.name, label: 'Back', icon: 'back', keep: true, run: () => { pDrill = pDrill.sub ? { folder: s.folder } : null; } };
    if (pDrill.sub === 'php') return [back, ...(S.status?.php || []).filter(p => p.version !== s.php).map(p => ({ sect: s.name, label: `PHP ${p.version}`, icon: 'php', hint: p.full, run: () => updateSite(s.folder, { php: p.version }) }))];
    return [back, ...projectActions(s, '')];
  }
  const c = [];
  for (const [k, v] of Object.entries(VIEWS)) c.push({ sect: 'Go to', label: `Go to ${v.title}`, icon: v.icon, hint: `G ${v.key.toUpperCase()}`, run: () => navigate(k) });
  c.push({ sect: 'Projects', label: 'New project…', icon: 'compose', run: () => command('newproject') });
  // One entry per project, which opens its actions; typing a project's name also lists them right here
  for (const s of S.sites) c.push({ sect: 'Projects', label: `${s.folder}…`, icon: 'site', dot: s.runtime === 'none' ? '' : s.enabled || s.served_by ? 'on' : 'off', hint: s.enabled ? s.domain : typeOf(s).label, keep: true,
    run: () => { pDrill = { folder: s.folder }; } });
  const q = ($('#pInput')?.value || '').trim().toLowerCase();
  const named = q ? S.sites.filter(s => q.split(/\s+/).some(t => t.length >= 3 && s.folder.toLowerCase().includes(t))) : [];
  if (named.length && named.length <= 3) for (const s of named) c.push(...projectActions(s, s.folder).filter(x => x.label !== `Show ${s.folder}`));
  c.push({ sect: 'Debug', label: 'Run Doctor', icon: 'doctor', run: () => { navigate('doctor'); return command('doctor'); } });
  c.push({ sect: 'Debug', label: 'Create debug bundle', icon: 'bug', run: () => command('bundle') });
  c.push({ sect: 'Debug', label: 'Copy MCP setup for Claude Code', icon: 'agent', run: async () => { await bridge.copy(`claude mcp add localsites -- "${S.exe}" mcp`); toast('Copied'); } });
  c.push({ sect: 'Services', label: 'Restart all services', icon: 'refresh', run: () => command('restart') });
  c.push({ sect: 'Services', label: 'Stop all services', icon: 'stop', run: () => command('stop') });
  const mail = (S.status?.addons || []).find(a => a.id === 'mailpit' && a.enabled);
  if (mail?.ui_url) c.push({ sect: 'Services', label: 'Open Mailpit', icon: 'inbox', hint: 'inbox', run: () => openWeb(mail.ui_url) });
  for (const [id, label, ic] of SETTING_SECTIONS) c.push({ sect: 'Settings', label: `Settings: ${label}`, icon: ic, run: () => { S.setSec = id; S.setErrors = {}; navigate('settings'); renderView(); } });
  c.push({ sect: 'Databases', label: 'Create database…', icon: 'db', run: () => { navigate('databases'); return command('newdb'); } });
  for (const d of S.dbs || []) c.push({ sect: 'Databases', label: `Open database ${d.name}`, icon: 'table', hint: plural(d.tables, 'table'), run: () => openDatabase('localsites', d.name) });
  if (mampFound()) c.push({ sect: 'Databases', label: 'Copy databases from MAMP PRO', icon: 'import', run: () => navigate('import') });
  c.push({ sect: 'Data', label: 'Browse data (tables, rows, SQL)', icon: 'table', hint: 'G T', run: () => navigate('data') });
  c.push({ sect: 'Data', label: 'New database connection…', icon: 'plus', run: () => { navigate('data'); return command('dnewconn'); } });
  for (const t of S.data.tables.slice(0, 200)) c.push({ sect: 'Data', label: `Open table ${t.name}`, icon: 'table', run: () => { navigate('data'); return dataOpenTable(t.name); } });
  c.push({ sect: 'Window', label: 'New tab', icon: 'plus', hint: MOD + 'T', run: () => navigate('overview', null, { newTab: true }) });
  c.push({ sect: 'Window', label: 'Toggle sidebar', icon: 'sidebar', hint: MOD + '\\', run: () => toggleSidebar() });
  c.push({ sect: 'Window', label: 'Keyboard shortcuts', icon: 'info', hint: '?', run: () => showKeys() });
  return c;
}
function score(label, q) {
  if (!q) return 1;
  const l = label.toLowerCase(); let i = 0, s = 0, last = -2;
  for (const ch of q) { if (ch === ' ') continue; const j = l.indexOf(ch, i); if (j < 0) return 0; s += j === last + 1 ? 3 : 1; if (j === 0 || l[j - 1] === ' ') s += 2; last = j; i = j + 1; }
  return s - l.length * 0.01;
}
// Launcher: recent commands first, then everything grouped; typing searches every command and project.
const recentCmds = () => store.get('recentCmds', []);
function rememberCmd(label) { store.set('recentCmds', [label, ...recentCmds().filter(l => l !== label)].slice(0, 5)); }
function openPalette() { $('#overlay').classList.add('open'); $('#pInput').value = ''; pSel = 0; pDrill = null; paletteRender(); $('#pInput').focus(); }
function closePalette() { $('#overlay').classList.remove('open'); pDrill = null; }
// An item that only opens a project's actions (or goes back) keeps the launcher open
function runPaletteItem(c) {
  if (!c) return closePalette();
  if (c.keep) { c.run(); $('#pInput').value = ''; pSel = 0; paletteRender(); $('#pInput').focus(); return; }
  closePalette();
  if (!pDrill && c.sect !== 'Projects') rememberCmd(c.label);
  pDrill = null;
  act(() => c.run());
}
function paletteRender() {
  const q = $('#pInput').value.trim().toLowerCase(), all = commands();
  let list;
  if (pDrill) list = q ? all.map(c => ({ ...c, s: score(c.label, q) })).filter(c => c.s > 0).sort((a, b) => b.s - a.s) : all;
  else if (q) {
    const hits = all.map(c => ({ ...c, s: score(c.label, q) })).filter(c => c.s > 0).sort((a, b) => b.s - a.s).slice(0, 60);
    const order = uniq(hits.map(c => c.sect)); // groups in the order of their best match
    list = order.flatMap(g => hits.filter(c => c.sect === g));
  } else {
    const rec = recentCmds().map(l => all.find(c => c.label === l)).filter(Boolean).map(c => ({ ...c, sect: 'Recent' }));
    list = [...rec, ...all.filter(c => c.sect !== 'PHP' && !rec.some(r => r.label === c.label)).slice(0, 40)];
  }
  pItems = list;
  pSel = Math.min(pSel, Math.max(0, pItems.length - 1));
  let last = '';
  $('#pList').innerHTML = pItems.map((c, i) => {
    const head = c.sect !== last ? `<div class="sect2">${esc(c.sect)}</div>` : ''; last = c.sect;
    return `${head}<div class="item ${i === pSel ? 'sel' : ''}" data-pi="${i}">${c.dot ? `<span class="dot ${c.dot}"></span>` : icon[c.icon] || ''}<span>${esc(c.label)}</span><span class="hint">${esc(c.hint || '')}</span></div>`;
  }).join('') || `<div class="p-none">${icon.search2}<span>Nothing matches “${esc(q)}”. Try a project name, a view or an action like “restart”.</span></div>`;
  $('#pCount').textContent = q ? plural(pItems.length, 'result') : '';
  $('#pList .item.sel')?.scrollIntoView({ block: 'nearest' });
}
function paletteKey(e) {
  const up = () => { pDrill = pDrill.sub ? { folder: pDrill.folder } : null; $('#pInput').value = ''; pSel = 0; paletteRender(); };
  if (e.key === 'Escape') { e.preventDefault(); pDrill ? up() : closePalette(); }
  else if (e.key === 'Backspace' && pDrill && !$('#pInput').value) { e.preventDefault(); up(); }
  else if (e.key === 'ArrowDown') { e.preventDefault(); pSel = Math.min(pItems.length - 1, pSel + 1); paletteRender(); }
  else if (e.key === 'ArrowUp') { e.preventDefault(); pSel = Math.max(0, pSel - 1); paletteRender(); }
  else if (e.key === 'Enter') { e.preventDefault(); runPaletteItem(pItems[pSel]); }
}
$('#pInput').addEventListener('input', () => { pSel = 0; paletteRender(); });
$('#pList').addEventListener('click', (e) => { const it = e.target.closest('[data-pi]'); if (it) runPaletteItem(pItems[+it.dataset.pi]); });
$('#overlay').addEventListener('mousedown', (e) => { if (e.target.id === 'overlay') closePalette(); });

/* -------------------------------------------------------------------- boot */
// Deep links: #view or #projects/<folder> (used by tests and links), on load and when the hash changes
function applyHash() {
  const [v, f] = decodeURIComponent(location.hash.slice(1)).split('/');
  if (!VIEWS[v]) return false;
  cur().view = v; cur().sel = v === 'projects' && f ? f : null;
  return true;
}
document.documentElement.classList.toggle('mac-app', isMac && inApp);
// Responsive breakpoints per region (panel, list, project area). CSS container queries re-check every rule on
// every frame of a window resize, which made zooming lag; this sets a class only when a breakpoint is crossed.
const SIZE_BREAKPOINTS = { panel: [600, 760, 820], view: [520, 560, 720], pm: [880] };
const sizeObserver = new ResizeObserver((entries) => {
  for (const en of entries) {
    const name = en.target.dataset.size, w = en.contentRect.width;
    for (const bp of SIZE_BREAKPOINTS[name]) {
      const cls = `lt-${name}-${bp}`, want = w <= bp;
      if (en.target.classList.contains(cls) !== want) { en.target.classList.toggle(cls, want); if (name === 'pm') queueMicrotask(renderDetail); }
    }
  }
});
for (const [sel, name] of [['.panel', 'panel'], ['#view', 'view'], ['.pm', 'pm']]) { const el = $(sel); el.dataset.size = name; sizeObserver.observe(el); }
// Native window behaviour. Drag starts only once the mouse moves, so clicks and double-clicks on drag areas
// still work; double-clicking any drag area zooms (or minimizes, per the macOS setting), like a title bar.
if (window.wails?.flags) window.wails.flags.deferDragToMouseMove = true;
// macOS: report drag areas to the native side so a mouse-down there starts a real window drag (tiling and
// snapping work like a title bar). Controls inside drag areas, menus, dialogs and toasts are never draggable.
const DRAG_AREAS = '#topbar, .switcher, .ph, .statusbar, .side-foot, .side-scroll';
const NO_DRAG = 'button, a, input, select, textarea, label, .tab, .sect, .item, [data-sect], [data-twist], [data-tab], [data-view], [data-proj], [data-scope], [data-cmd], .search';
let lastRegions = '', regionsQueued = false;
function syncDragRegions() {
  if (!window.go?.main?.App?.SetDragRegions || regionsQueued || document.documentElement.classList.contains('resizing')) return;
  regionsQueued = true;
  requestAnimationFrame(() => {
    regionsQueued = false;
    const rect = (el) => { const r = el.getBoundingClientRect(); return [r.left, r.top, r.width, r.height].map(v => Math.round(v * 10) / 10); };
    const visible = (el) => { const r = el.getBoundingClientRect(); return r.width > 0 && r.height > 0; };
    // While a dialog, the palette or the slide-over sidebar is open, clicks must reach the page (to close it)
    const blocked = $('#overlay').classList.contains('open') || $('#keysOverlay').classList.contains('open') || S.sidePeek;
    const drag = blocked ? [] : [...document.querySelectorAll(DRAG_AREAS)].filter(visible).map(rect);
    const no = [];
    if (!blocked) {
      for (const area of document.querySelectorAll(DRAG_AREAS)) for (const el of area.querySelectorAll(NO_DRAG)) if (visible(el)) no.push(rect(el));
      if ($('#menu').classList.contains('open')) no.push(rect($('#menu')));
      for (const t of document.querySelectorAll('.toast, .approval')) no.push(rect(t));
      if (S.sidePeek) no.push(rect($('#side')));
    }
    const key = JSON.stringify([drag, no]);
    if (key === lastRegions) return;
    lastRegions = key;
    try { window.go.main.App.SetDragRegions(drag, no); } catch (_) { /* older app build */ }
  });
}
new MutationObserver(syncDragRegions).observe(document.body, { subtree: true, childList: true, attributes: true, attributeFilter: ['class'] });
addEventListener('resize', syncDragRegions, { passive: true });
document.addEventListener('scroll', syncDragRegions, { capture: true, passive: true });
document.addEventListener('transitionend', syncDragRegions);
document.addEventListener('dblclick', (e) => {
  if (e.target.closest('button, input, select, textarea, a, [data-tab], [data-row], [data-cell]')) return;
  if (getComputedStyle(e.target).getPropertyValue('--wails-draggable').trim() !== 'drag') return;
  window.go?.main?.App?.TitleBarDoubleClick?.();
});
try {
  if (window.go?.main?.App?.VaultState) {
    window.go.main.App.VaultState().then(st => { S.vault = st; render(); }).catch(() => {});
    window.runtime?.EventsOn?.('vault', st => { S.vault = st; render(); });
  }
} catch (_) { /* not in the desktop app */ }
try { window.runtime?.EventsOn?.('menu', (cmd) => command(cmd)); } catch (_) { /* not in the desktop app */ }
// A macOS notification (or its Open logs button) was clicked: open what it's about. The app keeps the press
// until the page takes it, so one that woke a page unloaded to save memory isn't lost with the event.
async function takeNotice() {
  const [kind, ref, action] = (await window.go.main.App.TakeNotice().catch(() => null)) || [];
  if (!kind) return;
  if (action === 'logs') return openNotice('log:' + ref);
  await loadNotices();
  const n = (S.notices?.notices || []).find(x => (ref && x.ref === ref) || (!ref && x.kind === kind));
  if (n) return noticeClicked(n.id);
  openNotice({ agent: 'approval:', share: 'view:projects', update: 'view:settings/updates', problem: 'view:settings/problems', setup: 'view:overview' }[kind] || '');
}
try {
  window.runtime?.EventsOn?.('notice', takeNotice);
  if (window.go?.main?.App?.TakeNotice) takeNotice();
} catch (_) { /* not in the desktop app */ }
// Hidden for a few minutes, the app asks the page to unload itself to free memory; it reloads on the same
// tabs when the window is shown. Never while something is unsaved or in progress.
function unsavedWork() {
  const ed = S.data?.ed;
  return !!((ed && (Object.keys(ed.upd).length || ed.del.size || ed.ins.length)) || Object.keys(S.setDraft || {}).length || S.setSaving
    || $('#overlay').classList.contains('open') || $('#keysOverlay').classList.contains('open') || S.agent.busy || S.data?.busy || S.imp?.running
    || ['downloading', 'installing'].includes(S.upd?.phase));
}
try {
  window.runtime?.EventsOn?.('lifecycle', async (what) => {
    if (what !== 'suspend' || unsavedWork()) return;
    saveUI();
    store.set('resume', { setSec: S.setSec, sql: S.data?.sql || '', agent: S.agent.text || '', at: Date.now() });
    if (await window.go.main.App.PageSuspended().catch(() => false)) location.replace('wails://suspended/suspended.html');
    else store.set('resume', null);
  });
} catch (_) { /* not in the desktop app */ }
applyHash();
window.addEventListener('hashchange', () => { if (applyHash()) { onEnter(cur().view); saveUI(); render(); } });
applyTheme();
render();
onEnter(cur().view);
refresh();
act(loadVersion).then(() => {
  renderSide();
  // Right after an update the app starts on Overview (other tabs stay) and says what changed. Before 1.7.1 there
  // was no lastVersion, so the version last seen in What's new stands in for it once.
  const v = S.version?.version, last = store.get('lastVersion', '') || S.seenVersion;
  if (v && last && last !== v) {
    if (!location.hash && cur().view !== 'overview') { cur().view = 'overview'; cur().sel = null; saveUI(); onEnter('overview'); render(); }
    toast(`Updated to LocalSites ${v}`, 'ok', { label: "What's new", attrs: 'data-menu="whatsnew"' });
  }
  if (v) store.set('lastVersion', v);
});
{ // back from a suspended page: the same settings section, SQL and agent text
  const r = store.get('resume', null);
  if (r && Date.now() - (r.at || 0) < 7 * 864e5) { if (r.setSec) S.setSec = r.setSec; if (r.sql) S.data.sql = r.sql; if (r.agent) S.agent.text = r.agent; }
  store.set('resume', null);
}
loadApps().then(render);
pollApprovals();
act(async () => { await loadUpdate(); pollUpdate(); renderSide(); promptUpdateReady(); });
// Once, in the desktop app: ask whether to check for updates automatically (off until the person says yes)
setTimeout(() => {
  if (!window.go?.main?.App || !S.settings || S.settings.update_asked || $('#updAsk')) return;
  const t = document.createElement('div');
  t.className = 'toast ask'; t.id = 'updAsk'; t.setAttribute('role', 'dialog'); t.setAttribute('aria-label', 'Automatic update checks');
  t.innerHTML = `<span class="c-ic">${icon.sparkles}</span><div><div class="label">Check for updates automatically?</div>
    <div class="note">Once a day LocalSites reads the public list of releases. Nothing about you or your projects is sent.</div>
    <div class="form-row" style="margin-top:8px">${UI.btn('Turn on', { kind: 'primary', attrs: 'data-cmd="updoptin"' })}${UI.btn('Not now', { kind: 'ghost', attrs: 'data-cmd="updoptout"' })}${UI.btn('Settings', { kind: 'ghost', attrs: 'data-menu="whatsnew"' })}</div></div>`;
  $('#toasts').append(t); layoutToasts();
}, 8000);
window.addEventListener('focus', () => pollApprovals());
act(async () => { S.exe = window.go?.main?.App?.Executable ? await window.go.main.App.Executable() : '/path/to/localsites'; render(); });
// Background refresh. The service holds an events.wait request open until something changes, so the page
// refreshes right after a change and otherwise sleeps. A slow fallback (60 s focused, 5 min behind other
// windows) picks up project folders added on disk. Nothing runs while the window is hidden. An older
// service without events.wait gets the previous 5 s / 30 s polling.
let lastPoll = 0, lastSnap = '', stale = false, evVer = 0, watching = false, legacy = false;
const busyUI = () => $('#overlay').classList.contains('open') || $('#keysOverlay').classList.contains('open');
async function refreshAll() {
  if (busyUI()) { stale = true; return; } // a dialog is open: refresh when it closes
  stale = false; lastPoll = Date.now();
  if (document.activeElement?.matches('input,select,textarea') || $('#menu').classList.contains('open')) { await act(() => Promise.all([loadStatus(), loadActivity()])); renderStatus(); stale = true; return; }
  await act(() => Promise.all([loadStatus(), loadSites(), loadActivity(), loadProblems(), loadSetup(), loadNotices()]));
  const snap = JSON.stringify([S.status, S.sites, S.activity[0]?.time, S.prob?.problems?.length, probNew(), S.setup]);
  if (snap !== lastSnap) { lastSnap = snap; render(); } else renderStatus();
  if (legacy) pollApprovals();
}
/* --- Connection Lost: the background service stopped answering; say so and keep trying --- */
let misses = 0;
function offlineMiss() {
  if (++misses < 2) return; // one miss is a restart in progress
  S.offline ||= Date.now(); S.offlineNext = Date.now() + 5000; renderOffline();
}
function offlineBack() {
  if (!misses && !S.offline) return;
  const was = S.offline; misses = 0; S.offline = 0; renderOffline();
  if (was) { toast('Connected to the background service again'); refreshAll(); pollApprovals(); }
}
function renderOffline() {
  let el = $('#offline');
  if (!S.offline) { el?.remove(); return; }
  if (!el) { el = document.createElement('div'); el.id = 'offline'; el.className = 'offline'; el.setAttribute('role', 'status'); $('.panel').prepend(el); }
  el.innerHTML = `${icon.wifiOff}<div><b>LocalSites’ background service isn’t answering.</b> <span class="note">Your projects may be unreachable too. Not answering for <span data-elapsed="${S.offline}">${fmtClock(Date.now() - S.offline)}</span>; trying again in <span data-remain="${new Date(S.offlineNext).toISOString()}">5s</span>.</span></div>
    <span class="spacer"></span><button class="btn sm" data-cmd="reconnect">${icon.refresh}Try now</button>`;
}
async function watchChanges() {
  if (watching || legacy) return;
  watching = true;
  try {
    while (!document.hidden && !unloading) {
      let v;
      try { v = (await bridge.call('events.wait', { since: evVer })).version; }
      catch (e) {
        if (/unknown method/i.test(String(e?.message || e))) { legacy = true; break; }
        offlineMiss(); await new Promise(r => setTimeout(r, 5000)); continue; // service restarting
      }
      offlineBack();
      if (v === evVer || document.hidden) continue;
      evVer = v;
      await new Promise(r => setTimeout(r, 150)); // changes come in bursts: refresh once
      await refreshAll(); pollApprovals();
    }
  } finally { watching = false; }
}
setInterval(() => {
  if (document.hidden) return;
  if (!legacy && !watching) watchChanges();
  const every = legacy ? (document.hasFocus() ? 5000 : 30000) : (document.hasFocus() ? 60000 : 300000);
  if ((stale && !busyUI() && !document.activeElement?.matches('input,select,textarea') && !$('#menu').classList.contains('open')) || Date.now() - lastPoll >= every - 100) refreshAll();
}, 1000);
document.addEventListener('visibilitychange', () => { if (!document.hidden) { lastPoll = 0; watchChanges(); } });
window.addEventListener('focus', () => { lastPoll = 0; act(async () => { const was = updPending(); await loadUpdate(); pollUpdate(); if (was !== updPending()) renderSide(); promptUpdateReady(); }); });
// While the window is being resized (zoom, full screen, dragging an edge) the native animation drives the size:
// switch CSS transitions off so the layout follows it frame by frame instead of easing behind it.
let resizeT = 0;
addEventListener('resize', () => {
  const root = document.documentElement;
  if (!root.classList.contains('resizing')) root.classList.add('resizing');
  clearTimeout(resizeT); resizeT = setTimeout(() => { root.classList.remove('resizing'); syncDragRegions(); }, 160);
  if (!narrowWin() && S.sidePeek) { S.sidePeek = false; $('#body').classList.remove('peek'); }
}, { passive: true });
setInterval(() => { if (!document.hidden && cur().view === 'logs' && S.logAuto) loadLog(false); }, 2000);
setInterval(() => { if (!document.hidden && cur().view === 'overview') loadUptime(); }, 5 * 60000); // samples arrive once a minute

// Read-only hook for automated UI tests (does not touch window.go / window.runtime).
Object.defineProperty(window, '__localsites', { value: Object.freeze({ state: () => S, commands: () => commands().map(c => c.label) }) });
})();
