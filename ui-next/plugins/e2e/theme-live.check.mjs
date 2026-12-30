// Run after rebuilding the real UI-next server: node ui-next/plugins/e2e/theme-live.check.mjs
import assert from 'node:assert/strict';
import { cp, mkdir, mkdtemp, readFile, realpath, rename, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { chromium, webkit } from 'playwright';
import { build } from 'vite';
import { writePlugin } from '../fixture/build.mjs';
import { checkAppearancePicker } from './theme-appearance.check.mjs';
import { checkThemeCommand } from './theme-command.check.mjs';
import { checkLinkedThemeDiagnostics, checkWindowThemes } from './theme-window.check.mjs';
import { bound, channel, paintedPixels, root, startThemeHost, until } from './theme-host.mjs';

const fixture = new URL('../fixture/', import.meta.url);
const graphPlugin = 'theme-paint-proof';
const rolePlugin = 'fixture-a-ok';
const graphCanvas = '[data-ov-engine="Theme proof canvas"] canvas';
const terminalScreen = '.xterm-screen';
const linkedFamily = 'themes/signal.theme.json';
const theme = 'plugin:signal/signal/night';
const fixedSelection = (id) => ({ id, scheme: '', highContrast: false, epoch: 0, generation: 0 });
const graphNew = '#F4CE70';
const ansiNew = '#FFC0DE';
const pluginService = 'github.com/omniviewdev/omniview/backend/pkg/plugin.ServiceWrapper';
const themeService = 'github.com/omniviewdev/omniview/backend/pkg/plugin.ThemeService';
const settingsService = 'github.com/omniviewdev/omniview/backend/pkg/settings.Binding';

async function installGraph(state) {
  const directory = path.join(state, 'plugins', graphPlugin);
  await mkdir(directory, { recursive: true });
  await writeFile(
    path.join(directory, 'plugin.yaml'),
    `id: ${graphPlugin}\nname: Theme paint proof\nversion: 1.0.0\ncapabilities: [ui]\n`,
  );
  await build({
    root,
    configFile: false,
    logLevel: 'error',
    build: {
      outDir: directory,
      emptyOutDir: false,
      rollupOptions: {
        input: fileURLToPath(new URL('theme-proof/graph.mjs', fixture)),
        external: ['@omniviewdev/kit', 'react'],
        output: { format: 'system', entryFileNames: 'assets/entry.js' },
        preserveEntrySignatures: 'exports-only',
      },
    },
  });
}

const rgb = (hex) =>
  hex
    .slice(1)
    .match(/.{2}/g)
    .map((byte) => Number.parseInt(byte, 16));
async function graphPixels(page, hex) {
  return page.locator(graphCanvas).evaluate((canvas, [r, g, b]) => {
    const { data } = canvas.getContext('2d').getImageData(0, 0, canvas.width, canvas.height);
    let count = 0;
    for (let i = 0; i < data.length; i += 4)
      if (data[i] === r && data[i + 1] === g && data[i + 2] === b) count++;
    return count;
  }, rgb(hex));
}

function appearance(page) {
  return page.evaluate((id) => {
    const root = document.documentElement;
    const css = getComputedStyle(root);
    return {
      theme: root.getAttribute('data-ov-theme'),
      revision: root.getAttribute('data-ov-theme-revision'),
      sheet: document.adoptedStyleSheets.some((sheet) =>
        [...sheet.cssRules].some((rule) => rule.cssText.replaceAll('\\', '').includes(id)),
      ),
      inlineStyle: root.getAttribute('style'),
      material: root.getAttribute('data-ov-material'),
      graph: css.getPropertyValue('--ov-graph-edge').trim().toUpperCase(),
      ansi: css.getPropertyValue('--ov-ansi-red').trim().toUpperCase(),
      radius: css.getPropertyValue('--ov-radius-control').trim(),
      commentStyle: css.getPropertyValue('--ov-syntax-comment-style').trim(),
    };
  }, theme);
}

function rootStyleWrites(page) {
  return page.evaluateHandle(() => {
    const writes = [];
    new MutationObserver((entries) =>
      writes.push(...entries.map((entry) => entry.oldValue)),
    ).observe(document.documentElement, { attributeFilter: ['style'], attributeOldValue: true });
    return writes;
  });
}

async function checkEditor(page, base) {
  await page.goto(`${base}/?screen=parts&installedThemes&part=CodeEditor`);
  const next = page.getByRole('button', { name: 'Next theme', exact: true });
  const example = page.locator('[data-example="CodeEditor/EditableYaml"]');
  const editor = example.locator('.monaco-editor');
  const writes = await rootStyleWrites(page);
  const defaultRadius = await next.evaluate(
    (control) => getComputedStyle(control).borderTopLeftRadius,
  );
  for (let step = 0; step < 18; step++) {
    if ((await appearance(page)).theme === theme) break;
    await next.click();
  }
  const look = await appearance(page);
  assert.equal(look.theme, theme);
  assert.equal(look.radius, '6px');
  const borderRadius = await next.evaluate(
    (control) => getComputedStyle(control).borderTopLeftRadius,
  );
  assert.equal(borderRadius, '6px');
  assert.notEqual(borderRadius, defaultRadius);
  assert.equal(look.commentStyle, 'bold italic');
  assert.equal(look.inlineStyle, null);
  assert.deepEqual(await writes.jsonValue(), []);
  await example.scrollIntoViewIfNeeded();
  const line = editor
    .locator('.view-lines .view-line')
    .filter({ hasText: /name:\s*order-processor/ });
  await line.waitFor({ timeout: 6000 });
  const key = await line
    .locator('span[class*="mtk"]')
    .evaluateAll((tokens) =>
      tokens.map((token) => ({
        text: token.textContent,
        decoration: getComputedStyle(token).textDecorationLine,
      })),
    );
  if (
    key.some(({ text, decoration }) => /^name:?\s*$/.test(text) && decoration.includes('underline'))
  ) {
    return { token: 'name', style: 'underline', defaultRadius, borderRadius };
  }

  // A different YAML tokenizer may classify the key as a plain identifier.
  // In that case check a real comment drawn by the editor after typing it.
  await line.click();
  await page.keyboard.press('End');
  await page.keyboard.press('Enter');
  await page.keyboard.insertText('# linked palette proof');
  const comment = editor
    .locator('.view-lines')
    .getByText('# linked palette proof', { exact: true });
  await comment.waitFor({ timeout: 6000 });
  await until(
    'rendered YAML comment to become bold italic',
    () =>
      comment.evaluate((node) => {
        const { fontStyle, fontWeight } = getComputedStyle(node);
        return fontStyle === 'italic' && (Number(fontWeight) >= 700 || fontWeight === 'bold');
      }),
    2500,
  );
  return { token: 'comment', style: 'bold italic', defaultRadius, borderRadius };
}

async function checkRolePaints(base, proofs) {
  const views = await Promise.all(
    proofs.map(async ({ name, page }) => {
      const roles = await page.context().newPage();
      await roles.goto(`${base}/#/${rolePlugin}/items`);
      return { name, roles, writes: await rootStyleWrites(roles), paints: [] };
    }),
  );
  for (const [id, status, outline] of [
    [theme, '#F3A6E8', '#F6CA61'],
    ['light', '#944173', undefined], // No light default: the current accent is the parent.
    ['void', '#E28ABD', '#91B0D4'],
  ]) {
    if (id !== theme) {
      const changed = await bound(
        base,
        settingsService,
        'Commit',
        { kind: 'host' },
        { 'appearance.theme': id },
      );
      assert.equal(changed.applied, true, changed.message);
    }

    await Promise.all(
      views.map(async ({ name, roles, paints }) => {
        const ink = await until(`${name} manifest role paint in ${id}`, async () => {
          const rendered = await roles.evaluate(() => {
            const glyph = document.querySelector(
              '[data-fixture="refined-status"] svg[data-ov-glyph="status-error"] > path[data-ov-fill="error"]',
            );
            const label = document.querySelector('[data-fixture="theme"]');
            if (!glyph || !label) return null;
            const labelStyle = getComputedStyle(label);
            return {
              theme: document.documentElement.getAttribute('data-ov-theme'),
              status: getComputedStyle(glyph).fill,
              path: glyph.getAttribute('d'),
              outline: labelStyle.outlineColor,
              accent: labelStyle.getPropertyValue('--ov-accent').trim(),
            };
          });
          if (rendered?.theme !== id || rendered.status !== `rgb(${rgb(status).join(', ')})`)
            return false;
          return (
            rendered.outline === `rgb(${rgb(outline ?? rendered.accent).join(', ')})` && rendered
          );
        });
        if (paints.length)
          assert.equal(
            ink.path,
            paints[0].path,
            `${name}: the status refinement does not change the parent glyph`,
          );
        paints.push({ theme: id, status: ink.status, outline: ink.outline, path: ink.path });
      }),
    );
  }

  await Promise.all(
    views.map(async ({ name, roles, writes, paints }) => {
      assert.deepEqual(await writes.jsonValue(), []);
      console.log(
        JSON.stringify({
          engine: name,
          manifestRoles: paints.map(({ path: _path, ...paint }) => paint),
        }),
      );
      await roles.close();
    }),
  );
  const restored = await bound(
    base,
    settingsService,
    'Commit',
    { kind: 'host' },
    { 'appearance.theme': theme },
  );
  assert.equal(restored.applied, true, restored.message);
  await Promise.all(
    proofs.map(({ name, page }) =>
      until(`${name} Signal restored`, async () => (await appearance(page)).theme === theme),
    ),
  );
}

async function openProof(name, browser, base, generation, graphOld, artifacts) {
  const context = await browser.newContext({
    viewport: { width: 1440, height: 900 },
    deviceScaleFactor: 1,
  });
  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', (error) => errors.push(error.message));
  page.on('console', (message) => {
    if (message.type() === 'error') errors.push(message.text());
  });
  await page.goto(`${base}/#/${graphPlugin}/graph`);
  assert.equal(await page.evaluate(() => window.__OMNIVIEW_INSTANCE__.generation), generation);
  try {
    await page.locator(graphCanvas).waitFor({ timeout: 6000 });
  } catch (error) {
    await page.screenshot({ path: path.join(artifacts, `${name}-graph-failed.png`) });
    const pageText = (await page.locator('body').innerText()).slice(0, 1200);
    throw new Error(`${name}: graph did not mount: ${pageText}\n${errors.join('\n')}`, {
      cause: error,
    });
  }
  await page.locator('[data-shell-part="panelToggle"]').click();
  await page
    .locator('[data-shell-part="panelEmpty"]')
    .getByRole('button', { name: 'New terminal', exact: true })
    .click();
  const input = page.locator('.xterm-helper-textarea');
  await input.focus();
  // The backslashes are typed literally. Only the real pty shell's printf can
  // render the evaluated 42 and padding with the ANSI red background.
  await page.keyboard.insertText(String.raw`printf '\033[41m%-24s\033[0m\n' "$((6*7))"`);
  await page.keyboard.press('Enter');
  const initial = await appearance(page);
  assert.equal(initial.theme, theme);
  assert.equal(initial.sheet, true);
  assert.equal(initial.inlineStyle, null);
  assert.equal(initial.material, 'opaque');
  assert.equal(initial.graph, graphOld);
  assert.notEqual(initial.ansi, ansiNew);
  assert.match(initial.ansi, /^#[0-9A-F]{6}$/);
  const graphBefore = await until(
    `${name} initial graph edge`,
    async () => (await graphPixels(page, graphOld)) || false,
  );
  const terminalBefore = await until(`${name} ANSI background from the shell`, async () => {
    const count = await paintedPixels(page.locator(terminalScreen), initial.ansi);
    return count > 500 && count;
  });
  return {
    name,
    page,
    initial,
    graphBefore,
    terminalBefore,
    graph: await page.locator(graphCanvas).elementHandle(),
    terminal: await page.locator(terminalScreen).elementHandle(),
    writes: await rootStyleWrites(page),
  };
}

async function repaint(proof, started, artifacts) {
  const { name, page, initial, graph, terminal } = proof;
  // Do not focus, touch or refresh the page after the save. Its open Wails
  // event connection is what tells the already mounted surfaces to repaint.
  const next = await until(`${name} wanted unchanged theme and updated stylesheet`, async () => {
    const look = await appearance(page);
    return (
      look.theme === theme &&
      look.revision !== initial.revision &&
      look.graph === graphNew &&
      look.ansi === ansiNew &&
      look
    );
  });
  const graphAfter = await until(
    `${name} canvas edge repainted`,
    async () => (await graphPixels(page, graphNew)) || false,
  );
  const terminalAfter = await until(`${name} existing ANSI cells repainted`, async () => {
    const count = await paintedPixels(page.locator(terminalScreen), ansiNew);
    return count > 500 && count;
  });
  const observedMs = Math.round(performance.now() - started);
  assert.equal(await graphPixels(page, initial.graph), 0);
  assert.equal(await paintedPixels(page.locator(terminalScreen), initial.ansi), 0);
  assert.equal(
    await graph.evaluate(
      (canvas, selector) => canvas === document.querySelector(selector),
      graphCanvas,
    ),
    true,
  );
  assert.equal(
    await terminal.evaluate(
      (screen, selector) => screen === document.querySelector(selector),
      terminalScreen,
    ),
    true,
  );
  assert.equal(next.sheet, true);
  assert.equal(next.inlineStyle, null);
  const evidence = path.join(artifacts, `${name}.png`);
  await page.screenshot({ path: evidence });
  console.log(
    JSON.stringify({
      engine: name,
      rootRevision: [initial.revision, next.revision],
      graph: [initial.graph, graphNew, proof.graphBefore, graphAfter],
      ansi: [initial.ansi, ansiNew, proof.terminalBefore, terminalAfter],
      observedMs,
      image: evidence,
    }),
  );
}

const work = await realpath(await mkdtemp(path.join(tmpdir(), 'ov-theme-')));
const artifacts = path.join(root, '.local', 'theme-live-proof', path.basename(work));
const home = path.join(work, 'home');
const source = path.join(work, 'signal');
let host;
const browsers = [];
try {
  await mkdir(artifacts, { recursive: true });
  await cp(fileURLToPath(new URL('status-pack/', fixture)), source, { recursive: true });
  const family = path.join(source, linkedFamily);
  const familyDoc = JSON.parse(await readFile(family, 'utf8'));
  const colors = familyDoc.variants[0].colors;
  const graphOld = colors['graph-edge'];
  const state = path.join(home, '.omniview-feature-ui-next');
  await installGraph(state);
  await writePlugin(path.join(state, 'plugins'), rolePlugin);
  // Neither directory came from a registry. Keep startup discovery offline.
  await writeFile(
    path.join(state, 'plugin_state.json'),
    JSON.stringify(
      [graphPlugin, rolePlugin].map((id) => ({
        id,
        enabled: true,
        archiveProvenance: { kind: 'local' },
      })),
    ),
  );
  host = await startThemeHost(home);
  const { base, generation } = host;
  const linked = await bound(base, pluginService, 'InstallDevPluginFromPath', source);
  assert.equal(linked.phase, 'Running');
  assert.equal(linked.devMode, true);
  assert.equal(linked.devPath, source);
  const families = await bound(base, themeService, 'ListThemeFamilies');
  const signal = families.owners.find((owner) => owner.ownerID === 'signal');
  assert.deepEqual(
    signal?.families,
    [familyDoc],
    'the binding returns the original family, including its palette references',
  );
  assert.equal(
    await bound(base, themeService, 'GetCompiledCache', fixedSelection('void')),
    null,
    'installation must not cache an unselected theme',
  );
  const settings = await bound(
    base,
    settingsService,
    'Commit',
    { kind: 'host' },
    { 'appearance.theme': theme },
  );
  assert.equal(settings.applied, true, settings.message);
  console.log(JSON.stringify({ instance: channel, generation, browserServer: base, source }));

  const proofs = await Promise.all(
    Object.entries({ chromium, webkit }).map(async ([name, engine]) => {
      const browser = await engine.launch();
      browsers.push(browser);
      return openProof(name, browser, base, generation, graphOld, artifacts);
    }),
  );
  async function cachedEdge(expected) {
    return until('selected compiled paint reached the host cache', async () => {
      const cached = await bound(base, themeService, 'GetCompiledCache', fixedSelection(theme));
      return cached?.themeId === theme && cached.colors['graph-edge'] === expected && cached;
    });
  }
  const firstCache = await cachedEdge(graphOld);
  assert.equal(firstCache.colors['ansi-red'], proofs[0].initial.ansi);
  colors['graph-edge'] = graphNew;
  colors['ansi-red'] = ansiNew;
  await writeFile(`${family}.next`, `${JSON.stringify(familyDoc, null, 2)}\n`);
  const started = performance.now();
  await rename(`${family}.next`, family);
  await Promise.all(proofs.map((proof) => repaint(proof, started, artifacts)));
  const editedCache = await cachedEdge(graphNew);
  assert.equal(editedCache.colors['ansi-red'], ansiNew);
  await Promise.all(
    proofs.map(async ({ name, page }) => {
      const editor = await page.context().newPage();
      try {
        console.log(JSON.stringify({ engine: name, editor: await checkEditor(editor, base) }));
      } finally {
        await editor.close();
      }
    }),
  );

  // Valid CSS color syntax is not proof that the selected family supplied it.
  const cacheFile = path.join(state, 'theme-paint-cache.json');
  const original = await readFile(cacheFile);
  const altered = JSON.parse(original);
  altered.paint.colors['graph-edge'] = '#010203';
  await writeFile(cacheFile, JSON.stringify(altered));
  assert.equal(
    await bound(base, themeService, 'GetCompiledCache', fixedSelection(theme)),
    null,
    'reject a forged but well-formed color',
  );
  await writeFile(cacheFile, original);
  assert.equal((await cachedEdge(graphNew)).material, 'opaque-only');

  await checkRolePaints(base, proofs);
  for (const { page } of proofs) {
    const settingsPage = await page.context().newPage();
    try {
      await checkAppearancePicker(settingsPage, base);
    } finally {
      await settingsPage.close();
    }
    await checkThemeCommand(page);
  }
  await checkWindowThemes({ base, state, proofs, work, bound, until, fixed: theme });
  await checkLinkedThemeDiagnostics({ state, proofs, family, accepted: familyDoc, until });

  await bound(base, pluginService, 'SetPluginEnabled', 'signal', false);
  assert.equal(await bound(base, themeService, 'GetCompiledCache', fixedSelection(theme)), null);
  const retired = await bound(base, themeService, 'ListThemeFamilies');
  assert.ok(!retired.owners.some((owner) => owner.ownerID === 'signal'));
  await Promise.all(
    proofs.map(async ({ page, name, writes }) => {
      const fallback = await until(
        `${name} fallback to Void and removal of Signal stylesheet`,
        async () => {
          const look = await appearance(page);
          return look.theme === 'void' && !look.sheet && look;
        },
      );
      assert.equal(fallback.inlineStyle, null);
      assert.deepEqual(await writes.jsonValue(), []);
      console.log(`${name}: Signal stylesheet removed, Void active, no html inline style writes`);
    }),
  );
} catch (error) {
  if (host) console.error(host.log());
  throw error;
} finally {
  await Promise.all(browsers.map((browser) => browser.close()));
  await host?.stop();
  await rm(work, { recursive: true, force: true });
}
