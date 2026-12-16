// Dev-only stand-in for the Go backend, so the UI can be opened in any browser (python -m http.server in /frontend).
// It is never loaded inside the real app (window.go exists there).
const listeners = {};
window.runtime = {
  EventsOn: (n, cb) => ((listeners[n] ||= []).push(cb)),
  Quit: () => {},
};
const emit = (n, p) => (listeners[n] || []).forEach((cb) => cb(p));

const mkJob = (id, name, color, program) => ({
  id, name, enabled: true, color, space: 'window', unguarded: false, humanness: 1, speed: 1,
  hotkey: '', trigger: 'global',
  target: { program }, plan: { steps: [{ kind: 'click', x: 220, y: 140, button: 'left' }, { kind: 'key', key: 'e' }],
    intervalMs: id === 'job1' ? 300000 : 100, burstCount: 1, burstGapMs: 0, jitterPct: 10, pausesEnabled: false,
    shortEvery: [2, 4], shortMs: [150, 500], longEvery: [25, 40], longS: [2, 5] },
});
// hotkey/trigger validation mirroring internal/model (Thai messages like the Go side)
const HK_KEY = /^(?:[a-z0-9]|f(?:[1-9]|1[0-2])|space|enter|esc|tab|left|up|right|down)$/;
function parseHotkey(s) {
  s = String(s ?? '').trim().toLowerCase();
  if (!s) return null;
  let ctrl = false, alt = false, shift = false, base = '';
  for (const raw of s.split('+')) {
    const tok = raw.trim();
    if (!tok) return null;
    if (tok === 'ctrl') { if (ctrl) return null; ctrl = true; }
    else if (tok === 'alt') { if (alt) return null; alt = true; }
    else if (tok === 'shift') { if (shift) return null; shift = true; }
    else if (HK_KEY.test(tok) && !base) base = tok;
    else return null;
  }
  return base ? { ctrl, alt, shift, base } : null;
}
const comboString = (c) => [c.ctrl && 'ctrl', c.alt && 'alt', c.shift && 'shift', c.base].filter(Boolean).join('+');
const normHotkey = (s) => { const c = parseHotkey(s); return c ? comboString(c) : ''; };
const validHotkey = (s) => { const c = parseHotkey(s); return !!c && (c.ctrl || c.alt || c.shift || /^f(?:[1-9]|1[0-2])$/.test(c.base)); };
let settings = {
  jobs: [mkJob('job1', 'Roblox ฟาร์ม', '#22c55e', 'RobloxPlayerBeta.exe'), mkJob('job2', 'Notepad ทดสอบ', '#38bdf8', 'notepad.exe')],
  hotkeyToggle: 'f8', hotkeyExit: 'f9', hotkeyPick: 'f7', overlayHud: true, theme: 'dark',
};
// stand-in program icons (the real app extracts them from each .exe)
const fakeIcon = (letter, c1, c2) => {
  const c = document.createElement('canvas'); c.width = c.height = 64; const g = c.getContext('2d');
  const gr = g.createLinearGradient(0, 0, 64, 64); gr.addColorStop(0, c1); gr.addColorStop(1, c2);
  g.fillStyle = gr; g.beginPath(); g.roundRect(4, 4, 56, 56, 14); g.fill();
  g.fillStyle = '#fff'; g.font = 'bold 34px Inter, Segoe UI'; g.textAlign = 'center'; g.textBaseline = 'middle'; g.fillText(letter, 32, 34);
  return c.toDataURL('image/png');
};
const wins = [
  { hwnd: 1, title: 'Roblox', program: 'RobloxPlayerBeta.exe', pid: 34284, minimized: false, monitor: 0, icon: fakeIcon('R', '#e11d48', '#fb7185') },
  { hwnd: 2, title: 'Untitled - Notepad', program: 'notepad.exe', pid: 1200, minimized: false, monitor: 1, icon: fakeIcon('N', '#0ea5e9', '#38bdf8') },
  { hwnd: 3, title: 'notes.txt - Notepad', program: 'notepad.exe', pid: 1344, minimized: false, monitor: 0, icon: fakeIcon('N', '#0ea5e9', '#38bdf8') },
  { hwnd: 4, title: 'ดวงซ้ำ-ดวงแตก #หมอนกฮูก - YouTube - Google Chrome', program: 'chrome.exe', pid: 38240, minimized: false, monitor: 1, icon: fakeIcon('G', '#f59e0b', '#fbbf24') },
  { hwnd: 6, title: 'Aetox Harness', program: 'aetox.exe', pid: 36784, minimized: false, monitor: 1, icon: fakeIcon('A', '#27524B', '#4D7B73') },
  { hwnd: 5, title: '<img src=x onerror=alert(1)> evil title', program: 'evil.exe', pid: 6666, minimized: true, monitor: -1, icon: '' },
];
let running = false, t0 = 0;
const logs = [{ time: '10:00:00', msg: 'เริ่มโปรแกรม' }];

