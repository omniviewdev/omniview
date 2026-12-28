import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdir, readFile, rename, writeFile } from 'node:fs/promises';
import path from 'node:path';

const plugin = 'github.com/omniviewdev/omniview/backend/pkg/plugin.ServiceWrapper';
const settings = 'github.com/omniviewdev/omniview/backend/pkg/settings.Binding';
const prefix = 'plugin:lagoon/lagoon/';
const day = {
  id: 'day',
  name: 'Lagoon Day',
  scheme: 'light',
  extends: 'builtin:light',
  colors: { 'border-control': '#707070', 'fg-secondary': '#606060', 'error-control': '#8C1625' },
};
const dawn = { ...day, id: 'dawn', name: 'Lagoon Dawn' };
const unreadable = {
  ...day,
  id: 'bad',
  name: 'Lagoon Invalid',
  colors: { ...day.colors, fg: '#FFFFFF', 'bg-window': '#FFFFFF' },
};

/** What the host wrote to the log of a plugin, nothing while it has none. */
const pluginLog = (state, id) =>
  readFile(path.join(state, 'logs', `plugin.${id}.log`), 'utf8').catch(() => '');

/** Exercise changes on existing windows. An archive replacement must not require a new document or a settings commit. */
export async function checkWindowThemes({ base, state, proofs, work, bound, until, fixed }) {
  const commit = async (patch) => {
    const result = await bound(base, settings, 'Commit', { kind: 'host' }, patch);
    assert.ok(result.applied, result.message);
  };
  const active = (page, id) =>
    page.waitForFunction((expected) => document.documentElement.dataset.ovTheme === expected, id);
  const allActive = (id) => Promise.all(proofs.map(({ page }) => active(page, id)));
  const preferences = async () => (await bound(base, settings, 'GetAppearance')).preferences;
  const pack = path.join(work, 'lagoon');
  await mkdir(path.join(pack, 'themes'), { recursive: true });
  const install = async (version, variants) => {
    await writeFile(
      path.join(pack, 'plugin.yaml'),
      `id: lagoon\nname: Lagoon\nversion: ${version}\ncapabilities: [themes]\nthemes:\n  families: [themes/lagoon.theme.json]\n`,
    );
    await writeFile(
      path.join(pack, 'themes/lagoon.theme.json'),
      JSON.stringify({
        schema: 'omniview.theme/v1',
        contract: 3,
        id: 'lagoon',
        name: 'Lagoon',
        variants,
      }),
    );
    const archive = path.join(work, `lagoon-${version}.tar.gz`);
    execFileSync('tar', ['-czf', archive, '-C', pack, 'plugin.yaml', 'themes/lagoon.theme.json'], {
      env: { ...process.env, COPYFILE_DISABLE: '1' },
    });
    await bound(base, plugin, 'InstallPluginFromPath', archive);
  };
  const pickers = await Promise.all(
    proofs.map(async ({ page }) => {
      await page.locator('[data-shell-part="settings"]').click();
      const sheet = page.getByRole('dialog', { name: 'Settings', exact: true });
      await sheet.getByRole('treeitem', { name: 'Appearance', exact: true }).click();
      const choices = sheet.getByRole('radiogroup', { name: 'Theme', exact: true });
      await choices.waitFor();
      return { page, sheet, choices };
    }),
  );
  const [{ choices }] = pickers;
  assert.equal(await choices.getByRole('radio', { name: day.name }).count(), 0);
  await install('1.0.0', [day, dawn, unreadable]);
  await choices.getByRole('radio', { name: day.name, exact: true }).check();
  await until(
    'selected installed variant committed',
    async () => (await preferences()).theme === prefix + 'day',
  );
  await allActive(prefix + 'day');
  await Promise.all(
    pickers.map(({ choices }) =>
      choices.getByRole('radio', { name: day.name, exact: true }).focus(),
    ),
  );
  await until('invalid variant reported to owner log', async () =>
    (await pluginLog(state, 'lagoon')).includes(prefix + 'bad'),
  );
  await install('1.1.0', [dawn]);
  await allActive(prefix + 'dawn');
  await Promise.all(
    pickers.map(async ({ page, sheet, choices }) => {
      const unavailable = choices.getByRole('radio', {
        name: `Unavailable: ${prefix}day`,
        exact: true,
      });
      await unavailable.waitFor();
      assert.equal(await unavailable.isChecked(), true);
      assert.equal(await unavailable.isDisabled(), true);
      assert.equal(
        await choices
          .getByRole('radio', { name: 'Void', exact: true })
          .evaluate((radio) => radio === document.activeElement),
        true,
      );
      await page.keyboard.press('Escape');
      await sheet.waitFor({ state: 'hidden' });
    }),
  );
  assert.equal((await preferences()).theme, prefix + 'day');
  await bound(base, plugin, 'UninstallPlugin', 'lagoon');
  await allActive('light');
  assert.equal((await preferences()).theme, prefix + 'day');
  await install('1.2.0', [day]);
  await allActive(prefix + 'day');

  await commit({
    'appearance.theme': fixed,
    'appearance.themeMode': 'system',
    'appearance.themeLight': prefix + 'day',
    'appearance.themeDark': 'void',
  });
  for (const { name, page } of proofs) {
    for (const [colorScheme, contrast, expected] of [
      ['light', 'no-preference', prefix + 'day'],
      ['dark', 'no-preference', 'void'],
      ['dark', 'more', 'void'],
      ['dark', 'no-preference', 'void'],
    ]) {
      await page.emulateMedia({ colorScheme, contrast });
      await active(page, expected);
    }
    console.log(
      `${name}: live OS scheme and contrast; removed variant → sibling → light default → restored selection`,
    );
  }
  assert.equal((await preferences()).theme, fixed, 'an OS change cannot overwrite fixed selection');
  await commit({
    'appearance.themeMode': 'fixed',
    'appearance.themeLight': 'light',
    'appearance.themeDark': 'void',
  });
  await allActive(fixed);
  await bound(base, plugin, 'UninstallPlugin', 'lagoon');
}

