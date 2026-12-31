import assert from 'node:assert/strict';
import { execFile, spawnSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { delimiter, join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { deflateRawSync } from 'node:zlib';
import { parse } from 'yaml';

const workflow = (name) =>
  parse(readFileSync(new URL(`../.github/workflows/${name}`, import.meta.url), 'utf8'));
const cli = fileURLToPath(new URL('./updater/publish-to-update-service.mjs', import.meta.url));

test("only the feature-look channel's build asks for the new frame, and no job says otherwise", () => {
  const { env, jobs } = workflow('desktop-build.yml');
  const expression = /^\$\{\{(.+)\}\}$/.exec(env.OMNIVIEW_NEW_FRAME)[1];
  // This expression means the same in JavaScript.
  const asked = new Function('inputs', `return ${expression}`);
  assert.equal(asked({ channel: 'feature-look' }), '1');
  for (const channel of ['stable', 'nightly', 'feature-ui-next', 'feature-look-two']) {
    assert.equal(asked({ channel }), '', channel);
  }
  for (const [name, job] of Object.entries(jobs)) {
    assert.ok(!JSON.stringify(job).includes('OMNIVIEW_NEW_FRAME'), name);
  }
});

const OLD = '\0"data-shell-part":"tabs"\0';
const NEW = '\0"data-shell-part":"homePlace"\0';
const X86 = 0x01000007;
const ARM = 0x0100000c;

/** A universal binary of `parts`: the processor type and the content of each. */
function universal(parts) {
  const head = Buffer.alloc(8 + parts.length * 20);
  head.writeUInt32BE(0xcafebabe, 0);
  head.writeUInt32BE(parts.length, 4);
  let offset = head.length;
  parts.forEach(([type, content], i) => {
    head.writeUInt32BE(type, 8 + i * 20);
    head.writeUInt32BE(offset, 16 + i * 20);
    head.writeUInt32BE(content.length, 20 + i * 20);
    offset += content.length;
  });
  return Buffer.concat([head, ...parts.map(([, content]) => Buffer.from(content))]);
}

/** A zip of `files`, with the sizes in its directory alone, as the macOS tool may write them. */
function zip(files) {
  const bodies = [];
  const directory = [];
  let offset = 0;
  for (const [name, content] of files) {
    const data = deflateRawSync(content);
    const local = Buffer.alloc(30);
    local.write('PK\x03\x04', 'latin1');
    local.writeUInt16LE(name.length, 26);
    const entry = Buffer.alloc(46);
    entry.write('PK\x01\x02', 'latin1');
    entry.writeUInt16LE(8, 10);
    entry.writeUInt32LE(data.length, 20);
    entry.writeUInt32LE(content.length, 24);
    entry.writeUInt16LE(name.length, 28);
    entry.writeUInt32LE(offset, 42);
    bodies.push(local, Buffer.from(name), data);
    directory.push(entry, Buffer.from(name));
    offset += local.length + name.length + data.length;
  }
  const end = Buffer.alloc(22);
  end.write('PK\x05\x06', 'latin1');
  end.writeUInt16LE(files.length, 10);
  end.writeUInt32LE(offset, 16);
  return Buffer.concat([...bodies, ...directory, end]);
}

const APP = 'Omniview.app/Contents/MacOS/Omniview';
const mac = (parts, name = APP) =>
  zip([
    ['Omniview.app/Contents/MacOS/omniview-dev', Buffer.from(NEW)],
    [name, universal(parts)],
  ]);
const good = {
  linux_amd64: NEW,
  'windows_amd64.exe': NEW,
  'windows_amd64_setup.exe': 'setup',
  'darwin_universal.dmg': 'dmg',
  'darwin_universal.zip': mac([
    [X86, NEW],
    [ARM, NEW],
  ]),
};

/** What the publisher says, and the release that it asked the service to make, or nothing. */
async function publish(t, files, channel = 'feature-look') {
  const version = `0.1.1-${channel}.3.1`;
  const dir = mkdtempSync(join(tmpdir(), 'look-frame-'));
  for (const [suffix, content] of Object.entries(files)) {
    if (content !== undefined) writeFileSync(join(dir, `Omniview_${version}_${suffix}`), content);
  }
  let release;
  const server = createServer((req, res) => {
    const chunks = [];
    req.on('data', (chunk) => chunks.push(chunk));
    req.on('end', () => {
      if (req.method === 'POST') release = JSON.parse(Buffer.concat(chunks));
      res.writeHead(409).end('{"error":"far enough"}');
    });
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => {
    server.close();
    rmSync(dir, { recursive: true, force: true });
  });
  const base = `http://127.0.0.1:${server.address().port}`;
  const said = await new Promise((resolve) => {
    execFile(
      process.execPath,
      [
        ...[cli, '--channel', channel, '--version', version, '--dir', dir],
        ...['--git-sha', 'a'.repeat(40), '--run-url', 'https://github.com/run/1'],
      ],
      {
        env: {
          ...process.env,
          UPDATER_SIGNING_KEYS: JSON.stringify(['0'.repeat(64)]),
          UPDATE_SERVICE_URL: base,
          UPDATE_SERVICE_PUBLISH_TOKEN: 'token',
          GITHUB_API_URL: base,
        },
      },
      (_error, _stdout, stderr) => {
        resolve(stderr);
      },
    );
  });
  return { said, release };
}

test('feature-look is published only when every app is there and has the new frame', async (t) => {
  const { release: sent } = await publish(t, good);
  assert.deepEqual(
    sent.artifacts.map(({ filename }) => filename.split('.3.1_')[1]).sort(),
    Object.keys(good).sort(),
  );
  const bad = {
    'the Linux app has the old frame': { linux_amd64: OLD },
    'the Windows app has the old frame': { 'windows_amd64.exe': OLD },
    'the macOS x86_64 app has the old frame': {
      'darwin_universal.zip': mac([
        [X86, OLD],
        [ARM, NEW],
      ]),
    },
    'the macOS arm64 app has the old frame': {
      'darwin_universal.zip': mac([
        [X86, NEW],
        [ARM, OLD],
      ]),
    },
    'the macOS app has no x86_64 part': { 'darwin_universal.zip': mac([[ARM, NEW]]) },
    'the macOS update has no Omniview.app': {
      'darwin_universal.zip': mac([[ARM, NEW]], 'Other.app/Contents/MacOS/Omniview'),
    },
    linux_amd64: { linux_amd64: undefined },
    darwin_universal: { 'darwin_universal.zip': undefined },
  };
  for (const [why, files] of Object.entries(bad)) {
    const { said, release } = await publish(t, { ...good, ...files });
    assert.equal(release, undefined, why);
    assert.ok(said.includes(why), `${why}: ${said}`);
  }
});

test("the Windows setup of feature-look installs into a folder of its own, not into the app's", (t) => {
  const build = workflow('desktop-build.yml').jobs['build-windows'].steps.find(
    ({ name }) => name === 'Build setup',
  );
  const root = fileURLToPath(new URL('..', import.meta.url));
  const cwd = mkdtempSync(join(tmpdir(), 'look-setup-'));
  t.after(() => rmSync(cwd, { recursive: true, force: true }));
  // The job's own script, with stand-ins for Go and the installer's compiler: the latter says what it was given.
  symlinkSync(join(root, 'build'), join(cwd, 'build'));
  mkdirSync(join(cwd, 'bin'));
  writeFileSync(join(cwd, 'bin/Omniview_1.2.3_windows_amd64.exe'), 'exe');
  writeFileSync(join(cwd, 'go'), '#!/bin/sh\n', { mode: 0o755 });
  writeFileSync(join(cwd, 'makensis'), '#!/bin/sh\nprintf "%s\\n" "$@" >> "$GIVEN"\n', {
    mode: 0o755,
  });
  const { status, stderr } = spawnSync('bash', ['-e', '-c', build.run], {
    cwd,
    encoding: 'utf8',
    env: {
      ...process.env,
      PATH: `${cwd}${delimiter}${process.env.PATH}`,
      MAKENSIS: join(cwd, 'makensis'),
      GIVEN: join(cwd, 'given'),
      GITHUB_ENV: join(cwd, 'env'),
      BUILD_VERSION: '1.2.3',
      CHANNEL: 'feature-look',
    },
  });
  assert.equal(status, 0, stderr);
  // The first of them is the one that is uploaded.
  const name = /^-DOMNIVIEW_NAME=(.*)$/m.exec(readFileSync(join(cwd, 'given'), 'utf8'))[1];
  const script = readFileSync(join(root, 'build/windows/installer/project.nsi'), 'utf8');
  const places = [...script.matchAll(/^!define (?:INSTALL_DIR|UNINSTALL_KEY) "(.*)"$/gm)].map(
    ([, place]) => place.replace('${OMNIVIEW_NAME}', name).split('\\').at(-1),
  );
  assert.deepEqual(places, ['Omniview (feature-look)', 'Omniview (feature-look)']);
});

test('another channel is published with the old frame', async (t) => {
  const old = { linux_amd64: OLD, 'windows_amd64.exe': OLD, 'darwin_universal.zip': 'zip' };
  assert.ok((await publish(t, { ...good, ...old }, 'feature-abc')).release);
});

test('feature-look publishes no npm packages, and the other channels still do', () => {
  const { jobs } = workflow('feature-channel.yaml');
  // This condition means the same in JavaScript.
  const publishes = new Function('needs', `return ${jobs['publish-npm'].if}`);
  const on = (channel) =>
    publishes({ resolve: { outputs: { enabled: 'true', sdk_sha: '', channel } } });
  assert.equal(on('feature-look'), false);
  assert.equal(on('feature-ui-next'), true);
  // A job that needs a skipped one is skipped too.
  for (const [name, { needs = [] }] of Object.entries(jobs)) {
    assert.ok(![needs].flat().includes('publish-npm'), name);
  }
});
