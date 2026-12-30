import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';

import {
  pluginAssetDirectory,
  pluginMetadataFile,
  pluginMetadataModule,
  requirePluginBundle,
} from './plugin-bundle.mjs';

function fixture(t) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'ov-bench-plugin-'));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  return root;
}

test('an explicit empty plugin directory does not bypass bundle preparation', () => {
  assert.throws(() => pluginAssetDirectory('/host', ''), /OV_K8S_PLUGIN_DIST/);
  assert.throws(() => pluginAssetDirectory('/host', '   '), /OV_K8S_PLUGIN_DIST/);
});

test('relative external assets resolve from the host root', () => {
  assert.equal(
    pluginAssetDirectory('/host', '../kubernetes/ui/dist/assets'),
    '/kubernetes/ui/dist/assets',
  );
});

test('default bundle follows the external Kubernetes checkout', (t) => {
  const previous = process.env.KUBERNETES_SOURCE;
  t.after(() => {
    if (previous === undefined) delete process.env.KUBERNETES_SOURCE;
    else process.env.KUBERNETES_SOURCE = previous;
  });
  process.env.KUBERNETES_SOURCE = '../selected-kubernetes';
  assert.equal(pluginAssetDirectory('/host'), '/selected-kubernetes/ui/dist/assets');
  process.env.KUBERNETES_SOURCE = ' ';
  assert.throws(() => pluginAssetDirectory('/host'), /KUBERNETES_SOURCE/);
});

test('missing, empty, and directory entries are not usable plugin bundles', (t) => {
  const assets = fixture(t);
  assert.throws(() => requirePluginBundle(assets), /entry\.js/);
  fs.writeFileSync(path.join(assets, 'entry.js'), '');
  assert.throws(() => requirePluginBundle(assets), /entry\.js/);
  fs.rmSync(path.join(assets, 'entry.js'));
  fs.mkdirSync(path.join(assets, 'entry.js'));
  assert.throws(() => requirePluginBundle(assets), /entry\.js/);
});

test('a nonempty regular entry is accepted without changing it', (t) => {
  const assets = fixture(t);
  const entry = path.join(assets, 'entry.js');
  fs.writeFileSync(entry, 'System.register([], function () {});');
  requirePluginBundle(assets);
  assert.equal(fs.readFileSync(entry, 'utf8'), 'System.register([], function () {});');
});

test('the default plugin metadata is the plugin.yaml of the external Kubernetes checkout', (t) => {
  const previous = process.env.KUBERNETES_SOURCE;
  t.after(() => {
    if (previous === undefined) delete process.env.KUBERNETES_SOURCE;
    else process.env.KUBERNETES_SOURCE = previous;
  });
  process.env.KUBERNETES_SOURCE = '../selected-kubernetes';
  assert.equal(
    pluginMetadataFile('/host', undefined),
    path.resolve('/selected-kubernetes/plugin.yaml'),
  );
});

test('the metadata module the page imports is what plugin.yaml says', async (t) => {
  const directory = fixture(t);
  const file = path.join(directory, 'plugin.yaml');
  fs.writeFileSync(file, 'id: kubernetes\nversion: 0.21.2\ncapabilities:\n  - ui\n');
  const module = await import(
    `data:text/javascript,${encodeURIComponent(pluginMetadataModule(file))}`
  );
  assert.deepEqual(module.default, { id: 'kubernetes', version: '0.21.2', capabilities: ['ui'] });
});

test('relative plugin metadata resolves from the host root, as the Vite config does', () => {
  // Relative traversal stays rooted at the selected host on every platform.
  assert.equal(
    pluginMetadataFile('/host', '../kubernetes/plugin.yaml'),
    path.resolve('/host', '../kubernetes/plugin.yaml'),
  );
  assert.equal(
    pluginMetadataFile('/host', '/elsewhere/plugin.yaml'),
    path.resolve('/elsewhere/plugin.yaml'),
  );
  assert.throws(() => pluginMetadataFile('/host', ''), /OV_K8S_PLUGIN_METADATA/);
  assert.throws(() => pluginMetadataFile('/host', '  '), /OV_K8S_PLUGIN_METADATA/);
});
