import { createHash, randomUUID } from 'node:crypto';
import { existsSync, realpathSync, rmSync } from 'node:fs';
import type { IncomingMessage, ServerResponse } from 'node:http';
import net from 'node:net';
import { tmpdir } from 'node:os';
import path from 'node:path';
import type { OutputBundle, RollupError, RollupWatcher } from 'rollup';
import type { Plugin, ViteDevServer } from 'vite';
import { inside } from './data';

/** The name of the plugin that tells the Omniview preset it runs inside the dev server's own page build. */
export const devPageBuildMarker = 'omniview-dev-page-build';

const PREFIX = '/__omniview';
const SNAPSHOT = '/extensions/v1';
const PAGE = '/page/v1/';
/** How long the first answer of the dev server waits for the first build of the page: a page that builds in time is in the first snapshot, as it is. */
const FIRST_BUILD_WAIT_MS = 1500;
/** How long a request for the page itself waits for the first build, which is the cold start of the project. */
const PAGE_WAIT_MS = 60_000;
/** What the window may be told of a failed build: a message, never the whole log. */
const ERROR_LIMIT = 2000;
const WINDOW_ORIGIN = /^(?:https?:\/\/(?:[^/:]+\.)?localhost(?::\d+)?|https?:\/\/127\.0\.0\.1(?::\d+)?|https?:\/\/\[::1\](?::\d+)?|wails:\/\/localhost)$/;
const ASSETS = ['extensions.v1.json', 'extensions.js', 'views.js'] as const;
const ANSI = /\u001B\[[0-9;]*[A-Za-z]/g;

type PageState =
  | { readonly status: 'building' }
  | { readonly status: 'ready'; readonly version: string; readonly files: ReadonlyMap<string, Buffer> }
  | { readonly status: 'error'; readonly version: string; readonly message: string };

const sha = (...parts: Array<string | Uint8Array>): string => {
  const hash = createHash('sha256');
  for (const part of parts) {
    hash.update(part);
    hash.update('\0');
  }

  return hash.digest('hex').slice(0, 16);
};

/** One bounded line for a person: the first line of a message, without the plugin that raised it and the project's own directory. */
function oneLine(message: string, root: string): string {
  const first = (message.replace(ANSI, '').split('\n')[0] ?? '').replace(/^\[[^\]]+\]\s*/, '').split(`${root}${path.sep}`).join('');
  return first.length > ERROR_LIMIT ? `${first.slice(0, ERROR_LIMIT)}…` : first;
}

function describeError(error: RollupError, root: string): string {
  const where = error.loc?.file ?? error.id;
  const place = where ? ` (${path.relative(root, where)}${error.loc ? `:${error.loc.line}:${error.loc.column}` : ''})` : '';
  const text = `${oneLine(error.message, root)}${place}`;
  return text.length > ERROR_LIMIT ? `${text.slice(0, ERROR_LIMIT)}…` : text;
}

/**
 * The page of a project as its production build would emit it (the same config, the same plugins, `System.register`), built in watch mode inside the dev
 * server and kept in memory: the host imports it through the loader it loads an installed bundle with, so a plugin in development meets the same shared names,
 * the same refusal of other imports and the same stylesheet as one that is installed. A failed build is a state of its own, with its message.
 */
class PageBuild {
  private watcher: RollupWatcher | undefined;
  private started: Promise<void> | undefined;
  private state: PageState = { status: 'building' };
  private captured: Map<string, Buffer> | undefined;
  private settle: (() => void) | undefined;
  // `new Promise`, not `Promise.withResolvers`: this package's lib is ES2023 and a plugin's own Node may be older than 22.
  private readonly settled = new Promise<void>(resolve => {
    this.settle = resolve;
  });
  private readonly outDir = path.join(tmpdir(), `omniview-dev-page-${randomUUID()}`);
  private closed = false;

  constructor(private readonly server: ViteDevServer, private readonly root: string) {}

  start(): void {
    this.started ??= this.run().catch((error: unknown) => {
      this.publish({ status: 'error', version: sha('error', String(error)), message: error instanceof Error ? error.message : String(error) });
    });
  }

  current(): PageState {
    return this.state;
  }

  /** Resolves true once the first build has ended, and false if it has not within `ms`. */
  async firstResult(ms: number): Promise<boolean> {
    this.start();
    let timer: NodeJS.Timeout | undefined;
    const expired = new Promise<false>(resolve => {
      timer = setTimeout(() => {
        resolve(false);
      }, ms);
    });
    try {
      return await Promise.race([this.settled.then(() => true as const), expired]);
    } finally {
      clearTimeout(timer);
    }
  }

  async stop(): Promise<void> {
    this.closed = true;
    await this.started;
    await this.watcher?.close();
    this.watcher = undefined;
    rmSync(this.outDir, { recursive: true, force: true });
  }

  private publish(next: PageState): void {
    if (this.closed) {
      return;
    }

    const failure = next.status === 'error' ? next.message : undefined;
    if (failure !== undefined && (this.state.status !== 'error' || this.state.message !== failure)) {
      this.server.config.logger.error(`[omniview] the page failed to build: ${failure}`, { timestamp: true });
    }

    this.state = next;
    this.settle?.();
  }

