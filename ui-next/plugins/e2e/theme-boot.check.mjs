// Run against the packaged ui-next server. For native capture, use
// OMNIVIEW_THEME_BOOT_SEED_ONLY=1 and reuse the printed HOME without copying it.
import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { createHash, randomUUID } from 'node:crypto';
import { once } from 'node:events';
import { mkdir, mkdtemp, readFile, realpath, rm, writeFile } from 'node:fs/promises';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';
import { chromium, webkit } from 'playwright';

const root = fileURLToPath(new URL('../../../', import.meta.url));
const binary = process.env.OMNIVIEW_THEME_PROOF_SERVER ?? path.join(root, 'bin/Omniview-server');
const channel = 'feature-ui-next';
const plugin = 'github.com/omniviewdev/omniview/backend/pkg/plugin.ServiceWrapper';
const theme = 'github.com/omniviewdev/omniview/backend/pkg/plugin.ThemeService';
const settings = 'github.com/omniviewdev/omniview/backend/pkg/settings.Binding';
const night = 'plugin:signal/signal/night';
const day = 'plugin:signal/signal/day';
const backdrop = {
  night: '#142B46',
  updated: '#0C2C37',
  day: '#F7EDDD',
  light: '#EDEEF0',
  void: '#26282C',
  forged: '#CF1472',
};
const viewport = { width: 1280, height: 800 };
// A withheld module keeps WebKit's document font readiness pending. The
// pre-React screenshot contains only a flat backdrop and needs no fonts.
process.env.PW_TEST_SCREENSHOT_NO_FONTS_READY = '1';
const seedOnly = process.env.OMNIVIEW_THEME_BOOT_SEED_ONLY === '1';
const work = await realpath(await mkdtemp(path.join(tmpdir(), 'ov-theme-boot-')));
const artifacts = path.join(root, '.local', 'theme-boot-proof', path.basename(work));
const home = path.join(work, 'home');
const state = path.join(home, `.omniview-${channel}`);
const cache = path.join(state, 'theme-paint-cache.json');
const receipt = path.join(state, 'theme-paint-cache.admitted');

async function bound(base, service, method, ...args) {
  const response = await fetch(`${base}/wails/runtime`, {
    method: 'POST',
    headers: { 'content-type': 'application/json', 'x-wails-client-id': 'theme-boot-proof' },
    body: JSON.stringify({
      object: 0,
      method: 0,
      args: { 'call-id': randomUUID(), methodName: `${service}.${method}`, args },
    }),
    signal: AbortSignal.timeout(3000),
  });
  const body = await response.text();
  assert.equal(response.status, 200, `${method}: ${body}`);
  return JSON.parse(body);
}

async function until(description, sample, timeout = 5000) {
  const end = performance.now() + timeout;
  while (performance.now() < end) {
    const actual = await sample();
    if (actual) return actual;
    await delay(35);
  }
  throw new Error(`Timed out: ${description}`);
}

