// Run against the built ui-next server. --install-export DIR consumes an actual desktop/host export.
// --source-paint FILE optionally compares the recipient's admitted paint with the native producer's theme-paint-cache.json.
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import {
  mkdir,
  mkdtemp,
  readFile,
  readdir,
  realpath,
  rename,
  rm,
  stat,
  writeFile,
} from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseArgs } from 'node:util';
import { chromium, webkit } from 'playwright';
import { parse as parseYaml } from 'yaml';
import { bound, channel, paintedPixels, root, startThemeHost, until } from './theme-host.mjs';

const { values } = parseArgs({
  options: {
    engine: { type: 'string' },
    'install-export': { type: 'string' },
    'source-paint': { type: 'string' },
  },
});
assert.ok(
  values.engine === undefined || ['chromium', 'webkit'].includes(values.engine),
  'Use --engine chromium or --engine webkit',
);
assert.ok(
  !values['source-paint'] || values['install-export'],
  '--source-paint requires --install-export',
);
const plugin = 'github.com/omniviewdev/omniview/backend/pkg/plugin.ServiceWrapper';
const settings = 'github.com/omniviewdev/omniview/backend/pkg/settings.Binding';
const themes = 'github.com/omniviewdev/omniview/backend/pkg/plugin.ThemeService';
const fjord = fileURLToPath(new URL('../fixture/fjord-theme/', import.meta.url));
const parentFile = 'themes/fjord.theme.json';
const parentID = 'plugin:fjord/fjord/dusk';
const accent = '#4E5D8D';
const firstSwatch = '#83C0EA';
const swatch = '#9BCBFA';
const paletteKey = 'gleam';
const familyName = 'Tideglass';
const renamedFamily = 'Tideglass Studio';
const work = await realpath(await mkdtemp(path.join(tmpdir(), 'ov-theme-author-')));
const artifacts = path.join(root, '.local', 't5-proof', 'screenshots', path.basename(work));

async function record(engine, name, proof) {
  const evidence = { engine, ...proof, screenshots: artifacts };
  await writeFile(
    path.join(artifacts, `${engine}-${name}.json`),
    `${JSON.stringify(evidence, null, 2)}\n`,
  );
  console.log(JSON.stringify(evidence));
}

function pack(folder, files, destination) {
  execFileSync('tar', ['-czf', destination, '-C', folder, '--', ...files], {
    env: { ...process.env, COPYFILE_DISABLE: '1' },
  });
}

async function session(browser, home, label, run) {
  const host = await startThemeHost(home);
  let context;
  let page;
  const errors = [];
  try {
    const viewport =
      browser.browserType().name() === 'webkit'
        ? { width: 1280, height: 800 }
        : { width: 1440, height: 900 };
    context = await browser.newContext({ viewport, deviceScaleFactor: 1, colorScheme: 'dark' });
    context.setDefaultTimeout(6000);
    page = await context.newPage();
    page.on('pageerror', (error) => errors.push(error.message));
    page.on('console', (message) => {
      if (message.type() === 'error') errors.push(message.text());
    });
    await page.goto(host.base);
    assert.equal(
      await page.evaluate(() => window.__OMNIVIEW_INSTANCE__.generation),
      host.generation,
    );
    return await run(page, host.base);
  } catch (error) {
    if (page) {
      const image = path.join(artifacts, `${label}-failed.png`);
      await page.screenshot({ path: image, timeout: 3000 }).then(
        () => console.error(image),
        () => {},
      );
      const visible = await page
        .locator('body')
        .innerText({ timeout: 1000 })
        .catch(() => '');
      console.error(`${label}: ${visible.slice(0, 4000)}\n${errors.join('\n').slice(-2500)}`);
    }
    console.error(host.log());
    throw error;
  } finally {
    try {
      await context?.close();
    } finally {
      await host.stop();
    }
  }
}

async function openAppearance(page) {
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  const sheet = page.getByRole('dialog', { name: 'Settings', exact: true });
  await sheet.getByRole('treeitem', { name: 'Appearance', exact: true }).click();
  return sheet;
}

