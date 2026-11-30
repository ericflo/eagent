/* eagent web UI — vanilla JS, no build step.
   The same file draws the local page (index.html), and, inlined into a
   portable session archive, the saved session there (window.EagentArchive
   set: no server, no storage, read only). */
(() => {
'use strict';
const ARCHIVE = window.EagentArchive || null;
const now = () => ARCHIVE ? ARCHIVE.now() : Date.now();

// ---- tiny helpers ---------------------------------------------------------
const $ = (sel, el = document) => el.querySelector(sel);
// Icons are drawn as inline SVG: a portable page may fetch nothing, not
// even a data: image. A plain string is a 24-unit stroked path.
const ICONS = {
  mark: {box: '0 0 40 40', fill: true, d: 'M6 4h30l-5 7H13v5h18l-5 7H13v5h23l-5 7H6z'},
  search: 'M11 4a7 7 0 1 0 0 14a7 7 0 0 0 0-14z M20 20l-3.8-3.8',
  gear: 'M4 7h9 M17 7h3 M4 17h3 M11 17h9 M15 4.5v5 M9 14.5v5',
  bell: 'M6 9a6 6 0 0 1 12 0c0 6 2.5 7.5 2.5 7.5h-17S6 15 6 9z M10 20a2 2 0 0 0 4 0',
  belloff: 'M6 9a6 6 0 0 1 9.5-4.9 M18 9c0 6 2.5 7.5 2.5 7.5H9 M5.2 13.5c-.6 2-1.7 3-1.7 3H6 M10 20a2 2 0 0 0 4 0 M4 3l16 18',
  sun: 'M12 8a4 4 0 1 0 0 8a4 4 0 0 0 0-8z M12 2v2 M12 20v2 M4.9 4.9l1.4 1.4 M17.7 17.7l1.4 1.4 M2 12h2 M20 12h2 M4.9 19.1l1.4-1.4 M17.7 6.3l1.4-1.4',
  moon: 'M20 14.5A8 8 0 0 1 9.5 4a8 8 0 1 0 10.5 10.5z',
  auto: 'M12 3a9 9 0 1 0 0 18a9 9 0 0 0 0-18z M12 3v18 M12 8h7.9 M12 12h9 M12 16h7.9',
  keys: 'M3 7h18v10H3z M7 11h.01 M11 11h.01 M15 11h.01 M8 14h8',
  back: 'M15 5l-7 7l7 7',
  down: 'M6 9l6 6l6-6',
  arrowdown: 'M12 5v14 M6 13l6 6l6-6',
  terminal: 'M4 5h16v14H4z M8 10l3 2.5L8 15 M13 15h3',
  x: 'M6 6l12 12 M18 6L6 18',
  clip: 'M20 11.5l-8.2 8.2a5 5 0 0 1-7-7l8.5-8.5a3.3 3.3 0 0 1 4.7 4.7l-8.5 8.5a1.7 1.7 0 0 1-2.4-2.4l7.8-7.8',
  folder: 'M3 7a1 1 0 0 1 1-1h5l2 2h8a1 1 0 0 1 1 1v9a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1z',
  plus: 'M12 5v14 M5 12h14',
  reload: 'M21 12a9 9 0 1 1-2.64-6.36 M21 3v6h-6',
};
function icon(name) {
  const def = ICONS[name] || ''; const spec = typeof def === 'string' ? {box: '0 0 24 24', d: def} : def;
  const NS = 'http://www.w3.org/2000/svg';
  const el = document.createElementNS(NS, 'svg'); el.setAttribute('viewBox', spec.box); el.setAttribute('aria-hidden', 'true');
  const p = document.createElementNS(NS, 'path'); p.setAttribute('d', spec.d); el.append(p);
  const wrap = document.createElement('span'); wrap.className = 'ic' + (spec.fill ? ' fill' : ''); wrap.append(el);
  return wrap;
}
// h builds an element. class, html and on* are what they say; ic puts an
// icon first; everything else is an attribute.
function h(tag, attrs, ...children) {
  const el = document.createElement(tag);
  if (attrs) for (const [k, v] of Object.entries(attrs)) {
    if (k === 'class') el.className = v;
    else if (k === 'html') el.innerHTML = v;
    else if (k === 'ic') { if (v) el.append(icon(v)); }
    else if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else if (v !== null && v !== undefined && v !== false) el.setAttribute(k, v === true ? '' : v);
  }
  for (const c of children.flat()) if (c !== null && c !== undefined && c !== false) el.append(c.nodeType ? c : document.createTextNode(String(c)));
  return el;
}
function svg(tag, attrs, ...children) {
  const el = document.createElementNS('http://www.w3.org/2000/svg', tag);
  if (attrs) for (const [k, v] of Object.entries(attrs)) { if (k.startsWith('on')) el.addEventListener(k.slice(2), v); else el.setAttribute(k, v); }
  for (const c of children.flat()) if (c !== null && c !== undefined && c !== false) el.append(c.nodeType ? c : document.createTextNode(String(c)));
  return el;
}
const esc = s => String(s ?? '').replace(/[&<>"]/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;'}[c]));
// fmtTime is a time of day: to the minute in the chat (short), to the second elsewhere.
const fmtTime = (ts, short) => { const d = new Date(ts); return isNaN(d) ? '' : d.toLocaleTimeString([], short ? {hour:'2-digit', minute:'2-digit', hour12: false} : {hour:'2-digit', minute:'2-digit', second:'2-digit', hour12: false}); };
const rel = (ts, start) => { const ms = new Date(ts) - start; if (isNaN(ms)) return ''; const s = Math.max(0, ms) / 1000; const m = Math.floor(s / 60); return m >= 60 ? `+${Math.floor(m/60)}:${String(m%60).padStart(2,'0')}:${String(Math.floor(s%60)).padStart(2,'0')}` : `+${m}:${(s%60).toFixed(1).padStart(4,'0')}`; };
const fmtDate = ts => { const d = new Date(ts); return isNaN(d) ? '' : d.toLocaleString([], {month:'short', day:'numeric', hour:'2-digit', minute:'2-digit'}); };
const k = n => n >= 1e6 ? (n/1e6).toFixed(1)+'M' : n >= 1000 ? (n/1000).toFixed(1)+'k' : String(n ?? 0);
const dur = ms => (ms = Math.round(ms)) >= 3600000 ? `${Math.floor(ms/3600000)}h${Math.round((ms%3600000)/60000)}m` : ms >= 60000 ? `${Math.floor(ms/60000)}m${Math.round((ms%60000)/1000)}s` : ms >= 1000 ? (ms/1000).toFixed(1)+'s' : `${ms}ms`;
const money = usd => usd >= 1 ? '$' + usd.toFixed(2) : usd >= 0.01 ? '$' + usd.toFixed(2) : usd > 0 ? '<$0.01' : '$0';
const when = ts => { const d = ts ? new Date(ts) : null; return d && !isNaN(d) && d.getFullYear() > 1 ? d : null; };
const clip = (s, n) => { s = String(s ?? '').replace(/\s+/g, ' ').trim(); return s.length > n ? s.slice(0, n-1) + '…' : s; };
const dayKey = ts => { const d = new Date(ts); return isNaN(d) ? '' : `${d.getFullYear()}-${d.getMonth()}-${d.getDate()}`; };
// dayName is a day as people say it: Today, Yesterday, a weekday within the week, else the date.
function dayName(ts) {
  const d = new Date(ts); if (isNaN(d)) return '';
  const start = x => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
  const days = Math.round((start(new Date(now())) - start(d)) / 86400000);
  if (days === 0) return 'Today';
  if (days === 1) return 'Yesterday';
  if (days > 1 && days < 7) return d.toLocaleDateString([], {weekday: 'long'});
  return d.toLocaleDateString([], d.getFullYear() === new Date(now()).getFullYear() ? {month: 'short', day: 'numeric'} : {month: 'short', day: 'numeric', year: 'numeric'});
}
// ago is how long since ts, in a word.
function ago(ts) {
  const d = when(ts); if (!d) return '';
  const s = Math.max(0, (now() - d.getTime()) / 1000);
  if (s < 60) return 'now';
  if (s < 3600) return Math.floor(s / 60) + 'm';
  if (s < 86400) return Math.floor(s / 3600) + 'h';
  if (s < 7 * 86400) return Math.floor(s / 86400) + 'd';
  return d.toLocaleDateString([], {month: 'short', day: 'numeric'});
}
const TOKEN = document.querySelector('meta[name="eagent-token"]')?.content || '';
// Client capability handshake (v1): describe what context this browser can
// supply. Gathered once, sent as `client` with every message and answer;
// no new endpoints. Everything is guarded so a missing API never breaks send.
let clientCapsCache = null;
function clientCaps() {
  if (clientCapsCache) return clientCapsCache;
  const caps = {source: 'web', supplies: ['tz', 'locale', 'screen']};
  try {
    const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
    if (tz) caps.timezone = tz;
    if (navigator.language) caps.locale = navigator.language;
    if (window.screen && screen.width > 0 && screen.height > 0) caps.screen = screen.width + 'x' + screen.height;
    caps.device = (navigator.userAgentData && navigator.userAgentData.mobile) ? 'phone' : 'desktop';
  } catch (e) { /* keep the base capsule */ }
  clientCapsCache = caps;
  return caps;
}
async function api(path, opts) {
  if (ARCHIVE) throw new Error('This saved session is read only.');
  const headers = {'Content-Type': 'application/json'};
  if (opts && opts.method && opts.method !== 'GET') headers['X-Eagent-Token'] = TOKEN;
  const r = await fetch(path, Object.assign({headers}, opts));
  const body = await r.json().catch(() => ({}));
  if (!r.ok) { const err = new Error(body.error || r.statusText); err.status = r.status; err.body = body; throw err; }
  return body;
}
const toastHost = () => $('#toasts') || document.body;
function toast(text, kind) {
  const t = h('div', {class: 'toast ' + (kind || ''), role: kind === 'bad' ? 'alert' : 'status'}, text);
  toastHost().append(t);
  setTimeout(() => t.classList.add('show'), 10);
  setTimeout(() => { t.classList.remove('show'); setTimeout(() => t.remove(), 300); }, kind === 'bad' ? 5200 : 3200);
}

// ---- markdown ---------------------------------------------------------------
// What agents write: fences, headings, lists (nested), quotes, tables,
// rules, links, code, bold and italic. Everything is escaped first; the only
// markup that comes out is what is built here, and a link goes only to
// http(s) or mailto.
function md(text) {
  const lines = String(text ?? '').replace(/[\u0001\u0002]/g, '').replace(/\r\n?/g, '\n').split('\n');
  const out = []; let i = 0;
  const indent = l => l.match(/^\s*/)[0].replace(/\t/g, '    ').length;
  const isList = l => /^\s*([-*+]|\d+[.)])\s+\S/.test(l);
  const isFence = l => /^\s*(```|~~~)/.test(l);
  const isRule = l => /^\s*([-*_])(\s*\1){2,}\s*$/.test(l);
  const isHead = l => /^#{1,6}\s+\S/.test(l);
  const isQuote = l => /^\s*>/.test(l);
  const cells = l => l.trim().replace(/^\|/, '').replace(/\|$/, '').split(/(?<!\\)\|/).map(c => c.trim().replace(/\\\|/g, '|'));
  const isTable = n => /^\s*\|.*\|\s*$/.test(lines[n] || '') && /^\s*\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)*\|?\s*$/.test(lines[n + 1] || '') && (lines[n + 1] || '').includes('|');
  const blockStart = n => isFence(lines[n]) || isList(lines[n]) || isHead(lines[n]) || isQuote(lines[n]) || isRule(lines[n]) || isTable(n);
  function inline(s) {
    const stash = [];
    const keep = html => '\u0001' + (stash.push(html) - 1) + '\u0002';
    const fmt = t => t
      .replace(/\*\*([^*\n]+?)\*\*/g, '<strong>$1</strong>')
      .replace(/(^|[^*\w\\])\*([^*\s](?:[^*\n]*?[^*\s])?)\*(?![*\w])/g, '$1<em>$2</em>')
      .replace(/(^|[^\w\\])_([^_\s](?:[^_\n]*?[^_\s])?)_(?!\w)/g, '$1<em>$2</em>')
      .replace(/~~([^~\n]+?)~~/g, '<del>$1</del>');
    const link = (url, label) => keep(`<a href="${esc(url)}" target="_blank" rel="noopener noreferrer">${label}</a>`);
    s = String(s).replace(/`([^`\n]+)`/g, (_, c) => keep(`<code class="inline">${esc(c)}</code>`));
    s = s.replace(/!?\[([^\]\n]+)\]\(([^)\s]+)(?:\s+"[^"\n]*")?\)/g, (m, label, url) => /^(https?:\/\/|mailto:)/i.test(url) ? link(url, fmt(esc(label))) : m);
    s = s.replace(/\bhttps?:\/\/[^\s<>"'`\u0001\u0002]+/g, m => {
      let url = m, tail = '';
      for (;;) { const c = url.slice(-1); if (/[.,;:!?*_'\]]/.test(c) || (c === ')' && !url.includes('('))) { tail = c + tail; url = url.slice(0, -1); } else break; }
      return link(url, esc(url)) + tail;
    });
    const restore = t => t.replace(/\u0001(\d+)\u0002/g, (_, n) => restore(stash[+n] || ''));
    return restore(fmt(esc(s)));
  }
  function list() {
    const base = indent(lines[i]); const ordered = /^\s*\d+[.)]\s/.test(lines[i]);
    const first = ordered ? parseInt(lines[i].trim(), 10) : 1;
    const items = [];
    while (i < lines.length) {
      const l = lines[i];
      if (!l.trim()) {
        let j = i + 1; while (j < lines.length && !lines[j].trim()) j++;
        if (j < lines.length && isList(lines[j]) && indent(lines[j]) >= base) { i = j; continue; }
        break;
      }
      if (isList(l)) {
        const ind = indent(l);
        if (ind < base) break;
        if (ind > base + 1) { items[items.length - 1].sub += list(); continue; }
        if (/^\s*\d+[.)]\s/.test(l) !== ordered) break;
        items.push({text: [l.replace(/^\s*([-*+]|\d+[.)])\s+/, '')], sub: ''}); i++; continue;
      }
      if (indent(l) > base && !isFence(l)) { items[items.length - 1].text.push(l.trim()); i++; continue; }
      break;
    }
    const body = items.map(it => {
      let t = it.text.join('\n'), box = '';
      const task = t.match(/^\[([ xX])\]\s+/);
      if (task) { box = `<span class="task">${task[1] === ' ' ? '☐' : '☑'}</span> `; t = t.slice(task[0].length); }
      return `<li>${box}${inline(t).replace(/\n/g, '<br>')}${it.sub}</li>`;
    }).join('');
    return ordered ? `<ol${first > 1 ? ` start="${first}"` : ''}>${body}</ol>` : `<ul>${body}</ul>`;
  }
  while (i < lines.length) {
    const l = lines[i];
    if (isFence(l)) {
      const mark = l.trim().slice(0, 3); const lang = l.trim().slice(3).trim().split(/\s+/)[0] || '';
      const buf = []; i++;
      while (i < lines.length && !lines[i].trim().startsWith(mark)) buf.push(lines[i++]);
      i++;
      out.push(`<pre class="code">${lang ? `<span class="lang">${esc(clip(lang, 20))}</span>` : ''}<button class="copy" data-copy type="button">Copy</button><code>${esc(buf.join('\n'))}</code></pre>`);
      continue;
    }
    if (!l.trim()) { i++; continue; }
    if (isRule(l)) { out.push('<hr>'); i++; continue; }
    if (isHead(l)) { const n = Math.min(l.match(/^#+/)[0].length + 1, 5); out.push(`<h${n}>${inline(l.replace(/^#+\s+/, '').replace(/\s+#+\s*$/, ''))}</h${n}>`); i++; continue; }
    if (isQuote(l)) { const buf = []; while (i < lines.length && isQuote(lines[i])) buf.push(lines[i++].replace(/^\s*>\s?/, '')); out.push(`<blockquote>${md(buf.join('\n'))}</blockquote>`); continue; }
    if (isTable(i)) {
      const head = cells(lines[i]); i += 2; const rows = [];
      while (i < lines.length && /^\s*\|.*\|\s*$/.test(lines[i])) rows.push(cells(lines[i++]));
      out.push(`<div class="tablewrap"><table><thead><tr>${head.map(c => `<th>${inline(c)}</th>`).join('')}</tr></thead><tbody>${rows.map(r => `<tr>${head.map((_, n) => `<td>${inline(r[n] ?? '')}</td>`).join('')}</tr>`).join('')}</tbody></table></div>`);
      continue;
    }
    if (isList(l)) { out.push(list()); continue; }
    const para = [lines[i++]];
    while (i < lines.length && lines[i].trim() && !blockStart(i)) para.push(lines[i++]);
    out.push(`<p>${para.map(inline).join('<br>')}</p>`);
  }
  return out.join('');
}
function copyText(text, done) {
  const ok = () => done && done();
  if (navigator.clipboard && navigator.clipboard.writeText) { navigator.clipboard.writeText(text).then(ok, () => {}); return; }
  try { const ta = h('textarea', {style: 'position:fixed;opacity:0'}, text); document.body.append(ta); ta.select(); document.execCommand('copy'); ta.remove(); ok(); } catch (e) {}
}
document.addEventListener('click', e => {
  const b = e.target.closest && e.target.closest('[data-copy]'); if (!b) return;
  const code = b.parentElement.querySelector('code') || b.parentElement;
  copyText(code.textContent, () => { b.textContent = 'Copied'; setTimeout(() => b.textContent = 'Copy', 1200); });
});

// ---- state ------------------------------------------------------------------
function stored(key) { try { return localStorage.getItem(key); } catch (e) { return null; } }
function store(key, value) { try { if (value === null) localStorage.removeItem(key); else localStorage.setItem(key, value); } catch (e) {} }
const S = { gen: 0, open: new Set(), closed: new Set(), sessions: [], sid: null, tab: 'chat', detail: null, events: [], lastSeq: 0, es: null, queued: [], queuedSeq: 0, drafts: {}, showActivity: !ARCHIVE && stored('eagent.activity') === '1', showLegacyActivity: ARCHIVE || stored('eagent.activity.legacy') !== '0', filters: new Set(), search: '', q: '', unfold: 0, newDraft: '', listKey: '', chatFrom: 0, hasActivity: !!ARCHIVE, lastTitle: '', usage: null, tl: null, tlActors: null, order: stored('eagent.timeline.order') === 'desc' ? 'desc' : 'asc', loading: null };

let lastHash = location.hash;
function route() {
  if (ARCHIVE) return;
  if (window.EagentConfig && lastHash.startsWith('#/config') && !location.hash.startsWith('#/config') && window.EagentConfig.dirty()) {
    // Stay on the editor while the reader decides: the answer comes later.
    const target = location.hash;
    history.replaceState(null, '', lastHash);
    confirm('You have unsaved configuration changes. Leave and lose them?', {ok: 'Leave', danger: true}).then(yes => { if (!yes) return; window.EagentConfig.reset(); location.hash = target; });
    return;
  }
  if (window.EagentSessionSettings && /\/settings\/?$/.test(lastHash) && location.hash !== lastHash && window.EagentSessionSettings.dirty()) {
    const target = location.hash;
    history.replaceState(null, '', lastHash);
    confirm('You have unsaved live session settings changes. Leave and lose them?', {ok: 'Leave', danger: true}).then(yes => { if (!yes) return; window.EagentSessionSettings.reset(); location.hash = target; });
    return;
  }
  lastHash = location.hash;
  const hash = location.hash.replace(/^#\/?/, '');
  const parts = hash.split('/').filter(Boolean);
  if (parts[0] === 'config') { S.sid = null; S.tab = 'config'; }
  else if (parts[0] === 's' && parts[1]) { if (S.sid !== parts[1]) { S.open.clear(); S.closed.clear(); window.EagentSessionSettings?.reset(); } S.sid = parts[1]; S.tab = TABS.includes(parts[2]) ? parts[2] : 'chat'; }
  else { S.sid = null; S.tab = parts[0] === 'new' ? 'new' : 'home'; }
  render();
}
window.addEventListener('hashchange', route);

// ---- sessions list -----------------------------------------------------------
const STATE_WORD = {running: 'Working', idle: 'Waiting for you', 'awaiting-input': 'Needs you', done: 'Done', quit: 'Ended', interrupted: 'Interrupted', error: 'Error'};
const stateWord = s => STATE_WORD[s] || s || '';
const sessionName = (s, n) => s.title ? clip(s.title, n) : (s.first_message ? clip(s.first_message, n) : 'New session');
async function loadSessions() {
  try { S.sessions = await api('/api/sessions'); } catch (e) { S.sessions = []; }
  renderSessions();
  if (S.tab === 'home' || S.tab === 'new') renderHomeCards();
}
function sessionRow(s) {
  const meta = [];
  if (s.duration_s > 30) meta.push(dur(s.duration_s * 1000));
  if (s.priced && s.cost_usd > 0) meta.push(money(s.cost_usd)); else if (s.tokens) meta.push(k(s.tokens) + ' tok');
  const desc = s.description || (s.title && s.first_message ? clip(s.first_message, 160) : '');
  return h('li', {class: `srow s-${s.status}` + (s.id === S.sid ? ' active' : '') + (s.id === S.loading ? ' loading' : '')},
    h('a', {href: `#/s/${s.id}/chat`, title: s.description || s.first_message || ''},
      h('div', {class: 'srow-top'}, h('span', {class: 'title'}, sessionName(s, 80)), h('span', {class: 'when', title: fmtDate(s.modified || s.started)}, ago(s.modified || s.started))),
      desc ? h('div', {class: 'desc'}, desc) : null,
      h('div', {class: 'foot'}, h('span', {class: 'state ' + s.status}, h('i', {class: 'd'}), stateWord(s.status)), h('span', {class: 'meta'}, meta.join(' · ')))));
}
function renderSessions() {
  const ul = $('#sessions'); if (!ul) return;
  const q = S.q.trim().toLowerCase();
  const list = q ? S.sessions.filter(s => [s.title, s.description, s.first_message, s.id, s.config, stateWord(s.status)].join(' ').toLowerCase().includes(q)) : S.sessions;
  // Drawn again only when what it shows changed: a list that is rebuilt
  // every few seconds loses the row under the pointer.
  const key = JSON.stringify([q, S.sid, S.loading, dayKey(now()), list.map(s => [s.id, s.status, s.alive, s.title, s.description, s.tokens, s.cost_usd, s.duration_s, ago(s.modified || s.started)])]);
  if (key === S.listKey && ul.children.length) return;
  S.listKey = key;
  const asking = S.sessions.some(s => s.alive && s.status === 'awaiting-input');
  setFavicon(asking);
  if (!list.length) { ul.replaceChildren(h('li', {class: 'empty'}, q ? `No session matches “${S.q.trim()}”.` : 'No sessions yet. Start one and it shows up here.')); return; }
  const rows = [];
  const live = list.filter(s => s.alive);
  if (live.length) rows.push(h('li', {class: 'day'}, 'Active', h('span', {class: 'n'}, live.length)), ...live.map(sessionRow));
  let lastDay = '';
  for (const s of list) {
    if (s.alive) continue;
    const day = dayName(s.started);
    if (day !== lastDay) { rows.push(h('li', {class: 'day'}, day)); lastDay = day; }
    rows.push(sessionRow(s));
  }
  const y = ul.scrollTop;
  ul.replaceChildren(...rows);
  ul.scrollTop = y;
}
// The tab's icon turns orange while a session waits on an answer.
let faviconAsking = null;
function setFavicon(asking) {
  if (ARCHIVE || asking === faviconAsking) return;
  faviconAsking = asking;
  const link = $('#favicon'); if (!link) return;
  const [bg, fg] = asking ? ['%23f08050', '%23171512'] : ['%23d1ddbf', '%233f5a2a'];
  link.href = `data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 64 64'%3E%3Crect width='64' height='64' rx='16' fill='${bg}'/%3E%3Cpath d='M18 16h31l-5 7H25v5h18l-5 7H25v5h24l-5 7H18z' fill='${fg}'/%3E%3C/svg%3E`;
}

// ---- session view ---------------------------------------------------------
// What the chat draws of a log. CHAT_CORE is drawn (or looked up: a
// receipt's send) whatever is switched on, CHAT_ACTIVITY only with "show
// activity". The server names the same two lists (eventsview.go) and sends
// only these: a long session's log is nearly all eagent's own calls and
// what its tools answered, which the chat never shows.
const CHAT_CORE = new Set('user.message user.answer user.dismiss narrator.message narrator.question phone.thread thread.title cwd.change session.start session.resume session.end subsession.start relay.start relay.end relay.turn relay.send relay.moved relay.delivered relay.state relay.limit relay.autopilot inbox.taken error'.split(' '));
const CHAT_ACTIVITY = new Set('route dossier schedule.create schedule.fire schedule.cancel tool.result relay.progress harness.message note task.create task.start task.end yield proc.start proc.exit narrator.trim'.split(' '));
const chatURL = (id, activity) => `/api/sessions/${id}/events?view=chat` + (activity ? '&activity=1' : '');
// NAMED holds the thread.title events that gave the session a new name.
const NAMED = new WeakSet();
function markTitles(evs, last) {
  for (const e of evs) if (e.type === 'thread.title' && e.data && e.data.title) { if (e.data.title !== last) NAMED.add(e); last = e.data.title; }
  return last;
}
async function openSession(id) {
  closeStream();
  S.events = []; S.detail = null; S.lastSeq = 0; S.usage = null; S.tl = null; S.tlActors = null;
  const gen = ++S.gen; // a later click wins: an older load must not publish its state
  // The row says at once that the click took; a long log takes a moment to read.
  S.loading = id; renderSessions();
  const slow = setTimeout(() => {
    if (S.gen !== gen || S.sid !== id) return;
    const known = S.sessions.find(x => x.id === id);
    $('#main').replaceChildren(h('div', {class: 'opening'}, h('div', {class: 'working'}, h('span', {class: 'dots'}, h('i'), h('i'), h('i'))), h('p', null, 'Opening ' + (known ? sessionName(known, 80) : 'the session') + '…')));
  }, 250);
  let detail, page;
  try {
    // Whether activity shows depends on the session's age, which the list
    // knows: then both are asked for at once.
    const known = S.sessions.find(x => x.id === id);
    let activity = known ? (known.legacy ? S.showLegacyActivity : S.showActivity) : null;
    if (activity === null) { detail = await api(`/api/sessions/${id}`); activity = detail.legacy ? S.showLegacyActivity : S.showActivity; page = await api(chatURL(id, activity)); }
    else [detail, page] = await Promise.all([api(`/api/sessions/${id}`), api(chatURL(id, activity))]);
    if ((detail.legacy ? S.showLegacyActivity : S.showActivity) !== activity) { activity = !activity; page = await api(chatURL(id, activity)); }
    S.hasActivity = activity;
  } catch (e) {
    clearTimeout(slow);
    if (S.gen !== gen) return;
    S.loading = null; renderSessions();
    $('#main').replaceChildren(h('div', {class: 'empty'}, h('h2', null, 'Could not load session'), h('p', null, e.message), h('p', null, h('a', {class: 'btn', href: '#/'}, 'Back to sessions'))));
    return;
  }
  clearTimeout(slow);
  if (S.gen !== gen || S.sid !== id) { if (S.loading === id) { S.loading = null; renderSessions(); } return; }
  S.detail = detail; S.events = page.events;
  S.lastTitle = markTitles(S.events, '');
  S.lastSeq = page.last_seq;
  S.loading = null; renderSessions();
  renderSessionShell();
  renderTab();
  renderLive();
  openStream(id, S.lastSeq);
}
function closeStream() { if (S.es) { S.es.close(); S.es = null; } }
function openStream(id, after) {
  closeStream(); // never two streams: the old one would keep a server goroutine busy for the life of the tab
  const es = new EventSource(`/api/sessions/${id}/stream?after=${after}`);
  S.es = es;
  es.addEventListener('append', e => {
    const ev = JSON.parse(e.data);
    if (S.sid !== id || ev.seq <= S.lastSeq) return; // reconnects replay; ignore what we have
    S.lastSeq = ev.seq;
    onEvent(ev);
  });
  es.addEventListener('status', e => {
    if (S.sid !== id) return;
    const before = S.detail;
    S.detail = JSON.parse(e.data);
    renderLive();
    renderTools();
    // Rebuild the Usage tab only when something it shows changed; open
    // panels survive either way.
    if (S.tab === 'usage' && usageDigest(S.detail) !== usageDigest(before)) renderTab();
    if (S.tab === 'settings' && (!before || before.alive !== S.detail.alive || before.hosted !== S.detail.hosted)) window.EagentSessionSettings?.refresh();
    renderAgents();
    updateComposer();
    if (S.detail.question && !(before && before.question)) notify('eagent has a question for you');
    const s = S.sessions.find(x => x.id === id);
    if (s && (s.status !== S.detail.status || s.alive !== S.detail.alive || s.title !== S.detail.title || s.description !== S.detail.description)) { s.status = S.detail.status; s.alive = S.detail.alive; s.title = S.detail.title; s.description = S.detail.description; renderSessions(); }
  });
  es.onerror = () => { /* the browser reconnects */ };
}
function onEvent(ev) {
  // Kept only where it is drawn: a tab left open on a busy session would
  // otherwise gather every call eagent makes.
  const chat = CHAT_CORE.has(ev.type) || (S.hasActivity && CHAT_ACTIVITY.has(ev.type));
  if (chat) { S.events.push(ev); S.lastTitle = markTitles([ev], S.lastTitle); }
  const slim = usageSlim(ev);
  if (slim && S.usage && S.usage.sid === S.sid) (S.usage.events || S.usage.pending).push(slim);
  if (S.tab === 'chat' && (ev.type === 'user.answer' || ev.type === 'user.dismiss')) closeQuestionCard(ev.data && ev.data.question_id);
  takeQueued(ev);
  if (S.tab === 'chat' && chat) {
    if (ev.type === 'relay.turn') S.unfold = ev.seq; // a report that just came in is shown whole
    const node = chatNode(ev);
    const sc = $('.chat .scroll'), col = $('.chat .col');
    if (node && sc && col) {
      const w = $('#working');
      const put = n => { if (w) col.insertBefore(n, w); else col.append(n); };
      const day = dayKey(ev.ts);
      if (col.dataset.day && day && col.dataset.day !== day) put(h('div', {class: 'daysep'}, dayName(ev.ts)));
      if (day) col.dataset.day = day;
      put(node);
      // stickChat keeps the reader at the latest as the column grows; with
      // no way to watch it grow, it is done here.
      if (S.atBottom && !window.ResizeObserver) sc.scrollTop = sc.scrollHeight;
    }
  }
  else if (S.tab === 'timeline') tlLive(ev);
  else if (S.tab === 'settings' && ['settings.changed', 'settings.runtime_started', 'route', 'relay.start', 'relay.end', 'session.resume', 'session.end'].includes(ev.type)) window.EagentSessionSettings?.refresh();
  if (ev.type === 'narrator.message' && document.hidden) notify('eagent: ' + clip(ev.data.text, 80));
}
// closeQuestionCard redraws a question's card once it is answered or
// dismissed, so its options can no longer be picked.
function closeQuestionCard(qid) {
  if (!qid) return;
  const q = S.events.find(e => e.type === 'narrator.question' && e.data && e.data.id === qid);
  const old = q && [...document.querySelectorAll('#pane [data-qid]')].find(n => n.dataset.qid === qid);
  const node = old && chatNode(q);
  if (node) old.replaceWith(node);
}
// Notifications are asked for by the bell, never by a stray click, and are
// the reader's to turn off again.
const notifyOn = () => 'Notification' in window && Notification.permission === 'granted' && stored('eagent.notify') !== '0';
function notify(text) {
  if (!notifyOn()) return;
  try { new Notification(text, {tag: 'eagent'}); } catch (e) {}
}

// eagentModel is the model eagent ran on: the one loop's, or in an old
// session the orchestrator's.
const eagentModel = d => (d.models || {}).eagent || (d.models || {}).orchestrator || '';
const shortModel = m => String(m || '').split('/').pop();
const TABS = ARCHIVE ? ['chat', 'usage', 'timeline'] : ['chat', 'usage', 'timeline', 'settings'];
function renderSessionShell() {
  const d = S.detail;
  const tabs = TABS.map((t, i) => h('a', {href: `#/s/${S.sid}/${t}`, class: S.tab === t ? 'active' : '', title: `shortcut: ${i+1}`}, t[0].toUpperCase() + t.slice(1)));
  $('#main').replaceChildren(
    h('div', {class: 'session-head'},
      h('a', {class: 'btn icon-btn back', href: '#/', title: 'All sessions', 'aria-label': 'All sessions', ic: 'back'}),
      h('div', {class: 'sh-text'},
        h('div', {class: 'session-title', id: 'session-title'}, sessionName(d, 120)),
        h('div', {class: 'session-desc', id: 'session-desc', style: d.description ? '' : 'display:none'}, d.description || ''),
        h('div', {class: 'sh-line'}, h('div', {class: 'live', id: 'live'}), h('div', {class: 'agents', id: 'agents'})))),
    h('div', {class: 'tabs'}, ...tabs, h('span', {class: 'spacer'}), sessionTools(d)),
    h('div', {class: 'pane', id: 'pane'}));
  renderAgents();
}
async function reloadSession(sid, opts = {}) {
  if (opts.confirm) {
    const ok = await confirm('Reload this session with the saved project configuration? Its coding agent keeps running.', {ok: 'Reload'});
    if (!ok) return false;
  }
  const btn = opts.button || null;
  const origText = btn ? btn.textContent : '';
  if (btn) { btn.disabled = true; btn.classList.add('busy'); btn.replaceChildren(icon('reload'), 'Reloading…'); }
  try {
    const body = opts.useProject ? {use_project: true} : {};
    await api(`/api/sessions/${encodeURIComponent(sid)}/reload`, {method: 'POST', body: JSON.stringify(body)});
    toast('Session reloaded');
    if (S.sid === sid) {
      try {
        S.detail = await api(`/api/sessions/${encodeURIComponent(sid)}`);
        renderLive(); renderTools(); renderAgents(); updateComposer();
      } catch {}
    }
    await loadSessions();
    if (S.sid === sid && S.tab === 'settings') window.EagentSessionSettings?.refresh({force: true, freshCatalog: true});
    return true;
  } catch (e) {
    toast(e.message, 'bad');
    return false;
  } finally {
    if (btn) { btn.disabled = false; btn.classList.remove('busy'); btn.replaceChildren(icon('reload'), origText || 'Reload'); }
  }
}
// sessionTools is the toolbar beside the tabs: what the session runs on,
// what it has cost, Reload (for hosted sessions), and Stop or Resume. The
// buttons are made once and only relabelled or hidden (renderTools), so a
// click never lands on a button that is being swapped out; what it does is
// decided when it is clicked. It is the button of the session it was built
// for, and stays on the page past a click on another session until that one
// has loaded: it acts on its own session, and while the page's state is not
// that session's it does what its label says.
function sessionTools(d) {
  const sid = S.sid;
  const reload = ARCHIVE ? null : h('button', {id: 'session-reload', class: 'reload' + (d.alive && d.hosted ? '' : ' hidden'), ic: 'reload', title: 'Reload eagent with the saved project configuration without stopping its coding agent', onclick: async () => {
    await reloadSession(sid, {confirm: true, button: reload});
  }}, 'Reload');
  const act = ARCHIVE ? null : h('button', {id: 'session-act', class: d.alive ? 'stop' : 'resume', onclick: async () => {
    const alive = S.sid === sid && S.detail ? S.detail.alive : act.textContent === 'Stop';
    if (alive) { if (await confirm('Stop this session and its agent? It can be resumed later.', {ok: 'Stop'})) { try { await api(`/api/sessions/${sid}/stop`, {method: 'POST', body: '{}'}); } catch (e) { toast(e.message, 'bad'); } } return; }
    try { await api(`/api/sessions/${sid}/resume`, {method: 'POST', body: '{}'}); toast('resuming'); } catch (e) { toast(e.message, 'bad'); }
  }}, d.alive ? 'Stop' : 'Resume');
  return h('div', {class: 'tools', id: 'session-tools'}, h('span', {id: 'session-badges'}, ...toolBadges(d)), reload, act);
}
// toolBadges are the toolbar's badges for a session's detail.
function toolBadges(d) {
  const cost = d.priced && d.cost_usd > 0 ? h('span', {class: 'badge', title: 'estimated at list prices'}, money(d.cost_usd)) : null;
  const model = eagentModel(d);
  // In order of what matters: a badge the row has no room for is left out
  // whole, the last first.
  return [
    model ? (!ARCHIVE && d.alive
      ? h('a', {href: `#/s/${S.sid}/settings`, class: 'badge model', title: `eagent runs on ${model} · click for live settings`}, shortModel(model))
      : h('span', {class: 'badge model', title: `eagent runs on ${model}`}, shortModel(model))) : null,
    d.duration_s > 0 ? h('span', {class: 'badge', title: 'duration'}, dur(d.duration_s * 1000)) : null,
    cost,
    d.phone ? h('span', {class: 'badge phone', title: `Finalechat thread ${d.phone.external_id}` + (d.phone.remote_mode ? ' · remote mode' : '')}, 'phone') : null,
    d.subsessions > 1 ? h('span', {class: 'badge', title: 'conversations this session has had: a fresh one starts from a briefing when the last grows long'}, `${d.subsessions} conversations`) : null,
    d.legacy ? h('span', {class: 'badge', title: 'Written before eagent was one loop: its tasks, processes and schedules are shown as history only.'}, 'older session') : null,
    h('span', {class: 'badge mono', title: 'session id'}, S.sid),
  ].filter(Boolean);
}
// renderTools brings the toolbar up to date with the latest status in
// place: the badges only when what they show changed, the buttons only by
// label or visibility.
function renderTools() {
  const badges = $('#session-badges'); if (!badges || !S.detail) return;
  const next = toolBadges(S.detail);
  const key = nodes => nodes.map(n => n.tagName + '\u0000' + n.className + '\u0000' + (n.title || '') + '\u0000' + n.textContent).join('\u0001');
  if (key(next) !== key([...badges.children])) badges.replaceChildren(...next);
  const reload = $('#session-reload');
  if (reload) reload.classList.toggle('hidden', !(S.detail.alive && S.detail.hosted));
  const act = $('#session-act');
  const label = S.detail.alive ? 'Stop' : 'Resume';
  if (act && act.textContent !== label) { act.textContent = label; act.className = S.detail.alive ? 'stop' : 'resume'; }
}

// renderAgents shows the session's agents under its title: who, what it
// runs, what it is doing, and a look at its terminal while it runs.
function renderAgents() {
  const el = $('#agents'); const d = S.detail; if (!el || !d) return;
  const agents = d.agents || [];
  el.replaceChildren(...agents.map(a => {
    const running = d.alive && !ARCHIVE && a.state !== 'exited' && a.state !== 'stopped';
    const what = [a.model ? shortModel(a.model) : '', a.effort].filter(Boolean).join(' ');
    // A running agent's whole chip opens its terminal; the button in it is what the keyboard reaches.
    const chip = h('span', {class: 'agent ' + a.state + (running ? ' opens' : ''), title: `${a.who}${what ? ' · ' + what : ''} · ${a.state}${a.detail ? ': ' + a.detail : ''} · ${a.dir}` + (a.autopilot ? ' · autopilot on' : '')},
      h('span', {class: 'st ' + a.state}), h('b', null, a.who), what ? h('span', {class: 'sub what'}, what) : null, h('span', {class: 'sub'}, '· ' + a.state + (a.autopilot ? ' · autopilot' : '')),
      running ? h('button', {type: 'button', title: 'What its terminal shows right now'}, 'Screen') : null);
    if (running) chip.addEventListener('click', () => showScreen(a.name));
    return chip;
  }));
}
// showScreen shows what an agent's terminal holds, read again every couple
// of seconds while "live" is on. Nothing is typed into it.
async function showScreen(name) {
  const sid = S.sid;
  const pre = h('pre', {class: 'screen'}, 'reading…');
  const title = h('h2', null, 'Screen');
  let timer = null;
  const load = async () => {
    try {
      const r = await api(`/api/sessions/${sid}/agents/${encodeURIComponent(name)}/screen`);
      const atBottom = pre.scrollHeight - pre.scrollTop - pre.clientHeight < 40;
      title.replaceChildren(r.who, ' ', h('span', {class: 'badge ' + r.state}, r.state));
      pre.textContent = r.screen || '(blank)';
      if (atBottom) pre.scrollTop = pre.scrollHeight;
    } catch (e) { pre.textContent = e.message; }
  };
  const live = h('input', {type: 'checkbox', checked: true, onchange: e => { clearInterval(timer); timer = e.target.checked ? setInterval(load, 2000) : null; }});
  showModal(h('div', null, h('div', {class: 'screen-head'}, title, h('label', {class: 'check', title: 'Read it again every two seconds'}, live, 'live')), pre,
    h('div', {class: 'foot'}, h('span', {class: 'sub'}, 'Read only; nothing is typed into it.'), h('span', {class: 'grow'}), h('button', {onclick: load}, 'Refresh'), h('button', {onclick: closeModal}, 'Close'))), {onclose: () => clearInterval(timer)});
  await load();
  pre.scrollTop = pre.scrollHeight;
  timer = setInterval(load, 2000);
}

// stickChat keeps a reader who is at the latest there while what is above
// settles: a typeface or a picture loads, the box under it grows.
let chatWatch = null;
function stickChat() {
  if (chatWatch) { chatWatch.disconnect(); chatWatch = null; }
  const sc = $('.chat .scroll'), col = $('.chat .col');
  if (!sc || !col || !window.ResizeObserver) return;
  chatWatch = new ResizeObserver(() => { if (S.atBottom) sc.scrollTop = sc.scrollHeight; });
  chatWatch.observe(col); chatWatch.observe(sc);
}
function renderTab() {
  const pane = $('#pane'); if (!pane) return;
  pane.className = 'pane';
  pane.style.padding = '';
  if (S.tab === 'chat') { renderChat(pane); if (!ARCHIVE) stickChat(); }
  else if (S.tab === 'usage') renderUsage(pane);
  else if (S.tab === 'timeline') renderTimeline(pane);
  else if (S.tab === 'settings' && !ARCHIVE && window.EagentSessionSettings) window.EagentSessionSettings.render(pane, S.sid);
  if (ARCHIVE) ARCHIVE.changed?.();
}

// ---- live line + title -------------------------------------------------------
function renderLive() {
  if (ARCHIVE) return;
  const el = $('#live'); const d = S.detail;
  const w = $('#working');
  const live = (d && d.live) || {};
  const busy = !!(d && d.alive && (live.Busy || live.Compacting));
  if (w) { w.classList.toggle('hidden', !busy); w.querySelector('.wtext').textContent = live.Compacting ? 'writing a briefing for a fresh conversation…' : 'eagent is thinking' + (live.BusyFor ? ' · ' + live.BusyFor : '') + '…'; }
  if (!d) { if (el) el.replaceChildren(); document.title = 'eagent'; return; }
  const parts = [];
  const working = (live.Agents || []).some(a => a.State === 'working' || a.State === 'starting');
  if (d.alive) {
    if (live.Compacting) parts.push('eagent writing a briefing for a fresh conversation');
    else if (live.Busy) parts.push('eagent thinking' + (live.BusyFor ? ' · ' + live.BusyFor : ''));
    else if (d.question) parts.push('waiting for your answer');
    else if (d.idle) parts.push(d.done ? 'done, waiting for you' : 'waiting for you');
    for (const a of live.Agents || []) parts.push(`${a.Who || a.Name} ${a.State}`);
    if (!parts.length) parts.push('running');
  } else parts.push(`session ${d.status}`);
  if (d.context_tokens) parts.push(`ctx ${k(d.context_tokens)}`);
  const main = (d.usage || []).find(u => u.actor === 'eagent') || (d.usage || []).find(u => u.actor === 'orchestrator');
  if (main && main.input) parts.push(`cache ${Math.round(main.cache_ratio * 100)}%`);
  // The event-sourced title (thread.title) names the whole session so far;
  // fall back to the opening prompt, as the list does.
  const name = d.title ? d.title : (d.first_message ? clip(d.first_message, 60) : '');
  if (el) {
    const dot = !d.alive ? '' : d.question && !busy ? 'ask' : busy || working ? 'on' : 'wait';
    el.replaceChildren(h('span', {class: 'dot ' + dot}), h('span', null, parts.join(' · ')));
    el.title = parts.join(' · ');
  }
  const st = $('#session-title');
  if (st) st.textContent = name || 'New session';
  const sd = $('#session-desc');
  if (sd) { sd.textContent = d.description || ''; sd.style.display = d.description ? '' : 'none'; sd.title = d.description || ''; }
  document.title = (d.question ? '? ' : busy ? '● ' : '') + (name ? name + ' · eagent' : 'eagent');
}

// ---- chat ---------------------------------------------------------------------
function renderChat(pane) {
  pane.classList.add('chat'); pane.style.padding = '0';
  const col = h('div', {class: 'col' + (activityShown() ? ' activity' : '')});
  // A long report is folded, except the latest: that one is what was asked for.
  S.unfold = 0;
  for (const ev of S.events) if (ev.type === 'relay.turn') S.unfold = ev.seq;
  // Only the latest stretch is built: a session of months is thousands of
  // rows, and the rest is one click up (chatEarlier). A portable page is
  // read from its start, so it is built whole.
  const built = []; let from = S.events.length;
  const room = ARCHIVE ? Infinity : 300;
  while (from > 0 && built.length < room) { const ev = S.events[--from]; const n = chatNode(ev); if (n) built.push([ev, n]); }
  S.chatFrom = from;
  if (from > 0) col.append(h('button', {class: 'small earlier', id: 'earlier', type: 'button', onclick: () => chatEarlier()}, 'Show earlier'));
  let day = '';
  for (let i = built.length - 1; i >= 0; i--) {
    const [ev, n] = built[i];
    const key = dayKey(ev.ts);
    if (day && key && key !== day) col.append(h('div', {class: 'daysep'}, dayName(ev.ts)));
    if (key) { if (!day) col.dataset.first = ev.ts; day = key; col.dataset.day = key; }
    col.append(n);
  }
  S.queued = S.queued.filter(q => q.sid !== S.sid || !S.events.some(ev => showsWords(ev, q)));
  for (const q of S.queued) if (q.sid === S.sid) col.append(queuedNode(q));
  col.append(h('div', {class: 'working hidden', id: 'working'}, h('span', {class: 'dots'}, h('i'), h('i'), h('i')), h('span', {class: 'wtext'})));
  // S.atBottom: the reader is at the latest, and stays there as the chat grows (stickChat).
  S.atBottom = true;
  const scroll = h('div', {class: 'scroll', onscroll: e => { const gap = e.target.scrollHeight - e.target.scrollTop - e.target.clientHeight; S.atBottom = gap < 80; const j = $('#jump'); if (j) j.classList.toggle('hidden', gap < 240); }}, col);
  if (ARCHIVE) { pane.replaceChildren(scroll); scroll.scrollTop = scroll.scrollHeight; return; }
  // The box is this session's (data-sid) for as long as it is on the page,
  // which is past the click on another session, until that one has loaded:
  // what is typed and sent in it is this session's, whatever S.sid says.
  const sid = S.sid;
  // "Latest" has a line of its own above the message box: nothing floats over the conversation.
  const jump = h('button', {class: 'jump hidden', id: 'jump', type: 'button', ic: 'arrowdown', onclick: () => { const sc = $('.chat .scroll'); sc.scrollTop = sc.scrollHeight; }}, 'Latest');
  const composer = h('div', {class: 'composer'}, h('div', {class: 'col'},
    jump,
    h('div', {class: 'pending', id: 'pending'}),
    h('form', {onsubmit: e => { e.preventDefault(); send(); }},
      h('textarea', {id: 'input', 'data-sid': sid, placeholder: 'Message the agent…', 'aria-label': 'Message the agent', rows: 1,
        onkeydown: e => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); send(); } },
        oninput: e => { S.drafts[sid] = e.target.value; e.target.style.height = 'auto'; e.target.style.height = Math.min(200, e.target.scrollHeight) + 'px'; }}),
      h('button', {class: 'primary', type: 'submit', title: 'Send (Enter; Shift+Enter for a new line)'}, 'Send')),
    h('div', {class: 'hint'},
      h('span', {id: 'hint'}),
      h('label', {class: 'toggle', title: 'Also show what eagent and the agent did between messages'}, h('input', {type: 'checkbox', checked: activityShown(), onchange: e => setActivity(e.target.checked)}), 'show activity'))));
  pane.replaceChildren(scroll, composer);
  // What the session's box held when it was last on the page (S.drafts:
  // typed and not sent, or sent and refused) is in the new one.
  const draft = S.drafts[sid];
  if (draft) { const ta = $('#input'); ta.value = draft; ta.style.height = Math.min(200, ta.scrollHeight) + 'px'; }
  updateComposer();
  renderLive();
  scroll.scrollTop = scroll.scrollHeight;
  // No autofocus: the single-key shortcuts must keep working on the default tab; "/" focuses the composer.
}
// chatEarlier builds the stretch of the chat above what is shown, and
// leaves the reader looking at what they were looking at.
function chatEarlier() {
  const col = $('.chat .col'), sc = $('.chat .scroll'), btn = $('#earlier'); if (!col || !sc || !btn) return;
  const built = []; let from = S.chatFrom;
  while (from > 0 && built.length < 300) { const ev = S.events[--from]; const n = chatNode(ev); if (n) built.push([ev, n]); }
  S.chatFrom = from;
  const nodes = []; let day = '';
  for (let i = built.length - 1; i >= 0; i--) {
    const [ev, n] = built[i];
    const key = dayKey(ev.ts);
    if (day && key && key !== day) nodes.push(h('div', {class: 'daysep'}, dayName(ev.ts)));
    if (key) day = key;
    nodes.push(n);
  }
  const first = col.dataset.first;
  if (day && first && dayKey(first) !== day) nodes.push(h('div', {class: 'daysep'}, dayName(first)));
  if (built.length) col.dataset.first = built[built.length - 1][0].ts;
  const before = sc.scrollHeight;
  btn.after(...nodes);
  if (from === 0) btn.remove();
  sc.scrollTop += sc.scrollHeight - before;
}
// An older session's tasks, notes and processes are its history: its
// activity shows unless the user turned it off for older sessions.
function activityShown() { return S.detail && S.detail.legacy ? S.showLegacyActivity : S.showActivity; }
function setActivity(on) {
  const legacy = !!(S.detail && S.detail.legacy);
  if (legacy) S.showLegacyActivity = on; else S.showActivity = on;
  store(legacy ? 'eagent.activity.legacy' : 'eagent.activity', on ? '1' : '0');
  renderTab();
  // Switched on over a chat loaded without it: the rows between are fetched.
  if (!on || S.hasActivity || ARCHIVE || !S.sid) return;
  const sid = S.sid;
  api(chatURL(sid, true)).then(page => {
    if (S.sid !== sid) return;
    S.events = page.events.concat(S.events.filter(e => e.seq > page.last_seq));
    S.lastTitle = markTitles(S.events, ''); S.hasActivity = true;
    if (S.tab === 'chat') renderTab();
  }).catch(e => toast(e.message, 'bad'));
}
function updateComposer() {
  const d = S.detail; const pend = $('#pending'); const hint = $('#hint'); if (!pend || !d) return;
  pend.replaceChildren();
  if (d.question) pend.append(h('span', {title: d.question.Text || '', onclick: () => { const cards = document.querySelectorAll('#pane .qcard:not(.closed)'); if (cards.length) cards[cards.length - 1].scrollIntoView({behavior: 'smooth', block: 'center'}); }}, 'Needs your answer'), ...(d.question.Options || []).map(o => h('button', {disabled: !!ARCHIVE, onclick: () => answer(o)}, o)), ...(d.alive && !ARCHIVE ? [h('button', {class: 'ghost', title: 'Close the question without answering. Nothing is sent to the agent.', onclick: dismissQuestion}, 'Dismiss')] : []));
  if (d.question && d.alive && !ARCHIVE) hint.replaceChildren('Pick an option or type your answer, or ', h('button', {class: 'link', type: 'button', title: 'Close the question without answering. Nothing is sent to the agent.', onclick: dismissQuestion}, 'dismiss it'), ' and send nothing.');
  else hint.textContent = d.alive ? 'Goes to the agent word for word. Start with @e to talk to eagent, or / for its own commands, like /interrupt and /model.' : 'The session is not running; sending a message resumes it here.';
  const ta = $('#input');
  if (ta) ta.placeholder = d.question ? 'Type your answer…' : d.alive ? 'Message the agent…' : 'Message to pick this session back up…';
  watchQuestion();
}
// While the open question's own options are on screen, the strip above the
// box does not repeat them: it is away, and the line under the box dismisses.
let askWatch = null;
function watchQuestion() {
  if (askWatch) { askWatch.disconnect(); askWatch = null; }
  const pend = $('#pending'), sc = $('.chat .scroll'); if (!pend) return;
  const open = [...document.querySelectorAll('#pane .qcard:not(.closed) .options')].pop();
  if (!open || !sc || !window.IntersectionObserver) { pend.classList.remove('seen'); return; }
  askWatch = new IntersectionObserver(seen => pend.classList.toggle('seen', seen[seen.length - 1].isIntersecting), {root: sc, threshold: 0.6});
  askWatch.observe(open);
}
async function send() {
  const ta = $('#input'); const text = ta.value.trim(); if (!text) return;
  // The words are for the session the box was built for (renderChat). The
  // page's own state is that session's only while it is the one shown.
  const sid = ta.dataset.sid;
  const d = S.sid === sid ? S.detail : null;
  ta.value = ''; ta.style.height = 'auto'; delete S.drafts[sid];
  // /screen shows the agent's terminal here, as its Screen button does: the
  // session itself shows it only at its own terminal and on the phone.
  const agent = d && d.alive && !d.question && /^\/screen(\s|$)/i.test(text) && (d.agents || []).find(a => a.state !== 'stopped' && a.state !== 'exited');
  if (agent) { showScreen(agent.name); return; }
  try {
    let r;
    if (d && d.question) r = await api(`/api/sessions/${sid}/answer`, {method: 'POST', body: JSON.stringify({text, question_id: d.question.ID, client: clientCaps()})});
    else r = await api(`/api/sessions/${sid}/message`, {method: 'POST', body: JSON.stringify({text, client: clientCaps()})});
    if (r && r.delivered === 'queued') showQueued(sid, text, r.message, r.inbox);
  } catch (e) {
    // Refused: the words go back where they can be sent again, in front
    // of anything typed since. The box they came from may be gone (the
    // request can wait for seconds, and another tab or session rebuilds
    // it): they are the session's draft again, which its box is filled
    // from, and are put into that box at once when it is the one on the
    // page (what it holds then is what was typed since).
    const box = $('#input'); const shown = !!box && box.dataset.sid === sid;
    const since = shown ? box.value : S.drafts[sid];
    S.drafts[sid] = since ? text + '\n' + since : text;
    if (shown) box.value = S.drafts[sid];
    toast(e.message, 'bad');
  }
}
// Words the server answered "queued" (another process runs the session;
// they wait in its inbox, not yet on its record) show in the chat with
// the answer's line under them (S.queued), until an event on the record
// carries their inbox id: taken as a turn, carried out as a command, or
// kept for the next run (which the chat then shows as kept).
function showQueued(sid, text, message, inbox) {
  if (S.sid === sid && S.events.some(ev => showsWords(ev, {inbox}))) return; // already taken
  const q = {id: String(++S.queuedSeq), sid, text, message: message || '', inbox};
  S.queued.push(q);
  const col = S.sid === sid && S.tab === 'chat' && $('.chat .col'); if (!col) return;
  const w = $('#working'); const node = queuedNode(q);
  if (w) col.insertBefore(node, w); else col.append(node);
  const sc = $('.chat .scroll'); if (sc) sc.scrollTop = sc.scrollHeight;
}
function queuedNode(q) {
  return h('div', {class: 'msg user queued', 'data-queued': q.id}, h('div', {class: 'bubble'}, h('div', {class: 'md', html: md(q.text)})), h('div', {class: 'head'}, 'you · waiting'), h('div', {class: 'head'}, q.message));
}
// showsWords says whether ev, on the record, carries the waiting words q
// (their inbox id).
function showsWords(ev, q) {
  return !!q.inbox && (ev.type === 'user.message' || ev.type === 'user.answer' || ev.type === 'inbox.taken') && !!ev.data && ev.data.inbox === q.inbox;
}
// takeQueued drops the waiting copy of the words the record now shows (ev).
function takeQueued(ev) {
  const i = S.queued.findIndex(q => q.sid === S.sid && showsWords(ev, q)); if (i < 0) return;
  const [q] = S.queued.splice(i, 1);
  const n = document.querySelector(`[data-queued="${q.id}"]`); if (n) n.remove();
}
// A question's buttons outlast a click on another session until that one
// has loaded; nothing is asked of the page's session then.
async function dismissQuestion() { if (!S.detail || !S.detail.question) return; try { await api(`/api/sessions/${S.sid}/dismiss`, {method: 'POST', body: JSON.stringify({question_id: S.detail.question.ID})}); } catch (e) { toast(e.message, 'bad'); } }
async function answer(text) { if (!S.detail || !S.detail.question) return; try { await api(`/api/sessions/${S.sid}/answer`, {method: 'POST', body: JSON.stringify({text, question_id: S.detail.question.ID, client: clientCaps()})}); } catch (e) { toast(e.message, 'bad'); } }

// What a thread.title event changed, in words: the session's own summary
// (by "summary"), a name set at the user's request, or the thread as the
// phone app has it. '' when a summary call found nothing to change.
function titleNotice(d) {
  const title = d.title ? `titled “${d.title}”` : '';
  const text = d.description ? clip(d.description, 200) : '';
  if (!title && !text) return '';
  const who = d.by === 'summary' ? '' : d.by === 'finalechat' ? ' (from the phone app)' : ' (set by hand)';
  if (title && text) return `${title}${who} · ${text}`;
  return title ? title + who : `summary${who}: ${text}`;
}
// A session's own summary is rewritten every few turns, and the head of
// the page shows it as it stands. The chat marks only a new name, or a
// name or summary somebody set; the rest is activity.
function titleNode(ev) {
  const d = ev.data || {};
  const who = d.by === 'summary' ? '' : d.by === 'finalechat' ? ' (from the phone app)' : ' (set by hand)';
  if (d.title && NAMED.has(ev)) return notice(`titled “${d.title}”${who}`);
  if (who && titleNotice(d)) return notice(titleNotice(d));
  return activityShown() && d.description ? act(ev, '', 'summary', d.description) : null;
}

// A notice is one quiet line of the chat. A long one is cut to the line
// and opens on a click; one that divides the conversation (a start, an
// end, a fresh conversation) is ruled across.
function notice(text, rule, full) {
  const long = !!full || text.length > 70;
  return h('div', {class: 'notice' + (rule ? ' rule' : ''), title: long ? (full || text) : null, onclick: e => e.currentTarget.classList.toggle('open')}, h('span', null, text));
}
// shortDir is a folder as a line names it: the end of a long path.
function shortDir(p, room = 44) {
  p = String(p || ''); if (p.length <= room) return p;
  const parts = p.split('/'); let out = parts.pop();
  while (parts.length && out.length + parts[parts.length - 1].length + 3 <= room) out = parts.pop() + '/' + out;
  return '…/' + out;
}
function chatNode(ev) {
  const d = ev.data || {};
  switch (ev.type) {
    case 'user.message': return h('div', {class: 'msg user'}, h('div', {class: 'bubble'}, d.text ? h('div', {class: 'md', html: md(d.text)}) : null, attachmentsNode(d.attachments)), h('div', {class: 'head'}, 'you' + srcLabel(d.source) + (d.held === 'the session was ending' ? ' · kept for the next run' : '') + ' · ' + fmtTime(ev.ts, true)));
    case 'user.answer': return h('div', {class: 'msg user'}, h('div', {class: 'bubble'}, h('div', {class: 'md', html: md(d.text)}), attachmentsNode(d.attachments)), h('div', {class: 'head'}, 'your answer' + srcLabel(d.source) + ' · ' + fmtTime(ev.ts, true)));
    case 'narrator.message': return h('div', {class: 'msg'}, h('div', {class: 'avatar', ic: 'mark'}), h('div', {class: 'mbody'}, h('div', {class: 'head'}, h('b', null, 'eagent'), h('span', null, fmtTime(ev.ts, true)), d.important ? h('span', {class: 'badge buzz', title: 'sent as important: the phone buzzed'}, 'buzzed') : null), h('div', {class: 'text md', html: md(d.text)}), attachmentsNode(d.attachments)));
    case 'phone.thread': return notice('mirrored to your phone' + (d.remote_mode ? ' (remote mode)' : ''));
    case 'thread.title': return titleNode(ev);
    case 'cwd.change': return !ev.task ? notice('working directory is now ' + shortDir(d.path), false, 'working directory is now ' + d.path) : null;
    case 'user.dismiss': return notice('you dismissed the question' + srcLabel(d.source) + ' · nothing was sent to the agent');
    case 'narrator.question': {
      const answered = S.events.find(e => e.type === 'user.answer' && e.data && e.data.question_id === d.id);
      const dismissed = S.events.find(e => e.type === 'user.dismiss' && e.data && e.data.question_id === d.id);
      return h('div', {class: 'msg', 'data-qid': d.id}, h('div', {class: 'avatar ask'}, '?'), h('div', {class: 'mbody'}, h('div', {class: 'head'}, h('b', null, 'eagent'), h('span', null, 'needs a decision · ' + fmtTime(ev.ts, true))),
        h('div', {class: 'qcard' + (answered || dismissed ? ' closed' : '')}, h('div', {class: 'text md', html: md(d.text)}),
          answered ? h('div', {class: 'answered'}, 'you answered: ' + answered.data.text) : dismissed ? h('div', {class: 'answered'}, 'dismissed without an answer') : h('div', {class: 'options'}, ...(d.options || []).map(o => h('button', {disabled: !!ARCHIVE, onclick: () => answer(o)}, o))))));
    }
    case 'session.start': { const m = d.models || {}; const models = m.eagent ? 'eagent on ' + shortModel(m.eagent) : m.orchestrator ? ['orchestrator', 'task', 'narrator'].map(a => shortModel(m[a]) || '?').join(' / ') : ''; return notice(`session started ${fmtDate(ev.ts)}` + (models ? ` · ${models}` : '') + (d.config ? ` · ${d.config}` : ''), true); }
    case 'session.resume': return notice('session resumed ' + fmtDate(ev.ts) + (d.closed && d.closed.length ? ' · ' + d.closed.join('; ') : ''), true);
    case 'session.end': return notice(`session ended (${d.reason}) ${fmtDate(ev.ts)}`, true);
    case 'subsession.start': return d.reason === 'rollover' ? notice(`fresh conversation (subsession ${d.index + 1}); a briefing carried over`, true)
      : d.reason === 'upgrade' ? notice(`the current eagent took this older session over here (subsession ${d.index + 1}); it continues from a briefing written from the record above`, true) : null;
    case 'relay.start': {
      const runs = d.model || d.effort ? ` · ${[shortModel(d.model), d.effort].filter(Boolean).join(' ')}` : '';
      const head = `${agentWho(d.name, d)} ${d.resumed ? 'resumed' : 'started'} in `;
      return notice(head + shortDir(d.dir) + runs, false, head + d.dir + runs);
    }
    case 'relay.end': return notice(`${agentWho(d.name)} stopped`);
    case 'relay.turn': {
      const text = String(d.text || '').trim();
      const who = agentWho(d.name);
      const meta = [d.duration_ms ? dur(d.duration_ms) : '', d.tools ? `${d.tools} tool call${d.tools === 1 ? '' : 's'}` : '', d.interrupted ? 'interrupted' : ''].filter(Boolean).join(' · ');
      // A report of pages is folded to its opening, one click from whole.
      const long = text.length > 1800 || text.split('\n').length > 30;
      const fold = long && S.unfold !== ev.seq;
      const more = long ? h('button', {class: 'small more', type: 'button', onclick: e => { const r = e.currentTarget.closest('.report'); const f = r.classList.toggle('fold'); r.classList.toggle('unfold', !f); e.currentTarget.textContent = f ? 'Show all' : 'Show less'; }}, fold ? 'Show all' : 'Show less') : null;
      return h('div', {class: 'msg agent who-' + who.toLowerCase().replace(/[^a-z0-9]+/g, '-')}, h('div', {class: 'avatar'}, who.slice(0, 1)), h('div', {class: 'mbody'}, h('div', {class: 'head'}, h('b', null, who), h('span', null, 'finished a turn · ' + fmtTime(ev.ts, true)), meta ? h('span', {class: 'sub'}, meta) : null),
        h('div', {class: 'report' + (long ? (fold ? ' fold' : ' unfold') : '')}, text ? h('div', {class: 'text md', html: md(text)}) : h('div', {class: 'sub quiet'}, 'it ended the turn without a message'), more)));
    }
    case 'relay.delivered': {
      // A quiet receipt for a message of the user's that went to the agent,
      // under the agent the receipt names: a switch passes a message on its
      // way on to the next agent (relay.moved), and it arrives there.
      const sent = S.events.find(e => (e.type === 'relay.send' || e.type === 'relay.moved') && e.data && e.data.id === d.id);
      if (!sent || sent.data.from !== 'user') return null;
      // Only a failure that says nothing was typed is "did not reach"; one
      // that was typed (or an older record that does not say) may have.
      const failed = d.outcome === 'not_sent' ? `did not reach ${agentWho(d.name)}` : `not confirmed by ${agentWho(d.name)}`;
      return h('div', {class: 'receipt' + (d.ok ? '' : ' bad')}, d.ok ? `delivered to ${agentWho(d.name)}` : failed + (d.detail ? ': ' + clip(d.detail, 160) : ''));
    }
    case 'relay.state':
      // A stop on a dialog and an exit are notices; the rest is activity.
      if (d.state === 'blocked') return notice(`${agentWho(d.name)} is stopped on a dialog` + (d.detail ? ': ' + clip(d.detail, 160) : ''));
      if (d.state === 'exited') return notice(`${agentWho(d.name)} exited` + (d.detail ? ': ' + clip(d.detail, 160) : ''));
      break;
    case 'relay.limit': return notice(`${agentWho(d.name)} usage` + (d.exhausted ? ' ran out' : d.used_percent ? ` at ${Math.round(d.used_percent)}%` : '') + (d.window ? ` (${d.window})` : '') + (d.resets_at ? `, resets ${fmtDate(d.resets_at)}` : '') + (d.text ? ': ' + clip(d.text, 160) : ''));
    case 'relay.autopilot': return notice(d.off ? `autopilot off for ${agentWho(d.name)}` : `autopilot on for ${agentWho(d.name)}` + (d.until ? ` until ${fmtDate(d.until)}` : '') + (d.instruction ? ': ' + clip(d.instruction, 160) : ''));
    case 'error': return act(ev, 'bad', 'error', d.where + ': ' + d.text);
  }
  if (!activityShown()) return null;
  switch (ev.type) {
    case 'route': return act(ev, '', 'route', `${d.actor} → ${d.model}`);
    case 'dossier': return act(ev, '', 'fresh conversation', 'briefing written; eagent continues from it');
    case 'relay.send': return act(ev, '', `→ ${agentWho(d.name)}`, `${d.from === 'user' ? 'your message' : 'from eagent'} (${d.mode}): ${d.text}`);
    case 'schedule.create': return act(ev, '', `schedule ${d.id}`, `${d.kind} ${d.spec}: ${d.note}`);
    case 'schedule.fire': return act(ev, '', `schedule ${d.id} fired`, d.note);
    case 'schedule.cancel': return act(ev, '', `schedule ${d.id} cancelled`, d.reason || '');
    case 'tool.result': return d.images && d.images.length ? h('div', null, act(ev, d.is_error ? 'bad' : '', d.name, d.output), attachmentsNode(d.images)) : null;
    case 'relay.progress': return act(ev, '', agentWho(d.name), d.text);
    case 'relay.state': return act(ev, '', agentWho(d.name), d.state + (d.detail ? ': ' + d.detail : ''));
    case 'harness.message': return act(ev, '', 'notice', d.text);
  }
  switch (ev.type) {
    case 'note': return act(ev, 'note', d.answer ? 'answer' : 'note', d.text);
    case 'task.create': return act(ev, '', d.kind === 'dossier' ? 'notes for a fresh context' : 'delegated ' + d.id, d.title + (d.description ? ': ' + d.description : ''));
    case 'task.start': return act(ev, '', `${ev.task || d.id} started`, '');
    case 'task.end': return act(ev, d.status === 'completed' ? 'ok' : 'bad', `${d.id} ${d.status}`, d.summary);
    case 'yield': return act(ev, d.done ? 'ok' : '', d.done ? 'done' : 'waiting', d.reason);
    case 'proc.start': return act(ev, '', `${d.handle} started` + (ev.task ? ' · ' + ev.task : ''), '$ ' + d.command);
    case 'proc.exit': return act(ev, d.exit_code === 0 ? '' : 'bad', `${d.handle} ${d.reason}`, `exit ${d.exit_code}` + (d.duration_ms ? ' after ' + dur(d.duration_ms) : '') + (d.tail ? ' · ' + d.tail : ''));
    case 'proc.pid': return null;
    case 'narrator.trim': return act(ev, '', 'narrator trimmed', `its view starts at #${d.from_seq}` + (d.recap ? ': ' + clip(d.recap, 200) : ''));
  }
  if (LEGACY_TYPES.has(ev.type)) return act(ev, '', ev.type + (ev.task ? ' ' + ev.task : ''), legacyText(d));
  return null;
}
// Event types only sessions from before eagent was one loop hold. They are
// shown as plain history.
const LEGACY_TYPES = new Set(['task.create', 'task.start', 'task.end', 'note', 'yield', 'proc.start', 'proc.pid', 'proc.exit', 'narrator.trim']);
const legacyText = d => d.text || d.title || d.summary || d.reason || d.command || d.note || d.id || '';
// agentWho is how the session's agent called name reads for people.
function agentWho(name, start) {
  if (start && start.agent_label) return start.agent_label;
  const a = (S.detail && S.detail.agents || []).find(x => x.name === name);
  return a ? a.who : (name || 'the agent');
}
function attachmentsNode(atts) {
  if (!atts || !atts.length) return null;
  if (ARCHIVE) return ARCHIVE.attachments(atts);
  const base = (a) => a.path.split('/').pop();
  const url = (a) => `/api/sessions/${S.sid}/attachments/${encodeURIComponent(base(a))}`;
  return h('div', {class: 'atts'}, ...atts.map(a => a.kind === 'image' || /^image\//.test(a.content_type)
    ? h('a', {class: 'att-img', href: url(a), target: '_blank', title: `${a.name} · ${a.content_type} · ${fmtBytes(a.size)}`}, h('img', {src: url(a), alt: a.name, loading: 'lazy'}))
    : h('a', {class: 'att-file', href: url(a), target: '_blank', ic: 'clip'}, a.name, h('span', {class: 'sub'}, `${a.content_type} · ${fmtBytes(a.size)}`))));
}
const fmtBytes = n => n >= 1048576 ? (n/1048576).toFixed(1) + ' MB' : n >= 1024 ? Math.round(n/1024) + ' KB' : (n||0) + ' B';
function srcLabel(src) { return src === 'finalechat' ? ' · from your phone' : src === 'web' ? ' · web' : ''; }
// act is one row of activity: when, what, and the gist, whole on a click.
function act(ev, cls, kind, text) {
  const full = String(text ?? '').trim(); const short = clip(full, 300);
  const body = h('span', null, short);
  const row = h('div', {class: 'act ' + cls, onclick: () => {
    if (String(window.getSelection && window.getSelection() || '')) return; // selecting, not opening
    const open = row.classList.toggle('open');
    body.textContent = open ? full : short;
    // The chat is sent the head of a long event; the whole of it is read
    // when its row is opened, and the row drawn again from that.
    if (!open || !ev.cut || ARCHIVE) return;
    api(`/api/sessions/${S.sid}/events/${ev.seq}`).then(whole => {
      ev.data = whole.data; ev.cut = false;
      const top = row.parentElement && row.parentElement.classList.contains('col') ? row : row.parentElement;
      const fresh = chatNode(ev);
      if (!top || !top.isConnected || !fresh) return;
      const again = fresh.classList.contains('act') ? fresh : fresh.querySelector('.act');
      if (again && again.unfold && row.classList.contains('open')) again.unfold();
      top.replaceWith(fresh);
    }, () => {});
  }}, h('span', {class: 't'}, fmtTime(ev.ts)), h('span', {class: 'k'}, kind), body);
  row.unfold = () => { row.classList.add('open'); body.textContent = full; };
  return row;
}
// A picture in the chat opens over the page, not in another tab.
document.addEventListener('click', e => {
  if (ARCHIVE || e.metaKey || e.ctrlKey || e.shiftKey || e.button) return;
  const a = e.target.closest && e.target.closest('a.att-img'); if (!a) return;
  e.preventDefault();
  showModal(h('img', {class: 'zoom', src: a.href, alt: a.title || '', onclick: closeModal}), {cls: 'bare'});
});

// ---- eagent's own commands ------------------------------------------------
// What eagent itself carries out when it comes from this page with an agent
// running; anything else that starts with a slash is the agent's. Offered
// only once a slash is typed.
const SLASH = [
  ['/interrupt', '', 'Stop what the agent is doing right now'],
  ['/model', '<model> [effort]', 'Change the agent\'s model or effort; it restarts on the same conversation'],
  ['/switch', '<agent> [model] [effort]', 'Hand the work to another agent'],
  ['/autopilot', '[until 10:00] [order] | off', 'Let eagent answer the agent\'s questions for you'],
  ['/screen', '', 'Show the agent\'s terminal'],
  ['/relay', '', 'Where the agent stands: state, model, folder'],
  ['/notify-done', '', 'Buzz the phone when the agent finishes this turn'],
  ['/restart', '', 'Restart the agent on its own conversation'],
  ['/upgrade', '', 'Upgrade the agent\'s program, then restart it'],
  ['/stop-relay', '', 'Stop the agent; the session stays'],
];
let slashAt = 0;
function slashMatches(ta) {
  const d = S.detail;
  if (!ta || ta.id !== 'input' || !d || !d.alive || d.question || S.sid !== ta.dataset.sid) return [];
  const m = ta.value.match(/^\/([a-z-]*)$/i); if (!m) return [];
  return SLASH.filter(c => c[0].startsWith('/' + m[1].toLowerCase()));
}
function closeSlash() { const el = $('#slash'); if (el) el.remove(); }
function drawSlash(ta) {
  const list = slashMatches(ta);
  closeSlash();
  if (!list.length) return;
  slashAt = Math.min(slashAt, list.length - 1);
  const pick = c => { ta.value = c[0] + (c[1] ? ' ' : ''); S.drafts[ta.dataset.sid] = ta.value; closeSlash(); ta.focus(); };
  ta.closest('form').append(h('div', {class: 'slash', id: 'slash', role: 'listbox'}, h('div', {class: 'eyebrow'}, 'eagent takes these itself'),
    ...list.map((c, i) => h('div', {class: 'sl' + (i === slashAt ? ' on' : ''), role: 'option', onmousedown: e => { e.preventDefault(); pick(c); }}, h('code', null, c[0], c[1] ? h('span', {class: 'sub'}, ' ' + c[1]) : null), h('span', null, c[2])))));
  return pick;
}
if (!ARCHIVE) {
  document.addEventListener('input', e => { if (e.target.id === 'input') { slashAt = 0; drawSlash(e.target); } });
  document.addEventListener('focusout', e => { if (e.target.id === 'input') setTimeout(closeSlash, 120); });
  // Ahead of the box's own Enter: with the list open, Enter and Tab take the
  // command lit, the arrows move, Escape closes it.
  document.addEventListener('keydown', e => {
    if (e.target.id !== 'input' || !$('#slash')) return;
    const list = slashMatches(e.target); if (!list.length) return;
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { slashAt = (slashAt + (e.key === 'ArrowDown' ? 1 : list.length - 1)) % list.length; drawSlash(e.target); }
    else if (e.key === 'Tab' || (e.key === 'Enter' && !e.shiftKey && e.target.value.trim() !== list[slashAt][0])) drawSlash(e.target)(list[slashAt]);
    else if (e.key === 'Escape') closeSlash();
    else return;
    e.preventDefault(); e.stopPropagation();
  }, true);
}

// ---- usage ----------------------------------------------------------------------
function usageDigest(d) {
  if (!d) return '';
  return JSON.stringify([d.last_seq, d.idle, !!d.question, schedulesOf(usageHave()).map(s => [s.id, s.fires]), (d.usage || []).map(u => [u.actor, u.calls]), (d.agents || []).map(a => [a.name, a.state, a.turns])]);
}
// det is a <details> that remembers being opened or closed by the user, so a
// re-render (every status frame while work runs) does not fold it back.
function det(key, defaultOpen, ...children) {
  const open = S.open.has(key) ? true : S.closed.has(key) ? false : !!defaultOpen;
  return h('details', {open, ontoggle: e => { if (e.target.open) { S.open.add(key); S.closed.delete(key); } else { S.closed.add(key); S.open.delete(key); } if (ARCHIVE) ARCHIVE.changed?.(); }}, ...children);
}
// What the Usage tab draws of a log: when eagent and each agent worked, the
// size of each of eagent's prompts, the schedules. A portable page holds
// the whole log; the local page asks the server for just these, once, and
// adds what arrives while it is open.
const usageHave = () => ARCHIVE ? S.events : (S.usage && S.usage.sid === S.sid && S.usage.events) || [];
function usageEvents() {
  if (ARCHIVE) return S.events;
  if (S.usage && S.usage.sid === S.sid) return S.usage.events; // null while it loads
  const sid = S.sid, u = S.usage = {sid, events: null, pending: []};
  const done = evs => { if (S.usage !== u) return; u.events = evs; u.pending = []; if (S.sid === sid && S.tab === 'usage') renderTab(); };
  api(`/api/sessions/${sid}/events?view=usage`).then(page => done(page.events.concat(u.pending.filter(e => e.seq > page.last_seq))), e => { toast(e.message, 'bad'); done(u.pending); });
  return null;
}
// usageSlim is what the Usage tab keeps of an event that arrives live, or
// null when it draws nothing of it.
function usageSlim(ev) {
  const d = ev.data || {};
  if ((ev.type === 'turn.start' || ev.type === 'turn.end') && isMain(ev)) return {...ev, data: null};
  if (ev.type === 'assistant' && isMain(ev)) return d.usage ? {...ev, data: {usage: d.usage, elapsed_ms: d.elapsed_ms}} : null;
  if (ev.type === 'relay.turn') { const {text, ...rest} = d; return {...ev, data: rest}; }
  if (ev.type === 'relay.state' || ev.type === 'subsession.start' || ev.type.startsWith('schedule.')) return ev;
  return null;
}
function renderUsage(pane) {
  pane.classList.remove('chat'); pane.style.padding = '';
  const y = pane.scrollTop;
  const d = S.detail;
  const evs = usageEvents();
  const used = (d.usage || []).filter(u => u.calls);
  const usage = h('div', {class: 'stats'},
    d.priced && d.cost_usd > 0 ? h('div', {class: 'stat total'}, h('span', {class: 'v'}, money(d.cost_usd)), h('span', {class: 'l'}, 'estimated total at list prices'), h('span', {class: 'l'}, `${k(d.tokens)} input tokens · ${dur(d.duration_s * 1000)}`)) : null,
    ...used.map(u => h('div', {class: 'stat'},
      h('span', {class: 'v'}, u.priced ? money(u.cost_usd) : k(u.input) + ' in'),
      h('span', {class: 'l'}, `${u.actor} · ${shortModel(u.model)}`),
      h('span', {class: 'l'}, `${u.calls} calls · ${k(u.input)} in · ${k(u.output)} out · cache ${Math.round(u.cache_ratio * 100)}%`),
      u.p50_ms ? h('span', {class: 'l'}, `latency p50 ${dur(u.p50_ms)} · p95 ${dur(u.p95_ms)}`) : null)));
  const agents = d.agents || [];
  // What each agent did, from the turns it finished.
  const work = new Map();
  for (const e of evs || []) {
    if (e.type !== 'relay.turn' || !e.data) continue;
    const w = work.get(e.data.name) || {turns: 0, ms: 0, tools: 0};
    w.turns++; w.ms += e.data.duration_ms || 0; w.tools += e.data.tools || 0;
    work.set(e.data.name, w);
  }
  for (const [name, w] of work) {
    const a = agents.find(x => x.name === name);
    usage.append(h('div', {class: 'stat'},
      h('span', {class: 'v'}, w.ms ? dur(w.ms) : `${w.turns} turn${w.turns === 1 ? '' : 's'}`),
      h('span', {class: 'l'}, `${agentWho(name)}` + (a && a.model ? ` · ${shortModel(a.model)}` : '')),
      h('span', {class: 'l'}, `${w.turns} turn${w.turns === 1 ? '' : 's'} finished` + (w.tools ? ` · ${w.tools} tool call${w.tools === 1 ? '' : 's'}` : '')),
      h('span', {class: 'l'}, 'its own usage is on its own account')));
  }
  const table = h('table', null, h('thead', null, h('tr', null, ...['agent', 'model', 'state', 'turns', 'folder'].map(x => h('th', null, x)))),
    h('tbody', null, ...agents.map(a => h('tr', null, h('td', null, h('b', null, a.who), a.label && a.label !== a.who ? h('span', {class: 'sub'}, ' ' + a.label) : null),
      h('td', {class: 'nowrap'}, [shortModel(a.model), a.effort].filter(Boolean).join(' ') || h('span', {class: 'sub'}, 'its own default')),
      h('td', null, h('span', {class: 'badge ' + a.state}, a.state), a.autopilot ? h('span', {class: 'badge', style: 'margin-left:6px'}, 'autopilot') : null),
      h('td', {class: 'num'}, a.turns), h('td', {class: 'dir', title: a.dir}, h('code', {class: 'inline'}, shortDir(a.dir, 56)))))));
  const charts = evs ? chartsCard(d, pane.clientWidth, evs) : h('div', {class: 'card loading'}, h('h3', null, 'Timeline'), h('div', {class: 'sub'}, 'Reading the session…'));
  const parts = [usage.children.length ? usage : null, charts, h('div', {class: 'card'}, h('h3', null, 'Agents'), agents.length ? table : h('div', {class: 'sub'}, d.legacy ? 'This session is from before eagent ran an agent in a terminal.' : 'No agent has been started.'))];
  const scheds = schedulesOf(evs || []);
  if (scheds.length) parts.push(h('div', {class: 'card'}, h('h3', null, 'Schedules'), ...scheds.map(s => h('div', null, h('code', {class: 'inline'}, `${s.id} ${s.kind} ${s.spec}`), ' ', s.note, h('span', {class: 'sub'}, (s.next ? ` · next ${fmtTime(s.next)}` : '') + ` · fired ${s.fires}×`)))));
  pane.replaceChildren(h('div', {class: 'usage-wrap'}, ...parts.filter(Boolean)));
  pane.scrollTop = y;
}

// schedulesOf folds the log's scheduled wake-ups into the ones that will
// fire again.
function schedulesOf(evs) {
  const by = new Map();
  for (const e of evs) {
    const d = e.data || {};
    if (e.type === 'schedule.create') by.set(d.id, {id: d.id, kind: d.kind, spec: d.spec, note: d.note, next: d.next, fires: 0});
    else if (e.type === 'schedule.fire' && by.has(d.id)) { const s = by.get(d.id); s.fires++; s.next = d.next; if (s.kind === 'once' || !when(d.next)) by.delete(d.id); }
    else if (e.type === 'schedule.cancel') by.delete(d.id);
  }
  return [...by.values()];
}

// isBoundary says an event starts a fresh conversation: a rollover, or the
// current eagent taking an older session over.
const isBoundary = e => e.type === 'subsession.start' && e.data && (e.data.reason === 'rollover' || e.data.reason === 'upgrade');

// isMain says an event is eagent's own (or, in an old session, the
// orchestrator's outside any task).
const isMain = e => e.actor === 'eagent' || (e.actor === 'orchestrator' && !e.task);

// chartsCard: a timeline of when eagent was thinking and when each agent
// was working, and eagent's prompt size per call with fresh-conversation
// resets.
function chartsCard(d, paneW, evs) {
  const start = evs.length ? new Date(evs[0].ts).getTime() : now();
  const last = evs.length ? new Date(evs[evs.length-1].ts).getTime() : start;
  const end = Math.max(start + 1000, d.alive ? now() : last);
  const span = end - start;
  // Drawn at the card's width so text stays 10px on a phone instead of scaling down with the viewBox.
  const room = Math.min(paneW || 900, 1160);
  const W = Math.max(300, Math.round(room - (room <= 760 ? 60 : 80))), narrow = W < 560;
  const LW = narrow ? 76 : 124, RW = W - LW - 12;
  const x = t => LW + (Math.min(Math.max(t, start), end) - start) / span * RW;
  const rows = [];
  const turns = []; let open = null;
  for (const e of evs) { if (isMain(e) && e.type === 'turn.start') open = new Date(e.ts).getTime(); if (isMain(e) && e.type === 'turn.end' && open) { turns.push([open, new Date(e.ts).getTime()]); open = null; } }
  if (open) turns.push([open, end]);
  // Spans closer together than the chart can show are drawn as one: a long
  // session has tens of thousands.
  const px = span / RW;
  const merged = list => { const out = []; for (const [a, b] of list) { const l = out[out.length - 1]; if (l && a - l[1] < px) { l[1] = Math.max(l[1], b); l[2]++; } else out.push([a, b, 1]); } return out; };
  rows.push({label: 'eagent', bars: merged(turns).map(([a, b]) => ({a, b, cls: 'orch'}))});
  // Each agent's working spans, from its state changes.
  const spans = new Map(); const since = new Map();
  for (const e of evs) {
    if (e.type !== 'relay.state' || !e.data) continue;
    const n = e.data.name, t = new Date(e.ts).getTime();
    if (!spans.has(n)) spans.set(n, []);
    if (e.data.state === 'working') { if (!since.has(n)) since.set(n, t); }
    else if (since.has(n)) { spans.get(n).push([since.get(n), t]); since.delete(n); }
  }
  for (const [n, t] of since) spans.get(n).push([t, end]);
  for (const [n, bars] of spans) rows.push({label: clip(agentWho(n), narrow ? 10 : 18), bars: merged(bars).map(([a, b, n1]) => ({a, b, cls: 'running', title: `${agentWho(n)} working · ${dur(b - a)}` + (n1 > 1 ? ` · ${n1} stretches` : '')}))});
  const RH = 22, top = 22, height = top + rows.length * RH + 8;
  const g = svg('svg', {viewBox: `0 0 ${W} ${height}`, class: 'gantt', preserveAspectRatio: 'none', role: 'img', 'aria-label': 'When eagent and each agent were working'});
  // time axis
  const ticks = narrow ? 3 : 6;
  for (let i = 0; i <= ticks; i++) { const t = start + span * i / ticks; g.append(svg('line', {x1: x(t), x2: x(t), y1: top - 4, y2: height, class: 'grid'}), svg('text', {x: x(t), y: 12, class: 'tick', 'text-anchor': i === 0 ? 'start' : i === ticks ? 'end' : 'middle'}, dur(t - start))); }
  // rollover markers
  for (const e of evs) if (isBoundary(e)) { const xx = x(new Date(e.ts).getTime()); g.append(svg('line', {x1: xx, x2: xx, y1: top - 4, y2: height, class: 'rollover'}), svg('title', null, e.data.reason === 'upgrade' ? 'taken over by the current eagent' : 'fresh conversation')); }
  rows.forEach((r, i) => {
    const y = top + i * RH;
    g.append(svg('text', {x: LW - 8, y: y + 15, class: 'label', 'text-anchor': 'end'}, r.label));
    for (const b of r.bars) { const rect = svg('rect', {x: x(b.a), y: y + 4, width: Math.max(2, x(b.b) - x(b.a)), height: RH - 8, rx: 3, class: 'bar ' + b.cls}); if (b.title) rect.append(svg('title', null, b.title)); g.append(rect); }
  });
  // context sparkline
  let calls = evs.filter(e => e.type === 'assistant' && isMain(e) && e.data && e.data.usage);
  const allCalls = calls.length;
  if (calls.length > 1200) {
    // More calls than the width can show: the largest prompt of each
    // sliver of time, and every first call of a fresh conversation.
    const keep = new Map();
    for (const c of calls) { const key = c.file + ':' + Math.floor((new Date(c.ts).getTime() - start) / (px * 2)); const have = keep.get(key); if (!have || c.data.usage.input > have.data.usage.input) keep.set(key, c); }
    calls = [...keep.values()];
  }
  let spark = null;
  if (calls.length > 1) {
    const SH = 76, ST = 16, maxIn = Math.max(...calls.map(c => c.data.usage.input), 1);
    const sy = v => ST + (SH - 6) * (1 - v / maxIn);
    spark = svg('svg', {viewBox: `0 0 ${W} ${SH + 18}`, class: 'spark', preserveAspectRatio: 'none', role: 'img', 'aria-label': 'eagent prompt size per call'});
    for (const e of evs) if (isBoundary(e)) { const xx = x(new Date(e.ts).getTime()); spark.append(svg('line', {x1: xx, x2: xx, y1: ST - 4, y2: SH + 4, class: 'rollover'})); }
    let path = '', prevSub = null;
    for (const c of calls) { const t = new Date(c.ts).getTime(); const px = x(t), py = sy(c.data.usage.input); const sub = c.file; path += (path && sub === prevSub ? ' L' : ' M') + px.toFixed(1) + ' ' + py.toFixed(1); prevSub = sub; }
    spark.append(svg('path', {d: path.trim(), class: 'line'}));
    for (const c of calls) { const dot = svg('circle', {cx: x(new Date(c.ts).getTime()), cy: sy(c.data.usage.input), r: 2.6, class: 'dot' + (c.data.usage.cached / Math.max(c.data.usage.input, 1) > 0.5 ? ' cached' : '')}); dot.append(svg('title', null, `${k(c.data.usage.input)} in (${Math.round(100 * c.data.usage.cached / Math.max(c.data.usage.input, 1))}% cached) · ${dur(c.data.elapsed_ms || 0)} · ${fmtTime(c.ts)}`)); spark.append(dot); }
    spark.append(svg('text', {x: LW - 8, y: ST + 4, class: 'label', 'text-anchor': 'end'}, k(maxIn)), svg('text', {x: LW - 8, y: SH, class: 'label', 'text-anchor': 'end'}, '0'), svg('text', {x: LW - 8, y: ST + (SH - 6) / 2 + 4, class: 'label dim', 'text-anchor': 'end'}, 'context'));
  }
  return h('div', {class: 'card'}, h('h3', null, 'Timeline ', h('span', {class: 'sub'}, `${dur(span)} · dotted lines mark a fresh conversation`)), g,
    spark ? det('usage:context', true, h('summary', null, 'eagent prompt size per call (green dots were mostly served from cache)' + (calls.length < allCalls ? ` · ${allCalls.toLocaleString()} calls, the largest of each moment shown` : '')), spark) : null);
}

// ---- timeline -----------------------------------------------------------------------
// The actors a log names, in a steady order: the one loop's first, then
// those of older sessions.
const ACTOR_ORDER = ['user', 'eagent', 'summarizer', 'harness', 'orchestrator', 'task', 'narrator'];
const orderActors = seen => [...ACTOR_ORDER.filter(a => seen.includes(a)), ...seen.filter(a => !ACTOR_ORDER.includes(a)).sort()];
function passesFilter(ev) {
  if (S.filters.size && !S.filters.has(ev.actor)) return false;
  if (S.search) { const q = S.search.trim().toLowerCase(); if (!(ev.type + ' ' + summary(ev) + ' ' + (ev.task || '')).toLowerCase().includes(q)) return false; }
  return true;
}
// The timeline is every event of the log, and a long session has a hundred
// thousand: it is drawn a page at a time, more as the reader scrolls. The
// local server filters and cuts the pages (and sends an event whole when
// its row is opened); a portable page pages the events it holds.
const TL_PAGE = 300;
function tlLocal(from) {
  const desc = S.order === 'desc', n = S.events.length;
  const page = {events: [], total: n, matched: 0, next: 0, actors: [...new Set(S.events.map(e => e.actor).filter(Boolean))]};
  for (let i = 0; i < n; i++) {
    const ev = S.events[desc ? n - 1 - i : i];
    if (!passesFilter(ev)) continue;
    page.matched++;
    if (from && (desc ? ev.seq >= from : ev.seq <= from)) continue;
    if (page.events.length === TL_PAGE) { if (!page.next) page.next = page.events[TL_PAGE - 1].seq; continue; }
    page.events.push(ev);
  }
  return page;
}
function tlFetch(from) {
  const p = new URLSearchParams({view: 'timeline', limit: TL_PAGE});
  if (from) p.set('from', from);
  if (S.order === 'desc') p.set('order', 'desc');
  if (S.filters.size) p.set('actor', [...S.filters].join(','));
  if (S.search.trim()) p.set('q', S.search.trim());
  return api(`/api/sessions/${S.sid}/events?${p}`);
}
let tlTimer = 0, tlWatch = null;
function tlLoad(fresh) {
  if (!$('.tl tbody')) return;
  let t = S.tl;
  if (fresh || !t) t = S.tl = {next: 0, total: 0, matched: 0, max: 0, busy: false, done: false, live: []};
  else if (t.busy || t.done) return;
  const apply = page => {
    const tb = $('.tl tbody');
    if (S.tl !== t || !tb) return; // a later filter, or another tab, won
    t.busy = false;
    if (fresh) tb.replaceChildren();
    tb.append(...page.events.map(tlRow));
    t.total = page.total; t.matched = page.matched; t.next = page.next; t.done = !page.next;
    for (const ev of page.events) if (ev.seq > t.max) t.max = ev.seq;
    if (page.actors && String(page.actors) !== String(S.tlActors)) { S.tlActors = page.actors; tlChips(); }
    const live = t.live; t.live = [];
    for (const ev of live) tlLive(ev); // what arrived while the page was read
    tlUpdateCount(); tlMore();
  };
  if (ARCHIVE) return apply(tlLocal(t.next));
  t.busy = true;
  const sid = S.sid;
  tlFetch(t.next).then(page => { if (S.sid === sid) apply(page); }, e => { t.busy = false; toast(e.message, 'bad'); });
}
// tlLive puts an event that just happened where the reader's order has it.
function tlLive(ev) {
  const t = S.tl, tb = $('.tl tbody'); if (!t || !tb) return;
  if (t.busy) { t.live.push(ev); return; }
  if (ev.seq <= t.max) return; // the page read already had it
  t.total++;
  if (ev.actor && S.tlActors && !S.tlActors.includes(ev.actor)) { S.tlActors = [...S.tlActors, ev.actor]; tlChips(); }
  if (passesFilter(ev)) {
    t.matched++;
    if (S.order === 'desc') { t.max = ev.seq; tb.prepend(tlRow(ev)); }
    else if (t.done) { t.max = ev.seq; tb.append(tlRow(ev)); }
  }
  tlUpdateCount();
}
function tlUpdateCount() {
  const t = S.tl, c = $('#tlcount'); if (!t || !c) return;
  const n = v => v.toLocaleString('en-US');
  c.textContent = t.matched === t.total ? `${n(t.total)} event${t.total === 1 ? '' : 's'}` : `${n(t.matched)} of ${n(t.total)} events`;
}
function tlChips() {
  const el = $('#tlactors'); if (!el) return;
  el.replaceChildren(...orderActors(S.tlActors || []).map(a => h('span', {class: 'chip' + (S.filters.has(a) ? ' on' : ''), role: 'button', tabindex: 0, 'aria-pressed': S.filters.has(a) ? 'true' : 'false',
    onclick: () => { S.filters.has(a) ? S.filters.delete(a) : S.filters.add(a); tlChips(); tlLoad(true); }}, a)));
}
// tlMore loads the next page when the reader nears the end of this one.
function tlMore() {
  const el = $('#tlmore'); if (!el) return;
  if (tlWatch) { tlWatch.disconnect(); tlWatch = null; }
  const t = S.tl;
  if (!t || t.done) { el.replaceChildren(); return; }
  el.replaceChildren(h('button', {class: 'small', type: 'button', onclick: () => tlLoad()}, 'Show more'));
  if (!window.IntersectionObserver) return;
  tlWatch = new IntersectionObserver(seen => { if (seen.some(e => e.isIntersecting)) tlLoad(); });
  tlWatch.observe(el);
}
function renderTimeline(pane) {
  pane.classList.remove('chat'); pane.style.padding = '';
  const search = h('input', {class: 'search', type: 'search', placeholder: 'search events…', 'aria-label': 'Search events', value: S.search,
    oninput: e => { S.search = e.target.value; clearTimeout(tlTimer); if (ARCHIVE) tlLoad(true); else tlTimer = setTimeout(() => tlLoad(true), 200); }});
  const order = h('button', {class: 'chip order', type: 'button', title: 'Change the order', onclick: () => { S.order = S.order === 'desc' ? 'asc' : 'desc'; if (!ARCHIVE) store('eagent.timeline.order', S.order); renderTab(); }}, S.order === 'desc' ? 'newest first' : 'oldest first');
  pane.replaceChildren(h('div', {class: 'filters'}, h('span', {class: 'sub'}, 'actor:'), h('span', {class: 'chips', id: 'tlactors'}), search, order, h('span', {class: 'sub', id: 'tlcount', style: 'margin-left:auto'})),
    h('table', {class: 'tl'}, h('thead', null, h('tr', null, h('th', null, '#'), h('th', null, 'time'), h('th', null, 'actor'), h('th', null, 'type'), h('th', null, 'what happened'))), h('tbody')),
    h('div', {class: 'tlmore', id: 'tlmore'}));
  tlChips();
  tlLoad(true);
}
function tlRow(ev) {
  const start = (ARCHIVE && when(S.detail?.started)) || (S.events.length ? new Date(S.events[0].ts) : new Date(ev.ts));
  const tr = h('tr', {class: 'row', onclick: () => {
      const open = tr.classList.toggle('open');
      if (!open) { if (tr.nextSibling && tr.nextSibling.classList.contains('detail')) tr.nextSibling.remove(); return; }
      const code = h('code', null, JSON.stringify(ev.data, null, 2));
      tr.after(h('tr', {class: 'detail'}, h('td', {colspan: 5}, h('div', {class: 'where'}, `${ev.file}:${ev.line} · ${fmtDate(ev.ts)}`), h('pre', {class: 'code'}, h('button', {class: 'copy', 'data-copy': '', type: 'button'}, 'Copy'), code))));
      // A row holds the head of a long event; the whole of it is read when the row is opened.
      if (ev.cut && !ARCHIVE) api(`/api/sessions/${S.sid}/events/${ev.seq}`).then(full => { ev.data = full.data; ev.cut = false; code.textContent = JSON.stringify(full.data, null, 2); }, () => {});
    }},
    h('td', {class: 'num'}, ev.seq), h('td', {class: 'num', title: fmtTime(ev.ts)}, rel(ev.ts, start)),
    h('td', {class: 'actor actor-' + ev.actor}, ev.actor, ev.task ? h('span', {class: 'tid'}, ev.task) : null),
    h('td', {class: 'type'}, ev.type), h('td', {class: 'sum', title: summary(ev)}, summary(ev)));
  return tr;
}
function argPreview(args) {
  if (!args || typeof args !== 'object') return String(args ?? '');
  for (const key of ['text', 'query', 'reason', 'action', 'instruction', 'profile', 'title', 'file', 'command', 'path']) if (typeof args[key] === 'string') return args[key];
  return JSON.stringify(args);
}
function summary(ev) {
  const d = ev.data || {};
  switch (ev.type) {
    case 'assistant': return [d.text, ...(d.tool_calls || []).map(t => `${t.name}(${clip(argPreview(t.args), 80)})`)].filter(Boolean).join(' | ');
    case 'tool.result': return `${d.name}${d.is_error ? ' ERROR' : ''} → ${clip(d.output, 200)}`;
    case 'user.message': case 'narrator.message': case 'narrator.question': case 'harness.message': case 'dossier': case 'steer': return clip(d.text, 240);
    case 'cwd.change': return 'working directory → ' + d.path;
    case 'turn.start': case 'turn.end': return d.reason || '';
    case 'thread.title': return titleNotice(d) || 'summary checked: nothing to change';
    case 'relay.start': return `${d.name} (${d.agent}) in ${d.dir}` + (d.model ? ` · ${d.model}` : '') + (d.effort ? ` ${d.effort}` : '');
    case 'relay.send': return `→ ${d.name} ${d.mode} from ${d.from}: ${clip(d.text, 200)}`;
    case 'relay.state': return `${d.name} ${d.state}` + (d.detail ? ': ' + clip(d.detail, 200) : '');
    case 'relay.progress': return `${d.name}: ${clip(d.text, 200)}`;
    case 'relay.turn': return `${d.name} finished a turn` + (d.tools ? ` (${d.tools} tools)` : '') + ': ' + clip(d.text, 200);
    case 'task.create': return `${d.id} ${d.title}`;
    case 'task.end': return `${d.id} ${d.status}: ${clip(d.summary, 200)}`;
    case 'proc.start': return `${d.handle} $ ${clip(d.command, 200)}`;
    case 'proc.exit': return `${d.handle} ${d.reason} exit=${d.exit_code}`;
    case 'yield': return (d.done ? 'DONE: ' : 'waiting: ') + (d.reason || '');
    case 'note': return clip(d.text, 240);
    case 'task.start': return `${d.id || ev.task} started`;
    case 'proc.pid': return `${d.handle} pid ${d.pid}`;
    case 'narrator.trim': return `narrator conversation trimmed from #${d.from_seq}` + (d.recap ? ': ' + clip(d.recap, 200) : '');
    case 'subsession.start': return `${d.file || 'conversation ' + ((d.index || 0) + 1)} (${d.reason})`;
    case 'session.start': return 'started' + (d.cwd ? ' in ' + d.cwd : '') + (d.config ? ' · ' + d.config : '');
    case 'session.resume': return 'resumed' + (d.closed && d.closed.length ? ' · ' + d.closed.join('; ') : '');
    case 'session.end': return 'ended' + (d.reason ? ` (${d.reason})` : '');
    case 'phone.thread': return 'mirrored to the phone' + (d.remote_mode ? ' (remote mode)' : '') + (d.external_id ? ' · ' + d.external_id : '');
    case 'relay.delivered': return `${d.name}: ` + (d.ok ? 'delivered' : d.outcome === 'not_sent' ? 'not sent' : 'not confirmed') + (d.detail ? ': ' + clip(d.detail, 200) : '');
    case 'relay.end': return `${d.name} stopped` + (d.reason ? ` (${d.reason})` : '');
    case 'relay.limit': return `${d.name} usage` + (d.exhausted ? ' ran out' : d.used_percent ? ` at ${Math.round(d.used_percent)}%` : '') + (d.window ? ` (${d.window})` : '') + (d.text ? ': ' + clip(d.text, 160) : '');
    case 'relay.autopilot': return d.off ? `autopilot off for ${d.name}` : `autopilot on for ${d.name}` + (d.instruction ? ': ' + clip(d.instruction, 200) : '');
    case 'schedule.create': return [d.id, d.kind, d.spec].filter(Boolean).join(' ') + (d.note ? ': ' + clip(d.note, 200) : '');
    case 'schedule.fire': return `${d.id} fired` + (d.note ? ': ' + clip(d.note, 200) : '');
    case 'schedule.cancel': return `${d.id} cancelled` + (d.reason ? ': ' + clip(d.reason, 200) : '');
    case 'user.answer': return clip(d.text, 240);
    case 'user.dismiss': return 'dismissed the question; nothing was sent';
    case 'error': return [d.where, d.text].filter(Boolean).join(': ');
    case 'route': return `${d.actor} → ${d.model}`;
    default: { const j = JSON.stringify(d); return j === '{}' ? '' : clip(j, 200); }
  }
}

// ---- config ---------------------------------------------------------------------------
async function renderConfig() {
  // The editor lives in config.js and shares this file's helpers through window.__eagent.
  if (!window.EagentConfig) { await new Promise(r => window.addEventListener('load', r, {once: true})); }
  return window.EagentConfig.render();
}
async function promptEditor(name) {
  let r; try { r = await api(`/api/prompts/${name}`); } catch (e) { toast(e.message, 'bad'); return; }
  const ta = h('textarea', {class: 'code', style: 'width:100%;min-height:50vh', spellcheck: 'false'}, r.text);
  const status = h('span', {class: 'sub'});
  const save = h('button', {class: 'primary', onclick: async () => { try { const x = await api(`/api/prompts/${name}`, {method: 'PUT', body: JSON.stringify({text: ta.value})}); status.textContent = 'saved as project override'; toast(`${name} saved`); r.source = x.source; } catch (e) { status.textContent = e.message; } }}, 'Save as override');
  const reset = h('button', {onclick: async () => { if (!await confirm('Remove the project override and go back to the built-in prompt?', {ok: 'Remove override', danger: true})) return; try { await api(`/api/prompts/${name}`, {method: 'DELETE'}); const x = await api(`/api/prompts/${name}`); ta.value = x.text; status.textContent = 'built-in restored'; renderConfig(); } catch (e) { status.textContent = e.message; } }}, 'Remove override');
  showModal(h('div', null, h('h2', null, name, ' ', h('span', {class: 'badge'}, r.source === 'built-in' ? 'built-in' : 'project override')), ta,
    h('div', {class: 'sub', style: 'margin-top:6px'}, 'Go template; variables depend on the prompt ({{.Project}}, {{.Instructions}}, {{.Interactive}}, {{.Persona}}, …). Changes apply to sessions started after saving.'),
    h('div', {class: 'foot'}, status, h('span', {class: 'grow'}), reset, h('button', {onclick: closeModal}, 'Close'), save)));
}

// ---- new session -------------------------------------------------------------------------
// A new session is a first message, the folder its agent starts in, the
// agent profile (the project's default preselected) and, optionally, that
// agent's model and effort. eagent's own model comes from the configuration.
// Only the message is asked for: who takes it and where sit behind one line
// that says what will happen, and opens to change it. opts.project starts
// it on the project's own configuration, not the server's --preset or
// --config.
let starterSeq = 0;
function starter(opts = {}) {
  const ta = h('textarea', {placeholder: 'What should the agent do? This is sent to it word for word.', 'aria-label': 'First message', rows: 3}, opts.project ? '' : S.newDraft);
  const dir = h('input', {type: 'text', placeholder: 'the project root', autocomplete: 'off', spellcheck: 'false', 'aria-label': 'Folder'});
  const agentSel = h('select', {'aria-label': 'Agent'}, h('option', {value: ''}, 'the default agent'));
  const listId = 'agent-models-' + (++starterSeq);
  const modelList = h('datalist', {id: listId});
  const model = h('input', {type: 'text', list: listId, autocomplete: 'off', spellcheck: 'false', 'aria-label': 'Its model'});
  const effortSel = h('select', {'aria-label': 'Its effort'});
  const what = h('span', null, 'the default agent');
  let agents = [];
  const picked = () => agents.find(a => a.name === agentSel.value);
  const describe = () => {
    const a = picked();
    const runs = [model.value.trim() || (a && a.model) || '', effortSel.value || (a && a.effort) || ''].filter(Boolean).join(' ');
    what.textContent = [a ? a.who : 'the default agent', runs, dir.value.trim() ? 'in ' + dir.value.trim() : ''].filter(Boolean).join(' · ');
  };
  const fill = () => {
    const a = picked();
    model.value = '';
    model.placeholder = a && a.model ? `${a.model} (its default)` : 'its own default';
    modelList.replaceChildren(...(a ? a.models : []).map(m => h('option', {value: m.id}, m.label && m.label !== m.id ? m.label : null)));
    effortSel.replaceChildren(h('option', {value: ''}, a && a.effort ? a.effort + ' (default)' : 'default'), ...(a ? a.efforts : []).map(e => h('option', {value: e}, e)));
    describe();
  };
  api('/api/agents').then(list => {
    agents = list || [];
    agentSel.replaceChildren(...agents.map(a => h('option', {value: a.name, selected: !!a.default}, (a.label && a.label.startsWith(a.who) ? a.label : a.who + (a.label ? ' · ' + a.label : '')) + (a.default ? ' (default)' : ''))));
    if (!agents.length) agentSel.append(h('option', {value: ''}, 'the default agent'));
    fill();
  }).catch(e => { agentSel.replaceChildren(h('option', {value: ''}, 'the default agent')); toast(e.message, 'bad'); });
  agentSel.addEventListener('change', fill);
  for (const el of [dir, model, effortSel]) { el.addEventListener('input', describe); el.addEventListener('change', describe); }
  const start = h('button', {class: 'primary go', type: 'submit'}, 'Start');
  const go = async () => {
    const prompt = ta.value.trim(); if (!prompt) { ta.focus(); return; }
    start.disabled = true;
    const body = {prompt, dir: dir.value.trim(), relay: agentSel.value, relay_model: model.value.trim(), relay_effort: effortSel.value, client: clientCaps()};
    if (opts.project) body.use_project = true;
    try {
      const r = await api('/api/sessions', {method: 'POST', body: JSON.stringify(body)});
      if (!opts.project) S.newDraft = '';
      if (opts.modal) closeModal();
      await loadSessions(); location.hash = `#/s/${r.id}/chat`;
    } catch (e) { toast(e.message, 'bad'); start.disabled = false; }
  };
  ta.addEventListener('keydown', e => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) { e.preventDefault(); go(); } });
  ta.addEventListener('input', () => { if (!opts.project) S.newDraft = ta.value; if (opts.grow) { ta.style.height = 'auto'; ta.style.height = Math.min(window.innerHeight * 0.46, Math.max(104, ta.scrollHeight)) + 'px'; } });
  const panel = h('div', {class: 'setup-panel hidden'},
    h('label', null, h('span', {class: 'eyebrow'}, 'Agent'), agentSel),
    h('label', null, h('span', {class: 'eyebrow'}, 'Folder'), dir),
    h('label', null, h('span', {class: 'eyebrow'}, 'Its model'), model, modelList),
    h('label', null, h('span', {class: 'eyebrow'}, 'Its effort'), effortSel));
  const setup = h('button', {class: 'ghost setup', type: 'button', 'aria-expanded': 'false', title: 'Who takes it, on which model, in which folder', onclick: () => { const shut = panel.classList.toggle('hidden'); setup.setAttribute('aria-expanded', String(!shut)); if (!shut) agentSel.focus(); }}, what, icon('down'));
  const el = h('form', {class: 'starter', onsubmit: e => { e.preventDefault(); go(); }}, ta, panel,
    h('div', {class: 'bar'}, setup, h('span', {class: 'grow'}), h('span', {class: 'sub kbdhint'}, h('kbd', null, 'Ctrl'), h('kbd', null, '↵')), opts.modal ? h('button', {type: 'button', onclick: closeModal}, 'Cancel') : null, start));
  return {el, focus: () => ta.focus()};
}
async function newSessionDialog(opts = {}) {
  const s = starter({...opts, modal: true});
  showModal(h('div', null, h('h2', null, 'New session'), opts.project ? h('p', {class: 'sub'}, 'It runs on the project\'s configuration as saved.') : null, s.el));
  s.focus();
}

// ---- overlays ------------------------------------------------------------------------------
let modalClosed = null;
function showModal(content, opts = {}) {
  const m = $('#modal');
  if (modalClosed) { const f = modalClosed; modalClosed = null; f(); }
  modalClosed = opts.onclose || null;
  m.replaceChildren(h('div', {class: 'box' + (opts.cls ? ' ' + opts.cls : '')}, content));
  m.classList.remove('hidden');
  m.onclick = e => { if (e.target === m) closeModal(); };
}
function closeModal() {
  const m = $('#modal'); if (!m) return;
  m.classList.add('hidden');
  if (modalClosed) { const f = modalClosed; modalClosed = null; f(); }
}
// confirm asks a yes-or-no question over the page, above any open dialog,
// and answers when the reader does. Escape and a click outside say no.
function confirm(text, opts = {}) {
  return new Promise(resolve => {
    const done = yes => { document.removeEventListener('keydown', key, true); layer.remove(); resolve(yes); };
    const key = e => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); done(false); } else if (e.key === 'Enter') { e.preventDefault(); e.stopPropagation(); done(true); } };
    const yes = h('button', {class: opts.danger ? 'danger' : 'primary', onclick: () => done(true)}, opts.ok || 'OK');
    const layer = h('div', {class: 'modal confirm', role: 'alertdialog', 'aria-modal': 'true', onclick: e => { if (e.target === layer) done(false); }},
      h('div', {class: 'box narrow'}, h('p', null, text), h('div', {class: 'foot'}, h('button', {onclick: () => done(false)}, 'Cancel'), yes)));
    document.body.append(layer);
    document.addEventListener('keydown', key, true);
    yes.focus();
  });
}
function showKeys() {
  const row = (keys, what) => h('div', {class: 'krow'}, h('span', null, ...keys.map(x => h('kbd', null, x))), h('span', null, what));
  showModal(h('div', null, h('h2', null, 'Keyboard'),
    h('div', {class: 'klist'},
      row(['n'], 'New session'), row(['s'], 'Search sessions'), row(['j', 'k'], 'Next and previous session'),
      row(['/'], 'Write a message'), row(['1', '2', '3', '4'], 'Chat, Usage, Timeline, Settings'), row(['g'], 'Configuration'), row(['?'], 'This list'), row(['Esc'], 'Close what is open')),
    h('div', {class: 'foot'}, h('button', {onclick: closeModal}, 'Close'))), {cls: 'narrow'});
}

