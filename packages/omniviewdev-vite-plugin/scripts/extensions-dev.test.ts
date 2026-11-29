import assert from 'node:assert/strict';
import { execFile, execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import http from 'node:http';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, before, test } from 'node:test';
import { build, createServer, type Plugin, type ViteDevServer } from 'vite';
import { omniviewExtensionsV1 } from '../src/index';
import { hostAllowed } from '../src/extensions/dev';
import { startDevServer } from './fixtures/dev-server';

const sdk = '@omniviewdev/runtime/ui/extensions/v1';
const require = createRequire(import.meta.url);
const base = mkdtempSync(path.join(tmpdir(), 'omniview dev extensions '));
const modules = path.join(base, 'node_modules');
const write = (file: string, text: string) => { mkdirSync(path.dirname(file), { recursive: true }); writeFileSync(file, text); };

before(() => {
  // The real tarball of the runtime, as a plugin installs it: the descriptor is checked against its declarations.
  const runtime = path.resolve(import.meta.dirname, '../../omniviewdev-runtime');
  const packed: Array<{ filename: string }> = JSON.parse(execFileSync('npm', ['pack', '--ignore-scripts', '--json', '--pack-destination', base], { cwd: runtime, encoding: 'utf8' }));
  const target = path.join(modules, '@omniviewdev/runtime');
  mkdirSync(target, { recursive: true });
  execFileSync('tar', ['-xzf', path.join(base, packed[0].filename), '-C', target, '--strip-components=1']);
  for (const name of ['react', '@types/react']) {
    const link = path.join(modules, name);
    mkdirSync(path.dirname(link), { recursive: true });
    symlinkSync(path.dirname(require.resolve(`${name}/package.json`)), link, 'dir');
  }
});

const servers: ViteDevServer[] = [];
after(async () => {
  await Promise.all(servers.map(async server => server.close()));
  rmSync(base, { recursive: true, force: true });
});

const descriptor = (id: string) => `import { definePlugin } from '${sdk}';\nexport default definePlugin({ id: '${id}' });\n`;
const helper = (text: string) => `export const helper = (): string => '${text}';\n`;

