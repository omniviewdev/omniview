// pnpm --filter @omniviewdev/kit run build && node packages/kit/probes/editor-probe.mjs
// EDITOR_KIT_DIST points to a separately built kit. REPORT retains every frame, not just the summary.
// Timings are observations, not machine-dependent pass/fail budgets.
import { writeFileSync } from 'node:fs';
import { buildEditorFixture } from './editor-fixture-build.mjs';
import { ENGINES } from './probe-lib.mjs';
import { serve } from './serve.mjs';

const fixture = 'packages/kit/probes/editor-fixture.html';
const editorSelector = '[data-ov-editor-input] .monaco-editor[role="code"]';
const hoverSelector = '[widgetid="editor.contrib.resizableContentHoverWidget"] > .monaco-hover';
const shownHover = `${hoverSelector}:not(.hidden)`;
const editorThumb = '.editor-scrollable > .scrollbar.vertical > .slider';
const descriptionStart = 'List of ports to expose from the container.';
const descriptionEnd = 'Cannot be updated.';
const viewports = {
  '1440x900': { width: 1440, height: 900 },
  '1280x800': { width: 1280, height: 800 },
};
const away = { x: 1, y: 1 };
const controls = {
  'hover-fade': {
    check: 'hover-opaque',
    // The editor omits CodeLens and its `fadein` keyframes. Make the test
    // independent of that contribution so it really fades the content hover.
    css: `@keyframes probe-hover-fade { from { opacity: 0; } to { opacity: 1; } }
    .monaco-editor ${hoverSelector} {
      animation: probe-hover-fade 100ms linear;
    }`,
  },
  'hover-thumb-frame': { check: 'hover-thumb-frame' },
  'find-small-close-glyph': {
    check: 'find-glyph',
    css: '.monaco-editor .find-widget > .button.codicon-widget-close { font-size: 16px; }',
  },
};
const control = process.env.NEGATIVE_CONTROL;
if (control && !Object.hasOwn(controls, control))
  throw new Error(`Unknown negative control: ${control}`);

/** The command key the editor listens for: it reads the user agent, and Playwright's WebKit says Macintosh on Linux too, where `ControlOrMeta` presses Control. */
const commandKey = (page) =>
  page.evaluate(() => (navigator.userAgent.includes('Macintosh') ? 'Meta' : 'Control'));

const frames = (page, count) =>
  page.evaluate(
    (n) =>
      new Promise((resolve) => {
        const tick = () => (--n ? requestAnimationFrame(tick) : resolve());
        requestAnimationFrame(tick);
      }),
    count,
  );

async function foldManagedFields(page, editor) {
  const line = editor.locator('.view-lines > .view-line').filter({ hasText: /^\s*managedFields:/ });
  const bounds = await line.boundingBox();
  const icon = await (
    await page.waitForFunction(
      ({ selector, y }) => {
        for (const target of document.querySelectorAll(`${selector} .codicon-folding-expanded`)) {
          const box = target.getBoundingClientRect();
          if (box.top <= y && y < box.bottom) return { x: box.x + box.width / 2, y };
        }
        return null;
      },
      { selector: editorSelector, y: bounds.y + bounds.height / 2 },
      { timeout: 5000 },
    )
  ).jsonValue();
  await page.mouse.move(icon.x, icon.y);
  await page.mouse.click(icon.x, icon.y);
  await line.locator('.inline-folded').waitFor({ state: 'attached' });
  await page.mouse.move(away.x, away.y);
  await frames(page, 4);
  return bounds;
}