async function active(page, id, colors = {}) {
  await page.waitForFunction(
    ({ id, colors }) => {
      const html = document.documentElement;
      if (html.hasAttribute('data-ov-boot-pending') || html.dataset.ovTheme !== id) return false;
      const paint = getComputedStyle(html);
      return Object.entries(colors).every(
        ([key, hex]) =>
          paint.getPropertyValue(`--ov-${key}`).trim().toUpperCase() === hex.toUpperCase(),
      );
    },
    { id, colors },
    { timeout: 6000 },
  );
}

async function cancelDecision(page, editor, settingsDialog, action) {
  const trigger = editor.getByRole('button', { name: action, exact: true });
  await trigger.click();
  const confirmation = page.getByRole('dialog', { name: `${action} theme`, exact: true });
  await confirmation.waitFor();
  await page.keyboard.press('Escape');
  await confirmation.waitFor({ state: 'hidden' });
  assert.ok(await editor.isVisible(), `Escape from ${action} closed Customize`);
  assert.ok(
    await settingsDialog.evaluate((dialog) => dialog.open && dialog.isConnected),
    `Escape from ${action} closed Settings`,
  );
}

async function editRole(editor, role) {
  await editor.getByRole('textbox', { name: 'Search roles', exact: true }).fill(role);
  await editor.getByRole('button', { name: role, exact: true }).click();
  return editor.getByRole('textbox', { name: `Color for ${role}`, exact: true });
}

function samples(editor) {
  const gallery = editor.locator('[data-ov-part="theme-gallery"]');
  // Real declaration consumers: a dialog action's background and an SVG chart series' fill, not the stylesheet or a swatch legend.
  const primary = gallery
    .getByRole('region', { name: 'Dialog', exact: true })
    .getByText('Save', { exact: true });
  const bar = gallery
    .getByRole('img', { name: 'Bar chart with seven series' })
    .locator('rect[fill="var(--ov-data-blue)"]');
  return { gallery, primary, bar };
}

/** Capture only the first animation frame after the actual input. A later good frame cannot overwrite the observation. */
async function firstFrame(control, consumer, property, hex, action, eventName = 'input') {
  const painted = await consumer.elementHandle();
  assert.ok(painted, `Missing gallery consumer: ${property}`);
  const probe = await control.evaluateHandle(
    (input, { painted, property, eventName }) => {
      const read = () => getComputedStyle(painted).getPropertyValue(property);
      const host = () => {
        const css = getComputedStyle(document.documentElement);
        return [css.getPropertyValue('--ov-accent'), css.getPropertyValue('--ov-data-blue')];
      };
      const observation = { before: read(), window: host(), turn: null, frame: null };
      input.addEventListener(
        eventName,
        (event) => {
          const start = performance.now();
          // Register after React's delegated handler. An app update queued for this very frame must be allowed to run.
          window.addEventListener(
            eventName,
            () => {
              queueMicrotask(() => {
                observation.turn = { color: read(), ms: performance.now() - start };
              });
              requestAnimationFrame(() => {
                observation.frame = {
                  color: read(),
                  window: host(),
                  mounted: painted.isConnected,
                  ms: performance.now() - start,
                  event: event.type,
                };
              });
            },
            { once: true },
          );
        },
        { capture: true, once: true },
      );
      return observation;
    },
    { painted, property, eventName },
  );
  try {
    await action();
    const ready = await control
      .page()
      .waitForFunction((state) => state.frame !== null, probe, { timeout: 3000 });
    await ready.dispose();
    const { before, window: hostPaint, turn, frame } = await probe.jsonValue();
    assert.deepEqual(
      frame.window,
      hostPaint,
      'a gallery draft must not change actual window paint',
    );
    const expected = `rgb(${[...Buffer.from(hex.slice(1), 'hex')].join(', ')})`;
    assert.notEqual(before, expected, 'the control must change visible paint');
    assert.equal(frame.mounted, true, 'the original gallery consumer remained mounted');
    assert.equal(frame.color, expected, `first ${frame.event} frame: ${property}`);
    return {
      before,
      after: frame.color,
      eventTurnReadyMs: turn?.color === expected ? Number(turn.ms.toFixed(1)) : null,
      firstFrameMs: Number(frame.ms.toFixed(1)),
    };
  } finally {
    await probe.dispose();
    await painted.dispose();
  }
}

