// Local proof only. Use a real UI-next server binary and packaged Kubernetes plugin.
// Creates and deletes its own Kind cluster. The app only gets credentialless, GET-only gates.
import assert from 'node:assert/strict';
import { lstat, mkdtemp, rm, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { chromium } from 'playwright';
import { openFromLanding, openPluginPage } from './parity.mjs';
import { checkForeground, connectionStart, connectOptions } from './estate-inventory.connect.mjs';
import {
  accountPageEvidence,
  assertClusterHeaderFacts,
  assertObservedResolution,
  assertRestrictedInventoryReads,
  BODY_MARKER,
  CATALOG_FIXTURE,
  command,
  completedFirstPage,
  copyProfilingSettings,
  exactPath,
  gateOperationCounts,
  inventoryDisk,
  inventoryFileContents,
  openKind,
  PEER,
  prepareHome,
  PRIMARY,
  privateEnv,
  SEARCH_FIXTURE,
  startHost,
  summarizeGateReads,
  until,
  WAIT,
} from './estate-inventory.lib.mjs';
import { mappedFileMemory, profileTrial } from './estate-inventory.profile.mjs';

const [hostArg, archiveArg, mode = '', ...extra] = process.argv.slice(2);
const modes = [
  '--catalog-only',
  '--native-detail',
  '--control-native-detail-unavailable',
  '--connect-gate',
  '--profiles-only',
];
assert(
  hostArg && archiveArg && extra.length === 0 && (mode === '' || modes.includes(mode)),
  `Usage: node scripts/ui-next-pods/estate-inventory.check.mjs <UI-next server> <Kubernetes archive> [${modes.join('|')}]`,
);
const binary = path.resolve(hostArg);
const archive = path.resolve(archiveArg);
const foreground = mode === '--connect-gate' ? connectOptions() : undefined;
const navigation =
  mode === '--native-detail'
    ? 'native'
    : mode === '--control-native-detail-unavailable'
      ? 'unavailable'
      : undefined;
const screenshots = process.env.OMNIVIEW_ESTATE_SCREENSHOT_DIR;
const work = await mkdtemp('/tmp/ovei-'); // Keep child unix-socket paths short.
const chord = process.platform === 'darwin' ? 'Meta+k' : 'Control+k';
const DETAIL_UNAVAILABLE = 'No detail page is available for this resource.';
const CATALOG_WAIT = 60_000;
const { existing, excluded, added, clusterScoped, denied } = CATALOG_FIXTURE;
const RESTRICTED_CONFIG = `plugins:
  kubernetes:
    - type: ${existing.type}
      representation: kubernetes.model.v1/v1
      scope:
        - {dimension: namespace, match: oneOf, values: [${existing.namespace}]}
        - {dimension: name, match: any}
`;
const { role, publicAccount, systemAccount } = SEARCH_FIXTURE;
const roleVariants = [
  'system:controller:certificate-contr',
  'ficate-controller',
  'system:controller:certificate-controllre',
];
const bodyOnlyField = 'rbac.authorization.kubernetes.io/autoupdate';
const targets = Object.values(SEARCH_FIXTURE);
const queryFor = (target) =>
  `${target.name} kind:${target.kind}${target.namespace ? ` scope:${target.namespace}` : ''}`;
const matchesList = ({ pathname }, target) =>
  pathname === target.list || pathname === target.collection;
const listPage = (event, target) => matchesList(event, target) && !event.watch && event.limit > 0;
const serviceAccountPartition = /^\/api\/v1\/(?:namespaces\/[^/]+\/)?serviceaccounts$/;
const coldPath = (pathname) => pathname === role.list || serviceAccountPartition.test(pathname);
const inventoryPath = (pathname) =>
  coldPath(pathname) ||
  pathname === '/api/v1/namespaces' ||
  /^\/(?:api\/v1\/(?:namespaces\/[^/]+\/)?(?:pods|services)|apis\/apps\/v1\/(?:namespaces\/[^/]+\/)?deployments)$/.test(
    pathname,
  );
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
  const part = (name, text) =>
    page
      .locator(`[data-palette-part=${name}]`)
      .filter({ hasText: new RegExp(`^${text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}$`, 'i') });
  let row = page
    .locator('dialog [role=option][data-kind=resource]')
    .filter({ has: part('text', target.name) })
    .filter({ has: part('resource-kind', target.kind) });
  if (target.namespace) row = row.filter({ has: part('resource-scope', target.namespace) });
  else row = row.filter({ hasNot: page.locator('[data-palette-part=resource-scope]') });
  if (connection) row = row.filter({ has: part('resource-connection', connection) });
  return row;
}

async function overview(page, connection) {
  const startedAt = performance.now();
  await openFromLanding(page, connection);
  await lane(page).getByText(connection, { exact: true }).waitFor();
  await page
    .getByRole('navigation', { name: 'Kubernetes resources' })
    .getByRole('treeitem', { name: 'Overview', exact: true })
    .waitFor();
  return startedAt;
}