// ---- theme, notifications -------------------------------------------------------------------
function applyTheme() {
  const t = stored('eagent.theme');
  if (t === 'light' || t === 'dark') document.documentElement.dataset.theme = t; else delete document.documentElement.dataset.theme;
  const b = $('#btn-theme'); if (!b) return;
  b.replaceChildren(icon(t === 'light' ? 'sun' : t === 'dark' ? 'moon' : 'auto'));
  b.title = 'Theme: ' + (t === 'light' ? 'light' : t === 'dark' ? 'dark' : 'follows the system') + '. Click to change.';
}
function cycleTheme() {
  const t = stored('eagent.theme');
  store('eagent.theme', t === 'light' ? 'dark' : t === 'dark' ? null : 'light');
  applyTheme();
}
function drawBell() {
  const b = $('#btn-bell'); if (!b) return;
  if (!('Notification' in window)) { b.classList.add('hidden'); return; }
  const on = notifyOn();
  b.replaceChildren(icon(on ? 'bell' : 'belloff'));
  b.classList.toggle('on', on);
  b.title = on ? 'Notifications are on: a question, and what eagent says while this tab is in the background. Click to turn off.' : Notification.permission === 'denied' ? 'Notifications are blocked for this page in the browser\'s settings.' : 'Notify me when eagent has a question or says something while this tab is in the background.';
}
async function toggleBell() {
  if (!('Notification' in window)) return;
  if (Notification.permission === 'default') { try { await Notification.requestPermission(); } catch (e) {} store('eagent.notify', '1'); }
  else if (Notification.permission === 'granted') store('eagent.notify', notifyOn() ? '0' : '1');
  else toast('Notifications are blocked for this page in the browser\'s settings.', 'warn');
  drawBell();
}

