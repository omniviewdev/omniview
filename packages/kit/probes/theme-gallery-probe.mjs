// Build the kit first. GALLERY_SCREENSHOTS=<directory> saves the complete, unmodified workshop stories.
import assert from 'node:assert/strict';
import { mkdir } from 'node:fs/promises';
import path from 'node:path';
import {
  COLOR_ROLES,
  COLOR_ROLE_GROUPS as groups,
  RADII,
  THEME_COLOR_ROLES,
} from '../tokens/manifest.ts';
import { groundProperties } from '../src/theme/grounds.ts';
import { THEME_PALETTES } from '../src/generated/themePalettes.ts';
import { buildEditorFixture } from './editor-fixture-build.mjs';
import { awaitFonts, launch } from './probe-lib.mjs';
import { serve } from './serve.mjs';

const fixture = 'packages/kit/probes/theme-gallery-fixture.html';
const views = {
  '1440x900': { width: 1440, height: 900 },
  '1280x800': { width: 1280, height: 800 },
};
const stories = {
  Dark: 'void',
  Light: 'light',
  HighContrastDark: 'high-contrast-dark',
  HighContrastLight: 'high-contrast-light',
};
const capture = { animations: 'disabled', caret: 'hide', scale: 'css' };
const control = process.env.NEGATIVE_CONTROL;
const controlFindings = {
  'unpainted-axis': 'Changing chart-axis painted no pixels on its specimen',
  'missing-axis-witness': 'No specimen for chart-axis',
};
assert.ok(!control || Object.hasOwn(controlFindings, control), `Unknown control ${control}`);
const black = Object.fromEntries(COLOR_ROLES.map((role) => [role, '#000000']));
const channels = ['#ff0000', '#00ff00', '#0000ff'];
const rgb = (hex) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16));

/**
 * Roles a theme may still set, and what became of them in the look. Each is measured to paint nothing anywhere in the gallery, in normal and in high contrast:
 * one that paints again belongs to a specimen, and the list only shrinks.
 */
const unread = {
  // Names that leave (LEAVING in tokens/manifest.ts): the ground's own fill stands in their place, and no ground is made from them.
  leaving: ['bg-editor', 'bg-dialog', 'hover-row', 'selection-inactive'],
  // No style reads them: a tab, a segment, a chip and a field out of the keyboard's list are fills of their ground.
  unused: [
    'tab-bg',
    'tab-border',
    'tab-inactive-bg',
    'tab-inactive-border',
    'segment-bg',
    'segment-border',
    'segment-focused-bg',
    'info-border',
    'warning-border',
    'error-border',
    'success-border',
    'error-control-inactive',
    'warning-control-inactive',
    'focus-ring-inner',
  ],
  // The ground gives the accent instead (`groundProperties`).
  replaced: ['graph-selected'],
  // The thumb of the window's scroll bars, which the host draws and the gallery does not have.
  host: ['border-raised'],
};

