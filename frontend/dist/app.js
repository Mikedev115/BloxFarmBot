// BloxFarmBot UI v3 — plain ES module, no Node, no bundler.
// Layout: left rail (jobs + run + global pages) | main (job header, tabs, page).
// Everything that comes from the outside world (window titles, program names) is inserted with textContent / DOM nodes,
// never innerHTML. The only innerHTML use is for the constant SVG icon markup below.
if (!window.go) await import('../dev/mock.js'); // browser preview without the Go backend
const api = window.go.main.App;
const rt = window.runtime;

const COLORS = ['#8FB8AE', '#6EC9D8', '#E6C887', '#E0A7A0', '#B9A6E8', '#9ED08A'];
const MAX_JOBS = 4;
const KINDS = { click: ['cursor', 'คลิก'], key: ['keyboard', 'กดปุ่ม'], hold: ['hold', 'กดค้าง'], wait: ['timer', 'พัก'], scroll: ['scroll', 'เลื่อนล้อ'], drag: ['move', 'ลาก'] };
const TABS = [['overview', 'clock', 'ภาพรวม'], ['target', 'crosshair', 'เป้าหมาย'], ['steps', 'list', 'ท่าและจุดคลิก'], ['tempo', 'sliders', 'จังหวะ']];
const JOB_PAGES = TABS.map((t) => t[0]);
const UNITS = [['ms', 'ms', 1], ['s', 'วินาที', 1000], ['m', 'นาที', 60000], ['h', 'ชม.', 3600000]];
const PRESETS = [['1 วินาที', 1000], ['10 วินาที', 10000], ['30 วินาที', 30000], ['1 นาที', 60000], ['5 นาที', 300000], ['10 นาที', 600000], ['30 นาที', 1800000], ['1 ชั่วโมง', 3600000]];
const SLOW_MS = 1500; // a cycle at least this long gets a countdown; faster ones get a live clicks/s gauge instead

// ------------------------------------------------------------------ icons (constant markup)
const NS = 'http://www.w3.org/2000/svg';
const IC = {
  play: '<path d="M7 4.6v14.8L19.4 12z" style="fill:currentColor;stroke:none"/>',
  stop: '<rect x="6" y="6" width="12" height="12" rx="2.5" style="fill:currentColor;stroke:none"/>',
  plus: '<path d="M12 5v14M5 12h14"/>', bolt: '<path d="M13 2.5 4.5 13.5H11l-1 8 8.5-11H12z" style="fill:currentColor;stroke:none"/>',
  gear: '<path d="M4 7h9M17 7h3M4 17h3M11 17h9"/><circle cx="15" cy="7" r="2.2"/><circle cx="9" cy="17" r="2.2"/>',
  sun: '<circle cx="12" cy="12" r="4"/><path d="M12 3v2M12 19v2M3 12h2M19 12h2M5.6 5.6 7 7M17 17l1.4 1.4M5.6 18.4 7 17M17 7l1.4-1.4"/>',
  moon: '<path d="M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5z"/>',
  clock: '<circle cx="12" cy="12" r="8.5"/><path d="M12 7.5V12l3 2"/>',
  crosshair: '<circle cx="12" cy="12" r="7.5"/><path d="M12 2.5v4M12 17.5v4M2.5 12h4M17.5 12h4"/>',
  list: '<path d="M9 6h11M9 12h11M9 18h11"/><circle cx="4.5" cy="6" r="1"/><circle cx="4.5" cy="12" r="1"/><circle cx="4.5" cy="18" r="1"/>',
  sliders: '<path d="M5 20v-7M5 9V4M12 20v-9M12 7V4M19 20v-5M19 11V4"/><circle cx="5" cy="11" r="2"/><circle cx="12" cy="9" r="2"/><circle cx="19" cy="13" r="2"/>',
  cursor: '<path d="m5 3 14 7-6 2.2L10.8 18z"/>', keyboard: '<rect x="2.5" y="6" width="19" height="12" rx="3"/><path d="M6.5 10h.01M10 10h.01M13.5 10h.01M17 10h.01M7.5 14h9"/>',
  timer: '<circle cx="12" cy="13.5" r="7.5"/><path d="M12 9.5v4l2.5 2M9.5 2.5h5"/>', hold: '<path d="M12 4v11M7.5 10.5 12 15l4.5-4.5M5 20h14"/>',
  scroll: '<path d="M12 3v18M8 7l4-4 4 4M8 17l4 4 4-4"/>', trash: '<path d="M4.5 7h15M10 11v6M14 11v6M6.5 7l1 12.5h9l1-12.5M9 7V4.5h6V7"/>',
  copy: '<rect x="9" y="9" width="11" height="11" rx="2.5"/><path d="M5 15V6.5A1.5 1.5 0 0 1 6.5 5H15"/>', edit: '<path d="M4 20h4L19.5 8.5l-4-4L4 16z"/><path d="m13.5 6.5 4 4"/>',
  up: '<path d="m6 15 6-6 6 6"/>', down: '<path d="m6 9 6 6 6-6"/>', refresh: '<path d="M20 12a8 8 0 1 1-2.6-5.9M20 4v4.5h-4.5"/>',
  camera: '<path d="M3.5 8.5h3.2L8.5 6h7l1.8 2.5h3.2V19h-17z"/><circle cx="12" cy="13.3" r="3.4"/>', search: '<circle cx="11" cy="11" r="6.5"/><path d="m20 20-4.2-4.2"/>',
  flask: '<path d="M9 3h6M10 3v6.5L4.8 18a2 2 0 0 0 1.7 3h11a2 2 0 0 0 1.7-3L14 9.5V3"/>',
  check: '<path d="m5 12.5 4.5 4.5L19 7.5"/>', alert: '<path d="M12 3.5 22 20.5H2z"/><path d="M12 10v5M12 17.8h.01"/>', term: '<path d="m4.5 16.5 5-5-5-5M12 19h8"/>',
  move: '<path d="M12 3v18M3 12h18M12 3l-3 3M12 3l3 3M12 21l-3-3M12 21l3-3M3 12l3-3M3 12l3 3M21 12l-3-3M21 12l-3 3"/>',
  grip: '<circle cx="9" cy="6" r="1.2"/><circle cx="15" cy="6" r="1.2"/><circle cx="9" cy="12" r="1.2"/><circle cx="15" cy="12" r="1.2"/><circle cx="9" cy="18" r="1.2"/><circle cx="15" cy="18" r="1.2"/>',
  palette: '<path d="M12 3.5a8.5 8.5 0 1 0 0 17c1.4 0 2-1 1.5-2.2-.6-1.4.3-2.8 1.8-2.8H18a2.5 2.5 0 0 0 2.5-2.5C20.5 7 16.8 3.5 12 3.5z"/><circle cx="8" cy="11" r=".8"/><circle cx="11" cy="7.5" r=".8"/><circle cx="15.5" cy="8.5" r=".8"/>',
  target: '<circle cx="12" cy="12" r="8.5"/><circle cx="12" cy="12" r="4.5"/><circle cx="12" cy="12" r="1" style="fill:currentColor"/>',
};
function icon(name, cls = '') {
  const s = document.createElementNS(NS, 'svg');
  s.setAttribute('viewBox', '0 0 24 24'); s.setAttribute('class', 'i ' + cls); s.innerHTML = IC[name] || '';
  return s;
}

// ------------------------------------------------------------------ tiny DOM helper
const $ = (s, r = document) => r.querySelector(s);
function h(tag, props, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (v == null || v === false) continue;
    if (k === 'class') el.className = v;
    else if (k === 'style' && typeof v === 'object') for (const [a, b] of Object.entries(v)) el.style.setProperty(a, b);
    else if (k.startsWith('on')) el.addEventListener(k.slice(2).toLowerCase(), v);
    else if (['value', 'checked', 'disabled', 'selected', 'draggable'].includes(k)) el[k] = v;
    else el.setAttribute(k, v === true ? '' : v);
  }
  for (const kid of kids.flat(Infinity)) if (kid != null && kid !== false) el.append(kid.nodeType ? kid : document.createTextNode(String(kid)));
  return el;
}
const kbd = (t) => h('kbd', {}, String(t).toUpperCase());
const lc = (s) => (s || '').toLowerCase();
const clamp = (v, a, b) => Math.min(b, Math.max(a, v));
const pad2 = (n) => String(n).padStart(2, '0');
const trim = (n, d = 1) => String(+n.toFixed(d));
function setText(sel, txt) { const el = $(sel); if (el && el.textContent !== txt) el.textContent = txt; } // each DOM change = a frame: write only on change

// ------------------------------------------------------------------ hotkeys
function hotkeyLabel(v) { // "ctrl+1" -> "Ctrl+1", "f8" -> "F8"
  if (!v) return '';
  return String(v).split('+').map((t) => (t ? t[0].toUpperCase() + t.slice(1) : t)).join('+');
}
let hkCancel = null; // only one recorder may capture keys at a time
function hotkeyButton(value, onChange, opts = {}) {
  const cur = value || '';
  const others = (opts.others || []).filter(Boolean).map((x) => lc(String(x)).trim());
  const clash = !!cur && others.includes(lc(cur).trim());
  const lbl = h('span', {}, cur ? hotkeyLabel(cur) : 'กดเพื่อตั้งปุ่ม');
  const btn = h('button', { type: 'button', class: 'btn sm' }, lbl);
  const clearBtn = opts.allowClear && cur ? h('button', { type: 'button', class: 'ibtn sm hkclear', title: 'ล้างปุ่มลัด' }, '×') : null;
  if (clearBtn) clearBtn.addEventListener('click', () => onChange(''));
  btn.addEventListener('click', () => {
    if (hkCancel) hkCancel();
    let done = false;
    const onKey = (e) => {
      e.preventDefault(); e.stopPropagation();
      if (e.repeat) return;
      if (['Control', 'Shift', 'Alt', 'Meta'].includes(e.key)) return; // pure modifier: wait for the base key
      const ctrl = e.ctrlKey, alt = e.altKey, shift = e.shiftKey;
      if (e.key === 'Escape' && !ctrl && !alt && !shift) { stop(); return; }
      const k = e.key;
      let base = '';
      if (/^[a-z0-9]$/i.test(k)) base = k.toLowerCase();
      else if (/^F([1-9]|1[0-2])$/i.test(k)) base = k.toLowerCase();
      else if (k === ' ') base = 'space';
      else if (k === 'Enter') base = 'enter';
      else if (k === 'Tab') base = 'tab';
      else if (k === 'ArrowLeft') base = 'left';
      else if (k === 'ArrowUp') base = 'up';
      else if (k === 'ArrowRight') base = 'right';
      else if (k === 'ArrowDown') base = 'down';
      if (!base) { toast('ปุ่มนี้ใช้ไม่ได้ — ใช้ตัวอักษร ตัวเลข F1–F12 หรือลูกศร', 'bad'); stop(); return; }
      if (!ctrl && !alt && !shift && !/^f([1-9]|1[0-2])$/.test(base)) { toast('ปุ่มเดี่ยวต้องเป็น F1–F12 — ใส่ Ctrl/Alt/Shift ร่วมด้วย', 'bad'); stop(); return; }
      const parts = [];
      if (ctrl) parts.push('ctrl');
      if (alt) parts.push('alt');
      if (shift) parts.push('shift');
      parts.push(base);
      stop();
      onChange(parts.join('+'));
    };
    const stop = () => {
      if (done) return; done = true;
      window.removeEventListener('keydown', onKey, true);
      window.removeEventListener('blur', stop);
      if (hkCancel === stop) hkCancel = null;
      btn.classList.remove('on');
      lbl.textContent = cur ? hotkeyLabel(cur) : 'กดเพื่อตั้งปุ่ม';
    };
    lbl.textContent = 'กดปุ่ม…';
    btn.classList.add('on');
    hkCancel = stop;
    window.addEventListener('keydown', onKey, true);
    window.addEventListener('blur', stop);
  });
  return h('span', { class: 'hkbtn' }, btn, clearBtn, clash ? h('span', { class: 'note hkwarn' }, 'ซ้ำกับปุ่มลัดอื่น') : null);
}

