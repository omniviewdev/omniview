// Build the kit, then run with Node. Set NATIVE_PROBE to an isolated WKWebView launcher to include macOS.
// Compile bench/table/selection-native/native.swift for that launcher's nonpersistent WKWebView.
// PROBE_CASE runs one regression without the timing cases.
import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { buildEditorFixture } from './editor-fixture-build.mjs';
import { ENGINES } from './probe-lib.mjs';
import { serve } from './serve.mjs';

const fixture = 'packages/kit/probes/editor-presentation-fixture.html';
const lineEnd = process.platform === 'darwin' ? 'Meta+ArrowRight' : 'End';
const regression = process.env.PROBE_CASE;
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

async function more(page, name, role = 'menuitem') {
  await page.getByRole('button', { name: 'More editor actions' }).click();
  await page.getByRole(role, { name, exact: true }).click();
}

async function dragThumb(page, thumb, delta) {
  const { x, y, width, height } = await thumb.boundingBox();
  await page.mouse.move(x + width / 2, y + height / 2);
  await page.mouse.down();
  await page.mouse.move(x + width / 2, y + height / 2 + delta, { steps: 4 });
  await page.mouse.up();
}

async function inspectAnnotations(page, editor) {
  await line(editor, /app:\s+echo/).click({ position: { x: 85, y: 8 } });
  await page.keyboard.press('Shift+F6');
  await page.keyboard.press('Enter');
  const annotation = page.getByRole('menuitem', { name: 'Line annotations' });
  await annotation.focus();
  await page.keyboard.press('Enter');
  const details = editor.getByRole('region', { name: 'Line annotations' });
  await details.waitFor();
  return details;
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

async function exerciseActivity(page, editor) {
  const text = () => page.evaluate(() => window.presentationProbe.value);
  const field = editor.locator('.inputarea');
  const original = await text();
  const edited = `x${original}`;
  await field.focus();
  await page.keyboard.press('x');
  await page.waitForFunction((value) => window.presentationProbe.value === value, edited);
  for (let index = 0; index < 3; index++) {
    await page.keyboard.press('Shift+ArrowRight');
  }

  await page.evaluate(() => window.presentationProbe.setSourceVisibility('hidden'));
  await editor.waitFor({ state: 'hidden' });
  await page.evaluate(() => window.presentationProbe.setSourceVisibility('visible'));
  await field.focus();
  await page.keyboard.insertText('new');
  await page.waitForFunction((value) => window.presentationProbe.value !== value, edited);
  assert.equal(await text(), `x${original.replace(/^api/, 'new')}`, 'Typing replaces the selection that existed before Activity hid the tab');

  await page.keyboard.press('ControlOrMeta+z');
  await page.waitForFunction((value) => window.presentationProbe.value === value, edited);
  await page.keyboard.press('ControlOrMeta+z');
  await page.waitForFunction((value) => window.presentationProbe.value === value, original);

  await page.keyboard.insertText('# discarded draft\n');
  await page.waitForFunction((value) => window.presentationProbe.value !== value, original);
  await page.evaluate(() => window.presentationProbe.setSourceVisibility('hidden'));
  await editor.waitFor({ state: 'hidden' });
  await page.evaluate(() => window.presentationProbe.setSourceMounted(false));
  await page.locator('[data-source]').waitFor({ state: 'detached' });
  await page.evaluate(() => window.presentationProbe.reopenSource());
  await field.focus();
  await page.keyboard.press('ControlOrMeta+z');
  await frames(page);
  assert.equal(await text(), original, 'Closing an already hidden editor discards its undo history');
}

async function exerciseFixedSplit(page) {
  await page.evaluate(() => {
    window.presentationProbe.setLayout('split');
    window.presentationProbe.setView('review');
  });
  const review = page.locator('[data-review] .monaco-diff-editor');
  await review.locator('.editor.modified .view-line').first().waitFor();
  const panes = () => review.evaluate((root) => {
    const original = root.querySelector('.editor.original').getBoundingClientRect();
    const modified = root.querySelector('.editor.modified').getBoundingClientRect();
    return { width: root.clientWidth, original: original.width, modified: modified.width, offset: modified.x - original.x };
  });
  await frames(page);
  const fixed = await panes();
  assert.ok(fixed.width <= 900 && fixed.original > 100 && fixed.modified > 100 && fixed.offset >= fixed.original,
    'Explicit split keeps two visible panes side by side below the auto-inline breakpoint');

  await page.evaluate(() => window.presentationProbe.setLayout(undefined));
  await frames(page);
  assert.ok((await panes()).modified > fixed.modified, 'Removing the fixed layout restores automatic inline');

  await page.evaluate(() => {
    document.getElementById('root').setAttribute('data-wide', '');
    window.presentationProbe.setLayout('inline');
  });
  await frames(page);
  const fixedInline = await panes();
  assert.ok(fixedInline.width > 900 && fixedInline.modified > fixedInline.width * 0.9, 'Explicit inline stays inline on a wide pane');
  await page.evaluate(() => window.presentationProbe.setLayout(undefined));
  await frames(page);
  const automatic = await panes();
  assert.ok(automatic.original > 100 && automatic.offset >= automatic.original, 'Removing fixed inline restores automatic split on a wide pane');

  await more(page, 'Show changes inline', 'menuitemcheckbox');
  await page.evaluate(() => window.presentationProbe.setLayout('split'));
  await frames(page);
  assert.ok((await panes()).modified < fixedInline.modified, 'Fixed split overrides a manual inline choice');
  await page.evaluate(() => window.presentationProbe.setLayout(undefined));
  await frames(page);
  assert.equal((await panes()).modified, fixedInline.modified, 'Removing the override restores the prior manual inline choice');
}

async function exercisePeerToolbar(page, editor) {
  await page.getByRole('button', { name: 'Document diagnostics' }).waitFor();
  await page.evaluate(() => window.presentationProbe.setPeerOpen(true));
  const peer = page.locator('[data-peer] .monaco-editor');
  await peer.locator('.view-line').first().waitFor();
  const find = page.getByRole('button', { name: 'Find', exact: true });
  await find.click();
  await peer.locator('.find-widget.visible').waitFor();
  await page.keyboard.press('Escape');

  await page.evaluate(() => window.presentationProbe.reportDiagnostic());
  await editor.locator('.squiggly-warning, .squiggly-error').first().waitFor({ state: 'attached' });
  await find.click();
  const peerSearch = peer.locator('.find-widget.visible');
  await peerSearch.getByRole('textbox', { name: /^Find/ }).fill('ToolbarPeer');
  await peerSearch.locator('.matchesCount').filter({ hasText: '1 of 1' }).waitFor();
  await page.keyboard.press('Escape');

  await page.getByRole('button', { name: 'More editor actions' }).click();
  const oldCommand = page.getByRole('menuitem', { name: 'Go to line or column' });
  await oldCommand.waitFor();
  await page.evaluate(() => window.presentationProbe.setPeerOpen(false));
  await peer.waitFor({ state: 'detached' });
  await oldCommand.waitFor({ state: 'detached' });
  await page.getByRole('button', { name: 'Go to problem' }).waitFor();
  await find.click();
  const search = editor.locator('.find-widget.visible');
  await search.getByRole('textbox', { name: /^Find/ }).fill('example.test/api:1');
  await search.locator('.matchesCount').filter({ hasText: '1 of 1' }).waitFor();
  await page.keyboard.press('Escape');

  await find.focus();
  for (const width of [320, 949]) {
    await page.setViewportSize({ width, height: 800 });
    await frames(page);
    assert.ok(await find.evaluate(button => document.activeElement === button), 'Find stays focused when the toolbar resizes');
    assert.equal(await page.getByRole('button', { name: 'Symbols', exact: true }).count(), 0);
    const overflow = page.getByRole('button', { name: 'More editor actions' });
    await overflow.click();
    const menu = page.getByRole('menu', { name: 'More editor actions' });
    await menu.getByRole('menuitem', { name: 'Symbols', exact: true }).waitFor();
    assert.equal(await menu.getByRole('menuitem', { name: 'Find', exact: true }).count(), 0);
    await page.keyboard.press('Escape');
    await find.focus();
  }
}

async function exerciseReviewState(page, editor) {
  await page.evaluate(() => window.presentationProbe.setView('review'));
  const review = page.locator('[data-review] .monaco-diff-editor');
  await review.locator('.editor.modified .view-line').first().waitFor();
  await more(page, 'Wrap lines', 'menuitemcheckbox');
  await page.evaluate(() => window.presentationProbe.setView('source'));
  await line(editor, /^apiVersion:/).waitFor();

  await page.evaluate(() => window.presentationProbe.setView('review'));
  await review.locator('.editor.modified .view-line').first().waitFor();
  await page.getByRole('button', { name: 'More editor actions' }).click();
  await page.getByRole('menuitemcheckbox', { name: 'Wrap lines', checked: true }).waitFor();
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

const { output, cleanup } = buildEditorFixture(fixture);
let listener;
try {
  const { url, server } = await serve(output);
  listener = server;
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
      for (const variant of regression ? [] : ['', 'large&narrow']) {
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

        const pristine = await page.evaluate(() => window.presentationProbe.value);
        await line(editor, /name:\s+editor-probe/).click({ position: { x: 75, y: 8 } });
        await page.keyboard.press('x');
        await page.waitForFunction((pristine) => window.presentationProbe.value !== pristine, pristine);
        assert.match(await page.evaluate(() => window.presentationProbe.value), /find-me-in-the-fold/);
        await page.keyboard.press('ControlOrMeta+z');
        await page.waitForFunction((pristine) => window.presentationProbe.value === pristine, pristine);
        await page.evaluate(() => window.presentationProbe.refresh());
        await line(editor, /#\s+refresh\s+1/).waitFor();
        await fold.waitFor();
        assert.match(await fold.textContent(), /managedFields:/, 'Clean refresh preserves the collapsed view after Undo');
        await page.getByRole('button', { name: 'Find', exact: true }).click();
        await editor.locator('.find-widget').getByRole('textbox', { name: /^Find/ }).fill('find-me-in-the-fold');
        await line(editor, /find-me-in-the-fold/).waitFor();
        await page.keyboard.press('Escape');
        assert.equal(await fold.count(), 0, 'Find reveals matching folded text');
        await line(editor, /managedFields:/).click({ position: { x: 85, y: 8 } });
        await more(page, 'Fold region');
        await fold.waitFor();
        await editor.locator('.codicon-folding-collapsed').click();
        await line(editor, /find-me-in-the-fold/).waitFor();
        await page.evaluate(() => window.presentationProbe.refresh());
        await line(editor, /#\s+refresh\s+2/).waitFor();
        await frames(page);
        assert.equal(await fold.count(), 0, 'User expansion survives a clean refresh');

        await setMarks(page, 'a', marks.first().waitFor());
        const details = await inspectAnnotations(page, editor);
        assert.equal(await details.textContent(), rangeLabel, 'Keyboard detail shows plain-text owners and local cue');
        assert.equal(await details.evaluate((node) => document.getElementById(node.getAttribute('aria-describedby'))?.textContent), rangeLabel);
        assert.equal(await details.evaluate((node) => node === document.activeElement), true);
        await page.keyboard.press('Escape');
        await details.waitFor({ state: 'detached' });

        const opening = await page.evaluate(() => window.presentationProbe.value);
        const oldRailY = (await marks.first().boundingBox()).y;
        await page.evaluate(() => window.presentationProbe.setSnap(window.presentationProbe.value));
        await line(editor, /name:\s+editor-probe/).click({ position: { x: 75, y: 8 } });
        await page.keyboard.press(lineEnd);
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
        await page.keyboard.press('ControlOrMeta+z');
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
      await page.addInitScript(() => {
        if (!new URLSearchParams(location.search).has('review-state')) return;
        // Exercise the Review lifecycle with the WeakMap key rules of older engines.
        const set = WeakMap.prototype.set;
        WeakMap.prototype.set = function (key, value) {
          if (typeof key === 'symbol') throw new TypeError('Invalid value used as weak map key');
          return set.call(this, key, value);
        };
      });
      for (const variant of regression ? [regression] : [
        'activity', 'fixed-split', 'toolbar-peer', 'review-state', 'inexact', 'parent', 'peer', 'late', 'late-scroll', 'diagnostic', 'many', 'wrap', 'find-after-review',
      ]) {
        await page.goto(new URL(`${fixture}?${variant}`, url).href);
        const editor = page.locator(source);
        await editor.locator('.codicon-folding-expanded').first().waitFor({ state: 'attached' });
        await frames(page);
        if (variant === 'activity') {
          await exerciseActivity(page, editor);
        } else if (variant === 'fixed-split') {
          await exerciseFixedSplit(page);
        } else if (variant === 'toolbar-peer') {
          await exercisePeerToolbar(page, editor);
        } else if (variant === 'review-state') {
          await exerciseReviewState(page, editor);
        } else if (variant === 'peer') {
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
        } else if (variant === 'late-scroll') {
          const visibleTail = (root) => {
            const top = root.querySelector('.editor-scrollable').getBoundingClientRect().top;
            const row = [...root.querySelectorAll('.view-line')].find((line) => line.getBoundingClientRect().top >= top);
            return row?.textContent.includes('scroll-marker-') && { text: row.textContent, y: row.getBoundingClientRect().top };
          };
          const thumb = editor.locator('.editor-scrollable > .scrollbar.vertical > .slider');
          await editor.hover();
          await dragThumb(page, thumb, 200);
          await line(editor, /scroll-marker-/).first().waitFor({ state: 'attached' });
          await frames(page, 10);
          const anchor = await editor.evaluate(visibleTail);
          assert.ok(anchor, 'The viewport starts below the late fold');
          assert.equal(await line(editor, /^apiVersion:/).count(), 0, 'The initial caret is offscreen');
          const beforeFold = (await thumb.boundingBox()).height;
          await page.evaluate(() => window.presentationProbe.setUnsafeFolds(true));
          const thumbHandle = await thumb.elementHandle();
          await page.waitForFunction(({ thumb, before }) => thumb.getBoundingClientRect().height > before,
            { thumb: thumbHandle, before: beforeFold });
          await frames(page, 10);
          assert.deepEqual(await editor.evaluate(visibleTail), anchor, 'A late fold does not reveal the offscreen caret');
          await dragThumb(page, thumb, -200);
          await editor.locator(disclosure).waitFor();
        } else if (variant === 'diagnostic') {
          await editor.locator(disclosure).waitFor();
          await page.getByRole('button', { name: 'Go to problem' }).click();
          await line(editor, /operation:\s+Invalid/).waitFor();
          assert.equal(await editor.locator(disclosure).count(), 0, 'Problem navigation opens the diagnostic’s folded line');
        } else if (variant === 'many') {
          await setMarks(page, 'a', editor.locator(rail).first().waitFor());
          const details = await inspectAnnotations(page, editor);
          assert.match(await details.textContent(), /Controller 63/);
          assert.ok((await details.boundingBox()).height < (await editor.boundingBox()).height);
          await page.keyboard.press('PageDown');
          await page.waitForFunction(() => document.activeElement?.getAttribute('aria-label') === 'Line annotations' &&
            document.activeElement.scrollTop > 0);
          await page.keyboard.press('Escape');
          await details.waitFor({ state: 'detached' });
        } else if (variant === 'wrap') {
          const marks = editor.locator(rail);
          await setMarks(page, 'a', marks.first().waitFor());
          await more(page, 'Wrap lines', 'menuitemcheckbox');
          await line(editor, /unowned-parent:/).click({ position: { x: 85, y: 8 } });
          await more(page, 'Fold region');
          await line(editor, /unowned-parent:/).locator('.inline-folded').waitFor();
          assert.equal(await marks.count(), 0, 'A wrapped view never projects a hidden child mark onto its parent');
          await editor.locator('.codicon-folding-collapsed').click();
          await marks.first().waitFor();
        } else if (variant === 'find-after-review') {
          const concurrent = page.locator('[data-concurrent]');
          await concurrent.locator('.view-line').first().waitFor({ state: 'attached' });
          await page.evaluate(() => window.presentationProbe.setView('review'));
          const diff = page.locator('[data-review] .monaco-diff-editor');
          await diff.locator('.view-line').first().waitFor({ state: 'attached' });
          await page.evaluate(() => window.presentationProbe.refresh());
          await page.waitForFunction(() => window.presentationProbe.value.startsWith('# refresh 1\n'));
          await page.evaluate(() => window.presentationProbe.setView('source'));
          await diff.waitFor({ state: 'detached' });
          await line(editor, /#\s+refresh\s+1/).waitFor();
          await setMarks(page, 'a', editor.locator(rail).first().waitFor());
          await page.evaluate(() => window.presentationProbe.refresh());
          await line(editor, /#\s+refresh\s+2/).waitFor();

          const primary = page.locator('[data-ov-editor-workspace]').first();
          for (const [workspace, pattern] of [[primary, 'find-me-in-the-fold'], [concurrent, 'concurrent-workspace']]) {
            await workspace.getByRole('button', { name: 'Find', exact: true }).click();
            const find = workspace.locator('.find-widget.visible');
            await find.getByRole('textbox', { name: /^Find/ }).fill(pattern);
            await find.locator('.matchesCount').filter({ hasText: '1 of 1' }).waitFor();
            await page.keyboard.press('Escape');
          }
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
  listener?.close();
  cleanup();
}
