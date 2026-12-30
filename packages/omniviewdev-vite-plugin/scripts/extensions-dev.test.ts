import assert from 'node:assert/strict';
import { execFile, execFileSync } from 'node:child_process';
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
  symlinkSync,
  utimesSync,
  writeFileSync,
} from 'node:fs';
import http from 'node:http';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, before, test } from 'node:test';
import ts from 'typescript';
import { build, createServer, type Plugin, type ViteDevServer } from 'vite';
import { omniviewBundleV1 } from '../src/index';
import { startDevServer } from './fixtures/dev-server';

const sdk = '@omniviewdev/runtime/ui/extensions/v2';
const require = createRequire(import.meta.url);
const base = mkdtempSync(path.join(tmpdir(), 'omniview dev extensions '));
const modules = path.join(base, 'node_modules');
const write = (file: string, text: string) => {
  mkdirSync(path.dirname(file), { recursive: true });
  writeFileSync(file, text);
};

before(() => {
  // The real tarball of the runtime, as a plugin installs it: the descriptor is checked against its declarations.
  const runtime = path.resolve(import.meta.dirname, '../../omniviewdev-runtime');
  const packed: Array<{ filename: string }> = JSON.parse(
    execFileSync('npm', ['pack', '--ignore-scripts', '--json', '--pack-destination', base], {
      cwd: runtime,
      encoding: 'utf8',
    }),
  );
  const target = path.join(modules, '@omniviewdev/runtime');
  mkdirSync(target, { recursive: true });
  execFileSync('tar', [
    '-xzf',
    path.join(base, packed[0].filename),
    '-C',
    target,
    '--strip-components=1',
  ]);
  for (const name of ['react', '@types/react']) {
    const link = path.join(modules, name);
    mkdirSync(path.dirname(link), { recursive: true });
    symlinkSync(path.dirname(require.resolve(`${name}/package.json`)), link, 'dir');
  }
});

const servers: ViteDevServer[] = [];
after(async () => {
  await Promise.all(servers.map(async (server) => server.close()));
  rmSync(base, { recursive: true, force: true });
});

const descriptor = (id: string) =>
  `import { definePlugin } from '${sdk}';\nexport default definePlugin({ id: '${id}' });\n`;
const helper = (text: string) => `export const helper = (): string => '${text}';\n`;

/** A plugin's `ui/` project: a page (`src/entry.ts` and a helper), and an extension descriptor unless it is a page only. */
function project(options: { extension?: boolean; page?: boolean } = {}): string {
  const { extension = true, page = true } = options;
  const root = path.join(mkdtempSync(path.join(base, 'project ')), 'ui');
  write(path.join(root, '../plugin.yaml'), 'id: dev\nname: Dev\n');
  const runtime: { version: string } = JSON.parse(
    readFileSync(path.join(modules, '@omniviewdev/runtime/package.json'), 'utf8'),
  );
  write(
    path.join(root, 'package.json'),
    JSON.stringify({
      private: true,
      type: 'module',
      dependencies: { '@omniviewdev/runtime': runtime.version },
    }),
  );
  write(
    path.join(root, 'tsconfig.json'),
    JSON.stringify({
      compilerOptions: {
        strict: true,
        exactOptionalPropertyTypes: true,
        noEmit: true,
        skipLibCheck: true,
        target: 'ES2022',
        module: 'ESNext',
        moduleResolution: 'Bundler',
        jsx: 'react-jsx',
        types: [],
      },
      include: ['src'],
    }),
  );
  if (extension) {
    write(path.join(root, 'src/extension.ts'), descriptor('dev'));
  }

  if (page) {
    write(
      path.join(root, 'src/entry.ts'),
      `import { helper } from './helper';\nexport const contributionV1 = { name: helper() };\n`,
    );
    write(path.join(root, 'src/helper.ts'), helper('first'));
  }

  return root;
}

/** The dev server of a project as the host's workspace runs it. It is closed when the tests are over. */
async function serve(root: string): Promise<{ url: string }> {
  const { server, url } = await startDevServer(root);
  servers.push(server);
  return { url };
}

type Snapshot = { page: boolean; pageVersion: string; assets: Record<string, string> };

