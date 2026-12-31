import test from 'node:test';
import assert from 'node:assert/strict';
import { createPrivateKey, createPublicKey, verify } from 'node:crypto';
import { copyFile, mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { delimiter, dirname, join } from 'node:path';
import { promisify } from 'node:util';
import { execFile } from 'node:child_process';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { buildManifest, keyIdForPublicKey, signEnvelope } from './envelope.mjs';
import { publicKeysCSV } from './public-keys.mjs';
import { api, releaseComposition, upload } from './publish-to-update-service.mjs';

const seed = '000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f';
const publicKey = createPublicKey(
  createPrivateKey({
    key: Buffer.from(`302e020100300506032b657004220420${seed}`, 'hex'),
    format: 'der',
    type: 'pkcs8',
  }),
);
const run = promisify(execFile);
const cli = fileURLToPath(new URL('./publish-to-update-service.mjs', import.meta.url));

const installer = fileURLToPath(new URL('../windows/installer/', import.meta.url));

// Runs build-installer.sh for a channel without NSIS: stand-ins for go and makensis, and the latter records what it was
// given. Returns the setup script with those defines filled in.
async function windowsSetup(t, channel) {
  const dir = await mkdtemp(join(tmpdir(), 'omniview-setup-'));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const recorded = join(dir, 'args');
  await writeFile(join(dir, 'go'), '#!/bin/sh\n', { mode: 0o755 });
  await writeFile(join(dir, 'makensis'), `#!/bin/sh\nprintf '%s\\n' "$@" > '${recorded}'\n`, {
    mode: 0o755,
  });
  await writeFile(join(dir, 'Omniview.exe'), 'exe');
  await run(
    'bash',
    [join(installer, 'build-installer.sh'), join(dir, 'Omniview.exe'), '1.2.3', dir, channel],
    {
      env: {
        ...process.env,
        PATH: `${dir}${delimiter}${process.env.PATH}`,
        MAKENSIS: join(dir, 'makensis'),
      },
    },
  );
  const values = {};
  for (const [, name, value] of (await readFile(recorded, 'utf8')).matchAll(/^-D(\w+)=(.*)$/gm))
    values[name] = value;
  const fill = (text) => text.replace(/\$\{(\w+)\}/g, (all, name) => values[name] ?? all);
  const script = await readFile(join(installer, 'project.nsi'), 'utf8');
  for (const [, name, value] of script.matchAll(/^!define (\w+) "(.*)"$/gm))
    values[name] = fill(value);
  // What names the install to a person or to Windows, and every line that puts something on the computer or takes it away.
  return fill(script)
    .split('\n')
    .map((line) => line.trim())
    .filter((line) =>
      /^(Name |StrCpy \$INSTDIR|CreateShortcut |Delete |RMDir |WriteReg|DeleteRegKey |MessageBox .*uninstall|VIAddVersionKey "(ProductName|FileDescription)"|!define MUI_FINISHPAGE_RUN_TEXT)/.test(
        line,
      ),
    );
}

// For the name "Omniview" these are the lines that stable's setup has always had: an install of stable must not move.
function setupLines(name) {
  const key = `HKCU "Software\\Microsoft\\Windows\\CurrentVersion\\Uninstall\\${name}"`;
  const dir = `"$LOCALAPPDATA\\Programs\\${name}"`;
  return [
    `Name "${name}"`,
    'VIAddVersionKey "ProductName" "' + name + '"',
    `VIAddVersionKey "FileDescription" "${name} Setup"`,
    `!define MUI_FINISHPAGE_RUN_TEXT "Run ${name}"`,
    `StrCpy $INSTDIR ${dir}`,
    `CreateShortcut "$SMPROGRAMS\\${name}.lnk" "$INSTDIR\\Omniview.exe" "" "$INSTDIR\\uninstall.exe" 0`,
    `WriteRegStr ${key} "DisplayName" "${name}"`,
    `WriteRegStr ${key} "Publisher" "Omniview"`,
    `WriteRegStr ${key} "DisplayIcon" "$INSTDIR\\uninstall.exe,0"`,
    `WriteRegStr ${key} "InstallLocation" "$INSTDIR"`,
    `WriteRegStr ${key} "UninstallString" '"$INSTDIR\\uninstall.exe"'`,
    `WriteRegStr ${key} "QuietUninstallString" '"$INSTDIR\\uninstall.exe" /S'`,
    `WriteRegDWORD ${key} "NoModify" 1`,
    `WriteRegDWORD ${key} "NoRepair" 1`,
    `WriteRegDWORD ${key} "EstimatedSize" $0`,
    `StrCpy $INSTDIR ${dir}`,
    'Delete "$INSTDIR\\Omniview.exe"',
    `MessageBox MB_OK|MB_ICONSTOP "Close ${name}, then uninstall again." /SD IDOK`,
    'RMDir /r "$INSTDIR"',
    `Delete "$SMPROGRAMS\\${name}.lnk"`,
    `DeleteRegKey ${key}`,
  ];
}

test('the Windows setup of a feature channel installs beside the app, under the name of the channel', async (t) => {
  assert.deepEqual(
    await windowsSetup(t, 'feature-ui-next'),
    setupLines('Omniview (feature-ui-next)'),
  );
});

test('the Windows setups of stable and nightly install where they always did', async (t) => {
  assert.deepEqual(await windowsSetup(t, 'stable'), setupLines('Omniview'));
  assert.deepEqual(await windowsSetup(t, 'nightly'), setupLines('Omniview'));
});

test('no Windows setup is built for what is not a channel', async (t) => {
  for (const channel of ['', 'local', 'feature', 'feature-', 'Feature-ui-next', 'feature-a\\b'])
    await assert.rejects(windowsSetup(t, channel), /not a release channel/, channel);
});

test('cross-language signing vector', () => {
  const payload = Buffer.from(
    '{"schema":"omniview-update-manifest/v1","product":"omniview","channel":"nightly","version":"0.0.0-nightly.20261112.1.1","artifacts":[]}',
  );
  const envelope = JSON.parse(signEnvelope(payload, [seed]));
  assert.equal(
    keyIdForPublicKey(publicKey.export({ format: 'der', type: 'spki' }).subarray(-32)),
    '56475aa75463474c',
  );
  assert.deepEqual(envelope.signatures, [
    {
      keyId: '56475aa75463474c',
      algorithm: 'ed25519',
      signature:
        'tbxUPKBag/bumf/HzNRVzUgoOgUTL2AtTfylGBAV8vowq+qWFgHYC5vwH2iLTRQejzliGakO4yk7HwM2OOnsCg==',
    },
  ]);
  assert.deepEqual(Buffer.from(envelope.payload, 'base64'), payload);
});

test('feature composition pins an SDK branch and keeps the source compatibility baseline', async () => {
  const sdk = { branch: 'feature/events', sha: 'b'.repeat(40) };
  const feature = await releaseComposition(
    'feature-work',
    '99.0.0-feature-work.1.1',
    JSON.stringify({ sdk }),
  );
  const nightly = await releaseComposition('nightly', '0.0.0-nightly.20261215.1.1', '');
  assert.match(nightly.baseline, /^\d+\.\d+\.\d+$/);
  assert.deepEqual(feature, { ui: nightly.ui, sdk, baseline: nightly.baseline });
  const next = await releaseComposition(
    'feature-ui-next',
    '1.0.0-feature-ui-next.1.1',
    JSON.stringify({ sdk }),
  );
  assert.deepEqual(next.ui, { source: 'workspace' });
  assert.deepEqual(next.sdk, sdk);
  for (const channel of ['stable', 'nightly']) {
    await assert.rejects(
      releaseComposition(channel, '1.0.0', JSON.stringify({ sdk })),
      /invalid build override/,
    );
  }
  for (const invalid of [
    { ide: sdk },
    { ui: sdk },
    { sdk: { ...sdk, sha: 'main' } },
    { sdk: { ...sdk, branch: 'feature/../bad' } },
    { sdk: { ...sdk, url: 'other' } },
    [],
    null,
  ]) {
    await assert.rejects(
      releaseComposition('feature-work', '1.0.0', JSON.stringify(invalid)),
      /invalid build override/,
    );
  }
});

// Today's checkout, for the three channels the repository publishes itself. The update service accepts a component that is
// either one full version or, on feature-ui-next only, the workspace.
test('this checkout composes the UI from the kit', async () => {
  const read = (path) => readFile(new URL(`../../${path}`, import.meta.url), 'utf8');
  const kit = JSON.parse(await read('packages/kit/package.json')).version;
  const sdk = /github\.com\/omniviewdev\/plugin-sdk\s+(v\S+)/.exec(await read('go.mod'))[1];
  assert.match(kit, /^\d+\.\d+\.\d+$/);
  const stable = await releaseComposition('stable', '0.37.0', '');
  assert.deepEqual(stable, { baseline: '0.37.0', sdk: { version: sdk }, ui: { version: kit } });
  const nightly = await releaseComposition('nightly', '0.0.0-nightly.20261227.1.1', '');
  assert.deepEqual(nightly.ui, { version: kit });
  const next = await releaseComposition('feature-ui-next', '1.0.0-feature-ui-next.1.1', '');
  assert.deepEqual(next.ui, { source: 'workspace' });
});

test('the composition needs neither Base UI nor the old UI, and fails without a kit version', async (t) => {
  const root = await mkdtemp(join(tmpdir(), 'updater-composition-'));
  t.after(() => rm(root, { recursive: true, force: true }));
  const put = async (path, content) => {
    await mkdir(dirname(join(root, path)), { recursive: true });
    await writeFile(join(root, path), content);
  };
  for (const file of ['publish-to-update-service.mjs', 'envelope.mjs', 'new-frame.mjs']) {
    await mkdir(join(root, 'build/updater'), { recursive: true });
    await copyFile(new URL(file, import.meta.url), join(root, 'build/updater', file));
  }
  await put('go.mod', 'require (\n\tgithub.com/omniviewdev/plugin-sdk v1.2.3\n)\n');
  await put('packages/kit/package.json', '{"version":"4.5.6"}');
  const { releaseComposition: compose } = await import(
    pathToFileURL(join(root, 'build/updater/publish-to-update-service.mjs'))
  );
  assert.deepEqual(await compose('stable', '1.0.0', ''), {
    baseline: '1.0.0',
    sdk: { version: 'v1.2.3' },
    ui: { version: '4.5.6' },
  });
  await put('packages/kit/package.json', '{}');
  await assert.rejects(compose('stable', '1.0.0', ''), /cannot determine desktop build inputs/);
});

test('manifest envelope round trip and key validation', () => {
  const payload = buildManifest({
    channel: 'stable',
    version: '1.4.0',
    gitSha: 'a'.repeat(40),
    issuedAt: '2026-11-12T00:00:00Z',
    releaseUrl: 'https://example.com',
    artifacts: [],
  });
  const envelope = JSON.parse(signEnvelope(payload, [seed]));
  assert.equal(envelope.schema, 'omniview-update-envelope/v1');
  assert.deepEqual(Buffer.from(envelope.payload, 'base64'), payload);
  assert.equal(JSON.parse(payload).notes, '');
  assert.ok(
    verify(null, payload, publicKey, Buffer.from(envelope.signatures[0].signature, 'base64')),
  );
  assert.throws(() => signEnvelope(payload, []));
  assert.throws(() => signEnvelope(payload, [seed, seed]));
  assert.throws(() => signEnvelope(payload, ['invalid']));
});

// The one commit of the revision that the publisher is asked to release.
const oneCommit = (_req, res) =>
  res
    .writeHead(200)
    .end(JSON.stringify([{ sha: 'a'.repeat(40), commit: { message: 'a change' }, parents: [] }]));

async function fixture(t, handler, version = '1.4.0', github = oneCommit) {
  const dir = await mkdtemp(join(tmpdir(), 'updater-test-'));
  t.after(() => rm(dir, { recursive: true, force: true }));
  for (const suffix of [
    'darwin_universal.zip',
    'darwin_universal.dmg',
    'linux_amd64',
    'windows_amd64.exe',
    'windows_amd64_setup.exe',
  ]) {
    await writeFile(join(dir, `Omniview_${version}_${suffix}`), `artifact ${suffix}`);
  }
  const server = createServer((req, res) =>
    (req.url.startsWith('/repos/') ? github : handler)(req, res),
  );
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => new Promise((resolve) => server.close(resolve)));
  const base = `http://127.0.0.1:${server.address().port}`;
  const args = [
    cli,
    '--channel',
    'stable',
    '--version',
    version,
    '--dir',
    dir,
    '--git-sha',
    'a'.repeat(40),
    '--run-url',
    'https://github.com/run/1',
  ];
  const env = {
    ...process.env,
    UPDATER_SIGNING_KEYS: JSON.stringify([seed]),
    UPDATE_SERVICE_URL: base,
    UPDATE_SERVICE_PUBLISH_TOKEN: 'test-token',
    GITHUB_API_URL: base,
    GITHUB_TOKEN: 'github-token',
  };
  return { base, args, env, dir };
}

