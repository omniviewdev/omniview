/**
 * The thumbnails of the overview: a screenshot of the first example of every part, in a dark theme and in a light one, at the size of `THUMBNAIL`. `pnpm build` runs this
 * after Vite, because the examples are drawn by the frame it built (`frame.html`), and the files go into `dist/thumbs/<scheme>/<slug>.webp`, where the overview looks for them.
 *
 * The files show the same every time. The frame runs on a clock that this step owns (Playwright's, set to a fixed day and stopped before the page runs a line): nothing in an
 * example moves unless the step moves it, one 16 ms frame at a time, so a stream of log lines, or a "now" that follows the clock, is in the same place in every build. The step
 * never waits for time to pass. It waits for what the page can say: that its fonts are loaded, that no request is in flight, and that it has stopped changing for a few frames.
 * (What the page cannot say is left to the step: the browser's own clock, which CSS animations and observers run on, is held by `freeze` and by the frames drawn in `draw`.)
 * Of the 230 files, one (the light `data-view`) can differ between builds by one level of one channel in one pixel: the rasterizer of the browser, not the page.
 *
 * A browser is needed: `pnpm exec playwright install chromium`, once. `KIT_DOCS_SKIP_THUMBNAILS=1` skips the step for a local build (the overview then shows the glyph and the
 * name of each part in place of its screenshot). CI never skips it: the variable fails a build that has `CI` set.
 */