/** Reject both kinds of linked edit, retain live paint, and retract Problems after repair. */
export async function checkLinkedThemeDiagnostics({ state, proofs, family, accepted, until }) {
  const owner = 'signal';
  const save = async (json) => {
    const next = `${family}.diagnostic-next`;
    await writeFile(next, json);
    await rename(next, family);
  };
  const paint = (page) =>
    page
      .locator('html')
      .evaluate((root) => [
        root.dataset.ovTheme,
        root.dataset.ovThemeRevision,
        getComputedStyle(root).getPropertyValue('--ov-graph-edge').trim(),
      ]);
  const surfaces = await Promise.all(
    proofs.map(async ({ name, page }) => {
      const panel = page.getByRole('button', { name: 'Panel', exact: true });
      const tools = page.getByRole('tablist', { name: 'Panel tools' });
      const wasOpen = await tools.isVisible();
      if (!wasOpen) await panel.click();
      const previous = await tools.getByRole('tab', { selected: true }).getAttribute('data-tab-id');
      await tools.locator('[data-tab-id="problems"]').click();
      const rows = page
        .getByRole('region', { name: 'Problems', exact: true })
        .first()
        .getByRole('row');
      const themeRows = rows.filter({ hasText: 'Theme error' }).filter({ hasText: 'Signal' });
      return { name, page, panel, tools, wasOpen, previous, themeRows, current: await paint(page) };
    }),
  );
  const repaired = `${JSON.stringify(accepted, null, 2)}\n`;
  const expectRefusal = async (message, logged) => {
    await Promise.all(
      surfaces.map(async ({ name, page, themeRows, current }) => {
        await themeRows.filter({ hasText: message }).waitFor({ timeout: 5000 });
        assert.deepEqual(await paint(page), current, `${name}: keep the last admitted palette`);
      }),
    );
    await until('linked theme refusal reached the plugin log', async () =>
      (await pluginLog(state, owner)).includes(logged),
    );
  };
  const repair = async () => {
    await save(repaired);
    await Promise.all(
      surfaces.map(({ themeRows }) => themeRows.waitFor({ state: 'detached', timeout: 5000 })),
    );
  };
  try {
    await save('{"schema":');
    await expectRefusal('themes/signal.theme.json', 'Linked theme update rejected:');
    await repair(); // Identical accepted bytes: no change to the catalog is required to clear Problems.
    const invalid = structuredClone(accepted);
    Object.assign(invalid.variants[0].colors, {
      fg: '#FFFFFF',
      'bg-island': '#FFFFFF',
      'graph-edge': '#010203',
    });
    await save(JSON.stringify(invalid));
    await expectRefusal('contrast_failed (fg/bg-island)', 'Theme variant refused:');
    await repair();
    for (const { name } of surfaces)
      console.log(
        `${name}: linked JSON and contrast errors in Problems and plugin log; repair cleared Problems`,
      );
  } finally {
    await save(repaired);
    await Promise.all(
      surfaces.map(async ({ panel, tools, wasOpen, previous }) => {
        if (!wasOpen) await panel.click();
        else if (previous && previous !== 'problems')
          await tools.locator(`[data-tab-id="${previous}"]`).click();
      }),
    );
  }
}
