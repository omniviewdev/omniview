// Build the kit, then run with Node. Set NATIVE_PROBE to an isolated WKWebView launcher to include macOS.
// Compile bench/table/selection-native/native.swift for that launcher's nonpersistent WKWebView.
import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { promisify } from 'node:util';
import { build } from 'vite';
import { ENGINES } from './probe-lib.mjs';
import { repo, serve } from './serve.mjs';

const fixture = 'packages/kit/probes/editor-presentation-fixture.html';
const output = mkdtempSync(path.join(tmpdir(), 'editor-presentation-'));
const kit = path.resolve(process.env.EDITOR_KIT_DIST ?? path.join(repo, 'packages/kit/dist'));
const source = '[data-source] .monaco-editor';
const rail = '.cldr[title^="Controller"]';
const disclosure = '.view-line:has(.inline-folded)';
const line = (editor, text) => editor.locator('.view-line').filter({ hasText: text });
const rangeLabel = 'Controller A — Apply\nController B — Update · status\n<still plain text>\nLocally changed';

function geometry(root) {
  const edges = (element) => element.getBoundingClientRect().toJSON();
  const rects = [root, root.querySelector('.editor-scrollable'), root.querySelector('.margin'), root.querySelector('.view-lines')].map(edges);
  return { rects, pageWidth: document.documentElement.scrollWidth };
}

async function setMarks(page, mode, condition) {
  const started = await page.evaluate((mode) => {
    const start = performance.now();
    window.presentationProbe.setMode(mode);
    return start;
  }, mode);
  await condition;
  return page.evaluate((t) => Math.round((performance.now() - t) * 10) / 10, started);
}

async function frames(page, count = 3) {
  await page.evaluate((count) => new Promise((resolve) => {
    const tick = () => --count ? requestAnimationFrame(tick) : resolve();
    requestAnimationFrame(tick);
  }), count);
}

async function inputFrames(page, target) {
  await target.click({ position: { x: 70, y: 8 } });
  await page.evaluate(() => {
    let previous;
    const gaps = [];
    let next = requestAnimationFrame(function tick(now) {
      if (previous !== undefined) gaps.push(now - previous);
      previous = now;
      next = requestAnimationFrame(tick);
    });
    window.readGaps = () => { cancelAnimationFrame(next); return gaps; };
  });
  for (let index = 0; index < 12; index++) {
    await page.keyboard.press('x');
    await frames(page, 1);
  }
  const gaps = await page.evaluate(() => window.readGaps());
  const sorted = gaps.sort((a, b) => a - b);
  return { samples: gaps.length, p95: sorted[Math.floor(sorted.length * 0.95)], max: sorted.at(-1) };
}