import { existsSync, mkdirSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { createServer, type Server } from 'node:http';
import { availableParallelism } from 'node:os';
import { dirname, extname, join, normalize, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
import { chromium, type Browser, type BrowserContext } from 'playwright';
import {
  DEFAULT_DENSITY,
  DEFAULT_TEXT_SIZE,
  THEMES,
  type ThemeId,
} from '../../kit/src/generated/tokenNames.ts';
import type { PreviewUpdate } from '../src/Preview.tsx';
import type { PreviewLayout } from './exampleSources.ts';
import type { NavFile } from './nav.ts';
import type { PartFile } from './partFile.ts';
import {
  THUMBNAIL,
  THUMBNAIL_SCHEMES,
  THUMBNAIL_THEMES,
  thumbnailPath,
  type ThumbnailScheme,
} from './thumbSpec.ts';

/** `1` in this variable skips the step. It is an error where `CI` is set. */
export const SKIP_VARIABLE = 'KIT_DOCS_SKIP_THUMBNAILS';

/** All the thumbnails together may not weigh more than this. The site is a few megabytes, and a thumbnail that grew would be paid for by every reader of the overview. */
export const BUDGET_BYTES = 2 * 1024 * 1024;

/** The quality of the WebP files, 0 to 100. */
const QUALITY = 80;

/** One example may take this long, in real time, before the step gives up on it: a request that never ends would otherwise hold the build until the job's own limit. */
const DEADLINE_MS = 60_000;

export type Viewport = { width: number; height: number };

/** The box of what an example paints, in the window's own pixels. */
export type Ink = { left: number; top: number; right: number; bottom: number };

/**
 * The windows an example is drawn in, the largest first. A thumbnail is a screenshot of the first, scaled down to `THUMBNAIL`. A part that paints little is drawn in a smaller
 * window, and so is scaled up more, so that its card shows the part and not a speck in a field. Each is a whole number of pixels, and `scaleOf` makes each `THUMBNAIL` wide.
 */
export const VIEWPORTS: readonly Viewport[] = [
  { width: 640, height: 400 },
  { width: 512, height: 320 },
  { width: 400, height: 250 },
  { width: 320, height: 200 },
  { width: 256, height: 160 },
  { width: 192, height: 120 },
  { width: 160, height: 100 },
];

/** A part is drawn in the smallest window in which what it paints takes up no more than this much of either side. */
const FILL = 0.45;

/** Which of the `VIEWPORTS` to try for a part that paints `ink` in the first: the smallest in which it is still no more than `FILL` of either side. */
export function viewportIndexFor(ink: Ink): number {
  const width = ink.right - ink.left;
  const height = ink.bottom - ink.top;
  const found = VIEWPORTS.findLastIndex(
    (viewport) => width <= viewport.width * FILL && height <= viewport.height * FILL,
  );
  return Math.max(found, 0);
}

/** Whether what was painted is all in the window: a part that is cut off by it is drawn in a larger one. */
export const fitsIn = (ink: Ink, { width, height }: Viewport) =>
  ink.left >= 0 && ink.top >= 0 && ink.right <= width && ink.bottom <= height;

/** How many pixels of the file a CSS pixel of the window is. */
export const scaleOf = ({ width }: Viewport) => THUMBNAIL.width / width;

/** The day the frame's clock stands on, noon UTC: the day that Kit's own examples are set on, where they say what "now" is. */
const EPOCH = Date.UTC(2026, 11, 14, 12, 0, 0);
const FRAME_MS = 16;
/** The instant the clock is stopped at, after the start of the fixed day: far more than the real time that passes before the call that stops it. */
const STOP_AFTER_MS = 60_000;
/** A page has settled once it has not changed for this many frames, and not before this much clock time has passed: a part that draws after a delay (250 ms) has drawn by then. */
const QUIET_FRAMES = 6;
const SETTLE_MIN_MS = 1000;
/** The clock stops here however the page moves: an example that never stops (a stream) is then in the same place in every build. */
const SETTLE_MAX_MS = 2000;

type Env = Readonly<Record<string, string | undefined>>;

/** Whether the step is skipped. Skipping is for a local build: where `CI` is set it is an error, so that a published site never goes without its thumbnails. */
export function skipRequested(env: Env): boolean {
  const asked = (value: string | undefined) =>
    value !== undefined && value !== '' && value !== '0' && value.toLowerCase() !== 'false';
  if (!asked(env[SKIP_VARIABLE])) return false;
  if (asked(env.CI))
    throw new Error(
      `${SKIP_VARIABLE} is set, and so is CI: a published site has its thumbnails. Unset ${SKIP_VARIABLE}.`,
    );
  return true;
}

export type ThumbnailJob = {
  part: string;
  slug: string;
  /** The example the part's page opens with, which its card shows. */
  example: string;
  layout: PreviewLayout;
  scheme: ThumbnailScheme;
  theme: ThemeId;
  /** Under the site root: `thumbs/dark/data-table.webp`. */
  path: string;
};

/**
 * A scheme's theme must be a theme of that scheme. The frame falls back to Kit's default theme for an id it does not know, which would make every "light" thumbnail dark
 * with nothing to say so.
 */
export function checkThemes(
  themes: readonly { id: string; scheme: string }[] = THEMES,
  chosen: Readonly<Record<string, string>> = THUMBNAIL_THEMES,
): void {
  for (const [scheme, id] of Object.entries(chosen)) {
    if (themes.find((theme) => theme.id === id)?.scheme !== scheme)
      throw new Error(
        `THUMBNAIL_THEMES.${scheme} is "${id}", which is not a ${scheme} theme of Kit`,
      );
  }
}

/** One job for every part the overview lists, in each scheme. */
export function thumbnailJobs(
  nav: NavFile,
  files: ReadonlyMap<string, Pick<PartFile, 'primary' | 'examples'>>,
): ThumbnailJob[] {
  checkThemes();
  const listed = nav.sections
    .flatMap(({ categories }) => categories.flatMap(({ parts }) => parts))
    .filter(({ hidden }) => !hidden);
  return listed.flatMap(({ part, slug }) => {
    const file = files.get(part);
    const example = file?.examples.find(({ name }) => name === file.primary);
    if (!file || !example)
      throw new Error(
        `${part} has no first example "${file?.primary}" in its page file: its card has no screenshot to show`,
      );
    return THUMBNAIL_SCHEMES.map((scheme): ThumbnailJob => ({
      part,
      slug,
      example: example.name,
      layout: example.layout,
      scheme,
      theme: THUMBNAIL_THEMES[scheme],
      path: thumbnailPath(scheme, slug),
    }));
  });
}

/** The size of a WebP file, in pixels, read from its header: the step checks that every file is the size that the cards reserve for it. */
export function webpSize(file: Uint8Array): Viewport {
  const text = (at: number, length: number) =>
    String.fromCharCode(...file.subarray(at, at + length));
  if (file.length < 30 || text(0, 4) !== 'RIFF' || text(8, 4) !== 'WEBP')
    throw new Error('The file is not a WebP image');
  const view = new DataView(file.buffer, file.byteOffset, file.byteLength);
  switch (text(12, 4)) {
    // Lossy: after the start code of the frame, two 14-bit sizes.
    case 'VP8 ':
      return {
        width: view.getUint16(26, true) & 0x3fff,
        height: view.getUint16(28, true) & 0x3fff,
      };
    // Lossless: a signature byte, then two 14-bit sizes, each less one.
    case 'VP8L': {
      const bits = view.getUint32(21, true);
      return { width: (bits & 0x3fff) + 1, height: ((bits >> 14) & 0x3fff) + 1 };
    }
    // Extended: two 24-bit sizes, each less one.
    case 'VP8X':
      return {
        width: (file[24]! | (file[25]! << 8) | (file[26]! << 16)) + 1,
        height: (file[27]! | (file[28]! << 8) | (file[29]! << 16)) + 1,
      };
    default:
      throw new Error(`The WebP file has a chunk that is not known: ${text(12, 4)}`);
  }
}

/** The weight of the files, checked against the budget. The error names the largest of them, which are the ones to look at. */
export function checkBudget(
  files: readonly { path: string; bytes: number }[],
  budget = BUDGET_BYTES,
): number {
  const total = files.reduce((sum, { bytes }) => sum + bytes, 0);
  if (total > budget) {
    const largest = [...files]
      .sort((a, b) => b.bytes - a.bytes)
      .slice(0, 3)
      .map(({ path, bytes }) => `${path} (${(bytes / 1024).toFixed(1)} KB)`);
    throw new Error(
      `The thumbnails weigh ${(total / 1024 / 1024).toFixed(2)} MB, over the budget of ${(budget / 1024 / 1024).toFixed(2)} MB. The largest: ${largest.join(', ')}`,
    );
  }
  return total;
}

const MIME: Readonly<Record<string, string>> = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.woff2': 'font/woff2',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.webp': 'image/webp',
};

/** The site as the browser sees it: `dist/` at the root of an address of its own. */
function serve(dist: string): Promise<{ server: Server; origin: string }> {
  const root = normalize(dist + sep);
  const server = createServer((request, response) => {
    const file = normalize(
      join(dist, decodeURIComponent(new URL(request.url ?? '/', 'http://localhost').pathname)),
    );
    if (!file.startsWith(root) || !existsSync(file) || !statSync(file).isFile()) {
      response.writeHead(404).end();
      return;
    }
    response
      .writeHead(200, { 'content-type': MIME[extname(file)] ?? 'application/octet-stream' })
      .end(readFileSync(file));
  });
  const { promise, resolve, reject } = Promise.withResolvers<{ server: Server; origin: string }>();
  server.once('error', reject);
  server.listen(0, '127.0.0.1', () => {
    const address = server.address();
    if (address === null || typeof address === 'string')
      reject(new Error('The server of the build has no port'));
    else resolve({ server, origin: `http://127.0.0.1:${address.port}` });
  });
  return promise;
}

/** The requests of a context that are in flight: the step does not go on while a chunk or a worker of an example is on its way. */
class Network {
  readonly pending = new Set<object>();
  private waiting: (() => void)[] = [];

  constructor(context: BrowserContext) {
    context.on('request', (request) => this.pending.add(request));
    const done = (request: object) => {
      this.pending.delete(request);
      if (this.pending.size === 0) for (const resolve of this.waiting.splice(0)) resolve();
    };
    context.on('requestfinished', done);
    context.on('requestfailed', done);
  }

  idle(): Promise<void> {
    if (this.pending.size === 0) return Promise.resolve();
    const { promise, resolve } = Promise.withResolvers<void>();
    this.waiting.push(resolve);
    return promise;
  }
}

// What follows up to `draw` runs in the page: Playwright sends the source of each function, so each is whole in itself.

/**
 * The box of what the example paints on its stage: its text, its glyphs, images and fields, and the boxes it fills or outlines. A box that spans the stage (a row, a banner)
 * does not count: it follows the window, and would make a line of text look like a page. Nothing if the example paints nothing.
 */
function measure(): { left: number; top: number; right: number; bottom: number } | undefined {
  const stage = document.querySelector('.canvas-stage');
  if (!stage) return undefined;
  const spans = stage.getBoundingClientRect().width * 0.9;
  const boxes: { left: number; top: number; right: number; bottom: number }[] = [];
  const add = ({ left, top, right, bottom }: DOMRect) => {
    if (right - left >= 3 && bottom - top >= 3) boxes.push({ left, top, right, bottom });
  };
  const shown = (element: Element) =>
    element.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true });
  const clear = (color: string) => color === 'transparent' || color === 'rgba(0, 0, 0, 0)';
  const edge = (style: CSSStyleDeclaration, side: string) =>
    parseFloat(style.getPropertyValue(`border-${side}-width`)) > 0 &&
    style.getPropertyValue(`border-${side}-style`) !== 'none' &&
    !clear(style.getPropertyValue(`border-${side}-color`));
  const range = document.createRange();
  const walker = document.createTreeWalker(stage, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT);
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    if (node instanceof Text) {
      if (node.data.trim() === '' || !node.parentElement || !shown(node.parentElement)) continue;
      range.selectNodeContents(node);
      for (const rect of range.getClientRects()) add(rect);
    } else if (node instanceof Element && shown(node)) {
      const style = getComputedStyle(node);
      const paints =
        /^(?:svg|img|canvas|video|input|select|textarea|progress|meter)$/i.test(node.localName) ||
        !clear(style.backgroundColor) ||
        style.backgroundImage !== 'none' ||
        style.boxShadow !== 'none' ||
        (edge(style, 'top') && edge(style, 'bottom')) ||
        (edge(style, 'left') && edge(style, 'right'));
      const rect = node.getBoundingClientRect();
      if (paints && rect.width < spans) add(rect);
    }
  }
  if (boxes.length === 0) return undefined;
  return {
    left: Math.min(...boxes.map((box) => box.left)),
    top: Math.min(...boxes.map((box) => box.top)),
    right: Math.max(...boxes.map((box) => box.right)),
    bottom: Math.max(...boxes.map((box) => box.bottom)),
  };
}