/** What the host reads, checked for its shape: the members, and a string for each file. */
function readSnapshot(value: unknown): Snapshot {
  assert.ok(
    typeof value === 'object' &&
      value !== null &&
      'page' in value &&
      'pageVersion' in value &&
      'assets' in value,
  );
  const { page, pageVersion, assets } = value;
  assert.ok(
    typeof page === 'boolean' &&
      typeof pageVersion === 'string' &&
      typeof assets === 'object' &&
      assets !== null,
  );
  const files: Record<string, string> = {};
  for (const [name, text] of Object.entries(assets)) {
    assert.ok(typeof text === 'string', name);
    files[name] = text;
  }

  return { page, pageVersion, assets: files };
}

const snapshot = async (url: string): Promise<Snapshot> =>
  readSnapshot(await (await fetch(`${url}/__omniview/extensions/v1`)).json());
const page = async (url: string, file = 'assets/entry.js') =>
  fetch(`${url}/__omniview/page/v1/${file}`);

async function refusalOf(response: Response): Promise<string> {
  const body: unknown = await response.json();
  assert.ok(
    typeof body === 'object' && body !== null && 'error' in body && typeof body.error === 'string',
  );
  return body.error;
}

/**
 * Waits for what an edit is to cause. The dev server has nothing to await for it: the host polls this answer, and a real file watcher reports an edit when it
 * does, so the test polls the same way. The bound is a failure, never a pause.
 */
async function eventually<T>(
  what: string,
  read: () => Promise<T>,
  done: (value: T) => boolean,
): Promise<T> {
  const deadline = Date.now() + 20_000;
  for (;;) {
    const value = await read();
    if (done(value)) {
      return value;
    }

    assert.ok(Date.now() < deadline, `timed out waiting for ${what}`);
    await new Promise((resolve) => setTimeout(resolve, 25));
  }
}

