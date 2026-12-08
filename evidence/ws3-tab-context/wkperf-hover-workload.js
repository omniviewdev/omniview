// Native WKWebView workload, run through the host's inspector: wkperf record --endpoint <ws> --script <this file> --out run.json
window.__WS3_CARD = '[role="tooltip"]:popover-open';
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const until = async (fn, ms = 20000) => { const end = performance.now() + ms; for (;;) { const v = fn(); if (v) return v; if (performance.now() > end) throw new Error('timeout ' + fn.toString().slice(0, 80)); await sleep(50); } };
const log = (name, detail) => window.__omniviewWKPerf.mark(name, detail);
const byRole = (root, role, name, exact = false) => [...root.querySelectorAll(`[role="${role}"]`)].find((e) => { const n = (e.getAttribute('aria-label') ?? e.textContent ?? '').trim(); return exact ? n === name : n.startsWith(name); });
const buttonIn = (root, text, exact = true) => [...root.querySelectorAll('button')].find((e) => { const n = (e.getAttribute('aria-label') ?? e.textContent ?? '').trim(); return exact ? n === text : n.startsWith(text); });
const CARD = window.__WS3_CARD;
const stats = (xs) => { const s = [...xs].sort((a, b) => a - b); return { median: s[Math.floor(s.length / 2)], p95: s[Math.min(s.length - 1, Math.floor(s.length * 0.95))], max: s[s.length - 1], count: s.length }; };
const frame = () => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
const raf = () => new Promise((r) => requestAnimationFrame(r));
let n = 0;
try {
  const cardOpen = () => document.querySelector(CARD) !== null;
  const tab = await until(() => document.querySelector('[role="tablist"][aria-label="Open tabs"] [role="tab"]'));
  n = 1;
  const o = { bubbles: true, cancelable: true, pointerType: 'mouse', isPrimary: true };
  const openTimes = [], handlerTimes = [], closeTimes = [], frameCosts = [];
  const ROUNDS = 4;
  log('ws3.hover.begin', { rounds: ROUNDS });
  for (let i = 0; i < ROUNDS; i++) {
    const t0 = performance.now();
    tab.dispatchEvent(new PointerEvent('pointerover', o));
    handlerTimes.push(performance.now() - t0);
    let at = -1;
    while (performance.now() - t0 < 3000) { if (cardOpen()) { at = performance.now() - t0; break; } await raf(); }
    if (at >= 0) { openTimes.push(at); const f0 = performance.now(); await frame(); frameCosts.push(performance.now() - f0); }
    const t1 = performance.now();
    tab.dispatchEvent(new PointerEvent('pointerout', { ...o, relatedTarget: document.body }));
    while (performance.now() - t1 < 3000 && cardOpen()) { await raf(); }
    closeTimes.push(performance.now() - t1);
    await sleep(80);
  }
  log('ws3.hover.end', { rounds: ROUNDS });
  const op = openTimes.length ? stats(openTimes) : { median: -1, p95: -1, max: -1, count: 0 };
  const hd = stats(handlerTimes), cl = stats(closeTimes), fc = frameCosts.length ? stats(frameCosts) : { median: -1, p95: -1 };
  log('ws3.hover', { openMedian: op.median, openP95: op.p95, opened: op.count, handlerMedian: hd.median, handlerP95: hd.p95, closeMedian: cl.median, closeP95: cl.p95, frameMedian: fc.median });
} catch (e) { log('ws3.error', { n }); }
await window.__omniviewWKPerf.flush();