/** How many changes of the document there have been, once the text has the fonts it needs and the images are decoded. Nothing here depends on the clock, which is stopped. */
async function afterFrame(): Promise<number> {
  // One turn of the page's own event loop: what React and the observers have queued is done when it ends.
  const turn = () => {
    const { promise, resolve } = Promise.withResolvers<void>();
    const { port1, port2 } = new MessageChannel();
    port1.onmessage = () => resolve();
    port2.postMessage(0);
    return promise;
  };
  await turn();
  // Reading a size is what makes the browser find the faces that new text needs, and start to load them.
  void document.documentElement.offsetHeight;
  await document.fonts.ready;
  await Promise.all([...document.images].map((image) => image.decode().catch(() => undefined)));
  await turn();
  return (window as typeof window & { __thumbnailChanges: number }).__thumbnailChanges;
}

/** Put an example on the stage of the frame, and start counting the changes of the document. */
async function mount(message: PreviewUpdate): Promise<void> {
  // Every face the stylesheet declares is loaded before the example is drawn. A part that measures its text as it mounts would otherwise measure the font that was there when
  // it did, the fallback or Kit's, as the load happened to go.
  await Promise.all([...document.fonts].map((face) => face.load()));
  const counted = window as typeof window & { __thumbnailChanges: number };
  counted.__thumbnailChanges = 0;
  new MutationObserver(() => {
    counted.__thumbnailChanges += 1;
  }).observe(document, { subtree: true, childList: true, attributes: true, characterData: true });
  // The frame is the top window here, so it is its own parent: the message comes from the window that it trusts.
  window.postMessage(message, window.location.origin);
}

