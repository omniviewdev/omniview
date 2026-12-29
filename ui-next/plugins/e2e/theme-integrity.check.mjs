// Run against the built ui-next Wails server. Only the loopback registry is a fixture.
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createHash, generateKeyPairSync, sign } from 'node:crypto';
import { once } from 'node:events';
import { mkdir, mkdtemp, readFile, realpath, rm, writeFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { chromium, webkit } from 'playwright';
import { bound, channel, root, startThemeHost } from './theme-host.mjs';

const plugins = 'github.com/omniviewdev/omniview/backend/pkg/plugin.ServiceWrapper';
const settings = 'github.com/omniviewdev/omniview/backend/pkg/settings.Binding';
const fixture = fileURLToPath(new URL('../fixture/fjord-theme/', import.meta.url));
const family = 'themes/fjord.theme.json';
const active = 'plugin:fjord/fjord/dusk';
const from = '1.2.0';
const to = '2.0.0';
const platform = `${process.platform === 'win32' ? 'windows' : process.platform}_${process.arch === 'x64' ? 'amd64' : process.arch}`;
const work = await realpath(await mkdtemp(path.join(tmpdir(), 'ov-theme-integrity-')));
const artifacts = path.join(root, '.local', 't7-proof', 'integrity', path.basename(work));
const sha256 = (bytes) => createHash('sha256').update(bytes).digest('hex');

async function serveReleases() {
  const { publicKey, privateKey } = generateKeyPairSync('ed25519');
  const { x } = publicKey.export({ format: 'jwk' });
  const releases = new Map();
  const downloads = [];
  let serveTampered = true;
  const manifest = await readFile(path.join(fixture, 'plugin.yaml'), 'utf8');
  const source = path.join(work, 'package');
  const localArchive = path.join(work, 'fjord-local.tar.gz');
  await mkdir(path.join(source, 'themes'), { recursive: true });
  await writeFile(path.join(source, family), await readFile(path.join(fixture, family)));
  for (const version of [from, to]) {
    const members = ['plugin.yaml', family];
    let releaseManifest = manifest.replace(/^version: .*$/m, `version: ${version}`);
    if (version === to) {
      // Even authentic bytes must not turn a reviewed data-only theme into an executable plugin.
      releaseManifest = releaseManifest.replace(
        'capabilities: [themes]',
        'capabilities: [themes, ui]',
      );
      await mkdir(path.join(source, 'assets'));
      await writeFile(path.join(source, 'assets/entry.js'), 'export default {};\n');
      members.push('assets/entry.js');
    }
    await writeFile(path.join(source, 'plugin.yaml'), releaseManifest);
    const bytes = execFileSync('tar', ['-czf', '-', '-C', source, '--', ...members], {
      env: { ...process.env, COPYFILE_DISABLE: '1' },
    });
    if (version === from) await writeFile(localArchive, bytes);
    const checksum = sha256(bytes);
    const signature = sign(null, Buffer.from(checksum), privateKey).toString('base64');
    const artifact = { checksum, signature, size: bytes.length };
    const metadata = {
      version,
      channel: 'stable',
      capabilities: ['themes'],
      artifacts: { [platform]: artifact },
    };
    // Change one gzip header byte after signing. Same size and still a valid theme archive.
    const altered = version === to ? Buffer.from(bytes) : bytes;
    if (version === to) altered[9] ^= 1;
    releases.set(version, { bytes, altered, metadata });
  }
  const listing = {
    id: 'fjord',
    name: 'Fjord',
    category: 'themes',
    publisher_name: 'Fixture publisher',
    license: 'Apache-2.0',
    latest_version: to,
    version: releases.get(to).metadata,
  };
  const server = createServer((req, res) => {
    const { pathname } = new URL(req.url, 'http://localhost');
    const json = (data) => {
      res
        .writeHead(200, { 'Content-Type': 'application/json' })
        .end(JSON.stringify({ success: true, data }));
    };
    if (pathname === '/v1/plugins') return json([listing]);
    if (pathname === '/v1/plugins/fjord') return json(listing);
    if (pathname === '/v1/plugins/fjord/versions')
      return json([releases.get(to).metadata, releases.get(from).metadata]);
    if (pathname === '/v1/plugins/fjord/channels' || pathname === '/v1/plugins/fjord/reviews')
      return json([]);
    for (const [version, release] of releases) {
      if (pathname === `/v1/plugins/fjord/versions/${version}`) return json(release.metadata);
      if (pathname === `/v1/plugins/fjord/download/${version}/${platform}`) {
        return res
          .writeHead(302, {
            Location: `http://127.0.0.1:${server.address().port}/artifact/${version}`,
          })
          .end();
      }
      if (pathname === `/artifact/${version}`) {
        const range = /^bytes=(\d+)-(\d+)$/.exec(req.headers.range ?? '');
        assert.ok(range, 'the registry SDK requests an exact range');
        const start = Number(range[1]);
        const bytes = serveTampered ? release.altered : release.bytes;
        const end = Math.min(Number(range[2]), bytes.length - 1);
        downloads.push(version);
        return res
          .writeHead(206, {
            'Content-Range': `bytes ${start}-${end}/${bytes.length}`,
            'Content-Length': end - start + 1,
          })
          .end(bytes.subarray(start, end + 1));
      }
    }
    res.writeHead(404).end();
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  return {
    server,
    downloads,
    localArchive,
    setTampered: (enabled) => {
      serveTampered = enabled;
    },
    endpoint: `http://127.0.0.1:${server.address().port}`,
    key: Buffer.from(x, 'base64url').toString('hex'),
    originalDigest: releases.get(from).metadata.artifacts[platform].checksum,
  };
}

async function checkEngine(name, engine, registry) {
  const home = path.join(work, `${name}-home`);
  const state = path.join(home, `.omniview-${channel}`);
  await mkdir(state, { recursive: true });
  const host = await startThemeHost(home);
  let browser;
  let page;
  try {
    const configured = await bound(
      host.base,
      settings,
      'Commit',
      { kind: 'host' },
      {
        'developer.registry_url': registry.endpoint,
        'developer.registry_public_key': registry.key,
      },
    );
    assert.ok(configured.applied, configured.message);
    await bound(host.base, plugins, 'InstallPluginVersion', 'fjord', from);
    const original = await bound(host.base, plugins, 'GetPlugin', 'fjord');
    assert.equal(original.archiveProvenance.kind, 'registry');
    assert.equal(original.archiveProvenance.verifiedSHA256, registry.originalDigest);
    const installed = path.join(state, 'plugins', 'fjord');
    const files = async () =>
      Promise.all(
        ['plugin.yaml', family].map(async (member) =>
          sha256(await readFile(path.join(installed, member))),
        ),
      );
    const before = await files();
    browser = await engine.launch();
    page = await browser.newPage({
      viewport: name === 'webkit' ? { width: 1280, height: 800 } : { width: 1440, height: 900 },
    });
    page.setDefaultTimeout(7000);
    await page.goto(host.base);
    assert.equal(
      await page.evaluate(() => window.__OMNIVIEW_INSTANCE__.generation),
      host.generation,
    );
    await page.getByRole('button', { name: 'Settings', exact: true }).click();
    const sheet = page.getByRole('dialog', { name: 'Settings', exact: true });
    await sheet.getByRole('treeitem', { name: 'Appearance', exact: true }).click();
    await sheet.getByRole('radio', { name: 'Fjord Dusk', exact: true }).check();
    await page.keyboard.press('Escape');
    await page.waitForFunction((id) => document.documentElement.dataset.ovTheme === id, active);
    const paint = () =>
      page
        .locator('html')
        .evaluate((element) =>
          getComputedStyle(element).getPropertyValue('--ov-ansi-red').trim().toUpperCase(),
        );
    assert.equal(await paint(), '#B48EAD');
    await page.keyboard.press(
      `${(await page.evaluate(() => navigator.platform.includes('Mac'))) ? 'Meta' : 'Control'}+KeyK`,
    );
    const palette = page.getByRole('dialog', { name: 'Search' });
    await palette.waitFor();
    await page.keyboard.type('Plugins');
    await palette.getByRole('option', { name: 'Command: Plugins, Window' }).click();
    await page.locator('[data-pl-part="row"][data-pl-id="fjord"]').click();
    const detail = page.getByRole('region', { name: 'Fjord', exact: true });
    await detail.getByText('Verified registry signature', { exact: true }).waitFor();
    assert.deepEqual(registry.downloads.splice(0), [from]);
    for (const [tampered, heading] of [
      [true, 'Package verification failed'],
      [false, 'Package is not a data-only theme'],
    ]) {
      registry.setTampered(tampered);
      await detail
        .getByRole('button', { name: `Update to ${to} from Registry`, exact: true })
        .click();
      const dialog = page.getByRole('dialog', { name: `Update Fjord ${to}?` });
      await dialog
        .getByText(
          'Data-only theme. Omniview will not install this release if it contains plugin code.',
          { exact: true },
        )
        .waitFor();
      await dialog.getByRole('button', { name: 'Update', exact: true }).click();
      await detail.getByText(heading, { exact: true }).waitFor();
      await detail
        .getByText(/Nothing was installed\..*contact the registry administrator\./i)
        .waitFor();
      assert.equal(await detail.getByRole('button', { name: 'Retry', exact: true }).count(), 0);
      const shown = await detail.locator('[data-pl-part="head-version"]').textContent();
      assert.equal(shown, from);
      const after = await bound(host.base, plugins, 'GetPlugin', 'fjord');
      assert.equal(after.metadata.version, from);
      assert.equal(after.phase, 'Running');
      assert.equal(after.revision, original.revision);
      assert.deepEqual(after.archiveProvenance, original.archiveProvenance);
      assert.deepEqual(await files(), before);
      assert.equal(await page.locator('html').getAttribute('data-ov-theme'), active);
      assert.equal(await paint(), '#B48EAD');
      assert.deepEqual(registry.downloads.splice(0), [to]);
      const prefix = tampered ? name : `${name}-consent`;
      const screenshot = path.join(artifacts, `${prefix}.png`);
      await page.screenshot({ path: screenshot });
      const result = {
        engine: name,
        installed: shown,
        rejected: to,
        receipt: after.archiveProvenance.verifiedSHA256,
        installedFileSHA256: before,
        active,
        ansiRed: await paint(),
        message: heading,
        screenshot,
      };
      await writeFile(
        path.join(artifacts, `${prefix}.json`),
        `${JSON.stringify(result, null, 2)}\n`,
      );
      console.log(JSON.stringify(result));
    }

    // The exact original bytes arrive through the local file route, without any registry authority.
    assert.equal(sha256(await readFile(registry.localArchive)), registry.originalDigest);
    await bound(host.base, plugins, 'InstallPluginFromPath', registry.localArchive);
    await detail.getByText('Unsigned (local)', { exact: true }).waitFor();
    assert.equal(await detail.getByText('Verified registry signature', { exact: true }).count(), 0);
    const local = await bound(host.base, plugins, 'GetPlugin', 'fjord');
    assert.deepEqual(local.archiveProvenance, { kind: 'local' });
    assert.equal(local.metadata.version, from);
    assert.equal(await paint(), '#B48EAD');
    const screenshot = path.join(artifacts, `${name}-local.png`);
    await page.screenshot({ path: screenshot });
    const result = {
      engine: name,
      installed: from,
      localSHA256: registry.originalDigest,
      message: 'Unsigned (local)',
      screenshot,
    };
    await writeFile(
      path.join(artifacts, `${name}-local.json`),
      `${JSON.stringify(result, null, 2)}\n`,
    );
    console.log(JSON.stringify(result));
  } catch (error) {
    if (page) {
      await page
        .screenshot({ path: path.join(artifacts, `${name}-failure.png`), timeout: 2000 })
        .catch(() => {});
      console.error(
        (
          await page
            .locator('body')
            .innerText({ timeout: 1000 })
            .catch(() => '')
        ).slice(-4000),
      );
    }
    throw error;
  } finally {
    try {
      await browser?.close();
    } finally {
      await host.stop();
    }
  }
}

let registry;
try {
  await mkdir(artifacts, { recursive: true });
  registry = await serveReleases();
  for (const [name, engine] of Object.entries({ chromium, webkit }))
    await checkEngine(name, engine, registry);
} finally {
  if (registry) await new Promise((resolve) => registry.server.close(resolve));
  await rm(work, { recursive: true, force: true });
}