  private async run(): Promise<void> {
    // Dynamic: a plugin whose config is CommonJS reaches this package through `require`, and a static `require('vite')` is Vite's deprecated CommonJS API.
    const { build } = await import('vite');
    const config = this.server.config;
    // Whatever the build writes is taken here and never reaches a directory: nothing of the project's own `dist` is touched, whatever its outDir says.
    const capture: Plugin = {
      name: devPageBuildMarker,
      enforce: 'post',
      generateBundle: {
        order: 'post',
        handler: (_options, bundle: OutputBundle) => {
          const files = new Map<string, Buffer>();
          for (const [name, item] of Object.entries(bundle)) {
            files.set(name, Buffer.from(item.type === 'chunk' ? item.code : item.source));
            Reflect.deleteProperty(bundle, name);
          }

          this.captured = files;
        },
      },
    };
    const result = await build({
      ...config.inlineConfig,
      root: config.root,
      mode: config.mode,
      configFile: config.configFile ?? false,
      logLevel: 'silent',
      plugins: [...(config.inlineConfig.plugins ?? []), capture],
      build: {
        ...config.inlineConfig.build,
        outDir: this.outDir,
        emptyOutDir: true,
        minify: false,
        sourcemap: 'inline',
        reportCompressedSize: false,
        watch: {},
      },
    });
    const watcher = result as RollupWatcher;
    if (this.closed) {
      await watcher.close();
      return;
    }

    this.watcher = watcher;
    watcher.on('event', event => {
      if (event.code === 'BUNDLE_END' && this.captured) {
        const files = this.captured;
        const version = sha(...[...files].sort(([a], [b]) => (a < b ? -1 : 1)).flatMap(([name, bytes]) => [name, bytes]));
        this.publish({ status: 'ready', version, files });
      } else if (event.code === 'ERROR') {
        const message = describeError(event.error, this.root);
        this.publish({ status: 'error', version: sha('error', message), message });
      }
    });
  }
}

/** The extension files of the project, compiled by the compiler the build uses and kept until a file it read changes. */
class ExtensionCompile {
  private compiled: Promise<Record<string, string>> | undefined;
  private watched = new Set<string>();
  private failed = false;
  private good: Record<string, string> = {};
  private reported = '';
  private error: string | undefined;

  constructor(private readonly server: ViteDevServer, private readonly root: string) {
    server.watcher.on('all', (_event, file) => {
      if (this.compiled !== undefined && this.invalidates(path.resolve(file))) {
        this.compiled = undefined;
      }
    });
  }

  assets(): Promise<Record<string, string>> {
    return (this.compiled ??= this.run());
  }

  /** Why the last compile failed, in one line, or nothing when it did not: read after `assets()`. */
  failure(): string | undefined {
    return this.error;
  }

  /** The files the last compile read, and, after a failed one (which stopped before it had read them all), the project's sources and its configuration. */
  private invalidates(file: string): boolean {
    if (this.watched.has(file)) {
      return true;
    }

    return this.failed && inside(this.root, file) && !file.split(path.sep).includes('node_modules') &&
      (/\.(?:[cm]?[jt]sx?|json)$/.test(file) || path.basename(file) === 'plugin.yaml');
  }

  private async run(): Promise<Record<string, string>> {
    const descriptor = path.join(this.root, 'src/extension.ts');
    if (!existsSync(descriptor)) {
      this.good = {};
      this.failed = false;
      this.error = undefined;
      return this.good;
    }

    const watched = new Set<string>();
    try {
      // Loading the compiler here keeps a dev server of a project without extensions off the TypeScript and Rollup graph.
      const { prepareExtensions } = await import('./build');
      // Role modules are what an installed package ships: the host links them for no development renderer, so they carry the production JSX runtime.
      const files = await prepareExtensions(this.root, descriptor, false, file => {
        watched.add(path.resolve(file));
      });
      this.good = Object.fromEntries(ASSETS.filter(name => files.has(name)).map(name => [name, files.get(name) ?? '']));
      this.failed = false;
      this.reported = '';
      this.error = undefined;
    } catch (error) {
      // The last good files stand: a source that does not compile yet does not take its contributions away.
      this.failed = true;
      const message = error instanceof Error ? error.message : String(error);
      this.error = oneLine(message, this.root);
      if (message !== this.reported) {
        this.reported = message;
        this.server.config.logger.error(`[omniview] the extension files failed to build, and the last good ones are kept: ${message}`, { timestamp: true });
      }
    }

    this.watched = watched;
    this.server.watcher.add([...watched]);
    return this.good;
  }
}

/** Vite's own rule for the Host header of its server, which keeps a page on another name from reading the dev server through DNS rebinding. */
export function hostAllowed(server: ViteDevServer, request: Pick<IncomingMessage, 'headers'>): boolean {
  const header = request.headers.host ?? '';
  const host = header.startsWith('[') ? header.slice(1, header.indexOf(']')) : header.replace(/:\d+$/, '');
  if (host === 'localhost' || host.endsWith('.localhost') || net.isIP(host) !== 0) {
    return true;
  }

  const { allowedHosts } = server.config.server;
  return allowedHosts === true || (Array.isArray(allowedHosts) && allowedHosts.some(allowed => allowed === host || (allowed.startsWith('.') && host.endsWith(allowed))));
}