/**
 * The state a page is measured and shot in. CSS animations and transitions run on the browser's own clock, which the step does not hold, so a fade-in that starts after a delay
 * would be half done, or not begun, as the machine happened to be. Those that end are put at their end, and those that do not (a spinner) at their start; no field shows its caret.
 */
function freeze(): void {
  for (const animation of document.getAnimations()) {
    if (Number.isFinite(animation.effect?.getComputedTiming().iterations)) animation.finish();
    else animation.cancel();
  }
  document.head.append(
    Object.assign(document.createElement('style'), {
      textContent: '* { caret-color: transparent !important; }',
    }),
  );
}

/** Draw one example in a window and wait until it is at rest. The caller closes the context. */
async function draw(browser: Browser, origin: string, job: ThumbnailJob, viewport: Viewport) {
  const context = await browser.newContext({
    viewport,
    deviceScaleFactor: scaleOf(viewport),
    colorScheme: job.scheme,
    reducedMotion: 'reduce',
    // What an example prints of a date or a number is the same on every machine.
    locale: 'en-US',
    timezoneId: 'UTC',
  });
  try {
    const label = `${job.part}.${job.example}`;
    const network = new Network(context);
    const page = await context.newPage();
    const session = await context.newCDPSession(page);

    // The steps below wait on the page, and the page may never answer: an example that throws leaves no stage to wait for, and a request may not end.
    const failure = Promise.withResolvers<never>();
    failure.promise.catch(() => undefined);
    const errors: string[] = [];
    page.on('pageerror', (error) => {
      errors.push(error.message);
      failure.reject(new Error(`${label} threw: ${error.message}`));
    });
    AbortSignal.timeout(DEADLINE_MS).addEventListener(
      'abort',
      () => failure.reject(new Error(`${label} was not at rest after ${DEADLINE_MS / 1000} s`)),
      { once: true },
    );
    const within = <T>(wait: Promise<T>) => Promise.race([wait, failure.promise]);

    // The clock starts on the fixed day and is stopped before the page has run a line: from here on, time is what `runFor` gives it. It runs until it is stopped, and a stop that
    // is already past is an error, so it stops a while after the start: the same instant, whatever the machine was doing between the two calls.
    await page.clock.install({ time: EPOCH });
    await page.clock.pauseAt(EPOCH + STOP_AFTER_MS);
    await within(page.goto(`${origin}/frame.html`));
    const update: PreviewUpdate = {
      type: 'kit-preview:update',
      revision: 1,
      group: job.part,
      name: job.example,
      layout: job.layout,
      appearance: { theme: job.theme, density: DEFAULT_DENSITY, textSize: DEFAULT_TEXT_SIZE },
      overrides: {},
      tokenNames: [],
    };
    await within(page.evaluate(mount, update));
    await within(page.waitForSelector('.canvas-stage > *', { state: 'attached' }));

    // The callbacks of the page's observers come when the browser draws a frame, and it draws one when it likes: an example that starts a stream when it comes into view would
    // start it at a different time in each build. So the step draws frames itself (the smallest screenshot there is), with the clock still stopped, until the observers have said
    // all they have to say; only then does time start.
    let changes = await within(page.evaluate(afterFrame));
    for (let calm = 0; calm < 2;) {
      await within(
        session.send('Page.captureScreenshot', {
          format: 'jpeg',
          quality: 1,
          clip: { x: 0, y: 0, width: 1, height: 1, scale: 1 },
        }),
      );
      const now = await within(page.evaluate(afterFrame));
      calm = now === changes ? calm + 1 : 0;
      changes = now;
    }
    let quiet = 0;
    for (let elapsed = 0; elapsed < SETTLE_MAX_MS; elapsed += FRAME_MS) {
      await within(network.idle());
      await within(page.clock.runFor(FRAME_MS));
      const now = await within(page.evaluate(afterFrame));
      quiet = now === changes ? quiet + 1 : 0;
      changes = now;
      if (quiet >= QUIET_FRAMES && elapsed >= SETTLE_MIN_MS && network.pending.size === 0) break;
    }
    if (errors.length > 0) throw new Error(`${label} threw: ${errors[0]}`);
    await within(page.evaluate(freeze));
    return { context, page, session };
  } catch (error) {
    await context.close();
    throw error;
  }
}

