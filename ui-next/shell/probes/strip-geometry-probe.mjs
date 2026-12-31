// The two rows at the top of the window, measured: the room between what stands in them, a tab that is dragged, and what closes the list of the header cell, in WebKit and Chromium.
//
//   node ui-next/shell/probes/strip-geometry-probe.mjs      (after `task packages`; ENGINES=webkit,chromium; BASE=<url of a served frame-fixture.html> builds nothing)
//
//   room     between any two tabs, and between the last and the new-tab control, there is the same room, as wide as the foot of the tab on screen, whichever tab that is; so there is between the places
//   face     under the pointer a tab beside the one on screen has its whole face, and no foot in it
//   start    a drag changes nothing when it begins: in its first five frames the tab has its width, and its place under the pointer
//   ride     the tab itself rides along the strip and the others make room; there is no copy and no line while it is in the strip
//   again    a tab that is taken while the row still slides (after a drop that was given up, or a close) stays under the pointer as it was held, and lands where it is let go, at 1x and 2x
//   out      out of the strip it is a picture as big as the tab, held at the same point
//   home     Escape brings all back, and a drop leaves the tab where it was let go
//   motion   whichever tab closes, opens or is pinned, all that moves starts and ends in the same frames and goes the same curve: never back, and with no step above what the curve allows; a second close goes on from where things are drawn
//   rest     while the pointer rests on the strip the next cross comes under it, and the widths settle in one motion once it leaves; with less motion all is there at once
//   still    at no width of the window does anything slide after it, or come and go
//   away     a press on the page, on the title bar, on what moves the window or on another control closes the list of the header cell, and so do Escape and the window's blur; a press on a control does what the control does
// NEGATIVE_CONTROL=no-room takes the room between the tabs; `copy` makes the tab narrower while it is dragged; `two-speeds` moves the new-tab control at a pace of its own.
import { launch } from '../../../packages/kit/probes/probe-lib.mjs';
import { serveFrame } from './frame-build.mjs';

const engines = (process.env.ENGINES ?? 'webkit,chromium').split(',');
const CONTROLS = {
  'no-room': '[role="tablist"][aria-label="Open tabs"] { gap: 0 !important; }',
  copy: '[data-dragging] { inline-size: 90px !important; min-inline-size: 0 !important; }',
};
CONTROLS['two-speeds'] =
  '[data-slide="new"] { position: relative; inset-inline-start: var(--_late, 0px); transition: inset-inline-start 400ms linear; } [role="tablist"]:has(> :nth-child(3):last-child) + [data-slide="new"] { --_late: 18px; }';