await build({
  root: repo, configFile: false, publicDir: false, logLevel: 'warn',
  resolve: { alias: [
    { find: /^@omniviewdev\/kit$/, replacement: path.join(kit, 'index.js') },
    { find: /^@omniviewdev\/kit\/styles\.css$/, replacement: path.join(kit, 'styles.css') },
  ], dedupe: ['react', 'react-dom'] },
  build: { outDir: output, emptyOutDir: true, assetsInlineLimit: 0, rollupOptions: { input: path.join(repo, fixture) } },
});
const { url, server } = await serve(output);
try {
  if (process.env.NATIVE_PROBE) {
    for (const variant of ['', 'large&narrow']) {
      const { stdout } = await promisify(execFile)(process.env.NATIVE_PROBE, [new URL(`${fixture}?native&${variant}`, url).href], { timeout: 17000 });
      const result = JSON.parse(stdout);
      assert.equal(result.error, undefined);
      console.log('WKWebView', variant || 'small&wide', JSON.stringify(result));
    }
  }

  for (const engine of (process.env.ENGINES ?? 'chromium,webkit').split(',').filter(Boolean)) {
    const browser = await ENGINES[engine].launch();
    try {
      for (const variant of ['', 'large&narrow']) {
        const page = await browser.newPage({ viewport: { width: 1280, height: 800 } });
        page.setDefaultTimeout(5000);
        const errors = [];
        page.on('pageerror', (error) => { errors.push(error); console.error(error); });
        const requests = [];
        const workers = [];
        page.on('request', (request) => requests.push(request.url()));
        page.on('worker', (worker) => workers.push(worker.url()));
        await page.goto(new URL(`${fixture}?closed&${variant}`, url).href);
        await page.waitForFunction(() => Boolean(window.presentationProbe));
        assert.equal(workers.length, 0, 'No workers start before Source opens');
        assert.equal(requests.filter((asset) => asset.includes('editorRuntime')).length, 0, 'No eager editor runtime');
        await page.evaluate(() => window.presentationProbe.setOpen(true));
        const editor = page.locator(source);
        const fold = editor.locator(disclosure);
        await fold.waitFor();
        assert.match(await fold.textContent(), /managedFields:/, 'Only the nominated key is folded');
        assert.equal(await line(editor, /find-me-in-the-fold/).count(), 0);
        assert.equal(await line(editor, /^spec:/).count(), 1, 'The next key remains visible');
        await page.evaluate(() => document.fonts.ready.then(() => undefined));
        await frames(page);
        const startup = await page.evaluate(() => ({ ...window.presentationProbe.status, bytes: window.presentationProbe.value.length }));
        const editorInstance = await editor.elementHandle();
        const unmarked = await editor.evaluate(geometry);
        const requestCount = requests.length;
        const workerCount = workers.length;
        const marks = editor.locator(rail);
        const chooseA = await setMarks(page, 'a', marks.first().waitFor());
        assert.equal(await marks.count(), 2, 'The inclusive range marks both lines');
        assert.equal(await marks.first().getAttribute('title'), rangeLabel);
        const dash = await marks.first().evaluate((el) => getComputedStyle(el, '::before').borderInlineStartStyle);
        assert.equal(dash, 'dashed');
        assert.deepEqual(await editor.evaluate(geometry), unmarked);
        const chooseB = await setMarks(page, 'b', editor.locator(`${rail}[title="Controller B — Update"]`).waitFor());
        assert.equal(await marks.count(), 1);
        assert.equal(await marks.first().evaluate((el) => getComputedStyle(el, '::before').borderInlineStartStyle), 'solid');
        assert.deepEqual(await editor.evaluate(geometry), unmarked);
        await setMarks(page, 'off', marks.first().waitFor({ state: 'detached' }));
        assert.deepEqual(await editor.evaluate(geometry), unmarked);
        assert.equal(await editor.evaluate((root, original) => root === original, editorInstance), true, 'Selection did not recreate the editor');
        assert.deepEqual([requests.length, workers.length], [requestCount, workerCount], 'No network or worker starts on mark selection');

        await page.evaluate(() => window.presentationProbe.refresh());
        await line(editor, /#\s+refresh\s+1/).waitFor();
        await fold.waitFor();
        assert.match(await fold.textContent(), /managedFields:/, 'Clean refresh preserves the collapsed view');
        await page.getByRole('button', { name: 'Find', exact: true }).click();
        await editor.locator('.find-widget').getByRole('textbox', { name: /^Find/ }).fill('find-me-in-the-fold');
        await line(editor, /find-me-in-the-fold/).waitFor();
        await page.keyboard.press('Escape');
        assert.equal(await fold.count(), 0, 'Find reveals matching folded text');
        await line(editor, /managedFields:/).click({ position: { x: 85, y: 8 } });
        await page.getByRole('button', { name: 'More editor actions' }).click();
        await page.getByRole('menuitem', { name: 'Fold region', exact: true }).click();
        await fold.waitFor();
        await editor.locator('.codicon-folding-collapsed').click();
        await line(editor, /find-me-in-the-fold/).waitFor();
        await page.evaluate(() => window.presentationProbe.refresh());
        await line(editor, /#\s+refresh\s+2/).waitFor();
        await frames(page);
        assert.equal(await fold.count(), 0, 'User expansion survives a clean refresh');

        await setMarks(page, 'a', marks.first().waitFor());
        await line(editor, /app:\s+echo/).click({ position: { x: 85, y: 8 } });
        await page.keyboard.press('Shift+F6');
        await page.keyboard.press('Enter');
        const annotation = page.getByRole('menuitem', { name: 'Line annotations' });
        await annotation.waitFor();
        await annotation.focus();
        await page.keyboard.press('Enter');
        const details = editor.locator('.monaco-editor-overlaymessage .message');
        await details.waitFor();
        assert.equal(await details.textContent(), rangeLabel, 'Keyboard detail shows plain-text owners and local cue');
        assert.equal(await page.locator('.monaco-aria-container [role="alert"]').allTextContents().then((labels) => labels.some((label) => label.includes('Controller A'))), true);
        await page.keyboard.press('Escape');
        await details.waitFor({ state: 'detached' });

        const opening = await page.evaluate(() => window.presentationProbe.value);
        const oldRailY = (await marks.first().boundingBox()).y;
        await page.evaluate(() => window.presentationProbe.setSnap(window.presentationProbe.value));
        await line(editor, /name:\s+editor-probe/).click({ position: { x: 75, y: 8 } });
        await page.keyboard.press('Meta+ArrowRight');
        await page.keyboard.press('Enter');
        await marks.first().waitFor({ state: 'detached' });
        assert.notEqual(await page.evaluate(() => window.presentationProbe.value), opening, 'A stale snapshot disappears after edit');
        const reanchorStart = await page.evaluate(() => {
          const start = performance.now();
          window.presentationProbe.setSnap(undefined);
          return start;
        });
        await marks.first().waitFor();
        assert.ok((await marks.first().boundingBox()).y > oldRailY, 'Fresh marks move down with the text');
        const reanchor = await page.evaluate((t) => Math.round((performance.now() - t) * 10) / 10, reanchorStart);
        await page.evaluate(() => window.presentationProbe.setView('review'));
        const diff = page.locator('[data-review] .monaco-diff-editor');
        await diff.waitFor();
        await diff.locator('.line-insert, .char-insert').first().waitFor({ state: 'attached' });
        assert.equal(await page.locator(rail).count(), 0, 'Review has no ownership marks');
        await page.evaluate(() => window.presentationProbe.setView('source'));
        await marks.first().waitFor();
        assert.equal(await fold.count(), 0, 'Review does not reset fold state');
        await editor.locator('.inputarea').focus();
        await page.keyboard.press('Meta+z');
        await page.waitForFunction((opening) => window.presentationProbe.value === opening, opening);

        const onFrames = await inputFrames(page, line(editor, /name:\s+editor-probe/));
        await setMarks(page, 'off', marks.first().waitFor({ state: 'detached' }));
        const offFrames = await inputFrames(page, line(editor, /name:/).first());
        assert.deepEqual(errors, []);
        await page.evaluate(() => window.presentationProbe.setOpen(false));
        await editor.waitFor({ state: 'detached' });
        assert.equal(await page.locator(rail).count(), 0, 'Closing Source removes its marks');
        await page.close();
        console.log(engine, variant || 'small&wide', JSON.stringify({ startup, chooseA, chooseB, reanchor, onFrames, offFrames, geometryShift: 0 }));
      }

      const page = await browser.newPage();
      page.setDefaultTimeout(5000);
      for (const variant of ['inexact', 'parent', 'peer', 'late', 'diagnostic']) {
        await page.goto(new URL(`${fixture}?${variant}`, url).href);
        const editor = page.locator(source);
        await editor.locator('.codicon-folding-expanded').first().waitFor({ state: 'attached' });
        await frames(page);
        if (variant === 'peer') {
          const peer = page.locator('[data-peer]');
          await peer.locator('.view-line').first().waitFor({ state: 'attached' });
          await setMarks(page, 'a', editor.locator(rail).first().waitFor());
          assert.equal(await peer.locator(rail).count(), 0, 'Marks cannot escape to an editor sharing the model');
          assert.equal(await peer.locator(disclosure).count(), 0, 'Folds cannot escape to a peer editor');
        } else if (variant === 'late') {
          await page.getByRole('button', { name: 'Find', exact: true }).click();
          await editor.locator('.find-widget.visible').waitFor();
          await page.evaluate(() => window.presentationProbe.setUnsafeFolds(true));
          await frames(page, 10);
          assert.equal(await editor.locator(disclosure).count(), 0, 'An open Find takes priority over an initial fold');
        } else if (variant === 'diagnostic') {
          await editor.locator(disclosure).waitFor();
          await page.getByRole('button', { name: 'Go to problem' }).click();
          await line(editor, /operation:\s+Invalid/).waitFor();
          assert.equal(await editor.locator(disclosure).count(), 0, 'Problem navigation opens the diagnostic’s folded line');
        } else {
          assert.equal(await editor.locator(disclosure).count(), 0, 'Inexact fold cannot collapse a parent or partial range');
        }
      }
      await page.close();
    } finally {
      await browser.close();
    }
  }
} finally {
  server.close();
  rmSync(output, { force: true, recursive: true });
}