/** The screenshot of one job, as a WebP file of `THUMBNAIL`'s size. */
async function render(browser: Browser, origin: string, job: ThumbnailJob): Promise<Buffer> {
  const first = await draw(browser, origin, job, VIEWPORTS[0]!);
  let chosen = first;
  try {
    // A part that fills its frame fills the window. One that sits in it is measured, and drawn again in a smaller window if it paints little: the smallest that shows it whole.
    if (job.layout !== 'fill') {
      const ink = await first.page.evaluate(measure);
      if (!ink) throw new Error(`${job.part}.${job.example} paints nothing on its stage`);
      for (let index = viewportIndexFor(ink); index > 0; index -= 1) {
        const candidate = await draw(browser, origin, job, VIEWPORTS[index]!);
        const seen = await candidate.page.evaluate(measure);
        if (seen && fitsIn(seen, VIEWPORTS[index]!)) {
          chosen = candidate;
          break;
        }
        await candidate.context.close();
      }
    }
    const viewport = chosen.page.viewportSize()!;
    const { data } = await chosen.session.send('Page.captureScreenshot', {
      format: 'webp',
      quality: QUALITY,
      clip: { x: 0, y: 0, ...viewport, scale: scaleOf(viewport) },
      captureBeyondViewport: false,
    });
    return Buffer.from(data, 'base64');
  } finally {
    await first.context.close();
    if (chosen !== first) await chosen.context.close();
  }
}