function captureFrames({ selector, hoverSelector, prefix, shrinkThumb }) {
  const editor = document.querySelector(selector);
  const viewport = editor.parentElement;
  const scrollport = editor.closest('.scrollport');
  const documentScroll = document.scrollingElement;
  const scrollable = editor.querySelector('.editor-scrollable');
  // Monaco renders its logical scrollHeight as this layer's height (capped at 1,000,000px).
  const margin = editor.querySelector('.margin-view-overlays');
  // The hover owns a separate scrollbar. Do not accidentally switch to that track.
  const track = scrollable.querySelector(':scope > .scrollbar.vertical');
  const thumb = track.querySelector('.slider');
  const rect = (node) => {
    const box = node.getBoundingClientRect();
    return [box.x, box.y, box.width, box.height];
  };
  const capture = { frames: [], enter: null, leave: null };
  const move = (event) => {
    if (event.target.closest('.view-line')?.textContent.trimStart().startsWith('ports:')) {
      capture.enter ??= performance.now();
    } else if (capture.enter !== null && !editor.contains(event.target)) {
      capture.leave ??= performance.now();
    }
  };
  document.addEventListener('mousemove', move, true);
  let raf;
  let thumbScale;
  const tick = (timestamp) => {
    const hover = editor.querySelector(hoverSelector);
    const box = hover && rect(hover);
    const shown =
      box && box[2] > 0 && box[3] > 0 && getComputedStyle(hover).visibility === 'visible';
    const schema = !!shown && hover.textContent.includes(prefix);
    const content = shown && hover.querySelector('.monaco-hover-content');
    const hoverTrack = shown && hover.querySelector('.scrollbar.vertical');
    capture.frames.push({
      timestamp,
      time: performance.now(),
      editor: rect(editor),
      viewport: rect(viewport),
      scrollHeight: Number.parseInt(margin.style.height, 10),
      document: [innerWidth, innerHeight, documentScroll.scrollHeight, documentScroll.scrollTop],
      scrollable: [
        scrollable.clientWidth,
        scrollable.clientHeight,
        scrollable.scrollHeight,
        scrollable.scrollTop,
      ],
      scrollport: [
        scrollport.clientWidth,
        scrollport.clientHeight,
        scrollport.scrollWidth,
        scrollport.scrollHeight,
      ],
      track: rect(track),
      thumb: rect(thumb),
      trackOpacity: getComputedStyle(track).opacity,
      hover: shown ? box : null,
      schema,
      hoverScroll: content
        ? [content.clientWidth, content.clientHeight, content.scrollWidth, content.scrollHeight]
        : null,
      hoverThumb: hoverTrack ? rect(hoverTrack.querySelector('.slider')) : null,
      hoverThumbOpacity: hoverTrack ? getComputedStyle(hoverTrack).opacity : null,
      hoverOpacity: shown ? getComputedStyle(hover).opacity : null,
    });
    // Plant an actual one-frame paint change, not a fake measurement.
    if (thumbScale !== undefined) {
      thumb.style.scale = thumbScale;
      thumbScale = undefined;
    } else if (shrinkThumb && schema) {
      thumbScale = thumb.style.scale;
      thumb.style.scale = '1 0.5';
      shrinkThumb = false;
    }
    raf = requestAnimationFrame(tick);
  };
  raf = requestAnimationFrame(tick);
  window.editorCapture = capture;
  window.stopEditorCapture = () => {
    cancelAnimationFrame(raf);
    document.removeEventListener('mousemove', move, true);
    return capture;
  };
}

async function hoverSample(page, anchor) {
  await page.evaluate(captureFrames, {
    selector: editorSelector,
    hoverSelector: shownHover,
    prefix: descriptionStart,
    shrinkThumb: control === 'hover-thumb-frame',
  });
  await frames(page, 6);
  await page.mouse.move(anchor.x, anchor.y);
  await page.waitForFunction(() => window.editorCapture.frames.at(-1)?.schema, null, {
    timeout: 5000,
  });
  const text = await page.locator(`${editorSelector} ${shownHover}`).innerText();
  await frames(page, 8);
  await page.mouse.move(away.x, away.y);
  await page.waitForFunction(
    () => window.editorCapture.leave !== null && !window.editorCapture.frames.at(-1)?.hover,
    null,
    { timeout: 5000 },
  );
  await frames(page, 8);
  return { text, ...(await page.evaluate(() => window.stopEditorCapture())) };
}

async function exerciseHoverScroll(page, editor, anchor, verify) {
  await page.mouse.move(anchor.x, anchor.y);
  const popup = editor.locator(shownHover);
  const description = popup.filter({ hasText: descriptionEnd });
  await description.waitFor();
  const readable = await description.evaluate((node) => {
    const { left, right, top, height } = node.getBoundingClientRect();
    return [left + 4, right - 4].every((x) =>
      node.contains(document.elementFromPoint(x, top + height / 2)),
    );
  });
  verify('hover is not clipped at its edges', readable);
  const { y } = await editor.locator(editorThumb).boundingBox();
  await page.mouse.wheel(0, 120);
  await page.waitForFunction(
    ({ selector, y }) => document.querySelector(selector).getBoundingClientRect().y > y,
    { selector: `${editorSelector} ${editorThumb}`, y },
    { timeout: 5000 },
  );
  await popup.waitFor({ state: 'hidden', timeout: 5000 });
  await page.mouse.move(away.x, away.y);
}

async function exerciseOuterScroll(browser, url, verify) {
  const page = await browser.newPage({ viewport: viewports['1280x800'], deviceScaleFactor: 1 });
  try {
    page.on('pageerror', (error) => verify(error.message, false));
    await page.goto(`${new URL(fixture, url).href}?outer-scroll`);
    const editor = page.locator(editorSelector);
    await editor.locator('.view-line').first().waitFor();
    await foldManagedFields(page, editor);
    const policy = editor.locator('.view-line').filter({ hasText: /^\s*imagePullPolicy:\s*$/ });
    const box = await policy.boundingBox();
    await page.mouse.click(box.x + 220, box.y + box.height / 2);
    await page.keyboard.press('Control+Space');
    const suggestion = editor.locator('.suggest-widget.visible');
    await suggestion.filter({ hasText: 'IfNotPresent' }).waitFor({ timeout: 5000 });

    // Wheel over the kit toolbar, not the editor. This must change the outer scrollport.
    const toolbar = await page.locator('[data-ov-editor-toolbar]').boundingBox();
    await page.mouse.move(toolbar.x + 8, toolbar.y + 8);
    const before = await suggestion.boundingBox();
    if (!before) throw new Error('Suggestion disappeared before the outer scroll');
    const lineBefore = await policy.boundingBox();
    const scrollport = page.locator('.scrollport');
    const start = await scrollport.evaluate((node) => node.scrollTop);
    await page.mouse.wheel(0, 64);
    await page.waitForFunction(
      (top) => document.querySelector('.scrollport').scrollTop > top,
      start,
      { timeout: 5000 },
    );
    await frames(page, 3);
    const scrollTop = await scrollport.evaluate((node) => node.scrollTop);
    const after = (await suggestion.isVisible()) ? await suggestion.boundingBox() : null;
    const lineAfter = await policy.boundingBox();
    const aligned =
      !after ||
      (lineAfter &&
        Math.min(
          Math.abs(after.y - lineAfter.y - lineAfter.height),
          Math.abs(after.y + after.height - lineAfter.y),
        ) <= 2);
    verify('outer scroll dismisses or keeps the suggestion anchored to its line', aligned);
    await page.keyboard.press('Escape');
    await suggestion.waitFor({ state: 'hidden', timeout: 5000 });
    return { scrollDelta: scrollTop - start, before, after, lineBefore, lineAfter };
  } finally {
    await page.context().close();
  }
}