window.go = { main: { App: {
  GetSettings: async () => structuredClone(settings),
  SaveSettings: async (s) => {
    settings = structuredClone(s);
    const errs = [];
    const labelOf = (j) => String(j.name || '').trim() || j.id;
    for (const j of s.jobs) if (j.enabled && !j.unguarded && !j.target.program && !j.target.title) errs.push(`${j.name}: เลือกโปรแกรมเป้าหมายก่อน`);
    for (const j of s.jobs) {
      if (!j.enabled) continue;
      const add = (msg) => errs.push(`${labelOf(j)}: ${msg}`);
      const t = j.trigger || '';
      if (t && t !== 'global' && t !== 'hotkey' && t !== 'once') add(`โหมดการทำงานไม่รู้จัก (${t}) — ใช้ global / hotkey / once`);
      if (j.hotkey && !validHotkey(j.hotkey)) add('ปุ่มลัดไม่ถูกต้อง — ใช้เช่น ctrl+1, shift+f2 (ปุ่มเดี่ยวต้องเป็น F1–F12)');
      if ((t === 'hotkey' || t === 'once') && !j.hotkey) add('โหมดปุ่มลัดต้องตั้งปุ่มลัดของงานนี้ก่อน');
      if ((t === 'global' || t === '') && j.hotkey) add('โหมดเริ่มพร้อมปุ่มเริ่มทั้งหมดใช้ปุ่มลัดไม่ได้ — เปลี่ยนโหมดเป็น “กด = เปิด/ปิดงานนี้” หรือล้างปุ่มลัด');
    }
    const firstByKey = {};
    for (const j of s.jobs) {
      const hk = normHotkey(j.hotkey);
      if (!hk) continue;
      if (firstByKey[hk]) { errs.push(`ปุ่มลัด ${hk} ถูกใช้ซ้ำ (${firstByKey[hk]}, ${labelOf(j)})`); continue; }
      firstByKey[hk] = labelOf(j);
    }
    const keys = [s.hotkeyToggle, s.hotkeyExit, s.hotkeyPick];
    let bad = false;
    const uniq = new Set(), globals = [];
    for (const k of keys) {
      if (!k || !validHotkey(k)) { bad = true; continue; }
      const c = normHotkey(k);
      if (!c) { bad = true; continue; }
      globals.push(c); uniq.add(c);
    }
    if (bad) errs.push('ปุ่มลัดต้องเป็น F1–F12 หรือคีย์ผสมที่มี Ctrl/Alt/Shift (เช่น ctrl+1)');
    else if (uniq.size !== 3) errs.push('ปุ่มลัดทั้งสามต้องไม่ซ้ำกัน');
    const seenClash = {};
    for (const g of globals) for (const j of s.jobs) {
      const hk = normHotkey(j.hotkey);
      if (!hk || hk !== g) continue;
      const msg = `ปุ่มลัด ${g} ซ้ำกับ${labelOf(j)}`;
      if (!seenClash[msg]) { seenClash[msg] = true; errs.push(msg); }
    }
    return errs;
  },
  NewJob: async () => mkJob('job' + (settings.jobs.length + 1), `งานที่ ${settings.jobs.length + 1}`, '#f59e0b', ''),
  Monitors: async () => [{ index: 0, l: 0, t: 0, w: 2560, h: 1600, primary: true }, { index: 1, l: 2560, t: 0, w: 1920, h: 1080, primary: false }],
  ListWindows: async () => structuredClone(wins),
  WaitForWindow: async () => structuredClone(wins[1]),
  Start: async () => { running = true; t0 = Date.now(); logs.push({ time: '10:01:00', msg: 'เริ่มทำงาน' }); emit('log', logs.at(-1)); return ''; },
  Stop: async () => { running = false; },
  State: async () => {
    const s = running ? (Date.now() - t0) / 1000 : 0;
    return { running, jobs: settings.jobs.map((j, i) => {
      const p = j.plan, cyc = p.intervalMs + (p.burstCount - 1) * p.burstGapMs;
      const state = !running || !j.enabled ? 'stopped' : i === 1 ? 'waiting_window' : 'running';
      const slow = cyc >= 1500, ms = s * 1000, per = p.steps.filter((x) => x.kind === 'click').length * p.burstCount;
      const rounds = state === 'running' ? Math.floor(ms / cyc) + 1 : 0;
      return { id: j.id, state, rounds, clicks: rounds * per, skipped: 0, late: i, activeS: s,
        cpsRecent: state === 'running' ? (slow ? 0 : 9.6 - i) : 0, cpsAvg: 9.4, cpsTarget: 10,
        nextInMs: state === 'stopped' ? -1 : state === 'waiting_window' ? 150 : Math.round(cyc - (ms % cyc)),
        lastAction: 'คลิกซ้าย (412,288)', error: '', window: 'Roblox' };
    }) };
  },
  Logs: async () => structuredClone(logs),
  AppVersion: async () => '2.2.0',
  CheckUpdate: async () => {
    const q = new URLSearchParams(location.search).get('update');
    if (q === 'err') return { current: '2.2.0', latest: '', available: false, notes: '', size: 0, error: 'ติดต่อ GitHub ไม่ได้: mock network error' };
    if (q === 'new' || q === 'fail') return { current: '2.2.0', latest: '2.2.1', available: true, notes: 'ทำงานตอนอยู่โปรแกรมอื่น, ปุ่มอัปเดตในตัว', size: 13698560, error: '' };
    return { current: '2.2.0', latest: '2.2.0', available: false, notes: '', size: 0, error: '' };
  },
  InstallUpdate: async () => {
    await new Promise((r) => setTimeout(r, 600));
    return new URLSearchParams(location.search).get('update') === 'fail' ? 'mock: อัปเดตไม่สำเร็จ' : '';
  },
  Quit: async () => {},
  // dev aid: open the page with ?stream=<MJPEG url> (see BFB_DEBUG_STREAM in stream.go) to see a real live preview
  StreamInfo: async () => {
    const url = new URLSearchParams(location.search).get('stream') || '';
    return { url, l: 0, t: 40, w: 2560, h: 1476, title: 'Roblox', screen: false, error: url ? '' : 'mock: ไม่มีสตรีมในโหมดเบราว์เซอร์' };
  },
  DryRun: async () => ({ lines: ['     0.0ms activate 100 0 Roblox', '    30.0ms move     228 270', '    30.0ms down     228 270 left'],
    summary: ['Roblox ฟาร์ม: 96 คลิก (≈9.6/วิ เป้า 10.0) · รอบช้า 0'], error: '' }),
} } };
setTimeout(() => emit('log', { time: '10:00:05', msg: 'mock backend' }), 500);
