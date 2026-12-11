// Local proof only. Use a real UI-next server binary and packaged Kubernetes plugin.
// No fixture seeding: the private, GET-only gate reads the existing kind-kind cluster.
import assert from 'node:assert/strict';
import { mkdtemp, rm } from 'node:fs/promises';
import path from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { chromium } from 'playwright';
import { openFromLanding, openPluginPage } from './parity.mjs';
import { command, copyProfilingSettings, openKind, PEER, prepareHome, PRIMARY, privateEnv, startHost, until, WAIT } from './estate-inventory.lib.mjs';

const [hostArg, archiveArg, mode = '', ...extra] = process.argv.slice(2);
assert(hostArg && archiveArg && extra.length === 0 && ['', '--control-only', '--profiles-only'].includes(mode),
  'Usage: node scripts/ui-next-pods/estate-inventory.check.mjs <UI-next server> <Kubernetes archive> [--control-only|--profiles-only]');
const binary = path.resolve(hostArg);
const archive = path.resolve(archiveArg);
const work = await mkdtemp('/tmp/ovei-'); // Keep child unix-socket paths short.
const chord = process.platform === 'darwin' ? 'Meta+k' : 'Control+k';
const role = {
  name: 'system:controller:certificate-controller', kind: 'ClusterRole',
  list: '/apis/rbac.authorization.k8s.io/v1/clusterroles',
};
const account = (namespace) => ({
  name: 'default', kind: 'ServiceAccount', namespace, list: `/api/v1/namespaces/${namespace}/serviceaccounts`,
});
const publicAccount = account('kube-public');
const systemAccount = account('kube-system');
const targets = [role, publicAccount, systemAccount];
const exactPath = (target) => `${target.list}/${target.name}`;
const listPage = (event, target) => event.pathname === target.list && !event.watch && event.limit > 0;
const serviceAccountPartition = /^\/api\/v1\/namespaces\/[^/]+\/serviceaccounts$/;
const coldPath = (pathname) => pathname === role.list || serviceAccountPartition.test(pathname);
const inventoryPath = (pathname) => coldPath(pathname) || pathname === '/api/v1/namespaces' ||
  /^\/(?:api\/v1\/namespaces\/[^/]+\/(?:pods|services)|apis\/apps\/v1\/namespaces\/[^/]+\/deployments)$/.test(pathname);
const tabs = (page) => page.getByRole('tablist', { name: 'Open tabs' });
const lane = (page) => page.locator('[data-shell-part=lane]');
let cluster;
let browser;
let interrupted = false;
function interrupt() {
  interrupted = true;
  void browser?.close().catch(() => undefined);
}
process.on('SIGINT', interrupt);
process.on('SIGTERM', interrupt);

function rows(page, target, connection) {
  const part = (name, text) => page.locator(`[data-palette-part=${name}]`).filter({ hasText: new RegExp(`^${text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}$`, 'i') });
  let row = page.locator('dialog [role=option][data-kind=resource]')
    .filter({ has: part('text', target.name) }).filter({ has: part('resource-kind', target.kind) });
  if (target.namespace) row = row.filter({ has: part('resource-scope', target.namespace) });
  if (connection) row = row.filter({ has: part('resource-connection', connection) });
  return row;
}

async function overview(page, connection) {
  const startedAt = performance.now();
  await openFromLanding(page, connection);
  await lane(page).getByText(connection, { exact: true }).waitFor();
  await page.getByRole('navigation', { name: 'Kubernetes resources' }).getByRole('treeitem', { name: 'Overview', exact: true }).waitFor();
  return startedAt;
}

async function measuredStart(page) {
  const request = page.waitForRequest((sent) => {
    if (sent.method() !== 'POST' || new URL(sent.url()).pathname !== '/wails/runtime') return false;
    const call = sent.postDataJSON()?.args;
    // The generated Kubernetes StartConnection binding uses the stable Wails method ID.
    return call?.args?.[0] === 'kubernetes' &&
      (call.methodID === 3276991559 || call.methodName?.endsWith('.StartConnection'));
  }, { timeout: WAIT }).then(() => performance.now());
  const [observedAt] = await Promise.all([request, overview(page, PRIMARY)]);
  return observedAt;
}