// A watched object: its text is replaced from outside while the person reads, selects, folds or composes.
const watched = (revision, { added = 0, below = 0, phase = 'Pending' } = {}) => `apiVersion: v1
kind: Pod
metadata:
  name: watched
  resourceVersion: "${revision}"
${Array.from({ length: added }, (_, i) => `  generated-${i}: added\n`).join('')}  managedFields:
    - manager: probe
      time: "${revision}"
      operation: Update
spec:
  containers:
    - name: api
      image: example.test/api:1
      env:
${Array.from({ length: 80 }, (_, i) => `        - name: SETTING_${i}\n          value: "${i}"\n`).join('')}status:
  phase: ${phase}
${Array.from({ length: below }, (_, i) => `  below-${i}: added\n`).join('')}`;

async function exerciseUpdates(browser, engine, url, verify) {
  const open = async (query) => {
    const page = await browser.newPage({ viewport: viewports['1280x800'], deviceScaleFactor: 1 });
    page.on('pageerror', (error) => verify(error.message, false));
    await page.goto(`${new URL(fixture, url).href}?${query}`);
    const editor = page.locator(editorSelector);
    await editor.locator('.view-line').first().waitFor();
    await page.evaluate(() => document.fonts.ready.then(() => undefined));
    await frames(page, 2);
    return { page, editor };
  };
  const set = async (page, text) => {
    await page.evaluate((next) => window.editorUpdate.set(next), text);
    await frames(page, 3);
  };
  const value = (page) => page.evaluate(() => window.editorUpdate.value);
  const lineOf = (editor, pattern) =>
    editor.locator('.view-line').filter({ hasText: pattern }).first();

  // The caret on line 10, then a selection, while 3 lines are added above and 1 below.
  {
    const { page, editor } = await open('update');
    await set(page, watched(1));
    const tenth = watched(1).split('\n')[9];
    await lineOf(editor, /^\s*spec:\s*$/).click();
    await page.keyboard.press('End');
    for (let line = watched(1).split('\n').indexOf('spec:') + 1; line > 10; line--)
      await page.keyboard.press('ArrowUp');
    await page.keyboard.press('End');
    await set(page, watched(2, { added: 3, below: 1 }));
    await page.keyboard.type('Z');
    await frames(page, 2);
    verify(
      'the caret stays on line 10 while lines are added above and below',
      (await value(page)).split('\n')[12] === `${tenth}Z`,
    );

    await lineOf(editor, /image:/).click();
    await page.keyboard.press('End');
    await page.keyboard.press('Shift+Home');
    await set(page, watched(3, { added: 6, below: 2, phase: 'Running' }));
    await page.keyboard.type('Q');
    await frames(page, 2);
    verify('the selection is kept', (await value(page)).split('\n').includes('      Q'));
    await page.context().close();
  }

  // Scrolled to the middle with a fold, through 20 updates, writable and read-only.
  for (const query of ['update', 'update&read-only']) {
    const { page, editor } = await open(query);
    await set(page, watched(1));
    await foldManagedFields(page, editor);
    const box = await editor.boundingBox();
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    // The engines scale a wheel step differently: turn until the middle of the list is in view.
    for (let turn = 0; turn < 40 && !(await lineOf(editor, /SETTING_30$/).count()); turn++) {
      await page.mouse.wheel(0, 300);
      await frames(page, 6);
    }
    await frames(page, 30);
    const shown = () =>
      editor.evaluate((root) => {
        const top = root.getBoundingClientRect().top;
        return [...root.querySelectorAll('.view-line')]
          .map((line) => ({ text: line.textContent, y: line.getBoundingClientRect().top - top }))
          .filter((line) => line.y >= -1 && line.y < root.clientHeight - 20)
          .sort((a, b) => a.y - b.y);
      });
    const before = JSON.stringify(await shown());
    verify(
      `${query}: the editor is scrolled to the middle`,
      !before.includes('apiVersion') && before.includes('SETTING_'),
    );
    let still = 0;
    for (let revision = 2; revision <= 21; revision++) {
      await set(
        page,
        watched(revision, {
          added: revision >> 1,
          below: revision % 3,
          phase: `Running-${revision}`,
        }),
      );
      if (JSON.stringify(await shown()) === before) still++;
    }
    verify(`${query}: the visible lines stay through 20 updates (${still} of 20)`, still === 20);
    for (let turn = 0; turn < 40 && !(await lineOf(editor, /apiVersion:/).count()); turn++) {
      await page.mouse.wheel(0, -1_000);
      await frames(page, 6);
    }
    await lineOf(editor, /resourceVersion:\s*"21"/).waitFor();
    await frames(page, 6);
    verify(
      `${query}: the fold stays closed`,
      (await lineOf(editor, /managedFields:/)
        .locator('.inline-folded')
        .count()) === 1,
    );
    await page.context().close();
  }

  // A last line without a line break, under the caret, when a line is added after it; then a text of 1 MB.
  {
    const { page, editor } = await open('update');
    await set(page, 'first: 1\r\nlast: "😀"');
    await lineOf(editor, /last:/).click();
    await page.keyboard.press('End');
    await set(page, 'first: 2\r\nlast: "😀"\r\nadded: 3');
    await page.keyboard.type('Z');
    await frames(page, 2);
    verify(
      'the caret stays at the end of a last line that had no line break',
      (await value(page)) === 'first: 2\r\nlast: "😀"Z\r\nadded: 3',
    );

    const large = (changed) =>
      Array.from(
        { length: 32_000 },
        (_, i) => `key_${i}: ${i === 3 ? changed : 'a value of some length'}`,
      ).join('\n');
    verify('the large text is 1 MB', large('a').length >= 1_000_000);
    await set(page, large('a'));
    await lineOf(editor, /key_8:/).click();
    await page.keyboard.press('End');
    await set(page, large('b'));
    await page.keyboard.type('Z');
    await frames(page, 2);
    verify(
      'an update of one line in 1 MB keeps the caret',
      (await value(page)).includes('key_8: a value of some lengthZ\nkey_9:'),
    );
    await page.context().close();
  }

  // What the caller is told of typing, a paste, Undo, Redo and a text that arrives.
  {
    const { page, editor } = await open('update');
    await set(page, watched(1));
    await lineOf(editor, /image:/).click();
    await page.keyboard.press('End');
    const told = () => page.evaluate(() => window.editorUpdate.history);
    const step = async (act) => {
      const from = (await told()).length;
      await act();
      await frames(page, 3);
      return JSON.stringify([...new Set((await told()).slice(from))]);
    };
    verify('typing is not history', (await step(() => page.keyboard.type('a'))) === '[false]');
    // A paste made here, so that the machine's clipboard is neither read nor written.
    verify(
      'a paste is not history',
      (await step(() =>
        editor.locator('textarea.inputarea').evaluate((area) => {
          const clipboardData = new DataTransfer();
          clipboardData.setData('text/plain', 'PASTED');
          area.dispatchEvent(
            new ClipboardEvent('paste', { clipboardData, bubbles: true, cancelable: true }),
          );
        }),
      )) === '[false]' && (await value(page)).includes('PASTED'),
    );
    const command = await commandKey(page);
    verify(
      'Undo is history',
      (await step(() => page.keyboard.press(`${command}+z`))) === '[true]' &&
        !(await value(page)).includes('PASTED'),
    );
    verify(
      'Redo is history',
      (await step(() => page.keyboard.press(`${command}+Shift+z`))) === '[true]' &&
        (await value(page)).includes('PASTED'),
    );
    verify(
      'a text that arrives is not told',
      (await step(async () =>
        set(page, (await value(page)).replace('phase: Pending', 'phase: Running')),
      )) === '[]',
    );
    await page.context().close();
  }

  // Playwright can only compose through Chromium's protocol.
  if (engine === 'chromium') {
    const { page, editor } = await open('update');
    await set(page, watched(1));
    const session = await page.context().newCDPSession(page);
    const compose = (text) =>
      session.send('Input.imeSetComposition', {
        text,
        selectionStart: text.length,
        selectionEnd: text.length,
      });
    await lineOf(editor, /image:/).click();
    await page.keyboard.press('End');
    await compose('に');
    await frames(page, 2);
    const composing = await value(page);
    await set(page, composing.replace('resourceVersion: "1"', 'resourceVersion: "2"'));
    const drawn = await lineOf(editor, /resourceVersion:/).textContent();
    verify(
      'an update waits while the person composes',
      drawn.includes('"1"') && (await value(page)).includes('resourceVersion: "2"'),
    );
    await compose('にほ');
    await session.send('Input.insertText', { text: '日本' });
    await frames(page, 3);
    verify(
      'what is composed after an update is kept whole',
      (await value(page)).includes('image: example.test/api:1日本\n'),
    );
    await page.context().close();
  }
}