// ------------------------------------------------------------------ time formatting
function fmtDur(ms) { // 300000 -> "5 นาที"
  if (ms < 1000) return `${Math.round(ms)} มิลลิวินาที`;
  const s = Math.round(ms / 1000);
  if (s < 60) return `${s} วินาที`;
  if (s < 3600) { const m = Math.floor(s / 60), r = s % 60; return r ? `${m} นาที ${r} วินาที` : `${m} นาที`; }
  const hh = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60);
  return m ? `${hh} ชั่วโมง ${m} นาที` : `${hh} ชั่วโมง`;
}
function fmtCount(ms) { // 192000 -> "03:12", 3725000 -> "1:02:05"
  const s = Math.max(0, Math.ceil(ms / 1000)), hh = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), ss = s % 60;
  return hh ? `${hh}:${pad2(m)}:${pad2(ss)}` : `${pad2(m)}:${pad2(ss)}`;
}
function fmtClock(t) { const d = new Date(t); return `${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`; }

// ------------------------------------------------------------------ state
let S;                        // settings: the single source of truth, saved to Go
let selId = null, page = 'overview';
let windows = [], monitors = [];
let state = { running: false, jobs: [] };
let errors = [];
let preview = null, infoTimer = 0; // preview = live-stream info of the selected job (StreamInfo)
let winQuery = '', logs = [], logQuery = '';
let saveTimer = null, dirty = false;
let appVersion = '', updState = 'idle', updInfo = null, updErr = '';
const series = {};            // job id -> recent real clicks/s (for the live graph)
const unitOf = {};            // job id -> unit key chosen for the interval editor

const job = () => S.jobs.find((j) => j.id === selId);
const effSpace = (j) => (j.unguarded ? 'screen' : 'window'); // a job with a target program is always window-relative
const jobState = (id) => state.jobs.find((x) => x.id === id);
function matches(t, program, title) {
  const p = (t.program || '').trim(), tt = (t.title || '').trim();
  if (!p && !tt) return false;
  if (p && lc(p) !== lc(program)) return false;
  if (tt && !lc(title).includes(lc(tt))) return false;
  return true;
}
function targetText(j) {
  if (j.unguarded) return 'ไม่จำกัดหน้าต่าง';
  const t = j.target;
  if (t.adb) return 'Android ' + t.adb + ' (เมาส์ของบอทเอง)';
  if (!t.program && !t.title) return 'ยังไม่เลือกโปรแกรม';
  return [t.program, t.title && `“${t.title}”`, t.monitor != null && `จอ ${t.monitor + 1}`].filter(Boolean).join(' · ');
}
function describe(s) {
  const btn = { left: 'ซ้าย', right: 'ขวา', middle: 'กลาง' }[s.button || 'left'];
  switch (s.kind) {
    case 'click': return [s.x != null && s.y != null ? `คลิก${btn}` : `คลิก${btn} ตำแหน่งเมาส์ปัจจุบัน`, s.x != null && s.y != null ? `x ${s.x} · y ${s.y}` : 'ตามเมาส์'];
    case 'key': return [`กด ${s.key}`, 'กดแล้วปล่อย'];
    case 'hold': return [`กดค้าง ${s.key}`, `${s.ms} ms`];
    case 'wait': return ['พัก', `${s.ms} ms`];
    case 'scroll': return ['เลื่อนล้อ', `${s.steps > 0 ? 'ขึ้น' : 'ลง'} ${Math.abs(s.steps)} ขั้น · ${s.x != null ? `ที่ ${s.x},${s.y}` : 'กลางหน้าต่าง'}`];
    case 'drag': return [`ลาก${s.button === 'right' ? 'ปุ่มขวา' : ''}`, s.x != null && s.x2 != null ? `(${s.x},${s.y}) → (${s.x2},${s.y2}) · ${s.ms || 400} ms` : 'ยังไม่มีจุด'];
  }
  return [s.kind, ''];
}
const clicksOf = (p) => p.steps.filter((s) => s.kind === 'click').length;
const cycleOf = (p) => p.intervalMs + (p.burstCount - 1) * p.burstGapMs; // time between round(-burst) starts
function rate(j) { const p = j.plan, c = cycleOf(p); return c > 0 ? (clicksOf(p) * p.burstCount * 1000) / c : 0; }
const unitName = (p) => (clicksOf(p) ? 'คลิก' : 'ท่า');

// "คลิกทุก 5 นาที" — the sentence the whole UI is built around
function headline(j) {
  const p = j.plan, cyc = cycleOf(p), verb = clicksOf(p) ? 'คลิก' : 'ทำงาน';
  const burst = p.burstCount > 1 ? `รัว ${p.burstCount} ครั้ง ` : '';
  if (cyc < 1000 && rate(j) > 0) return [burst || verb + ' ', h('b', {}, `${trim(rate(j))} ครั้ง/วินาที`)];
  return [burst + (burst ? '' : verb) + 'ทุก ', h('b', {}, fmtDur(cyc))];
}
function facts(j) {
  const p = j.plan, cyc = cycleOf(p), out = [];
  const per = clicksOf(p) ? clicksOf(p) * p.burstCount : p.steps.length;
  out.push(`รอบละ ${per} ${unitName(p)}`);
  if (cyc >= 1000) out.push(`≈ ${trim(3600000 / cyc)} รอบ / ชั่วโมง`);
  if (p.jitterPct > 0 && cyc >= 1000) out.push(`สุ่ม ±${p.jitterPct}%`);
  if (j.hotkey) out.push(`ปุ่มลัด ${hotkeyLabel(j.hotkey)}`);
  return out;
}
function jitterRange(j) {
  const p = j.plan, cyc = cycleOf(p);
  if (p.jitterPct <= 0 || cyc < 1000) return '';
  const lo = cyc * (1 - p.jitterPct / 100), hi = cyc * (1 + p.jitterPct / 100);
  return `ช่วงเวลาจริงต่อรอบ ${fmtCount(lo)} – ${fmtCount(hi)} (สุ่มทุกรอบ)`;
}
function cycleShort(j) { const c = cycleOf(j.plan); return c >= 1000 || rate(j) === 0 ? 'ทุก ' + fmtDur(c) : `${trim(rate(j))} ครั้ง/วินาที`; }
function setAccent() { const j = job(); document.documentElement.style.setProperty('--job', j ? j.color : '#8FB8AE'); }

// ------------------------------------------------------------------ save
function touch() { dirty = true; clearTimeout(saveTimer); saveTimer = setTimeout(saveNow, 400); }
async function saveNow() {
  clearTimeout(saveTimer);
  if (!dirty) return;
  dirty = false;
  errors = (await api.SaveSettings(S)) || [];
  renderAlert();
}

// ------------------------------------------------------------------ toast + modal + controls
function toast(msg, kind = '') {
  const t = h('div', { class: 'toast ' + kind }, msg);
  $('#toasts').append(t);
  setTimeout(() => t.remove(), 4200);
}
function openModal(title, body, buttons, wide = false) {
  const close = () => $('#modal-root').replaceChildren();
  const scrim = h('div', { class: 'scrim', onmousedown: (e) => e.target === scrim && close() },
    h('div', { class: 'modal' + (wide ? ' wide' : '') }, h('h2', {}, title), body,
      h('div', { class: 'foot' }, buttons.map((b) => h('button', { class: 'btn ' + (b.cls || ''), onclick: () => (b.run ? b.run(close) : close()) }, b.label)))));
  $('#modal-root').replaceChildren(scrim);
}
const field = (label, input) => h('div', { class: 'field' }, h('span', {}, label), input);
function switchEl(checked, onChange) {
  const i = h('input', { type: 'checkbox', checked });
  i.addEventListener('change', () => onChange(i.checked));
  return h('label', { class: 'switch' }, i, h('i'));
}
function seg(options, value, onPick) {
  return h('div', { class: 'seg' }, options.map(([v, label]) => h('button', { class: v === value ? 'on' : '', onclick: () => onPick(v) }, label)));
}
function stepper(get, set, { min, max, step = 1, unit = '', big = 10 } = {}) {
  const inp = h('input', { type: 'number', min, max, step, value: get() });
  const apply = (v) => { v = clamp(Math.round(v), min, max); inp.value = v; set(v); touch(); refreshSummary(); };
  inp.addEventListener('input', () => { const v = Number(inp.value); if (inp.value !== '' && !Number.isNaN(v)) { set(v); touch(); refreshSummary(); } });
  const n = () => Number(inp.value || 0);
  return h('div', {}, h('div', { class: 'stepper' },
    h('button', { onclick: (e) => apply(n() - (e.shiftKey ? step * big : step)) }, '−'), inp,
    h('button', { onclick: (e) => apply(n() + (e.shiftKey ? step * big : step)) }, '+')), unit && h('span', { class: 'unit' }, unit));
}
function slider(label, get, set, { min, max, step, fmt, left, right }) {
  const val = h('b', {}, fmt(get()));
  const i = h('input', { type: 'range', min, max, step, value: get() });
  const paint = () => i.style.setProperty('--p', ((get() - min) / (max - min)) * 100 + '%');
  paint();
  i.addEventListener('input', () => { set(Number(i.value)); val.textContent = fmt(get()); paint(); touch(); });
  return h('div', { class: 'slider' }, h('div', { class: 'top' }, h('span', {}, label), val), i, h('div', { class: 'ends' }, h('span', {}, left), h('span', {}, right)));
}