// ---- keyboard --------------------------------------------------------------------------------
function stepSession(by) {
  if (!S.sessions.length) return;
  const order = [...S.sessions.filter(s => s.alive), ...S.sessions.filter(s => !s.alive)];
  const i = order.findIndex(s => s.id === S.sid);
  const next = order[i < 0 ? 0 : Math.min(order.length - 1, Math.max(0, i + by))];
  if (next) location.hash = `#/s/${next.id}/chat`;
}
document.addEventListener('keydown', e => {
  if (ARCHIVE) return;
  const typing = ['INPUT', 'TEXTAREA', 'SELECT'].includes(document.activeElement?.tagName);
  if (e.key === 'Escape') { if (typing && document.activeElement.id === 'q' && S.q) { S.q = ''; document.activeElement.value = ''; renderSessions(); } closeModal(); return; }
  if (typing || e.metaKey || e.ctrlKey || e.altKey) return;
  if (e.key === 'n') { e.preventDefault(); newSession(); }
  else if (e.key === '/' && S.sid) { e.preventDefault(); location.hash = `#/s/${S.sid}/chat`; setTimeout(() => $('#input')?.focus(), 50); }
  else if (e.key === '/' || e.key === 's') { e.preventDefault(); if (e.key === 's') { document.body.classList.add('at-list'); document.body.classList.remove('at-main'); $('#q')?.focus(); } else $('.starter textarea')?.focus(); }
  else if (['1', '2', '3', '4'].includes(e.key) && S.sid && TABS[+e.key - 1]) { location.hash = `#/s/${S.sid}/${TABS[+e.key - 1]}`; }
  else if (e.key === 'g') { location.hash = '#/config'; }
  else if (e.key === 'j') stepSession(1);
  else if (e.key === 'k') stepSession(-1);
  else if (e.key === '?') showKeys();
});