/** Changing two roles on the wrong items still changes the tile's pixels. Match inks to the words and marks they belong to. */
async function inspectAssignments(gallery, draft) {
  const colors = Object.fromEntries(
    COLOR_ROLES.map((role, i) => [role, `#${(0x350000 + 0x1387 * i).toString(16)}`]),
  );
  const css = (role) => `rgb(${rgb(colors[role]).join(', ')})`;
  await draft(colors, {
    syntaxStyle: { 'syntax-function': 'bold italic underline' },
    presets: { shape: 'round' },
  });
  const syntax = gallery.getByRole('region', { name: 'Code editor' });
  const words = {
    keyword: 'let',
    string: '"gateway"',
    number: '3',
    comment: '// Launch a service',
    function: 'launch',
    key: 'name',
    type: 'Service',
    variable: 'app',
    annotation: '@managed',
    operator: '=',
  };
  const inks = await syntax
    .locator('code span:not([aria-hidden])')
    .evaluateAll((elements) =>
      Object.fromEntries(
        elements
          .filter((el) => !el.childElementCount)
          .map((el) => [el.textContent.trim(), getComputedStyle(el).color]),
      ),
    );
  for (const [kind, word] of Object.entries(words))
    assert.equal(inks[word], css(`syntax-${kind}`), word);
  const fn = syntax.getByText('launch', { exact: true });
  const type = () =>
    fn.evaluate((el) => {
      const s = getComputedStyle(el);
      return [s.fontWeight, s.fontStyle, s.textDecorationLine];
    });
  assert.deepEqual(await type(), ['600', 'italic', 'underline']);
  // The corner of a menu: that of a sheet follows the window's, which no shape changes.
  const radius = () =>
    gallery
      .getByRole('list', { name: 'Resource commands' })
      .evaluate((el) => getComputedStyle(el).borderTopLeftRadius);
  assert.equal(await radius(), `${RADII.round.floating}px`, 'A radius preset sets the geometry');
  await draft(colors);
  assert.deepEqual(
    await type(),
    ['400', 'normal', 'none'],
    'Removing a syntax style repaints the mounted token',
  );
  assert.equal(
    await radius(),
    `${RADII.default.floating}px`,
    'Removing a radius preset restores the default geometry',
  );

  const ansi = await gallery
    .getByRole('list', { name: 'ANSI colors' })
    .getByRole('listitem')
    .evaluateAll((items) => items.map((el) => [el.textContent, getComputedStyle(el).color]));
  assert.deepEqual(
    ansi,
    groups.terminal.filter((r) => r.startsWith('ansi-')).map((role) => [role.slice(5), css(role)]),
  );
  const bars = await gallery
    .getByRole('img', { name: 'Bar chart with seven series' })
    .locator('rect')
    .evaluateAll((items) => items.map((el) => getComputedStyle(el).fill));
  assert.deepEqual(bars, groups.data.filter((r) => r.startsWith('data-')).map(css));
  const table = gallery.getByRole('region', { name: 'Example resources' });
  for (const [role, word] of Object.entries({
    healthy: 'Healthy',
    running: 'Running',
    progress: 'Pending',
    attention: 'Degraded',
    error: 'Failed',
    stopped: 'Stopped',
    info: 'Update available',
  })) {
    const { fill, glyph } = await table
      .getByText(word, { exact: true })
      .evaluate((el) => ({
        fill: getComputedStyle(el).backgroundColor,
        glyph: [...el.querySelectorAll('path')].flatMap((path) => [
          getComputedStyle(path).fill,
          getComputedStyle(path).stroke,
        ]),
      }));
    assert.equal(fill, css(`status-${role}-tint`), word);
    assert.ok(glyph.includes(css(`status-${role}`)), `Wrong glyph ink for ${word}`);
    if (role === 'running')
      assert.ok(glyph.includes(css('status-running-tint')), 'The play glyph uses the running tint');
  }
}

async function readImage(page, png, baseline = false) {
  return page.evaluate(
    async ({ base64, baseline }) => {
      const image = new Image();
      image.src = `data:image/png;base64,${base64}`;
      await image.decode();
      const canvas = document.createElement('canvas');
      canvas.width = image.width;
      canvas.height = image.height;
      const ctx = canvas.getContext('2d');
      ctx.drawImage(image, 0, 0);
      const pixels = ctx.getImageData(0, 0, image.width, image.height);
      if (baseline) {
        window.referencePixels = pixels;
        return;
      }
      const ref = window.referencePixels;
      if (ref.width !== pixels.width || ref.height !== pixels.height)
        throw Error('Recoloring a specimen changed its size');
      const hits = [0, 0, 0];
      for (let i = 0; i < pixels.data.length; i += 4) {
        for (let c = 0; c < 3; c++) if (pixels.data[i + c] - ref.data[i + c] > 32) hits[c]++;
      }
      return hits;
    },
    { base64: png.toString('base64'), baseline },
  );
}

function paintFindings(roles, witnessed) {
  const findings = [];
  for (const role of roles) {
    if (!witnessed.has(role)) findings.push(`No specimen for ${role}`);
    else if (!witnessed.get(role))
      findings.push(`Changing ${role} painted no pixels on its specimen`);
  }
  for (const role of witnessed.keys()) {
    if (!roles.includes(role)) findings.push(`Unexpected specimen for ${role}`);
  }
  return findings;
}