async function withHost(run) {
  const listener = createServer().listen(0, '127.0.0.1');
  await once(listener, 'listening');
  const { port } = listener.address();
  await new Promise((resolve, reject) =>
    listener.close((error) => (error ? reject(error) : resolve())),
  );
  const base = `http://127.0.0.1:${port}`;
  const generation = randomUUID();
  const { PATH, TMPDIR, LANG, USER } = process.env;
  const host = spawn(binary, [], {
    env: {
      PATH,
      TMPDIR,
      LANG,
      USER,
      HOME: home,
      SHELL: '/bin/bash',
      OMNIVIEW_CHANNEL: channel,
      OMNIVIEW_GENERATION: generation,
      WAILS_SERVER_HOST: '127.0.0.1',
      WAILS_SERVER_PORT: String(port),
    },
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  let log = '';
  for (const stream of [host.stdout, host.stderr])
    stream.on('data', (chunk) => {
      log = (log + chunk).slice(-4500);
    });
  const exited = new Promise((resolve) => {
    host.once('exit', resolve);
    host.once('error', (error) => {
      log += `\n${error}`;
      resolve();
    });
  });
  try {
    await until('owned host generation', async () => {
      if (host.exitCode !== null || host.signalCode || host.pid === undefined)
        throw new Error('Theme proof server did not start');
      const response = await fetch(base, { signal: AbortSignal.timeout(400) }).catch(
        () => undefined,
      );
      return response?.ok && (await response.text()).includes(generation);
    });
    return await run(base);
  } catch (error) {
    console.error(log);
    throw error;
  } finally {
    if (host.pid !== undefined && host.exitCode === null && host.signalCode === null) {
      host.kill('SIGTERM');
      const timeout = setTimeout(() => host.kill('SIGKILL'), 2500);
      try {
        await exited;
      } finally {
        clearTimeout(timeout);
      }
    }
  }
}

async function archive(version, color) {
  const pack = path.join(work, 'pack');
  const familyPath = 'themes/signal.theme.json';
  const fixture = new URL('../fixture/status-pack/', import.meta.url);
  const manifest = (await readFile(new URL('plugin.yaml', fixture), 'utf8')).replace(
    /version: .*/,
    `version: ${version}`,
  );
  const family = JSON.parse(await readFile(new URL(familyPath, fixture), 'utf8'));
  family.variants[0].colors['bg-window'] = color;
  delete family.variants[0].pluginColors;
  family.variants.push({
    id: 'day',
    name: 'Signal Day',
    scheme: 'light',
    extends: 'builtin:light',
    material: 'opaque-only',
    colors: {
      'bg-window': backdrop.day,
      'border-control': '#707070',
      'fg-secondary': '#606060',
      'error-control': '#8C1625',
    },
  });
  await mkdir(path.join(pack, 'themes'), { recursive: true });
  await writeFile(path.join(pack, 'plugin.yaml'), manifest);
  await writeFile(path.join(pack, familyPath), JSON.stringify(family));
  const output = path.join(work, `signal-${version}.tar.gz`);
  execFileSync('tar', ['-czf', output, '-C', pack, 'plugin.yaml', familyPath], {
    env: { ...process.env, COPYFILE_DISABLE: '1' },
  });
  return output;
}

async function commit(base, values) {
  const result = await bound(base, settings, 'Commit', { kind: 'host' }, values);
  assert.ok(result.applied, result.message);
}

const media = (id, scheme = '', highContrast = false) => ({
  id,
  scheme,
  highContrast,
  epoch: 0,
  generation: 0,
});
const cacheFor = (base, selection) => bound(base, theme, 'GetCompiledCache', selection);
const rgb = (hex) =>
  hex
    .slice(1)
    .match(/../g)
    .map((channel) => Number.parseInt(channel, 16));

async function waitForTheme(page, id, color, phase) {
  await page.waitForFunction(
    ({ id, color, phase }) => {
      const html = document.documentElement;
      const loading = html.hasAttribute('data-ov-boot-pending');
      return (
        loading === (phase === 'head') &&
        html.getAttribute('data-ov-theme') === id &&
        getComputedStyle(html).backgroundColor === `rgb(${color.join(', ')})`
      );
    },
    { id, color: rgb(color), phase },
    { timeout: 5000 },
  );
}

async function warm(browser, base, selection, color) {
  const page = await browser.newPage({
    colorScheme: selection.scheme || 'dark',
    contrast: selection.highContrast ? 'more' : 'no-preference',
  });
  try {
    await page.goto(base);
    await waitForTheme(page, selection.id, color, 'live');
    return await until('committed installed palette persisted', async () => {
      const paint = await cacheFor(base, selection);
      return paint?.colors['bg-window'] === color && paint;
    });
  } finally {
    await page.close();
  }
}

async function pixelSample(page, screenshot) {
  return page.evaluate(async (png) => {
    const image = new Image();
    image.src = `data:image/png;base64,${png}`;
    await image.decode();
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = 8;
    const context = canvas.getContext('2d');
    context.drawImage(image, 16, 16, 8, 8, 0, 0, 8, 8);
    const { data } = context.getImageData(0, 0, 8, 8);
    return [
      ...new Set(
        Array.from({ length: 64 }, (_, i) => Array.from(data.subarray(i * 4, i * 4 + 3)).join(',')),
      ),
    ];
  }, screenshot.toString('base64'));
}

function inspectVideo(video, expected, wrong) {
  const frames = execFileSync('ffmpeg', [
    '-hide_banner',
    '-loglevel',
    'error',
    '-i',
    video,
    '-vf',
    'crop=8:8:16:16,scale=1:1',
    '-pix_fmt',
    'rgb24',
    '-f',
    'rawvideo',
    '-',
  ]);
  const colors = new Array(frames.length / 3);
  for (let i = 0; i < colors.length; i++) colors[i] = [...frames.subarray(i * 3, i * 3 + 3)];
  // WebKit records display-managed YUV. Exact sRGB assertions use the PNG;
  // the movie verifies ordering and rules out an earlier Void frame.
  const matches = (hex) => {
    const requested = rgb(hex);
    return (pixel) => Math.hypot(...pixel.map((value, i) => value - requested[i])) <= 14;
  };
  const first = colors.findIndex(matches(expected));
  assert.ok(first >= 0, `recording lacks visible ${expected} paint`);
  assert.ok(
    colors.slice(0, first).every(([r, g, b]) => Math.max(r, g, b) - Math.min(r, g, b) <= 2),
    'only the blank browser canvas can precede themed paint',
  );
  const incorrect = wrong ? colors.filter(matches(wrong)).length : undefined;
  if (wrong) assert.equal(incorrect, 0, `recording includes wrong ${wrong} paint`);
  return {
    frames: colors.length,
    leadingBlank: first,
    firstThemed: colors[first],
    matching: colors.filter(matches(expected)).length,
    wrong: incorrect,
  };
}

async function cold(name, browser, base, scenario) {
  const response = await fetch(base);
  assert.equal(response.headers.get('cache-control'), 'no-store');
  const html = await response.text();
  const script = /<script\b[^>]*type="module"[^>]*src="([^"]+)"/.exec(html);
  const data = /<script type="application\/json" id="ov-theme-boot">([^<]+)<\/script>/.exec(html);
  assert.ok(script && data, 'host must serve separate React entry and inert boot data');
  const served = JSON.parse(data[1]);
  assert.equal(served.paints?.[scenario.mode ?? 'fixed']?.colors['bg-window'], scenario.cached);
  const directory = path.join(artifacts, `${scenario.label}-${name}`);
  await mkdir(directory, { recursive: true });
  const context = await browser.newContext({
    viewport,
    colorScheme: scenario.scheme ?? 'dark',
    contrast: scenario.contrast ?? 'no-preference',
    ...(scenario.record && { recordVideo: { dir: directory, size: viewport } }),
  });
  const page = await context.newPage();
  const video = page.video();
  let resume;
  const held = new Promise((resolve) => {
    resume = resolve;
  });
  await page.route(new URL(script[1], base).href, async (route) => {
    await held;
    await route.continue();
  });
  try {
    await page.goto(base, { waitUntil: 'commit' });
    await waitForTheme(page, scenario.id, scenario.color, 'head');
    assert.equal(await page.locator('#root').evaluate((element) => element.hidden || false), true);
    const still = path.join(directory, 'before-react.png');
    const image = await page.screenshot({ path: still, timeout: 3500 });
    assert.deepEqual(await pixelSample(page, image), [rgb(scenario.color).join(',')]);
    if (scenario.record) await delay(180);
    await scenario.change?.();
    resume();
    await waitForTheme(page, scenario.id, scenario.after ?? scenario.color, 'live');
    const handoff = await page.evaluate(() => ({
      inline: document.documentElement.getAttribute('style'),
      bootSheet: document.adoptedStyleSheets.some((sheet) =>
        [...sheet.cssRules].some((rule) => rule.cssText.includes('data-ov-boot-pending')),
      ),
    }));
    assert.deepEqual(handoff, { inline: null, bootSheet: false });
    await page.screenshot({ path: path.join(directory, 'after-react.png'), timeout: 3500 });
    await context.close();
    const recording = video && (await video.path());
    const frames = recording && inspectVideo(recording, scenario.color, scenario.wrong);
    console.log(
      JSON.stringify({
        browser: name,
        scenario: scenario.label,
        color: scenario.color,
        cached: scenario.cached ?? null,
        still,
        recording,
        frames,
      }),
    );
  } finally {
    resume();
    await context.close();
  }
}