// ---- render root -------------------------------------------------------------------------
// newSession opens the page a session is started from, with its box ready.
function newSession() {
  if (S.tab === 'new' || (S.tab === 'home' && window.innerWidth > 760)) { $('.starter textarea')?.focus(); return; }
  location.hash = '#/new';
}
function renderHomeCards() {
  const el = $('#home-cards'); if (!el) return;
  const live = S.sessions.filter(s => s.alive);
  const recent = S.sessions.filter(s => !s.alive).slice(0, Math.max(0, 4 - live.length));
  const card = s => h('a', {class: 'jumpcard' + (s.status === 'awaiting-input' ? ' ask' : ''), href: `#/s/${s.id}/chat`},
    h('span', {class: 'jt'}, h('b', null, sessionName(s, 90)), s.description ? h('span', null, s.description) : null),
    h('span', {class: 'state ' + s.status}, h('i', {class: 'd'}), stateWord(s.status)));
  el.replaceChildren(...(live.length ? [h('div', {class: 'group'}, h('div', {class: 'eyebrow'}, 'Active now'), h('div', {class: 'cards'}, ...live.map(card)))] : []),
    ...(recent.length ? [h('div', {class: 'group'}, h('div', {class: 'eyebrow'}, 'Recent'), h('div', {class: 'cards'}, ...recent.map(card)))] : []));
}
function renderHome() {
  closeStream(); S.detail = null; renderLive();
  const s = starter({grow: true});
  $('#main').replaceChildren(h('div', {class: 'home'}, h('div', {class: 'home-inner'},
    h('a', {class: 'btn icon-btn back', href: '#/', title: 'All sessions', 'aria-label': 'All sessions', ic: 'back'}),
    h('h1', null, 'What should the ', h('em', null, 'agent'), ' do?'),
    h('p', {class: 'lede'}, 'Your words go to it as you wrote them. eagent watches its terminal, tells you what matters, and asks when a decision is yours.'),
    s.el,
    h('div', {id: 'home-cards'}))));
  renderHomeCards();
  if (window.innerWidth > 760 || S.tab === 'new') s.focus();
}
function render() {
  // On a narrow screen the list and what is open are two pages.
  document.body.classList.toggle('at-list', S.tab === 'home');
  document.body.classList.toggle('at-main', S.tab !== 'home');
  $('#nav-config')?.classList.toggle('active', S.tab === 'config');
  S.listKey = '';
  renderSessions();
  if (S.tab === 'config') { document.title = 'Configuration · eagent'; return renderConfig(); }
  if (!S.sid) return renderHome();
  if (S.detail && S.detail.id === S.sid) { renderSessionShell(); renderTab(); renderLive(); return; }
  openSession(S.sid);
}