// What a caller puts in the lane (its commands, and the problem indicator) stands at the end of it, whether or not the lane draws an identity.
async function exerciseLane(browser, url, verify) {
  const measure = async (query) => {
    const page = await browser.newPage({ viewport: viewports['1440x900'], deviceScaleFactor: 1 });
    page.on('pageerror', (error) => verify(error.message, false));
    await page.goto(`${new URL(fixture, url).href}?${query}`);
    await page.locator(editorSelector).locator('.view-line').first().waitFor();
    // The caller's part is what stands between the editor's own Symbols and its menu: a problem indicator, or the caller's command.
    const gaps = await (
      await page.waitForFunction(
        () => {
          const buttons = [...document.querySelectorAll('[data-ov-editor-toolbar] button')].filter(
            (button) => button.getClientRects().length,
          );
          const symbols = buttons.findIndex(
            (button) => button.getAttribute('aria-label') === 'Symbols',
          );
          const more = buttons.findIndex(
            (button) => button.getAttribute('aria-label') === 'More editor actions',
          );
          if (symbols < 0 || more < symbols + 2) return null;
          const box = (index) => buttons[index].getBoundingClientRect();
          return {
            before: box(symbols + 1).left - box(symbols).right,
            after: box(more).left - box(more - 1).right,
          };
        },
        null,
        { timeout: 10_000 },
      )
    ).jsonValue();
    await page.context().close();
    return gaps;
  };
  const named = await measure('');
  verify(
    `beside an identity the caller's part follows the editor's own commands at the end (${Math.round(named.before)} px, ${Math.round(named.after)} px)`,
    named.before <= 9 && named.after <= 9,
  );
  const unnamed = await measure('commands');
  verify(
    `without an identity the caller's commands stand at the end (${Math.round(unnamed.before)} px, ${Math.round(unnamed.after)} px)`,
    unnamed.before > 100 && unnamed.after <= 9,
  );
}

