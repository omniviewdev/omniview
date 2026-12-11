// Run against a throwaway profile started by host.sh. Reads only; no cluster mutations.
import assert from 'node:assert/strict';
import { launchBrowser, openConnection, openFromLanding, openWindow } from './parity.mjs';

const { OMNIVIEW_CHECK_BASE_URL: url, OMNIVIEW_CHECK_KUBECONFIG: kubeconfig } = process.env;
assert(url && kubeconfig, 'Set OMNIVIEW_CHECK_BASE_URL and OMNIVIEW_CHECK_KUBECONFIG for the isolated test host');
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
    throw new Error(`ClusterRoles unavailable in the resource tree:\n${await tree.ariaSnapshot()}`, { cause: error });
  }
  await page.getByRole('region', { name: /^Cluster ?Roles$/i }).locator('tbody:not([aria-hidden=true]) tr:not([data-ov-placeholder]) td').first().waitFor();
  await tree.getByRole('treeitem', { name: 'Overview', exact: true }).click();
}

async function searchFromOverview(page) {
  await observeRoles(page);
  await page.keyboard.press(chord);
  const input = page.getByRole('dialog').getByRole('combobox');
  for (const query of [name, 'certifciate controller']) {
    await input.evaluate((element) => element.addEventListener('input', () => performance.mark('observed-input'), { once: true }));
    await input.fill(query);
    const hit = page.getByRole('option').filter({ hasText: name }).first();
    await hit.waitFor({ timeout: 5000 });
    await page.waitForFunction((wanted) => {
      const id = document.querySelector('dialog input[role="combobox"]')?.getAttribute('aria-activedescendant');
      const selected = id && document.getElementById(id);
      return selected && selected.getAttribute('aria-disabled') !== 'true' && selected.textContent.includes(wanted);
    }, name, { timeout: 5000 });
    const elapsed = await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => {
      resolve(Math.round(performance.now() - performance.getEntriesByName('observed-input').at(-1).startTime));
    })));
    console.log(`${query}: ${await hit.innerText()} (${elapsed} ms, input to observed frame including probe overhead)`);
  }
  await input.press('Enter');
  await page.getByRole('dialog').waitFor({ state: 'hidden' });
  await page.getByText('Read-only identity. Verified when opened.').waitFor();
  await page.getByText(name, { exact: true }).first().waitFor();
  console.log('Exact and transposed queries selected the expected name; activation displayed its identity.');
}

async function verifyConnectionIsolation(page, peerName) {
  const landing = page.getByRole('tablist', { name: 'Open tabs' }).getByRole('tab', { name: /^Kubernetes(?:,|$)/ });
  const input = page.getByRole('dialog').getByRole('combobox');
  const copies = page.getByRole('option').filter({ hasText: name }).filter({ hasText: /clusterrole/i });
  const peer = copies.filter({ hasText: peerName });

  await landing.click();
  await openFromLanding(page, peerName);
  await observeRoles(page);
  await page.keyboard.press(chord);
  await input.fill(name);
  await peer.waitFor();
  assert.equal(await copies.count(), 1, 'connection chip admitted a foreign result');

  await input.fill('');
  await input.press('Backspace');
  await input.press('Backspace');
  await input.fill(name);
  await copies.nth(1).waitFor();
  assert.equal(await copies.count(), 2, 'unscoped search must preserve both connection identities');
  assert((await copies.first().innerText()).includes(peerName), 'global exact-name ties must prefer the active connection');
  await peer.click();
  await page.getByRole('dialog').waitFor({ state: 'hidden' });
  await page.getByText('Read-only identity. Verified when opened.').waitFor();
  await page.locator('[data-ov-part=value]:visible').filter({ hasText: peerName }).first().waitFor();
  console.log('Two observed connections: scoped search returned one copy, global search returned both, and the selected connection opened.');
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
