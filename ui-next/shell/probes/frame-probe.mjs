// The tab on screen is one shape with its page, in the window's new frame as it is built, in WebKit and Chromium.
//
//   node ui-next/shell/probes/frame-probe.mjs      (after `task packages`; ENGINES=webkit,chromium; SHOTS=<dir> keeps a picture of each case)
//
// `packages/kit/probes/area-probe.mjs` proves the shape itself. Here is what the frame can do to it. The assertions, over glass and solid, at 1x and 2x:
//   seam    every pixel of the tab's foot, and of the page under it, is the page's color: no line, no corner that is still round
//   feet    beside the foot the page's color runs out in a curve, on both sides, and a step above it is the frame: in the middle of the strip, for a pinned
//           first tab, for the last beside the new-tab button, and where the strip is scrolled so far that the tab holds at its edge
//   held    where the strip is scrolled under the tab that holds at its edge, nothing but its foot is drawn in the room between it and that edge
//   whole   a tab that is dragged to an end of the scrolled strip stops where the row still draws all of it
//   quiet   a tab beside it has no line towards it, and under the pointer a fill that keeps clear of the feet
//   page    no error on the page
// NEGATIVE_CONTROL=round-foot gives the tab four round corners, as the strip's own faces have; `cut-foot` cuts what stands outside its box; `open-room` shows all that is in the room beside the tab.
import { mkdirSync } from 'node:fs';
import path from 'node:path';
import { launch, settled } from '../../../packages/kit/probes/probe-lib.mjs';
import { serveFrame } from './frame-build.mjs';

const engines = (process.env.ENGINES ?? 'webkit,chromium').split(',');
const ACTIVE = '[data-shell-part="tab"][data-active]';
const GROUND = `${ACTIVE} [data-ov-joins]`;
const CONTROLS = {
  'round-foot': `${GROUND} { border-radius: 6px !important; }`,
  'cut-foot': `${GROUND} { overflow: clip !important; }`,
  'open-room': '[data-slide="scroller"] { mask: none !important; }',
};
const control = process.env.NEGATIVE_CONTROL;
if (control && !Object.hasOwn(CONTROLS, control)) throw new Error(`Unknown control ${control}`);
const shots = process.env.SHOTS;
if (shots) mkdirSync(shots, { recursive: true });

const { base, stop } = await serveFrame();

/** A picture of a part of the page (whole CSS pixels) as a function from a place in the page to its color. */
async function picture(page, scale, clip) {
  const png = await page.screenshot({ animations: 'disabled', clip });
  const { data, width } = await page.evaluate(async (base64) => {
    const image = new Image();
    image.src = `data:image/png;base64,${base64}`;
    await image.decode();
    const canvas = document.createElement('canvas');
    canvas.width = image.width;
    canvas.height = image.height;
    const context = canvas.getContext('2d', { willReadFrequently: true });
    context.drawImage(image, 0, 0);
    return {
      width: image.width,
      data: [...context.getImageData(0, 0, image.width, image.height).data],
    };
  }, png.toString('base64'));
  return (x, y) => {
    const at = (Math.floor((y - clip.y) * scale) * width + Math.floor((x - clip.x) * scale)) * 4;
    return data.slice(at, at + 3);
  };
}

const far = (a, b) => Math.max(...a.map((channel, index) => Math.abs(channel - b[index])));
const CASES = [
  { name: 'middle', width: 1440, tab: 1 },
  { name: 'pinned first', width: 1440, tab: 0 },
  { name: 'last', width: 1440, tab: 4 },
  { name: 'held at the start', width: 900, tab: 1, scroll: 9999 },
  { name: 'held at the end', width: 900, tab: 4, scroll: -9999 },
];
const problems = [];