async function measuredStart(page) {
  const request = page
    .waitForRequest(connectionStart, { timeout: WAIT })
    .then(() => performance.now());
  const [observedAt] = await Promise.all([request, overview(page, PRIMARY)]);
  return observedAt;
}

async function paletteResponse(page, method, firstArg, ok = true) {
  const response = await page.waitForResponse(
    (reply) => {
      if (new URL(reply.url()).pathname !== '/wails/runtime' || reply.request().method() !== 'POST')
        return false;
      const call = reply.request().postDataJSON()?.args;
      return (
        call?.methodName?.endsWith(`.${method}`) &&
        (firstArg === undefined || call.args?.[0] === firstArg)
      );
    },
    { timeout: WAIT },
  );
  assert.equal(response.ok(), ok, `${method} unexpectedly returned HTTP ${response.status()}`);
  return { response, at: performance.now() };
}

async function openSearch(page, global = false) {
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
  return input;
}

async function search(page, query, global = false) {
  const input = await openSearch(page, global);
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

async function closeProviderPages(page) {
  // Selecting another tab parks Overview; closing it retires its page sources.
  // Close the landing too: it subscribes to per-connection facts.
  const strip = tabs(page);
  const overviewTab = strip.getByRole('tab', { selected: true });
  const id = await overviewTab.getAttribute('data-tab-id');
  assert(id, 'Cannot identify the Overview tab to retire its sources');
  await overviewTab.press('Delete');
  await strip
    .locator(`[role=tab][data-tab-id=${JSON.stringify(id)}]`)
    .waitFor({ state: 'detached' });
  const landing = strip.getByRole('tab', { name: /^Kubernetes(?:,|$)/ });
  await landing.press('Delete');
  await landing.waitFor({ state: 'detached' });
}

async function prepareMeasuredSearch(page, disabled) {
  await closeProviderPages(page);
  const input = await openSearch(page);
  const queries = [
    [role.name, role],
    ...roleVariants.map((query) => [`${query} kind:${role.kind}`, role]),
    [queryFor(publicAccount), publicAccount],
    [queryFor(systemAccount), systemAccount],
  ];
  return async (began) => {
    let started;
    const count = queries.length * 2;
    for (let i = 0; i < count; i += 1) {
      await delay(Math.max(0, began + i * 340 - performance.now()));
      assert(performance.now() - began < 4500, 'Browser missed the ranking workload budget');
      if (i === 0) started = performance.now();
      const [query, target] = queries[i % queries.length];
      await fillSearch(page, input, query);
      const result = rows(page, target, PRIMARY);
      if (disabled) assert.equal(await result.count(), 0, 'Disabled ranking found a cold resource');
      else await result.waitFor();
    }
    return { started, finished: performance.now(), count };
  };
}

async function exactGetAfterEnter(page, input, target, pickedGate, gates, status = 200) {
  const row = rows(page, target, pickedGate.connection);
  await row.waitFor();
  const id = await row.getAttribute('id');
  assert(id, 'A visible resource row must have a keyboard target');
  const options = page.locator('dialog [role=option]:not([aria-disabled=true])');
  for (
    let left = await options.count();
    left > 0 && (await input.getAttribute('aria-activedescendant')) !== id;
    left -= 1
  ) {
    await input.press('ArrowDown');
  }
  assert.equal(
    await input.getAttribute('aria-activedescendant'),
    id,
    'Keyboard did not select the intended row',
  );
  const pathname = exactPath(target);
  const exactGets = (gate) => gate.requests.filter((one) => one.pathname === pathname);
  if (status === 200)
    assert(
      gates.every((gate) => exactGets(gate).length === 0),
      'Target had an exact read before Enter',
    );
  const entered = performance.now();
  const [{ response, at: resolvedAt }] = await Promise.all([
    paletteResponse(page, 'ResolveObservedResource', undefined, status === 200),
    input.press('Enter'),
  ]);
  const read = exactGets(pickedGate).find((one) => one.at >= entered);
  assert(
    read?.done <= resolvedAt,
    `Enter did not wait for the exact ${target.kind} Get on the selected connection`,
  );
  assert.equal(read.status, status, `Exact ${target.kind} Get returned the wrong status`);
  assert(
    gates.every((gate) => gate === pickedGate || exactGets(gate).length === 0),
    'Exact read used the wrong connection',
  );
  const siblingPaths = [...targets, ...Object.values(CATALOG_FIXTURE)]
    .filter((other) => other.kind === target.kind && other !== target)
    .map(exactPath);
  assert(
    pickedGate.requests.every((one) => one.at < entered || !siblingPaths.includes(one.pathname)),
    'Exact read used the wrong resource group or namespace',
  );
  return { response, ms: Math.round(read.done - entered) };
}

async function openIndexedDetail(page, input, target, pickedGate, gates) {
  const { ms } = await exactGetAfterEnter(page, input, target, pickedGate, gates);
  await page.locator('dialog[open]').waitFor({ state: 'detached' });
  await lane(page).getByText(pickedGate.connection, { exact: true }).waitFor();
  await tabs(page).getByRole('tab', { selected: true }).filter({ hasText: target.name }).waitFor();
  const detail = page.locator('[data-page-slot]:visible');
  await detail.getByRole('region', { name: `${target.kind} content`, exact: true }).waitFor();
  await detail.getByRole('heading', { level: 1, name: target.name, exact: true }).waitFor();
  if (target === role) {
    await detail.getByRole('tab', { name: 'Permissions', exact: true }).click();
    await detail.getByRole('tab', { name: 'Permissions', selected: true }).waitFor();
  }
  return ms;
}

async function firstPage(gate, target, began = 0, status = 200, timeout = 20_000) {
  return until(
    () =>
      gate.requests.find(
        (one) => completedFirstPage(one, began, status) && matchesList(one, target),
      ),
    `background ${target.kind} page (HTTP ${status})`,
    timeout,
  );
}

function configMapCatalogEvidence(page) {
  let observed;
  page.on('response', (reply) => {
    if (
      !reply.ok() ||
      new URL(reply.url()).pathname !== '/wails/runtime' ||
      reply.request().method() !== 'POST'
    )
      return;
    const call = reply.request().postDataJSON()?.args;
    if (
      call?.args?.[0] !== 'kubernetes' ||
      (call.methodID !== 1024282280 && !call.methodName?.endsWith('.Catalog'))
    )
      return;
    void reply
      .json()
      .then(({ catalog }) => {
        const types = catalog?.types;
        if (!Array.isArray(types)) return;
        const type = types.find((entry) => entry.type === existing.type);
        observed = {
          types: types.length,
          namespacedWidget: types.some((entry) => entry.type === added.type),
          clusterWidget: types.some((entry) => entry.type === clusterScoped.type),
          configMap: type && {
            defaultRepresentation: type.defaultRepresentation,
            modelRepresentation: type.modelRepresentation,
            identityDimensions: type.identityDimensions?.map(({ name }) => name),
            queryDimensions: type.queryDimensions?.map(({ name }) => name),
            capabilities: type.capabilities
              ?.filter(({ operation }) => operation === 'get' || operation === 'enumerate')
              .map(({ operation, scope }) => ({
                operation,
                scope: scope?.map(({ dimension, match, values }) => ({
                  dimension,
                  match,
                  values: values?.length,
                })),
              })),
          },
        };
      })
      .catch(() => {
        observed ??= 'could not read the browser Catalog response';
      });
  });
  return () => observed ?? 'no successful Catalog response seen in browser';
}

async function trial(label, options, run, copySettings) {
  const connections = options.gate ? [PRIMARY] : [PRIMARY, PEER];
  const gates = await Promise.all(connections.map((name) => cluster.gate(name, options.gate)));
  const home = path.join(work, label);
  const state = await prepareHome(home, gates, archive);
  await copySettings?.(state);
  const config = options.restricted
    ? RESTRICTED_CONFIG
    : options.noHotCache
      ? 'tuning:\n  hot_cache_mib: 0\n'
      : '';
  if (config) await writeFile(path.join(state, 'resource-inventory.yaml'), config, { mode: 0o600 });
  const host = await startHost(binary, home, options);
  let result;
  let cleanExit;
  try {
    const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
    page.setDefaultTimeout(WAIT);
    const catalog = configMapCatalogEvidence(page);
    try {
      await page.goto(host.base);
      assert(await openPluginPage(page), 'Real Kubernetes plugin did not open');
      const load = String(await command('uptime', [], privateEnv(home))).trim();
      console.log(`${label}: ${load}`);
      result = await run({ host, page, gates, home, state, catalog });
    } catch (error) {
      console.error(
        `${label}: redacted ConfigMap catalog and gate evidence: ${JSON.stringify({ catalog: catalog(), gates: gates.map(gateOperationCounts) })}`,
      );
      await capture(page, `${label}-failure.png`).catch((captureError) => {
        console.error(
          `${label}: could not capture the isolated browser on failure (${captureError.name})`,
        );
      });
      throw error;
    } finally {
      await page.context().close();
    }
  } finally {
    cleanExit = await host.stop();
  }
  if (options.requireDisk) {
    assert(cleanExit, 'Isolated host did not exit cleanly after SIGTERM');
    await assert.rejects(lstat(result.directory), { code: 'ENOENT' });
    console.log('Clean host exit: inventory directory removed before harness cleanup.');
  }
  return result;
}

async function disabled({ page, gates, state }) {
  await overview(page, PRIMARY);
  await closeProviderPages(page);
  const checked = [role, publicAccount, existing];
  for (const target of checked) {
    const input = await search(page, queryFor(target));
    // A late row can come from host state without any upstream traffic.
    await assert.rejects(
      rows(page, target).waitFor({ state: 'attached', timeout: 3000 }),
      { name: 'TimeoutError' },
      `Disabled control found the cold ${target.kind} during the hold`,
    );
    await input.press('Escape');
  }
  assert(
    gates.every((gate) =>
      gate.requests.every(
        (event) =>
          !checked.some(
            (target) => matchesList(event, target) || event.pathname === exactPath(target),
          ),
      ),
    ),
    'Disabled control primed a checked kind or exact object',
  );
  assert.equal(await inventoryDisk(state), null, 'Opt-out created an inventory database');
  console.log(
    'Disabled: three settled searches stayed empty through their holds; no checked List or exact Get.',
  );
}

function assertSearchDidNotRead(gates, began, tested) {
  // A background continuation may still arrive. A first page or exact read may not.
  const reads = gates.flatMap(({ connection, requests }) =>
    requests
      .filter(
        (event) =>
          event.at >= began &&
          tested.some(
            (target) =>
              event.pathname === exactPath(target) ||
              (matchesList(event, target) && !event.continuation),
          ),
      )
      .map(({ limit, status }) => ({ connection, limit, status })),
  );
  assert.deepEqual(
    reads,
    [],
    'The search interval restarted a target List or performed an exact Get',
  );
}

async function enabled({ host, page, gates, state }) {
  const [primary, peer] = gates;
  const initial = await until(
    () => inventoryDisk(state),
    'asynchronous inventory storage initialization',
  );
  assert(initial.bytes > 0 && initial.allocated > 0, 'Cold database has no allocated bytes');
  const started = await overview(page, PRIMARY);
  const firstRole = await firstPage(primary, role);
  const accountPages = await until(
    () => accountPageEvidence(primary.requests, started),
    'a broad ServiceAccount page or both scoped first pages',
  );
  assert(
    peer.requests.every((event) => !targets.some((target) => listPage(event, target))),
    'Unstarted peer was scanned',
  );
  // Enumerations were observed before the first query. No list/detail tab was opened.
  const disk = await until(async () => {
    const file = await inventoryDisk(state);
    return file?.bytes > initial.bytes ? file : null;
  }, 'inventory database growth after cold ingestion');
  assert.equal(disk.file, initial.file, 'Inventory did not grow the original session database');
  assert(disk.allocated > 0, 'Grown database has no allocated bytes');
  const accountQueryAt = performance.now();
  const input = await search(page, publicAccount.name, true);
  await rows(page, publicAccount, PRIMARY).waitFor();
  await rows(page, systemAccount, PRIMARY).waitFor();
  const coldRowsAt = performance.now();
  assert.equal(
    await rows(page, publicAccount).count(),
    1,
    'Unstarted peer surfaced a namespaced row',
  );
  await fillSearch(page, input, queryFor(publicAccount));
  assert.equal(
    await rows(page, systemAccount).count(),
    0,
    'Namespace filter admitted the same-named object from another namespace',
  );
  assertSearchDidNotRead(gates, accountQueryAt, [publicAccount, systemAccount]);
  const accountGetMs = await openIndexedDetail(page, input, publicAccount, primary, gates);

  await tabs(page)
    .getByRole('tab', { name: /^Kubernetes(?:,|$)/ })
    .click();
  await overview(page, PEER);
  await firstPage(peer, role);
  // Starting the peer can replan background work. Compare queries after the
  // observed role lists settle, rather than attributing connection work to typing.
  await until(
    () =>
      gates.every((gate) =>
        gate.requests.every(
          (event) =>
            !listPage(event, role) ||
            (event.done !== undefined && performance.now() - event.done >= 750),
        ),
      ),
    'quiet ClusterRole pages',
  );
  const roleQueryAt = performance.now();
  const scoped = await search(page, role.name);
  await rows(page, role).waitFor();
  assert.equal(await rows(page, role).count(), 1, 'Connection scope admitted a foreign result');
  const scopedRow = await rows(page, role).getAttribute('data-palette-row');
  assert(scopedRow, 'The role result has no stable route key');
  for (const query of roleVariants) {
    await fillSearch(page, scoped, `${query} kind:${role.kind}`);
    await rows(page, role).waitFor();
    assert.equal(
      await rows(page, role).getAttribute('data-palette-row'),
      scopedRow,
      'A search variant changed the stable role route',
    );
  }
  await scoped.press('Escape');

  const global = await search(page, role.name, true);
  await rows(page, role, PRIMARY).waitFor();
  const peerRow = rows(page, role, PEER);
  await peerRow.waitFor();
  assert.equal(
    await rows(page, role).count(),
    2,
    'Global search must keep both started connection routes',
  );
  assert.equal(
    await peerRow.getAttribute('data-palette-row'),
    scopedRow,
    'Scoped result did not belong to the peer route',
  );
  assertSearchDidNotRead(gates, roleQueryAt, [role]);
  const inputToFrameMs = await page.evaluate(
    () =>
      new Promise((resolve) =>
        requestAnimationFrame(() => {
          resolve(
            Math.round(
              performance.now() - performance.getEntriesByName('estate-input').at(-1).startTime,
            ),
          );
        }),
      ),
  );
  const [hasIdentity, hasBody] = await inventoryFileContents(disk.file, [role.name, bodyOnlyField]);
  assert(hasIdentity, 'Database did not contain the cold role identity');
  assert(!hasBody, 'Database contained a body-only role annotation key');
  const roleGetMs = await openIndexedDetail(page, global, role, peer, gates);
  console.log('Enabled: both namespaces surfaced cold; Enter opened kube-public ServiceAccount.');
  console.log(
    'Enabled: unstarted peer stayed out; started peer scoped to one role; global showed both. Enter opened the peer ClusterRole Permissions tab.',
  );
  console.log(
    'Queries issued no fresh List or exact Get for the checked kinds. Enter waited for a successful exact Get.',
  );
  const pages = [
    `start-action-to-first-role-page ${Math.round(firstRole.done - started)} ms`,
    ...(accountPages.broad === null
      ? []
      : [
          `start-action-to-first-all-namespace-account-page ${Math.round(accountPages.broad - started)} ms`,
        ]),
    ...(accountPages.scoped === null
      ? []
      : [
          `start-action-to-both-scoped-account-pages ${Math.round(accountPages.scoped - started)} ms`,
        ]),
  ];
  console.log(
    `Unprofiled: ${pages.join('; ')}; start-action-to-observed-both-account-rows ${Math.round(coldRowsAt - started)} ms; global input-to-observed-frame ${inputToFrameMs} ms; Enter-to-exact-GET response ${accountGetMs}/${roleGetMs} ms (ServiceAccount/ClusterRole).`,
  );
  if (process.platform === 'darwin') {
    const vm = await mappedFileMemory(host.pid, host.env, disk.file);
    assert(vm.regions > 0 && vm.pages[1] > 0, 'Host did not map resident inventory file pages');
  }
  const final = await inventoryDisk(state);
  assert.equal(final?.file, disk.file, 'Inventory database changed during search');
  console.log(
    `Private index (0700/0600): ${initial.bytes} → ${final.bytes} bytes; ${final.allocated} allocated. Identity present, body-only field absent. Prefix, substring and typo kept the same route.`,
  );
  return final;
}

async function restricted({ page, gates }) {
  const [primary] = gates;
  await overview(page, PRIMARY);
  await firstPage(primary, existing);
  await closeProviderPages(page);
  const input = await search(page, `${existing.name} kind:${existing.kind}`);
  await rows(page, existing, PRIMARY).waitFor();
  await assert.rejects(
    rows(page, excluded).waitFor({ state: 'attached', timeout: 1500 }),
    { name: 'TimeoutError' },
    'Restriction admitted a same-named ConfigMap from another namespace',
  );
  await fillSearch(page, input, queryFor(role));
  assert.equal(await rows(page, role).count(), 0, 'Restriction admitted an excluded kind');
  assertRestrictedInventoryReads(gates);
  console.log(
    'Restriction: the selected namespace indexed ConfigMaps; the other namespace and ClusterRoles stayed out.',
  );
}

async function shellSurface(page) {
  return page.evaluate(() => ({
    tabs: Array.from(document.querySelectorAll('[data-shell-part=tabStrip] [role=tab]'), (tab) => [
      tab.dataset.tabId,
      tab.getAttribute('aria-label'),
      tab.getAttribute('aria-selected'),
    ]),
    pages: Array.from(document.querySelectorAll('[data-page-slot]'), (slot) => [
      slot.dataset.tabId,
      Array.from(slot.querySelectorAll('h1'), (heading) => heading.textContent),
    ]),
  }));
}

async function capture(page, file) {
  if (screenshots)
    await page.screenshot({ path: path.join(screenshots, file), animations: 'disabled' });
}

const paletteNotice = (dialog, message) =>
  dialog.locator('[data-palette-part=foot]').getByText(message, { exact: true });

async function expectRefused(page, input, target, before, query, message) {
  const dialog = page.getByRole('dialog');
  await paletteNotice(dialog, message).waitFor();
  assert(await dialog.isVisible(), `${target.kind} refusal dismissed the palette`);
  assert.equal(await input.inputValue(), query, `${target.kind} refusal changed the query`);
  assert.deepEqual(
    await shellSurface(page),
    before,
    `${target.kind} refusal created or changed a shell tab or page`,
  );
}

async function checkCatalogDetail(page, input, target, oracle, primary, gates, connection) {
  const before = await shellSurface(page);
  const query = await input.inputValue();
  const { response } = await exactGetAfterEnter(page, input, target, primary, gates);
  assertObservedResolution(await response.json(), { connection, target, uid: oracle.metadata.uid });
  const stem = `${target.kind.toLowerCase()}${target.namespace === undefined ? '-cluster' : ''}`;
  const label = `${target.kind} (${target.version}, ${target.namespace ?? 'cluster-scoped'})`;
  if (navigation === 'unavailable') {
    await expectRefused(page, input, target, before, query, DETAIL_UNAVAILABLE);
    await capture(page, `${stem}-unavailable.png`);
    await input.press('Escape');
    await page.locator('dialog[open]').waitFor({ state: 'detached' });
    console.log(
      `${label}: exact Get matched the Kind UID, but the archive supplied no usable detail route. No tab or page opened.`,
    );
    return;
  }

  const openPalette = page.locator('dialog[open]');
  const refused = paletteNotice(openPalette, DETAIL_UNAVAILABLE);
  await until(async () => {
    if ((await openPalette.count()) === 0) return true;
    assert(
      !(await refused.isVisible()),
      `${target.kind} matched the Kind UID but had no native detail route`,
    );
    return false;
  }, `${target.kind} palette dismissal`);
  await lane(page).getByText(primary.connection, { exact: true }).waitFor();
  const selected = tabs(page).getByRole('tab', { selected: true });
  await selected.waitFor();
  const id = await selected.getAttribute('data-tab-id');
  assert(
    id && !before.tabs.some(([previous]) => previous === id),
    `${target.kind} did not open a new selected tab`,
  );
  const view = page.locator(
    `[data-page-slot][data-tab-id=${JSON.stringify(id)}]:visible [data-page-layer=shown]`,
  );
  await view.getByRole('heading', { level: 1, name: target.name, exact: true }).waitFor();
  if (target === existing) {
    const content = view.getByRole('region', { name: 'ConfigMap content', exact: true });
    const keys = Object.keys(oracle.data).length;
    await content.getByText(`${keys} ${keys === 1 ? 'key' : 'keys'}`, { exact: true }).waitFor();
  } else {
    await view
      .getByRole('navigation', { name: 'Breadcrumb' })
      .getByText(target.kind, { exact: true })
      .waitFor();
    await view.getByText('API version', { exact: true }).waitFor();
    await view.getByText(oracle.apiVersion, { exact: true }).waitFor();
  }
  const facts = view.locator('header [data-ov-fact]');
  if (target.namespace !== undefined) {
    await facts.getByText(target.kind, { exact: true }).waitFor();
    await facts.getByText(target.namespace, { exact: true }).waitFor();
  } else {
    assertClusterHeaderFacts(await facts.allTextContents(), target.kind);
  }
  const opened = await shellSurface(page);
  assert.equal(opened.tabs.length, before.tabs.length + 1, `${target.kind} opened an extra tab`);
  assert.equal(
    opened.pages.length,
    before.pages.length + 1,
    `${target.kind} mounted an extra page`,
  );
  assert.equal(await openPalette.count(), 0, `${target.kind} did not stay dismissed`);
  await capture(page, `${stem}.png`);
  await selected.press('Delete');
  await page
    .locator(`[data-page-slot][data-tab-id=${JSON.stringify(id)}]`)
    .waitFor({ state: 'detached' });
  assert.deepEqual(
    await shellSurface(page),
    before,
    `Closing ${target.kind} did not restore the original tab and pages`,
  );
  console.log(
    `${label}: matched Kind UID by exact Get; Enter dismissed the palette and opened the loaded provider detail on ${primary.connection}.`,
  );
}

function sameFixture(object, target) {
  return (
    object.kind === target.kind &&
    object.apiVersion === target.version &&
    object.metadata?.name === target.name &&
    object.metadata.namespace === target.namespace &&
    typeof object.metadata.uid === 'string' &&
    object.metadata.uid.length > 0
  );
}

async function catalogChanges({ page, gates, state }) {
  const [primary] = gates;
  let starts = 0;
  page.on('request', (sent) => {
    if (connectionStart(sent)) starts += 1;
  });
  const started = page.waitForRequest(connectionStart);
  const [request] = await Promise.all([started, overview(page, PRIMARY)]);
  const connection = request.postDataJSON()?.args?.args?.[1];
  assert(
    typeof connection === 'string' && connection.length > 0,
    'No ID for the connection started from the landing',
  );
  const [original, otherConfigMap] = await Promise.all(
    [existing, excluded].map((target) => cluster.read(exactPath(target))),
  );
  assert(
    sameFixture(original, existing) &&
      sameFixture(otherConfigMap, excluded) &&
      original.metadata.uid !== otherConfigMap.metadata.uid &&
      original.data?.payload === BODY_MARKER &&
      Object.keys(original.data).length !== Object.keys(otherConfigMap.data).length,
    'The fixture needs same-named ConfigMaps with different UIDs and key counts',
  );
  await firstPage(primary, existing);
  await closeProviderPages(page);
  const resting = await shellSurface(page);
  assert.equal(starts, 1, 'Expected one explicit connection start');
  assert(
    !primary.requests.some(
      (event) => matchesList(event, added) || matchesList(event, clusterScoped),
    ),
    'A custom kind was queried before registration',
  );

  // The palette is closed and no provider page remains mounted when these
  // previously unknown kinds are registered. Querying cannot prime the index.
  const installedAt = performance.now();
  await cluster.installCRDs();
  const [custom, clusterObject, rejected] = await Promise.all(
    [added, clusterScoped, denied].map((target) => cluster.read(exactPath(target))),
  );
  assert(
    sameFixture(custom, added) &&
      sameFixture(clusterObject, clusterScoped) &&
      sameFixture(rejected, denied) &&
      custom.spec?.message === BODY_MARKER &&
      custom.metadata.uid !== clusterObject.metadata.uid,
    'The Kind oracle did not find the same-named custom siblings and the denied object',
  );
  const [acceptedList, clusterList, deniedList] = await Promise.all([
    firstPage(primary, added, installedAt, 200, CATALOG_WAIT),
    firstPage(primary, clusterScoped, installedAt, 200, CATALOG_WAIT),
    firstPage(primary, denied, installedAt, 403, CATALOG_WAIT),
  ]);
  const elapsed = ({ done }) => Math.round(done - installedAt);
  console.log(
    `Post-connect CRD install to paged List response: ${elapsed(acceptedList)} ms namespaced, ${elapsed(clusterList)} ms cluster-scoped, ${elapsed(deniedList)} ms denied by Kubernetes.`,
  );
  await until(
    () => {
      const before = performance.now() - 900;
      return gates.every(({ requests }) =>
        requests.every((event) => event.watch || (event.done ?? event.closed) <= before),
      );
    },
    'quiet API gates after catalog ingestion',
    CATALOG_WAIT,
  );

  const rejectedBeforeSearch = gates.map((gate) => gate.rejected.count);
  const began = performance.now();
  let input = await openSearch(page);
  for (const target of [existing, excluded, denied, added, clusterScoped]) {
    await fillSearch(page, input, queryFor(target));
    if (target === denied)
      assert.equal(await rows(page, denied).count(), 0, 'The RBAC-denied kind appeared in search');
    else {
      await rows(page, target, PRIMARY).waitFor();
      const sibling = target === existing ? excluded : target === excluded ? existing : undefined;
      if (sibling)
        assert.equal(
          await rows(page, sibling).count(),
          0,
          'The search mixed same-named ConfigMaps across namespaces',
        );
    }
  }
  await rows(page, added, PRIMARY).waitFor();
  const { unexpected } = summarizeGateReads(gates, began, performance.now());
  assert(!unexpected, `Settled palette input sent upstream API calls: ${unexpected}`);
  assert.deepEqual(
    gates.map((gate) => gate.rejected.count),
    rejectedBeforeSearch,
    'Settled palette input attempted reads outside the fixture gate',
  );
  assert.deepEqual(
    await shellSurface(page),
    resting,
    'A provider list or detail was opened before selection',
  );
  const catalogPaths = Object.values(CATALOG_FIXTURE).map(exactPath);
  assert(
    gates.every(({ requests }) =>
      requests.every(({ pathname }) => !catalogPaths.includes(pathname)),
    ),
    'Catalog search primed an exact object',
  );
  const disk = await inventoryDisk(state);
  assert(disk, 'Catalog inventory must use a private session database');
  const [hasIdentity, hasBody] = await inventoryFileContents(disk.file, [added.name, BODY_MARKER]);
  assert(
    hasIdentity && !hasBody,
    'The session database must retain the custom identity, not its body',
  );
  console.log(
    'Catalog: both post-connect custom instances surfaced without a resource page visit or policy; the real RBAC-denied kind stayed out.',
  );
  console.log(
    'Settled palette searches made zero upstream API calls. On disk: custom identity present, body-only marker absent.',
  );
  const sharedQuery = queryFor(clusterScoped);
  if (navigation) {
    await checkCatalogDetail(page, input, added, custom, primary, gates, connection);
    input = await search(page, sharedQuery);
    await checkCatalogDetail(page, input, clusterScoped, clusterObject, primary, gates, connection);
    input = await search(page, queryFor(existing));
    await checkCatalogDetail(page, input, existing, original, primary, gates, connection);
    input = await search(page, sharedQuery);
  } else {
    console.log(
      'Catalog discovery check only; native detail is checked separately with --native-detail.',
    );
  }

  // Hold the same result open over deletion so a stale row cannot look absent
  // simply because the palette was closed or its query was cleared.
  const dialog = page.getByRole('dialog');
  const row = rows(page, added, PRIMARY);
  await row.waitFor();
  const survivor = rows(page, clusterScoped, PRIMARY);
  await survivor.waitFor();
  const removedAt = performance.now();
  await cluster.removeAddedCRD();
  await until(
    async () => {
      const { response } = await paletteResponse(page, 'SearchObservedResources', sharedQuery);
      const { hits } = await response.json();
      assert(Array.isArray(hits), 'Deletion check did not receive settled search hits');
      const found = (target) =>
        hits.some((hit) => hit.id === target.name && hit.resourceKey === target.type);
      return !found(added) && found(clusterScoped);
    },
    'catalog search withdrew the deleted registration',
    CATALOG_WAIT,
  );
  await row.waitFor({ state: 'detached' });
  await survivor.waitFor();
  assert(
    (await dialog.isVisible()) && (await input.inputValue()) === sharedQuery,
    'The deletion check lost its active query',
  );
  assert.deepEqual(
    await shellSurface(page),
    resting,
    'CRD removal created or changed a shell tab or page',
  );
  console.log(
    `CRD removal withdrew only the namespaced result in ${Math.round(performance.now() - removedAt)} ms without typing again.`,
  );
  await fillSearch(page, input, queryFor(existing));
  await rows(page, existing, PRIMARY).waitFor();
  await cluster.withConfigMapGetRevoked(async () => {
    await exactGetAfterEnter(page, input, existing, primary, gates, 403);
    await expectRefused(
      page,
      input,
      existing,
      resting,
      queryFor(existing),
      'This observed resource is no longer available.',
    );
    await capture(page, 'configmap-revoked.png');
  });
  console.log(
    'RBAC revocation: Enter on an observed ConfigMap reached Kind and got HTTP 403; the palette stayed open and no tab or page opened.',
  );
  assert.equal(starts, 1, 'Catalog changes restarted the connection');
  return disk;
}

try {
  cluster = await openKind(work, foreground);
  if (!foreground) {
    const [a, b, c, namespaces] = await Promise.all([
      ...targets.map((target) => cluster.read(exactPath(target))),
      cluster.read('/api/v1/namespaces'),
    ]);
    assert(
      [a, b, c].every((object, i) => sameFixture(object, targets[i])),
      'Kind oracle did not return the exact objects',
    );
    assert(b.metadata.uid !== c.metadata.uid, 'Namespace check needs distinct same-named objects');
    assert(
      Object.hasOwn(a.metadata.annotations ?? {}, bodyOnlyField),
      'Kind oracle did not confirm the role’s body-only field',
    );
    console.log(
      `Kind oracle: one ClusterRole and two same-named ServiceAccounts confirmed; ${namespaces.items.length} live namespaces.`,
    );
  }
  browser = await chromium.launch({
    env: privateEnv(work),
    handleSIGINT: false,
    handleSIGTERM: false,
    handleSIGHUP: false,
  });
  console.log(`Real Chromium ${browser.version()}, browser server mode, 1440×900.`);
  assert(!interrupted, 'Interrupted');
  if (foreground) {
    await checkForeground(trial, foreground);
  } else if (mode === '--profiles-only') {
    const copySettings = await copyProfilingSettings(binary, path.join(work, 'seed'));
    for (const kind of ['profile', 'trace']) {
      let pageSize;
      for (const disabled of [false, true]) {
        pageSize = await trial(
          `${kind}-${disabled ? 'disabled' : 'enabled'}`,
          { profile: true, disabled },
          ({ host, page, gates, home, state }) =>
            profileTrial({
              kind,
              disabled,
              pageSize,
              host,
              home,
              gates,
              start: () => measuredStart(page),
              prepareSearch: () => prepareMeasuredSearch(page, disabled),
              coldPath,
              inventoryPath,
              diskSnapshot: () => inventoryDisk(state),
            }),
          copySettings,
        );
      }
    }
  } else {
    await trial('disabled', { disabled: true }, disabled);
    await trial('restricted', { restricted: true }, restricted);
    await trial('catalog-default', { requireDisk: true }, catalogChanges);
    if (mode === '') {
      await trial('enabled-default', { requireDisk: true }, enabled);
      await trial('enabled-no-hot-cache', { requireDisk: true, noHotCache: true }, enabled);
    }
  }
  assert(!interrupted, 'Interrupted');
} finally {
  try {
    await browser?.close();
  } finally {
    try {
      if (cluster) {
        await cluster.close();
        console.log('Isolated Kind fixture deleted.');
      }
    } finally {
      await rm(work, { recursive: true, force: true });
      process.off('SIGINT', interrupt);
      process.off('SIGTERM', interrupt);
    }
  }
}
