import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';

const service = 'github.com/omniviewdev/omniview/backend/pkg/settings.Binding';
const signal = 'plugin:signal/signal/night';
const missing = 'plugin:picker-absent/palette/night';
const builtInIds = [
  'void',
  'dark',
  'light',
  'obsidian',
  'carbon',
  'solarized-dark',
  'solarized-light',
  'high-contrast-dark',
  'high-contrast-light',
];

async function settings(page, base, method, ...args) {
  const response = await page.request.post(`${base}/wails/runtime`, {
    headers: { 'x-wails-client-id': 'theme-appearance-check' },
    data: {
      object: 0,
      method: 0,
      args: { 'call-id': randomUUID(), methodName: `${service}.${method}`, args },
    },
    timeout: 5000,
  });
  const body = await response.text();
  assert.equal(response.status(), 200, `${method}: ${body}`);
  return JSON.parse(body);
}

/** Run on a fresh page of the isolated real server with Signal installed. */
export async function checkAppearancePicker(page, base) {
  const { preferences: previous } = await settings(page, base, 'GetAppearance');
  const gear = page.getByRole('button', { name: 'Settings', exact: true });
  const dialog = page.getByRole('dialog', { name: 'Settings', exact: true });
  const choice = (name) => dialog.getByRole('radiogroup', { name, exact: true });
  const radio = (group, name) => group.getByRole('radio', { name, exact: true });
  const mode = choice('Theme mode');
  const fixed = choice('Theme');
  const dark = choice('Dark theme');
  const light = choice('Light theme');
  const builtIn = fixed.getByRole('group', { name: 'Built in', exact: true });
  const installed = fixed.getByRole('group', { name: 'Installed', exact: true });
  const signalFamily = installed.getByRole('group', { name: 'Signal', exact: true });
  const signalChoice = radio(signalFamily, 'Signal Night');

  try {
    await page.emulateMedia({ colorScheme: 'dark', contrast: 'no-preference' });
    await page.goto(base);
    await gear.click({ timeout: 5000 });
    await dialog
      .getByRole('treeitem', { name: 'Appearance', exact: true })
      .click({ timeout: 5000 });
    const fixedMode = radio(mode, 'Fixed');
    if (previous.themeMode !== 'fixed') await fixedMode.press('Space', { timeout: 5000 });
    await signalChoice.waitFor({ timeout: 5000 });

    const fixedTree = await fixed.ariaSnapshot({ timeout: 5000 });
    assert.match(fixedTree, /radiogroup "Theme"/);
    assert.match(
      fixedTree,
      /group "Built in"[\s\S]*group "Installed"[\s\S]*group "Signal"[\s\S]*radio "Signal Night"/,
    );
    assert.doesNotMatch(fixedTree, /group "Yours"/);
    assert.deepEqual(
      await builtIn.getByRole('radio').evaluateAll((inputs) => inputs.map((input) => input.value)),
      builtInIds,
    );

    if (!(await signalChoice.isChecked())) await signalChoice.click({ timeout: 5000 });
    await page
      .locator(`html[data-ov-theme="${signal}"]`)
      .waitFor({ state: 'attached', timeout: 5000 });
    await fixedMode.focus();
    await page.keyboard.press('Tab');
    assert.equal(await signalChoice.evaluate((input) => input === document.activeElement), true);
    await page.keyboard.press('Home');
    await page.locator('html[data-ov-theme="void"]').waitFor({ state: 'attached', timeout: 5000 });
    assert.equal(
      await radio(builtIn, 'Void').evaluate((input) => input === document.activeElement),
      true,
    );
    const signalPaint = await signalFamily
      .locator(`[data-ov-theme="${signal}"]`)
      .evaluate((strip) =>
        Array.from(strip.children, (swatch) => getComputedStyle(swatch).backgroundColor),
      );
    assert.equal(signalPaint.length, 5);
    assert.equal(
      signalPaint.at(-1),
      'rgb(135, 213, 162)',
      'Signal swatch must show its own healthy color while Void is active',
    );

    await page.keyboard.press('ArrowRight');
    await page.locator('html[data-ov-theme="dark"]').waitFor({ state: 'attached', timeout: 5000 });
    assert.deepEqual(
      await radio(builtIn, 'Dark').evaluate((input) => [
        input.checked,
        input === document.activeElement,
        getComputedStyle(input.closest('label')).outlineStyle,
      ]),
      [true, true, 'solid'],
    );
    await signalChoice.press('Space', { timeout: 5000 });
    await page
      .locator(`html[data-ov-theme="${signal}"]`)
      .waitFor({ state: 'attached', timeout: 5000 });
    const checkedTree = await signalFamily.ariaSnapshot({ timeout: 5000 });
    assert.match(checkedTree, /radio "Signal Night" \[checked\]/);
    assert.equal(
      await signalChoice.evaluate((input) => getComputedStyle(input.closest('label')).outlineStyle),
      'solid',
    );

    await radio(mode, 'Follow System').press('Space', { timeout: 5000 });
    await dark.waitFor({ timeout: 5000 });
    await light.waitFor({ timeout: 5000 });
    assert.equal(await fixed.count(), 0);
    assert.equal(await radio(light, 'Signal Night').count(), 0);
    assert.equal(await radio(dark, 'Solarized Light').count(), 0);
    await radio(dark, 'Signal Night').press('Space', { timeout: 5000 });
    await page
      .locator(`html[data-ov-theme="${signal}"]`)
      .waitFor({ state: 'attached', timeout: 5000 });
    await radio(light, 'Solarized Light').press('Space', { timeout: 5000 });
    await page.emulateMedia({ colorScheme: 'light' });
    await page
      .locator('html[data-ov-theme="solarized-light"]')
      .waitFor({ state: 'attached', timeout: 5000 });
    const { preferences } = await settings(page, base, 'GetAppearance');
    assert.deepEqual(
      [preferences.theme, preferences.themeMode, preferences.themeDark, preferences.themeLight],
      [signal, 'system', signal, 'solarized-light'],
    );

    await fixedMode.press('Space', { timeout: 5000 });
    await page
      .locator(`html[data-ov-theme="${signal}"]`)
      .waitFor({ state: 'attached', timeout: 5000 });
    // Seed a saved ID with no installed family, then replace it through the picker.
    const seeded = await settings(
      page,
      base,
      'Commit',
      { kind: 'host' },
      { 'appearance.theme': missing },
    );
    assert.equal(seeded.applied, true, seeded.message);
    const unavailable = radio(fixed, `Unavailable: ${missing}`);
    await unavailable.waitFor({ timeout: 5000 });
    const unavailableTree = await unavailable.ariaSnapshot({ timeout: 5000 });
    assert.match(unavailableTree, /radio "Unavailable: [^"]+"[^\n]*\[checked\]/);
    assert.match(unavailableTree, /\[disabled\]/);
    await radio(builtIn, 'Void').press('Space', { timeout: 5000 });
    await unavailable.waitFor({ state: 'detached', timeout: 5000 });

    console.log(
      JSON.stringify({
        engine: page.context().browser()?.browserType().name(),
        appearancePicker: { builtIn: builtInIds.length, signalPaint, checkedTree, unavailableTree },
      }),
    );
  } finally {
    try {
      const restored = await settings(
        page,
        base,
        'Commit',
        { kind: 'host' },
        {
          'appearance.theme': previous.theme,
          'appearance.themeMode': previous.themeMode,
          'appearance.themeDark': previous.themeDark,
          'appearance.themeLight': previous.themeLight,
        },
      );
      assert.equal(restored.applied, true, restored.message);
    } finally {
      await page.emulateMedia({ colorScheme: null, contrast: null });
      if (await dialog.isVisible()) {
        await dialog.getByRole('button', { name: 'Close', exact: true }).click({ timeout: 5000 });
        await dialog.waitFor({ state: 'hidden', timeout: 5000 });
      }
    }
  }
}
