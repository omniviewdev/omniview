// Run against the pinned plugin, the Pods cluster fixture, and an isolated host.sh profile.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { DETAIL_DEPLOYMENT, deploymentHref, expectedDeployment, linkTo } from './detail.mjs';
import { assertObservedResolution, until, WAIT } from './estate-inventory.lib.mjs';
import { LANDING_TAB } from './landing.mjs';
import {
  expectedLane,
  kubectl,
  launchBrowser,
  openConnection,
  openPluginPage,
  openWindow,
} from './parity.mjs';

const { OMNIVIEW_CHECK_BASE_URL: baseURL, OMNIVIEW_CHECK_KUBECONFIG: kubeconfig } = process.env;
assert(
  baseURL && kubeconfig,
  'Set OMNIVIEW_CHECK_BASE_URL and OMNIVIEW_CHECK_KUBECONFIG for the isolated test host',
);
const target = { ...DETAIL_DEPLOYMENT, kind: 'Deployment', type: 'k8s:apps/deployments' };
const chord = process.platform === 'darwin' ? 'Meta+k' : 'Control+k';
const pageSlot = (page, id) => page.locator(`[data-page-slot][data-tab-id=${JSON.stringify(id)}]`);

async function openResource(page, { context, id }, uid) {
  await page.keyboard.press(chord);
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('tab', { name: 'Go to', exact: true }).click();
  await dialog
    .getByRole('combobox')
    .fill(`${target.name} kind:${target.kind} scope:${target.namespace}`);
  const result = dialog.getByRole('option', {
    name: `Resource: ${target.name}, ${target.kind}, ${target.namespace}, ${context}`,
    exact: true,
  });
  await result.waitFor().catch(async (cause) => {
    throw new Error(
      `Missing RESOURCE result for ${context}/${target.namespace}/${target.name}:\n${await dialog.ariaSnapshot()}`,
      { cause },
    );
  });
  const [reply] = await Promise.all([
    page.waitForResponse((response) => {
      const request = response.request();
      return (
        new URL(response.url()).pathname === '/wails/runtime' &&
        request.method() === 'POST' &&
        request.postDataJSON()?.args?.methodName?.endsWith('.ResolveObservedResource')
      );
    }),
    result.click(),
  ]);
  assert(reply.ok(), `Deployment resolution returned HTTP ${reply.status()}`);
  assertObservedResolution(await reply.json(), { connection: id, target, uid });
  const refused = dialog.getByText('No detail page is available for this resource.', {
    exact: true,
  });
  await until(async () => {
    assert(!(await refused.isVisible()), 'The verified Deployment has no native detail route');
    return !(await dialog.isVisible());
  }, 'Deployment palette dismissal');
}

async function checkRendered(page, strip, context, deployment) {
  const tab = strip.getByRole('tab', { selected: true, name: `${target.name} · ${target.kind}` });
  await tab.waitFor();
  const id = await tab.getAttribute('data-tab-id');
  assert(id, 'Selected Deployment must have a shell tab ID');
  const view = pageSlot(page, id).locator('[data-page-layer=shown]');
  const header = view.locator('[data-detail-part=header]');
  await header.getByRole('heading', { level: 1, name: target.name, exact: true }).waitFor();
  const facts = header.locator('[data-ov-fact]');
  await facts.getByText(target.kind, { exact: true }).waitFor();
  await facts.getByText(target.namespace, { exact: true }).waitFor();
  await page.locator('[data-shell-part=lane]').getByText(context, { exact: true }).waitFor();

  const overview = view.getByRole('tab', { name: 'Overview', exact: true });
  await overview.click();
  const { strategy, revision, history } = expectedDeployment(deployment);
  for (const [label, value] of [
    ['Strategy', strategy],
    ['Revision', revision],
    ['Revision history', history],
  ]) {
    assert(value, `Kind fixture has no ${label}`);
    const row = view
      .locator('[data-detail-section=details] [data-ov-part=row]')
      .filter({ has: page.getByText(label, { exact: true }) });
    await row.getByText(value, { exact: true }).waitFor();
  }

  // Read the UID from the loaded native page too, not only from the palette's exact Get.
  await view.getByRole('tab', { name: 'Editor', exact: true }).click();
  await view
    .locator('.monaco-editor .view-lines')
    .getByText(`uid: ${deployment.metadata.uid}`, { exact: true })
    .waitFor();
  return { id, tab };
}