// A folded region that grows, by a save or by another writer, moves nothing the person sees: the line of the caret stays at its height.
async function exerciseGrowth(browser, url, verify) {
  for (const [where, turns, marked] of [
    ['before the region', 0, /labels:/],
    ['after the region', 0, /image:/],
    ['with the region out of view above', 1, /SETTING_20$/],
  ]) {
    const page = await browser.newPage({ viewport: viewports['1280x800'], deviceScaleFactor: 1 });
    page.on('pageerror', (error) => verify(error.message, false));
    await page.goto(`${new URL(fixture, url).href}?stored`);
    const editor = page.locator(editorSelector);
    await editor.locator('.inline-folded').waitFor({ state: 'attached' });
    await page.evaluate(() => document.fonts.ready.then(() => undefined));
    await frames(page, 4);
    const line = editor.locator('.view-line').filter({ hasText: marked }).first();
    const box = await editor.boundingBox();
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    // Down to the marked line, or a few lines from the top so that the view is not held by the document's first line.
    for (let turn = 0; turn < 80 && (turns ? !(await line.count()) : turn < 1); turn++) {
      await page.mouse.wheel(0, turns ? 120 : 40);
      await frames(page, 6);
    }
    await frames(page, 30);
    await line.click();
    await frames(page, 4);
    const height = async () => Math.round((await line.boundingBox()).y);
    const rest = await height();
    const moved = [];
    for (let writer = 1; writer <= 4; writer++) {
      const entry = `    - manager: writer-${writer}\n      operation: Apply\n      apiVersion: v1\n      fieldsType: FieldsV1\n      fieldsV1:\n        f:data: {}\n      subresource: status\n      time: "${writer}"\n`;
      await page.evaluate(
        ([added]) =>
          window.editorStored.save(
            window.editorStored.value.replace('\nspec:\n', `\n${added}spec:\n`),
          ),
        [entry],
      );
      // At once, and after the language has read the text again.
      for (const wait of [2, 40]) {
        await frames(page, wait);
        moved.push((await height()) - rest);
      }
    }
    verify(
      `${where}, the caret's line stays at its height as the region grows (moved ${[...new Set(moved)].join(', ')} px)`,
      moved.every((by) => by === 0),
    );
    await page.context().close();
  }
}

// What a caller that saves relies on: the stored text is where undo begins, its folded region stays folded as it grows, and a comparison opens at its change.
async function exerciseStored(browser, url, verify) {
  const open = async (query) => {
    const page = await browser.newPage({ viewport: viewports['1280x800'], deviceScaleFactor: 1 });
    page.on('pageerror', (error) => verify(error.message, false));
    await page.goto(`${new URL(fixture, url).href}?${query}`);
    await page.locator('.monaco-editor .view-line').first().waitFor();
    await page.evaluate(() => document.fonts.ready.then(() => undefined));
    await frames(page, 4);
    return page;
  };
  const page = await open('stored');
  const editor = page.locator(editorSelector);
  const value = () => page.evaluate(() => window.editorStored.value);
  const save = async (text) => {
    await page.evaluate((next) => window.editorStored.save(next), text);
    await frames(page, 3);
  };
  const folded = () => editor.locator('.inline-folded').count();
  const seen = () => editor.innerText();
  await editor.locator('.inline-folded').waitFor({ state: 'attached' });
  // A newer stored text: two lines above the region, and another writer's entry at the end of it.
  const next = (await value())
    .replace('  managedFields:\n', '  generation: 2\n  revision: 2\n  managedFields:\n')
    .replace('\nspec:\n', '\n    - manager: other\n      operation: Apply\nspec:\n');
  await save(next);
  verify(
    'the region is folded as soon as it has grown',
    (await folded()) === 1 && !(await seen()).includes('other'),
  );
  await frames(page, 40);
  verify(
    'the region stays folded once the language has read it again',
    (await folded()) === 1 && !(await seen()).includes('other'),
  );
  await editor
    .locator('.view-line')
    .filter({ hasText: /image:/ })
    .first()
    .click();
  await page.keyboard.press('End');
  await page.keyboard.type('Z');
  const command = await commandKey(page);
  for (let press = 0; press < 6; press++) await page.keyboard.press(`${command}+z`);
  await frames(page, 3);
  verify('undo goes no further back than the stored text', (await value()) === next);
  for (let press = 0; press < 6; press++) await page.keyboard.press(`${command}+Shift+z`);
  await frames(page, 3);
  verify('redo brings back what was typed', (await value()).includes('example.test/api:1Z'));
  await page.context().close();

  const compared = await open('diff');
  await compared
    .locator('.monaco-diff-editor .editor.modified .view-line')
    .filter({ hasText: /changed/ })
    .first()
    .waitFor({ state: 'visible', timeout: 5000 })
    .then(
      () => verify('a comparison opens at its first change', true),
      () => verify('a comparison opens at its first change', false),
    );
  await compared.context().close();
}