async function selected(base) {
  return (await bound(base, settings, 'GetAppearance')).preferences.theme;
}

async function author(browser, engine, home, state) {
  const directory = path.join(state, 'themes');
  const installed = path.join(state, 'plugins', 'fjord', parentFile);
  const original = await readFile(path.join(fjord, parentFile));
  const parentVersion = async () => {
    const { ino, mtimeNs } = await stat(installed, { bigint: true });
    return { ino, mtimeNs };
  };
  const archive = path.join(work, `fjord-${engine}.tar.gz`);
  pack(fjord, ['plugin.yaml', parentFile], archive);
  const proof = await session(browser, home, `${engine}-create`, async (page, base) => {
    await active(page, 'void');
    const builtinAnsi = await page
      .locator('html')
      .evaluate((root) =>
        getComputedStyle(root).getPropertyValue('--ov-ansi-red').trim().toUpperCase(),
      );
    assert.notEqual(builtinAnsi, '#B48EAD');
    await bound(base, plugin, 'InstallPluginFromPath', archive);
    assert.deepEqual(await readFile(installed), original);
    const parentBefore = await parentVersion();
    const sheet = await openAppearance(page);
    const settingsDialog = await sheet.elementHandle();
    const choices = sheet.getByRole('radiogroup', { name: 'Theme', exact: true });
    await choices.getByRole('radio', { name: 'Fjord Dusk', exact: true }).check();
    await active(page, parentID, { accent: '#73526D', 'ansi-red': '#B48EAD' });
    await sheet.getByRole('button', { name: 'Customize', exact: true }).click();
    const editor = page.getByRole('dialog', { name: 'Customize theme', exact: true });
    const text = (name) => editor.getByRole('textbox', { name, exact: true });
    const button = (name) => editor.getByRole('button', { name, exact: true });
    const { primary, bar } = samples(editor);
    await text('Theme name').fill(familyName);
    const writes = await page.evaluateHandle(() => {
      const mutations = [];
      const observer = new MutationObserver((entries) =>
        mutations.push(...entries.map((entry) => entry.attributeName)),
      );
      observer.observe(document.documentElement, { attributeFilter: ['style', 'data-ov-theme'] });
      return { mutations, observer };
    });
    const literal = await editRole(editor, 'accent');
    const frames = {};
    frames.invalid = await firstFrame(literal, primary, 'background-color', '#FFFFFF', () =>
      literal.fill('#FFFFFF'),
    );
    assert.ok(await button('Save theme').isDisabled(), 'unreadable draft must not be admitted');
    const pair = editor.getByText('fg-over-accent / accent', { exact: true }).locator('..');
    const failedPair = pair.filter({
      has: page.getByRole('button', { name: 'Fix lightness', exact: true }),
    });
    assert.match(await failedPair.innerText(), /WCAG 1\.00:1.*Error.*APCA Lc 0\.0/);
    await failedPair.getByRole('button', { name: 'Fix lightness', exact: true }).click();
    await pair.filter({ hasText: /Pass.*APCA Lc/ }).waitFor();
    assert.notEqual((await literal.inputValue()).toUpperCase(), '#FFFFFF');
    assert.ok(await button('Save theme').isEnabled(), 'fix must actually lift blocking contrast');
    frames.accent = await firstFrame(literal, primary, 'background-color', accent, () =>
      literal.fill(accent),
    );
    await editor.getByRole('button', { name: /^Palette(?:\s|$)/ }).click();
    await text('Palette name').fill(paletteKey);
    await text('Palette color').fill(firstSwatch);
    await button('Add palette color').click();
    await editRole(editor, 'data-blue');
    const reference = editor.getByRole('combobox', { name: 'Palette for data-blue', exact: true });
    frames.reference = await firstFrame(
      reference,
      bar,
      'fill',
      firstSwatch,
      () => reference.selectOption(paletteKey),
      'change',
    );
    const swatchControl = text(`Color for palette ${paletteKey}`);
    frames.swatch = await firstFrame(swatchControl, bar, 'fill', swatch, () =>
      swatchControl.fill(swatch),
    );
    await active(page, parentID, { accent: '#73526D', 'ansi-red': '#B48EAD' });
    assert.equal(await selected(base), parentID);
    assert.deepEqual(
      await writes.evaluate(({ mutations, observer }) => {
        observer.disconnect();
        return mutations;
      }),
      [],
      'drafts never modify the window theme or inline style',
    );
    await writes.dispose();
    assert.deepEqual(await readFile(installed), original);
    const pixels = {
      accent: await paintedPixels(primary, accent),
      chart: await paintedPixels(bar, swatch),
    };
    assert.ok(
      pixels.accent > 10 && pixels.chart > 10,
      'actual dialog and chart screenshots must contain the edited colors',
    );
    await page.screenshot({ path: path.join(artifacts, `${engine}-editor.png`) });
    await button('Save theme').click();
    const file = await until('one saved family in the profile', async () => {
      const names = (await readdir(directory)).filter((file) => file.endsWith('.theme.json'));
      assert.ok(names.length <= 1, 'Customize must not create extra families');
      return names.length && path.join(directory, names[0]);
    });
    const doc = JSON.parse(await readFile(file, 'utf8'));
    assert.equal(doc.name, familyName);
    assert.equal(path.basename(file), `${doc.id}.theme.json`);
    const variant = doc.variants.find((v) => v.extends === `theme:${parentID}`);
    assert.ok(variant, 'saved family retains the exact external base');
    assert.equal(variant.colors.accent.toUpperCase(), accent);
    assert.equal(variant.colors['data-blue'], `{palette.${paletteKey}}`);
    assert.equal(doc.palette[paletteKey].toUpperCase(), swatch);
    const id = `user:${doc.id}/${variant.id}`;
    await cancelDecision(page, editor, settingsDialog, 'Rename');
    assert.equal(JSON.parse(await readFile(file, 'utf8')).name, familyName);
    await button('Rename').click();
    const renameDialog = page.getByRole('dialog', { name: 'Rename theme', exact: true });
    await renameDialog
      .getByRole('textbox', { name: 'Theme name', exact: true })
      .fill(renamedFamily);
    await renameDialog.getByRole('button', { name: 'Rename theme', exact: true }).click();
    const renamed = await until('renamed family at the original path', async () => {
      const bytes = await readFile(file);
      return JSON.parse(bytes).name === renamedFamily && bytes;
    });
    assert.deepEqual(
      JSON.parse(renamed),
      { ...doc, name: renamedFamily },
      'rename preserves IDs, overrides, variants and inheritance',
    );
    await button('Done').click();
    const yours = choices
      .getByRole('group', { name: 'Yours', exact: true })
      .getByRole('group', { name: renamedFamily, exact: true });
    await yours.getByRole('radio', { name: variant.name, exact: true }).check();
    await active(page, id, { accent, 'data-blue': swatch, 'ansi-red': '#B48EAD' });
    await until('selected personal ID committed', async () => (await selected(base)) === id);
    await page.screenshot({ path: path.join(artifacts, `${engine}-selected.png`) });
    assert.deepEqual(
      await parentVersion(),
      parentBefore,
      'save and rename must not even rewrite identical parent bytes',
    );
    return { file, id, name: variant.name, renamed, builtinAnsi, frames, pixels };
  });

  // Remove and replace the actual author file while the server is stopped. Each launch has a new origin and browser context.
  const parked = path.join(work, `${engine}-parked.theme.json`);
  await rename(proof.file, parked);
  await session(browser, home, `${engine}-missing-file`, async (page, base) => {
    const sheet = await openAppearance(page);
    const missing = sheet.getByRole('radio', { name: `Unavailable: ${proof.id}`, exact: true });
    await missing.waitFor();
    assert.ok(await missing.isDisabled());
    assert.ok(await missing.isChecked());
    await active(page, 'void');
    assert.equal(await selected(base), proof.id, 'missing file must not erase the preference');
  });
  await rename(parked, proof.file);
  await session(browser, home, `${engine}-restored`, async (page, base) => {
    await active(page, proof.id, { accent, 'data-blue': swatch, 'ansi-red': '#B48EAD' });
    assert.equal(await selected(base), proof.id);
    const sheet = await openAppearance(page);
    const settingsDialog = await sheet.elementHandle();
    const choices = sheet.getByRole('radiogroup', { name: 'Theme', exact: true });
    const choice = choices
      .getByRole('group', { name: renamedFamily, exact: true })
      .getByRole('radio', { name: proof.name, exact: true });
    assert.ok(await choice.isChecked());
    assert.deepEqual(await readFile(installed), original);
    await bound(base, plugin, 'UninstallPlugin', 'fjord');
    const notice = choices.getByText('Base theme unavailable. Using Void until it returns.', {
      exact: true,
    });
    await notice.waitFor();
    await active(page, proof.id, { 'ansi-red': proof.builtinAnsi });
    assert.ok(await choice.isChecked());
    assert.equal(
      await selected(base),
      proof.id,
      'missing installed base must not erase the personal selection',
    );
    assert.deepEqual(
      await readFile(proof.file),
      proof.renamed,
      'fallback must not flatten or rewrite the saved file',
    );
    await bound(base, plugin, 'InstallPluginFromPath', archive);
    await notice.waitFor({ state: 'detached' });
    const parentBefore = await parentVersion();
    await active(page, proof.id, { accent, 'data-blue': swatch, 'ansi-red': '#B48EAD' });
    assert.equal(await selected(base), proof.id);
    await sheet.getByRole('button', { name: 'Customize', exact: true }).click();
    const editor = page.getByRole('dialog', { name: 'Customize theme', exact: true });
    assert.equal(
      await editor.getByRole('textbox', { name: 'Theme name', exact: true }).inputValue(),
      renamedFamily,
    );
    const field = await editRole(editor, 'accent');
    assert.equal((await field.inputValue()).toUpperCase(), accent);
    const revised = '#69486B';
    proof.frames.reopened = await firstFrame(
      field,
      samples(editor).primary,
      'background-color',
      revised,
      () => field.fill(revised),
    );
    await active(page, proof.id, { accent });
    const other = await page.context().newPage();
    try {
      await other.goto(base);
      await active(other, proof.id, { accent });
      const otherSheet = await openAppearance(other);
      await otherSheet.getByRole('button', { name: 'Customize', exact: true }).click();
      const stale = other.getByRole('dialog', { name: 'Customize theme', exact: true });
      const staleColor = await editRole(stale, 'accent');
      await staleColor.fill('#525B71');
      await page.bringToFront();
      await editor.getByRole('button', { name: 'Save theme', exact: true }).click();
      await active(page, proof.id, { accent: revised, 'data-blue': swatch });
      const committed = await readFile(proof.file);
      const edited = JSON.parse(committed);
      assert.equal(
        edited.variants
          .find((v) => `user:${edited.id}/${v.id}` === proof.id)
          ?.colors.accent.toUpperCase(),
        revised,
      );
      assert.equal(
        await selected(base),
        proof.id,
        'reopening and saving must preserve the owning family and selection',
      );
      await other.bringToFront();
      await stale.getByRole('button', { name: 'Save theme', exact: true }).click();
      await stale
        .getByRole('alert')
        .filter({ hasText: /changed.*reopen/i })
        .waitFor();
      assert.deepEqual(
        await readFile(proof.file),
        committed,
        'a stale window must not overwrite the first save',
      );
    } finally {
      await other.close();
    }
    await cancelDecision(page, editor, settingsDialog, 'Delete');
    assert.equal(JSON.parse(await readFile(proof.file, 'utf8')).name, renamedFamily);
    await editor.getByRole('button', { name: 'Delete', exact: true }).click();
    const confirm = page.getByRole('dialog', { name: 'Delete theme', exact: true });
    await confirm.getByRole('button', { name: 'Delete theme', exact: true }).click();
    await confirm.waitFor({ state: 'hidden' });
    await until(
      'deleted personal file removed',
      async () => !(await readdir(directory)).includes(path.basename(proof.file)),
    );
    if (await editor.isVisible())
      await editor.getByRole('button', { name: 'Done', exact: true }).click();
    await choices.getByRole('group', { name: 'Yours', exact: true }).waitFor({ state: 'detached' });
    await choices.getByRole('radio', { name: 'Fjord Dusk', exact: true }).check();
    await active(page, parentID, { accent: '#73526D', 'ansi-red': '#B48EAD' });
    assert.deepEqual(
      await readFile(installed),
      original,
      'CRUD must not change the installed family',
    );
    assert.deepEqual(
      await parentVersion(),
      parentBefore,
      'editing or deleting the personal copy must not write its parent',
    );
    // Expanded high-contrast rows use the audited selection ink for both provenance and severity.
    // The marker must keep its diagnostic words, even when red or muted ink would be unreadable.
    await choices.getByRole('radio', { name: 'High Contrast Dark', exact: true }).check();
    await active(page, 'high-contrast-dark');
    await sheet.getByRole('button', { name: 'Customize', exact: true }).click();
    const text = await editRole(editor, 'accent');
    await text.fill('invalid');
    const row = editor.getByRole('button', { name: 'accent', exact: true });
    const invalidMark = row.locator('[data-theme-editor-level="Invalid color"]');
    await invalidMark.waitFor();
    assert.equal(
      await invalidMark.evaluate((mark) => getComputedStyle(mark).color),
      await row.evaluate((button) => getComputedStyle(button).color),
    );
  });
  await record(engine, 'author', {
    id: proof.id,
    parentSHA256: createHash('sha256').update(original).digest('hex'),
    frames: proof.frames,
    galleryPixels: proof.pixels,
    contrastFix: true,
    staleSaveRejected: true,
    missingFileRecovered: true,
    missingBaseRecovered: true,
    deleted: true,
  });
}

