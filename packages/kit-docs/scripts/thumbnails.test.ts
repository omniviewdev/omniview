import assert from 'node:assert/strict';
import { test } from 'node:test';
import type { NavFile, NavFilePart } from './nav.ts';
import {
  BUDGET_BYTES,
  SKIP_VARIABLE,
  VIEWPORTS,
  checkBudget,
  checkThemes,
  fitsIn,
  makeThumbnails,
  scaleOf,
  skipRequested,
  thumbnailJobs,
  viewportIndexFor,
  webpSize,
  type Ink,
} from './thumbnails.ts';
import { THUMBNAIL, THUMBNAIL_THEMES, thumbnailPath } from './thumbSpec.ts';

const part = (name: string, slug: string, extra: Partial<NavFilePart> = {}): NavFilePart => ({
  part: name,
  slug,
  label: name,
  icon: 'box',
  summary: '',
  examples: 1,
  source: 'tag',
  ...extra,
});
const nav = (parts: NavFilePart[]): NavFile => ({
  revision: 'abc',
  version: '1.0.0',
  sections: [
    {
      id: 'components',
      label: 'Components',
      pages: [],
      categories: [
        { id: 'one', label: 'One', icon: 'box', parts: parts.slice(0, 2) },
        { id: 'two', label: 'Two', icon: 'box', parts: parts.slice(2) },
      ],
    },
  ],
});
const file = (primary: string, layout: 'centered' | 'padded' | 'fill' = 'centered') => ({
  primary,
  examples: [
    { name: 'Other', source: '', layout: 'centered' as const },
    { name: primary, source: '', layout },
  ],
});

test('the thumbnails are skipped on request, but never where CI is set', () => {
  assert.equal(skipRequested({}), false);
  assert.equal(skipRequested({ [SKIP_VARIABLE]: '1' }), true);
  assert.equal(skipRequested({ [SKIP_VARIABLE]: 'true' }), true);
  for (const off of ['', '0', 'false', 'FALSE'])
    assert.equal(skipRequested({ [SKIP_VARIABLE]: off }), false, off);
  // CI without the variable makes them; CI with it is a build that would publish a site without them.
  assert.equal(skipRequested({ CI: 'true' }), false);
  assert.throws(() => skipRequested({ CI: 'true', [SKIP_VARIABLE]: '1' }), /CI/);
  assert.equal(skipRequested({ CI: 'false', [SKIP_VARIABLE]: '1' }), true);
});

test('a skipped step touches nothing: no site, no browser', async (context) => {
  // Its message would read as a skipped step in the log of a build that made the thumbnails.
  context.mock.method(console, 'log', () => undefined);
  assert.equal(await makeThumbnails('/nowhere/at/all', { [SKIP_VARIABLE]: '1' }), undefined);
  await assert.rejects(makeThumbnails('/nowhere/at/all', { [SKIP_VARIABLE]: '1', CI: '1' }), /CI/);
});

test('every part the overview lists gets one job for each scheme, from the example its page opens with', () => {
  const jobs = thumbnailJobs(
    nav([
      part('Button', 'button'),
      part('DataTable', 'data-table'),
      part('Sheet', 'sheet'),
      part('Hidden', 'hidden', { hidden: 'nav' }),
    ]),
    new Map([
      ['Button', file('Primary')],
      ['DataTable', file('Default', 'fill')],
      ['Sheet', file('Open')],
    ]),
  );
  assert.deepEqual(
    jobs.map(({ part: name, scheme, example, layout, theme, path }) => [
      name,
      scheme,
      example,
      layout,
      theme,
      path,
    ]),
    [
      ['Button', 'dark', 'Primary', 'centered', 'void', 'thumbs/dark/button.webp'],
      ['Button', 'light', 'Primary', 'centered', 'light', 'thumbs/light/button.webp'],
      ['DataTable', 'dark', 'Default', 'fill', 'void', 'thumbs/dark/data-table.webp'],
      ['DataTable', 'light', 'Default', 'fill', 'light', 'thumbs/light/data-table.webp'],
      ['Sheet', 'dark', 'Open', 'centered', 'void', 'thumbs/dark/sheet.webp'],
      ['Sheet', 'light', 'Open', 'centered', 'light', 'thumbs/light/sheet.webp'],
    ],
  );
});

test('a part with no page file, or none for its first example, is an error and not a card with nothing to show', () => {
  assert.throws(
    () => thumbnailJobs(nav([part('Button', 'button')]), new Map()),
    /Button has no first example/,
  );
  assert.throws(
    () =>
      thumbnailJobs(
        nav([part('Button', 'button')]),
        new Map([['Button', { primary: 'Gone', examples: [] }]]),
      ),
    /"Gone"/,
  );
});

test('the page and the step agree on where a thumbnail is', () => {
  assert.equal(thumbnailPath('light', 'key-hint'), 'thumbs/light/key-hint.webp');
});

test("a theme that is not of its scheme fails the step: the frame would draw Kit's default one and every thumbnail would be of one theme", () => {
  const themes = [
    { id: 'void', scheme: 'dark' },
    { id: 'light', scheme: 'light' },
    { id: 'solarized-light', scheme: 'light' },
  ];
  assert.doesNotThrow(() => checkThemes(themes, { dark: 'void', light: 'light' }));
  assert.throws(() => checkThemes(themes, { dark: 'void', light: 'paper' }), /light is "paper"/);
  assert.throws(
    () => checkThemes(themes, { dark: 'solarized-light', light: 'light' }),
    /dark is "solarized-light"/,
  );
  // The ones the site uses are themes of Kit.
  assert.doesNotThrow(() => checkThemes());
  assert.deepEqual(THUMBNAIL_THEMES, { dark: 'void', light: 'light' });
});

