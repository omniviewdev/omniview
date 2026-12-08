// Measures one kind switch in the running app, as the body of an async function for the MCP `js_eval` tool. Replace __KIND__ (sidebar item text), __DELAY__ (ms added to the source-view data calls; 0 installs nothing)
// and __FORGET__ (unused; kept so the same sed works on older runs).
// Reports, in ms from the click: first paint of the new page's title (a frame whose title is the kind's), chrome (toolbar, table header), first placeholder, first rows, the data events the app received, and the layout:
// the box of every chrome part and the x of every table header in every frame against the final ones (WebKit has no layout-shift entries).
const KIND = __KIND__, DELAY = __DELAY__, FORGET = __FORGET__;
// The page on screen: inactive pages stay mounted hidden, so every query runs inside the visible page slot.
const slot = () => [...document.querySelectorAll('[data-page-slot]')].find((el) => el.getClientRects().length > 0) ?? document;
const q = (s) => slot().querySelector(s);
const qa = (s) => slot().querySelectorAll(s);
// The fetch wrapper is installed for a run with a delay and removed otherwise; a run with another delay replaces the previous wrapper.
if (window.__vlFetch) { window.fetch = window.__vlFetch; window.__vlFetch = undefined; }
if (DELAY > 0) {
  window.__vlFetch = window.fetch;
  window.fetch = function (input, init) {
    const body = typeof init?.body === 'string' ? init.body : '';
    const p = window.__vlFetch.call(this, input, init);
    return /resource\.ServiceWrapper\.(OpenSourceView|Enumerate|SyncSourceView)/.test(body) ? p.then((r) => new Promise((res) => setTimeout(() => res(r), DELAY))) : p;
  };
}
const rect = (el) => { if (!el) return null; const r = el.getBoundingClientRect(); return [Math.round(r.x * 10) / 10, Math.round(r.y * 10) / 10, Math.round(r.width * 10) / 10, Math.round(r.height * 10) / 10]; };
const snap = () => {
  const v = q('[data-ov-view]');
  return {
    t: performance.now(), title: q('[data-ov-part="header"] [role=heading], [data-ov-part="header"] h1')?.textContent?.trim() ?? null, state: v?.getAttribute('data-ov-state') ?? null,
    header: rect(q('[data-ov-block="top"]')), toolbar: rect(q('[data-ov-block="toolbar"]')), thead: rect(q('thead')), footer: rect(q('[data-ov-part="footer"]')), body: rect(q('[data-ov-part="body"]')),
    th: [...qa('thead th')].map((th) => Math.round(th.getBoundingClientRect().x * 10) / 10),
    refreshing: /Refreshing/.test(q('[data-ov-part="footer"]')?.textContent ?? ''), rows: qa('tbody tr[data-ov-index]').length, placeholders: [...qa('tbody tr[data-ov-placeholder]')].filter((tr) => getComputedStyle(tr.closest('tbody')).visibility !== 'hidden').length,
  };
};
const events = []; let hook = null;
const wails = window._wails;
if (wails?.dispatchWailsEvent) { hook = wails.dispatchWailsEvent; wails.dispatchWailsEvent = function (e) { events.push({ t: performance.now(), name: e?.name ?? null }); return hook.apply(this, arguments); }; }
const frames = []; let go = true;
const tick = () => { if (!go) return; frames.push(snap()); requestAnimationFrame(tick); };
const item = [...document.querySelectorAll('[role=treeitem]')].find((e) => e.textContent.trim().startsWith(KIND));
const t0 = performance.now(); item.click(); requestAnimationFrame(tick);
let stable = 0; const deadline = t0 + 25000;
while (performance.now() < deadline) {
  await new Promise((r) => setTimeout(r, 50));
  const f = frames[frames.length - 1];
  if (f && f.rows > 0 && f.placeholders === 0 && f.title?.startsWith(KIND) && f.state === 'ready') { if (++stable > 8) break; } else stable = 0;
}
go = false; if (hook) wails.dispatchWailsEvent = hook;
const fin = frames[frames.length - 1]; const mine = frames.filter((f) => f.title?.startsWith(KIND));
const first = (pred) => { const f = mine.find(pred); return f ? Math.round(f.t - t0) : null; };
const same = (a, b) => a && b && a.length === b.length && a.every((v, i) => Math.abs(v - b[i]) < 0.6);
const parts = {}; for (const part of ['header', 'toolbar', 'thead', 'footer', 'body']) { parts[part] = mine.filter((f) => f[part] && !same(f[part], fin[part])).length; }
const thMoved = mine.filter((f) => f.th.length && !same(f.th, fin.th)).length;
const shift = (pred) => { const f = mine.find(pred); return f && f.th.length ? Math.max(0, ...f.th.map((x, i) => Math.abs(x - (fin.th[i] ?? x)))) : null; };
return {
  kind: KIND, delay: DELAY, forget: FORGET,
  tFirstPaintMs: first(() => true), tChromeMs: first((f) => f.toolbar && f.thead), tPlaceholderMs: first((f) => f.placeholders > 0), tRowsMs: first((f) => f.rows > 0), tRetainedRowsMs: first((f) => f.rows > 0 && f.refreshing), tReadyMs: first((f) => f.rows > 0 && f.placeholders === 0 && !f.refreshing),
  dataEventsMs: events.filter((e) => e.t >= t0).map((e) => Math.round(e.t - t0)).slice(0, 12),
  framesMovedByPart: parts, framesWithHeaderColumnMoved: thMoved, worstHeaderXShiftAtFirstRowsPx: shift((f) => f.rows > 0), headerXFirstPlaceholder: mine.find((f) => f.placeholders > 0)?.th, headerXFinal: fin.th, worstHeaderXShiftAtPlaceholderPx: shift((f) => f.placeholders > 0), rowsFinal: fin.rows,
  firstFrameBoxes: { toolbar: mine[0]?.toolbar, thead: mine[0]?.thead, body: mine[0]?.body }, finalBoxes: { toolbar: fin.toolbar, thead: fin.thead, body: fin.body },
  seq: mine.reduce((a, f) => { const k = `${f.state}|rows=${f.rows}|ph=${f.placeholders}${f.refreshing ? '|refreshing' : ''}`; if (a[a.length - 1]?.k !== k) a.push({ k, at: Math.round(f.t - t0) }); return a; }, []),
};