test('a Deployment RESOURCE result opens the row’s native object and reuses an open tab', async (t) => {
  const deployment = JSON.parse(
    await kubectl(kubeconfig, [
      'get',
      'deployment',
      target.name,
      '-n',
      target.namespace,
      '-o',
      'json',
    ]),
  );
  const uid = deployment.metadata.uid;
  assert(uid, 'Kind fixture must have a Deployment UID');

  const browser = await launchBrowser();
  t.after(() => browser.close());
  const page = await openWindow(browser, baseURL);
  page.setDefaultTimeout(WAIT);
  assert(await openConnection(page, kubeconfig), 'Kubernetes plugin is missing from the host');
  const connection = await expectedLane({ baseURL, kubeconfig });
  assert(connection.id, `Kubernetes has no connection for ${connection.context}`);

  const strip = page.getByRole('tablist', { name: 'Open tabs' });
  const landing = strip.getByRole('tab', { name: LANDING_TAB, exact: true });
  const tabs = strip.getByRole('tab');
  async function selectLanding() {
    await landing.click();
    await strip.getByRole('tab', { name: LANDING_TAB, exact: true, selected: true }).waitFor();
  }
  const tree = page.getByRole('navigation', { name: 'Kubernetes resources' });
  const workloads = tree.getByRole('treeitem', { name: 'Workloads', exact: true });
  if ((await workloads.getAttribute('aria-expanded')) === 'false') await workloads.click();
  await tree.getByRole('treeitem', { name: /^Deployments/ }).click();
  const link = page.locator('[data-page-slot]:visible').locator(linkTo(deploymentHref(target)));
  const href = await link.getAttribute('href');
  assert.equal(
    new URL(href.slice(1), baseURL).searchParams.get('connection'),
    connection.id,
    'Row link uses the wrong connection',
  );
  await link.click();
  const original = await checkRendered(page, strip, connection.context, deployment);
  // A link turns the tab it is in into its page, the landing's too (#2148): a landing beside the detail is opened from Home.
  await page.getByRole('button', { name: 'Home', exact: true }).click();
  assert(await openPluginPage(page), 'Home has no row for the plugin');
  await strip.getByRole('tab', { name: LANDING_TAB, exact: true, selected: true }).waitFor();
  const tabCount = await tabs.count();

  // Start from the unscoped landing so the result names its connection and the existing tab is not selected.
  await selectLanding();
  await openResource(page, connection, uid);
  const reused = await checkRendered(page, strip, connection.context, deployment);
  assert.equal(reused.id, original.id, 'Palette did not select the row’s existing detail tab');
  assert.equal(await tabs.count(), tabCount, 'Palette duplicated the open tab');
  t.diagnostic('Already open: reused the row’s tab and rendered its Kind UID.');

  await reused.tab.press('Delete');
  await pageSlot(page, original.id).waitFor({ state: 'detached' });
  await selectLanding();
  assert.equal(
    await tabs.count(),
    tabCount - 1,
    'The Deployment tab was not closed before the second selection',
  );
  await openResource(page, connection, uid);
  await checkRendered(page, strip, connection.context, deployment);
  assert.equal(await tabs.count(), tabCount, 'Palette did not open exactly one new detail tab');
  t.diagnostic(
    'Closed: opened a new native detail with the row’s namespace, connection, and Kind UID.',
  );
});