async function inspectPaint(page, gallery) {
  const witnessed = new Map();
  const draft = (colors, extras = {}) =>
    page.evaluate((definition) => window.galleryProbe.draft(definition), {
      colors,
      scheme: 'dark',
      ...extras,
    });
  // Three independent changes per screenshot: only the first role can increase red, only the second green,
  // and only the third blue. Comparing rendered pixels also works for antialiased glyphs and thin SVG strokes.
  // Each witness is the relevant specimen, not the document, a CSS declaration, a role label or a swatch list.
  async function witness(element, roles, state, extras) {
    await draft(black, extras);
    if (state) await state();
    await readImage(page, await element.screenshot(capture), true);
    for (let i = 0; i < roles.length; i += 3) {
      const batch = roles.slice(i, i + 3);
      await draft(
        { ...black, ...Object.fromEntries(batch.map((role, c) => [role, channels[c]])) },
        extras,
      );
      const hits = await readImage(page, await element.screenshot(capture));
      batch.forEach((role, c) => witnessed.set(role, witnessed.get(role) || hits[c] >= 2));
    }
  }
  await draft(black);
  await awaitFonts(page);
  const region = (name) => gallery.getByRole('region', { name, exact: true });
  const chart = gallery.getByRole('img', { name: 'Bar chart with seven series' });
  if (control) {
    const roles = ['chart-axis', 'chart-grid'];
    await witness(chart, roles);
    assert.deepEqual(paintFindings(roles, witnessed), [], 'The clean chart must paint both roles');
    witnessed.clear();
    if (control === 'unpainted-axis') {
      // The axis path still exists. Only the axis ink is gone.
      await page.addStyleTag({
        content:
          'svg[aria-label="Bar chart with seven series"] > path:nth-of-type(2) { stroke: none; }',
      });
    }
    // A new contract role without a witness must fail, even if all measured roles paint.
    await witness(chart, control === 'missing-axis-witness' ? ['chart-grid'] : roles);
    const named = controlFindings[control];
    const findings = paintFindings(roles, witnessed).filter(
      (finding) => process.env.ASSERTION_OFF !== 'says' || finding !== named,
    );
    if (findings.length === 0) return false;
    assert.deepEqual(findings, [named], `${control} must trip only its named assertion`);
    return true;
  }
  await inspectAssignments(gallery, draft);
  await witness(chart, [...groups.data, 'fg-on-data']);
  await witness(gallery.getByRole('list', { name: 'Chart series' }), groups.tint);
  await witness(gallery.locator('header'), [
    'bg-window',
    'fg',
    'icon-chevron',
    'icon',
    'icon-active',
  ]);
  await witness(region('Detail panel'), ['bg-island', ...groups.brand]);
  await witness(region('Resource table'), [...groups.status, 'icon-warning-mark']);
  await witness(region('Activity'), [
    'fg-secondary',
    'progress-track',
    'icon-info',
    'icon-success',
    'icon-warning',
    'icon-error',
    'success-fg',
    'warning-fg',
    'error-fg',
    'info-bg',
    'warning-bg',
    'error-bg',
    'success-bg',
  ]);
  await witness(region('Code editor').locator('pre'), ['fg-editor', 'fg-muted', ...groups.syntax]);
  await witness(region('Terminal'), groups.terminal);
  await witness(region('Diff').locator('pre'), groups.diff);
  await witness(region('Graph'), ['graph-canvas', 'graph-edge', 'graph-edge-weak', 'graph-ring']);
  const past = region('Graph').getByRole('radio', { name: 'Past' });
  await witness(region('Graph'), ['graph-canvas-past'], async () => {
    const live = region('Graph').getByRole('radio', { name: 'Live' });
    await live.focus();
    await page.keyboard.press('ArrowRight');
    assert.equal(await past.getAttribute('aria-checked'), 'true');
  });
  const states = region('Selection and focus');
  await witness(states, ['focus-ring']);
  await witness(states, ['warning-control'], () =>
    states.getByRole('textbox', { name: 'Retry limit' }).focus(),
  );
  await witness(states, ['error-control'], () =>
    states.getByRole('textbox', { name: 'Target name' }).focus(),
  );
  await witness(gallery.getByRole('tooltip'), ['bg-feedback', 'icon-help']);
  // The shadow is outside the tooltip's own border box.
  await witness(region('Tooltip'), groups.elevation);
  await witness(gallery.getByRole('dialog'), ['accent', 'fg-over-accent']);
  await witness(region('Menu'), ['bg-popup', 'border-popup', 'border-disabled', 'link']);
  const inactiveTab = gallery.getByRole('tab', { name: 'Jobs' });
  await witness(inactiveTab, ['hover-toolbar'], () => inactiveTab.hover());
  const command = gallery.getByRole('button', { name: 'Open details' });
  await command.hover();
  await witness(command, ['pressed'], () => page.mouse.down());
  await page.mouse.up();
  // A normal theme's quiet fills, lines, disabled inks and selection are made from its other colors; a high-contrast theme's are its own.
  const high = { contrast: 'high' };
  await witness(states, ['bg-inline', 'selection-active', 'border-control'], undefined, high);
  await witness(region('Detail panel'), ['border-subtle'], undefined, high);
  await witness(region('Menu'), ['fg-disabled', 'icon-disabled'], undefined, high);
  // The identity fills are no theme's to set, and a theme's preview shows what a theme can change.
  const silent = Object.values(unread).flat();
  assert.deepEqual(
    paintFindings(
      THEME_COLOR_ROLES.filter((role) => !silent.includes(role)),
      witnessed,
    ),
    [],
    'Every role a theme may set must paint its specimen',
  );
  witnessed.clear();
  await page.mouse.move(0, 0);
  await witness(gallery, silent);
  await witness(gallery, silent, undefined, high);
  assert.deepEqual(
    silent.filter((role) => witnessed.get(role)),
    [],
    'A role that paints has a specimen, and leaves the list of those that nothing reads',
  );
}

