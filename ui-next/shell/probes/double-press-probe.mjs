// A double press where one press is enough, in the real shell, in WebKit and Chromium: the second press never acts on what the first one has just drawn.
//
//   node ui-next/shell/probes/double-press-probe.mjs      (after `task packages`; ENGINES=webkit,chromium)
//
//   opened    a press on a name draws a page with another control in that place: the second press does not reach it, neither its press nor its click, and it does not get the focus
//   covered   the same where the first press opens a dialog whose button lies over what was pressed
//   later     700 ms later a press there acts, and so does Enter at once
//   stays     a double press on what stays is two clicks and a double click, and selects a word of a text
//   beside    a quick press on another control acts, however near it is
//   crosses   two quick presses on the cross of a tab close two tabs
//   page      no error on the page
// NEGATIVE_CONTROL=unheard takes from the page the way to stop an event: `opened` and `covered` must see it.
import { launch } from '../../../packages/kit/probes/probe-lib.mjs';
import { serveFrame } from './frame-build.mjs';

const engines = (process.env.ENGINES ?? 'webkit,chromium').split(',');
const control = process.env.NEGATIVE_CONTROL;
if (control && control !== 'unheard') throw new Error(`Unknown control ${control}`);
const problems = [];
const AT = { x: 620, y: 260 };

/** Puts things to press over the page, inside the window: `draw` is what a press on the first one does. */
const plant = async (page, kind) => {
  // The press before is long gone.
  await page.waitForTimeout(600);
  await page.evaluate(
    ([what, { x, y }]) => {
      document.querySelector('#planted')?.remove();
      window.heard = [];
      const box = document.createElement('div');
      box.id = 'planted';
      box.style.cssText = `position:fixed;z-index:9;inset:${y - 40}px auto auto ${x - 60}px;display:flex;background:Canvas`;
      document.querySelector('[data-shell-part="page"]').append(box);
      const make = (name, parent = box) => {
        const button = document.createElement('button');
        button.textContent = name;
        button.style.cssText = 'inline-size:120px;block-size:80px';
        for (const type of ['pointerdown', 'mousedown', 'click', 'dblclick'])
          button.addEventListener(type, () => window.heard.push(`${name} ${type}`));
        parent.append(button);
        return button;
      };
      const open = make('open');
      if (what === 'opened')
        open.addEventListener('click', () => {
          open.remove();
          make('delete');
        });
      if (what === 'covered')
        open.addEventListener('click', () => {
          const dialog = document.createElement('dialog');
          dialog.style.cssText = `margin:0;padding:0;border:0;inset:${y - 40}px auto auto ${x - 60}px`;
          box.append(dialog);
          make('delete', dialog);
          dialog.showModal();
          document.activeElement.blur();
        });
      if (what === 'beside') make('second');
    },
    [kind, AT],
  );
};
const heard = (page) => page.evaluate(() => window.heard);
const press = async (page, times = 1, x = AT.x) => {
  for (let count = 1; count <= times; count += 1) {
    await page.mouse.move(x, AT.y);
    await page.mouse.down({ clickCount: count });
    await page.mouse.up({ clickCount: count });
    // Quicker than any person, and later than what the press draws.
    await page.waitForTimeout(90);
  }
};

const { base, stop } = await serveFrame();
try {
  for (const engine of engines) {
    const browser = await launch(engine);
    try {
      const page = await browser.newPage({ viewport: { width: 1440, height: 700 } });
      page.on('pageerror', (error) => problems.push(`page: ${engine}: ${error.message}`));
      if (control)
        await page.addInitScript(() => {
          Event.prototype.stopImmediatePropagation = () => undefined;
        });
      await page.goto(`${base}?theme=void`);
      await page.locator('[data-shell-part="tab"][data-active]').waitFor();
      const say = (check, text) => problems.push(`${check}: ${engine}: ${text}`);
      for (const kind of ['opened', 'covered']) {
        await plant(page, kind);
        await press(page, 3);
        const got = (await heard(page)).filter((one) => one.startsWith('delete'));
        const focus = await page.evaluate(
          () => document.activeElement?.closest('button')?.textContent,
        );
        if (got.length > 0) say(kind, `the control that came got ${got.join(', ')}`);
        if (focus === 'delete') say(kind, 'the control that came got the focus');
      }

      await plant(page, 'opened');
      await press(page);
      await page.waitForTimeout(700);
      await press(page);
      if (!(await heard(page)).includes('delete click'))
        say('later', 'a press 700 ms later does nothing');
      await plant(page, 'opened');
      await press(page, 2);
      await page.locator('#planted button').focus();
      await page.keyboard.press('Enter');
      if (!(await heard(page)).includes('delete click')) say('later', 'Enter does nothing');

      await plant(page, 'stays');
      await press(page, 2);
      const both = (await heard(page)).filter((one) => /click/.test(one)).join();
      if (both !== 'open click,open click,open dblclick') say('stays', `a double press is ${both}`);
      await page.waitForTimeout(600);
      await page.evaluate(({ x, y }) => {
        const text = document.createElement('p');
        text.textContent = 'alpha beta';
        text.style.cssText = `position:fixed;z-index:10;margin:0;inset:${y - 10}px auto auto ${x - 10}px;user-select:text;-webkit-user-select:text;background:Canvas`;
        document.querySelector('#planted').append(text);
      }, AT);
      await press(page, 2);
      const word = await page.evaluate(() => getSelection().toString().trim());
      if (word !== 'alpha') say('stays', `a double press on a word selects "${word}"`);

      await plant(page, 'beside');
      await press(page, 1, AT.x + 58);
      await press(page, 1, AT.x + 62);
      if (!(await heard(page)).includes('second click'))
        say('beside', 'a press on the next control does nothing');
      await page.evaluate(() => document.querySelector('#planted').remove());

      const tabs = page.locator('[data-shell-part="tab"]');
      const before = await tabs.count();
      const cross = tabs.nth(1).locator('[data-slide-part="end"]');
      await cross.hover();
      const { x, y, width, height } = await cross.boundingBox();
      for (const count of [1, 2]) {
        await page.mouse.move(x + width / 2, y + height / 2);
        await page.mouse.down({ clickCount: count });
        await page.mouse.up({ clickCount: count });
        await page.waitForTimeout(220);
      }
      const after = await tabs.count();
      if (after !== before - 2)
        say('crosses', `two presses closed ${before - after} of ${before} tabs`);
    } finally {
      await browser.close();
    }
  }
} finally {
  stop();
}

if (control) {
  const seen = ['opened', 'covered'].every((check) =>
    problems.some((text) => text.startsWith(`${check}:`)),
  );
  const only = problems.every((text) => /^(?:opened|covered):/.test(text));
  console.log(
    seen && only
      ? `detected ${control}: ${problems[0]}`
      : `NOT DETECTED: ${control}: ${problems.join(' | ')}`,
  );
  if (!seen || !only) process.exitCode = 1;
} else if (problems.length > 0) {
  console.error(problems.join('\n'));
  process.exitCode = 1;
} else {
  console.log(`a second press meets nothing that the first one drew, in ${engines.join(' and ')}`);
}