test('every window is a whole number of pixels that scales to the size of the file, in its aspect ratio', () => {
  for (const viewport of VIEWPORTS) {
    assert.ok(
      Number.isInteger(viewport.width) && Number.isInteger(viewport.height),
      `${viewport.width}×${viewport.height}`,
    );
    assert.ok(Math.abs(viewport.width * scaleOf(viewport) - THUMBNAIL.width) < 1e-9);
    assert.ok(
      Math.abs(viewport.height * scaleOf(viewport) - THUMBNAIL.height) < 1e-9,
      `${viewport.width}×${viewport.height} has the aspect ratio of the file`,
    );
  }
  assert.deepEqual(
    VIEWPORTS.map(({ width }) => width),
    [...VIEWPORTS.map(({ width }) => width)].sort((a, b) => b - a),
  );
});

test('a part that paints little is drawn in a smaller window, and one that paints a lot in the largest', () => {
  const ink = (width: number, height: number): Ink => ({
    left: 100,
    top: 100,
    right: 100 + width,
    bottom: 100 + height,
  });
  // A button of 67×28 and a glyph of 12×12 are shown as large as the windows allow; a table is not shown larger than it is.
  assert.equal(viewportIndexFor(ink(12, 12)), VIEWPORTS.length - 1);
  assert.equal(viewportIndexFor(ink(67, 28)), VIEWPORTS.length - 1);
  assert.equal(viewportIndexFor(ink(600, 300)), 0);
  assert.equal(viewportIndexFor(ink(288, 100)), 0);
  // In between, the window is the smallest in which it takes up no more than 45%: one more step down and it would take more.
  const mid = viewportIndexFor(ink(140, 40));
  assert.ok(mid > 0 && mid < VIEWPORTS.length - 1);
  assert.ok(140 <= VIEWPORTS[mid]!.width * 0.45);
  assert.ok(140 > VIEWPORTS[mid + 1]!.width * 0.45);
});

test('what is cut off by its window does not fit it', () => {
  const window = { width: 320, height: 200 };
  assert.equal(fitsIn({ left: 10, top: 10, right: 320, bottom: 200 }, window), true);
  assert.equal(fitsIn({ left: 10, top: 10, right: 321, bottom: 100 }, window), false);
  assert.equal(fitsIn({ left: 10, top: 10, right: 100, bottom: 201 }, window), false);
  assert.equal(fitsIn({ left: -1, top: 10, right: 100, bottom: 100 }, window), false);
});

// A WebP file is a RIFF container: `RIFF`, its size, `WEBP`, then a chunk (a name, its size, its bytes) that says what the image is.
const ascii = (text: string) => [...text].map((char) => char.charCodeAt(0));
const little = (value: number, length: number) =>
  Array.from({ length }, (_, index) => (value >>> (8 * index)) & 255);
const webp = (chunk: string, body: number[]) =>
  Uint8Array.from([
    ...ascii('RIFF'),
    ...little(12 + body.length, 4),
    ...ascii('WEBP'),
    ...ascii(chunk),
    ...little(body.length, 4),
    ...body,
  ]);

test('the size of a file is read from its header, in each of the three forms of a WebP file', () => {
  // What Chromium writes: extended, with a flag for its colour profile and the two sizes, each less one, in 24 bits. This is the head of a file the step made.
  const real = Uint8Array.from(
    Buffer.from('52494646300a000057454250565038580a00000020000000df01002b0100', 'hex'),
  );
  assert.deepEqual(webpSize(real), { width: 480, height: 300 });
  assert.deepEqual(webpSize(webp('VP8X', [0x20, 0, 0, 0, ...little(479, 3), ...little(299, 3)])), {
    width: 480,
    height: 300,
  });
  // Lossy: a frame tag, the start code 9d 01 2a, then two 14-bit sizes.
  assert.deepEqual(
    webpSize(webp('VP8 ', [0, 0, 0, 0x9d, 0x01, 0x2a, ...little(480, 2), ...little(300, 2)])),
    { width: 480, height: 300 },
  );
  // Lossless: a signature byte (2f), then both sizes, each less one, in 28 bits.
  assert.deepEqual(
    webpSize(webp('VP8L', [0x2f, ...little((479 | (299 << 14)) >>> 0, 4), 0, 0, 0, 0, 0])),
    { width: 480, height: 300 },
  );
  assert.throws(
    () => webpSize(Uint8Array.from([0x89, ...ascii('PNG'), ...new Array<number>(40).fill(0)])),
    /not a WebP/,
  );
});

test('the thumbnails weigh what the budget allows, and the error names the files to look at', () => {
  assert.equal(
    checkBudget(
      [
        { path: 'a', bytes: 10 },
        { path: 'b', bytes: 20 },
      ],
      100,
    ),
    30,
  );
  assert.throws(
    () =>
      checkBudget(
        [
          { path: 'thumbs/dark/small.webp', bytes: 1024 },
          { path: 'thumbs/dark/big.webp', bytes: 2 * 1024 * 1024 },
        ],
        BUDGET_BYTES,
      ),
    /over the budget of 2\.00 MB\. The largest: thumbs\/dark\/big\.webp \(2048\.0 KB\)/,
  );
});