test('the dev server answers the extension files the build writes, and the page the build emits', async () => {
  const root = project();
  const { url } = await serve(root);
  const answer = await snapshot(url);
  assert.equal(answer.page, true);
  assert.match(answer.pageVersion, /^[0-9a-f]{16}$/);
  assert.deepEqual(Object.keys(answer.assets), ['extensions.v2.json']);

  await build({
    root,
    configFile: false,
    publicDir: false,
    logLevel: 'silent',
    plugins: [omniviewBundleV1()],
    build: {
      emptyOutDir: false,
      outDir: 'package-output',
      minify: false,
      reportCompressedSize: false,
      rollupOptions: {
        input: path.join(root, 'src/entry.ts'),
        preserveEntrySignatures: 'exports-only',
        output: { format: 'system', entryFileNames: 'assets/entry.js' },
      },
    },
  });
  assert.equal(
    answer.assets['extensions.v2.json'],
    readFileSync(path.join(root, 'package-output/assets/extensions.v2.json'), 'utf8'),
    'one compiler: the same bytes',
  );

  const entry = await page(url);
  assert.equal(entry.status, 200);
  assert.equal(entry.headers.get('content-type'), 'application/javascript');
  assert.equal(entry.headers.get('cache-control'), 'no-store');
  assert.equal(
    entry.headers.get('x-content-type-options'),
    'nosniff',
    'a page is never sniffed into another type',
  );
  const code = await entry.text();
  assert.match(code, /^System\.register\(/, 'the page is the one the build emits');
  assert.ok(code.includes('first'));
  assert.equal((await page(url, 'assets/missing.js')).status, 404);
  assert.equal(
    (await page(url, '../../package.json')).status,
    404,
    'a name is looked up, never opened',
  );
  assert.equal(
    (await page(url, 'assets/extensions.v2.json')).status,
    404,
    'the page build emits the page and nothing of the extension package',
  );
  assert.equal(existsSync(path.join(root, 'dist')), false, 'nothing is written into the project');
  assert.deepEqual(leftovers(), [], 'nor anywhere else');
});

test('each dev page source map keeps its original sources across a rebuild', async () => {
  const root = project({ extension: false });
  const { url } = await serve(root);
  const sourceMapURL = async (): Promise<URL> => {
    const entry = await page(url);
    assert.equal(entry.status, 200);
    const reference = /^\/\/# sourceMappingURL=(\S+)$/m.exec(await entry.text())?.[1];
    assert.ok(reference, 'the entry links to its source map');
    const mapURL = new URL(reference, entry.url);
    assert.equal(
      mapURL.origin,
      url,
      'the map is served by the dev server, not embedded in the entry',
    );
    return mapURL;
  };
  const assertSource = async (mapURL: URL, source: string): Promise<void> => {
    const map = await fetch(mapURL);
    assert.equal(map.status, 200);
    assert.equal(map.headers.get('content-type'), 'application/json');
    const { sources, sourcesContent }: { sources: string[]; sourcesContent: string[] } =
      await map.json();
    const helperIndex = sources.findIndex((file) => file.endsWith('/src/helper.ts'));
    assert.equal(sourcesContent[helperIndex], source);
  };

  const first = await snapshot(url);
  const firstMap = await sourceMapURL();
  const helperFile = path.join(root, 'src/helper.ts');
  const secondSource = helper('first').replace('(): string', '(): "first"');
  write(helperFile, secondSource);
  const second = await eventually(
    'the source-only edit',
    () => snapshot(url),
    (value) => value.pageVersion !== first.pageVersion,
  );
  const secondMap = await sourceMapURL();
  assert.notEqual(firstMap.href, secondMap.href, 'a type-only edit changes the map identity');
  await assertSource(firstMap, helper('first'));
  await assertSource(secondMap, secondSource);

  write(helperFile, 'export const helper = (): string => {\n');
  const failed = await eventually(
    'the failed build',
    () => snapshot(url),
    (value) => value.pageVersion !== second.pageVersion,
  );
  assert.equal((await page(url)).status, 500);
  await assertSource(firstMap, helper('first'));
  await assertSource(secondMap, secondSource);

  write(helperFile, helper('third'));
  await eventually(
    'the next successful build',
    () => snapshot(url),
    (value) => value.pageVersion !== failed.pageVersion,
  );
  await assertSource(await sourceMapURL(), helper('third'));
  await assertSource(secondMap, secondSource);
  assert.equal(
    (await fetch(firstMap)).status,
    404,
    'a retired map never returns a different version',
  );
});

test('an edit is a new version of the answer, and the same content is the same version', async () => {
  const root = project();
  const { url } = await serve(root);
  const first = await snapshot(url);
  assert.ok((await (await page(url)).text()).includes('first'));

  write(path.join(root, 'src/helper.ts'), helper('second'));
  const edited = await eventually(
    'the page build of an edit',
    async () => snapshot(url),
    (value) => value.pageVersion !== first.pageVersion,
  );
  assert.deepEqual(
    edited.assets,
    first.assets,
    'an edit of the page does not change the extension files',
  );
  assert.ok(
    (await (await page(url)).text()).includes('second'),
    'and the page served is the new one',
  );

  // A version is the content: another edit is another version, and the first content again is the first version again.
  write(path.join(root, 'src/helper.ts'), helper('third'));
  await eventually(
    'the page build of another edit',
    async () => snapshot(url),
    (value) => value.pageVersion !== edited.pageVersion,
  );
  write(path.join(root, 'src/helper.ts'), helper('second'));
  await eventually(
    'the same content to be the same version',
    async () => snapshot(url),
    (value) => value.pageVersion === edited.pageVersion,
  );

  // The plugin's own id and the id its descriptor declares are one edit: the compile of the extension files follows it.
  write(path.join(root, '../plugin.yaml'), 'id: renamed\nname: Dev\n');
  write(path.join(root, 'src/extension.ts'), descriptor('renamed'));
  const renamed = await eventually(
    'the extension files of an edit',
    async () => snapshot(url),
    (value) => value.assets['extensions.v2.json'] !== first.assets['extensions.v2.json'],
  );
  assert.match(renamed.assets['extensions.v2.json'] ?? '', /"id":\s*"renamed"/);
  assert.equal(renamed.pageVersion, edited.pageVersion, 'and not the page');
});

test('a failed build of the page is the answer, with its message, until the next good one', async () => {
  const root = project();
  const { url } = await serve(root);
  const good = await snapshot(url);

  write(path.join(root, 'src/helper.ts'), 'export const helper = (): string => {\n');
  const failed = await eventually(
    'the failed build',
    async () => snapshot(url),
    (value) => value.pageVersion !== good.pageVersion,
  );
  assert.deepEqual(
    failed.assets,
    good.assets,
    "the extension files are not the page build's business",
  );
  // The page build takes a moment: until it has failed, the answer is the last good page.
  const error = await eventually(
    'the failure of the page build',
    async () => {
      const refusal = await page(url);
      return refusal.status === 500 ? refusalOf(refusal) : '';
    },
    (text) => text.startsWith('The page failed to build: '),
  );
  assert.match(
    error,
    /^The page failed to build: [^[].*helper\.ts/,
    'it says what failed and where, without the plugin that raised it',
  );
  assert.ok(error.length < 2100 && !error.includes('\n'), 'one bounded line');

  write(path.join(root, 'src/helper.ts'), helper('fixed'));
  const fixed = await eventually(
    'the next good build',
    async () => snapshot(url),
    (value) => value.pageVersion !== failed.pageVersion,
  );
  assert.notEqual(fixed.pageVersion, good.pageVersion);
  const entry = await page(url);
  assert.equal(entry.status, 200);
  assert.ok((await entry.text()).includes('fixed'));
});

test('a page that fails to build from the start answers with its message', async () => {
  const root = project();
  write(path.join(root, 'src/helper.ts'), 'export const helper = (): string => {\n');
  const { url } = await serve(root);
  assert.match((await snapshot(url)).pageVersion, /^[0-9a-f]{16}$/);
  const refusal = await page(url);
  assert.equal(refusal.status, 500);
  assert.match(await refusalOf(refusal), /helper\.ts/);
});

test('extension files that do not compile leave the last good ones, and the next good compile replaces them', async () => {
  const root = project();
  const { url } = await serve(root);
  const good = await snapshot(url);
  assert.ok(good.assets['extensions.v2.json']);

  // The build checks the types of the whole project, and esbuild does not: this edit fails the compile and not the page.
  write(path.join(root, 'src/helper.ts'), 'export const helper = (): string => 1;\n');
  write(path.join(root, '../plugin.yaml'), 'id: other\nname: Dev\n');
  write(path.join(root, 'src/extension.ts'), descriptor('other'));
  await eventually(
    'the page of that edit',
    async () => snapshot(url),
    (value) => value.pageVersion !== good.pageVersion,
  );
  assert.equal(
    (await snapshot(url)).assets['extensions.v2.json'],
    good.assets['extensions.v2.json'],
    'the last good manifest stands',
  );

  // The fix is an edit of a file the failed compile never got to read: it stopped at the type error, before it had listed the project's files.
  write(path.join(root, 'src/helper.ts'), helper('fixed'));
  const fixed = await eventually(
    'the compile after the fix',
    async () => snapshot(url),
    (value) => value.assets['extensions.v2.json'] !== good.assets['extensions.v2.json'],
  );
  assert.match(fixed.assets['extensions.v2.json'] ?? '', /"id":\s*"other"/);
});

test('a project without extension files has a page and no assets; one without a page has assets and no page', async () => {
  const pageOnly = await serve(project({ extension: false }));
  const answer = await snapshot(pageOnly.url);
  assert.deepEqual({ page: answer.page, assets: answer.assets }, { page: true, assets: {} });
  assert.equal((await page(pageOnly.url)).status, 200);

  const routeLess = await serve(project({ page: false }));
  const none = await snapshot(routeLess.url);
  assert.deepEqual(
    { page: none.page, pageVersion: none.pageVersion, assets: Object.keys(none.assets) },
    { page: false, pageVersion: '', assets: ['extensions.v2.json'] },
  );
  assert.equal((await page(routeLess.url)).status, 404);
});

test("only the host's window can read it, and only under a name that is the machine's own", async () => {
  const { url } = await serve(project());
  const ask = async (headers: Record<string, string>, method = 'GET') =>
    new Promise<{
      status: number | undefined;
      allow: string | string[] | undefined;
      vary: string | string[] | undefined;
    }>((resolve, reject) => {
      const target = new URL(`${url}/__omniview/extensions/v1`);
      http
        .request(
          { host: target.hostname, port: target.port, path: target.pathname, method, headers },
          (response) => {
            response.resume();
            resolve({
              status: response.statusCode,
              allow: response.headers['access-control-allow-origin'],
              vary: response.headers.vary,
            });
          },
        )
        .on('error', reject)
        .end();
    });
  for (const origin of [
    'http://localhost:9245',
    'http://127.0.0.1:34115',
    'wails://localhost',
    'http://wails.localhost',
  ]) {
    assert.deepEqual(await ask({ origin }), { status: 200, allow: origin, vary: 'Origin' }, origin);
  }

  for (const origin of [
    'https://evil.example',
    'http://localhost.evil.example',
    'http://127.0.0.1.evil.example:80',
    'null',
  ]) {
    assert.equal((await ask({ origin })).allow, undefined, origin);
  }

  assert.equal(
    (await ask({ host: 'evil.example' })).status,
    403,
    'a page on another name is refused',
  );
  assert.equal((await ask({}, 'POST')).status, 405);
  assert.equal(
    (await ask({ origin: 'wails://localhost' })).vary,
    'Origin',
    'an answer that depends on the origin says so to caches',
  );
});

test('closing the dev server leaves no page build, no watcher and no timer behind', async () => {
  // A process that still holds one of them does not exit: this one must, by itself, once its server is closed.
  const output = await new Promise<string>((resolve, reject) => {
    execFile(
      process.execPath,
      [
        require.resolve('tsx/cli'),
        path.join(import.meta.dirname, 'fixtures/dev-server-exit.mts'),
        project(),
      ],
      { timeout: 60_000 },
      (error, stdout) => {
        if (error === null) {
          resolve(stdout);
        } else {
          reject(error);
        }
      },
    );
  });
  assert.equal(output.trim(), 'closed');
});

/** What a page build left in the temporary directory: the files of its directories. It writes nothing, whatever its outDir says. */
function leftovers(): string[] {
  return readdirSync(tmpdir())
    .filter((name) => name.startsWith('omniview-dev-page-'))
    .flatMap((name) => readdirSync(path.join(tmpdir(), name), { recursive: true }).map(String));
}

test('a page with no first build yet is no answer: the host asks again, and the first answer carries the build', async () => {
  const root = project();
  const gate = Promise.withResolvers<void>();
  const slow: Plugin = {
    name: 'slow-first-build',
    apply: 'build',
    buildStart: async () => gate.promise,
  };
  const { server, url } = await startDevServer(root, [slow]);
  servers.push(server);
  const early = await fetch(`${url}/__omniview/extensions/v1`);
  assert.equal(
    early.status,
    503,
    'a version that stands for "not built yet" would be replaced by the first generation, and the window would load the page twice',
  );
  gate.resolve();
  const answered = await eventually(
    'the first build',
    async () => fetch(`${url}/__omniview/extensions/v1`),
    (response) => response.status === 200,
  );
  assert.match(readSnapshot(await answered.json()).pageVersion, /^[0-9a-f]{16}$/);
});

test("extension files that do not compile are a failure of the page, with the compile's message, until the next good compile", async () => {
  const root = project();
  const { url } = await serve(root);
  const good = await snapshot(url);
  assert.equal((await page(url)).status, 200);

  // The page does not import the descriptor: the page builds, and the compile of the extension files, which wants the id to be the plugin's, does not.
  write(path.join(root, 'src/extension.ts'), descriptor('other'));
  const failed = await eventually(
    'the failed compile',
    async () => snapshot(url),
    (value) => value.pageVersion !== good.pageVersion,
  );
  assert.deepEqual(failed.assets, good.assets, 'the last good files stand');
  const refusal = await page(url);
  assert.equal(refusal.status, 500);
  const error = await refusalOf(refusal);
  assert.match(error, /^The extension files failed to build: .*plugin\.yaml/);
  assert.ok(error.length < 2100 && !error.includes('\n'), 'one bounded line');

  write(path.join(root, 'src/extension.ts'), descriptor('dev'));
  await eventually(
    'the compile after the fix',
    async () => snapshot(url),
    (value) => value.pageVersion === good.pageVersion,
  );
  assert.equal((await page(url)).status, 200);
});

test('the preset configures builds and leaves the configuration of a dev server as the project wrote it', async () => {
  const root = project();
  const server = await createServer({
    root,
    configFile: false,
    publicDir: false,
    logLevel: 'silent',
    appType: 'custom',
    plugins: [omniviewBundleV1()],
    server: { host: '127.0.0.1', port: 0 },
  });
  servers.push(server);
  assert.equal(
    server.config.build.rollupOptions.input,
    undefined,
    'no page entry is chosen for the dev server',
  );
  assert.equal(server.config.build.rollupOptions.output, undefined, 'and no output format');
});

test("a project that lets every origin read its dev server still has the window's origin answered, and the answer says it depends on it", async () => {
  // The Kubernetes plugin's own configuration: Vite answers `*`, and the preset's answer for the window is the window's origin.
  const { server, url } = await startDevServer(project(), [], { cors: true });
  servers.push(server);
  const target = new URL(`${url}/__omniview/extensions/v1`);
  const headers = await new Promise<http.IncomingHttpHeaders>((resolve, reject) => {
    http
      .request(
        {
          host: target.hostname,
          port: target.port,
          path: target.pathname,
          headers: { origin: 'wails://localhost' },
        },
        (response) => {
          response.resume();
          resolve(response.headers);
        },
      )
      .on('error', reject)
      .end();
  });
  assert.equal(headers['access-control-allow-origin'], 'wails://localhost');
  assert.equal(headers.vary, 'Origin');
});

test("the page build reads a file only once it has stopped changing, for as long as the watcher's own throttle", async () => {
  let waits: unknown;
  const probe: Plugin = {
    name: 'watch-options',
    apply: 'build',
    configResolved(resolved) {
      waits = resolved.build.watch?.chokidar?.awaitWriteFinish;
    },
  };
  const { server, url } = await startDevServer(project(), [probe]);
  servers.push(server);
  await snapshot(url);
  // Rollup's watcher (chokidar) reports at most one change of a file for each 50 ms and no trailing one, and it reports a file the moment it is first written, which can be half of it. The build that reads a file after the
  // file has not changed for that long never reads half of it, and no save is lost to the throttle: the next save is a change of its own.
  assert.ok(
    typeof waits === 'object' &&
      waits !== null &&
      'stabilityThreshold' in waits &&
      typeof waits.stabilityThreshold === 'number' &&
      waits.stabilityThreshold >= 50,
    JSON.stringify(waits),
  );
});

test('a page that nobody edited is built once, and again by no one', async () => {
  let builds = 0;
  const probe: Plugin = {
    name: 'count-builds',
    apply: 'build',
    buildStart() {
      builds += 1;
    },
  };
  const { server, url } = await startDevServer(project(), [probe]);
  servers.push(server);
  await snapshot(url);
  // The page is asked for, as the host asks, for longer than the watcher has to start a build: what the files say is that nothing changed. The grace is the real clock's and the watcher is a real one, so no fake time reaches what is observed.
  for (let asked = 0; asked < 30; asked += 1) {
    await snapshot(url);
    await new Promise((resolve) => setTimeout(resolve, 100));
  }

  assert.equal(builds, 1);
});

test("a save the page build's watcher never reported is built anyway, from the files", async () => {
  const root = project();
  // A watcher that watches no file says nothing of any save, as the watcher says nothing of one made before it is attached to the file, which is a moment after the first build.
  const silent: Plugin = {
    name: 'silent-watcher',
    apply: 'build',
    config: () => ({ build: { watch: { exclude: ['**'] } } }),
  };
  const { server, url } = await startDevServer(root, [silent]);
  servers.push(server);
  const first = await snapshot(url);

  write(path.join(root, 'src/helper.ts'), helper('second'));
  await eventually(
    'the page of the save',
    async () => snapshot(url),
    (value) => value.pageVersion !== first.pageVersion,
  );
  assert.ok((await (await page(url)).text()).includes('second'));
});

test('a file written while the page build ran is built again, whatever the watcher says', async () => {
  const root = project();
  const file = path.join(root, 'src/helper.ts');
  let written = false;
  // The write comes from inside the first build, after the build read the file, as a save does when it lands in the middle of a build: the watcher says nothing, and the file keeps its size.
  const during: Plugin = {
    name: 'write-during-build',
    apply: 'build',
    transform(_code, id) {
      if (!written && id.replaceAll('\\', '/').endsWith('/src/helper.ts')) {
        written = true;
        write(file, helper('third'));
      }
    },
  };
  const silent: Plugin = {
    name: 'silent-watcher',
    apply: 'build',
    config: () => ({ build: { watch: { exclude: ['**'] } } }),
  };
  const { server, url } = await startDevServer(root, [silent, during]);
  servers.push(server);

  await eventually(
    'the page of the write',
    async () => (await page(url)).text(),
    (text) => text.includes('third'),
  );
});

test('a compile that failed is compiled again when a file it never read is fixed and the watcher does not say it', async () => {
  const root = project();
  write(path.join(root, 'src/helper.ts'), 'export const helper = (): string => 1;\n');
  // A dev server with no watcher at all, and a compile that stops at a type error of the project before it has listed the files it reads.
  const { server, url } = await startDevServer(root, [], { watch: null });
  servers.push(server);
  const failed = await snapshot(url);
  assert.match(
    await refusalOf(await page(url)),
    /^The extension files failed to build: .*helper\.ts/,
  );

  write(path.join(root, 'src/helper.ts'), helper('fixed'));
  await eventually(
    'the compile after the fix',
    async () => snapshot(url),
    (value) => value.pageVersion !== failed.pageVersion,
  );
  assert.equal((await page(url)).status, 200);
});

test('a project that gets its extension descriptor later is compiled then', async () => {
  const root = project({ extension: false });
  const { url } = await serve(root);
  assert.deepEqual((await snapshot(url)).assets, {});

  write(path.join(root, 'src/extension.ts'), descriptor('dev'));
  const compiled = await eventually(
    'the compile of the new descriptor',
    async () => snapshot(url),
    (value) => Object.keys(value.assets).length > 0,
  );
  assert.deepEqual(Object.keys(compiled.assets), ['extensions.v2.json']);
});

test('an edit of a file the compile read is seen when the watcher does not say it', async () => {
  const root = project();
  // A dev server with no watcher at all: the one the compile asks for edits never speaks, as it does not when two saves are within 50 ms of each other.
  const { server, url } = await startDevServer(root, [], { watch: null });
  servers.push(server);
  const first = await snapshot(url);

  write(path.join(root, '../plugin.yaml'), 'id: renamed\nname: Dev\n');
  write(path.join(root, 'src/extension.ts'), descriptor('renamed'));
  const renamed = await eventually(
    'the extension files of an edit',
    async () => snapshot(url),
    (value) => value.assets['extensions.v2.json'] !== first.assets['extensions.v2.json'],
  );
  assert.match(renamed.assets['extensions.v2.json'] ?? '', /"id":\s*"renamed"/);
});

test('an edit of a file the extension files do not import is not a reason to compile them again', async () => {
  const root = project();
  const { url } = await serve(root);
  const good = await snapshot(url);

  // The compile checks the types of the whole project: this file would fail it, if the edit made it compile again.
  write(path.join(root, 'src/unrelated.ts'), 'export const unrelated: string = 1;\n');
  write(path.join(root, 'src/helper.ts'), helper('second'));
  const edited = await eventually(
    'the page build of the edit behind it',
    async () => snapshot(url),
    (value) => value.pageVersion !== good.pageVersion,
  );
  assert.deepEqual(edited.assets, good.assets);
  assert.equal(
    (await page(url)).status,
    200,
    "the page is not failed by a file that is none of the extension files' business",
  );
});

test('an edit of a file the extension files import is a reason to compile them again, by value or by type', async () => {
  const root = project();
  write(path.join(root, 'src/shape.ts'), 'export type Shape = string;\n');
  write(
    path.join(root, 'src/extension.ts'),
    `import type { Shape } from './shape';\nimport { definePlugin } from '${sdk}';\nexport const unused: Shape = 'x';\nexport default definePlugin({ id: 'dev' });\n`,
  );
  const { url } = await serve(root);
  const good = await snapshot(url);

  // `shape.ts` is only a type: the descriptor imports it and nothing of it is emitted, yet the check of the descriptor depends on it.
  write(path.join(root, 'src/shape.ts'), 'export type Shape = number;\n');
  await eventually(
    'the failed compile',
    async () => snapshot(url),
    (value) => value.pageVersion !== good.pageVersion,
  );
  assert.match(
    await refusalOf(await page(url)),
    /^The extension files failed to build: .*extension\.ts/,
  );
});

/** The files of a project as they are when it was written a while ago: a file written a moment before a compile began is read again by the next one (the rule under test below), which a project that was only just written would say of every file. */
function age(root: string): void {
  const past = new Date(Date.now() - 60_000);
  for (const name of [
    '../plugin.yaml',
    'package.json',
    'tsconfig.json',
    'src/extension.ts',
    'src/entry.ts',
    'src/helper.ts',
  ]) {
    const file = path.join(root, name);
    if (existsSync(file)) {
      utimesSync(file, past, past);
    }
  }
}

/** A compile ends by handing the files it read to the server's watcher: the number of those hand-overs is the number of compiles. */
function countCompiles(server: ViteDevServer): () => number {
  let compiles = 0;
  const add = server.watcher.add.bind(server.watcher);
  server.watcher.add = (paths) => {
    if ([paths].flat().some((file) => file.replaceAll('\\', '/').endsWith('/src/extension.ts'))) {
      compiles += 1;
    }

    return add(paths);
  };
  return () => compiles;
}

test('a file written while the extension files were compiled is read again by the next compile', async () => {
  const root = project();
  age(root);
  const read = ts.sys.readFile;
  let written = false;
  // The write comes from inside the first compile, after it read the file, and there is no watcher: only the compile's own look at the files can tell.
  ts.sys.readFile = (name, encoding) => {
    const text = read(name, encoding);
    if (!written && name.replaceAll('\\', '/').endsWith('/src/extension.ts')) {
      written = true;
      write(path.join(root, 'src/extension.ts'), descriptor('dvx'));
    }

    return text;
  };
  try {
    const { server, url } = await startDevServer(root, [], { watch: null });
    servers.push(server);
    const compiles = countCompiles(server);
    await snapshot(url);
    await snapshot(url);
    await snapshot(url);
    // The compile that the write fell in, and the one that read the file after it: no third.
    assert.equal(compiles(), 2);
  } finally {
    ts.sys.readFile = read;
  }
});

test('a file dated ahead of the clock is built once and compiled once: it was not written while either ran', async () => {
  const root = project();
  age(root);
  const ahead = new Date(Date.now() + 3_600_000);
  for (const name of ['helper.ts', 'extension.ts']) {
    utimesSync(path.join(root, 'src', name), ahead, ahead);
  }

  let builds = 0;
  const count: Plugin = {
    name: 'count-builds',
    apply: 'build',
    buildStart() {
      builds += 1;
    },
  };
  // No watcher on the server: the file system's watcher reports the dating of a file made just before it started as a change, which is not what is under test.
  const { server, url } = await startDevServer(root, [count], { watch: null });
  servers.push(server);
  const compiles = countCompiles(server);
  await snapshot(url);
  // The page is asked for, as the host asks, for longer than the page build's watcher has to start a build. The grace is the real clock's, so no fake time reaches what is observed.
  for (let asked = 0; asked < 30; asked += 1) {
    await snapshot(url);
    await new Promise((resolve) => setTimeout(resolve, 100));
  }

  assert.deepEqual({ builds, compiles: compiles() }, { builds: 1, compiles: 1 });
});

test('an edit of a declaration file of the project is a reason to compile again: what it declares is in the check of every file', async () => {
  const root = project();
  write(path.join(root, 'src/env.d.ts'), 'declare const BUILD: string;\n');
  write(path.join(root, 'src/other.ts'), 'export const build: string = BUILD;\n');
  const { server, url } = await startDevServer(root);
  servers.push(server);
  const good = await snapshot(url);

  // `env.d.ts` is imported by nothing and `other.ts` by none of the extension files: only the declaration file's own edit can change the check.
  write(path.join(root, 'src/env.d.ts'), 'declare const OTHER: string;\n');
  await eventually(
    'the failed compile',
    async () => snapshot(url),
    (value) => value.pageVersion !== good.pageVersion,
  );
  assert.match(await refusalOf(await page(url)), /^The extension files failed to build: .*BUILD/);
});

test("the cache directory the workspace names is the dev server's, unless the project names one", async () => {
  const named = path.join(base, 'vite cache');
  const own = path.join(base, 'own cache');
  const previous = process.env.OMNIVIEW_VITE_CACHE_DIRECTORY;
  process.env.OMNIVIEW_VITE_CACHE_DIRECTORY = named;
  try {
    const plain = await startDevServer(project());
    servers.push(plain.server);
    const chosen = await startDevServer(project(), [
      { name: 'own-cache', config: () => ({ cacheDir: own }) },
    ]);
    servers.push(chosen.server);
    assert.equal(plain.server.config.cacheDir, named);
    assert.equal(chosen.server.config.cacheDir, own);
  } finally {
    if (previous === undefined) {
      delete process.env.OMNIVIEW_VITE_CACHE_DIRECTORY;
    } else {
      process.env.OMNIVIEW_VITE_CACHE_DIRECTORY = previous;
    }
  }
});

test('a plugin.yaml that cannot be read is compiled again when it is corrected, with no other edit', async () => {
  const root = project();
  const { url } = await serve(root);
  const good = await snapshot(url);
  write(path.join(root, '../plugin.yaml'), 'id: [\n');
  write(path.join(root, 'src/extension.ts'), descriptor('renamed'));
  // Each look compiles what was edited: a few of them, so that the broken file has been read.
  const until = Date.now() + 1_500;
  await eventually(
    'the compile of the broken file',
    async () => snapshot(url),
    () => Date.now() > until,
  );
  write(path.join(root, '../plugin.yaml'), 'id: renamed\nname: Dev\n');
  await eventually(
    'the compile after the fix',
    async () => snapshot(url),
    (value) => value.assets['extensions.v2.json'] !== good.assets['extensions.v2.json'],
  );
});