/** Run `work` on every item, `size` at a time, to the end. The errors of all of them come back together. */
async function pool<T>(
  items: readonly T[],
  size: number,
  work: (item: T) => Promise<void>,
): Promise<Error[]> {
  const queue = [...items];
  const errors: Error[] = [];
  await Promise.all(
    Array.from({ length: Math.min(size, queue.length) }, async () => {
      for (let item = queue.shift(); item !== undefined; item = queue.shift()) {
        try {
          await work(item);
        } catch (error) {
          errors.push(error instanceof Error ? error : new Error(String(error)));
        }
      }
    }),
  );
  return errors;
}

async function launch(): Promise<Browser> {
  try {
    // `--font-render-hinting=none` gives the linear glyph advances that every platform agrees on; the colour profile is the one the page is written in.
    return await chromium.launch({
      args: ['--font-render-hinting=none', '--force-color-profile=srgb'],
    });
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    if (!/executable doesn't exist/i.test(message)) throw error;
    const skip = process.env.CI ? '' : `, or set ${SKIP_VARIABLE}=1 to build without thumbnails`;
    throw new Error(
      `The browser for the thumbnails is not installed. Run \`pnpm --filter @omniviewdev/kit-docs exec playwright install chromium\`${skip}.\n${message}`,
    );
  }
}

/** Make the thumbnails of the site that Vite built in `dist`. Returns what it made, or nothing if the step was skipped. */
export async function makeThumbnails(dist: string, env: Env = process.env) {
  if (skipRequested(env)) {
    console.log(
      `Skipped the thumbnails (${SKIP_VARIABLE}): the overview shows the glyph and the name of each part instead.`,
    );
    return undefined;
  }
  const nav: NavFile = JSON.parse(readFileSync(join(dist, 'nav.json'), 'utf8'));
  const files = new Map<string, PartFile>();
  for (const { part, hidden } of nav.sections.flatMap(({ categories }) =>
    categories.flatMap(({ parts }) => parts),
  )) {
    if (!hidden)
      files.set(part, JSON.parse(readFileSync(join(dist, 'parts', `${part}.json`), 'utf8')));
  }
  const jobs = thumbnailJobs(nav, files);

  const started = Date.now();
  const output = join(dist, 'thumbs');
  rmSync(output, { recursive: true, force: true });
  const { server, origin } = await serve(dist);
  const browser = await launch();
  const made: { path: string; bytes: number }[] = [];
  try {
    const errors = await pool(
      jobs,
      Math.max(1, Math.min(4, availableParallelism())),
      async (job) => {
        const file = await render(browser, origin, job);
        const size = webpSize(file);
        if (size.width !== THUMBNAIL.width || size.height !== THUMBNAIL.height) {
          throw new Error(
            `${job.path} is ${size.width}×${size.height}, not ${THUMBNAIL.width}×${THUMBNAIL.height}`,
          );
        }
        const target = join(dist, job.path);
        mkdirSync(dirname(target), { recursive: true });
        writeFileSync(target, file);
        made.push({ path: job.path, bytes: file.length });
      },
    );
    if (errors.length > 0)
      throw new Error(
        `${errors.length} thumbnails failed:\n${errors.map(({ message }) => `  ${message}`).join('\n')}`,
      );
  } finally {
    await browser.close();
    server.close();
  }
  const bytes = checkBudget(made);
  const parts = jobs.length / THUMBNAIL_SCHEMES.length;
  console.log(
    `Made ${made.length} thumbnails of ${THUMBNAIL.width}×${THUMBNAIL.height} (${parts} parts in ${THUMBNAIL_SCHEMES.length} themes), ${(bytes / 1024 / 1024).toFixed(2)} MB in all, in ${((Date.now() - started) / 1000).toFixed(1)} s.`,
  );
  return { count: made.length, bytes };
}

if (import.meta.main) {
  await makeThumbnails(fileURLToPath(new URL('../dist', import.meta.url)));
}
