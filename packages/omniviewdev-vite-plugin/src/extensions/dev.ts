import { createHash, randomUUID } from 'node:crypto';
import { existsSync, readdirSync, realpathSync, rmSync, statSync } from 'node:fs';
import type { IncomingMessage, ServerResponse } from 'node:http';
import { tmpdir } from 'node:os';
import path from 'node:path';
import type { OutputBundle, RollupError, RollupWatcher } from 'rollup';
import type { Plugin, ViteDevServer } from 'vite';
import { inNodeModules, slashed } from '../paths';
import { inside } from './data';

/** The name of the plugin that tells the Omniview preset it runs inside the dev server's own page build. */
export const devPageBuildMarker = 'omniview-dev-page-build';

const PREFIX = '/__omniview';
const SNAPSHOT = '/extensions/v1';
const PAGE = '/page/v1/';
const SOURCE_MAP_PREFIX = 'assets/sourcemap-';
/** How long the first answer of the dev server waits for the first build of the page: a page that builds in time is in the first snapshot, as it is. */
const FIRST_BUILD_WAIT_MS = 1500;
/** How long a request for the page itself waits for the first build, which is the cold start of the project. */
const PAGE_WAIT_MS = 60_000;
/** What the window may be told of a failed build: a message, never the whole log. */
const ERROR_LIMIT = 2000;
const WINDOW_ORIGIN =
  /^(?:https?:\/\/(?:[^/:]+\.)?localhost(?::\d+)?|https?:\/\/127\.0\.0\.1(?::\d+)?|https?:\/\/\[::1\](?::\d+)?|wails:\/\/localhost)$/;
const ASSETS = ['extensions.v2.json', 'extensions.js', 'views.js'] as const;
const ANSI = /\u001B\[[0-9;]*[A-Za-z]/g;
/** The page build reads a file once it has not changed for this long, looked at this often (see `PageBuild`). */
const WRITE_STABLE_MS = 50;
const WRITE_POLL_MS = 10;
/** A file system's clock is not the process's: a file written this soon before a compile began may have been written after it began. */
const WRITE_SLACK_MS = 25;

/**
 * Whether a file was written since `since`: not before it, allowing for a file system whose clock is not the process's, and not later than now. A file dated ahead of the clock was not written while a build or a compile ran, and
 * would otherwise be taken for one that was, at every build and every compile for as long as its date stands.
 */
function writtenSince(saw: { readonly mtimeMs: number } | undefined, since: number): boolean {
  return (
    saw !== undefined &&
    saw.mtimeMs >= since - WRITE_SLACK_MS &&
    saw.mtimeMs <= Date.now() + WRITE_SLACK_MS
  );
}

/** The watcher of the page build has this long to start a build for a file that changed, and then the page is built again from the files. A save makes it start within a tenth of that. */
const WATCHER_GRACE_MS = 1500;

type PageState =
  | { readonly status: 'building' }
  | {
      readonly status: 'ready';
      readonly version: string;
      readonly files: ReadonlyMap<string, Uint8Array>;
    }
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
  const first = (message.replace(ANSI, '').split('\n')[0] ?? '')
    .replace(/^\[[^\]]+\]\s*/, '')
    .split(`${root}${path.sep}`)
    .join('')
    .split(`${slashed(root)}/`)
    .join('');
  return first.length > ERROR_LIMIT ? `${first.slice(0, ERROR_LIMIT)}…` : first;
}

function describeError(error: RollupError, root: string): string {
  const where = error.loc?.file ?? error.id;
  const place = where
    ? ` (${path.relative(root, where)}${error.loc ? `:${error.loc.line}:${error.loc.column}` : ''})`
    : '';
  const text = `${oneLine(error.message, root)}${place}`;
  return text.length > ERROR_LIMIT ? `${text.slice(0, ERROR_LIMIT)}…` : text;
}

