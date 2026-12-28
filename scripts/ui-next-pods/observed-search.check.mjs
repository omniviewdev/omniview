// Run against a throwaway profile started by host.sh. Reads only; no cluster mutations.
import assert from 'node:assert/strict';
import { launchBrowser, openConnection, openFromLanding, openWindow } from './parity.mjs';

const { OMNIVIEW_CHECK_BASE_URL: url, OMNIVIEW_CHECK_KUBECONFIG: kubeconfig } = process.env;
assert(
  url && kubeconfig,
  'Set OMNIVIEW_CHECK_BASE_URL and OMNIVIEW_CHECK_KUBECONFIG for the isolated test host',
);
const name = 'system:controller:certificate-controller';
const second = process.env.OMNIVIEW_CHECK_SECOND_CONTEXT;
const chord = process.platform === 'darwin' ? 'Meta+k' : 'Control+k';

async function observeRoles(page) {
  const tree = page.getByRole('navigation', { name: 'Kubernetes resources' });
  const roles = tree.getByRole('treeitem', { name: /^Cluster ?Roles(?: |$)/i });
  const access = tree.getByRole('treeitem', { name: 'Access control', exact: true });
  await access.waitFor();
  if ((await access.getAttribute('aria-expanded')) === 'false') await access.click();
  try {
    await roles.click({ timeout: 8000 });
  } catch (error) {
    throw new Error(
      `ClusterRoles unavailable in the resource tree:\n${await tree.ariaSnapshot()}`,
      { cause: error },
    );
  }
  await page
    .getByRole('region', { name: /^Cluster ?Roles$/i })
    .locator('tbody:not([aria-hidden=true]) tr:not([data-ov-placeholder]) td')
    .first()
    .waitFor();
  const href = await page.getByRole('link', { name, exact: true }).getAttribute('href');
  assert(href?.startsWith('#/'), 'role list must declare a native detail destination');
  await tree.getByRole('treeitem', { name: 'Overview', exact: true }).click();
  return href;
}

async function verifyNativeRole(page, href) {
  await page.getByRole('dialog').waitFor({ state: 'hidden' });
  const route = new URL(href.slice(1), page.url());
  assert.equal(route.pathname, '/kubernetes/clusterrole');
  await page
    .getByRole('tab', { name: 'Permissions' })
    .waitFor({ timeout: 8000 })
    .catch(async (cause) => {
      throw new Error(
        `Expected native route ${href}; browser ${page.url()}\n${await page.locator('body').ariaSnapshot()}`,
        { cause },
      );
    });
  await page
    .getByRole('tablist', { name: 'Open tabs' })
    .getByRole('tab', { selected: true })
    .filter({ hasText: name })
    .waitFor();
  const permissions = page.getByRole('tab', { name: 'Permissions' });
  await permissions.click();
  await page
    .getByRole('tab', { name: 'Permissions', selected: true })
    .waitFor({ timeout: 5000 })
    .catch(async (cause) => {
      throw new Error(
        `Native Permissions tab did not open:\n${await page.locator('body').ariaSnapshot()}`,
        { cause },
      );
    });
}

async function searchFromOverview(page) {
  const href = await observeRoles(page);
  await page.keyboard.press(chord);
  const input = page.getByRole('dialog').getByRole('combobox');
  for (const query of [name, 'certifciate controller']) {
    await input.evaluate((element) =>
      element.addEventListener('input', () => performance.mark('observed-input'), { once: true }),
    );
    await input.fill(query);
    await page.locator('dialog [role="listbox"][aria-busy="false"]').waitFor({ timeout: 5000 });
    const hit = page.getByRole('option').filter({ hasText: name }).first();
    await hit.waitFor({ timeout: 5000 });
    await page.waitForFunction(
      (wanted) => {
        const id = document
          .querySelector('dialog input[role="combobox"]')
          ?.getAttribute('aria-activedescendant');
        const selected = id && document.getElementById(id);
        return (
          selected &&
          selected.getAttribute('aria-disabled') !== 'true' &&
          selected.textContent.includes(wanted)
        );
      },
      name,
      { timeout: 5000 },
    );
    assert.equal(
      await hit.getAttribute('id'),
      await page.getByRole('option').first().getAttribute('id'),
      'best match must be the first visible result',
    );
    const elapsed = await page.evaluate(
      () =>
        new Promise((resolve) =>
          requestAnimationFrame(() => {
            resolve(
              Math.round(
                performance.now() - performance.getEntriesByName('observed-input').at(-1).startTime,
              ),
            );
          }),
        ),
    );
    console.log(
      `${query}: ${await hit.innerText()} (${elapsed} ms, input to observed frame including probe overhead)`,
    );
  }
  await input.press('Enter');
  await verifyNativeRole(page, href);
  console.log('Enter opened the native ClusterRole page and its Permissions tab.');
}

async function verifyConnectionIsolation(page, peerName) {
  const landing = page
    .getByRole('tablist', { name: 'Open tabs' })
    .getByRole('tab', { name: /^Kubernetes(?:,|$)/ });
  const input = page.getByRole('dialog').getByRole('combobox');
  const copies = page.locator('[role="option"][data-kind="resource"]').filter({ hasText: name });
  const inputReady = page.locator('dialog [role="listbox"][aria-busy="false"]');

  await landing.click();
  await openFromLanding(page, peerName);
  const href = await observeRoles(page);
  await page.keyboard.press(chord);
  await input.fill(name);
  await inputReady.waitFor();
  await copies.first().waitFor();
  assert.equal(await copies.count(), 1, 'connection chip admitted a foreign result');
  const scopedRow = await copies.first().getAttribute('data-palette-row');
  assert(scopedRow, 'scoped hit must identify the resource');

  await input.fill('');
  await input.press('Backspace');
  await input.press('Backspace');
  await input.fill(name);
  await copies.nth(1).waitFor();
  assert.equal(await copies.count(), 2, 'unscoped search must preserve both connection identities');
  const peer = copies.filter({ hasText: peerName });
  assert.equal(await peer.count(), 1, 'global search must name the peer connection');
  assert.equal(
    await peer.getAttribute('data-palette-row'),
    scopedRow,
    'connection chip must select that peer’s resource',
  );
  assert(
    (await copies.first().innerText()).includes(peerName),
    'global exact-name ties must prefer the active connection',
  );
  await input.press('Enter');
  await verifyNativeRole(page, href);
  await page.locator('[data-shell-part=lane]').getByText(peerName, { exact: true }).waitFor();
  console.log(
    'Scoped search returned one role. Global search returned both and opened the active connection’s native role page.',
  );
}

const browser = await launchBrowser();
try {
  const page = await openWindow(browser, url, { viewport: { width: 1440, height: 900 } });
  assert(await openConnection(page, kubeconfig), 'Kubernetes plugin unavailable');
  await searchFromOverview(page);
  if (second) {
    await verifyConnectionIsolation(page, second);
  }
} finally {
  await browser.close();
}
