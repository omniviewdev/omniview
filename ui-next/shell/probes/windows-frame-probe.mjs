// The window as the app has it on Windows, where the system draws no title bar: Chromium with WebView2's bridge, over the frame fixture. What the runtime is asked for is read from the bridge and from its calls.
//
//   drag     what is free in either row moves the window, and no place, tab or button does; a double click there maximizes it
//   buttons  Minimize, Maximize and Close end the row whole, 46 px each and as high as it, at every width a window can have, and do what they say
//   contrast  in high contrast the place on screen and the button under the pointer are told from the others
//   over     they answer over the open search, too, which stays open with the focus in it, and again once a question over it is gone
//
//   node ui-next/shell/probes/windows-frame-probe.mjs        (after `task packages`; BASE=<url of a served frame-fixture.html> builds nothing; SHOTS=<folder> keeps pictures)
// NEGATIVE_CONTROL=dead-row makes the row of the tabs no part of what moves the window.
import path from 'node:path';
import { launch } from '../../../packages/kit/probes/probe-lib.mjs';
import { serveFrame } from './frame-build.mjs';

const control = process.env.NEGATIVE_CONTROL;
if (control && control !== 'dead-row') throw new Error(`Unknown control ${control}`);
const shots = process.env.SHOTS;
const { base, stop } = await serveFrame();
const browser = await launch('chromium');
const problems = [];
const say = (area, text) => problems.push(`${area}: ${text}`);
const part = (name) => `[data-shell-part="${name}"]`;
const MAXIMIZE = 39;

async function open(query = '', options = {}) {
  const page = await browser.newPage({ viewport: { width: 1440, height: 800 }, ...options });
  await page.addInitScript(() => {
    window.posted = [];
    Object.defineProperty(window, 'chrome', {
      value: { webview: { postMessage: (message) => window.posted.push(String(message)) } },
    });
    Object.defineProperty(navigator, 'platform', { value: 'Win32' });
    window._wails = { environment: { OS: 'windows' } };
  });
  const calls = [];
  await page.route('**/wails/runtime**', async (route) => {
    calls.push(route.request().postDataJSON().method);
    await route.fulfill({ contentType: 'application/json', body: 'false' });
  });
  await page.goto(`${base}?${query}`);
  await page.waitForFunction(
    () => document.querySelector('[data-shell-region="topRow"]')?.offsetHeight === 40,
  );
  await page.waitForTimeout(300);
  if (control)
    await page.addStyleTag({
      content: `${part('tabRow')} { --wails-draggable: no-drag !important; }`,
    });
  return { page, calls };
}

const shoot = async (page, name, height = 140) => {
  if (shots) {
    const { width } = page.viewportSize();
    await page.screenshot({
      path: path.join(shots, `${name}.png`),
      clip: { x: 0, y: 0, width, height },
    });
  }
};