const rounded = (n) => Math.round(n * 10) / 10;
const span = (points) => [Math.min(...points), Math.max(...points)].map(rounded);

function recap(sample) {
  const { frames: captured, enter, leave } = sample;
  const first = captured.findIndex((frame) => frame.schema);
  const visible = captured.filter((frame) => frame.hover);
  const opaque = visible.find((frame) => Number(frame.hoverOpacity) >= 0.99);
  const gone = captured.find(
    (frame, index) => index > first && frame.time >= leave && !frame.hover,
  );
  const gap = (start, end) =>
    Math.max(
      0,
      ...captured.flatMap((frame, index) =>
        index > 0 && frame.time >= start && captured[index - 1].time <= end
          ? [frame.timestamp - captured[index - 1].timestamp]
          : [],
      ),
    );
  return {
    frameCount: captured.length,
    firstHoverMs: rounded(captured[first].time - enter),
    dismissMs: rounded(gone.time - leave),
    firstOpaqueMs: opaque ? rounded(opaque.time - enter) : null,
    idleMaxGapMs: rounded(gap(0, enter)),
    hoverMaxGapMs: rounded(gap(enter, captured[first].time)),
    shownMaxGapMs: rounded(gap(captured[first].time, leave)),
    dismissMaxGapMs: rounded(gap(leave, gone.time)),
    editor: captured[0].editor,
    viewport: captured[0].viewport,
    scrollHeight: span(captured.map((frame) => frame.scrollHeight)),
    thumbHeight: span(captured.map((frame) => frame.thumb[3])),
    hover: captured[first].hover,
    hoverContent: captured[first].hoverScroll,
    hoverThumbOpacity: span(visible.map((frame) => Number(frame.hoverThumbOpacity))),
    document: captured[0].document,
    editorClient: captured[0].scrollable.slice(0, 2),
    scrollport: captured[0].scrollport,
  };
}

async function findGeometry(page, find) {
  const names = ['previous', 'next', 'widget-close'];
  const selectors = names.map(
    (name) => `.codicon-${name === 'widget-close' ? name : `find-${name}-match`}`,
  );
  const metrics = await find.evaluate((node, targets) => {
    const fill = getComputedStyle(node).backgroundColor.match(/\d+/g).slice(0, 3).map(Number);
    return targets.map((css) => {
      const button = node.querySelector(css);
      const { x, y, width, height } = button.getBoundingClientRect();
      return {
        x,
        y,
        width,
        height,
        fill,
        role: button.getAttribute('role'),
        label: button.getAttribute('aria-label'),
        tabIndex: button.tabIndex,
      };
    });
  }, selectors);
  const x = Math.floor(Math.min(...metrics.map((target) => target.x)));
  const y = Math.floor(Math.min(...metrics.map((target) => target.y)));
  const right = Math.ceil(Math.max(...metrics.map((target) => target.x + target.width)));
  const bottom = Math.ceil(Math.max(...metrics.map((target) => target.y + target.height)));
  const png = await page.screenshot({ clip: { x, y, width: right - x, height: bottom - y } });
  const ink = await page.evaluate(
    async ({ base64, x, y, targets }) => {
      const image = new Image();
      image.src = `data:image/png;base64,${base64}`;
      await image.decode();
      const canvas = document.createElement('canvas');
      canvas.width = image.width;
      canvas.height = image.height;
      const context = canvas.getContext('2d');
      context.drawImage(image, 0, 0);
      const { data } = context.getImageData(0, 0, image.width, image.height);
      return targets.map((target) => {
        let x0 = Infinity;
        let y0 = Infinity;
        let x1 = -Infinity;
        let y1 = -Infinity;
        for (let row = Math.ceil(target.y - y); row < target.y + target.height - y; row++) {
          for (let col = Math.ceil(target.x - x); col < target.x + target.width - x; col++) {
            const offset = (row * image.width + col) * 4;
            if (!target.fill.some((channel, i) => Math.abs(channel - data[offset + i]) > 56))
              continue;
            x0 = Math.min(x0, col);
            y0 = Math.min(y0, row);
            x1 = Math.max(x1, col);
            y1 = Math.max(y1, row);
          }
        }
        return Number.isFinite(x0) ? [x + x0, y + y0, x1 - x0 + 1, y1 - y0 + 1] : null;
      });
    },
    { base64: png.toString('base64'), x, y, targets: metrics },
  );
  return Object.fromEntries(names.map((name, i) => [name, { ...metrics[i], ink: ink[i] }]));
}