function send(response: ServerResponse, request: IncomingMessage, status: number, type: string, body: Uint8Array | string): void {
  const origin = request.headers.origin;
  if (typeof origin === 'string' && WINDOW_ORIGIN.test(origin)) {
    response.setHeader('Access-Control-Allow-Origin', origin);
    response.setHeader('Vary', 'Origin');
  }

  response.statusCode = status;
  response.setHeader('Content-Type', type);
  response.setHeader('Cache-Control', 'no-store');
  response.setHeader('X-Content-Type-Options', 'nosniff');
  response.end(request.method === 'HEAD' ? undefined : body);
}

const TYPES: Readonly<Record<string, string>> = { '.js': 'application/javascript', '.map': 'application/json', '.css': 'text/css' };

/**
 * What a dev server of the Omniview preset answers for the host, under /__omniview:
 *
 * - `GET /extensions/v1`: `{ page, pageVersion, assets }`. `assets` are the extension files compiled by the compiler the build uses (the last good ones while the
 *   source does not compile), `page` says whether the project has a page of its own and `pageVersion` which build of it is served: it changes with every build, so
 *   an edit of the page is a change of this answer as an edit of an extension file is. The host reads it about once a second and gives each version a generation.
 * - `GET /page/v1/<file>`: the page, as the production build emits it: `assets/entry.js` and its chunks. While the build fails, the answer is a 500 with `{ error }`.
 *
 * Both answer a Host header Vite's own rule admits, and a cross-origin read only from the host's window.
 */
export function attachExtensionDevServer(server: ViteDevServer): () => Promise<void> {
  const root = realpathSync(server.config.root);
  const extensions = new ExtensionCompile(server, root);
  const page = new PageBuild(server, root);
  const hasPage = (): boolean => existsSync(path.join(root, 'src/entry.ts'));

  server.middlewares.use(PREFIX, (request, response, next) => {
    const url = new URL(request.url ?? '/', 'http://omniview');
    if (url.pathname !== SNAPSHOT && !url.pathname.startsWith(PAGE)) {
      next();
      return;
    }

    if (request.method !== 'GET' && request.method !== 'HEAD') {
      send(response, request, 405, 'text/plain', 'Method not allowed');
      return;
    }

    if (!hostAllowed(server, request)) {
      send(response, request, 403, 'text/plain', 'Blocked request: this host is not allowed.');
      return;
    }

    void (async () => {
      // The extension files are compiled the first time they are asked for after an edit: what the answer and the page say of them is that one compile.
      const assets = await extensions.assets();
      const failure = extensions.failure();
      if (url.pathname === SNAPSHOT) {
        const withPage = hasPage();
        let pageVersion = '';
        if (withPage) {
          // A page with no result yet is no answer: the host has nothing to publish for it and asks again, so that its first generation is the one the window loads.
          const built = await page.firstResult(FIRST_BUILD_WAIT_MS);
          const state = page.current();
          if (!built || state.status === 'building') {
            send(response, request, 503, 'text/plain', 'The page is still building.');
            return;
          }

          // A failed compile of the extension files is a state of the page, as a failed build of it is: another version, which the window loads and is told the failure on.
          pageVersion = failure === undefined ? state.version : sha(state.version, 'extensions', failure);
        }

        send(response, request, 200, 'application/json', JSON.stringify({ page: withPage, pageVersion, assets }));
        return;
      }

      if (!hasPage() || !(await page.firstResult(PAGE_WAIT_MS))) {
        send(response, request, hasPage() ? 503 : 404, 'text/plain', hasPage() ? 'The page is still building.' : 'This project has no page.');
        return;
      }

      const state = page.current();
      if (state.status === 'error') {
        send(response, request, 500, 'application/json', JSON.stringify({ error: `The page failed to build: ${state.message}` }));
        return;
      }

      if (failure !== undefined) {
        send(response, request, 500, 'application/json', JSON.stringify({ error: `The extension files failed to build: ${failure}` }));
        return;
      }

      const file = state.status === 'ready' ? state.files.get(decodeURIComponent(url.pathname.slice(PAGE.length))) : undefined;
      if (file === undefined) {
        send(response, request, 404, 'text/plain', 'Not found');
        return;
      }

      send(response, request, 200, TYPES[path.extname(url.pathname)] ?? 'application/octet-stream', file);
    })().catch((error: unknown) => {
      send(response, request, 500, 'text/plain', error instanceof Error ? error.message : String(error));
    });
  });

  // Warm both once the server listens, so that the first answer is the cold start of the project and nothing more, and so that
  // compiling does not delay the moment the server is ready.
  const warm = (): void => {
    void extensions.assets();
    if (hasPage()) {
      page.start();
    }
  };
  if (server.httpServer && !server.httpServer.listening) {
    server.httpServer.once('listening', warm);
  } else {
    warm();
  }

  return async () => page.stop();
}