try {
  const { page, calls } = await open('tabs=4');
  const centre = async (selector) => {
    const box = await page.locator(selector).first().boundingBox();
    return [box.x + box.width / 2, box.y + box.height / 2];
  };
  const drags = async ([x, y]) => {
    await page.evaluate(() => {
      window.posted = [];
    });
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(x + 3, y + 2);
    const said = await page.evaluate(() => window.posted.includes('wails:drag'));
    await page.mouse.move(x, y);
    await page.mouse.up();
    await page.keyboard.press('Escape');
    return said;
  };
  const free = {
    'the row of the places': await centre(part('dragLane')),
    'the row of the tabs': [1300, 56],
    'the very top': [1000, 1],
  };
  for (const [name, at] of Object.entries(free)) {
    if (!(await drags(at))) say('drag', `${name} does not move the window`);
    calls.length = 0;
    await page.mouse.dblclick(...at);
    await page.waitForTimeout(100);
    if (!calls.includes(MAXIMIZE))
      say('drag', `a double click on ${name} does not maximize the window`);
  }
  for (const selector of [
    part('homePlace'),
    part('place'),
    part('tray'),
    part('headerCell'),
    part('tab'),
    '[data-slide="new"]',
    part('search'),
    part('settings'),
    `${part('windowControls')} button`,
  ])
    if (await drags(await centre(selector))) say('drag', `${selector} moves the window`);

  const press = async (where) => {
    const did = [];
    for (const name of ['Minimize', 'Maximize', 'Close']) {
      calls.length = 0;
      const [x, y] = await centre(`${where} button[aria-label="${name}"]`);
      await page.mouse.click(x, y);
      await page.waitForTimeout(60);
      did.push(...calls.filter((method) => [17, MAXIMIZE, 2].includes(method)));
    }

    return did.join(' ');
  };
  const wanted = `17 ${MAXIMIZE} 2`;
  const did = await press(part('windowControls'));
  if (did !== wanted) say('buttons', `they ask for ${did}, not ${wanted}`);
  await page.locator(part('search')).click();
  const field = page.locator('dialog[open] input');
  await field.waitFor();
  const over = await press(`dialog[open] ${part('windowControls')}`);
  if (over !== wanted) say('over', `over the search they ask for ${over}, not ${wanted}`);
  if (!(await field.isVisible())) say('over', 'a press on them closes the search');
  if (!(await field.evaluate((element) => element === document.activeElement)))
    say('over', 'a press on them takes the focus out of the search');
  await shoot(page, 'over-search', 600);
  // A question over it goes as React takes one away: the element, with its attribute on.
  await page.evaluate(() => {
    const asks = document.createElement('dialog');
    asks.id = 'asks';
    document.body.append(asks);
    asks.showModal();
  });
  await page.locator(`#asks ${part('windowControls')}`).waitFor({ state: 'attached' });
  await page.evaluate(() => document.querySelector('#asks').remove());
  const under = page.locator(`dialog[open] ${part('windowControls')}`);
  const back = await under.waitFor({ state: 'attached', timeout: 2000 }).then(
    () => true,
    () => false,
  );
  if (!back) say('over', 'they do not come back over the search once a question over it is gone');
  await page.close();

  for (const [name, query, options] of [
    ['dark', 'tabs=4'],
    ['light', 'tabs=4&theme=light'],
    ['scale-125', 'tabs=9', { viewport: { width: 1152, height: 720 }, deviceScaleFactor: 1.25 }],
    ['scale-150', 'tabs=9', { viewport: { width: 960, height: 600 }, deviceScaleFactor: 1.5 }],
    ['narrow', 'case=sixty&tabs=9', { viewport: { width: 640, height: 600 } }],
    ['forced', 'tabs=4', { forcedColors: 'active' }],
  ]) {
    const { page: other } = await open(query, options);
    const read = await other.evaluate((controls) => {
      const row = document.querySelector('[data-shell-region="topRow"]');
      return {
        end: window.innerWidth,
        over: row.scrollWidth - row.clientWidth,
        boxes: [...document.querySelectorAll(`${controls} button`)].map((button) => {
          const { left, top, width, height } = button.getBoundingClientRect();
          return [left, top, width, height].map(Math.round).join(' ');
        }),
      };
    }, part('windowControls'));
    const boxes = [138, 92, 46].map((from) => `${read.end - from} 0 46 40`);
    if (read.over > 0 || read.boxes.join() !== boxes.join())
      say('buttons', `${name}: ${read.boxes.join(' | ')}, and the row is ${read.over} px too wide`);
    await shoot(other, name);
    await other
      .locator(`${part('windowControls')} button`)
      .last()
      .hover();
    await other.waitForTimeout(150);
    await shoot(other, `${name}-close`);
    if (name === 'forced') {
      const [close, idle, chosen] = await other.evaluate((controls) => {
        const buttons = document.querySelectorAll(`${controls} button`);
        return [
          getComputedStyle(buttons[2]).outlineStyle,
          getComputedStyle(buttons[0]).outlineStyle,
          getComputedStyle(document.querySelector('[data-shell-part="place"][aria-current]'))
            .outlineStyle,
        ];
      }, part('windowControls'));
      if (close === idle) say('contrast', 'the button under the pointer looks like the others');
      if (chosen !== 'solid') say('contrast', 'the place on screen looks like the others');
    }

    await other.close();
  }
} finally {
  await browser.close();
  stop();
}

if (control) {
  const found = problems.filter((text) => text.includes('the row of the tabs'));
  console.log(found.length > 0 ? `detected ${control}: ${found[0]}` : `NOT DETECTED: ${control}`);
  if (found.length === 0) process.exitCode = 1;
} else if (problems.length > 0) {
  console.error(problems.join('\n'));
  process.exitCode = 1;
} else console.log('the window on Windows is moved by its rows and closed by its buttons');