async function body(req) {
  const chunks = [];
  for await (const chunk of req) chunks.push(chunk);
  return Buffer.concat(chunks);
}

test('create conflict reports status and exits nonzero', async (t) => {
  const { args, env } = await fixture(t, async (req, res) => {
    await body(req);
    res
      .writeHead(409, { 'Content-Type': 'application/json' })
      .end(JSON.stringify({ error: 'release exists', status: 'active' }));
  });
  await assert.rejects(run(process.execPath, args, { env }), (error) => {
    assert.match(error.stderr, /409.*active.*release exists/);
    return true;
  });
});

test('stable build metadata reaches the service unchanged', async (t) => {
  const { args, env } = await fixture(
    t,
    async (req, res) => {
      const release = JSON.parse(await body(req));
      assert.equal(release.version, '1.4.0+ci.1');
      res.writeHead(409).end(JSON.stringify({ error: 'release exists', status: 'active' }));
    },
    '1.4.0+ci.1',
  );
  await assert.rejects(run(process.execPath, args, { env }), (error) => {
    assert.match(error.stderr, /409.*active/);
    return true;
  });
});

test('feature channel accepts only its matching version', async (t) => {
  const { args, env } = await fixture(
    t,
    async (req, res) => {
      const release = JSON.parse(await body(req));
      assert.equal(release.channel, 'feature-abc');
      res.writeHead(409).end(JSON.stringify({ error: 'release exists', status: 'active' }));
    },
    '0.1.1-feature-abc.3.1',
  );
  args[2] = 'feature-abc';
  await assert.rejects(run(process.execPath, args, { env }), (error) => {
    assert.match(error.stderr, /409.*active/);
    return true;
  });
  args[4] = '0.1.1-feature-def.3.1';
  await assert.rejects(run(process.execPath, args, { env }), (error) => {
    assert.match(error.stderr, /invalid channel or version/);
    return true;
  });
});