await mkdir(artifacts, { recursive: true });
await mkdir(state, { recursive: true });
const browsers = {};
try {
  browsers.chromium = await chromium.launch();
  const original = await archive('1.2.0', backdrop.night);
  await withHost(async (base) => {
    await bound(base, plugin, 'InstallPluginFromPath', original);
    await commit(base, { 'appearance.themeMode': 'fixed', 'appearance.theme': night });
    await warm(browsers.chromium, base, media(night), backdrop.night);
  });
  if (seedOnly) {
    console.log(
      JSON.stringify({
        home,
        state,
        channel,
        theme: night,
        backdrop: backdrop.night,
        material: 'opaque-only',
      }),
    );
  } else {
    browsers.webkit = await webkit.launch();
    const both = (base, scenario) =>
      Promise.all(
        Object.entries(browsers).map(([name, browser]) => cold(name, browser, base, scenario)),
      );
    await withHost((base) =>
      both(base, {
        label: 'valid',
        id: night,
        color: backdrop.night,
        cached: backdrop.night,
        record: true,
        wrong: backdrop.void,
      }),
    );

    const forged = JSON.parse(await readFile(cache, 'utf8'));
    forged.paint.colors['bg-window'] = backdrop.forged;
    const forgedBytes = JSON.stringify(forged);
    const admission = JSON.parse(await readFile(receipt, 'utf8'));
    admission.digest = [...createHash('sha256').update(forgedBytes).digest()];
    await writeFile(cache, forgedBytes);
    await writeFile(receipt, JSON.stringify(admission));
    await withHost((base) => both(base, { label: 'tampered', id: night, color: backdrop.night }));
    await rm(cache, { force: true });
    await withHost((base) => both(base, { label: 'cache-miss', id: night, color: backdrop.night }));

    const updated = await archive('1.2.1', backdrop.updated);
    await withHost(async (base) => {
      // Chromium holds React after old paint. An actual archive replacement
      // must reconcile the same ID to the new authoritative stylesheet.
      await warm(browsers.chromium, base, media(night), backdrop.night);
      await cold('chromium', browsers.chromium, base, {
        label: 'same-id-rehydration',
        id: night,
        color: backdrop.night,
        cached: backdrop.night,
        after: backdrop.updated,
        change: () => bound(base, plugin, 'InstallPluginFromPath', updated),
      });
      await commit(base, { 'appearance.theme': 'light' });
    });
    await withHost((base) =>
      both(base, { label: 'fixed-light', id: 'light', color: backdrop.light }),
    );

    await withHost(async (base) => {
      await commit(base, {
        'appearance.themeMode': 'system',
        'appearance.themeDark': night,
        'appearance.themeLight': day,
      });
      await warm(browsers.chromium, base, media(night, 'dark'), backdrop.updated);
    });
    await withHost(async (base) => {
      await both(base, {
        label: 'system-light-with-dark-cache',
        scheme: 'light',
        mode: 'light',
        id: day,
        color: backdrop.day,
        record: true,
        wrong: backdrop.updated,
      });
      await warm(browsers.chromium, base, media(day, 'light'), backdrop.day);
    });
    await withHost((base) =>
      both(base, {
        label: 'system-dark-with-light-cache',
        scheme: 'dark',
        mode: 'dark',
        id: night,
        color: backdrop.updated,
        cached: backdrop.updated,
      }),
    );
    await withHost(async (base) => {
      await both(base, {
        label: 'system-contrast',
        scheme: 'dark',
        mode: 'dark-high',
        contrast: 'more',
        id: night,
        color: backdrop.updated,
      });
      await commit(base, { 'appearance.themeMode': 'fixed', 'appearance.theme': day });
      await warm(browsers.chromium, base, media(day), backdrop.day);
      await bound(base, plugin, 'UninstallPlugin', 'signal');
    });
    await withHost((base) =>
      both(base, { label: 'uninstalled-light-owner', id: 'light', color: backdrop.light }),
    );
  }
} finally {
  await Promise.all(Object.values(browsers).map((browser) => browser.close()));
  if (!seedOnly) await rm(work, { recursive: true, force: true });
}