/** A plugin's `ui/` project: a page (`src/entry.ts` and a helper), and an extension descriptor unless it is a page only. */
function project(options: { extension?: boolean; page?: boolean } = {}): string {
  const { extension = true, page = true } = options;
  const root = path.join(mkdtempSync(path.join(base, 'project ')), 'ui');
  write(path.join(root, '../plugin.yaml'), 'id: dev\nname: Dev\n');
  const runtime: { version: string } = JSON.parse(readFileSync(path.join(modules, '@omniviewdev/runtime/package.json'), 'utf8'));
  write(path.join(root, 'package.json'), JSON.stringify({ private: true, type: 'module', dependencies: { '@omniviewdev/runtime': runtime.version } }));
  write(path.join(root, 'tsconfig.json'), JSON.stringify({ compilerOptions: { strict: true, exactOptionalPropertyTypes: true, noEmit: true,
    skipLibCheck: true, target: 'ES2022', module: 'ESNext', moduleResolution: 'Bundler', jsx: 'react-jsx', types: [] }, include: ['src'] }));
  if (extension) {
    write(path.join(root, 'src/extension.ts'), descriptor('dev'));
  }

  if (page) {
    write(path.join(root, 'src/entry.ts'), `import { helper } from './helper';\nexport const contributionV1 = { name: helper() };\n`);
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
  assert.ok(typeof value === 'object' && value !== null && 'page' in value && 'pageVersion' in value && 'assets' in value);
  const { page, pageVersion, assets } = value;
  assert.ok(typeof page === 'boolean' && typeof pageVersion === 'string' && typeof assets === 'object' && assets !== null);
  const files: Record<string, string> = {};
  for (const [name, text] of Object.entries(assets)) {
    assert.ok(typeof text === 'string', name);
    files[name] = text;
  }

  return { page, pageVersion, assets: files };
}

const snapshot = async (url: string): Promise<Snapshot> => readSnapshot(await (await fetch(`${url}/__omniview/extensions/v1`)).json());
const page = async (url: string, file = 'assets/entry.js') => fetch(`${url}/__omniview/page/v1/${file}`);

async function refusalOf(response: Response): Promise<string> {
  const body: unknown = await response.json();
  assert.ok(typeof body === 'object' && body !== null && 'error' in body && typeof body.error === 'string');
  return body.error;
}

/**
 * Waits for what an edit is to cause. The dev server has nothing to await for it: the host polls this answer, and a real file watcher reports an edit when it
 * does, so the test polls the same way. The bound is a failure, never a pause.
 */
async function eventually<T>(what: string, read: () => Promise<T>, done: (value: T) => boolean): Promise<T> {
  const deadline = Date.now() + 20_000;
  for (;;) {
    const value = await read();
    if (done(value)) {
      return value;
    }

    assert.ok(Date.now() < deadline, `timed out waiting for ${what}`);
    await new Promise(resolve => setTimeout(resolve, 25));
  }
}

test('the dev server answers the extension files the build writes, and the page the build emits', async () => {
  const root = project();
  const { url } = await serve(root);
  const answer = await snapshot(url);
  assert.equal(answer.page, true);
  assert.match(answer.pageVersion, /^[0-9a-f]{16}$/);
  assert.deepEqual(Object.keys(answer.assets), ['extensions.v1.json']);

  await build({ root, configFile: false, publicDir: false, logLevel: 'silent', plugins: [omniviewExtensionsV1()],
    build: { emptyOutDir: false, outDir: 'package-output', minify: false, reportCompressedSize: false, rollupOptions: {
      input: path.join(root, 'src/entry.ts'), preserveEntrySignatures: 'exports-only', output: { format: 'system', entryFileNames: 'assets/entry.js' } } } });
  assert.equal(answer.assets['extensions.v1.json'], readFileSync(path.join(root, 'package-output/assets/extensions.v1.json'), 'utf8'), 'one compiler: the same bytes');

  const entry = await page(url);
  assert.equal(entry.status, 200);
  assert.equal(entry.headers.get('content-type'), 'application/javascript');
  assert.equal(entry.headers.get('cache-control'), 'no-store');
  assert.equal(entry.headers.get('x-content-type-options'), 'nosniff', 'a page is never sniffed into another type');
  const code = await entry.text();
  assert.match(code, /^System\.register\(/, 'the page is the one the build emits');
  assert.ok(code.includes('first'));
  assert.equal((await page(url, 'assets/missing.js')).status, 404);
  assert.equal((await page(url, '../../package.json')).status, 404, 'a name is looked up, never opened');
  assert.equal((await page(url, 'assets/extensions.v1.json')).status, 404, 'the page build emits the page and nothing of the extension package');
  assert.equal(existsSync(path.join(root, 'dist')), false, 'nothing is written into the project');
  assert.deepEqual(leftovers(), [], 'nor anywhere else');
});

test('an edit is a new version of the answer, and the same content is the same version', async () => {
  const root = project();
  const { url } = await serve(root);
  const first = await snapshot(url);
  assert.ok((await (await page(url)).text()).includes('first'));

  write(path.join(root, 'src/helper.ts'), helper('second'));
  const edited = await eventually('the page build of an edit', async () => snapshot(url), value => value.pageVersion !== first.pageVersion);
  assert.deepEqual(edited.assets, first.assets, 'an edit of the page does not change the extension files');
  assert.ok((await (await page(url)).text()).includes('second'), 'and the page served is the new one');

  // A version is the content: another edit is another version, and the first content again is the first version again.
  write(path.join(root, 'src/helper.ts'), helper('third'));
  await eventually('the page build of another edit', async () => snapshot(url), value => value.pageVersion !== edited.pageVersion);
  write(path.join(root, 'src/helper.ts'), helper('second'));
  await eventually('the same content to be the same version', async () => snapshot(url), value => value.pageVersion === edited.pageVersion);

  // The plugin's own id and the id its descriptor declares are one edit: the compile of the extension files follows it.
  write(path.join(root, '../plugin.yaml'), 'id: renamed\nname: Dev\n');
  write(path.join(root, 'src/extension.ts'), descriptor('renamed'));
  const renamed = await eventually('the extension files of an edit', async () => snapshot(url), value => value.assets['extensions.v1.json'] !== first.assets['extensions.v1.json']);
  assert.match(renamed.assets['extensions.v1.json'] ?? '', /"id":\s*"renamed"/);
  assert.equal(renamed.pageVersion, edited.pageVersion, 'and not the page');
});

test('a failed build of the page is the answer, with its message, until the next good one', async () => {
  const root = project();
  const { url } = await serve(root);
  const good = await snapshot(url);

  write(path.join(root, 'src/helper.ts'), 'export const helper = (): string => {\n');
  const failed = await eventually('the failed build', async () => snapshot(url), value => value.pageVersion !== good.pageVersion);
  assert.deepEqual(failed.assets, good.assets, 'the extension files are not the page build\'s business');
  // Both the page build and the compile of the extension files fail for this edit, and a request names the one it finds first: the page's sentence is the one that stays.
  const error = await eventually('the failure of the page build', async () => {
    const refusal = await page(url);
    return refusal.status === 500 ? refusalOf(refusal) : '';
  }, text => text.startsWith('The page failed to build: '));
  assert.match(error, /^The page failed to build: [^[].*helper\.ts/, 'it says what failed and where, without the plugin that raised it');
  assert.ok(error.length < 2100 && !error.includes('\n'), 'one bounded line');

  write(path.join(root, 'src/helper.ts'), helper('fixed'));
  const fixed = await eventually('the next good build', async () => snapshot(url), value => value.pageVersion !== failed.pageVersion);
  assert.notEqual(fixed.pageVersion, good.pageVersion);
  // The compile of the extension files follows the same edit through another watcher: the page is served once it has too.
  const entry = await eventually('the page again', async () => page(url), response => response.status === 200);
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
  assert.ok(good.assets['extensions.v1.json']);

  // The build checks the types of the whole project, and esbuild does not: this edit fails the compile and not the page.
  write(path.join(root, 'src/helper.ts'), 'export const helper = (): string => 1;\n');
  write(path.join(root, '../plugin.yaml'), 'id: other\nname: Dev\n');
  write(path.join(root, 'src/extension.ts'), descriptor('other'));
  await eventually('the page of that edit', async () => snapshot(url), value => value.pageVersion !== good.pageVersion);
  assert.equal((await snapshot(url)).assets['extensions.v1.json'], good.assets['extensions.v1.json'], 'the last good manifest stands');

  // The fix is an edit of a file the failed compile never got to read: it stopped at the type error, before it had listed the project's files.
  write(path.join(root, 'src/helper.ts'), helper('fixed'));
  const fixed = await eventually('the compile after the fix', async () => snapshot(url), value => value.assets['extensions.v1.json'] !== good.assets['extensions.v1.json']);
  assert.match(fixed.assets['extensions.v1.json'] ?? '', /"id":\s*"other"/);
});

test('a project without extension files has a page and no assets; one without a page has assets and no page', async () => {
  const pageOnly = await serve(project({ extension: false }));
  const answer = await snapshot(pageOnly.url);
  assert.deepEqual({ page: answer.page, assets: answer.assets }, { page: true, assets: {} });
  assert.equal((await page(pageOnly.url)).status, 200);

  const routeLess = await serve(project({ page: false }));
  const none = await snapshot(routeLess.url);
  assert.deepEqual({ page: none.page, pageVersion: none.pageVersion, assets: Object.keys(none.assets) }, { page: false, pageVersion: '', assets: ['extensions.v1.json'] });
  assert.equal((await page(routeLess.url)).status, 404);
});

test('only the host\'s window can read it, and only under a name that is the machine\'s own', async () => {
  const { url } = await serve(project());
  const ask = async (headers: Record<string, string>, method = 'GET') => new Promise<{ status: number | undefined; allow: string | string[] | undefined; vary: string | string[] | undefined }>((resolve, reject) => {
    const target = new URL(`${url}/__omniview/extensions/v1`);
    http.request({ host: target.hostname, port: target.port, path: target.pathname, method, headers }, response => {
      response.resume();
      resolve({ status: response.statusCode, allow: response.headers['access-control-allow-origin'], vary: response.headers.vary });
    }).on('error', reject).end();
  });
  for (const origin of ['http://localhost:9245', 'http://127.0.0.1:34115', 'wails://localhost', 'http://wails.localhost']) {
    assert.deepEqual(await ask({ origin }), { status: 200, allow: origin, vary: 'Origin' }, origin);
  }

  for (const origin of ['https://evil.example', 'http://localhost.evil.example', 'http://127.0.0.1.evil.example:80', 'null']) {
    assert.equal((await ask({ origin })).allow, undefined, origin);
  }

  assert.equal((await ask({ host: 'evil.example' })).status, 403, 'a page on another name is refused');
  assert.equal((await ask({}, 'POST')).status, 405);
  assert.equal((await ask({ origin: 'wails://localhost' })).vary, 'Origin', 'an answer that depends on the origin says so to caches');
});

test('closing the dev server leaves no page build, no watcher and no timer behind', async () => {
  // A process that still holds one of them does not exit: this one must, by itself, once its server is closed.
  const output = await new Promise<string>((resolve, reject) => {
    execFile(process.execPath, [require.resolve('tsx/cli'), path.join(import.meta.dirname, 'fixtures/dev-server-exit.mts'), project()], { timeout: 60_000 }, (error, stdout) => {
      if (error === null) {
        resolve(stdout);
      } else {
        reject(error);
      }
    });
  });
  assert.equal(output.trim(), 'closed');
});

/** What a page build left in the temporary directory: the files of its directories. It writes nothing, whatever its outDir says. */
function leftovers(): string[] {
  return readdirSync(tmpdir()).filter(name => name.startsWith('omniview-dev-page-')).flatMap(name => readdirSync(path.join(tmpdir(), name), { recursive: true }).map(String));
}

test('a page with no first build yet is no answer: the host asks again, and the first answer carries the build', async () => {
  const root = project();
  const gate = Promise.withResolvers<void>();
  const slow: Plugin = { name: 'slow-first-build', apply: 'build', buildStart: async () => gate.promise };
  const { server, url } = await startDevServer(root, [slow]);
  servers.push(server);
  const early = await fetch(`${url}/__omniview/extensions/v1`);
  assert.equal(early.status, 503, 'a version that stands for "not built yet" would be replaced by the first generation, and the window would load the page twice');
  gate.resolve();
  const answered = await eventually('the first build', async () => fetch(`${url}/__omniview/extensions/v1`), response => response.status === 200);
  assert.match(readSnapshot(await answered.json()).pageVersion, /^[0-9a-f]{16}$/);
});

test('extension files that do not compile are a failure of the page, with the compile\'s message, until the next good compile', async () => {
  const root = project();
  const { url } = await serve(root);
  const good = await snapshot(url);
  assert.equal((await page(url)).status, 200);

  // esbuild accepts a type error: the page builds, and the compile of the extension files, which checks the project, does not.
  write(path.join(root, 'src/helper.ts'), 'export const helper = (): string => 1;\n');
  // The page builds at once, and the compile of the extension files follows the same edit through another watcher: the failure is what the page then says.
  const error = await eventually('the failed compile', async () => {
    const refusal = await page(url);
    return refusal.status === 500 ? refusalOf(refusal) : '';
  }, text => text.startsWith('The extension files failed to build: '));
  assert.match(error, /^The extension files failed to build: .*helper\.ts/);
  assert.ok(error.length < 2100 && !error.includes('\n'), 'one bounded line');
  const failed = await snapshot(url);
  assert.deepEqual(failed.assets, good.assets, 'the last good files stand');

  write(path.join(root, 'src/helper.ts'), helper('fixed'));
  await eventually('the compile after the fix', async () => snapshot(url), value => value.pageVersion !== failed.pageVersion);
  await eventually('the page again', async () => page(url), response => response.status === 200);
});

test('the preset configures builds and leaves the configuration of a dev server as the project wrote it', async () => {
  const root = project();
  const server = await createServer({ root, configFile: false, publicDir: false, logLevel: 'silent', appType: 'custom', plugins: [omniviewExtensionsV1()], server: { host: '127.0.0.1', port: 0 } });
  servers.push(server);
  assert.equal(server.config.build.rollupOptions.input, undefined, 'no page entry is chosen for the dev server');
  assert.equal(server.config.build.rollupOptions.output, undefined, 'and no output format');
});

test('the host rule is Vite\'s own: the machine\'s names and addresses, and what the project allows', () => {
  const server = (allowedHosts: true | string[] | undefined) => ({ config: { server: { allowedHosts } } }) as unknown as ViteDevServer;
  const allowed = (host: string, allowedHosts?: true | string[]) => hostAllowed(server(allowedHosts), { headers: { host } });
  for (const host of ['localhost:9245', 'app.localhost', '127.0.0.1:15173', '[::1]:15173', '10.0.0.7']) {
    assert.equal(allowed(host), true, host);
  }

  assert.equal(allowed('evil.example'), false, 'a page on another name cannot read it');
  assert.equal(allowed('evil.example:80'), false);
  assert.equal(allowed('plugin.dev.example', ['plugin.dev.example']), true, 'a name the project allows');
  assert.equal(allowed('a.dev.example', ['.dev.example']), true, 'and a domain it allows');
  assert.equal(allowed('dev.example', ['.dev.example']), false, 'a domain is not its parent');
  assert.equal(allowed('evil.example', ['plugin.dev.example']), false);
  assert.equal(allowed('evil.example', true), true, 'and every name when it allows every name');
});

test('a project that lets every origin read its dev server still has the window\'s origin answered, and the answer says it depends on it', async () => {
  // The Kubernetes plugin's own configuration: Vite answers `*`, and the preset's answer for the window is the window's origin.
  const { server, url } = await startDevServer(project(), [], { cors: true });
  servers.push(server);
  const target = new URL(`${url}/__omniview/extensions/v1`);
  const headers = await new Promise<http.IncomingHttpHeaders>((resolve, reject) => {
    http.request({ host: target.hostname, port: target.port, path: target.pathname, headers: { origin: 'wails://localhost' } }, response => {
      response.resume();
      resolve(response.headers);
    }).on('error', reject).end();
  });
  assert.equal(headers['access-control-allow-origin'], 'wails://localhost');
  assert.equal(headers.vary, 'Origin');
});
