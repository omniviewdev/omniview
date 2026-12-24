// Render cost and isolation of the Dev plugins page in the real host (server build), Chromium CDP metrics.
import { chromium } from 'playwright';
const BASE = process.env.BASE ?? 'http://127.0.0.1:34399';
const KEYS = ['TaskDuration', 'ScriptDuration', 'LayoutDuration', 'RecalcStyleDuration', 'LayoutCount', 'RecalcStyleCount', 'Nodes', 'JSHeapUsedSize'];
const median = (xs) => [...xs].sort((a, b) => a - b)[Math.floor(xs.length / 2)];
const browser = await chromium.launch();

async function load(route, { open = false } = {}) {
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await ctx.newPage();
  const cdp = await ctx.newCDPSession(page);
  await cdp.send('Performance.enable');
  await page.goto(BASE + route);
  await page.waitForSelector(route.includes('dev-plugins') ? '[data-dp-card]' : '[role="tablist"]', { timeout: 30000 });
  if (open) { for (const id of ['vault-ready', 'vault-broken']) await page.locator(`[data-dp-card="${id}"]`).getByText('Output', { exact: true }).click(); await page.waitForSelector('[data-dp-part="output"] [role="row"], [data-dp-part="output"] [role="grid"]', { timeout: 10000 }).catch(() => {}); }
  await page.waitForTimeout(2500);
  const { metrics } = await cdp.send('Performance.getMetrics');
  const m = Object.fromEntries(metrics.map((x) => [x.name, x.value]));
  await ctx.close();
  return m;
}
const out = {};
for (const [name, route, opts] of [['window, Home (no Dev plugins page)', '/#/', {}], ['Dev plugins page, 2 cards, Output closed', '/#/host/dev-plugins', {}], ['Dev plugins page, 2 cards, both Outputs open', '/#/host/dev-plugins', { open: true }]]) {
  const runs = [];
  for (let i = 0; i < 7; i += 1) runs.push(await load(route, opts));
  out[name] = Object.fromEntries(KEYS.map((k) => [k, Number(median(runs.map((r) => r[k])).toFixed(4))]));
}
console.log(JSON.stringify(out, null, 1));

// Idle: calls and events the page makes with nothing happening, and isolation: what a rebuild of one plugin changes in the other's card.
{
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await ctx.newPage();
  let calls = 0; const methods = {};
  page.on('request', (r) => { if (r.url().includes('/wails/runtime') && r.method() === 'POST') { calls += 1; } });
  await page.goto(BASE + '/#/host/dev-plugins');
  await page.waitForSelector('[data-dp-card]');
  await page.waitForTimeout(3000);
  const before = calls;
  await page.waitForTimeout(10000);
  console.log('idle 10 s with the page open: host calls', calls - before);
  await page.evaluate(() => {
    window.__mut = { a: 0, b: 0 };
    const watch = (id, key) => new MutationObserver((l) => { window.__mut[key] += l.length; }).observe(document.querySelector(`[data-dp-card="${id}"]`), { subtree: true, childList: true, attributes: true, characterData: true });
    watch('vault-ready', 'a'); watch('vault-broken', 'b');
  });
  await page.locator('[data-dp-card="vault-ready"] [data-dp-action="rebuild"]').click();
  await page.waitForFunction(() => document.querySelector('[data-dp-card="vault-ready"]')?.getAttribute('data-dp-phase') === 'building', null, { timeout: 30000, polling: 20 });
  await page.waitForFunction(() => document.querySelector('[data-dp-card="vault-ready"]')?.getAttribute('data-dp-phase') === 'ready', null, { timeout: 60000, polling: 50 });
  await page.waitForTimeout(1500);
  console.log('DOM mutations during a rebuild of Vault (ready):', JSON.stringify(await page.evaluate(() => window.__mut)), '(a = the card that rebuilt, b = the other card)');
  await ctx.close();
}
await browser.close();
