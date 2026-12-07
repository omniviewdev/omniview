// Measures one kind switch from a sidebar click to the rows on screen. Param: KIND, DELAY (ms added to every runtime call), SCENARIO.
const KIND = __KIND__, DELAY = __DELAY__;
if (!window.__vlFetch) {
  window.__vlFetch = window.fetch;
  window.__vlDelay = 0;
  window.fetch = function (input, init) {
    const url = typeof input === 'string' ? input : input.url;
    const p = window.__vlFetch.call(this, input, init);
    const body = typeof init?.body === 'string' ? init.body : '';
    // Only the data calls are slowed: the open, the first read and the sync of a source view. The catalog, the connection check and the shell keep their own speed.
    if (window.__vlDelay > 0 && url.includes('/wails/runtime') && /resource\.ServiceWrapper\.(OpenSourceView|Enumerate|SyncSourceView)/.test(body)) {
      return p.then((r) => new Promise((res) => setTimeout(() => res(r), window.__vlDelay)));
    }
    return p;
  };
}
window.__vlDelay = DELAY;
const rect = (el) => { if (!el) return null; const r = el.getBoundingClientRect(); return [Math.round(r.x*10)/10, Math.round(r.y*10)/10, Math.round(r.width*10)/10, Math.round(r.height*10)/10]; };
const q = (s) => document.querySelector(s);
const snap = () => {
  const view = q('[data-ov-view]');
  const head = q('[data-ov-part="header"]');
  return {
    t: performance.now(),
    title: q('[data-ov-part="header"] h1, [data-ov-part="header"] [role=heading]')?.textContent?.trim() ?? null,
    state: view?.getAttribute('data-ov-state') ?? null,
    header: rect(q('[data-ov-block="top"]')),
    toolbar: rect(q('[data-ov-block="toolbar"]')),
    search: rect(q('input[type=search]')),
    thead: rect(q('thead')),
    footer: rect(q('[data-ov-part="footer"]')),
    body: rect(q('[data-ov-part="body"]')),
    rows: document.querySelectorAll('tbody tr[data-ov-index]').length,
    placeholders: document.querySelectorAll('tbody tr[data-ov-placeholder]').length,
    skeleton: document.querySelectorAll('[data-ov-skeleton-row]').length,
    footerText: q('[data-ov-part="footer"]')?.textContent?.trim().slice(0, 60) ?? null,
  };
};
const frames = [];
let mutations = 0, long = [];
const mo = new MutationObserver((l) => { mutations += l.length; });
mo.observe(document.body, { subtree: true, childList: true, attributes: true, characterData: true });
let po; try { po = new PerformanceObserver((l) => { for (const e of l.getEntries()) long.push(Math.round(e.duration)); }); po.observe({ entryTypes: ['longtask'] }); } catch { po = null; }
let go = true, last = performance.now(), gaps = [];
const tick = () => { if (!go) return; const now = performance.now(); gaps.push(now - last); last = now; frames.push(snap()); requestAnimationFrame(tick); };
const item = [...document.querySelectorAll('[role=treeitem]')].find((e) => e.textContent.trim().startsWith(KIND));
const before = snap();
const t0 = performance.now();
item.click();
requestAnimationFrame(tick);
const deadline = t0 + 25000;
let stable = 0;
while (performance.now() < deadline) {
  await new Promise((r) => setTimeout(r, 50));
  const f = frames[frames.length - 1];
  if (f && f.rows > 0 && f.title && f.title.startsWith(KIND) && f.state === 'ready') { stable++; if (stable > 8) break; } else stable = 0;
}
go = false; mo.disconnect(); po?.disconnect();
const fin = frames[frames.length - 1];
const mine = frames.filter((f) => f.title && f.title.startsWith(KIND));
const first = (pred) => { const f = mine.find(pred); return f ? Math.round(f.t - t0) : null; };
const same = (a, b) => a && b && a.every((v, i) => Math.abs(v - b[i]) < 0.6);
const finalRect = { header: fin.header, toolbar: fin.toolbar, thead: fin.thead, footer: fin.footer, body: fin.body };
// layout shift: after the title is the new one, every frame in which a chrome part exists but is not at its final rect; and the worst offset.
const shifts = {};
for (const part of Object.keys(finalRect)) {
  let n = 0, worst = 0, appeared = null, existed = 0;
  for (const f of mine) {
    if (f[part]) { existed++; if (appeared === null) appeared = Math.round(f.t - t0); }
    if (f[part] && finalRect[part] && !same(f[part], finalRect[part])) { n++; worst = Math.max(worst, ...f[part].map((v, i) => Math.abs(v - finalRect[part][i]))); }
  }
  shifts[part] = { appearedMs: appeared, framesWithPart: existed, framesMoved: n, worstPx: Math.round(worst * 10) / 10 };
}
// states seen
const seq = []; for (const f of mine) { const k = `${f.state}|rows=${f.rows}|ph=${f.placeholders}|sk=${f.skeleton}`; if (seq[seq.length - 1]?.k !== k) seq.push({ k, at: Math.round(f.t - t0) }); }
return {
  kind: KIND, delay: DELAY,
  tTitleMs: first(() => true), tToolbarMs: first((f) => f.toolbar && f.search), tTheadMs: first((f) => f.thead),
  tFirstPlaceholderMs: first((f) => f.placeholders > 0 || f.skeleton > 0), tFirstRowsMs: first((f) => f.rows > 0), tReadyMs: first((f) => f.state === 'ready' && f.rows > 0),
  rowsFinal: fin.rows, footerFinal: fin.footerText, shifts, seq, mutations,
  longTasksMs: long, framesN: frames.length, maxFrameGapMs: Math.round(Math.max(...gaps)), over50: gaps.filter((g) => g > 50).length,
  before: { title: before.title, rows: before.rows },
};