async function paletteResponse(page, method, firstArg) {
  const response = await page.waitForResponse((reply) => {
    if (new URL(reply.url()).pathname !== '/wails/runtime' || reply.request().method() !== 'POST') return false;
    const call = reply.request().postDataJSON()?.args;
    return call?.methodName?.endsWith(`.${method}`) && (firstArg === undefined || call.args?.[0] === firstArg);
  }, { timeout: WAIT });
  assert(response.ok(), `${method} returned HTTP ${response.status()}`);
  return performance.now();
}

async function search(page, query, global = false) {
  await page.keyboard.press(chord);
  const dialog = page.getByRole('dialog');
  const input = dialog.getByRole('combobox');
  if (global) {
    // From a connection's Overview, pop its connection and plugin chips.
    await input.press('Backspace');
    await input.press('Backspace');
  }
  // Go to keeps more Resources rows than All, which can hide same-named objects.
  await dialog.getByRole('tab', { name: 'Go to', exact: true }).click();
  await fillSearch(page, input, query);
  return input;
}

async function fillSearch(page, input, query) {
  await input.evaluate((element) => {
    element.addEventListener('input', () => performance.mark('estate-input'), { once: true });
  });
  await Promise.all([paletteResponse(page, 'SearchObservedResources', query), input.fill(query)]);
  await page.locator('dialog [role=listbox][aria-busy=false]').waitFor();
}

async function exactGetAfterEnter(page, input, target, pickedGate, gates, connection) {
  const row = rows(page, target, connection);
  await row.waitFor();
  const id = await row.getAttribute('id');
  assert(id, 'A visible resource row must have a keyboard target');
  const options = page.locator('dialog [role=option]:not([aria-disabled=true])');
  for (let left = await options.count(); left > 0 && (await input.getAttribute('aria-activedescendant')) !== id; left -= 1) {
    await input.press('ArrowDown');
  }
  assert.equal(await input.getAttribute('aria-activedescendant'), id, 'Keyboard did not select the intended row');
  const exactGets = (gate) => gate.requests.filter((one) => one.pathname === exactPath(target));
  const snapshots = gates.map((gate) => exactGets(gate).length);
  assert(snapshots.every((count) => count === 0), 'Target had an exact read before Enter');
  const entered = performance.now();
  const [resolvedAt] = await Promise.all([paletteResponse(page, 'ResolveObservedResource'), input.press('Enter')]);
  const read = await until(() => exactGets(pickedGate).find((one) => one.status === 200 && one.done !== undefined), `exact live Get for ${target.kind}`);
  assert(read.done <= resolvedAt, 'Palette resolution did not wait for the exact Get');
  await page.getByRole('dialog').waitFor({ state: 'hidden' });
  await lane(page).getByText(pickedGate.connection, { exact: true }).waitFor();
  await tabs(page).getByRole('tab', { selected: true }).filter({ hasText: target.name }).waitFor();
  const detail = page.locator('[data-page-slot]:visible');
  await detail.getByRole('region', { name: `${target.kind} content`, exact: true }).waitFor();
  await detail.getByRole('heading', { level: 1, name: target.name, exact: true }).waitFor();
  if (target === role) {
    const permissions = detail.getByRole('tab', { name: 'Permissions', exact: true });
    await permissions.click();
    await detail.getByRole('tab', { name: 'Permissions', selected: true }).waitFor();
  }
  assert(gates.every((gate) => gate === pickedGate || exactGets(gate).length === 0), 'Exact read used the wrong connection');
  if (target.namespace) {
    const notPicked = targets.filter((other) => other.kind === target.kind && other !== target);
    assert(pickedGate.requests.every((one) => !notPicked.some((other) => one.pathname === exactPath(other))), 'Exact read used the wrong namespace');
  }
  return Math.round(read.done - entered);
}