window.__eagent = {$, h, api, toast, toastHost, showModal, closeModal, confirm, newSessionDialog, promptEditor, reloadSession, shortModel, k, money, dur, clip, S, renderLive, renderTools, renderAgents, closeStream, loadSessions};

let resizeTimer = null;
window.addEventListener('resize', () => { clearTimeout(resizeTimer); resizeTimer = setTimeout(() => { if (S.sid && S.tab === 'usage') renderTab(); }, 150); });

// The portable archive uses these exact session renderers and stylesheet.
// It supplies replayed data directly; no local server or browser storage is used.
if (ARCHIVE) {
  window.EagentSessionView = {
    state: () => ({open: [...S.open].slice(-200), closed: [...S.closed].slice(-200)}),
    restore(saved) {
      for (const key of ['open', 'closed']) S[key] = new Set(Array.isArray(saved?.[key]) ? saved[key].filter(v => typeof v === 'string' && v.length < 200).slice(-200) : []);
    },
    render(pane, detail, events, tab) {
      S.sid = detail.id; S.detail = {...detail, alive: false}; S.events = events;
      S.lastTitle = markTitles(events, '');
      S.tab = tab; S.search = ''; S.filters.clear();
      if (tab === 'usage') renderUsage(pane);
      else if (tab === 'timeline') renderTimeline(pane);
      else renderChat(pane);
    },
  };
  return;
}

// ---- boot --------------------------------------------------------------------------------
for (const el of document.querySelectorAll('[data-ic]')) el.replaceWith(icon(el.dataset.ic));
$('#btn-new').onclick = newSession;
$('#btn-theme').onclick = cycleTheme;
$('#btn-bell').onclick = toggleBell;
$('#btn-keys').onclick = showKeys;
$('#q').addEventListener('input', e => { S.q = e.target.value; renderSessions(); });
applyTheme();
drawBell();
api('/api/health').then(hh => { $('#project').textContent = '\u200e' + hh.project; $('#project').title = hh.project; }).catch(() => {});
loadSessions().then(route);
setInterval(loadSessions, 15000);
})();
