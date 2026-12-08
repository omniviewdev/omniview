// Measures the table header columns of one kind switch in the running app, as the body of an async function for the MCP `js_eval` tool (timeout 60000). Replace __KIND__ (sidebar item text).
// Every animation frame from the click until the page has settled (rows, no placeholders, state ready, 9 quiet polls) records the x and the width of every `thead th`; the report compares each frame with the final one.
// Cold: run it right after a window reload, before the kind was visited. Revisit: run it again after another kind was shown.
const KIND = __KIND__;
const q = (s) => document.querySelector(s);
const r1 = (n) => Math.round(n * 10) / 10;
const snap = () => {
  const v = q('[data-ov-view]');
  const ths = [...document.querySelectorAll('thead th')].map((th) => th.getBoundingClientRect());
  return {
    t: performance.now(), title: q('[data-ov-part="header"] [role=heading], [data-ov-part="header"] h1')?.textContent?.trim() ?? null, state: v?.getAttribute('data-ov-state') ?? null,
    labels: [...document.querySelectorAll('thead th')].map((th) => th.getAttribute('data-ov-kind') === 'select' ? 'select' : th.textContent.trim()),
    x: ths.map((b) => r1(b.x)), w: ths.map((b) => r1(b.width)),
    rows: document.querySelectorAll('tbody tr[data-ov-index]').length, placeholders: document.querySelectorAll('tbody tr[data-ov-placeholder]').length,
  };
};
const frames = []; let go = true;
const tick = () => { if (!go) return; frames.push(snap()); requestAnimationFrame(tick); };
const item = [...document.querySelectorAll('[role=treeitem]')].find((e) => e.textContent.trim().startsWith(KIND));
const t0 = performance.now(); item.click(); requestAnimationFrame(tick);
let stable = 0; const deadline = t0 + 40000;
while (performance.now() < deadline) {
  await new Promise((r) => setTimeout(r, 50));
  const f = frames[frames.length - 1];
  if (f && f.rows > 0 && f.placeholders === 0 && f.title?.startsWith(KIND) && f.state === 'ready') { if (++stable > 8) break; } else stable = 0;
}
go = false;
const mine = frames.filter((f) => f.title?.startsWith(KIND) && f.x.length);
const fin = mine[mine.length - 1];
// A column is compared with the final one of the same label; a column the final header has and this frame lacks (the selection column arriving late) counts as the width it adds.
const dev = (f) => Math.max(0, ...fin.labels.map((label, j) => { const i = f.labels.indexOf(label); return i < 0 ? fin.w[j] : Math.max(Math.abs(f.x[i] - fin.x[j]), Math.abs(f.w[i] - fin.w[j])); }));
const first = mine[0];
const moved = mine.filter((f) => dev(f) > 0.6);
const firstRows = mine.find((f) => f.rows > 0);
const devs = mine.map(dev);
const runs = []; for (const f of mine) { const k = f.x.join(',') + '|' + f.w.join(','); if (runs[runs.length - 1]?.k !== k) runs.push({ k, at: Math.round(f.t - t0), n: f.x.length, rows: f.rows }); }
return {
  kind: KIND, frames: mine.length, columnsFirstFrame: first?.x.length ?? null, columnsFinal: fin?.x.length ?? null,
  framesMoved: moved.length, maxShiftPx: Math.max(0, ...devs),
  shiftAtFirstRowsPx: firstRows ? dev(firstRows) : null,
  tFirstColumnsMs: first ? Math.round(first.t - t0) : null, tFirstRowsMs: firstRows ? Math.round(firstRows.t - t0) : null,
  firstX: first?.x, finalX: fin?.x, finalW: fin?.w, firstW: first?.w, distinctLayouts: runs.length, runs: runs.slice(0, 6).map((r) => ({ at: r.at, cols: r.n, rows: r.rows, x: r.k.split('|')[0], w: r.k.split('|')[1] })),
};
