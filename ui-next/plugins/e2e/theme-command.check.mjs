import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { setTimeout as delay } from 'node:timers/promises';

const settings = 'github.com/omniviewdev/omniview/backend/pkg/settings.Binding';
const themes = 'github.com/omniviewdev/omniview/backend/pkg/plugin.ThemeService';
const signal = 'plugin:signal/signal/night';

function methodId(name) {
  let hash = 0x811c9dc5;
  for (const byte of Buffer.from(name)) hash = Math.imul(hash ^ byte, 0x01000193) >>> 0;
  return hash;
}

const observed = [
  `${settings}.Commit`,
  `${themes}.ConfirmThemeAppearance`,
  `${themes}.SetCompiledCache`,
  `${themes}.DropCompiledCache`,
];
const methodNames = new Map(observed.map((name) => [methodId(name), name]));

/** Runs on a booted real shell with Signal installed and selected in fixed mode. */
export async function checkThemeCommand(page) {
  const runtime = new URL('/wails/runtime', page.url());
  const bound = async (methodName, ...args) => {
    const response = await fetch(runtime, {
      method: 'POST',
      headers: { 'content-type': 'application/json', 'x-wails-client-id': 'theme-command-check' },
      body: JSON.stringify({
        object: 0,
        method: 0,
        args: { 'call-id': randomUUID(), methodName, args },
      }),
      signal: AbortSignal.timeout(5000),
    });
    const text = await response.text();
    assert.equal(response.status, 200, `${methodName}: ${text}`);
    return JSON.parse(text);
  };
  const saved = () => bound(`${settings}.GetAppearance`);
  const cache = (id) =>
    bound(`${themes}.GetCompiledCache`, {
      id,
      scheme: '',
      highContrast: false,
      epoch: 0,
      generation: 0,
    });
  const save = async (patch) => {
    const answer = await bound(`${settings}.Commit`, { kind: 'host' }, patch);
    assert.equal(answer.applied, true, answer.message);
  };
  const original = await saved();
  assert.equal(original.preferences.theme, signal);
  assert.equal(original.preferences.themeMode, 'fixed');
  // The previous proof may just have restored Signal. Wait for its committed cache, not a stale record from another selection.
  const deadline = performance.now() + 5000;
  let initialCache = await cache(signal);
  while (initialCache?.themeId !== signal && performance.now() < deadline) {
    await delay(40);
    initialCache = await cache(signal);
  }
  assert.equal(initialCache?.themeId, signal);
  const committedDensity = original.preferences.density;
  const externalDensity = committedDensity === 'compact' ? 'comfortable' : 'compact';
  const paint = async (id) => {
    await page.waitForFunction((theme) => document.documentElement.dataset.ovTheme === theme, id, {
      timeout: 5000,
    });
    return page
      .locator('html')
      .evaluate((root) => getComputedStyle(root).getPropertyValue('--ov-graph-edge').trim());
  };
  const signalPaint = await paint(signal);
  assert.equal(
    signalPaint,
    initialCache.colors['graph-edge'],
    'the installed palette must supply the paint',
  );
  const search = page.getByRole('button', { name: 'Search', exact: true });
  const picker = page.getByRole('dialog', { name: 'Change theme', exact: true });
  const option = (name) => picker.getByRole('option', { name });
  const open = async () => {
    await search.click();
    const commands = page.getByRole('dialog', { name: 'Search', exact: true });
    await commands.getByRole('combobox').fill('Change theme');
    await commands
      .getByRole('option', { name: 'Command: Change theme, Window', exact: true })
      .waitFor();
    await page.keyboard.press('Enter');
    await picker.waitFor();
    assert.ok(
      await picker
        .getByRole('combobox', { name: 'Search themes' })
        .evaluate((input) => input === document.activeElement),
    );
  };
  const calls = [];
  const observe = (request) => {
    if (request.url() !== runtime.href || request.method() !== 'POST') return;
    const call = request.postDataJSON()?.args;
    const method = methodNames.get(call?.methodID) ?? call?.methodName;
    if (observed.includes(method)) calls.push({ method, args: call.args });
  };
  const commits = () => calls.filter((call) => call.method === `${settings}.Commit`);
  const callsFor = (id) => calls.filter(({ args }) => args?.[0] === id || args?.[0]?.id === id);
  let evidence;
  page.on('request', observe);
  try {
    await open();
    assert.equal(await option(/^Theme: Signal Night,/).getAttribute('aria-selected'), 'true');
    await page.keyboard.press('Home');
    const voidPaint = await paint('void');
    assert.equal(await option(/^Theme: Void,/).getAttribute('aria-selected'), 'true');
    await option(/^Theme: Light,/).hover();
    const lightPaint = await paint('light');
    assert.equal(await option(/^Theme: Light,/).getAttribute('aria-selected'), 'true');
    assert.notEqual(voidPaint, lightPaint);
    assert.notEqual(voidPaint, signalPaint);
    assert.notEqual(lightPaint, signalPaint);
    assert.deepEqual(
      await saved(),
      original,
      'hover and keyboard must not write appearance settings',
    );
    assert.deepEqual(
      await cache(signal),
      initialCache,
      'highlighting a theme must not replace the committed cache',
    );

    await save({ 'appearance.theme': 'obsidian', 'appearance.density': externalDensity });
    await page.waitForFunction(
      (density) => document.documentElement.dataset.ovDensity === density,
      externalDensity,
      { timeout: 5000 },
    );
    assert.equal(
      await paint('light'),
      lightPaint,
      'a later committed snapshot must not overwrite the draft',
    );
    await page.keyboard.press('Escape');
    await picker.waitFor({ state: 'detached' });
    await paint('obsidian');
    assert.equal(
      (await saved()).preferences.theme,
      'obsidian',
      'Escape must restore the latest committed selection',
    );
    assert.ok(await search.evaluate((button) => button === document.activeElement));

    await open();
    await page.keyboard.press('Home');
    assert.equal(await paint('void'), voidPaint);
    await page.mouse.click(8, 8);
    await picker.waitFor({ state: 'detached' });
    await paint('obsidian');
    assert.deepEqual(commits(), []);
    assert.deepEqual(callsFor('void'), []);
    assert.deepEqual(callsFor('light'), []);

    await open();
    const draftStart = calls.length;
    await picker.getByRole('combobox').fill('Signal Night');
    assert.equal(await paint(signal), signalPaint);
    assert.equal((await saved()).preferences.theme, 'obsidian');
    assert.equal(
      await cache(signal),
      null,
      'previewing installed paint must not create a boot cache',
    );
    assert.deepEqual(
      calls
        .slice(draftStart)
        .filter(({ args }) => args?.[0] === signal || args?.[0]?.id === signal),
      [],
    );
    await option(/^Theme: Signal Night,/).click();
    await picker.waitFor({ state: 'detached' });
    assert.equal(await paint(signal), signalPaint);
    assert.deepEqual(
      commits().map((call) => call.args),
      [[{ kind: 'host' }, { 'appearance.theme': signal }]],
    );
    const confirmed = await saved();
    assert.equal(confirmed.preferences.theme, signal);
    assert.equal(confirmed.preferences.themeMode, 'fixed');
    assert.equal(
      confirmed.preferences.density,
      externalDensity,
      'committing the theme must preserve the newer density',
    );
    evidence = {
      keyboard: voidPaint,
      pointer: lightPaint,
      committed: signalPaint,
      restored: 'obsidian',
      settingsCommits: 1,
    };
  } finally {
    page.off('request', observe);
    await save({
      'appearance.theme': signal,
      'appearance.themeMode': 'fixed',
      'appearance.density': committedDensity,
    });
    await paint(signal);
    await page.waitForFunction(
      (density) => document.documentElement.dataset.ovDensity === density,
      committedDensity,
      { timeout: 5000 },
    );
  }
  console.log(
    JSON.stringify({
      engine: page.context().browser()?.browserType().name(),
      themeCommand: evidence,
    }),
  );
}