async function exerciseFind(page, editor, verify) {
  const find = editor.locator('.find-widget');
  const visible = editor.locator('.find-widget.visible');
  const open = async () => {
    await page.getByRole('button', { name: 'Find', exact: true }).click();
    await visible.waitFor();
    await page.mouse.move(away.x, away.y);
    await find.evaluate((node) =>
      Promise.all(node.getAnimations().map((animation) => animation.finished)),
    );
    await frames(page, 2);
  };
  await open();
  const field = find.getByRole('textbox', { name: /^Find/ });
  await field.fill('containerPort');
  await find.locator('.matchesCount').filter({ hasText: /of 2/ }).waitFor();
  const data = await findGeometry(page, find);
  const close = find.getByRole('button', { name: /^Close/ });
  const next = find.getByRole('button', { name: /^Next Match/i });
  const previous = find.getByRole('button', { name: /^Previous Match/i });
  const count = find.locator('.matchesCount');
  const match = await count.innerText();
  await next.click();
  const advanced = await count.innerText();
  verify('Find next changes match', advanced !== match);
  await previous.click();
  verify('Find previous restores match', (await count.innerText()) === match);
  await find.getByRole('button', { name: /^Toggle Replace/i }).click();
  const replacePart = find.locator('.replace-part');
  const replacement = replacePart.getByRole('textbox', { name: /^Replace/i });
  await replacement.fill('servicePort');
  const replace = replacePart.getByRole('button', { name: /^Replace(?: \(|$)/ });
  const replaceAll = replacePart.getByRole('button', { name: /^Replace All/ });
  const [replaceBox, allBox] = await Promise.all([replace.boundingBox(), replaceAll.boundingBox()]);
  verify(
    'expanded Find actions have matching 22px targets',
    [replaceBox, allBox].every((box) => box?.width === 22 && box.height === 22) &&
      Math.abs(replaceBox.y - allBox.y) <= 0.5,
  );
  data.expanded = {
    navigation: await findGeometry(page, find),
    replace: replaceBox,
    replaceAll: allBox,
  };
  await replace.click();
  await count.filter({ hasText: /of 1/ }).waitFor();
  await replaceAll.click();
  await count.filter({ hasText: 'No results' }).waitFor();
  await close.click();
  await visible.waitFor({ state: 'hidden' });
  await open();
  await close.focus();
  await page.keyboard.press('Enter');
  await visible.waitFor({ state: 'hidden' });
  await open();
  await page.keyboard.press('Escape');
  await visible.waitFor({ state: 'hidden' });
  return data;
}

const failures = [];
const detected = [];
const report = {};
const { output, cleanup } = buildEditorFixture(fixture);
let listener;
try {
  const { url, server } = await serve(output);
  listener = server;
  for (const engine of (process.env.ENGINES ?? Object.keys(ENGINES).join(',')).split(',')) {
    const browser = await ENGINES[engine].launch(
      engine === 'chromium'
        ? { args: ['--font-render-hinting=none'], ignoreDefaultArgs: ['--hide-scrollbars'] }
        : {},
    );
    try {
      const defaultSizes = control ? '1440x900' : Object.keys(viewports).join(',');
      for (const size of (process.env.VIEWPORTS ?? defaultSizes).split(',')) {
        const key = `${engine}/${size}`;
        const verify = (message, pass, check) => {
          if (control && controls[control].check === check) {
            if (pass) failures.push(`${key}: negative control ${control} escaped ${message}`);
            else detected.push(`${key}: ${message}`);
          } else if (!pass) {
            failures.push(`${key}: ${message}`);
          }
        };
        const page = await browser.newPage({ viewport: viewports[size], deviceScaleFactor: 1 });
        try {
          page.on('pageerror', (error) => failures.push(`${key}: ${error.message}`));
          await page.goto(new URL(fixture, url).href);
          if (control && controls[control].css)
            await page.addStyleTag({ content: controls[control].css });
          const editor = page.locator(editorSelector);
          await editor.locator('.view-line').first().waitFor();
          await page.evaluate(() => document.fonts.ready.then(() => undefined));
          const folded = await foldManagedFields(page, editor);
          const ports = editor.locator('.view-line').filter({ hasText: /^\s*ports:/ });
          const anchor = await ports.evaluate((line) => {
            const walker = document.createTreeWalker(line, NodeFilter.SHOW_TEXT);
            for (let text = walker.nextNode(); text; text = walker.nextNode()) {
              const offset = text.nodeValue.indexOf('ports');
              if (offset < 0) continue;
              const range = document.createRange();
              range.setStart(text, offset);
              range.setEnd(text, offset + 5);
              const box = range.getBoundingClientRect();
              return { x: box.x + box.width / 2, y: box.y + box.height / 2 };
            }
            throw new Error('Could not find ports token');
          });
          const data = { browser: browser.version(), hover: {}, find: null };
          report[key] = data;
          for (const phase of ['first', 'warm']) {
            const sample = await hoverSample(page, anchor);
            const summary = recap(sample);
            data.hover[phase] = { summary, ...sample };
            verify(
              `${phase} hover shows whole description`,
              sample.text.includes(descriptionStart) && sample.text.includes(descriptionEnd),
            );
            const onScreen = sample.frames.filter((frame) => frame.hover);
            const first = onScreen[0];
            verify(
              `${phase} hover overlaps the folded row`,
              first.hover[1] <= folded.y + folded.height &&
                first.hover[1] + first.hover[3] >= folded.y,
            );
            verify(
              `${phase} hover paints opaque from its first frame`,
              first.schema && Number(first.hoverOpacity) === 1,
              'hover-opaque',
            );
            verify(
              `${phase} hover settles without another box or a spurious inner scrollbar`,
              onScreen.every(
                (frame) =>
                  frame.schema &&
                  frame.hover.every((edge, i) => edge === first.hover[i]) &&
                  frame.hoverThumbOpacity === '0',
              ),
            );
            verify(
              `${phase} hover starts with a folded, overflowing editor`,
              sample.frames[0].scrollHeight > sample.frames[0].scrollable[1] &&
                sample.frames[0].thumb[3] > 0,
            );
            const base = sample.frames[0];
            for (const field of [
              'editor',
              'viewport',
              'document',
              'scrollable',
              'scrollport',
              'scrollHeight',
              'track',
              'thumb',
            ]) {
              const expected = JSON.stringify(base[field]);
              verify(
                `${phase} hover/dismiss preserves ${field} each frame`,
                sample.frames.every((frame) => JSON.stringify(frame[field]) === expected),
                field === 'thumb' ? 'hover-thumb-frame' : undefined,
              );
            }
            console.log(`${key} ${phase}`, JSON.stringify(summary));
          }
          await exerciseHoverScroll(page, editor, anchor, verify);
          data.find = await exerciseFind(page, editor, verify);
          for (const [state, { previous, next, 'widget-close': close }] of [
            ['Find', data.find],
            ['Expanded Find', data.find.expanded.navigation],
          ]) {
            const arrows = [previous, next];
            verify(
              `${state} buttons stay keyboard reachable`,
              [...arrows, close].every(
                (target) => target.role === 'button' && target.label && target.tabIndex === 0,
              ),
            );
            verify(
              `${state} Close target equals and aligns with Prev/Next`,
              close.width === 22 &&
                close.height === 22 &&
                arrows.every(
                  (target) =>
                    target.width === close.width &&
                    target.height === close.height &&
                    Math.abs(close.y - target.y) <= 0.5,
                ),
            );
            const yCentre = ([, y, , height]) => y + height / 2;
            verify(
              `${state} Close glyph matches Prev/Next scale and vertical center`,
              previous.ink &&
                next.ink &&
                close.ink &&
                Math.abs(yCentre(close.ink) - (yCentre(previous.ink) + yCentre(next.ink)) / 2) <=
                  1.5 &&
                arrows.every(
                  ({ ink }) =>
                    Math.abs(close.ink[2] - ink[2]) <= 2 && Math.abs(close.ink[3] - ink[3]) <= 2,
                ),
              'find-glyph',
            );
          }
          console.log(`${key} find`, JSON.stringify(data.find));
        } finally {
          await page.context().close();
        }
      }
      if (!control) {
        const key = `${engine}/outer-scroll`;
        report[key] = await exerciseOuterScroll(browser, url, (message, pass) => {
          if (!pass) failures.push(`${key}: ${message}`);
        });
        console.log(key, JSON.stringify(report[key]));
        await exerciseGrowth(browser, url, (message, pass) => {
          console.log(`${engine}/growth ${pass ? 'ok' : 'FAILED'}: ${message}`);
          if (!pass) failures.push(`${engine}/growth: ${message}`);
        });
        await exerciseStored(browser, url, (message, pass) => {
          console.log(`${engine}/stored ${pass ? 'ok' : 'FAILED'}: ${message}`);
          if (!pass) failures.push(`${engine}/stored: ${message}`);
        });
        await exerciseLane(browser, url, (message, pass) => {
          console.log(`${engine}/lane ${pass ? 'ok' : 'FAILED'}: ${message}`);
          if (!pass) failures.push(`${engine}/lane: ${message}`);
        });
        await exerciseUpdates(browser, engine, url, (message, pass) => {
          console.log(`${engine}/update ${pass ? 'ok' : 'FAILED'}: ${message}`);
          if (!pass) failures.push(`${engine}/update: ${message}`);
        });
      }
    } finally {
      await browser.close();
    }
  }
} finally {
  if (process.env.REPORT)
    writeFileSync(
      process.env.REPORT,
      `${JSON.stringify({ measurements: report, failures, detected }, null, 2)}\n`,
    );
  listener?.close();
  cleanup();
}
if (detected.length) console.log(`Detected ${control}:\n${detected.join('\n')}`);
if (failures.length) {
  console.error(failures.join('\n'));
  process.exitCode = 1;
}