async function firstPage(gate, target) {
  return until(() => gate.requests.find((one) => listPage(one, target) && one.done !== undefined && one.status === 200),
    `background ${target.kind}${target.namespace ? ` in ${target.namespace}` : ''}`, 20_000);
}

async function trial(label, options, run, copySettings) {
  const gates = await Promise.all([PRIMARY, PEER].map((name) => cluster.gate(name)));
  const home = path.join(work, label);
  const state = await prepareHome(home, gates, archive);
  await copySettings?.(state);
  const host = await startHost(binary, home, options);
  try {
    const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
    page.setDefaultTimeout(WAIT);
    try {
      await page.goto(host.base);
      assert(await openPluginPage(page), 'Real Kubernetes plugin did not open');
      const load = String(await command('uptime', [], privateEnv(home))).trim();
      console.log(`${label}: ${load}`);
      return await run({ host, page, gates, home });
    } finally {
      await page.context().close();
    }
  } finally {
    await host.stop();
  }
}

async function disabled({ page, gates }) {
  await overview(page, PRIMARY);
  const input = await search(page, role.name, true);
  assert.equal(await rows(page, role).count(), 0, 'Disabled control found the cold ClusterRole');
  await input.press('Escape');
  const accountInput = await search(page, publicAccount.name, true);
  // Give a mistakenly enabled asynchronous scan time to leak into this control.
  await delay(3000);
  assert.equal(await rows(page, publicAccount).count(), 0, 'Disabled control found the cold ServiceAccount');
  await accountInput.press('Escape');
  assert(gates.every((gate) => gate.requests.every((event) => !targets.some((target) => event.pathname === target.list || event.pathname === exactPath(target)))),
    'Disabled control primed the target kind or exact object');
  console.log('Disabled: two settled searches missed; no target List or exact Get through a 3 s hold.');
}

function assertSearchDidNotRead(gates, began, tested) {
  // A background continuation may still arrive. A first page or exact read may not.
  const reads = gates.flatMap(({ connection, requests }) => requests.filter((event) => event.at >= began && tested.some((target) =>
    event.pathname === exactPath(target) || (event.pathname === target.list && !event.continuation)))
    .map(({ pathname, limit, status }) => ({ connection, pathname, limit, status })));
  assert.deepEqual(reads, [], 'The search interval restarted a target List or performed an exact Get');
}