const unreadable = [
  [403, '{"message":"rate limited"}'],
  [200, 'not json'],
  [200, '{}'],
  [200, '[]'],
];

test('a stable release without a changelog stops before anything is created', async (t) => {
  for (const [status, reply] of unreadable) {
    let calls = 0;
    const { args, env } = await fixture(
      t,
      async (req, res) => {
        calls++;
        await body(req);
        res.writeHead(409).end(JSON.stringify({ error: 'release exists', status: 'active' }));
      },
      '1.4.0',
      (_req, res) => res.writeHead(status).end(reply),
    );
    await assert.rejects(run(process.execPath, args, { env }), (error) => {
      assert.match(error.stderr, /needs a changelog.*nothing was created/);
      return true;
    });
    assert.equal(calls, 0);
  }
});

test('a nightly release without a changelog warns and goes on', async (t) => {
  for (const [status, reply] of unreadable.slice(0, 3)) {
    const { args, env } = await fixture(
      t,
      async (req, res) => {
        await body(req);
        res.writeHead(409).end(JSON.stringify({ error: 'release exists', status: 'active' }));
      },
      '0.0.0-nightly.20261112.1.1',
      (_req, res) => res.writeHead(status).end(reply),
    );
    args[2] = 'nightly';
    await assert.rejects(run(process.execPath, args, { env }), (error) => {
      assert.match(error.stderr, /Could not read the changelog/);
      assert.match(error.stderr, /409.*active/);
      return true;
    });
  }
});

