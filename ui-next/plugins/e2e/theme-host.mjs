import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { once } from 'node:events';
import { createServer } from 'node:net';
import path from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';

export const root = fileURLToPath(new URL('../../../', import.meta.url));
export const channel = 'feature-ui-next';

export async function until(description, check, ms = 10_000) {
  const deadline = performance.now() + ms;
  while (performance.now() < deadline) {
    const result = await check();
    if (result) return result;
    await delay(40);
  }
  throw new Error(`Timed out: ${description}`);
}

/** Count actual screenshot pixels. Works for HTML, SVG and renderers with unreadable framebuffers. */
export async function paintedPixels(locator, hex) {
  const screenshot = await locator.screenshot({ scale: 'css', timeout: 5000 });
  return locator.page().evaluate(
    async ({ png, color: [r, g, b] }) => {
      const image = new Image();
      image.src = `data:image/png;base64,${png}`;
      await image.decode();
      const canvas = document.createElement('canvas');
      canvas.width = image.width;
      canvas.height = image.height;
      const context = canvas.getContext('2d');
      context.drawImage(image, 0, 0);
      const { data } = context.getImageData(0, 0, image.width, image.height);
      let count = 0;
      for (let i = 0; i < data.length; i += 4)
        if (data[i] === r && data[i + 1] === g && data[i + 2] === b) count++;
      return count;
    },
    { png: screenshot.toString('base64'), color: [...Buffer.from(hex.slice(1), 'hex')] },
  );
}

/** For installing local proof packs and reading committed settings, not for editing author files. */
export async function bound(base, service, method, ...args) {
  const response = await fetch(`${base}/wails/runtime`, {
    method: 'POST',
    headers: { 'content-type': 'application/json', 'x-wails-client-id': 'theme-live-check' },
    body: JSON.stringify({
      object: 0,
      method: 0,
      args: { 'call-id': randomUUID(), methodName: `${service}.${method}`, args },
    }),
    signal: AbortSignal.timeout(5000),
  });
  const text = await response.text();
  assert.equal(response.status, 200, `${method}: ${text}`);
  return JSON.parse(text);
}

/** Start only our binary, with our HOME, on loopback. Reject any other process that won the port race. */
export async function startThemeHost(home) {
  const listener = createServer().listen(0, '127.0.0.1');
  await once(listener, 'listening');
  const { port } = listener.address();
  await new Promise((resolve, reject) =>
    listener.close((error) => (error ? reject(error) : resolve())),
  );
  const base = `http://127.0.0.1:${port}`;
  const generation = randomUUID();
  const { PATH, TMPDIR, LANG, USER } = process.env;
  const child = spawn(
    process.env.OMNIVIEW_THEME_PROOF_SERVER ?? path.join(root, 'bin/Omniview-server'),
    [],
    {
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
    },
  );
  let log = '';
  for (const stream of [child.stdout, child.stderr])
    stream.on('data', (chunk) => {
      log = (log + chunk).slice(-4000);
    });
  const exited = new Promise((resolve) => {
    child.once('exit', resolve);
    child.once('error', (error) => {
      log += `\n${error}`;
      resolve();
    });
  });
  const stop = async () => {
    if (child.pid === undefined || child.exitCode !== null || child.signalCode !== null) return;
    child.kill('SIGTERM');
    const force = setTimeout(() => child.kill('SIGKILL'), 4000);
    try {
      await exited;
    } finally {
      clearTimeout(force);
    }
  };
  try {
    await until('owned server boot identity', async () => {
      if (child.exitCode !== null || child.signalCode !== null || child.pid === undefined)
        throw new Error('Theme proof server did not start');
      const response = await fetch(base, { signal: AbortSignal.timeout(500) }).catch(
        () => undefined,
      );
      if (!response?.ok) return false;
      const boot = /window\.__OMNIVIEW_INSTANCE__=(\{[^\n]+?\});/.exec(await response.text());
      if (!boot) return false;
      const identity = JSON.parse(boot[1]);
      assert.equal(identity.instanceID, channel);
      assert.equal(identity.generation, generation);
      return true;
    });
    return { base, generation, stop, log: () => log };
  } catch (error) {
    await stop();
    throw new Error(`${error.message}\n${log}`, { cause: error });
  }
}
