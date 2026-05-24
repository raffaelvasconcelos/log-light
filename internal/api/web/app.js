'use strict';

// ── State ──────────────────────────────────────────────────────────────────
const state = {
  filters:        { service: '', level: '', q: '', range: '1h' },
  entries:        [],     // sorted newest-first
  cursor:         null,   // oldest timestamp ISO (load-more end param)
  newestTs:       null,   // newest timestamp ISO (auto-refresh start param)
  autoRefreshSec: 0,
  playing:        false,
  intervalId:     null,
  loading:        false,
};

// ── Tiny helpers ───────────────────────────────────────────────────────────
const $ = id => document.getElementById(id);

function debounce(fn, ms) {
  let t;
  return (...args) => { clearTimeout(t); t = setTimeout(() => fn(...args), ms); };
}

function escHtml(s) {
  return String(s ?? '')
    .replace(/&/g,  '&amp;')
    .replace(/</g,  '&lt;')
    .replace(/>/g,  '&gt;')
    .replace(/"/g,  '&quot;');
}

function formatTs(iso) {
  try { return new Date(iso).toISOString().replace('T', ' ').slice(0, 23); }
  catch { return iso ?? ''; }
}

const LEVEL_CLS = {
  DEBUG: 'lvl-debug', INFO: 'lvl-info',
  WARN: 'lvl-warn', WARNING: 'lvl-warn',
  ERROR: 'lvl-error', FATAL: 'lvl-fatal',
};
const levelCls = lvl => LEVEL_CLS[(lvl || '').toUpperCase()] || 'lvl-debug';

// ── Time range ─────────────────────────────────────────────────────────────
const RANGE_MS  = { '15m': 15 * 60e3, '1h': 60 * 60e3, '24h': 24 * 3600e3 };
const BUCKET_MS = { '15m': 30e3,      '1h': 5 * 60e3,  '24h': 3600e3 };

function rangeStartEnd(range) {
  const now = Date.now();
  const ms  = RANGE_MS[range] || RANGE_MS['1h'];
  return {
    start: new Date(now - ms).toISOString(),
    end:   new Date(now).toISOString(),
  };
}

// ── API helpers ────────────────────────────────────────────────────────────
function buildURL(ov = {}) {
  const { start, end } = rangeStartEnd(state.filters.range);
  const p = new URLSearchParams({
    start: ov.start ?? start,
    end:   ov.end   ?? end,
    limit: '100',
  });
  if (state.filters.service) p.set('service', state.filters.service);
  if (state.filters.level)   p.set('level',   state.filters.level);
  if (state.filters.q)       p.set('q',       state.filters.q);
  return '/api/v1/query?' + p;
}

function sortDesc(arr) {
  return arr.slice().sort((a, b) =>
    b.timestamp > a.timestamp ? 1 : b.timestamp < a.timestamp ? -1 : 0
  );
}

function updateCursors() {
  if (!state.entries.length) { state.newestTs = null; state.cursor = null; return; }
  state.newestTs = state.entries[0].timestamp;                         // index 0 = newest
  state.cursor   = state.entries[state.entries.length - 1].timestamp; // last  = oldest
}

// ── Fetch — replace (filter change) ───────────────────────────────────────
async function fetchLogs() {
  if (state.loading) return;
  state.loading = true;
  setStatus('carregando…');
  try {
    const res = await fetch(buildURL());
    if (!res.ok) throw new Error(res.status);
    const { entries = [] } = await res.json();
    state.entries = sortDesc(entries);
    updateCursors();
    renderAll();
    const n = state.entries.length;
    setStatus(`${n} entrada${n !== 1 ? 's' : ''}`);
  } catch {
    setStatus('erro ao buscar logs');
  } finally {
    state.loading = false;
  }
}

// ── Fetch — prepend newer (auto-refresh) ───────────────────────────────────
async function fetchNew() {
  if (!state.newestTs || state.loading) return;
  try {
    const startTs = new Date(new Date(state.newestTs).getTime() + 1).toISOString();
    const { end }  = rangeStartEnd(state.filters.range);
    const res      = await fetch(buildURL({ start: startTs, end }));
    if (!res.ok) return;
    const { entries = [] } = await res.json();
    if (!entries.length) return;
    state.entries = [...sortDesc(entries), ...state.entries];
    updateCursors();
    renderList();
    renderHistogram();
    const n = state.entries.length;
    setStatus(`${n} entradas`);
  } catch { /* silent on auto-refresh ticks */ }
}

// ── Fetch — append older (load-more) ──────────────────────────────────────
async function loadMore() {
  if (!state.cursor || state.loading) return;
  state.loading = true;
  const btn = $('btn-load-more');
  btn.disabled = true;
  btn.textContent = 'carregando…';
  try {
    const { start } = rangeStartEnd(state.filters.range);
    const res = await fetch(buildURL({ start, end: state.cursor }));
    if (!res.ok) throw new Error(res.status);
    const { entries = [] } = await res.json();
    const older = sortDesc(entries.filter(e => e.timestamp < state.cursor));
    if (!older.length) { $('wrap-load-more').style.display = 'none'; return; }
    state.entries = [...state.entries, ...older];
    updateCursors();
    renderList();
    const n = state.entries.length;
    setStatus(`${n} entradas`);
  } catch {
    setStatus('erro ao carregar mais');
  } finally {
    state.loading = false;
    btn.disabled = false;
    btn.textContent = '─── carregar 100 anteriores ───';
  }
}

// ── Render ─────────────────────────────────────────────────────────────────
function renderAll() { renderList(); renderHistogram(); }

function renderList() {
  const list = $('log-list');
  if (!state.entries.length) {
    list.innerHTML = '<div class="empty">nenhum log encontrado</div>';
    $('wrap-load-more').style.display = 'none';
    return;
  }
  const frag = document.createDocumentFragment();
  for (const e of state.entries) {
    const row = document.createElement('div');
    row.className = 'log-row';
    row.innerHTML =
      `<span class="ts">${escHtml(formatTs(e.timestamp))}</span>` +
      `<span class="lv ${levelCls(e.level)}">${escHtml((e.level || '?').padEnd(5))}</span>` +
      `<span class="svc">${escHtml(e.service_name || '')}</span>` +
      `<span class="msg">${escHtml(e.message || '')}</span>`;
    row.addEventListener('click', () => toggleDetail(row, e));
    frag.appendChild(row);
  }
  list.innerHTML = '';
  list.appendChild(frag);
  $('wrap-load-more').style.display = state.entries.length >= 100 ? 'flex' : 'none';
}

function toggleDetail(row, entry) {
  const next = row.nextElementSibling;
  if (next?.classList.contains('log-detail')) {
    next.remove();
    row.classList.remove('open');
    return;
  }
  row.classList.add('open');
  const d = document.createElement('div');
  d.className = 'log-detail';
  d.innerHTML = `<pre>${escHtml(JSON.stringify(entry, null, 2))}</pre>`;
  row.after(d);
}

// ── Histogram ──────────────────────────────────────────────────────────────
function renderHistogram() {
  const svg  = $('histogram');
  const lbls = $('histo-labels');
  if (!state.entries.length) { svg.innerHTML = ''; lbls.innerHTML = ''; return; }

  const range = state.filters.range;
  const bkMs  = BUCKET_MS[range] || BUCKET_MS['1h'];
  const { start, end } = rangeStartEnd(range);
  const t0 = new Date(start).getTime();
  const t1 = new Date(end).getTime();
  const N  = Math.max(1, Math.ceil((t1 - t0) / bkMs));

  const bkts = Array.from({ length: N }, () => ({ i: 0, w: 0, e: 0, o: 0 }));
  for (const entry of state.entries) {
    const ms  = new Date(entry.timestamp).getTime();
    const idx = Math.min(N - 1, Math.max(0, Math.floor((ms - t0) / bkMs)));
    const lv  = (entry.level || '').toUpperCase();
    if      (lv === 'ERROR' || lv === 'FATAL')   bkts[idx].e++;
    else if (lv === 'WARN'  || lv === 'WARNING') bkts[idx].w++;
    else if (lv === 'INFO')                      bkts[idx].i++;
    else                                         bkts[idx].o++;
  }

  const maxH = Math.max(1, ...bkts.map(b => b.i + b.w + b.e + b.o));
  const W = 1000, H = 48, gap = 1;
  const bkW = Math.max(1, W / N - gap);
  const segs = [
    { key: 'e', color: '#f85149' },
    { key: 'w', color: '#d29922' },
    { key: 'i', color: '#3fb950' },
    { key: 'o', color: '#8b949e' },
  ];

  let out = '';
  bkts.forEach((b, idx) => {
    const total = b.i + b.w + b.e + b.o;
    if (!total) return;
    const x = idx * (W / N);
    let y = H;
    for (const { key, color } of segs) {
      if (!b[key]) continue;
      const h = (b[key] / maxH) * H;
      y -= h;
      out += `<rect x="${x.toFixed(1)}" y="${y.toFixed(1)}" width="${bkW.toFixed(1)}" height="${h.toFixed(1)}" fill="${color}"><title>${total} logs</title></rect>`;
    }
  });
  svg.setAttribute('viewBox', `0 0 ${W} ${H}`);
  svg.innerHTML = out;

  // time axis labels
  const nL = Math.min(6, N);
  const labelHtml = Array.from({ length: nL + 1 }, (_, i) => {
    const ms   = t0 + (i / nL) * (t1 - t0);
    const opts = { hour: '2-digit', minute: '2-digit' };
    if (range === '15m') opts.second = '2-digit';
    return `<span>${new Date(ms).toLocaleTimeString([], opts)}</span>`;
  }).join('');
  lbls.innerHTML = labelHtml;
}

// ── Auto-refresh ───────────────────────────────────────────────────────────
function applyAutoRefresh() {
  if (state.intervalId) { clearInterval(state.intervalId); state.intervalId = null; }
  if (state.playing && state.autoRefreshSec > 0) {
    state.intervalId = setInterval(fetchNew, state.autoRefreshSec * 1000);
  }
}

// ── Status bar ─────────────────────────────────────────────────────────────
function setStatus(msg) { $('status-bar').textContent = msg; }

// ── Event bindings ─────────────────────────────────────────────────────────
const debouncedFetch  = debounce(fetchLogs, 300);
const debouncedFetchQ = debounce(fetchLogs, 400);

function bindFacets(groupId, filterKey) {
  document.getElementById(groupId).querySelectorAll('.facet').forEach(btn => {
    btn.addEventListener('click', () => {
      document.getElementById(groupId).querySelectorAll('.facet')
        .forEach(b => b.classList.remove('active'));
      btn.classList.add('active');
      state.filters[filterKey] = btn.dataset.value;
      debouncedFetch();
    });
  });
}

// ── Bootstrap ──────────────────────────────────────────────────────────────
function init() {
  $('search-input').addEventListener('input', e => {
    state.filters.q = e.target.value.trim();
    debouncedFetchQ();
  });

  $('range-select').addEventListener('change', e => {
    state.filters.range = e.target.value;
    debouncedFetch();
  });

  $('btn-play').addEventListener('click', () => {
    state.playing = !state.playing;
    $('btn-play').textContent = state.playing ? '⏸' : '▶';
    $('btn-play').classList.toggle('active', state.playing);
    applyAutoRefresh();
  });

  $('refresh-select').addEventListener('change', e => {
    state.autoRefreshSec = parseInt(e.target.value, 10);
    applyAutoRefresh();
  });

  $('btn-load-more').addEventListener('click', loadMore);

  bindFacets('facets-service', 'service');
  bindFacets('facets-level',   'level');

  fetchLogs();
}

document.addEventListener('DOMContentLoaded', init);