async function enabled({ page, gates }) {
  const [primary, peer] = gates;
  const started = await overview(page, PRIMARY);
  const firstRole = await firstPage(primary, role);
  const [publicPage, systemPage] = await Promise.all([firstPage(primary, publicAccount), firstPage(primary, systemAccount)]);
  assert(peer.requests.every((event) => !targets.some((target) => listPage(event, target))), 'Unstarted peer was scanned');
  // Enumerations were observed before the first query. No list/detail tab was opened.
  const accountQueryAt = performance.now();
  const input = await search(page, publicAccount.name, true);
  await rows(page, publicAccount, PRIMARY).waitFor();
  await rows(page, systemAccount, PRIMARY).waitFor();
  const coldRowsAt = performance.now();
  assert.equal(await rows(page, publicAccount).count(), 1, 'Unstarted peer surfaced a namespaced row');
  await fillSearch(page, input, `${publicAccount.name} kind:${publicAccount.kind} scope:${publicAccount.namespace}`);
  assert.equal(await rows(page, systemAccount).count(), 0, 'Namespace filter admitted the same-named object from another namespace');
  assertSearchDidNotRead(gates, accountQueryAt, [publicAccount, systemAccount]);
  const accountGetMs = await exactGetAfterEnter(page, input, publicAccount, primary, gates, PRIMARY);

  await tabs(page).getByRole('tab', { name: /^Kubernetes(?:,|$)/ }).click();
  await overview(page, PEER);
  await firstPage(peer, role);
  // Starting the peer can replan background work. Compare queries after the
  // observed role lists settle, rather than attributing connection work to typing.
  await until(() => gates.every((gate) => gate.requests.every((event) => !listPage(event, role) ||
    (event.done !== undefined && performance.now() - event.done >= 750))), 'quiet ClusterRole pages');
  const roleQueryAt = performance.now();
  const scoped = await search(page, role.name);
  await rows(page, role).waitFor();
  assert.equal(await rows(page, role).count(), 1, 'Connection scope admitted a foreign result');
  const scopedRow = await rows(page, role).getAttribute('data-palette-row');
  await scoped.press('Escape');

  const global = await search(page, role.name, true);
  await rows(page, role, PRIMARY).waitFor();
  const peerRow = rows(page, role, PEER);
  await peerRow.waitFor();
  assert.equal(await rows(page, role).count(), 2, 'Global search must keep both started connection routes');
  assert.equal(await peerRow.getAttribute('data-palette-row'), scopedRow, 'Scoped result did not belong to the peer route');
  assertSearchDidNotRead(gates, roleQueryAt, [role]);
  const inputToFrameMs = await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => {
    resolve(Math.round(performance.now() - performance.getEntriesByName('estate-input').at(-1).startTime));
  })));
  const roleGetMs = await exactGetAfterEnter(page, global, role, peer, gates, PEER);
  console.log('Enabled: both namespaces surfaced cold; Enter opened kube-public ServiceAccount.');
  console.log('Enabled: unstarted peer stayed out; started peer scoped to one role; global showed both. Enter opened the peer ClusterRole Permissions tab.');
  console.log('Queries issued no fresh List or exact Get for the checked kinds. Enter waited for a successful exact Get.');
  console.log(`Unprofiled: click-to-first-role-page ${Math.round(firstRole.done - started)} ms; click-to-both-account-pages ${Math.round(Math.max(publicPage.done, systemPage.done) - started)} ms; click-to-observed-account-rows ${Math.round(coldRowsAt - started)} ms; global input-to-observed-frame ${inputToFrameMs} ms; Enter-to-exact-GET response ${accountGetMs}/${roleGetMs} ms (ServiceAccount/ClusterRole).`);
}

try {
  cluster = await openKind(work);
  const [a, b, c, namespaces] = await Promise.all([...targets.map((target) => cluster.read(exactPath(target))), cluster.read('/api/v1/namespaces')]);
  assert([a, b, c].every((object, i) => object.kind === targets[i].kind && object.metadata?.name === targets[i].name && object.metadata?.namespace === targets[i].namespace),
    'Kind oracle did not return the exact objects');
  assert(b.metadata.uid !== c.metadata.uid, 'Namespace check needs distinct same-named objects');
  console.log(`Kind oracle: one ClusterRole and two same-named ServiceAccounts confirmed; ${namespaces.items.length} live namespaces.`);
  browser = await chromium.launch({ env: privateEnv(work), handleSIGINT: false, handleSIGTERM: false, handleSIGHUP: false });
  assert(!interrupted, 'Interrupted');
  if (mode === '--profiles-only') {
    const { profileTrial } = await import('./estate-inventory.profile.mjs');
    const copySettings = await copyProfilingSettings(binary, path.join(work, 'seed'));
    for (const kind of ['profile', 'trace']) {
      let pageSize;
      for (const disabled of [false, true]) {
        pageSize = await trial(`${kind}-${disabled ? 'disabled' : 'enabled'}`, { profile: true, disabled }, ({ host, page, gates, home }) => profileTrial({
          kind, disabled, pageSize, host, home, gate: gates[0], start: () => measuredStart(page), coldPath, inventoryPath,
        }), copySettings);
      }
    }
  } else {
    await trial('disabled', { disabled: true }, disabled);
    if (mode !== '--control-only') await trial('enabled', {}, enabled);
  }
  assert(!interrupted, 'Interrupted');
} finally {
  try {
    await browser?.close();
  } finally {
    try {
      await cluster?.close();
    } finally {
      await rm(work, { recursive: true, force: true });
      process.off('SIGINT', interrupt);
      process.off('SIGTERM', interrupt);
    }
  }
}