/**
 * The page of a project as its own build builds it (the same config and plugins, the `System.register` format), in development mode, in watch mode and inside the dev server, kept in memory: the React plugin
 * emits its development JSX runtime (`react/jsx-dev-runtime`, which the host serves), and the code is not minified. Source maps are served separately so the entry does not carry the original sources.
 * The host imports it through the loader it loads an installed bundle with, so a plugin in development meets the same shared names, import rules and stylesheet. A failed build is a state of its own, with its message.
 */
class PageBuild {
  private watcher: RollupWatcher | undefined;
  private started: Promise<void> | undefined;
  private state: PageState = { status: 'building' };
  private captured: Map<string, Uint8Array> | undefined;
  private sourceMaps:
    | {
        readonly version: string;
        readonly latest: ReadonlyMap<string, Uint8Array>;
        readonly previous: ReadonlyMap<string, Uint8Array> | undefined;
      }
    | undefined;

  private settle: (() => void) | undefined;
  // `new Promise`, not `Promise.withResolvers`: this package's lib is ES2023 and a plugin's own Node may be older than 22.
  private readonly settled = new Promise<void>((resolve) => {
    this.settle = resolve;
  });

  private readonly outDir = path.join(tmpdir(), `omniview-dev-page-${randomUUID()}`);
  private closed = false;
  /** The files the last build read, as they were when it ended, and whether one of them was written while it ran: what tells a save that the file watcher missed. */
  private depends = new Map<string, string | undefined>();
  private touched = false;
  private began = 0;
  private building = true;
  private suspectedSince: number | undefined;
  private restarting = false;

  constructor(
    private readonly server: ViteDevServer,
    private readonly root: string,
  ) {}

  start(): void {
    this.started ??= this.run().catch((error: unknown) => {
      this.building = false;
      this.publish({
        status: 'error',
        version: sha('error', String(error)),
        message: error instanceof Error ? error.message : String(error),
      });
    });
  }

  current(): PageState {
    return this.state;
  }

  sourceMap(name: string): Uint8Array | undefined {
    return this.sourceMaps?.latest.get(name) ?? this.sourceMaps?.previous?.get(name);
  }

