// One list over two connections of a real plugin process, in the real host, in WebKit: what the window asks of the host and what the host says of each connection, end to end.
//
//   OMNIVIEW_NEW_FRAME=1 task build:server
//   node scripts/ui-next-together/check.mjs      (needs Go for the fixture's process; ENGINE=chromium for the other engine)
//
// It is no unit of the seam check: the list is in the window's new frame, which no build of the runner's has. The host has a home of its own in a temporary directory, which goes with it.
//   refused  from the list of one connection, the key, a tick and the button: the press starts the second one, whose sign-in is refused; the rows of the first stand and the refusal is said beside their count
//   back     the button beside it starts it again, and the list has the rows of both, each with its connection
//   reload   the place is there after the window is loaded again
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { once } from 'node:events';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { launch } from '../../packages/kit/probes/probe-lib.mjs';
import {
  buildConnectionsProcess,
  writeConnectionsPlugin,
} from '../../ui-next/plugins/fixture/build.mjs';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const work = mkdtempSync(path.join(os.tmpdir(), 'together-seam-'));
/** One that is free: other hosts run beside this one. */
const freePort = async () => {
  const server = createServer();
  await once(server.listen(0, '127.0.0.1'), 'listening');
  const { port: free } = server.address();
  server.close();
  await once(server, 'close');
  return String(free);
};
const port = process.env.PORT ?? (await freePort());
const base = `http://127.0.0.1:${port}`;
const host = (...args) =>
  execFileSync('/bin/bash', [path.join(root, 'scripts/ui-next-pods/host.sh'), ...args], {
    env: { ...process.env, OMNIVIEW_E2E_WORK: path.join(work, 'host') },
    stdio: ['ignore', 'inherit', 'inherit'],
  });
const clean = () => {
  try {
    host('stop', 'seam');
  } finally {
    rmSync(work, { recursive: true, force: true });
  }
};
// The host is a process of its own: it goes too when the check is ended.
for (const signal of ['SIGINT', 'SIGTERM', 'SIGHUP']) {
  process.once(signal, () => {
    try {
      clean();
    } finally {
      process.exit(1);
    }
  });
}

let browser;
try {
  const binary = await buildConnectionsProcess(work);
  const plugin = path.join(work, 'plugins', 'fixture-f-conn');
  await writeConnectionsPlugin(path.join(work, 'plugins'), binary, { together: true });
  const none = path.join(work, 'kubeconfig');
  writeFileSync(none, '');
  host('start', 'seam', port, none, plugin);
  const mode = path.join(
    work,
    'host/seam/home/.omniview-feature-ui-next/plugins/fixture-f-conn/connection-mode',
  );
  writeFileSync(mode, 'unauthorized');
  browser = await launch(process.env.ENGINE ?? 'webkit');
  const page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
  const errors = [];
  page.on('pageerror', (error) => errors.push(error.message));
  // The fixture's list takes the place of a proven one in what the window loads: the product has no way in for it.
  await page.route('**/assets/*.js', async (route) => {
    const response = await route.fetch();
    const body = (await response.text()).replace(
      /(['"`])type:\w+\/\w+:batch\/jobs\1/,
      '"type:fixture-f-conn/fixture::v1::Item"',
    );
    await route.fulfill({ response, body });
  });
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'platform', { get: () => 'MacIntel' });
  });
  await page.goto(`${base}/#/fixture-f-conn/records?connection=north-57a082bd74`);
  const cell = page.locator('[data-shell-part="headerCell"]');
  await cell.getByText('north').first().waitFor({ timeout: 60_000 });
  const list = page.locator('[data-together]');
  const footer = list.locator('[data-ov-part="footer"]');
  const rows = () => list.locator('tbody tr[data-ov-index]').allInnerTexts();
  await page.keyboard.press('Meta+Alt+KeyA');
  await page.getByRole('combobox', { name: /^Find / }).waitFor();
  await page.keyboard.type('south');
  await page.keyboard.press('Enter');
  const button = page.getByRole('button', { name: /^(?:Connect|Show) .*2 / });
  console.log('the button says:', await button.innerText());
  await button.click();
  await footer.getByText('3 Records from north').waitFor({ timeout: 60_000 });
  const said = footer.locator('[data-ov-part="coverage"]');
  await said.waitFor({ timeout: 30_000 });
  console.log('of the refused one:', await said.innerText());
  assert.match(await said.innerText(), /^south gives no rows/);
  if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/refused.png` });

  rmSync(mode);
  await footer.getByRole('button').first().click();
  await footer.getByText('6 Records').waitFor({ timeout: 60_000 });
  const both = await rows();
  assert.equal(both.length, 6);
  assert.match(both[0], /billing-sync[^]*north[^]*north-57a082bd74/);
  assert.ok(both.some((row) => /harbor-gate[^]*south[^]*south-0c3d9e1f42/.test(row)));
  assert.equal(await said.count(), 0);

  // What the window was asking when it is left is refused by the engine, which is no fault of the page.
  await page.waitForTimeout(1500);
  assert.deepEqual(errors, []);
  await page.goto('about:blank');
  await page.goto(base);
  await cell.getByText('north + south').first().waitFor({ timeout: 60_000 });
  await footer.getByText('6 Records').waitFor({ timeout: 60_000 });
  console.log('one list over two connections of a real process: ok');
} finally {
  await browser?.close();
  clean();
}