// ------------------------------------------------------------------ navigation
function go(p) {
  page = p;
  renderSide(); renderHead(); renderPage();
  if (p === 'target') refreshWindows();
}
function selectJob(id) {
  selId = id; preview = null; setAccent();
  if (!JOB_PAGES.includes(page)) page = 'overview';
  renderAll();
  if (page === 'target') refreshWindows();
}
function renderAll() { setAccent(); renderSide(); renderHead(); renderAlert(); renderPage(); }
function applyTheme() {
  const t = S.theme === 'auto' ? (matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark') : S.theme;
  document.documentElement.dataset.theme = t;
}
function cycleTheme() { S.theme = document.documentElement.dataset.theme === 'dark' ? 'light' : 'dark'; applyTheme(); touch(); renderSide(); if (page === 'settings') renderPage(); }
async function addJob() {
  const j = await api.NewJob();
  j.color = COLORS.find((c) => !S.jobs.some((x) => x.color === c)) || j.color;
  S.jobs.push(j); touch(); page = 'target'; selectJob(j.id);
}
function delJob(j) {
  openModal('ลบงานนี้?', h('p', { class: 'muted' }, `“${j.name}” จะถูกลบพร้อมลำดับท่าทั้งหมด`), [
    { label: 'ยกเลิก' },
    { label: 'ลบ', cls: 'danger', run: (close) => { S.jobs = S.jobs.filter((x) => x.id !== j.id); touch(); close(); page = 'overview'; selectJob(S.jobs[0].id); } },
  ]);
}

// ------------------------------------------------------------------ rail (left)
function renderSide() {
  $('#side').replaceChildren(
    h('div', { class: 'brand' }, h('div', { class: 'logo' }, icon('bolt')), h('b', {}, 'Blox', h('i', {}, 'FarmBot'))),
    h('div', { class: 'rail-h' }, h('span', { class: 'cap' }, 'งานทั้งหมด'), h('span', { class: 'faint', style: { 'font-size': '11.5px' } }, `${S.jobs.length}/${MAX_JOBS}`)),
    h('div', { class: 'jobs' }, S.jobs.map((j) => h('button', { class: 'jc' + (j.id === selId && JOB_PAGES.includes(page) ? ' sel' : '') + (j.enabled ? '' : ' off'), style: { '--c': j.color }, onclick: () => selectJob(j.id) },
      h('span', { class: 'dot', 'data-dot': j.id }), h('span', { class: 'nm ellip' }, j.name), h('span', { class: 'live', 'data-live': j.id }),
      h('span', { class: 'sm ellip', 'data-sm': j.id }), j.hotkey ? h('span', { class: 'hk' }, kbd(hotkeyLabel(j.hotkey))) : null,
      h('span', { class: 'bar' }, h('i', { 'data-bar': j.id }))))),
    h('button', { class: 'addjob', disabled: S.jobs.length >= MAX_JOBS, title: S.jobs.length >= MAX_JOBS ? `ครบ ${MAX_JOBS} งานแล้ว` : '', onclick: addJob }, icon('plus'), 'เพิ่มงาน'),
    h('div', { class: 'rail-sp' }),
    h('div', { class: 'runcard' },
      h('div', { class: 'st' }, h('span', { class: 'dot', id: 'run-dot', style: { '--c': 'var(--job)' } }), h('span', { id: 'run-txt' })),
      h('button', { class: 'cta', id: 'cta', onclick: toggleRun }),
      h('div', { class: 'keys' }, h('span', {}, kbd(S.hotkeyToggle), ' เริ่ม/หยุด'), h('span', {}, kbd(S.hotkeyExit), ' ปิด'), h('span', {}, kbd(S.hotkeyPick), ' เก็บจุด'))),
    h('div', { class: 'nav' },
      h('button', { class: 'nv' + (page === 'activity' ? ' on' : ''), onclick: () => go('activity') }, icon('term'), h('span', { class: 'ellip' }, 'บันทึกการทำงาน')),
      h('button', { class: 'nv' + (page === 'settings' ? ' on' : ''), onclick: () => go('settings') }, icon('gear'), h('span', { class: 'ellip' }, 'ตั้งค่า')),
      h('button', { class: 'nv', onclick: cycleTheme }, icon(document.documentElement.dataset.theme === 'dark' ? 'sun' : 'moon'), h('span', { class: 'ellip' }, document.documentElement.dataset.theme === 'dark' ? 'ธีมสว่าง' : 'ธีมมืด'))));
  updateSide();
}
function updateSide() {
  for (const j of S.jobs) {
    const st = jobState(j.id), cyc = cycleOf(j.plan), mode = modeOf(j, st);
    const d = $(`[data-dot="${j.id}"]`); if (d) d.className = 'dot ' + (st ? st.state : 'stopped');
    const live = mode === 'count' ? fmtCount(st.nextInMs) : mode === 'rapid' ? trim(st.cpsRecent) + '/s' : mode === 'wait' ? 'รอ' : '';
    const bar = $(`[data-bar="${j.id}"]`);
    if (bar) { const w = mode === 'count' ? clamp(100 - (st.nextInMs / cyc) * 100, 0, 100).toFixed(1) + '%' : '0%'; if (bar.style.width !== w) bar.style.width = w; }
    setText(`[data-live="${j.id}"]`, live);
    setText(`[data-sm="${j.id}"]`, `${cycleShort(j)} · ${j.unguarded ? 'ทุกหน้าต่าง' : j.target.program || 'ยังไม่เลือกเป้าหมาย'}`);
  }
  const running = state.running, n = S.jobs.filter((x) => x.enabled).length;
  const dot = $('#run-dot'); if (dot) dot.className = 'dot ' + (running ? 'running' : 'stopped');
  setText('#run-txt', running ? `กำลังทำงาน · ${n} งาน` : `พร้อมเริ่ม · ${n} งานที่เปิดอยู่`);
  const cta = $('#cta');
  if (cta && cta.dataset.r !== String(running) + n) {
    cta.dataset.r = String(running) + n;
    cta.className = 'cta' + (running ? ' stop' : '');
    cta.replaceChildren(icon(running ? 'stop' : 'play'), running ? 'หยุดทั้งหมด' : n > 1 ? 'เริ่มทั้งหมด' : 'เริ่มทำงาน');
  }
}

// ------------------------------------------------------------------ main header + page switch
function renderHead() {
  const j = job(), box = $('#head');
  if (!JOB_PAGES.includes(page)) {
    box.replaceChildren(h('div', { class: 'hd' }, h('div', {}, h('div', { class: 'cap' }, page === 'activity' ? 'Activity' : 'Settings'),
      h('h2', { class: 'h2', style: { margin: 0 } }, page === 'activity' ? 'บันทึกการ' : 'ตั้งค่า', page === 'activity' ? h('b', {}, 'ทำงาน') : h('b', {}, 'โปรแกรม')))));
    return;
  }
  const name = h('input', { class: 'nm', type: 'text', value: j.name, 'aria-label': 'ชื่องาน' });
  name.addEventListener('input', () => { j.name = name.value; touch(); renderSide(); });
  box.replaceChildren(
    h('div', { class: 'hd' }, h('span', { class: 'swatch' }), name, h('span', { class: 'sp' }),
      h('label', { class: 'en' }, 'เปิดใช้งานงานนี้', switchEl(j.enabled, (v) => { j.enabled = v; touch(); renderSide(); updateLive(); })),
      h('button', { class: 'ibtn', title: 'เปลี่ยนสีงานนี้', onclick: () => { j.color = COLORS[(COLORS.indexOf(j.color) + 1) % COLORS.length]; setAccent(); touch(); renderAll(); } }, icon('palette')),
      h('button', { class: 'ibtn', title: 'ลบงานนี้', disabled: S.jobs.length <= 1, onclick: () => delJob(j) }, icon('trash'))),
    h('div', { class: 'tabs' }, TABS.map(([k, ic, label]) => h('button', { class: page === k ? 'on' : '', onclick: () => go(k) }, icon(ic), label))));
}
function renderAlert() {
  $('#alert').replaceChildren(...(errors.length ? [h('div', { class: 'alert' }, icon('alert'), h('ul', {}, errors.map((e) => h('li', {}, e))))] : []));
}
function renderPage() {
  const j = job(), box = $('#page');
  stopStream(); // leaving (or re-drawing) the steps page closes the live preview connection
  let body;
  if (page === 'activity') body = pageActivity();
  else if (page === 'settings') body = pageSettings();
  else if (!j) body = h('div');
  else body = { overview: pageOverview, target: pageTarget, steps: pageSteps, tempo: pageTempo }[page](j);
  box.replaceChildren(h('div', { class: 'page' }, body));
  box.scrollTop = 0;
  if (page === 'target') { fillTiles(); fillHint(); }
  if (page === 'steps') { fillPreview(); fillSteps(); }
  if (page === 'tempo') refreshSummary();
  if (page === 'activity') fillLogs();
  updateLive();
}

// ------------------------------------------------------------------ page: overview (schedule first)
const RING = { r: 88 }, RING_C = 2 * Math.PI * RING.r;
function modeOf(j, st) {
  if (!j.enabled) return 'off';
  if (st && st.state === 'waiting_window') return 'wait';
  if (st && st.state === 'running') return cycleOf(j.plan) >= SLOW_MS && st.nextInMs >= 0 ? 'count' : 'rapid';
  return 'idle';
}
function seqChips(j) {
  const st = j.plan.steps, out = [];
  st.slice(0, 5).forEach((s, i) => {
    if (i) out.push(h('span', { class: 'arrow' }, '→'));
    out.push(h('span', { class: 'chip' }, h('i', {}, i + 1), describe(s)[0]));
  });
  if (st.length > 5) out.push(h('span', { class: 'faint' }, `+${st.length - 5} ท่า`));
  if (!st.length) out.push(h('span', { class: 'chip' }, 'ยังไม่มีท่า'));
  return h('div', { class: 'seqchips' }, out, h('button', { class: 'ibtn sm', title: 'แก้ท่า', onclick: () => go('steps') }, icon('edit')));
}
function pageOverview(j) {
  const slow = cycleOf(j.plan) >= SLOW_MS;
  const ring = h('div', { class: 'ring idle', id: 'ring' }, (() => {
    const s = document.createElementNS(NS, 'svg'); s.setAttribute('viewBox', '0 0 200 200');
    s.innerHTML = `<circle class="track" cx="100" cy="100" r="${RING.r}"/><circle class="prog" id="r-prog" cx="100" cy="100" r="${RING.r}" stroke-dasharray="${RING_C}" stroke-dashoffset="${RING_C}"/>`;
    return s;
  })(), h('div', { class: 'mid' }, h('div', { class: 't', id: 'r-t' }, '--:--'), h('div', { class: 'l', id: 'r-l' }), h('div', { class: 's', id: 'r-s' })));
  return [
    h('div', { class: 'card hero' },
      h('div', {}, h('div', { class: 'cap' }, 'Schedule'), h('div', { class: 'big' }, headline(j)),
        h('div', { class: 'facts' }, facts(j).map((t) => h('span', { class: 'chip' }, t)), h('span', { class: 'chip' }, icon('crosshair'), targetText(j))), seqChips(j)),
      ring),
    h('div', { class: 'tiles4' },
      h('div', { class: 'stat' }, h('small', {}, 'Clicks'), h('b', { id: 'm-clicks' }, '0')),
      h('div', { class: 'stat' }, h('small', {}, 'Rounds'), h('b', { id: 'm-rounds' }, '0')),
      h('div', { class: 'stat' }, h('small', {}, 'Run time'), h('b', { id: 'm-time' }, '00:00')),
      h('div', { class: 'stat' }, h('small', {}, 'Late · Skip'), h('b', { id: 'm-late' }, '0', h('i', {}, '/ 0')))),
    h('div', { class: 'cols' },
      slow
        ? h('div', { class: 'card' }, h('h5', {}, h('span', {}, 'รอบถัดไป'), h('span', { id: 'up-note', class: 'faint', style: { 'letter-spacing': 0, 'text-transform': 'none' } })),
          h('div', { class: 'up', id: 'up' }), h('div', { class: 'more', id: 'up-more' }, jitterRange(j)))
        : h('div', { class: 'card' }, h('h5', {}, h('span', {}, 'Live rate'), h('span', { id: 's-max', class: 'faint' })), h('canvas', { class: 'spark', id: 'spark' })),
      h('div', { class: 'card' }, h('h5', {}, 'Now'),
        h('div', { class: 'ticker', id: 'ticker' }, h('span', { class: 'led' }), h('div', { class: 'tx' }, h('div', { id: 't-main' }, 'ยังไม่ได้เริ่ม'), h('small', { id: 't-sub' }))))),
  ];
}
function setRing(frac) {
  const el = $('#r-prog'); if (!el) return;
  const off = (RING_C * (1 - clamp(frac, 0, 1))).toFixed(1);
  if (el.dataset.o !== off) { el.dataset.o = off; el.style.strokeDashoffset = off; }
}
function updateLive() {
  updateSide();
  const j = job();
  if (!j || page !== 'overview' || !$('#ring')) return;
  const st = jobState(j.id), mode = modeOf(j, st), cyc = cycleOf(j.plan), now = Date.now(), slow = cyc >= SLOW_MS;
  const ringEl = $('#ring'); if (ringEl.className !== 'ring ' + mode) ringEl.className = 'ring ' + mode;
  const hkIdle = j.hotkey && (j.trigger || 'global') !== 'global' ? `กด ${hotkeyLabel(j.hotkey)} ${j.trigger === 'once' ? 'เพื่อเล่นชุด' : 'เพื่อเปิด/ปิด'}` : '';
  let t, l, s, frac;
  if (mode === 'off') { t = '—'; l = 'ปิดใช้งานงานนี้'; s = ''; frac = 0; }
  else if (mode === 'wait') { t = 'รอ'; l = 'รอหน้าต่างเป้าหมาย'; s = targetText(j); frac = 0; }
  else if (mode === 'count') { t = fmtCount(st.nextInMs); l = 'ถึงรอบถัดไป'; s = 'เวลา ' + fmtClock(now + st.nextInMs); frac = st.nextInMs / cyc; }
  else if (mode === 'rapid') { t = trim(st.cpsRecent); l = `${unitName(j.plan)} / วินาที`; s = `เป้า ${trim(rate(j))}`; frac = st.cpsRecent / Math.max(rate(j) * 1.25, 1); }
  else if (slow) { t = fmtCount(cyc); l = 'ช่วงห่างต่อรอบ'; s = hkIdle || 'กดเริ่มเพื่อนับถอยหลัง'; frac = 1; }
  else { t = trim(rate(j)); l = `${unitName(j.plan)} / วินาที (เป้า)`; s = hkIdle || 'กดเริ่มทำงาน'; frac = 0; }
  setText('#r-t', t); setText('#r-l', l); setText('#r-s', s); setRing(frac);
  setText('#m-clicks', st ? st.clicks.toLocaleString() : '0');
  setText('#m-rounds', st ? st.rounds.toLocaleString() : '0');
  const sec = st ? Math.floor(st.activeS) : 0;
  setText('#m-time', sec >= 3600 ? `${Math.floor(sec / 3600)}:${pad2(Math.floor((sec % 3600) / 60))}:${pad2(sec % 60)}` : `${pad2(Math.floor(sec / 60))}:${pad2(sec % 60)}`);
  const late = $('#m-late'), lt = `${st ? st.late : 0}/ ${st ? st.skipped : 0}`;
  if (late && late.dataset.v !== lt) { late.dataset.v = lt; late.replaceChildren(String(st ? st.late : 0), h('i', {}, `/ ${st ? st.skipped : 0}`)); }
  const tk = $('#ticker'); tk.className = 'ticker' + (mode === 'count' || mode === 'rapid' ? ' on' : '');
  setText('#t-main', mode === 'wait' ? 'รอหน้าต่างเป้าหมาย…' : st && st.error ? 'ผิดพลาด: ' + st.error : st && st.state === 'running' ? st.lastAction || '…' : 'ยังไม่ได้เริ่ม');
  setText('#t-sub', st && st.window ? st.window : targetText(j));
  if (slow) fillUpcoming(st, mode, cyc, now); else drawSpark(j);
}
function fillUpcoming(st, mode, cyc, now) {
  const box = $('#up'); if (!box) return;
  if (mode !== 'count' && mode !== 'idle') {
    if (box.dataset.sig !== mode) { box.dataset.sig = mode; box.replaceChildren(h('div', { class: 'empty', style: { padding: '24px' } }, mode === 'wait' ? 'รอหน้าต่างเป้าหมายก่อน จึงจะนับรอบได้' : 'งานนี้ปิดใช้งานอยู่')); }
    setText('#up-note', '');
    return;
  }
  const first = mode === 'count' ? st.nextInMs : 0, rows = [];
  for (let k = 0; k < 2; k++) { // only the nearest rounds: a long list of future times is noise
    const at = now + first + k * cyc;
    const rel = k === 0 ? (mode === 'idle' ? 'ทันทีที่กดเริ่ม' : 'อีก ' + fmtCount(first)) : (mode === 'idle' ? '+ ' : 'อีก ') + fmtCount(first + k * cyc);
    rows.push([fmtClock(at), rel, k === 0]);
  }
  const sig = mode + rows.map((r) => r.join('~')).join('|');
  setText('#up-note', mode === 'idle' ? 'ถ้ากดเริ่มตอนนี้' : 'เวลาโดยประมาณ');
  if (box.dataset.sig === sig) return;
  box.dataset.sig = sig;
  box.replaceChildren(...rows.map(([c, r, first0]) => h('div', { class: 'u' + (first0 ? ' now' : '') }, h('i'), h('span', { class: 'c' }, c), h('span', { class: 'r' }, r))));
}
function drawSpark(j) {
  const cv = $('#spark');
  if (!cv) return;
  const dpr = window.devicePixelRatio || 1, W = cv.clientWidth, H = cv.clientHeight;
  if (!W) return;
  if (cv.width !== Math.round(W * dpr)) { cv.width = Math.round(W * dpr); cv.height = Math.round(H * dpr); }
  const g = cv.getContext('2d'); g.setTransform(dpr, 0, 0, dpr, 0, 0); g.clearRect(0, 0, W, H);
  const data = series[j.id] || [], tgt = rate(j), top = Math.max(tgt * 1.25, 1);
  const col = getComputedStyle(document.documentElement).getPropertyValue('--job').trim() || '#8FB8AE';
  const max = Math.max(top, ...data, 1);
  setText('#s-max', `สูงสุด ${max.toFixed(0)}/วิ`);
  g.strokeStyle = 'rgba(150,180,170,.35)'; g.setLineDash([3, 5]); g.lineWidth = 1;
  const ty = H - 6 - (tgt / max) * (H - 14); g.beginPath(); g.moveTo(0, ty); g.lineTo(W, ty); g.stroke(); g.setLineDash([]);
  if (data.length < 2) return;
  const n = 120, pts = data.slice(-n).map((v, i, a) => [W - (a.length - 1 - i) * (W / (n - 1)), H - 6 - (v / max) * (H - 14)]);
  const grad = g.createLinearGradient(0, 0, 0, H); grad.addColorStop(0, col + '66'); grad.addColorStop(1, col + '00');
  g.beginPath(); g.moveTo(pts[0][0], H); for (const [x, y] of pts) g.lineTo(x, y); g.lineTo(pts.at(-1)[0], H); g.closePath(); g.fillStyle = grad; g.fill();
  g.beginPath(); pts.forEach(([x, y], i) => (i ? g.lineTo(x, y) : g.moveTo(x, y))); g.strokeStyle = col; g.lineWidth = 2; g.lineJoin = 'round'; g.stroke();
}

// ------------------------------------------------------------------ page: target
const AV = ['#4D7B73', '#27524B', '#5E8F86', '#6B8F71', '#3F7A8C', '#7A8F5E'];
const avColor = (s) => AV[[...s].reduce((a, c) => a + c.charCodeAt(0), 0) % AV.length];
function iconBox(w, cls = '') {
  const prog = w ? w.program : '';
  return h('div', { class: 'ico ' + cls, style: w && w.icon ? {} : { background: avColor(prog || '?') } }, w && w.icon ? h('img', { src: w.icon, alt: '' }) : (prog || '?')[0].toUpperCase());
}
function pageTarget(j) {
  const cur = windows.find((w) => j.target.program && lc(w.program) === lc(j.target.program));
  const head = h('div', {}, h('div', { class: 'cap' }, 'Target'), h('h2', { class: 'h2' }, 'โปรแกรมที่', h('b', {}, 'จะให้ทำงาน')),
    h('p', { class: 'sub' }, 'แตะเพื่อเลือกจากหน้าต่างที่เปิดอยู่ ทำหลายโปรแกรมพร้อมกันได้ แต่เมาส์/คีย์บอร์ดมีชุดเดียว บอทจะสลับหน้าต่างทำทีละรอบ'));
  if (j.unguarded) {
    return [head, h('div', { class: 'empty' }, icon('alert'), h('div', {}, 'โหมด “ไม่จำกัดหน้าต่าง” เปิดอยู่'), h('div', { class: 'faint' }, 'บอทจะส่งอินพุตไปยังหน้าต่างที่อยู่หน้าสุดเสมอ (ไม่ต้องเลือกโปรแกรม)'),
      h('div', { style: { 'margin-top': '14px' } }, h('button', { class: 'btn accent', onclick: () => { j.unguarded = false; touch(); preview = null; renderAll(); } }, 'กลับไปเลือกโปรแกรม')))];
  }
  const search = h('input', { type: 'text', placeholder: 'ค้นหาโปรแกรม หรือชื่อหน้าต่าง…', value: winQuery });
  search.addEventListener('input', () => { winQuery = search.value; fillTiles(); });
  const title = h('input', { type: 'text', placeholder: 'เว้นว่าง = ทุกหน้าต่างของโปรแกรมนี้', value: j.target.title || '' });
  title.addEventListener('input', () => { j.target.title = title.value; touch(); fillHint(); renderSide(); });
  return [head, androidCard(j),
    h('div', { class: 'card' }, h('div', { class: 'cur' }, iconBox(cur, 'lg'),
      h('div', { class: 't' }, h('b', {}, j.target.program || 'ยังไม่ได้เลือกโปรแกรม'), h('span', {}, targetText(j))), h('span', { id: 'hint', class: 'status' }))),
    h('div', { class: 'row' }, h('div', { class: 'search' }, icon('search'), search),
      h('button', { class: 'btn', onclick: refreshWindows }, icon('refresh'), 'รีเฟรช'),
      h('button', { class: 'btn accent', onclick: () => grabWindow(j) }, icon('target'), 'จับหน้าต่างที่ฉันคลิกต่อไป')),
    h('div', { class: 'tiles', id: 'tiles' }),
    h('details', { class: 'adv' }, h('summary', {}, icon('gear'), 'ตัวเลือกเพิ่มเติม'),
      h('div', { class: 'in' },
        h('div', { class: 'grid2' }, field('ชื่อหน้าต่างต้องมีคำว่า (ไม่บังคับ)', title), field('เฉพาะหน้าต่างบนจอ', monitorSelect(j))),
        h('div', { class: 'line' }, h('span', {}, 'ไม่จำกัดหน้าต่าง (ส่งไปยังหน้าต่างหน้าสุดเสมอ)'), switchEl(false, (v) => { j.unguarded = v; touch(); preview = null; renderAll(); })),
        h('div', { class: 'note' }, 'ใช้ได้เฉพาะตอนเปิดงานเดียว และต้องระวังเมาส์ไปโดนโปรแกรมอื่น'))),
  ];
}
// ---- Android emulator (adb): the bot's OWN pointer — nothing of the PC's mouse, keyboard or focus is used
let adbInfo = null, adbBusy = false;
async function refreshAdb() {
  if (adbBusy) return;
  adbBusy = true;
  try { adbInfo = await api.ListAdbDevices(); } catch (e) { adbInfo = { devices: [], error: String(e) }; }
  adbBusy = false;
  const box = $('#adblist'); if (box) fillAdb(box);
}
function fillAdb(box) {
  const j = job(); if (!j || !box) return;
  if (!adbInfo) { box.replaceChildren(h('div', { class: 'faint' }, 'กด “ค้นหาอุปกรณ์” เพื่อดูโปรแกรมจำลอง Android ที่เปิดอยู่')); return; }
  const rows = (adbInfo.devices || []).map((d) => h('button', { class: 'tile' + (j.target.adb === d.serial ? ' sel' : ''), onclick: () => {
    j.target = { program: '', title: '', adb: d.serial }; touch(); preview = null; renderAll();
  } }, h('div', { class: 't' }, h('b', {}, d.model || d.serial), h('span', { class: 'ellip' }, `${d.serial} · ${d.state}`)), h('span', { class: 'tick' }, icon('check'))));
  box.replaceChildren(...rows, ...(adbInfo.error ? [h('div', { class: 'note' }, adbInfo.error)] : []));
}
function androidCard(j) {
  const path = h('input', { type: 'text', placeholder: 'path ของ adb.exe (เว้นว่าง = หาให้เอง)', value: '' });
  const box = h('div', { id: 'adblist', class: 'tiles' });
  const card = h('div', { class: 'card' },
    h('h5', {}, 'Android emulator · เมาส์ของบอทเอง'),
    h('p', { class: 'faint', style: { 'font-size': '12.5px' } }, 'รัน Roblox ในโปรแกรมจำลอง (BlueStacks / LDPlayer / MuMu) แล้วเลือกที่นี่ บอทจะแตะ ลาก เลื่อน ผ่าน ADB ในตัวจำลองเอง ไม่แตะเมาส์ คีย์บอร์ด หรือโฟกัสของคุณเลย และหน้าต่างจำลองถูกบังหรือย่อได้'),
    h('div', { class: 'row' }, h('button', { class: 'btn accent', onclick: refreshAdb }, icon('refresh'), 'ค้นหาอุปกรณ์'),
      j.target.adb ? h('button', { class: 'btn', onclick: () => { j.target = { program: '', title: '' }; touch(); preview = null; renderAll(); } }, 'เลิกใช้ Android') : ''),
    box,
    h('details', { class: 'adv' }, h('summary', {}, icon('gear'), 'ตั้ง path ของ adb.exe'),
      h('div', { class: 'in' }, field('adb.exe', path), h('button', { class: 'btn', onclick: async () => {
        const err = await api.SetAdbPath(path.value); toast(err || 'บันทึก path แล้ว', err ? 'bad' : 'ok'); if (!err) refreshAdb();
      } }, 'บันทึก'))));
  fillAdb(box);
  return card;
}
function monitorSelect(j) {
  const s = h('select', {}, h('option', { value: '' }, 'ทุกจอ'),
    ...monitors.map((m) => h('option', { value: m.index, selected: j.target.monitor === m.index }, `จอ ${m.index + 1}${m.primary ? ' (หลัก)' : ''} — ${m.w}×${m.h}`)));
  s.addEventListener('change', () => { if (s.value === '') delete j.target.monitor; else j.target.monitor = Number(s.value); touch(); fillHint(); renderSide(); });
  return s;
}
function fillTiles() {
  const j = job(), box = $('#tiles');
  if (!box || !j) return;
  const q = lc(winQuery);
  const list = windows.filter((w) => !q || lc(w.title).includes(q) || lc(w.program).includes(q));
  box.replaceChildren(...(list.length ? list.map((w) => {
    const sel = j.target.program && lc(j.target.program) === lc(w.program);
    return h('button', { class: 'tile' + (sel ? ' sel' : ''), onclick: () => pickWindow(j, w) }, iconBox(w),
      h('div', { class: 't' }, h('b', {}, w.title), h('span', { class: 'ellip' }, `${w.program}${w.monitor >= 0 ? ` · จอ ${w.monitor + 1}` : ''}${w.minimized ? ' · ย่ออยู่' : ''}`)),
      h('span', { class: 'tick' }, icon('check')));
  }) : [h('div', { class: 'empty', style: { 'grid-column': '1 / -1' } }, windows.length ? 'ไม่พบรายการที่ค้นหา' : 'ยังไม่พบหน้าต่าง — กดรีเฟรช')]));
}
function pickWindow(j, w) { j.target.program = w.program; j.target.title = ''; delete j.target.adb; touch(); preview = null; renderAll(); }
function fillHint() {
  const j = job(), el = $('#hint');
  if (!el || !j) return;
  const found = windows.filter((w) => matches(j.target, w.program, w.title) && (j.target.monitor == null || w.monitor === j.target.monitor || w.minimized));
  let cls = 'status', msg;
  if (j.target.adb) { el.className = 'status ok'; el.textContent = 'ใช้ Android ผ่าน ADB — ไม่แตะเมาส์/โฟกัสของคุณ'; return; }
  if (!j.target.program && !j.target.title) { cls += ' bad'; msg = 'เลือกโปรแกรมจากรายการด้านล่าง'; }
  else if (found.length === 0) { cls += ' warn'; msg = 'ยังไม่พบหน้าต่าง — เปิดโปรแกรมก่อนกดเริ่ม (บอทรอเอง)'; }
  else if (found.length === 1) { cls += ' ok'; msg = 'พบ 1 หน้าต่าง'; }
  else { cls += ' warn'; msg = `พบ ${found.length} หน้าต่าง — บอทเลือกอันที่โฟกัสอยู่ก่อน`; }
  el.className = cls; el.textContent = msg;
}
async function refreshWindows() {
  [windows, monitors] = await Promise.all([api.ListWindows(), api.Monitors()]);
  fillTiles(); fillHint();
}
async function grabWindow(j) {
  toast('คลิกที่หน้าต่างโปรแกรมที่ต้องการภายใน 10 วินาที…');
  const w = await api.WaitForWindow(10000);
  if (!w || !w.hwnd) { toast('หมดเวลา — ไม่พบหน้าต่างใหม่', 'bad'); return; }
  j.target.program = w.program; j.target.title = '';
  touch(); await refreshWindows(); preview = null; renderAll();
  toast(`เลือก ${w.program} แล้ว`, 'ok');
}

// ------------------------------------------------------------------ page: steps
function pageSteps() {
  return [h('div', {}, h('div', { class: 'cap' }, 'Sequence'), h('h2', { class: 'h2' }, 'ท่าและ', h('b', {}, 'จุดคลิก')),
    h('p', { class: 'sub' }, `คลิกบนภาพสดเพื่อวางจุด · ลากเมาส์บนภาพเพื่อสร้างท่าลาก · ลากแถวเพื่อเรียงลำดับ หรือกด ${S.hotkeyPick.toUpperCase()} ตอนเมาส์อยู่บนโปรแกรมเพื่อเก็บจุดจริง`)),
  h('div', { class: 'split' },
    h('div', { id: 'previewbox' }),
    h('div', { class: 'card' }, h('h5', {}, h('span', {}, 'ลำดับท่าต่อ 1 รอบ'), h('span', { id: 'st-count', class: 'faint', style: { 'letter-spacing': 0, 'text-transform': 'none' } })),
      h('div', { class: 'timeline', id: 'steps' }),
      h('div', { class: 'addrow', style: { 'margin-top': '14px' } }, Object.entries(KINDS).map(([k, [ic, label]]) => h('button', { class: 'btn sm', onclick: () => newStepDialog(k) }, icon(ic), label)))))];
}
// Live preview: an <img> pointed at the Go side's MJPEG stream (the browser decodes it; no JS per frame). The stream
// only runs while this page is open and the window is visible; leaving the page or hiding the app closes it.
function stopStream() {
  const img = $('#pbox img.live');
  if (img) img.src = '';              // closes the connection, so Go stops capturing
  if (infoTimer) { clearInterval(infoTimer); infoTimer = 0; }
}
async function fetchPreview() {
  const j = job();
  if (!j || page !== 'steps' || document.hidden) return;
  let info;
  try { info = await api.StreamInfo(j.id, 800); } catch { return; }
  if (job() !== j || page !== 'steps') return;
  const was = preview;
  preview = info;
  if (!was || !!was.error !== !!info.error || was.url !== info.url || !$('#pbox')) { fillPreview(); return; }
  if (was.w !== info.w || was.h !== info.h || was.l !== info.l || was.t !== info.t) { // window moved / resized
    const c = $('#pbox .coord'); if (c) c.textContent = `${info.title} · ${info.w}×${info.h}`;
    drawMarkers();
  }
}
function previewCoord(j, fx, fy) {
  const px = Math.round(fx * preview.w), py = Math.round(fy * preview.h);
  return effSpace(j) === 'window' ? [px, py] : [preview.l + px, preview.t + py];
}
function fillPreview() {
  const j = job(), box = $('#previewbox');
  if (!box || !j) return;
  if (!preview) fetchPreview();
  if (!infoTimer) infoTimer = setInterval(fetchPreview, 3000);
  if (!preview || preview.error || !preview.url) {
    box.replaceChildren(h('div', { class: 'empty' }, icon('camera'), h('div', {}, preview?.error || 'กำลังเชื่อมต่อ…'),
      h('div', { class: 'faint' }, 'เลือกโปรแกรมเป้าหมายแล้วภาพสดของหน้าต่างนั้นจะขึ้นที่นี่ (ถึงมีหน้าต่างอื่นบังอยู่ก็ยังเห็น)'),
      h('div', { style: { 'margin-top': '14px' } }, h('button', { class: 'btn', onclick: fetchPreview }, 'ลองใหม่'))));
    return;
  }
  const img = h('img', { class: 'live', src: preview.url, alt: 'live preview', draggable: false });
  const coord = h('div', { class: 'coord' }, `${preview.title} · ${preview.w}×${preview.h}`);
  const wrap = h('div', { class: 'pv', id: 'pbox' }, img, coord, h('div', { class: 'bar' }, h('span', { class: 'chip' }, 'สด')));
  wrap.addEventListener('mousemove', (e) => {
    const r = img.getBoundingClientRect();
    const [x, y] = previewCoord(j, (e.clientX - r.left) / r.width, (e.clientY - r.top) / r.height);
    coord.textContent = `(${x}, ${y})${effSpace(j) === 'window' ? ' ในหน้าต่าง' : ' บนจอ'}`;
  });
  wrap.addEventListener('mouseleave', () => { coord.textContent = `${preview.title} · ${preview.w}×${preview.h}`; });
  // press-release on the picture: a short press places a click, a drag places a drag step (start -> end)
  let down = null;
  const at = (e) => { const r = img.getBoundingClientRect(); return { cx: e.clientX, cy: e.clientY, c: previewCoord(j, (e.clientX - r.left) / r.width, (e.clientY - r.top) / r.height) }; };
  wrap.addEventListener('mousedown', (e) => { if (e.button === 0 && e.target === img) down = at(e); });
  wrap.addEventListener('mouseup', (e) => {
    if (!down || e.button !== 0) return;
    const up = at(e), moved = Math.hypot(up.cx - down.cx, up.cy - down.cy);
    const [x, y] = down.c, [x2, y2] = up.c;
    down = null;
    if (moved > 14) { addStep({ kind: 'drag', x, y, x2, y2, ms: 400, button: 'left' }); toast(`เพิ่มท่าลาก (${x},${y}) → (${x2},${y2})`, 'ok'); }
    else addStep({ kind: 'click', x, y, button: 'left' });
  });
  box.replaceChildren(wrap);
  drawMarkers();
}
function drawMarkers() {
  const j = job(), wrap = $('#pbox');
  if (!wrap || !preview || !preview.url) return;
  wrap.querySelectorAll('.marker').forEach((m) => m.remove());
  j.plan.steps.forEach((s, i) => {
    if (s.kind !== 'click' || s.x == null) return;
    const fx = (effSpace(j) === 'window' ? s.x : s.x - preview.l) / preview.w;
    const fy = (effSpace(j) === 'window' ? s.y : s.y - preview.t) / preview.h;
    if (fx < -0.1 || fx > 1.1 || fy < -0.1 || fy > 1.1) return;
    const out = fx < 0 || fx > 1 || fy < 0 || fy > 1;
    wrap.append(h('div', { class: 'marker' + (out ? ' bad' : ''), style: { left: clamp(fx, 0, 1) * 100 + '%', top: clamp(fy, 0, 1) * 100 + '%' } }, i + 1));
  });
}
function fillSteps() {
  const j = job(), box = $('#steps');
  if (!box || !j) return;
  const st = j.plan.steps;
  setText('#st-count', `${st.length} ท่า`);
  let dragFrom = -1;
  box.replaceChildren(...(st.length ? st.map((s, i) => {
    const [ic] = KINDS[s.kind] || ['cursor'];
    const [main, subt] = describe(s);
    const row = h('div', { class: 'st', draggable: true },
      h('span', { class: 'grip' }, icon('grip')), h('span', { class: 'n' }, i + 1), h('div', { class: 'badge k-' + s.kind }, icon(ic)),
      h('div', { class: 'd ellip' }, main, h('small', {}, subt)),
      h('div', { class: 'acts' },
        h('button', { class: 'ibtn sm', title: 'ขึ้น', disabled: i === 0, onclick: () => moveStep(i, -1) }, icon('up')),
        h('button', { class: 'ibtn sm', title: 'ลง', disabled: i === st.length - 1, onclick: () => moveStep(i, 1) }, icon('down')),
        h('button', { class: 'ibtn sm', title: 'ทำสำเนา', onclick: () => { st.splice(i + 1, 0, structuredClone(s)); stepsChanged(); } }, icon('copy')),
        h('button', { class: 'ibtn sm', title: 'แก้ไข', onclick: () => editStep(i) }, icon('edit')),
        h('button', { class: 'ibtn sm', title: 'ลบ', onclick: () => { st.splice(i, 1); stepsChanged(); } }, icon('trash'))));
    row.addEventListener('dragstart', (e) => { dragFrom = i; row.classList.add('drag'); e.dataTransfer.effectAllowed = 'move'; e.dataTransfer.setData('text/plain', String(i)); });
    row.addEventListener('dragend', () => row.classList.remove('drag'));
    row.addEventListener('dragover', (e) => { e.preventDefault(); row.classList.add('over'); });
    row.addEventListener('dragleave', () => row.classList.remove('over'));
    row.addEventListener('drop', (e) => { e.preventDefault(); row.classList.remove('over'); if (dragFrom >= 0 && dragFrom !== i) { const [m] = st.splice(dragFrom, 1); st.splice(i, 0, m); stepsChanged(); } });
    return row;
  }) : [h('div', { class: 'empty' }, icon('cursor'), h('div', {}, 'ยังไม่มีท่า'), h('div', { class: 'faint' }, 'คลิกที่ภาพ หรือกดปุ่มเพิ่มท่าด้านล่าง'))]));
  drawMarkers();
}
function stepsChanged() { touch(); fillSteps(); refreshSummary(); }
function addStep(s) { job().plan.steps.push(s); stepsChanged(); }
function moveStep(i, d) { const st = job().plan.steps; [st[i], st[i + d]] = [st[i + d], st[i]]; stepsChanged(); }
function newStepDialog(kind) {
  stepDialog({ kind, button: 'left', key: kind === 'key' || kind === 'hold' ? 'a' : '', ms: kind === 'hold' || kind === 'wait' ? 500 : kind === 'drag' ? 400 : 0, steps: kind === 'scroll' ? 1 : 0 }, (s) => addStep(s));
}
function editStep(i) { stepDialog(job().plan.steps[i], (s) => { job().plan.steps[i] = s; stepsChanged(); }); }
function stepDialog(init, onSave) {
  const s = structuredClone(init);
  const num = (v, ph) => h('input', { type: 'number', value: v ?? '', placeholder: ph });
  const kind = h('select', {}, Object.entries(KINDS).map(([k, [, label]]) => h('option', { value: k, selected: k === s.kind }, label)));
  const x = num(s.x, 'ว่าง = ตำแหน่งเมาส์ปัจจุบัน'), y = num(s.y, 'ว่าง = ตำแหน่งเมาส์ปัจจุบัน');
  const x2 = num(s.x2, 'จุดจบ x'), y2 = num(s.y2, 'จุดจบ y');
  const btn = h('select', {}, ['left', 'right', 'middle'].map((b) => h('option', { value: b, selected: (s.button || 'left') === b }, { left: 'ซ้าย', right: 'ขวา', middle: 'กลาง' }[b])));
  const key = h('input', { type: 'text', value: s.key || '', placeholder: 'เช่น a, w, space, f5' });
  const ms = h('input', { type: 'number', value: s.ms || 500, min: 1 });
  const steps = h('input', { type: 'number', value: s.steps || 1, min: -50, max: 50 });
  const rows = {
    point: h('div', {}, h('div', { class: 'grid2' }, field('x (จุดเริ่ม)', x), field('y (จุดเริ่ม)', y))),
    end: h('div', { class: 'grid2' }, field('x2 (จุดจบ)', x2), field('y2 (จุดจบ)', y2)),
    btn: field('ปุ่มเมาส์ (ลากด้วยปุ่มซ้ายใช้นิ้วเสมือน, ปุ่มขวาใช้เมาส์จริง)', btn),
    key: field('ปุ่มคีย์บอร์ด', key), ms: field('เวลา (ms)', ms), steps: field('ขั้นล้อ (ลบ = เลื่อนลง) — ว่างจุด = เลื่อนที่กลางหน้าต่าง', steps),
  };
  const show = () => {
    const k = kind.value;
    rows.point.style.display = k === 'click' || k === 'scroll' || k === 'drag' ? '' : 'none';
    rows.end.style.display = k === 'drag' ? '' : 'none';
    rows.btn.style.display = k === 'click' || k === 'drag' ? '' : 'none';
    rows.key.style.display = k === 'key' || k === 'hold' ? '' : 'none';
    rows.ms.style.display = k === 'hold' || k === 'wait' || k === 'drag' ? '' : 'none';
    rows.steps.style.display = k === 'scroll' ? '' : 'none';
  };
  kind.addEventListener('change', show); show();
  openModal('แก้ไขท่า', h('div', {}, field('ชนิด', kind), rows.point, rows.end, rows.btn, rows.key, rows.ms, rows.steps), [{ label: 'ยกเลิก' }, { label: 'ตกลง', cls: 'accent', run: (close) => {
    const k = kind.value, out = { kind: k };
    if (k === 'click' || k === 'scroll' || k === 'drag') {
      if ((x.value === '') !== (y.value === '')) { toast('ใส่ทั้ง x และ y หรือเว้นว่างทั้งคู่', 'bad'); return; }
      if (x.value !== '') { out.x = Number(x.value); out.y = Number(y.value); }
    }
    if (k === 'click' || k === 'drag') out.button = btn.value;
    if (k === 'drag') {
      if (out.x == null || x2.value === '' || y2.value === '') { toast('ลากต้องมีจุดเริ่มและจุดจบ', 'bad'); return; }
      out.x2 = Number(x2.value); out.y2 = Number(y2.value);
      out.ms = Number(ms.value);
      if (!(out.ms >= 50 && out.ms <= 60000)) { toast('เวลาลากต้องอยู่ระหว่าง 50–60000 ms', 'bad'); return; }
    }
    if (k === 'key' || k === 'hold') { out.key = key.value.trim(); if (!out.key) { toast('ใส่ชื่อปุ่ม', 'bad'); return; } }
    if (k === 'hold' || k === 'wait') { out.ms = Number(ms.value); if (!(out.ms >= 1)) { toast('เวลาต้องมากกว่า 0', 'bad'); return; } }
    if (k === 'scroll') { out.steps = Number(steps.value); if (!out.steps) { toast('ขั้นล้อต้องไม่เป็น 0', 'bad'); return; } }
    close(); onSave(out);
  } }]);
}

// ------------------------------------------------------------------ page: tempo (interval first)
const bestUnit = (ms) => (ms >= 3600000 && ms % 3600000 === 0 ? 'h' : ms >= 60000 && ms % 60000 === 0 ? 'm' : ms >= 1000 && ms % 1000 === 0 ? 's' : 'ms');
function intervalCard(j) {
  const p = j.plan;
  unitOf[j.id] ||= bestUnit(p.intervalMs);
  const U = () => UNITS.find((x) => x[0] === unitOf[j.id]);
  const num = h('input', { type: 'number', class: 'big', min: 0, step: 'any', 'aria-label': 'ช่วงห่างต่อรอบ' });
  const show = () => { num.value = trim(p.intervalMs / U()[2], 3); };
  const segBox = h('div');
  const drawSeg = () => segBox.replaceChildren(seg(UNITS.map((u) => [u[0], u[1]]), unitOf[j.id], (v) => { unitOf[j.id] = v; show(); drawSeg(); }));
  num.addEventListener('input', () => {
    const v = Number(num.value);
    if (num.value !== '' && v > 0) { p.intervalMs = clamp(Math.round(v * U()[2]), 1, 3600000); touch(); refreshSummary(); }
  });
  num.addEventListener('change', show); // snap back if the typed value was out of range
  const presets = h('div', { class: 'presets', id: 'presets' }, PRESETS.map(([label, ms]) => h('button', { class: 'chip', 'data-ms': ms, onclick: () => {
    p.intervalMs = ms; unitOf[j.id] = bestUnit(ms); show(); drawSeg(); touch(); refreshSummary();
  } }, label)));
  show(); drawSeg();
  return h('div', { class: 'card ivl' },
    h('div', {}, h('div', { class: 'cap' }, 'Interval'), h('div', { class: 'sub' }, 'ช่วงเวลาระหว่างแต่ละรอบ — ตั้งเป็นนาทีหรือชั่วโมงได้ (สูงสุด 1 ชั่วโมง)')),
    h('div', { class: 'bigrow' }, h('span', { class: 'lead' }, clicksOf(p) ? 'คลิกทุก' : 'ทำงานทุก'), num, segBox),
    presets,
    h('div', { class: 'sumbox', id: 'sumbox' }, h('div', { class: 'big', id: 'sum-big' }), h('div', { class: 'sm', id: 'sum-sm' })));
}
function triggerCard(j) {
  const trig = j.trigger || 'global';
  const note = trig === 'global' ? 'เริ่ม/หยุดพร้อมปุ่มเริ่มทั้งหมด (F8) — ตั้งปุ่มลัดของงานนี้ถ้าอยากกดเปิด/ปิดเอง'
    : trig === 'hotkey' ? 'กดปุ่มลัด = เปิด/ปิดงานนี้ตามจังหวะด้านล่าง'
    : 'กดปุ่มลัด = เล่นชุดนี้ซ้ำตามจำนวนรอบแล้วหยุดเอง';
  return h('div', { class: 'card' }, h('h5', {}, 'ปุ่มลัดและการเริ่ม'),
    h('div', { class: 'field' }, h('span', {}, 'ปุ่มลัดของงานนี้'),
      hotkeyButton(j.hotkey || '', (v) => {
        j.hotkey = v;
        if (!v) j.trigger = 'global';
        else if ((j.trigger || 'global') === 'global') { j.trigger = 'hotkey'; toast('เปลี่ยนโหมดเป็นกดปุ่มลัดเพื่อเปิด/ปิดงานนี้', 'ok'); }
        touch(); renderSide(); renderPage();
      }, { allowClear: true, others: [S.hotkeyToggle, S.hotkeyExit, S.hotkeyPick, ...S.jobs.filter((x) => x.id !== j.id).map((x) => x.hotkey)] })),
    h('div', { class: 'field', style: { 'margin-bottom': 0 } }, h('span', {}, 'โหมดการเริ่ม'),
      seg([['global', 'เริ่มพร้อมปุ่มเริ่มทั้งหมด'], ['hotkey', 'กด = เปิด/ปิดงานนี้'], ['once', 'กด = เล่นชุดซ้ำแล้วจบ']], trig, (v) => {
        j.trigger = v; if (v === 'global') j.hotkey = ''; touch(); renderSide(); renderPage();
      })),
    h('div', { class: 'note', style: { color: 'var(--muted)' } }, note));
}
function pageTempo(j) {
  const p = j.plan, trig = j.trigger || 'global';
  const rangePair = (label, arr, max) => h('div', { class: 'field', style: { 'margin-bottom': 10 } }, h('span', {}, label),
    h('div', { class: 'pair' },
      stepper(() => arr[0], (v) => (arr[0] = v), { min: 1, max, step: 1, unit: 'ต่ำ' }),
      stepper(() => arr[1], (v) => (arr[1] = v), { min: 1, max, step: 1, unit: 'สูง' })));
  return [
    h('div', {}, h('div', { class: 'cap' }, 'Tempo'), h('h2', { class: 'h2' }, 'จังหวะและ', h('b', {}, 'ความเป็นคน')), h('p', { class: 'sub' }, 'ทุกการเปลี่ยนมีผลทันที แม้กำลังรันอยู่')),
    triggerCard(j),
    trig === 'once'
      ? h('div', { class: 'card' }, h('div', { class: 'note', style: { color: 'var(--muted)', margin: 0 } }, 'โหมดกดครั้งเดียวไม่ใช้ช่วงห่าง — กดปุ่มลัดแล้วเล่นครบจำนวนรอบแล้วหยุดเอง'))
      : intervalCard(j),
    h('div', { class: 'grid2' },
      h('div', { class: 'card' }, h('h5', {}, 'Burst & Jitter'),
        h('div', { class: 'field' }, h('span', {}, 'สุ่มเวลา ±'), stepper(() => p.jitterPct, (v) => (p.jitterPct = v), { min: 0, max: 100, step: 5, unit: 'เปอร์เซ็นต์' })),
        h('div', { class: 'field' }, h('span', {}, trig === 'once' ? 'จำนวนรอบต่อการกด' : 'รัวต่อชุด'), stepper(() => p.burstCount, (v) => (p.burstCount = v), { min: 1, max: 1000, step: 1, unit: 'ครั้ง' })),
        h('div', { class: 'field', style: { 'margin-bottom': 0 } }, h('span', {}, trig === 'once' ? 'เว้นระหว่างรอบ' : 'เว้นระหว่างรัว'), stepper(() => p.burstGapMs, (v) => (p.burstGapMs = v), { min: 0, max: 60000, step: 5, unit: 'มิลลิวินาที' }))),
      h('div', { class: 'card' }, h('h5', {}, 'Human · ความเป็นคน'),
        slider('ความเร็วการเคลื่อนเมาส์', () => j.speed, (v) => (j.speed = v), { min: 0.5, max: 3, step: 0.1, fmt: (v) => v.toFixed(1) + '×', left: 'ช้า', right: 'เร็ว' }),
        slider('ความเป็นคน', () => j.humanness, (v) => (j.humanness = v), { min: 0, max: 1, step: 0.05, fmt: (v) => Math.round(v * 100) + '%', left: 'เหมือนเครื่อง', right: 'เหมือนคน' }),
        h('div', { class: 'line' }, h('span', {}, 'พักสั้น / พักยาวอัตโนมัติ'), switchEl(p.pausesEnabled, (v) => { p.pausesEnabled = v; touch(); renderPage(); })),
        p.pausesEnabled ? h('div', { class: 'pranges' },
          rangePair('พักสั้นทุก … รอบ: ต่ำ–สูง', p.shortEvery, 1000),
          rangePair('พักสั้นนาน … ms: ต่ำ–สูง', p.shortMs, 60000),
          rangePair('พักยาวทุก … รอบ: ต่ำ–สูง', p.longEvery, 1000),
          rangePair('พักยานาน … วินาที: ต่ำ–สูง', p.longS, 3600)) : null)),
    h('div', { class: 'card' }, h('h5', {}, 'Coordinates · พิกัดจุดคลิก'),
      h('div', { class: 'row' }, h('span', { class: 'faint', style: { 'font-size': '12.5px' } },
        j.unguarded ? 'โหมดไม่จำกัดหน้าต่างใช้พิกัดจอเสมอ' : 'พิกัดอิงหน้าต่างของโปรแกรมเป้าหมายเสมอ — ย้ายหรือเปลี่ยนจอ จุดก็ยังตรง'))),
    h('div', {}, h('button', { class: 'btn', onclick: dryRun }, icon('flask'), 'ทดลอง (dry-run) — ไม่ส่งอินพุตจริง')),
  ];
}
function refreshSummary() { // live "what will this do" text under the interval editor + rail card text
  const j = job();
  if (j && $('#sum-big')) {
    $('#sum-big').replaceChildren(...headline(j));
    $('#sum-sm').replaceChildren(...[facts(j).join(' · '), jitterRange(j), `เป้าหมาย: ${targetText(j)}`].filter(Boolean).map((t) => h('div', {}, t)));
    document.querySelectorAll('#presets .chip').forEach((c) => c.classList.toggle('on', Number(c.dataset.ms) === j.plan.intervalMs));
  }
  updateSide();
}
async function dryRun() {
  await saveNow();
  const r = await api.DryRun(10);
  if (r.error) { toast(r.error, 'bad'); return; }
  openModal('ผลทดลอง 10 วินาที', h('div', {}, h('div', { style: { 'margin-bottom': '12px', 'line-height': '1.7' } }, r.summary.map((s) => h('div', {}, s))), h('pre', { class: 'timeline-pre' }, r.lines.join('\n'))), [{ label: 'ปิด', cls: 'accent' }], true);
}

// ------------------------------------------------------------------ page: activity (log)
function pageActivity() {
  const q = h('input', { type: 'text', placeholder: 'กรองบันทึก…', value: logQuery });
  q.addEventListener('input', () => { logQuery = q.value; fillLogs(); });
  return [h('div', { class: 'row' }, h('div', { class: 'search' }, icon('search'), q), h('span', { class: 'faint', id: 'log-n' })),
    h('div', { class: 'card' }, h('div', { class: 'logs', id: 'logs' }))];
}
function fillLogs() {
  const box = $('#logs'); if (!box) return;
  const atEnd = box.scrollHeight - box.scrollTop - box.clientHeight < 40;
  const q = lc(logQuery), list = logs.filter((l) => !q || lc(l.msg).includes(q));
  box.replaceChildren(...(list.length ? list.map((l) => h('div', {}, h('b', {}, l.time), h('span', {}, l.msg))) : [h('div', {}, 'ยังไม่มีบันทึก')]));
  setText('#log-n', `${list.length} รายการ`);
  if (atEnd) box.scrollTop = box.scrollHeight;
}

// ------------------------------------------------------------------ in-app update (GitHub Releases)
const updateBytes = (n) => (n >= 1048576 ? trim(n / 1048576) + ' MB' : n >= 1024 ? trim(n / 1024) + ' KB' : `${n} B`);
async function checkUpdate() {
  updState = 'checking'; updErr = ''; renderPage();
  let info = null;
  try { info = await api.CheckUpdate(); } catch (e) { updErr = String((e && e.message) || e); }
  if (info && info.error) updErr = info.error;
  updInfo = info && !info.error ? info : null;
  updState = updErr ? 'error' : info && info.available ? 'available' : 'latest';
  renderPage();
}
async function installUpdate() {
  if (updState === 'downloading') return;
  updState = 'downloading'; updErr = ''; renderPage();
  await new Promise((r) => setTimeout(r, 30)); // let the button paint "กำลังดาวน์โหลด…" before the blocking call
  await saveNow();
  let err = '';
  try { err = await api.InstallUpdate(); } catch (e) { err = String((e && e.message) || e); }
  if (err) { updErr = err; updState = 'error'; renderPage(); toast(err, 'bad'); return; }
  updState = 'restarting'; renderPage();
}
function updateCard() {
  const cur = appVersion || '—', info = updInfo;
  const left = [], right = [];
  if (updState === 'idle') {
    left.push(h('div', {}, 'ตรวจหาอัปเดตจาก GitHub Releases'));
    left.push(h('div', { class: 'faint', style: { 'font-size': '12.5px' } }, 'ดาวน์โหลด ตรวจ sha256 แล้วเปิดโปรแกรมใหม่ให้เอง'));
    right.push(h('button', { class: 'btn sm', onclick: checkUpdate }, icon('refresh'), 'ตรวจหาอัปเดต'));
  } else if (updState === 'checking') {
    left.push(h('div', {}, 'กำลังตรวจสอบ GitHub Releases…'));
    right.push(h('button', { class: 'btn sm', disabled: true }, icon('refresh'), 'กำลังตรวจสอบ…'));
  } else if (updState === 'latest') {
    left.push(h('span', { class: 'status ok' }, `เป็นเวอร์ชันล่าสุดแล้ว · v${info ? info.latest : cur}`));
    right.push(h('button', { class: 'btn sm', onclick: checkUpdate }, icon('refresh'), 'ตรวจอีกครั้ง'));
  } else if (updState === 'available') {
    const sz = info && info.size ? ` · ${updateBytes(info.size)}` : '';
    left.push(h('span', { class: 'status warn' }, `มีเวอร์ชันใหม่ v${info.latest}${sz}`));
    if (info.notes) left.push(h('div', { class: 'faint', style: { 'font-size': '12.5px', 'white-space': 'pre-line', 'max-height': '84px', overflow: 'auto', 'line-height': '1.55' } }, info.notes));
    right.push(h('button', { class: 'btn sm', onclick: checkUpdate }, 'ตรวจอีกครั้ง'));
    right.push(h('button', { class: 'btn accent sm', onclick: installUpdate }, icon('bolt'), `อัปเดตเป็น v${info.latest}`));
  } else if (updState === 'downloading') {
    left.push(h('div', {}, `กำลังดาวน์โหลด v${info ? info.latest : ''} และตรวจสอบไฟล์…`));
    right.push(h('button', { class: 'btn sm', disabled: true }, icon('refresh'), 'กำลังดาวน์โหลด…'));
  } else if (updState === 'restarting') {
    left.push(h('span', { class: 'status ok' }, 'ดาวน์โหลดและตรวจสอบแล้ว — กำลังปิดแล้วเปิดโปรแกรมใหม่…'));
    right.push(h('button', { class: 'btn sm', disabled: true }, 'กำลังรีสตาร์ต…'));
  } else {
    left.push(h('div', { class: 'note', style: { margin: 0, 'white-space': 'pre-line', 'overflow-wrap': 'anywhere' } }, updErr || 'อัปเดตไม่สำเร็จ'));
    right.push(h('button', { class: 'btn sm', onclick: checkUpdate }, icon('refresh'), 'ลองใหม่'));
  }
  return h('div', { class: 'card' },
    h('h5', {}, 'อัปเดต · Update', h('span', { class: 'faint', style: { 'letter-spacing': 0, 'text-transform': 'none', 'font-weight': 400 } }, `v${cur}`)),
    h('div', { class: 'line' }, h('div', { style: { display: 'grid', gap: '6px', 'min-width': '0' } }, ...left),
      h('div', { class: 'row', style: { gap: '8px' } }, ...right)));
}

// ------------------------------------------------------------------ page: settings
function pageSettings() {
  return [
    h('div', { class: 'card' }, h('h5', {}, 'Hotkeys · ปุ่มลัด'), h('div', { class: 'keygrid' },
      field('เริ่ม / หยุด', hotkeyButton(S.hotkeyToggle, (v) => { S.hotkeyToggle = v; touch(); renderSide(); renderPage(); }, { others: [S.hotkeyExit, S.hotkeyPick, ...S.jobs.map((j) => j.hotkey)] })),
      field('ปิดโปรแกรม', hotkeyButton(S.hotkeyExit, (v) => { S.hotkeyExit = v; touch(); renderSide(); renderPage(); }, { others: [S.hotkeyToggle, S.hotkeyPick, ...S.jobs.map((j) => j.hotkey)] })),
      field('เก็บจุดเมาส์ (เพิ่มเป็นท่าคลิก)', hotkeyButton(S.hotkeyPick, (v) => { S.hotkeyPick = v; touch(); renderSide(); renderPage(); }, { others: [S.hotkeyToggle, S.hotkeyExit, ...S.jobs.map((j) => j.hotkey)] }))),
      h('div', { class: 'note', style: { color: 'var(--muted)', margin: '14px 0 0' } }, `ปิดหน้าต่าง (X) = ซ่อนลงถาด ทำงานต่อ · ออกด้วย ${hotkeyLabel(S.hotkeyExit)} หรือเมนูถาด`)),
    h('div', { class: 'card' }, h('h5', {}, 'Overlay · บนจอตอนทำงาน'),
      h('div', { class: 'line' }, h('span', {}, 'กรอบรอบหน้าต่างเป้าหมายตอนทำงาน'), switchEl(S.overlayHud, (v) => { S.overlayHud = v; touch(); }))),
    h('div', { class: 'card' }, h('h5', {}, 'Theme · ธีม'),
      seg([['dark', 'Midnight'], ['light', 'Mist'], ['auto', 'ตามระบบ']], S.theme, (v) => { S.theme = v; applyTheme(); touch(); renderSide(); renderPage(); })),
    updateCard(),
  ];
}

// ------------------------------------------------------------------ run control, polling, events
async function toggleRun() {
  if (state.running) await api.Stop();
  else {
    await saveNow();
    const msg = await api.Start();
    if (msg) toast(msg, 'bad');
  }
  await pollOnce(true);
}
async function pollOnce(force) {
  if (document.hidden && !force) return;
  try { state = await api.State(); } catch { return; }
  for (const st of state.jobs) {
    const a = (series[st.id] ||= []);
    a.push(st.state === 'running' ? st.cpsRecent : 0);
    if (a.length > 160) a.shift();
  }
  updateLive();
}

function onPick(p) {
  const j = job();
  if (!j) return;
  if (p.own) { toast('กด ' + S.hotkeyPick.toUpperCase() + ' ตอนเมาส์อยู่บนโปรแกรมเป้าหมาย', 'bad'); return; }
  let x = p.x, y = p.y;
  if (effSpace(j) === 'window') {
    if (p.clientW == null || !(j.unguarded || matches(j.target, p.program, p.title))) { toast('หน้าต่างที่เมาส์อยู่ไม่ใช่โปรแกรมเป้าหมายของงานนี้', 'bad'); return; }
    x = p.x - p.clientL; y = p.y - p.clientT;
    if (x < 0 || y < 0 || x >= p.clientW || y >= p.clientH) { toast('เมาส์อยู่นอกพื้นที่หน้าต่าง', 'bad'); return; }
  }
  addStep({ kind: 'click', x, y, button: 'left' });
  toast(`เก็บจุด (${x}, ${y})`, 'ok');
}

async function init() {
  S = await api.GetSettings();
  [appVersion, monitors, windows, logs] = await Promise.all([api.AppVersion(), api.Monitors(), api.ListWindows(), api.Logs()]);
  logs = logs || [];
  selId = S.jobs[0]?.id;
  applyTheme();
  errors = (await api.SaveSettings(S)) || [];
  renderAll();
  rt.EventsOn('log', (l) => { logs.push(l); if (logs.length > 300) logs.shift(); if (page === 'activity') fillLogs(); });
  rt.EventsOn('pick', onPick);
  setInterval(pollOnce, 1000);
  document.addEventListener('visibilitychange', () => { if (document.hidden) stopStream(); else { pollOnce(); if (page === 'steps') fillPreview(); } });
  setInterval(() => { if (!document.hidden && page === 'target') refreshWindows(); }, 4000);
  pollOnce();
}
init();
