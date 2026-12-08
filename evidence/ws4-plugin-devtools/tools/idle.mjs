import { chromium } from 'playwright';
const BASE = process.env.BASE ?? 'http://127.0.0.1:34399';
const browser = await chromium.launch();
for (const route of ['/#/', '/#/host/dev-plugins']) {
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await ctx.newPage();
  const calls = [];
  page.on('request', (r) => { if (r.url().includes('/wails/runtime') && r.method() === 'POST') { let id = '?'; try { id = JSON.parse(r.postData() ?? '{}').args?.methodID ?? JSON.parse(r.postData() ?? '{}').method; } catch {} calls.push([Math.round(performance.now()), id]); } });
  await page.goto(BASE + route);
  await page.waitForSelector(route.includes('dev-plugins') ? '[data-dp-card]' : '[role="tablist"]');
  await page.waitForTimeout(3000);
  const start = calls.length;
  await page.waitForTimeout(10000);
  console.log(route, 'host calls in 10 s idle:', calls.length - start, JSON.stringify(calls.slice(start)));
  await ctx.close();
}
await browser.close();