async function prepareExport(folder) {
  const manifest = parseYaml(await readFile(path.join(folder, 'plugin.yaml'), 'utf8'));
  assert.deepEqual(manifest.capabilities, ['themes']);
  const paths = manifest.themes.families;
  assert.ok(paths.length > 0);
  for (const file of paths) assert.match(file, /^themes\/[a-z][a-z0-9-]*\.theme\.json$/);
  const cli = process.env.OMNIVIEW_THEME_PROOF_CLI;
  const lint = JSON.parse(
    execFileSync(
      cli ?? 'go',
      [...(cli ? [] : ['run', './cmd/omniview-dev']), 'theme', 'lint', '--json', folder],
      {
        cwd: root,
        env: { ...process.env, GOWORK: 'off', GOTOOLCHAIN: 'local' },
        encoding: 'utf8',
        timeout: 60_000,
      },
    ),
  );
  assert.deepEqual(
    lint.findings.filter((finding) => finding.severity === 'error'),
    [],
  );
  const families = await Promise.all(
    paths.map(async (file) => JSON.parse(await readFile(path.join(folder, file), 'utf8'))),
  );
  const archive = path.join(work, 'export.tar.gz');
  // Test the actual export, including documentation or any unexpected member. Never sanitize a broken bundle into an installable one.
  pack(folder, await readdir(folder), archive);
  const source = values['source-paint']
    ? JSON.parse(await readFile(values['source-paint'], 'utf8')).paint
    : undefined;
  if (values['source-paint'])
    assert.match(
      source?.themeId ?? '',
      /^user:/,
      'source cache must belong to the personal theme, not its parent',
    );
  return { owner: manifest.id, families, archive, lintFindings: lint.findings.length, source };
}

