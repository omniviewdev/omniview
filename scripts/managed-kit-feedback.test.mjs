import assert from 'node:assert/strict';
import { mkdtemp, mkdir, open, realpath, rename, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { createServer } from 'vite';
import { managedKitFeedback } from './managedKitFeedback.ts';

test(
  'held atomic publication hot-updates only CSS and reloads changed JS from the same URL',
  {
    skip: process.platform === 'win32' && 'Windows requires the supervisor file identity reader',
    timeout: 20000,
  },
  async (t) => {
    const root = await realpath(await mkdtemp(path.join(tmpdir(), 'managed-kit-')));
    t.after(() => rm(root, { recursive: true, force: true }));
    const dist = path.join(root, 'kit', 'dist');
    const context = {
      workspaceID: '29e183ad-de9b-42bd-8f61-3cfa5e3ea933',
      generation: 'kit-test',
      schemaVersion: 1,
      workspaceRoot: root,
    };
    const file = path.join(root, 'feedback');
    const authority = await open(file, 'wx+', 0o600);
    const setHeld = async (held) => {
      const bytes = Buffer.from(JSON.stringify({ ...context, held }).padEnd(512));
      await authority.write(bytes, 0, bytes.length, 0);
      await authority.sync();
    };
    const original = process.env.OMNIVIEW_VITE_FEEDBACK;
    process.env.OMNIVIEW_VITE_FEEDBACK = JSON.stringify({ ...context, file });
    t.after(async () => {
      if (original === undefined) delete process.env.OMNIVIEW_VITE_FEEDBACK;
      else process.env.OMNIVIEW_VITE_FEEDBACK = original;
      await authority.close();
    });
    async function publish(version, color, index) {
      const stage = path.join(root, `stage-${index}`);
      await mkdir(stage);
      await writeFile(path.join(stage, 'index.js'), `export const version = '${version}'`);
      await writeFile(path.join(stage, 'styles.css'), `body { color: ${color}; }`);
      if (index) await rename(dist, path.join(root, `previous-${index}`));
      await rename(stage, dist);
    }
    await mkdir(path.dirname(dist));
    await setHeld(false);
    await publish('initial', 'red', 0);
    const server = await createServer({
      configFile: false,
      root,
      plugins: [managedKitFeedback(dist)],
      optimizeDeps: { noDiscovery: true, include: [] },
      server: { host: '127.0.0.1', port: 0 },
    });
    t.after(() => server.close());
    await server.listen();
    const url = server.resolvedUrls.local[0];
    const get = (route) => fetch(new URL(route, url));
    const prepare = () => get('/__omniview_kit_prepare');
    assert.equal((await prepare()).status, 409);
    const socket = new WebSocket(
      `${url.replace('http:', 'ws:')}?token=${server.config.webSocketToken}`,
      'vite-hmr',
    );
    t.after(() => socket.close());
    const events = [];
    socket.addEventListener('message', (event) => events.push(JSON.parse(event.data)));
    const next = () =>
      new Promise((resolve, reject) => {
        socket.addEventListener('message', (event) => resolve(JSON.parse(event.data)), {
          once: true,
        });
        socket.addEventListener('error', reject, { once: true });
      });
    assert.equal((await next()).type, 'connected');
    const module = '/kit/dist/index.js';
    const style = '/kit/dist/styles.css';
    assert.match(await (await get(module)).text(), /initial/);
    assert.match(await (await get(style)).text(), /red/);
    for (const [index, version, color] of [
      [1, 'initial', 'blue'],
      [2, 'changed', 'green'],
      [3, 'initial', 'red'],
    ]) {
      events.length = 0;
      await setHeld(true);
      await publish(version, color, index);
      const prepared = await prepare();
      assert.equal(prepared.status, 204);
      assert.equal(prepared.headers.get('X-Omniview-Kit-Prepared'), '1');
      assert.deepEqual(events, []);
      const release = next();
      await setHeld(false);
      const message = await release;
      if (index === 1) {
        assert.equal(message.type, 'update');
        assert.deepEqual(
          message.updates.map((update) => update.acceptedPath),
          [style],
        );
      } else {
        assert.equal(message.type, 'full-reload');
      }
      assert.match(await (await get(module)).text(), new RegExp(version));
      assert.match(await (await get(style)).text(), new RegExp(color));
    }
  },
);