test('public key configuration requires a non-empty array of lowercase keys', () => {
  const key = 'ab'.repeat(32);
  assert.equal(publicKeysCSV(JSON.stringify([key, '01'.repeat(32)])), `${key},${'01'.repeat(32)}`);
  for (const value of [
    '',
    '[]',
    '{}',
    'null',
    '[""]',
    '["AB"]',
    JSON.stringify([key.toUpperCase()]),
    JSON.stringify([key, 42]),
  ]) {
    assert.throws(() => publicKeysCSV(value), /UPDATER_PUBLIC_KEYS/);
  }
});

test('API deadline aborts a stalled response body', async (t) => {
  const server = createServer((_req, res) => {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.write('{');
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => {
    server.closeAllConnections();
    return new Promise((resolve) => server.close(resolve));
  });
  await assert.rejects(
    api(`http://127.0.0.1:${server.address().port}`, 'token', 'POST', {}, AbortSignal.timeout(100)),
  );
});

test('upload deadline retries stalled requests', async (t) => {
  let attempts = 0;
  const server = createServer(async (req, res) => {
    await body(req);
    if (++attempts === 2) res.writeHead(200).end();
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => {
    server.closeAllConnections();
    return new Promise((resolve) => server.close(resolve));
  });
  await upload(
    { method: 'PUT', url: `http://127.0.0.1:${server.address().port}`, headers: {} },
    1,
    () => Buffer.from('x'),
    100,
    [0],
  );
  assert.equal(attempts, 2);
});

test('publishes streamed artifacts and signed envelope before finalize', async (t) => {
  const uploads = new Map();
  let created;
  let finalized = false;
  let asked = 0;
  let base;
  let retried = false;
  const commit = (sha, message, ...parents) => ({
    sha: sha.repeat(40),
    commit: { message },
    parents: parents.map((p) => ({ sha: p.repeat(40) })),
  });
  const github = (req, res) => {
    assert.equal(req.url, `/repos/omniviewdev/omniview/commits?sha=${'a'.repeat(40)}&per_page=100`);
    assert.equal(req.headers.authorization, 'Bearer github-token');
    res.writeHead(200).end(
      JSON.stringify([
        // Date order: the merged branch (d, e) interleaves with the first-parent chain a, b, c.
        commit('a', '  fix:\ttabs\u0007 and bells  \r\n\r\nbody', 'b', 'd'),
        commit('d', 'branch tip', 'e'),
        commit('b', '\n\nno subject', 'c'),
        commit('e', 'branch base', 'c'),
        commit('c', `${'x'.repeat(199)}\u{1F600}tail`, 'f'),
      ]),
    );
  };
  const fixtureData = await fixture(
    t,
    async (req, res) => {
      const data = await body(req);
      if (req.method === 'POST' && req.url === '/v1/publish/releases') {
        assert.equal(req.headers.authorization, 'Bearer test-token');
        created = JSON.parse(data);
        const descriptor = (filename, type) => ({
          filename,
          method: 'PUT',
          url: `${base}/upload/${encodeURIComponent(filename)}`,
          headers: { 'Content-Type': type },
        });
        res
          .writeHead(201)
          .end(
            JSON.stringify({
              id: 'release-1',
              uploads: created.artifacts.map((a) => ({
                filename: a.filename,
                chunkSize: 16 * 1024 * 1024,
                chunks: Array.from({ length: Math.ceil(a.size / (16 * 1024 * 1024)) }, (_, i) =>
                  descriptor(`${a.filename}.${i}`, 'application/octet-stream'),
                ),
              })),
              manifestUpload: descriptor('manifest.json', 'application/json'),
            }),
          );
      } else if (req.method === 'PUT') {
        assert.equal(Number(req.headers['content-length']), data.length);
        if (!retried) {
          retried = true;
          res.writeHead(503).end();
          return;
        }
        uploads.set(decodeURIComponent(req.url.slice('/upload/'.length)), data);
        res.writeHead(200).end();
      } else if (req.method === 'POST' && req.url.endsWith('/assemble')) {
        const name = JSON.parse(data).filename;
        const artifact = created.artifacts.find((a) => a.filename === name);
        const chunks = Array.from(
          { length: Math.ceil(artifact.size / (16 * 1024 * 1024)) },
          (_, i) => uploads.get(`${name}.${i}`),
        );
        assert.ok(chunks.every(Boolean));
        for (let i = 0; i < chunks.length; i++) uploads.delete(`${name}.${i}`);
        uploads.set(name, Buffer.concat(chunks));
        res.writeHead(200).end('{}');
      } else if (req.method === 'POST' && req.url.endsWith('/finalize')) {
        assert.equal(uploads.size, 6);
        finalized = true;
        res.writeHead(202).end('{}');
      } else {
        assert.ok(finalized);
        // The first status request fails; the release goes on validating.
        if (++asked === 1) {
          res.writeHead(502).end('<html>bad gateway</html>');
          return;
        }
        res.writeHead(200).end(JSON.stringify({ status: 'active' }));
      }
    },
    '1.4.0',
    github,
  );
  base = fixtureData.base;
  await writeFile(
    join(fixtureData.dir, 'Omniview_1.4.0_linux_amd64'),
    Buffer.alloc(16 * 1024 * 1024 + 3, 7),
  );
  const result = await run(process.execPath, fixtureData.args, { env: fixtureData.env });
  assert.match(result.stdout, /active/);
  const envelope = JSON.parse(uploads.get('manifest.json'));
  const payload = Buffer.from(envelope.payload, 'base64');
  assert.ok(
    verify(null, payload, publicKey, Buffer.from(envelope.signatures[0].signature, 'base64')),
  );
  const manifest = JSON.parse(payload);
  assert.equal(manifest.artifacts.length, 5);
  assert.deepEqual(manifest.changes, [
    { sha: 'a'.repeat(40), subject: 'fix:tabs and bells' },
    { sha: 'c'.repeat(40), subject: `${'x'.repeat(199)}\u{1F600}` },
  ]);
  assert.deepEqual(
    manifest.artifacts.filter((a) => a.platform === 'windows').map((a) => [a.kind, a.filename]),
    [
      ['update', 'Omniview_1.4.0_windows_amd64.exe'],
      ['installer', 'Omniview_1.4.0_windows_amd64_setup.exe'],
    ],
  );
  assert.equal(manifest.composition.baseline, '1.4.0');
  assert.match(manifest.composition.ui.version, /^\d+\.\d+\.\d+/);
  assert.match(manifest.composition.sdk.version, /^v\d+\.\d+\.\d+/);
  assert.equal(manifest.releaseUrl, 'https://github.com/omniviewdev/omniview/releases/tag/v1.4.0');
  for (const artifact of manifest.artifacts) {
    assert.equal(uploads.get(artifact.filename).length, artifact.size);
    assert.ok(artifact.url.endsWith(`/stable/1.4.0/${artifact.filename}`));
  }
  assert.ok(retried);
});
