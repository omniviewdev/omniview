import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { webkit } from 'playwright';
import { scrollTable } from './scroll.mjs';

const [speed = 'fast', address, label = 'Jobs'] = process.argv.slice(2);
let browser, server, outDir;
try {
  let url;
  if (address) {
    url = new URL(address);
    if (
      url.protocol !== 'http:' ||
      !['127.0.0.1', '[::1]', 'localhost'].includes(url.hostname) ||
      url.username ||
      url.password
    ) {
      throw new Error('Use an owned loopback fixture without credentials');
    }
  } else {
    const { build, preview } = await import('vite');
    outDir = await mkdtemp(join(tmpdir(), 'kit-scroll-'));
    const config = {
      configFile: false,
      root: fileURLToPath(new URL('fixture/', import.meta.url)),
      logLevel: 'error',
      build: { outDir },
      preview: { host: '127.0.0.1', port: 0, open: false },
      resolve: { dedupe: ['react', 'react-dom'] },
    };
    await build(config);
    server = await preview(config);
    url = new URL(`http://127.0.0.1:${server.httpServer.address().port}/`);
  }
  browser = await webkit.launch();
  const page = await browser.newPage({
    viewport: { width: 1440, height: 900 },
    serviceWorkers: 'block',
  });
  await page.route('**/*', (route) =>
    new URL(route.request().url()).origin === url.origin ? route.continue() : route.abort(),
  );
  await page.goto(url.href);
  const region = page.getByRole('region', { name: label, exact: true });
  await region
    .locator('tbody tr[data-ov-index]')
    .first()
    .waitFor({ state: 'attached', timeout: 10000 });
  await page.evaluate(() => document.fonts.ready.then(() => undefined));
  const result = await region.evaluate(scrollTable, speed, { timeout: 20000 });
  console.log(
    JSON.stringify({ engine: 'Playwright WebKit', version: browser.version(), ...result }),
  );
  if (result.late) process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.close();
  if (outDir) await rm(outDir, { recursive: true, force: true });
}