async function inspectStories(page, gallery, engine, viewport) {
  for (const [name, id] of Object.entries(stories)) {
    await page.mouse.move(0, 0);
    const high = id.startsWith('high-contrast');
    const theme = THEME_PALETTES.find((t) => t.id === id);
    const opposite = theme.scheme === 'dark' ? 'light' : 'dark';
    const host = high ? opposite : `high-contrast-${opposite}`;
    await page.evaluate(([story, host]) => window.galleryProbe.story(story, host), [name, host]);
    await awaitFonts(page);
    assert.equal(await page.locator('html').getAttribute('data-ov-theme'), host);
    assert.equal(
      await page
        .locator('html')
        .evaluate((el) =>
          getComputedStyle(el)
            .getPropertyValue('--_ov-selection-indicator')
            .trim()
            .startsWith('linear-gradient'),
        ),
      !high,
    );
    assert.equal(await gallery.evaluate((el) => getComputedStyle(el).colorScheme), theme.scheme);
    const rows = gallery.getByRole('region', { name: 'Example resources' }).getByRole('row');
    assert.equal(await rows.count(), 8, `${name}: header and all seven status rows`);
    for (const selected of [
      gallery.getByText('Active selection', { exact: true }),
      gallery.getByRole('button', { name: 'Open details' }),
    ]) {
      const shot = await selected.screenshot(capture);
      const sample = await selected.evaluate(async (el, base64) => {
        const img = new Image();
        img.src = `data:image/png;base64,${base64}`;
        await img.decode();
        const canvas = document.createElement('canvas');
        canvas.width = img.width;
        canvas.height = img.height;
        const ctx = canvas.getContext('2d');
        ctx.drawImage(img, 0, 0);
        const rgb = (y) =>
          [...ctx.getImageData(Math.floor(img.width / 2), y, 1, 1).data].slice(0, 3);
        return { edge: rgb(3), fill: rgb(5) };
      }, shot.toString('base64'));
      // What is chosen has the accent, darkened until its text reads: the rule of the theme (`grounds.ts`), and in high contrast the theme's own role.
      const chosen = new Map(
        groundProperties({ ...theme, contrast: high ? 'high' : 'normal' }),
      ).get('selection');
      assert.deepEqual(sample.fill, rgb(chosen), `${name}: selected face`);
      const edge = high ? theme.colors['border-control'] : chosen;
      assert.deepEqual(sample.edge, rgb(edge), `${name}: high-contrast indicator`);
    }
    if (process.env.GALLERY_SCREENSHOTS) {
      const dir = path.resolve(process.env.GALLERY_SCREENSHOTS, engine, viewport);
      await mkdir(dir, { recursive: true });
      await gallery.screenshot({ ...capture, path: path.join(dir, `${id}.png`) });
    }
  }
}

const build = buildEditorFixture(fixture);
try {
  const { server, url } = await serve(build.output);
  try {
    for (const engine of (process.env.ENGINES ?? 'chromium,webkit').split(',')) {
      const browser = await launch(engine);
      try {
        const errors = [];
        const page = await browser.newPage({ reducedMotion: 'reduce' });
        page.setDefaultTimeout(4000);
        page.on('pageerror', (e) => errors.push(e.message));
        await page.goto(new URL(fixture, url).href);
        const gallery = page.getByRole('region', { name: 'Theme gallery', exact: true });
        const sizes = (process.env.VIEWPORTS ?? Object.keys(views).join(',')).split(',');
        if (control) {
          await page.setViewportSize(views[sizes[0]]);
          if (await inspectPaint(page, gallery)) {
            console.log(`${engine}: detected ${control}: ${controlFindings[control]}`);
          } else {
            console.log(`${engine}: NOT DETECTED: ${control}`);
            process.exitCode = 1;
          }
        } else {
          for (const [i, size] of sizes.entries()) {
            await page.setViewportSize(views[size]);
            await inspectStories(page, gallery, engine, size);
            if (i === 0) await inspectPaint(page, gallery);
          }
          console.log(
            `${engine}: ${THEME_COLOR_ROLES.length - Object.values(unread).flat().length} roles painted their specimens; four stories rendered at ${sizes.join(', ')}`,
          );
        }
        assert.deepEqual(errors, [], 'Gallery raised a browser error');
      } finally {
        await browser.close();
      }
    }
  } finally {
    await new Promise((resolve) => server.close(resolve));
  }
} finally {
  build.cleanup();
}
