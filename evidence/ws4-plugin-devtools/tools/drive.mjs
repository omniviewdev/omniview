// Calls the host's bound methods through the page's own Wails endpoint, as WS1's driver did.
import { chromium } from 'playwright';
const BASE = process.env.BASE ?? 'http://127.0.0.1:34399';
const IDS = { link: 1357029266, unlink: 3828800061, list: 550607756,
  devList: 3503003959, devStart: 2051707653, devStop: 2422410583, devRestart: 2726512614, devRebuild: 1901699294, devReload: 3443592454 };
const [, , action, ...rest] = process.argv;
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
await page.goto(BASE + '/');
await page.waitForTimeout(2500);
const call = (methodID, args) => page.evaluate(async ([id, a]) => {
  const r = await fetch('/wails/runtime', { method: 'POST', headers: { 'Content-Type': 'application/json', 'x-wails-client-id': 'ws4-drive' }, body: JSON.stringify({ object: 0, method: 0, args: { 'call-id': Math.random().toString(36).slice(2, 12), methodID: id, args: a } }) });
  return { ok: r.ok, body: (await r.text()).slice(0, 4000) };
}, [methodID, args]);
if (action === 'link') for (const p of rest) console.log(p, JSON.stringify(await call(IDS.link, [p])));
if (action === 'unlink') for (const p of rest) console.log(p, JSON.stringify(await call(IDS.unlink, [p])));
if (action === 'devList') console.log(JSON.stringify(await call(IDS.devList, [])));
await browser.close();