  /** Resolves true once the first build has ended, and false if it has not within `ms`. */
  async firstResult(ms: number): Promise<boolean> {
    this.start();
    let timer: NodeJS.Timeout | undefined;
    const expired = new Promise<false>((resolve) => {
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

  /**
   * The file watcher can miss a save: one made before its watches are attached, which takes a moment after the first build, and one that follows another within 50 ms. The files say so: when a file the last build read is no
   * longer as it was, and the watcher has not started a build for it in a good while, the page is built again from the files. Whoever asks for the page asks this first.
   */
  check(): void {
    if (this.closed || this.building || this.restarting || this.depends.size === 0) {
      return;
    }

    if (
      !this.touched &&
      ![...this.depends].some(([file, before]) => stampOf(file)?.stamp !== before)
    ) {
      this.suspectedSince = undefined;
      return;
    }

    this.suspectedSince ??= Date.now();
    if (Date.now() - this.suspectedSince >= WATCHER_GRACE_MS) {
      void this.restart();
    }
  }

  async stop(): Promise<void> {
    this.closed = true;
    await this.started;
    await this.watcher?.close();
    this.watcher = undefined;
    rmSync(this.outDir, { recursive: true, force: true });
  }

  private async restart(): Promise<void> {
    this.restarting = true;
    try {
      const watcher = this.watcher;
      this.watcher = undefined;
      this.started = undefined;
      this.depends = new Map();
      this.suspectedSince = undefined;
      this.building = true;
      await watcher?.close();
      this.start();
    } finally {
      this.restarting = false;
    }
  }

  /**
   * What the build that ended read, as it is now: a file written after this is a change, and so is one written while the build ran. A dependency's files are not looked at: the page is asked for about once a second, and a project
   * reads thousands of them, which a developer does not save (the watcher says when an install changes one).
   */
  private remember(files: readonly string[]): void {
    const seen = new Map(
      files.filter((file) => !inNodeModules(file)).map((file) => [file, stampOf(file)] as const),
    );
    this.depends = new Map([...seen].map(([file, saw]) => [file, saw?.stamp]));
    this.touched = [...seen.values()].some((saw) => writtenSince(saw, this.began));
    this.suspectedSince = undefined;
  }

  private publish(next: PageState): void {
    if (this.closed) {
      return;
    }

    const failure = next.status === 'error' ? next.message : undefined;
    if (
      failure !== undefined &&
      (this.state.status !== 'error' || this.state.message !== failure)
    ) {
      this.server.config.logger.error(`[omniview] the page failed to build: ${failure}`, {
        timestamp: true,
      });
    }

    // Keep maps from the latest two successful versions, even if the current build fails.
    if (next.status === 'ready' && next.version !== this.sourceMaps?.version) {
      const latest = new Map<string, Uint8Array>();
      for (const [name, file] of next.files) {
        if (name.startsWith(SOURCE_MAP_PREFIX) && name.endsWith('.map')) {
          latest.set(name, file);
        }
      }

      this.sourceMaps = { version: next.version, latest, previous: this.sourceMaps?.latest };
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
      outputOptions(options) {
        // A source-only edit can change the map without changing any executable code.
        options.sourcemapFileNames = `${SOURCE_MAP_PREFIX}[name]-[hash:16].map`;
      },
      generateBundle: {
        order: 'post',
        handler: (_options, bundle: OutputBundle) => {
          const files = new Map<string, Uint8Array>();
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
        sourcemap: true,
        reportCompressedSize: false,
        // Rollup's file watcher (chokidar) reports at most one change of a file for each 50 ms and sends no trailing one: a second save that lands while the page is being rebuilt from the first is never reported, and the
        // page stays as the first save left it. It also reports a file the moment it is first written, which can be half of it. Waiting for a file to stop changing answers both: every save is then a change.
        watch: {
          chokidar: {
            awaitWriteFinish: { stabilityThreshold: WRITE_STABLE_MS, pollInterval: WRITE_POLL_MS },
          },
        },
      },
    });
    const watcher = result as RollupWatcher;
    if (this.closed) {
      await watcher.close();
      return;
    }

    this.watcher = watcher;
    watcher.on('event', (event) => {
      switch (event.code) {
        case 'BUNDLE_START':
          this.began = Date.now();
          this.building = true;
          this.suspectedSince = undefined;
          break;
        case 'BUNDLE_END':
          this.building = false;
          this.remember(event.result.watchFiles);
          if (this.captured) {
            const files = this.captured;
            const version = sha(
              ...[...files]
                .sort(([a], [b]) => (a < b ? -1 : 1))
                .flatMap(([name, bytes]) => [name, bytes]),
            );
            this.publish({ status: 'ready', version, files });
          }

          break;
        case 'ERROR': {
          this.building = false;
          this.remember(event.error.watchFiles ?? []);
          const message = describeError(event.error, this.root);
          this.publish({ status: 'error', version: sha('error', message), message });
          break;
        }

        case 'START':
        case 'END':
          // The run of the watcher as a whole: what this follows is the page's one bundle, which BUNDLE_START and BUNDLE_END bracket.
          break;
      }
    });
  }
}

/** What the compile saw of a file: when it was last written and how big it was. A file that is not there has none. */
function stampOf(file: string): { readonly stamp: string; readonly mtimeMs: number } | undefined {
  try {
    const { mtimeMs, size, ino } = statSync(file);
    return { stamp: `${mtimeMs}:${size}:${ino}`, mtimeMs };
  } catch {
    return undefined;
  }
}

const SOURCE = /\.(?:[cm]?[jt]sx?|json)$/;

/** The sources of the project and its configuration: what a compile that stopped before it had listed the files it reads may be waiting for. */
function projectSources(root: string): string[] {
  const files: string[] = [];
  const visit = (directory: string): void => {
    for (const entry of readdirSync(directory, { withFileTypes: true })) {
      if (entry.name === 'node_modules' || entry.name.startsWith('.')) {
        continue;
      }

      const file = path.join(directory, entry.name);
      if (entry.isDirectory()) {
        visit(file);
      } else if (SOURCE.test(entry.name)) {
        files.push(file);
      }
    }
  };

  try {
    visit(root);
  } catch {
    // A directory that cannot be read has no source of the project in it.
  }

  return files;
}

/** What a compile gave: the extension files (the last good ones while the source does not compile) and, when it does not compile, why, in one line. */
type Compiled = {
  readonly assets: Readonly<Record<string, string>>;
  readonly failure: string | undefined;
};

/** The extension files of the project, compiled by the compiler the build uses and kept until a file it read changes. */
class ExtensionCompile {
  private running: Promise<Compiled> | undefined;
  private last: Compiled | undefined;
  /** The files the last compile read, as it saw them. */
  private read = new Map<string, string | undefined>();
  private stale = false;
  private good: Record<string, string> = {};
  private reported = '';

  constructor(
    private readonly server: ViteDevServer,
    private readonly root: string,
    private readonly compiles: () => boolean,
  ) {
    server.watcher.on('all', (_event, file) => {
      if (this.invalidates(path.resolve(file))) {
        this.stale = true;
      }
    });
  }

  /**
   * The compile of the files as they are now. One compile runs at a time, and whoever asks while it runs waits for it; the compile that ended last answers until a file it read is no longer as it was.
   * The watcher says most edits and not all of them (it reports one change of a file for each 50 ms), so the files are looked at too.
   */
  async assets(): Promise<Compiled> {
    if (this.running !== undefined) {
      return this.running;
    }

    if (this.last !== undefined && !this.stale && !this.changed()) {
      return this.last;
    }

    this.stale = false;
    this.running = this.run().finally(() => {
      this.running = undefined;
    });
    return this.running;
  }

  private changed(): boolean {
    for (const [file, before] of this.read) {
      if (stampOf(file)?.stamp !== before) {
        return true;
      }
    }

    return false;
  }

  /** The files the last compile read, and, after a failed one (which stopped before it had listed them all), the project's sources and its configuration. */
  private invalidates(file: string): boolean {
    if (this.read.has(file)) {
      return true;
    }

    return (
      this.last?.failure !== undefined &&
      inside(this.root, file) &&
      !inNodeModules(file) &&
      (SOURCE.test(file) || path.basename(file) === 'plugin.yaml')
    );
  }

  private async run(): Promise<Compiled> {
    const started = Date.now();
    const read = new Set<string>();
    const descriptor = path.join(this.root, 'src/extension.ts');
    let failure: string | undefined;
    if (existsSync(descriptor) && this.compiles()) {
      try {
        // Loading the compiler here keeps a dev server of a project without extensions off the TypeScript and Rollup graph.
        const { prepareExtensions } = await import('./build');
        const { writeRequiresFile } = await import('./requires');
        // Read before the compile says so: a plugin.yaml that cannot be read is compiled again when it is corrected.
        read.add(path.resolve(this.root, '../plugin.yaml'));
        writeRequiresFile(this.root);
        // Role modules are what an installed package ships: the host links them for no development renderer, so they carry the production JSX runtime.
        const files = await prepareExtensions(this.root, descriptor, false, (file) => {
          read.add(path.resolve(file));
        });
        this.good = Object.fromEntries(
          ASSETS.filter((name) => files.has(name)).map((name) => [name, files.get(name) ?? '']),
        );
        this.reported = '';
      } catch (error) {
        // The last good files stand: a source that does not compile yet does not take its contributions away.
        const message = error instanceof Error ? error.message : String(error);
        failure = oneLine(message, this.root);
        if (message !== this.reported) {
          this.reported = message;
          this.server.config.logger.error(
            `[omniview] the extension files failed to build, and the last good ones are kept: ${message}`,
            { timestamp: true },
          );
        }

        for (const file of projectSources(this.root)) {
          read.add(file);
        }
      }
    } else {
      // A project with no descriptor is compiled again when it has one.
      this.good = {};
      read.add(descriptor);
    }

    const compiled: Compiled = { assets: this.good, failure };
    const seen = new Map([...read].map((file) => [file, stampOf(file)] as const));
    this.last = compiled;
    this.read = new Map([...seen].map(([file, saw]) => [file, saw?.stamp]));
    // A file written while the compile ran may have been read before the write or after it: the next ask compiles again.
    this.stale ||= [...seen.values()].some((saw) => writtenSince(saw, started));
    this.server.watcher.add([...read]);
    return compiled;
  }
}

function send(
  response: ServerResponse,
  request: IncomingMessage,
  status: number,
  type: string,
  body: Uint8Array | string,
): void {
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

const TYPES: Readonly<Record<string, string>> = {
  '.js': 'application/javascript',
  '.map': 'application/json',
  '.css': 'text/css',
};

/**
 * What a dev server of the Omniview preset answers for the host, under /__omniview:
 *
 * - `GET /extensions/v1`: `{ page, pageVersion, assets }`. `assets` are the extension files compiled by the compiler the build uses (the last good ones while the
 *   source does not compile), `page` says whether the project has a page of its own and `pageVersion` which build of it is served: it changes with every build, so
 *   an edit of the page is a change of this answer as an edit of an extension file is. The host reads it about once a second and gives each version a generation.
 * - `GET /page/v1/<file>`: the page, built in development mode (see `PageBuild`): `assets/entry.js` and its chunks. A failed build answers 500 with `{ error }`.
 *   Content-addressed source maps can still be read for the two latest successful builds.
 *
 * Vite refuses a request whose Host header it does not allow before this middleware sees it, and answers a cross-origin read with its own CORS headers; this answers the host's window,
 * `wails://localhost` included, with its own origin.
 */
export function attachExtensionDevServer(
  server: ViteDevServer,
  entry: string,
  compiles: () => boolean,
): () => Promise<void> {
  const root = realpathSync(server.config.root);
  const extensions = new ExtensionCompile(server, root, compiles);
  const page = new PageBuild(server, root);
  const hasPage = (): boolean => existsSync(path.resolve(root, entry));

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

    void (async () => {
      if (url.pathname.startsWith(`${PAGE}${SOURCE_MAP_PREFIX}`) && url.pathname.endsWith('.map')) {
        const map = page.sourceMap(decodeURIComponent(url.pathname.slice(PAGE.length)));
        if (map === undefined) {
          send(response, request, 404, 'text/plain', 'Not found');
        } else {
          send(response, request, 200, 'application/json', map);
        }

        return;
      }

      page.check();
      // The extension files are compiled the first time they are asked for after an edit: what the answer and the page say of them is that one compile.
      const { assets, failure } = await extensions.assets();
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
          pageVersion =
            failure === undefined ? state.version : sha(state.version, 'extensions', failure);
        }

        send(
          response,
          request,
          200,
          'application/json',
          JSON.stringify({ page: withPage, pageVersion, assets }),
        );
        return;
      }

      if (!hasPage() || !(await page.firstResult(PAGE_WAIT_MS))) {
        send(
          response,
          request,
          hasPage() ? 503 : 404,
          'text/plain',
          hasPage() ? 'The page is still building.' : 'This project has no page.',
        );
        return;
      }

      const state = page.current();
      if (state.status === 'error') {
        send(
          response,
          request,
          500,
          'application/json',
          JSON.stringify({ error: `The page failed to build: ${state.message}` }),
        );
        return;
      }

      if (failure !== undefined) {
        send(
          response,
          request,
          500,
          'application/json',
          JSON.stringify({ error: `The extension files failed to build: ${failure}` }),
        );
        return;
      }

      const file =
        state.status === 'ready'
          ? state.files.get(decodeURIComponent(url.pathname.slice(PAGE.length)))
          : undefined;
      if (file === undefined) {
        send(response, request, 404, 'text/plain', 'Not found');
        return;
      }

      send(
        response,
        request,
        200,
        TYPES[path.extname(url.pathname)] ?? 'application/octet-stream',
        file,
      );
    })().catch((error: unknown) => {
      send(
        response,
        request,
        500,
        'text/plain',
        error instanceof Error ? error.message : String(error),
      );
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
