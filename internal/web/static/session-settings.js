/* eagent live session settings view (#/s/<id>/settings).
   Loaded by index.html only (never inlined into portable archives or remote
   settings iframes); shares app.js helpers through window.__eagent. */
(() => {
'use strict';
const X = window.__eagent;
if (!X) return;
const {h, api, toast, showModal, closeModal, confirm, reloadSession, shortModel, $} = X;

const ENGINE_LABELS = {lmstudio: 'LM Studio', loom: 'Loom', llamacpp: 'llama.cpp', vllm: 'vLLM', sglang: 'SGLang', ollama: 'Ollama'};
const EFFORT_HELP = {
  none: 'Turns reasoning off (or sends no thinking block where supported).',
  minimal: 'Barely any thinking before answering.',
  low: 'A little thinking. The usual choice for eagent: it is called often.',
  medium: 'Balanced.',
  high: 'Thinks at length. Slower and pricier.',
  xhigh: 'Very long thinking. Only worth it for hard problems.',
  max: 'The model thinks as long as it wants.',
};
const ROUTE_META = {
  eagent: {cls: 'model', name: 'eagent', role: 'The model eagent runs on. Swaps between model calls; any call in flight finishes on its current route.'},
  summarizer: {cls: 'summarizer', name: 'Summarizer', role: 'Dedicated model for thread titles and summaries. Swaps between summary calls.'},
};

let L = null;
let loadSeq = 0;

const clone = v => JSON.parse(JSON.stringify(v));
const ctx = n => !n ? '' : n >= 1e6 ? `${(n / 1e6).toFixed(n % 1e6 ? 1 : 0)}M` : `${Math.round(n / 1000)}k`;
const trimNum = n => n >= 10 ? n.toFixed(0) : n >= 1 ? n.toFixed(2).replace(/\.?0+$/, '') : n.toFixed(3).replace(/\.?0+$/, '');

function normalizeValues(v) {
  const routes = {};
  for (const k of ['eagent', 'summarizer']) {
    if (v && v.routes && v.routes[k]) {
      routes[k] = {
        provider: v.routes[k].provider || '',
        model: v.routes[k].model || '',
        effort: v.routes[k].effort || '',
      };
    }
  }
  const relays = {};
  if (v && v.relays) {
    for (const name of Object.keys(v.relays).sort()) {
      const r = v.relays[name];
      relays[name] = {
        agent: r.agent || '',
        model: r.model || '',
        effort: r.effort || '',
        default_model: r.default_model || '',
        default_effort: r.default_effort || '',
        waiting: !!r.waiting,
      };
    }
  }
  return {
    config: (v && v.config) || '',
    tick_seconds: v ? v.tick_seconds : 30,
    quiet_seconds: v ? v.quiet_seconds : 300,
    routes,
    relays,
  };
}

function providerByID(id) { return (L && L.cat && L.cat.providers || []).find(p => p.id === id) || null; }
function modelLookup(providerID, modelID) { return (L && L.cat && L.cat.models || []).find(m => m.provider === providerID && m.id === modelID) || null; }
function keyReady(env) { return !env || !!(L && L.cat && L.cat.keys && L.cat.keys[env]); }
function effortOrder() { return (L && L.cat && L.cat.effort_order) || ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max']; }

function nearestEffort(offered, want) {
  if (!offered || !offered.length) return want;
  const order = effortOrder();
  const at = e => order.indexOf(e);
  const w = at(want);
  if (w < 0) return offered.includes('medium') ? 'medium' : offered[Math.floor(offered.length / 2)];
  return offered.reduce((best, e) => {
    const d = Math.abs(at(e) - w), bd = Math.abs(at(best) - w);
    return d < bd || (d === bd && at(e) < at(best)) ? e : best;
  });
}

function configSuggestion(name) {
  return (L && L.data && L.data.configs || []).find(c => c.value === name) || null;
}

function routesMatchConfig(routes, name) {
  const c = configSuggestion(name);
  if (!c || !c.implies) return false;
  for (const [k, v] of Object.entries(c.implies)) {
    const m = k.match(/^\/routes\/([^/]+)\/(provider|model|effort)$/);
    if (!m) continue;
    const rt = routes[m[1]];
    if (!rt || rt[m[2]] !== v) return false;
  }
  return true;
}

function buildEdits() {
  if (!L || !L.loaded || !L.draft) return [];
  const edits = [];
  const a = L.loaded, b = L.draft;
  const choseCfg = !!L.chosenConfig && (L.chosenConfig !== a.config || JSON.stringify(b.routes) !== JSON.stringify(a.routes));
  const implied = choseCfg ? (configSuggestion(L.chosenConfig)?.implies || {}) : {};
  if (choseCfg) {
    edits.push({op: 'set', key: '/config', value: L.chosenConfig});
  }
  for (const who of Object.keys(b.routes)) {
    const base = {
      provider: choseCfg && implied[`/routes/${who}/provider`] !== undefined ? implied[`/routes/${who}/provider`] : a.routes[who].provider,
      model: choseCfg && implied[`/routes/${who}/model`] !== undefined ? implied[`/routes/${who}/model`] : a.routes[who].model,
      effort: choseCfg && implied[`/routes/${who}/effort`] !== undefined ? implied[`/routes/${who}/effort`] : a.routes[who].effort,
    };
    const cur = b.routes[who];
    if (cur.provider !== base.provider || cur.model !== base.model) {
      if (cur.provider) edits.push({op: 'set', key: `/routes/${who}/provider`, value: cur.provider});
      edits.push({op: 'set', key: `/routes/${who}/model`, value: cur.model});
    }
    if (cur.effort !== base.effort && cur.effort) {
      edits.push({op: 'set', key: `/routes/${who}/effort`, value: cur.effort});
    }
  }
  for (const name of Object.keys(b.relays)) {
    const ra = a.relays[name] || {}, rb = b.relays[name] || {};
    for (const f of ['model', 'effort']) {
      const va = String(ra[f] || '').trim(), vb = String(rb[f] || '').trim();
      if (va !== vb) {
        if (!vb) edits.push({op: 'unset', key: `/relays/${name}/${f}`});
        else edits.push({op: 'set', key: `/relays/${name}/${f}`, value: vb});
      }
    }
  }
  const tickA = Number(a.tick_seconds), tickB = Number(b.tick_seconds);
  if (!isNaN(tickB) && Math.round(tickB) !== tickA) {
    edits.push({op: 'set', key: '/tick_seconds', value: Math.round(tickB)});
  }
  const quietA = Number(a.quiet_seconds), quietB = Number(b.quiet_seconds);
  if (!isNaN(quietB) && Math.round(quietB) !== quietA) {
    edits.push({op: 'set', key: '/quiet_seconds', value: Math.round(quietB)});
  }
  return edits;
}

function summarizeEdits(edits) {
  const seen = new Set(), out = [];
  for (const e of edits) {
    let label = e.key;
    if (e.key === '/config') label = `preset ${String(e.value || '').replace(/^bundle:/, '')}`;
    else if (e.key.startsWith('/routes/eagent/')) label = 'eagent route';
    else if (e.key.startsWith('/routes/summarizer/')) label = 'summarizer route';
    else if (e.key.startsWith('/relays/')) {
      const name = e.key.split('/')[2];
      const who = (L && L.data && L.data.relays && L.data.relays[name] && L.data.relays[name].who) || name;
      label = `${who} model/effort`;
    } else if (e.key === '/tick_seconds') label = 'progress look interval';
    else if (e.key === '/quiet_seconds') label = 'longest silence';
    if (!seen.has(label)) { seen.add(label); out.push(label); }
  }
  return out;
}

function dirty() { return buildEdits().length > 0; }
function reset() { L = null; }

async function load(sid, opts = {}) {
  const seq = ++loadSeq;
  const [data, cat] = await Promise.all([
    api(`/api/sessions/${encodeURIComponent(sid)}/settings`),
    L && L.cat && !opts.freshCatalog ? Promise.resolve(L.cat) : api('/api/catalog'),
  ]);
  if (seq !== loadSeq || X.S.sid !== sid) return false;
  const norm = data.available && data.values ? normalizeValues(data.values) : null;
  L = {
    sid,
    data,
    cat,
    loaded: norm ? clone(norm) : null,
    draft: norm ? clone(norm) : null,
    chosenConfig: '',
    error: '',
    busy: false,
  };
  return true;
}

async function render(pane, sid) {
  pane.className = 'pane cfgpage ss-page';
  pane.style.padding = '';
  if (!L || L.sid !== sid) {
    pane.replaceChildren(h('div', {class: 'empty'}, h('h2', null, 'Session settings'), h('p', {class: 'sub'}, 'Loading…')));
    try {
      const ok = await load(sid, {freshCatalog: true});
      if (!ok || X.S.sid !== sid || X.S.tab !== 'settings') return;
    } catch (e) {
      if (X.S.sid !== sid || X.S.tab !== 'settings') return;
      pane.replaceChildren(h('div', {class: 'empty'}, h('h2', null, 'Session settings unavailable'), h('p', null, e.message)));
      return;
    }
  }
  draw(pane);
}

async function refresh(opts = {}) {
  if (!X.S.sid || X.S.tab !== 'settings') return;
  if (!opts.force && dirty()) return;
  const sid = X.S.sid;
  try {
    const ok = await load(sid, opts);
    if (ok && X.S.sid === sid && X.S.tab === 'settings') {
      const pane = $('#pane');
      if (pane) draw(pane);
    }
  } catch { /* ignore background refresh errors */ }
}

function draw(pane = $('#pane')) {
  if (!pane || !L) return;
  const y = pane.scrollTop;
  const body = h('div', {class: 'cfg-body ss-body'});
  body.append(reloadCard());
  if (!L.data.available || !L.draft) {
    body.append(unavailableCard());
    pane.replaceChildren(body);
    pane.scrollTop = y;
    return;
  }
  if (L.error) {
    body.append(h('div', {class: 'banner bad'}, h('b', null, 'Could not apply live settings'), h('div', {class: 'sub'}, L.error)));
  }
  body.append(configCard());
  const routeCards = ['eagent', 'summarizer'].filter(k => L.draft.routes[k]).map(k => routeCard(k));
  body.append(h('div', {class: 'routes'}, ...routeCards));
  if (!L.draft.routes.summarizer) {
    body.append(h('p', {class: 'sub ss-note'}, 'Summaries run inline on eagent\u2019s model in this session. To switch to a dedicated summarizer, change it in ', h('a', {href: '#/config'}, 'Configuration'), ' and reload the session.'));
  }
  if (Object.keys(L.draft.relays).length) {
    body.append(relaysCard());
  }
  body.append(progressCard());
  pane.replaceChildren(body, saveBar());
  pane.scrollTop = y;
}

function reloadCard() {
  const d = L.data;
  const p = d.project || {};
  const summaryBits = [];
  if (p.config) summaryBits.push(p.config.replace(/^bundle:/, ''));
  if (p.model) summaryBits.push(shortModel(p.model) + (p.effort ? ' · ' + p.effort : ''));
  if (p.provider) summaryBits.push(p.provider);
  const cfgLabel = summaryBits.length ? summaryBits.join(' · ') : 'project defaults';

  const card = h('div', {class: 'card ss-reload-card'});
  const actions = h('div', {class: 'ss-reload-acts'});
  if (!d.alive) {
    const resumeBtn = h('button', {class: 'primary', onclick: async () => {
      resumeBtn.disabled = true;
      try {
        await api(`/api/sessions/${encodeURIComponent(L.sid)}/resume`, {method: 'POST', body: '{}'});
        toast('Session resuming');
        await X.loadSessions();
        setTimeout(() => refresh({force: true}), 500);
      } catch (e) { toast(e.message, 'bad'); resumeBtn.disabled = false; }
    }}, 'Resume session');
    actions.append(resumeBtn, h('a', {class: 'btn', href: '#/config'}, 'Project configuration'));
  } else {
    const reloadBtn = h('button', {
      class: 'primary',
      id: 'ss-reload-btn',
      ic: 'reload',
      disabled: !d.hosted || !!p.load_error || L.busy,
      title: !d.hosted ? 'This session is running in another process and cannot be reloaded from the web UI.' : 'Restart eagent on the latest saved configuration without stopping your coding agent(s)',
      onclick: async () => {
        L.busy = true; draw();
        try {
          const ok = await reloadSession(L.sid, {confirm: false, useProject: false, button: reloadBtn});
          if (ok) await refresh({force: true, freshCatalog: true});
        } finally { L.busy = false; draw(); }
      },
    }, 'Reload session');
    actions.append(reloadBtn);
    if (d.hosted && p.server_flags) {
      const projBtn = h('button', {
        disabled: !!p.load_error || L.busy,
        title: 'Ignore the server\u2019s --preset / --config flag and reload from .agents/eagent/config.json',
        onclick: async () => {
          L.busy = true; draw();
          try {
            const ok = await reloadSession(L.sid, {confirm: false, useProject: true, button: projBtn});
            if (ok) await refresh({force: true, freshCatalog: true});
          } finally { L.busy = false; draw(); }
        },
      }, 'Reload from project file');
      actions.append(projBtn);
    }
    actions.append(h('a', {class: 'btn', href: '#/config'}, 'Edit project config'));
  }

  card.append(
    h('div', {class: 'ss-reload-row'},
      h('div', {class: 'ss-reload-text'},
        h('h3', null, 'Reload from saved configuration', h('span', {class: 'badge mono'}, cfgLabel)),
        h('p', {class: 'sub'}, d.alive
          ? (d.hosted
            ? 'Restarts eagent on the latest saved configuration (models, prompts, fallbacks, summarizer mode, phone mirror) while keeping your coding agent running untouched.'
            : 'This session is running in another terminal process, so it cannot be reloaded from the web server. You can still adjust its live settings below.')
          : 'This session is not running. Resume it to pick up the current project configuration.')),
      actions));
  if (p.server_flags && d.alive && d.hosted) {
    const flag = p.server_bundle ? `--config ${p.server_bundle}` : `--preset ${p.server_preset}`;
    card.append(h('div', {class: 'sub warn-text', style: 'margin-top:6px'}, `This server was started with ${flag}. “Reload session” uses that; “Reload from project file” uses .agents/eagent/config.json instead.`));
  }
  if (p.load_error) {
    card.append(h('div', {class: 'problem error'}, `Project configuration error: ${p.load_error}`));
  }
  return card;
}

function unavailableCard() {
  return h('div', {class: 'card'},
    h('h3', null, 'Live session controls'),
    h('p', {class: 'sub'}, L.data.reason || 'Live settings are unavailable for this session.'),
    L.data.alive ? h('div', {class: 'row'}, h('button', {class: 'small', onclick: () => refresh({force: true})}, 'Check again')) : null);
}

function configCard() {
  const configs = L.data.configs || [];
  const presets = configs.filter(c => !c.value.startsWith('bundle:'));
  const bundles = configs.filter(c => c.value.startsWith('bundle:'));
  const activeName = L.draft.config;
  const matched = activeName && routesMatchConfig(L.draft.routes, activeName);
  const pickCfg = c => {
    L.draft.config = c.value;
    L.chosenConfig = c.value;
    L.error = '';
    if (c.implies) {
      for (const [k, v] of Object.entries(c.implies)) {
        const m = k.match(/^\/routes\/([^/]+)\/(provider|model|effort)$/);
        if (m && L.draft.routes[m[1]]) L.draft.routes[m[1]][m[2]] = v;
      }
    }
    draw();
  };
  const chip = c => h('button', {
    type: 'button',
    class: 'chip-btn' + (matched && activeName === c.value ? ' on' : ''),
    title: c.detail || c.value,
    onclick: () => pickCfg(c),
  }, c.label || c.value);

  return h('div', {class: 'card quick'},
    h('h3', null,
      'Live configuration',
      matched ? h('span', {class: 'badge completed'}, activeName.replace(/^bundle:/, '')) : h('span', {class: 'badge'}, 'Custom'),
      h('span', {class: 'grow'}),
      h('span', {class: 'sub'}, 'This session only · project defaults stay unchanged'),
      h('button', {class: 'small', type: 'button', onclick: savePresetDialog, title: 'Save this session\u2019s models and settings as a reusable preset in this project'}, '+ Save as preset…')),
    h('div', {class: 'chips'}, ...presets.map(chip)),
    bundles.length ? h('div', {class: 'chips bundles'}, h('span', {class: 'sub'}, 'saved presets'), ...bundles.map(chip)) : null);
}

function routeCard(who) {
  const meta = ROUTE_META[who] || {cls: '', name: who, role: ''};
  const rt = L.draft.routes[who];
  const orig = L.loaded.routes[who];
  const prov = providerByID(rt.provider);
  const m = modelLookup(rt.provider, rt.model);
  const card = h('div', {class: 'card route ' + meta.cls});

  const provLabel = prov ? prov.label : (rt.provider || 'custom address');
  const modelLabel = m ? m.label : (rt.model || 'choose model');
  const kReady = prov ? keyReady(prov.key_env) : true;
  const pickBtn = h('button', {
    type: 'button',
    class: 'pick',
    onclick: () => openRoutePicker(card, who),
  },
    h('span', {class: 'pk'},
      h('span', {class: 'kdot' + (kReady ? ' on' : ''), title: prov && prov.key_env ? (kReady ? `$${prov.key_env} is set` : `$${prov.key_env} is not set`) : 'no key required'}),
      h('b', null, modelLabel),
      h('span', {class: 'sub'}, provLabel)),
    h('span', {class: 'caret'}, '▾'));

  const modelChanged = rt.provider !== orig.provider || rt.model !== orig.model;
  const efforts = (m && m.efforts && m.efforts.length) ? m.efforts : effortOrder();
  const checked = !!(m && m.efforts && m.efforts.length);
  const seg = h('div', {class: 'seg' + (checked ? '' : ' unchecked')},
    ...efforts.map(e => h('button', {
      type: 'button',
      class: rt.effort === e ? 'on' : '',
      title: EFFORT_HELP[e] || e,
      onclick: () => { rt.effort = e; L.error = ''; draw(); },
    }, h('span', {class: 'e'}, e))));

  const priceParts = [];
  if (prov && prov.custom) {
    priceParts.push(ENGINE_LABELS[prov.engine] ? `${ENGINE_LABELS[prov.engine]} · local server` : 'custom server');
    if (m && m.context) priceParts.push(`${ctx(m.context)} context`);
  } else if (m) {
    if (m.price) priceParts.push(`$${trimNum(m.price.in)} in · $${trimNum(m.price.out)} out per M tokens`);
    if (m.context) priceParts.push(`${ctx(m.context)} context`);
    if (m.vision) priceParts.push('sees images');
  } else if (!rt.provider) {
    priceParts.push('custom server URL from this session\u2019s startup configuration');
  }

  // Direct entry fallback (useful for custom servers without /models).
  const provSel = h('select', {
    'aria-label': `${meta.name} provider`,
    onchange: ev => { rt.provider = ev.target.value; L.error = ''; draw(); },
  },
    !rt.provider ? h('option', {value: '', selected: true}, '(session custom URL)') : null,
    ...(L.cat.providers || []).map(p => h('option', {value: p.id, selected: p.id === rt.provider}, p.label)));
  const modelIn = h('input', {
    class: 'search',
    type: 'text',
    'aria-label': `${meta.name} model ID`,
    value: rt.model,
    placeholder: 'model id',
    onchange: ev => { const v = ev.target.value.trim(); if (v) { rt.model = v; L.error = ''; draw(); } },
  });

  const effortNotes = [];
  if (!rt.effort) effortNotes.push(h('span', {class: 'src'}, 'Provider default (no reasoning effort sent) — click a level above to override.'));
  else effortNotes.push(h('span', {class: 'src'}, EFFORT_HELP[rt.effort] || ''));
  if (rt.effort !== orig.effort) effortNotes.push(h('span', {class: 'src edited'}, 'edited'));

  card.append(
    h('div', {class: 'rhead'},
      h('h3', null, h('span', {class: 'swatch'}), meta.name, prov && prov.key_env && !kReady ? h('span', {class: 'badge failed'}, `no $${prov.key_env}`) : null)),
    h('p', {class: 'sub role'}, meta.role),
    priceParts.length ? h('div', {class: 'sub price'}, priceParts.join(' · ')) : null,
    h('div', {class: 'field'},
      h('label', null, 'Model'),
      h('div', {class: 'ctl'}, pickBtn),
      h('div', {class: 'notes'}, modelChanged ? h('span', {class: 'src edited'}, 'edited') : h('span', {class: 'src'}, `${rt.model}`))),
    h('div', {class: 'field'},
      h('label', null, 'Reasoning effort'),
      h('div', {class: 'ctl'}, seg),
      h('div', {class: 'notes'}, ...effortNotes)),
    h('details', null,
      h('summary', null, 'Enter provider & model ID directly'),
      h('div', {class: 'adv'},
        h('div', {class: 'field'}, h('label', null, 'Provider'), h('div', {class: 'ctl'}, provSel)),
        h('div', {class: 'field'}, h('label', null, 'Model ID'), h('div', {class: 'ctl'}, modelIn)))));
  return card;
}

function openRoutePicker(card, who) {
  document.querySelectorAll('.picker').forEach(p => p.remove());
  const rt = L.draft.routes[who];
  const input = h('input', {class: 'search', placeholder: 'Search models or providers…', autocomplete: 'off'});
  const list = h('div', {class: 'plist'});
  const pop = h('div', {class: 'picker'}, h('div', {class: 'phead'}, input, h('button', {class: 'ghost small', type: 'button', onclick: close}, 'esc')), list);
  function close() { pop.remove(); document.removeEventListener('mousedown', outside, true); }
  function outside(ev) { if (!pop.contains(ev.target)) close(); }
  function choose(m) {
    rt.provider = m.provider;
    rt.model = m.id;
    if (rt.effort && m.efforts && m.efforts.length && !m.efforts.includes(rt.effort)) {
      rt.effort = nearestEffort(m.efforts, rt.effort);
    }
    L.error = '';
    close();
    draw();
  }
  function fill() {
    const q = input.value.trim().toLowerCase();
    let rows = (L.cat.models || []).map(m => ({m, p: providerByID(m.provider)})).filter(({m, p}) => p && (!q || `${m.label} ${m.id} ${m.family} ${p.label} ${p.id} ${p.engine || ''} ${p.custom ? 'local custom' : ''} ${(m.note || '')}${m.live ? ' live' : ''}`.toLowerCase().includes(q)));
    rows.sort((x, y) => (!!y.p.custom - !!x.p.custom) || (keyReady(y.p.key_env) - keyReady(x.p.key_env)) || (x.p.custom ? x.p.label.localeCompare(y.p.label) || x.m.id.localeCompare(y.m.id) : x.m.family.localeCompare(y.m.family) || ((x.m.price ? x.m.price.out : 1e9) - (y.m.price ? y.m.price.out : 1e9))));
    list.replaceChildren();
    let lastGroup = null, lastKeyed = null;
    for (const {m, p} of rows.slice(0, L.cat.live_fetched_at ? 400 : 120)) {
      const keyed = keyReady(p.key_env);
      if (lastKeyed !== null && keyed !== lastKeyed) list.append(h('div', {class: 'pgroup dim'}, 'providers without a key in this shell'));
      lastKeyed = keyed;
      const grp = p.custom ? `${p.label} · local` : m.family;
      if (grp !== lastGroup) { list.append(h('div', {class: 'pgroup'}, grp)); lastGroup = grp; }
      const sel = p.id === rt.provider && m.id === rt.model;
      const ctxStr = m.context ? ctx(m.context) : '';
      const meta = [ctxStr, m.vision ? 'vision' : ''].filter(Boolean).join(' · ');
      list.append(h('button', {type: 'button', class: 'prow' + (sel ? ' on' : '') + (keyed ? '' : ' nokey'), onclick: () => choose(m)},
        h('span', {class: 'kdot' + (keyed ? ' on' : '')}),
        h('span', {class: 'pl'},
          h('span', {class: 'l1'}, h('b', null, m.label), p.custom ? h('span', {class: 'livetag local'}, ENGINE_LABELS[p.engine] || 'local') : (m.live ? h('span', {class: 'livetag'}, 'live') : null), h('span', {class: 'sub'}, ` · ${p.label}`)),
          m.note ? h('span', {class: 'sub pnote'}, m.note) : null),
        h('span', {class: 'pr'}, m.price ? `$${trimNum(m.price.in)} / $${trimNum(m.price.out)}` : (p.custom ? 'local' : '—'), meta ? h('span', {class: 'sub'}, ` · ${meta}`) : null)));
    }
    if (!rows.length) list.append(h('div', {class: 'sub', style: 'padding:10px'}, 'No model matches.'));
  }
  input.addEventListener('input', fill);
  input.addEventListener('keydown', ev => { if (ev.key === 'Escape') { ev.stopPropagation(); close(); } if (ev.key === 'Enter') { const first = list.querySelector('.prow'); if (first) first.click(); } });
  fill();
  const pane = card.closest('.pane');
  const width = Math.min(560, pane.clientWidth - 28);
  let left = card.offsetLeft + 14;
  if (left + width > pane.clientWidth - 14) left = Math.max(14, pane.clientWidth - 14 - width);
  const anchor = card.querySelector('.pick');
  const top = card.offsetTop + (anchor ? anchor.offsetTop + anchor.offsetHeight + 6 : 110);
  pop.style.left = left + 'px'; pop.style.top = top + 'px'; pop.style.width = width + 'px';
  pane.append(pop);
  setTimeout(() => { document.addEventListener('mousedown', outside, true); input.focus(); }, 0);
}

function relaysCard() {
  const names = Object.keys(L.draft.relays).sort();
  const rows = names.map(name => {
    const rt = L.draft.relays[name];
    const orig = L.loaded.relays[name];
    const meta = (L.data.relays && L.data.relays[name]) || {name, agent: rt.agent, who: rt.agent, models: [], efforts: []};
    const title = name !== rt.agent ? `${meta.who} (${name})` : meta.who;
    const listId = `ss-relay-models-${name}`;
    const dl = h('datalist', {id: listId}, ...(meta.models || []).map(m => h('option', {value: m.id}, m.label && m.label !== m.id ? m.label : null)));
    const modelIn = h('input', {
      class: 'search',
      type: 'text',
      list: listId,
      autocomplete: 'off',
      spellcheck: 'false',
      'aria-label': `${title} model`,
      value: rt.model,
      placeholder: rt.default_model ? `${rt.default_model} (default)` : 'agent default',
      oninput: ev => { rt.model = ev.target.value; L.error = ''; updateSaveBar(); },
      onchange: ev => { rt.model = ev.target.value.trim(); L.error = ''; draw(); },
    });
    const effSel = h('select', {
      'aria-label': `${title} reasoning effort`,
      onchange: ev => { rt.effort = ev.target.value; L.error = ''; draw(); },
    },
      h('option', {value: '', selected: !rt.effort}, rt.default_effort ? `${rt.default_effort} (default)` : 'default'),
      ...(meta.efforts || []).map(e => h('option', {value: e, selected: rt.effort === e}, e)));
    const modelEdited = String(rt.model || '').trim() !== String(orig.model || '').trim();
    const effortEdited = String(rt.effort || '').trim() !== String(orig.effort || '').trim();
    return h('div', {class: 'ss-relay'},
      h('div', {class: 'ss-relay-head'},
        h('b', null, title),
        rt.waiting ? h('span', {class: 'badge awaiting-input'}, 'waiting for current turn to end') : null,
        (rt.model || rt.effort) ? h('button', {class: 'ghost small', type: 'button', onclick: () => { rt.model = ''; rt.effort = ''; draw(); }}, 'Reset to default') : null),
      h('div', {class: 'fields'},
        h('div', {class: 'field'},
          h('label', null, 'Model'),
          h('div', {class: 'ctl'}, modelIn, dl),
          h('div', {class: 'notes'}, modelEdited ? h('span', {class: 'src edited'}, 'edited') : h('span', {class: 'src'}, rt.model ? 'session override' : (rt.default_model ? `default: ${rt.default_model}` : 'agent\u2019s own default')))),
        h('div', {class: 'field'},
          h('label', null, 'Reasoning effort'),
          h('div', {class: 'ctl'}, effSel),
          h('div', {class: 'notes'}, effortEdited ? h('span', {class: 'src edited'}, 'edited') : h('span', {class: 'src'}, rt.effort ? 'session override' : (rt.default_effort ? `default: ${rt.default_effort}` : 'agent\u2019s own default'))))));
  });
  return h('div', {class: 'card'},
    h('h3', null, 'Coding agent', names.length > 1 ? 's' : ''),
    h('p', {class: 'sub'}, 'Changing an agent\u2019s model or effort restarts it on the same conversation once its current turn finishes.'),
    h('div', {class: 'ss-relays'}, ...rows));
}

function progressCard() {
  const d = L.draft, orig = L.loaded;
  const tickIn = h('input', {
    type: 'number', min: 5, max: 86400,
    'aria-label': 'Seconds between progress looks',
    value: d.tick_seconds,
    oninput: ev => { const v = parseInt(ev.target.value, 10); if (!isNaN(v)) { d.tick_seconds = v; L.error = ''; updateSaveBar(); } },
    onchange: ev => { const v = parseInt(ev.target.value, 10); if (!isNaN(v)) d.tick_seconds = v; draw(); },
  });
  const quietIn = h('input', {
    type: 'number', min: 0, max: 86400,
    'aria-label': 'Longest silence while the agent works',
    value: d.quiet_seconds,
    oninput: ev => { const v = parseInt(ev.target.value, 10); if (!isNaN(v)) { d.quiet_seconds = v; L.error = ''; updateSaveBar(); } },
    onchange: ev => { const v = parseInt(ev.target.value, 10); if (!isNaN(v)) d.quiet_seconds = v; draw(); },
  });
  return h('div', {class: 'card'},
    h('h3', null, 'Progress updates'),
    h('p', {class: 'sub'}, 'Timing overrides for this running session only.'),
    h('div', {class: 'fields'},
      h('div', {class: 'field'},
        h('label', null, 'Seconds between progress looks'),
        h('div', {class: 'ctl'}, tickIn),
        h('div', {class: 'notes'},
          Number(d.tick_seconds) !== Number(orig.tick_seconds) ? h('span', {class: 'src edited'}, 'edited · takes effect immediately') : h('span', {class: 'src'}, '5–86400s · reschedules immediately; a look with nothing new costs no model call'))),
      h('div', {class: 'field'},
        h('label', null, 'Longest silence while the agent works'),
        h('div', {class: 'ctl'}, quietIn),
        h('div', {class: 'notes'},
          Number(d.quiet_seconds) !== Number(orig.quiet_seconds) ? h('span', {class: 'src edited'}, 'edited · takes effect on next look') : h('span', {class: 'src'}, '0–86400s · 0 turns the limit off')))));
}

function saveBar() {
  const edits = buildEdits();
  const isDirty = edits.length > 0;
  const groups = summarizeEdits(edits);
  const summary = isDirty
    ? h('div', {class: 'savesum'}, h('b', null, `${groups.length} live change${groups.length > 1 ? 's' : ''}`), h('span', {class: 'sub'}, ' · ' + groups.join(' · ')))
    : h('div', {class: 'savesum'}, h('b', null, 'Live'), h('span', {class: 'sub'}, ' · changes apply to this running session only'));
  const actions = h('div', {class: 'acts'},
    isDirty ? h('button', {class: 'discard', type: 'button', disabled: L.busy, onclick: () => { L.draft = clone(L.loaded); L.chosenConfig = ''; L.error = ''; draw(); }}, 'Discard') : null,
    h('button', {type: 'button', disabled: L.busy, onclick: savePresetDialog}, 'Save as preset…'),
    h('button', {class: 'primary', type: 'button', disabled: L.busy || !isDirty, onclick: () => applyLive(edits)}, L.busy ? 'Applying…' : 'Apply live'));
  return h('div', {class: 'savebar' + (isDirty ? ' dirty' : ''), id: 'ss-savebar'}, summary, actions);
}

function updateSaveBar() {
  const old = $('#ss-savebar');
  if (old) old.replaceWith(saveBar());
}

async function applyLive(edits, extraMsg) {
  if (!L || !edits.length) return false;
  L.busy = true;
  L.error = '';
  draw();
  try {
    const r = await api(`/api/sessions/${encodeURIComponent(L.sid)}/settings`, {
      method: 'PUT',
      body: JSON.stringify({
        generation: L.data.generation,
        expected_version: L.data.version,
        edits,
      }),
    });
    if (r.settings) {
      const norm = r.settings.available && r.settings.values ? normalizeValues(r.settings.values) : null;
      L.data = r.settings;
      L.loaded = norm ? clone(norm) : null;
      L.draft = norm ? clone(norm) : null;
      L.chosenConfig = '';
    }
    toast(extraMsg || r.message || 'Applied to this session');
    // Refresh session detail so toolbar model badge & agent chips reflect immediately.
    try {
      const d = await api(`/api/sessions/${encodeURIComponent(L.sid)}`);
      if (X.S.sid === L.sid) { X.S.detail = d; X.renderTools?.(); X.renderAgents?.(); X.renderLive(); }
    } catch {}
    return true;
  } catch (e) {
    if (e.status === 409 && e.body && e.body.settings) {
      const norm = e.body.settings.available && e.body.settings.values ? normalizeValues(e.body.settings.values) : null;
      L.data = e.body.settings;
      L.loaded = norm ? clone(norm) : null;
      L.draft = norm ? clone(norm) : null;
      L.chosenConfig = '';
      toast('Session settings changed elsewhere; reloaded latest values', 'warn');
    } else {
      L.error = e.message;
      toast(e.message, 'bad');
    }
    return false;
  } finally {
    L.busy = false;
    if (X.S.tab === 'settings' && X.S.sid === L.sid) draw();
  }
}

function savePresetDialog() {
  const nameIn = h('input', {class: 'search', placeholder: 'e.g. fast-glm', autocomplete: 'off', spellcheck: 'false'});
  const status = h('span', {class: 'sub warn-text'});
  const submit = async () => {
    const name = nameIn.value.trim();
    if (!name) { status.textContent = 'Enter a preset name first.'; nameIn.focus(); return; }
    const edits = [...buildEdits(), {op: 'set', key: '/save_preset', value: name}];
    go.disabled = true;
    const ok = await applyLive(edits, `Saved preset “${name}”`);
    if (ok) closeModal();
    else { status.textContent = L.error || 'Could not save preset.'; go.disabled = false; }
  };
  const go = h('button', {class: 'primary', type: 'button', onclick: submit}, 'Save preset');
  nameIn.addEventListener('keydown', e => { if (e.key === 'Enter') { e.preventDefault(); submit(); } });
  showModal(h('div', null,
    h('h2', null, 'Save session as preset'),
    h('p', {class: 'sub'}, 'Saves this session\u2019s current models and progress settings as a reusable preset in .agents/eagent/configs/.'),
    h('div', {class: 'field'}, h('label', null, 'Preset name'), h('div', {class: 'ctl'}, nameIn), h('div', {class: 'notes'}, h('span', {class: 'src'}, 'Letters, digits, -, _ and . only.'))),
    h('div', {class: 'foot'}, status, h('span', {class: 'grow'}), h('button', {type: 'button', onclick: closeModal}, 'Cancel'), go)), {cls: 'narrow'});
  setTimeout(() => nameIn.focus(), 0);
}

window.EagentSessionSettings = {render, refresh, dirty, reset};
})();