for (const engine of engines) {
  const browser = await launch(engine);
  try {
    for (const scale of [1, 2]) {
      for (const [theme, glass] of [
        ['void', true],
        ['void', false],
        ['light', true],
      ]) {
        const page = await browser.newPage({
          viewport: { width: 1440, height: 500 },
          deviceScaleFactor: scale,
        });
        page.on('pageerror', (error) => problems.push(`${engine} page: ${error.message}`));
        await page.goto(`${base}?theme=${theme}`);
        await page.locator(ACTIVE).waitFor();
        await page.evaluate((on) => {
          const root = document.documentElement;
          root.toggleAttribute('data-ov-glass', on);
          // The desktop.
          if (on) root.style.setProperty('background', 'rgb(90 110 130)', 'important');
        }, glass);
        if (control) await page.addStyleTag({ content: CONTROLS[control] });
        for (const { name, width, tab, scroll } of CASES) {
          const where = `${engine} ${scale}x ${theme}${glass ? ' glass' : ''} ${name}`;
          const say = (check, text) => problems.push(`${check}: ${where}: ${text}`);
          await page.setViewportSize({ width, height: 500 });
          await page.locator('[data-shell-part="tab"] [role="tab"]').nth(tab).click();
          await page.mouse.move(700, 300);
          const at = await page.evaluate(
            async ([active, by]) => {
              const face = document.querySelector(active);
              if (by !== undefined) {
                for (let box = face; box; box = box.parentElement) box.scrollLeft += by;
              }
              await new Promise((done) => {
                requestAnimationFrame(() => requestAnimationFrame(done));
              });
              const { left, right, bottom, height } = face.getBoundingClientRect();
              const style = getComputedStyle(face.querySelector('[data-ov-joins]'), '::before');
              return { left, right, bottom, height, foot: Number.parseFloat(style.width) };
            },
            [ACTIVE, scroll],
          );
          const x = Math.max(0, Math.floor(at.left) - 40);
          const clip = {
            x,
            y: Math.floor(at.bottom) - 44,
            width: Math.ceil(at.right) + 40 - x,
            height: 60,
          };
          if (shots) {
            await page.screenshot({
              path: path.join(shots, `${where.replaceAll(' ', '-')}.png`),
              clip,
            });
          }

          const color = await picture(page, scale, clip);
          const step = 1 / scale;
          const sheet = color((at.left + at.right) / 2, at.bottom + 4);
          let seam = 0;
          for (let y = at.bottom - 3; y < at.bottom + 3; y += step) {
            for (let x = at.left + 1; x < at.right - 1; x += step) {
              if (far(color(x + step / 2, y + step / 2), sheet) > 1) seam++;
            }
          }
          if (seam > 0) say('seam', `${seam} pixels at the foot are not the page's color`);
          for (const [side, edge, out] of [
            ['left', at.left, -1],
            ['right', at.right, 1],
          ]) {
            const beside = color(edge + out * (step / 2), at.bottom - step / 2);
            const above = color(edge + out * (at.foot - 1), at.bottom - at.foot + 1);
            // The pixel in the corner of tab and page has the page's color but for a little of the curve.
            if (far(beside, sheet) * 3 > far(above, sheet))
              say(
                'feet',
                `${side}: ${beside} beside the foot, ${above} above it, the page ${sheet}`,
              );
            if (far(above, sheet) < 6)
              say('feet', `${side}: the frame does not show above the curve`);
          }
        }

        if (scale === 2 && glass) {
          for (const { name, tab, scroll } of CASES.filter((one) => one.scroll)) {
            // So narrow that whole tabs go under it.
            await page.setViewportSize({ width: 700, height: 500 });
            await page.locator('[data-shell-part="tab"] [role="tab"]').nth(tab).click();
            await page.mouse.move(700, 300);
            await settled(page);
            const drawn = new Set();
            let held = 0;
            for (let on = 0; on <= 200; on += 10) {
              const at = await page.evaluate(
                async ([active, by, back]) => {
                  const face = document.querySelector(active);
                  const row = face.closest('[data-slide="scroller"]');
                  // The cases before scrolled all that is around the row too.
                  for (let box = row.parentElement; box; box = box.parentElement)
                    box.scrollLeft = 0;
                  row.scrollLeft = by > 0 ? row.scrollWidth - row.clientWidth - back : back;
                  await new Promise((done) => {
                    requestAnimationFrame(() => requestAnimationFrame(done));
                  });
                  const { left, right, top, bottom } = face.getBoundingClientRect();
                  const edge = row.getBoundingClientRect();
                  const isHeld =
                    by > 0 ? Math.abs(left - edge.left) < 11 : Math.abs(edge.right - right) < 11;
                  return {
                    from: by > 0 ? edge.left : right,
                    to: by > 0 ? left : edge.right,
                    top,
                    bottom,
                    isHeld,
                  };
                },
                [ACTIVE, scroll, on],
              );
              if (!at.isHeld) continue;
              held += 1;
              const x = Math.floor(at.from) - 1;
              const y = Math.floor(at.top);
              const color = await picture(page, scale, { x, y, width: 14, height: 30 });
              for (let one = at.from + 1; one < at.to - 1; one += 0.5) {
                const ground = color(one, at.top + 2);
                for (let line = at.top + 3; line < at.bottom - 11; line += 0.5) {
                  if (far(color(one, line), ground) > 8) drawn.add(on);
                }
              }
            }
            const row = page.locator('[data-slide="scroller"]');
            const { x: rowX, width: rowWidth } = await row.boundingBox();
            const face = await page.locator(ACTIVE).boundingBox();
            const y = face.y + face.height / 2;
            await page.mouse.move(face.x + 40, y);
            await page.mouse.down();
            const edge = scroll > 0 ? rowX + 2 : rowX + rowWidth - 2;
            await page.mouse.move((face.x + edge) / 2, y, { steps: 4 });
            await page.mouse.move(edge, y, { steps: 4 });
            await page.waitForTimeout(100);
            const dragged = await page.locator(ACTIVE).boundingBox();
            await page.keyboard.press('Escape');
            await page.mouse.up();
            await settled(page);
            if (dragged.x < rowX + 9.5 || dragged.x + dragged.width > rowX + rowWidth - 9.5)
              problems.push(
                `whole: ${engine} ${theme} ${name}: dragged to the end the tab is at ${dragged.x} to ${dragged.x + dragged.width}, the row from ${rowX} to ${rowX + rowWidth}`,
              );
            if (held < 15)
              problems.push(`held: ${engine} ${theme} ${name}: held in ${held} places only`);
            if (drawn.size > 0)
              problems.push(
                `held: ${engine} ${theme} ${name}: a tab that goes under it shows beside it, scrolled by ${[...drawn].join(', ')}`,
              );
          }
        }

        await page.setViewportSize({ width: 1440, height: 500 });
        await page.locator('[data-shell-part="tab"] [role="tab"]').nth(1).click();
        await page.locator('[data-shell-part="tab"]').nth(2).hover();
        const quiet = await page.evaluate((active) => {
          const next = document.querySelectorAll('[data-shell-part="tab"]')[2];
          const fill = getComputedStyle(next, '::after');
          const joined = document.querySelector(active);
          const foot = Number.parseFloat(
            getComputedStyle(joined.querySelector('[data-ov-joins]'), '::before').width,
          );
          return {
            own: getComputedStyle(next).backgroundColor,
            clear:
              next.getBoundingClientRect().left +
              Number.parseFloat(fill.left) -
              joined.getBoundingClientRect().right -
              foot,
            line: getComputedStyle(next).borderInlineStartWidth,
          };
        }, ACTIVE);
        if (quiet.own !== 'rgba(0, 0, 0, 0)' || !(quiet.clear > -0.6) || quiet.line !== '0px')
          problems.push(`quiet: ${engine} ${theme}: ${JSON.stringify(quiet)}`);
        await page.close();
      }
    }
  } finally {
    await browser.close();
  }
}

stop();
if (control) {
  const found = problems.filter((text) => /^(?:seam|feet|held)/.test(text));
  console.log(
    found.length > 0
      ? `detected ${control}: ${found[0]} (${found.length})`
      : `NOT DETECTED: ${control}`,
  );
  if (found.length === 0) process.exitCode = 1;
} else if (problems.length > 0) {
  console.error(problems.join('\n'));
  process.exitCode = 1;
} else {
  console.log(
    `the tab joins its page in ${engines.join(' and ')}: ${CASES.length} places in the strip, solid and glass, 1x and 2x`,
  );
}