function effectivePaint({ colors, themeId: _ownerQualifiedID, ...metadata }) {
  return {
    ...metadata,
    colors: Object.fromEntries(
      Object.entries(colors).map(([role, hex]) => [role, hex.toUpperCase()]),
    ),
  };
}

async function recipient(browser, engine, home, exported) {
  const paints = [];
  let sourceMatched = false;
  await session(browser, home, `${engine}-recipient`, async (page, base) => {
    const owners = async () =>
      (await bound(base, themes, 'ListThemeFamilies')).owners
        .filter((owner) => owner.families.length)
        .map((owner) => owner.ownerID);
    assert.deepEqual(
      await owners(),
      [],
      'recipient must not have the source owner or personal family',
    );
    await bound(base, plugin, 'InstallPluginFromPath', exported.archive);
    assert.deepEqual(await owners(), [exported.owner]);
    const sheet = await openAppearance(page);
    const choices = sheet.getByRole('radiogroup', { name: 'Theme', exact: true });
    const installed = choices.getByRole('group', { name: 'Installed', exact: true });
    assert.equal(await choices.getByRole('group', { name: 'Yours', exact: true }).count(), 0);
    for (const family of exported.families) {
      for (const variant of family.variants) {
        assert.equal(variant.extends, undefined, 'portable variant still has a parent');
        const id = `plugin:${encodeURIComponent(exported.owner)}/${family.id}/${variant.id}`;
        const choice = installed
          .getByRole('group', { name: family.name, exact: true })
          .getByRole('radio', { name: variant.name, exact: true });
        await choice.check();
        await active(page, id, variant.colors);
        await until(
          'exported theme selection persisted',
          async () => (await selected(base)) === id,
        );
        const paint = await choice.evaluate((input) => {
          const chip = input.closest('label').querySelector('[data-ov-theme]');
          return getComputedStyle(chip.children[3]).backgroundColor;
        });
        const matches = await page.evaluate(
          ({ paint, hex }) => {
            const ctx = document.createElement('canvas').getContext('2d');
            ctx.fillStyle = paint;
            const actual = ctx.fillStyle;
            ctx.fillStyle = hex;
            return actual === ctx.fillStyle;
          },
          { paint, hex: variant.colors.accent },
        );
        assert.ok(matches, 'recipient picker must actually paint the exported accent');
        if (exported.source?.themeId === `user:${family.id}/${variant.id}`) {
          const cached = await until('recipient host admitted its own selected paint', async () => {
            const record = await bound(base, themes, 'GetCompiledCache', {
              id,
              scheme: '',
              highContrast: false,
              epoch: 0,
              generation: 0,
            });
            return record?.themeId === id && record;
          });
          assert.deepEqual(
            effectivePaint(cached),
            effectivePaint(exported.source),
            'recipient must reproduce independently recorded producer colors, shape, material and syntax',
          );
          sourceMatched = true;
        }
        paints.push({ id, accent: paint, colors: Object.keys(variant.colors).length });
      }
    }
    if (exported.source) assert.ok(sourceMatched, 'export lacks the selected source variant');
    await page.screenshot({ path: path.join(artifacts, `${engine}-independent-install.png`) });
  });
  await record(engine, 'recipient', {
    recipient: exported.owner,
    lintFindings: exported.lintFindings,
    paints,
    ...(sourceMatched && { sourcePaint: exported.source.themeId }),
  });
}

try {
  await mkdir(artifacts, { recursive: true });
  const exported = values['install-export']
    ? await prepareExport(await realpath(values['install-export']))
    : undefined;
  for (const [name, engine] of Object.entries({ chromium, webkit })) {
    if (values.engine && values.engine !== name) continue;
    const home = path.join(work, `${name}-home`);
    const state = path.join(home, `.omniview-${channel}`);
    await mkdir(state, { recursive: true });
    const browser = await engine.launch();
    try {
      if (exported) await recipient(browser, name, home, exported);
      else await author(browser, name, home, state);
    } finally {
      await browser.close();
    }
  }
} finally {
  await rm(work, { recursive: true, force: true });
}