const control = process.env.NEGATIVE_CONTROL;
if (control && !Object.hasOwn(CONTROLS, control)) throw new Error(`Unknown control ${control}`);
const TAB = '[data-shell-part="tab"]';
const LIST = '[data-shell-part="switcher"]';
const CELL = '[data-shell-part="headerCell"]';
const served = await serveFrame();
/** Notes in each frame where everything of the strip is drawn, from now on: the tabs, what the one on screen lies on, the crosses and the new-tab control. */
const record = (ms) => {
  const frames = [];
  const start = performance.now();
  // Read once the frame is through: what is laid out again at its end is painted with it.
  const painted = new MessageChannel();
  window.motion = new Promise((done) => {
    const after = () => {
      painted.port2.postMessage(0);
    };
    painted.port1.onmessage = () => {
      const now = performance.now();
      const at = {};
      for (const tab of document.querySelectorAll('[data-shell-part="tab"]')) {
        const id = tab.dataset.tabId;
        at[`tab ${id}`] = tab.getBoundingClientRect().left;
        at[`cross ${id}`] = tab
          .querySelector('[data-slide-part="end"]')
          .getBoundingClientRect().left;
        const ground = tab.querySelector('[data-slide-part="ground"]')?.getBoundingClientRect();
        if (ground) {
          at[`ground ${id}`] = ground.left;
          at[`ground’s end ${id}`] = ground.right;
        }
      }

      at.new = document.querySelector('[data-slide="new"]').getBoundingClientRect().left;
      const row = document.querySelector('[data-slide="scroller"]');
      const cut = /^inset\(\S+ (-?[\d.]+)px/.exec(getComputedStyle(row).clipPath);
      // The end of the last tab, where the row cuts it off.
      const last = [...document.querySelectorAll('[data-shell-part="tab"]')]
        .at(-1)
        .getBoundingClientRect();
      const of = { new: at.new };
      of.cut =
        getComputedStyle(row).overflowX === 'visible'
          ? 0
          : last.right - row.getBoundingClientRect().right;
      of.edge = row.getBoundingClientRect().right - Math.max(0, Number(cut?.[1] ?? 0));
      frames.push({ time: now - start, at, row: of });
      if (now - start < ms) requestAnimationFrame(after);
      else done(frames);
    };
    requestAnimationFrame(after);
  });
};

/** What is wrong with a motion: `CURVE` is the steepest the theme's curve gets, as a part of the way in a part of the time, and `TIME` its time. */
const CURVE = 5;
const TIME = 150;
function faults(frames) {
  const found = [];
  const last = frames.at(-1).at;
  const paths = Object.keys(last).map((name) => {
    const seen = frames.filter(({ at }) => name in at);
    return {
      name,
      seen: seen.map(({ time, at }) => ({ time, x: at[name] })),
      whole: seen.length === frames.length,
    };
  });
  const times = new Map();
  const shares = new Map();
  for (const { name, seen, whole } of paths) {
    const steps = seen
      .slice(1)
      .map(({ x, time }, at) => ({ by: x - seen[at].x, time, dt: time - seen[at].time }));
    const moved = steps.filter(({ by }) => Math.abs(by) > 0.2);
    if (moved.length === 0) continue;
    const total = moved.reduce((sum, { by }) => sum + Math.abs(by), 0);
    if (moved.some(({ by }) => by * moved[0].by < 0 && Math.abs(by) > 0.5))
      found.push(`${name} runs back`);
    const steep = moved.find(
      ({ by, dt }) =>
        Math.abs(by) > total * Math.min(1, (CURVE * Math.max(dt, 17) * 1.5) / TIME) + 1,
    );
    if (moved.length < 3 || steep)
      found.push(`${name} jumps ${(steep ?? moved[0]).by.toFixed(0)} of ${total.toFixed(0)} px`);
    if (whole && total > 4) {
      times.set(name, [moved[0].time, moved.at(-1).time]);
      const from = seen[0].x;
      const way = seen.at(-1).x - from;
      if (Math.abs(way) > 4)
        shares.set(
          name,
          seen.map(({ x }) => (x - from) / way),
        );
    }
  }

  const over = frames.find(({ row }) => row.edge > row.new + 1);
  if (over)
    found.push(
      `the row reaches ${(over.row.edge - over.row.new).toFixed(0)} px under the new-tab control`,
    );
  // A row in which all have room at the end cuts none of them on the way.
  const cut = Math.max(...frames.map(({ row }) => row.cut));
  if (frames.at(-1).row.cut < 1 && frames[0].row.cut < 1 && cut > 1)
    found.push(`the row cuts ${cut.toFixed(0)} px off its last tab`);
  const [first] = shares.keys();
  for (const [name, share] of shares) {
    const apart = Math.max(...share.map((value, at) => Math.abs(value - shares.get(first)[at])));
    if (apart > 0.06) found.push(`${name} goes ${(apart * 100).toFixed(0)}% apart from ${first}`);
  }

  return { found, moving: times.size };
}

const problems = [];
/** A directory: the pictures of a tab that is taken on its way. */
const PICTURES = process.env.SHOTS;
const near = (a, b) => Math.abs(a - b) < 0.6;

for (const engine of engines) {
  const browser = await launch(engine);
  try {
    const open = async (query, width = 1440, deviceScaleFactor = 1) => {
      const page = await browser.newPage({ viewport: { width, height: 700 }, deviceScaleFactor });
      page.on('pageerror', (error) => problems.push(`page: ${engine}: ${error.message}`));
      await page.goto(`${served.base}?${query}`);
      await page.locator('[data-shell-part="tabRow"]').waitFor();
      if (control) await page.addStyleTag({ content: CONTROLS[control] });
      return page;
    };
    const say = (check, where, text) => {
      problems.push(`${check}: ${engine} ${where}: ${text}`);
    };
    const boxes = async (page, selector) =>
      page.evaluate(
        (which) =>
          [...document.querySelectorAll(which)].map((one) => {
            const { left, right, top, bottom, width } = one.getBoundingClientRect();
            return { left, right, top, bottom, width };
          }),
        selector,
      );

    for (const count of [1, 2, 8, 30]) {
      const page = await open(`tabs=${count}`);
      const rooms = [];
      for (const chosen of new Set([0, count - 1])) {
        const where = `${count} tabs, ${chosen === 0 ? 'first' : 'last'} chosen`;
        await page.locator(`${TAB} [role="tab"]`).nth(chosen).click();
        await page.mouse.move(900, 400);
        await page.waitForTimeout(250);
        const read = await page.evaluate((tab) => {
          const face = document.querySelector(`${tab}[data-active]`);
          // Of a strip that is scrolled its place in the row, not the edge that holds it in sight.
          const scrolls = face.parentElement.scrollWidth > face.parentElement.clientWidth;
          if (scrolls) face.style.position = 'static';
          const tabs = [...document.querySelectorAll(tab)].map((one) =>
            one.getBoundingClientRect(),
          );
          const strip = face.parentElement.getBoundingClientRect();
          const add = document
            .querySelector('button[aria-label="New tab"]')
            .getBoundingClientRect();
          face.style.position = '';
          const between = tabs.slice(1).map((one, at) => one.left - tabs[at].right);
          const end = tabs.at(-1).right <= strip.right + 1 ? [add.left - tabs.at(-1).right] : [];
          return {
            rooms: [...between, ...end],
            foot: Number.parseFloat(
              getComputedStyle(face.querySelector('[data-ov-joins]'), '::before').width,
            ),
          };
        }, TAB);
        rooms.push(...read.rooms);
        if (!(read.foot > 0)) say('room', where, 'the tab on screen has no foot');
        if (read.rooms.some((room) => room < read.foot - 0.6))
          say('room', where, `${Math.min(...read.rooms)} px, and the foot is ${read.foot}`);
      }

      if (rooms.some((room) => !near(room, rooms[0])))
        say(
          'room',
          `${count} tabs`,
          `not one room: ${[...new Set(rooms.map((r) => r.toFixed(1)))]}`,
        );
      if (count === 8) {
        for (const [chosen, beside] of [
          [3, 4],
          [3, 2],
        ]) {
          await page.locator(`${TAB} [role="tab"]`).nth(chosen).click();
          await page.locator(TAB).nth(beside).hover();
          const face = await page.evaluate(
            ([tab, at]) => {
              const own = document.querySelectorAll(tab)[at];
              const on = document.querySelector(`${tab}[data-active]`).getBoundingClientRect();
              const foot = Number.parseFloat(
                getComputedStyle(
                  document.querySelector(`${tab}[data-active] [data-ov-joins]`),
                  '::before',
                ).width,
              );
              const box = own.getBoundingClientRect();
              const style = getComputedStyle(own, '::after');
              const inset = (side) => Number.parseFloat(style[side]) || 0;
              return {
                left: box.left + inset('left'),
                right: box.right - inset('right'),
                sides: [inset('left'), inset('right')],
                on: [on.left - foot, on.right + foot],
              };
            },
            [TAB, beside],
          );
          if (face.left < face.on[1] - 0.6 && face.right > face.on[0] + 0.6)
            say('face', `beside the chosen one`, `a foot stands in it: ${JSON.stringify(face)}`);
          if (!near(...face.sides)) say('face', 'under the pointer', `insets ${face.sides}`);
        }
      }

      await page.close();
    }

    const page = await open('tabs=5');
    await page.waitForTimeout(400);
    const places = await boxes(page, '[data-shell-part="place"]');
    const trays = await page.evaluate(() =>
      [...document.querySelectorAll('[data-shell-part="tray"]')].flatMap((tray) => {
        const of = [...tray.querySelectorAll('[data-shell-part="place"]')].map((one) =>
          one.getBoundingClientRect(),
        );
        return of.slice(1).map((one, at) => one.left - of[at].right);
      }),
    );
    if (trays.some((room) => !near(room, 6)))
      say('room', 'places in a folder', `${trays} px, and 6 between the others (${places.length})`);

    // The tab and the place, dragged as a person drags: a frame for each step.
    const frame = async (selector) =>
      page.evaluate(
        async (which) =>
          new Promise((done) => {
            requestAnimationFrame(() => {
              requestAnimationFrame(() => {
                const seen = [...document.querySelectorAll(which)].filter(
                  (one) => getComputedStyle(one).visibility !== 'hidden',
                );
                const of = (one) => {
                  const { left, top, width, height } = one.getBoundingClientRect();
                  return { left, top, width, height };
                };
                done({
                  box: seen.map(of)[0],
                  copies: document.querySelectorAll('[data-shell-part="tabGhost"]').length,
                  copy: [...document.querySelectorAll('[data-shell-part="tabGhost"]')].map(of)[0],
                  lines: [...document.querySelectorAll('[data-shell-part="tabMarker"]')].filter(
                    (one) => one.getClientRects().length > 0,
                  ).length,
                });
              });
            });
          }),
        selector,
      );
    const order = async () =>
      page.evaluate(
        (tab) => [...document.querySelectorAll(tab)].map((one) => one.textContent.trim()),
        TAB,
      );
    const names = await order();
    const id = await page.evaluate((tab) => document.querySelectorAll(tab)[1].dataset.tabId, TAB);
    const own = `${TAB}[data-tab-id="${id}"]`;
    const before = (await boxes(page, own))[0];
    const x = before.left + 60;
    const y = (before.top + before.bottom) / 2;
    const start = await (async () => {
      await page.mouse.move(x, y);
      await page.mouse.down();
      return (await frame(own)).box;
    })();
    for (const [at, by] of [6, 7, 8, 9, 10].entries()) {
      await page.mouse.move(x + by, y);
      const { box, copies, lines } = await frame(own);
      if (box === undefined || !near(box.width, start.width) || !near(box.top, start.top))
        say('start', `frame ${at + 1}`, `${JSON.stringify(box)}, before ${JSON.stringify(start)}`);
      else if (!near(box.left - start.left, by))
        say('start', `frame ${at + 1}`, `the pointer went ${by}, the tab ${box.left - start.left}`);
      if (copies > 0 || lines > 0)
        say('ride', `frame ${at + 1}`, `${copies} copies and ${lines} lines in the strip`);
    }

    const pitch = (await boxes(page, TAB))[4].left - (await boxes(page, TAB))[3].left;
    await page.mouse.move(x + pitch, y, { steps: 6 });
    await page.waitForTimeout(250);
    const third = (await boxes(page, TAB))[2];
    if (!near(third.left, before.left))
      say(
        'ride',
        'one place on',
        `the next tab is at ${third.left}, its room is at ${before.left}`,
      );
    await page.mouse.move(x + pitch, y + 90, { steps: 4 });
    const out = await frame(own);
    if (
      out.copy === undefined ||
      !near(out.copy.width, start.width) ||
      !near(out.copy.height, start.height) ||
      !near(x + pitch - out.copy.left, x - start.left) ||
      !near(y + 90 - out.copy.top, y - start.top)
    )
      say(
        'out',
        'below the strip',
        `${JSON.stringify(out.copy)}, the tab was ${JSON.stringify(start)}`,
      );
    await page.keyboard.press('Escape');
    await page.mouse.up();
    await page.waitForTimeout(400);
    const back = await boxes(page, own);
    if (!near(back[0].left, before.left) || String(await order()) !== String(names))
      say('home', 'Escape', `${JSON.stringify(back[0])}, order ${await order()}`);
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(x + pitch, y, { steps: 6 });
    await page.mouse.up();
    await page.waitForTimeout(400);
    const dropped = await order();
    if (dropped[2] !== names[1]) say('home', 'a drop one place on', `${dropped}`);
    await page.close();

    // One motion, whatever closes, opens or is pinned.
    const paces = [];
    const CASES = [
      ...[4, 9].flatMap((count) => [
        ...[0, 1, 2, 3, count - 1].map((at) => ({
          count,
          name: `closes tab ${at + 1}`,
          act: async ({ cross }) => cross(at),
        })),
        { count, name: 'Command W', act: async ({ page }) => page.keyboard.press('Meta+w') },
        {
          count,
          name: 'two quick closes',
          act: async ({ page, cross }) => {
            await cross(1);
            await page.waitForTimeout(50);
            await page.mouse.down();
            await page.mouse.up();
          },
          twice: true,
        },
      ]),
      {
        count: 9,
        name: 'reopens',
        before: async ({ page }) => page.keyboard.press('Meta+w'),
        act: async ({ page }) => page.keyboard.press('Meta+Shift+t'),
      },
      {
        count: 9,
        name: 'is left by the pointer',
        before: async ({ cross }) => cross(1),
        act: async ({ page }) => page.mouse.move(900, 400),
      },
    ];
    for (const { count, name, before: first_, act, twice } of CASES) {
      const strip = await open(`tabs=${count}`);
      const tools = {
        page: strip,
        cross: async (at) => {
          const box = await strip.locator(`${TAB} > [data-slide-part="end"]`).nth(at).boundingBox();
          await strip.mouse.move(box.x + 12, box.y + 12);
          await strip.mouse.down();
          await strip.mouse.up();
        },
      };
      await strip.locator(`${TAB} [role="tab"]`).nth(2).click();
      await strip.mouse.move(900, 400);
      await strip.waitForTimeout(300);
      await first_?.(tools);
      await strip.waitForTimeout(first_ ? 400 : 0);
      await strip.evaluate(record, 600);
      await act(tools);
      const frames = await strip.evaluate(() => window.motion);
      const { found, moving } = faults(frames);
      const gaps = frames
        .slice(1)
        .map(({ time }, at) => time - frames[at].time)
        .sort((a, b) => a - b);
      paces.push(gaps[Math.floor(gaps.length * 0.95)]);
      // Two motions share no one curve from the first frame to the last.
      const kept = twice ? found.filter((text) => !text.includes('apart')) : found;
      if (kept.length > 0) say('motion', `${count} tabs, ${name}`, kept.slice(0, 4).join('; '));
      if (moving === 0 && !(name === `closes tab ${count}`))
        say('motion', `${count} tabs, ${name}`, 'nothing moves');
      if (name === 'closes tab 2') {
        const under = await strip.evaluate(() => {
          const cross = document.querySelector('[data-slide-part="end"]:hover');
          return cross?.closest('[data-shell-part="tab"]')?.textContent.trim();
        });
        if (under !== 'Page 3')
          say('rest', `${count} tabs`, `under the pointer is the cross of ${under}`);
      }

      await strip.close();
    }

    console.log(
      `${engine}: a frame while the strip moves takes ${Math.max(...paces).toFixed(0)} ms at the most (p95 of each case)`,
    );
    const calm = await browser.newPage({
      viewport: { width: 1440, height: 700 },
      reducedMotion: 'reduce',
    });
    await calm.goto(`${served.base}?tabs=4`);
    await calm.locator(TAB).first().waitFor();
    await calm.evaluate(record, 300);
    await calm.keyboard.press('Meta+w');
    const at = (await calm.evaluate(() => window.motion)).map(({ at: of }) => of.new);
    if (new Set(at.map(Math.round)).size > 2)
      say('rest', 'with less motion', 'something still moves');
    await calm.close();

    // A drag that begins while the row is on its way: whatever set it going, and however the drag ends.
    const PLACE = '[data-tray] [data-shell-part="place"]';
    const BEGINS = {
      'after a drag that was given up': async (page) => {
        const [, , third, , last] = await boxes(page, TAB);
        await page.mouse.move(last.left + 40, last.top + 14);
        await page.mouse.down();
        await page.mouse.move(third.left + 40, third.top + 14, { steps: 6 });
        await page.waitForTimeout(250);
        await page.keyboard.press('Escape');
        await page.mouse.up();
      },
      'after a drop': async (page) => {
        const [, second, , , last] = await boxes(page, TAB);
        await page.mouse.move(second.left + 40, second.top + 14);
        await page.mouse.down();
        await page.mouse.move(last.left - 30, last.top + 14, { steps: 6 });
        await page.waitForTimeout(60);
        await page.mouse.up();
      },
      'after a close': async (page) => {
        const cross = await page.locator(`${TAB} > [data-slide-part="end"]`).nth(1).boundingBox();
        await page.mouse.click(cross.x + 12, cross.y + 12);
      },
      'after a new tab': async (page) => {
        await page.keyboard.press('Meta+w');
        await page.waitForTimeout(400);
        const count = await page.locator(TAB).count();
        // The fixture makes none: one that was closed comes back, which opens as a new one does.
        await page.keyboard.press('Meta+Shift+t');
        await page.waitForFunction(
          ([one, had]) => document.querySelectorAll(one).length > had,
          [TAB, count],
        );
      },
      'after another width of the window': async (page) =>
        page.setViewportSize({ width: 1000, height: 700 }),
      'after a folder opened': async (page) => {
        const name = page.locator('[data-tray] button[aria-expanded]').first();
        await name.click();
        await page.waitForTimeout(400);
        await name.click();
        // Its first chip is seen by now, and still on its way.
        await page.waitForTimeout(50);
      },
    };
    const ENDS = ['a release', 'Escape', 'a release outside'];
    for (const [name, begins] of Object.entries(BEGINS)) {
      const isPlace = name.includes('folder');
      const which = isPlace ? PLACE : TAB;
      for (const scale of [1, 2]) {
        const runs = [...(scale === 1 || name === 'after a close' ? ENDS : ENDS.slice(0, 1))];
        for (const end of runs) {
          const where = `${name}, ${scale}x, ended by ${end}`;
          // Of twelve each gets narrower for one more.
          const isNew = name.includes('new tab');
          const page = await open(isNew ? 'tabs=8' : 'tabs=5', isNew ? 1000 : 1440, scale);
          if (!isPlace) await page.locator(`${TAB} [role="tab"]`).nth(2).click();
          await page.mouse.move(900, 400);
          await page.waitForTimeout(400);
          await begins(page);
          await page.evaluate(() => new Promise((done) => requestAnimationFrame(done)));
          const names = () =>
            page.evaluate(
              (one) => [...document.querySelectorAll(one)].map((face) => face.textContent),
              which,
            );
          const order = await names();
          // One with others after it, which slide to where it was.
          const at = isPlace ? 0 : 2;
          await page.evaluate((one) => {
            window.again = [];
            let face = null;
            let x;
            let held;
            addEventListener(
              'pointerdown',
              (event) => {
                // Whichever slides by there: it is the one in hand.
                face = event.target.closest(one);
                window.cross = event.target.closest('[data-slide-part="end"]') !== null;
                window.took = face !== null;
                window.slid = document.getAnimations().some(({ id }) => id === 'slide');
              },
              true,
            );
            addEventListener('pointermove', (event) => (x = event.clientX), true);
            const read = () => {
              // From its first place in hand.
              if (
                !window.leaves &&
                face?.hasAttribute('data-dragging') &&
                face.style.translate !== ''
              ) {
                const { left, width } = face.getBoundingClientRect();
                held ??= x - left;
                window.again.push(x - left - held);
                window.inside = x > left - 1 && x < left + width + 1;
                window.last = { left, width };
                window.hand = face;
              }

              requestAnimationFrame(read);
            };
            requestAnimationFrame(read);
          }, which);
          const box = (await boxes(page, which))[at];
          // Left of the middle: on its way it must not come under the pointer with its cross.
          const hold = [box.left + 50, (box.top + box.bottom) / 2];
          const picture = async (of) => {
            if (PICTURES)
              await page.screenshot({
                path: `${PICTURES}/${engine}-${scale}x-${name.replaceAll(' ', '-')}-${of}.png`,
                clip: { x: 0, y: 0, width: 1000, height: 90 },
              });
          };
          await page.mouse.move(...hold);
          await page.mouse.down();
          for (let step = 1; step <= 4; step += 1) {
            await page.mouse.move(hold[0] + (isPlace ? 4 : -4) * step, hold[1]);
            if (end === ENDS[0]) await picture(step);
          }

          await page.waitForTimeout(350);
          if (end === ENDS[0]) await picture('held');
          if (end === 'Escape') await page.keyboard.press('Escape');
          await page.evaluate(() => (window.leaves = true));
          if (end === 'a release outside')
            await page.mouse.move(hold[0], hold[1] + 300, { steps: 4 });
          await page.mouse.up();
          await page.waitForTimeout(500);
          const { off, slid, cross, took, inside, last, rest, ends, left } = await page.evaluate(
            (one) => {
              const faces = [...document.querySelectorAll(one)];
              const lefts = faces.map((face) => face.getBoundingClientRect().left);
              return {
                off: window.again,
                slid: window.slid,
                cross: window.cross,
                took: window.took,
                inside: window.inside,
                last: window.last,
                rest: lefts[faces.indexOf(window.hand)],
                ends: [lefts[0], lefts.at(-1)],
                left: [
                  ...document.querySelectorAll(
                    '[data-tab-dragging], [data-dragging], [data-away], [data-yields], [data-shell-part="tabDrag"]',
                  ),
                  ...faces.filter((face) => face.style.translate !== ''),
                ].length,
              };
            },
            which,
          );
          // The case is a tab that is taken by its face while the row slides. Where the press came later than that, it is another one, and begins again: a cross that came under the pointer takes no tab.
          if (
            (cross || (!slid && !name.includes('width'))) &&
            runs.filter((one) => one === end).length < 6
          ) {
            runs.push(end);
            await page.close();
            continue;
          }

          if (!took || off.length < 5) {
            say(
              'again',
              where,
              took ? `it was dragged for ${off.length} frames` : 'the press took nothing',
            );
            await page.close();
            continue;
          }

          // At the first and at the last place of the row it stops, and the pointer goes on without it.
          const stops = ends.some((edge) => Math.abs(last.left - edge) < 1);
          const far = off.reduce((most, by) => Math.max(most, Math.abs(by - off.at(-1))), 0);
          if (!slid && !name.includes('width')) say('again', where, 'the row was at rest');
          if (!stops && !inside) say('again', where, 'the pointer is not on what it holds');
          // What is drawn can be a frame behind the pointer, which goes 16 px in all.
          if (!stops && far > 16.5)
            say('again', where, `it goes ${far.toFixed(1)} px from the pointer that holds it`);
          const after = await names();
          // It takes the place nearest to where it was let go; given up, it has its own again.
          if (
            end === ENDS[0]
              ? Math.abs(rest - last.left) > last.width / 2 + 12
              : after.join() !== order.join()
          )
            say(
              'again',
              where,
              `let go at ${last.left.toFixed(0)} px it rests at ${rest?.toFixed(0)}: ${after.join()}`,
            );
          if (left > 0) say('again', where, `${left} things of the drag are left`);
          await page.close();
        }
      }
    }

    // What is taken while it slides is, from the first frame in hand, where it was drawn. The slide is slowed, so that a hop is none of its own steps.
    const SLOW = {
      // The first place of a folder of two, and its last one: only the first goes on in its folder.
      'a folder folds, first': [
        PLACE,
        async (page) => page.locator('[data-tray] button[aria-expanded]').first().click(),
        -2,
      ],
      'a folder folds, last': [
        PLACE,
        async (page) => page.locator('[data-tray] button[aria-expanded]').first().click(),
      ],
      'a tab closes': [
        TAB,
        async (page) => {
          const cross = await page.locator(`${TAB} > [data-slide-part="end"]`).nth(1).boundingBox();
          await page.mouse.click(cross.x + 12, cross.y + 12);
        },
      ],
      'a tab comes back': [
        TAB,
        async (page) => {
          await page.locator(`${TAB} [role="tab"]`).nth(1).click();
          await page.keyboard.press('Meta+w');
          await page.waitForTimeout(2300);
          await page.keyboard.press('Meta+Shift+t');
        },
      ],
    };
    for (const [name, [which, begins, index = -1]] of Object.entries(SLOW)) {
      const page = await open('tabs=5');
      await page.evaluate(() =>
        document.documentElement.style.setProperty('--ov-duration-short', '2000ms'),
      );
      await begins(page);
      await page.waitForTimeout(300);
      await page.evaluate(
        ([one, at]) => {
          const face = [...document.querySelectorAll(one)].at(at);
          window.steps = [];
          let x = 0;
          addEventListener('pointermove', (event) => (x = event.clientX), true);
          const read = () => {
            // Beside its folder, which slid on, a picture of it is what is in hand.
            const seen = face.hasAttribute('data-away')
              ? document.querySelector('[data-shell-part="tabGhost"]')
              : face;
            window.steps.push({
              left: seen.getBoundingClientRect().left,
              x,
              held: face.hasAttribute('data-dragging'),
            });
            requestAnimationFrame(read);
          };
          read();
        },
        [which, index],
      );
      const box = (await boxes(page, which)).at(index);
      await page.mouse.move(box.left + 40, (box.top + box.bottom) / 2);
      await page.mouse.down();
      for (let step = 1; step <= 5; step += 1)
        await page.mouse.move(box.left + 40 - 3 * step, (box.top + box.bottom) / 2);
      await page.waitForTimeout(200);
      const steps = await page.evaluate(() => window.steps);
      await page.mouse.up();
      const taken = steps.findIndex(({ held }) => held);
      const hop = Math.max(
        ...steps
          .slice(taken, taken + 12)
          .map(({ left }, at, some) =>
            Math.abs(left - (at === 0 ? steps[taken - 1].left : some[at - 1].left)),
          ),
      );
      if (taken < 1) say('again', name, 'nothing was taken');
      else if (hop > 20) say('again', name, `what is in hand hops ${hop.toFixed(0)} px`);
      await page.close();
    }

    // What closes the list of the cell. The mouse is the engine's own: nothing is told to an element.
    const shell = await open('tabs=3');
    const middle = async (selector) => {
      const box = await shell.locator(selector).first().boundingBox();
      return [box.x + box.width / 2, box.y + box.height / 2];
    };
    const WAYS = {
      'the page': () => shell.mouse.click(1000, 500),
      'what moves the window': async () =>
        shell.mouse.click(...(await middle('[data-shell-part="dragLane"]'))),
      'the end of the tab row': () => shell.mouse.click(1100, 56),
      'another tab': async () => shell.mouse.click(...(await middle(`${TAB} >> nth=2`))),
      'another place': async () =>
        shell.mouse.click(...(await middle('[data-shell-part="place"] >> nth=4'))),
      'the cell again': async () => shell.mouse.click(...(await middle(`${CELL} svg >> nth=-1`))),
      Escape: () => shell.keyboard.press('Escape'),
      'the window loses the focus': () =>
        shell.evaluate(() => {
          window.dispatchEvent(new Event('blur'));
        }),
    };
    for (const [name, act] of Object.entries(WAYS)) {
      await shell.locator(CELL).click();
      await shell.locator(LIST).waitFor();
      await act();
      await shell.waitForTimeout(150);
      if ((await shell.locator(LIST).count()) > 0) {
        say('away', name, 'the list stays open');
        await shell.keyboard.press('Escape');
        await shell.waitForTimeout(100);
      }

      if (name === 'another tab') {
        const third = await shell.locator(TAB).nth(2).getAttribute('data-active');
        if (third === null) say('away', name, 'the press did not reach the tab');
      }
    }

    await shell.close();

    // Another width of the window: all of it is there at once, and stays.
    const sized = await open('tabs=5');
    for (let width = 1100; width >= 860; width -= 10) {
      await sized.setViewportSize({ width, height: 600 });
      await sized.waitForTimeout(60);
      const slid = await sized.evaluate(
        () => document.getAnimations().filter(({ id }) => id === 'slide').length,
      );
      if (slid > 0) say('still', `at ${width} px`, `${slid} things slide after the window's width`);
    }

    await sized.close();

    // The other lists of the two rows, by the same ways.
    const rows = await open('tabs=30');
    await rows.waitForTimeout(400);
    const centre = async (selector) => {
      const box = await rows.locator(selector).first().boundingBox();
      return [box.x + box.width / 2, box.y + box.height / 2];
    };
    const LISTS = {
      'the menu of Home': ['button[aria-label^="Apps and pages"]', 'left', '[role="menu"]'],
      'the list of all tabs': ['[data-all-tabs] button', 'left', '[role="dialog"]'],
      'the menu of a tab': [`${TAB}[data-active]`, 'right', '[role="menu"]'],
      'the menu of a place': ['[data-shell-part="place"]', 'right', '[role="menu"]'],
    };
    for (const [name, [opener, button, list]] of Object.entries(LISTS)) {
      for (const [way, act] of Object.entries({
        'the page': () => rows.mouse.click(1000, 500),
        'what moves the window': async () =>
          rows.mouse.click(...(await centre('[data-shell-part="dragLane"]'))),
        Escape: () => rows.keyboard.press('Escape'),
      })) {
        await rows.mouse.click(...(await centre(opener)), { button });
        await rows.waitForTimeout(250);
        const opened = await rows.locator(`${list}:visible`).count();
        await act();
        await rows.waitForTimeout(300);
        const left = await rows.locator(`${list}:visible`).count();
        if (opened === 0 || left > 0)
          say('away', `${name}, ${way}`, opened === 0 ? 'it did not open' : 'it stays open');
      }
    }

    await rows.close();
  } finally {
    await browser.close();
  }
}

served.stop();
if (control) {
  const wanted = { 'no-room': 'room', copy: 'start', 'two-speeds': 'motion' }[control];
  const found = problems.filter((text) => text.startsWith(wanted));
  console.log(found.length > 0 ? `detected ${control}: ${found[0]}` : `NOT DETECTED: ${control}`);
  if (found.length === 0) process.exitCode = 1;
} else if (problems.length > 0) {
  console.error(problems.join('\n'));
  process.exitCode = 1;
} else {
  console.log(`the rows of the window keep their rooms in ${engines.join(' and ')}`);
}
