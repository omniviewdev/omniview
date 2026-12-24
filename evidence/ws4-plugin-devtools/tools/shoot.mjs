// Real-host screenshots of the Dev plugins page and the Problems panel (server host, linked plugins).
//   node shoot.mjs chromium|webkit [stage...]   stages: ready building failed failed-output panel heal
import { chromium, webkit } from 'playwright';
import { writeFileSync, rmSync } from 'node:fs';
const BASE = process.env.BASE ?? 'http://127.0.0.1:34399';
const OUT = process.env.OUT ?? '/tmp/ws4/shots';
const [, , engineName = 'chromium', ...stages] = process.argv;
const engine = engineName === 'webkit' ? webkit : chromium;
const SUFFIX = engineName === 'webkit' ? '-webkit' : '';
const BROKEN = '/tmp/ws4/broken/pkg/zz_broken.go';
const browser = await engine.launch();
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2 });
const page = await ctx.newPage();
const errors = [];
page.on('pageerror', (e) => errors.push('pageerror: ' + String(e).slice(0, 300)));
page.on('response', (r) => { if (r.status() >= 400) errors.push(r.status() + ' ' + r.url()); });
await page.goto(BASE + '/#/host/dev-plugins');
await page.waitForSelector('[data-dp-card="vault-ready"]');
await page.waitForTimeout(1500);
const card = (id) => page.locator(`[data-dp-card="${id}"]`);
const phase = async (id) => (await card(id).getAttribute('data-dp-phase')) ?? 'gone';
const shot = async (name) => { await page.screenshot({ path: `${OUT}/${name}${SUFFIX}.png` }); console.log('shot', `${name}${SUFFIX}.png`); };
const until = async (id, wanted, timeout = 90000) => { await page.waitForFunction(([id, wanted]) => document.querySelector(`[data-dp-card="${id}"]`)?.getAttribute('data-dp-phase') === wanted, [id, wanted], { timeout, polling: 50 }); };
const panelOpen = async () => page.getByRole('button', { name: 'Hide panel' }).isVisible();
const panel = async (want) => { if ((await panelOpen()) !== want) { await page.keyboard.press('Meta+j'); await page.waitForTimeout(500); } };
const output = async (id) => { await card(id).getByText('Output', { exact: true }).click(); await page.waitForTimeout(1200); };

await panel(false);
for (const stage of stages) {
  if (stage === 'ready') await shot('01-dev-plugins-ready');
  if (stage === 'building') {
    // The rebuild a person asks for. The phase is the host's: the shot waits until the page says Building.
    await output('vault-ready');
    await card('vault-ready').locator('[data-dp-action="rebuild"]').click();
    await until('vault-ready', 'building', 30000);
    await shot('03-dev-plugins-building');
    console.log('phase at the shot', await phase('vault-ready'));
    await until('vault-ready', 'ready');
    await page.waitForTimeout(1500);
    await shot('02-dev-plugins-output-open');
    await output('vault-ready');
  }
  if (stage === 'failed') {
    writeFileSync(BROKEN, 'package main\n\nimport "os"\n\nvar broken int = "not an int"\n\nfunc init() { undefinedCall() }\n');
    await until('vault-broken', 'failed');
    await page.waitForTimeout(1500);
    await shot('04-dev-plugins-failed-problems');
  }
  if (stage === 'failed-output') {
    await output('vault-broken');
    await shot('05-dev-plugins-failed-output');
    await output('vault-broken');
  }
  if (stage === 'panel') {
    await panel(true);
    await page.getByRole('tab', { name: /^Problems/ }).click();
    await page.waitForTimeout(1000);
    await shot('06-problems-panel');
    await panel(false);
  }
  if (stage === 'heal') {
    // The watcher rebuilds when a file is written, not when one is removed: the person asks for the build, as the card offers it first.
    rmSync(BROKEN, { force: true });
    await card('vault-broken').locator('[data-dp-action="rebuild"]').click();
    await until('vault-broken', 'ready');
    await page.waitForTimeout(1000);
    await shot('07-dev-plugins-healed');
  }
}
console.log('errors', JSON.stringify(errors.slice(0, 8)));
await browser.close();
