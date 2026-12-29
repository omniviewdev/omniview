import { existsSync, readdirSync, readFileSync, realpathSync } from 'node:fs';
import { lstat, mkdir, mkdtemp, rename, rm, writeFile } from 'node:fs/promises';
import path from 'node:path';
import type { OutputAsset, OutputBundle } from 'rollup';
import type { Plugin, ResolvedConfig } from 'vite';
import { noEvidence, type ExtensionEvidence } from '../bundle/facts';
import { configureWorkspaceOutput } from '../workspace';
import { attachExtensionDevServer, devPageBuildMarker } from './dev';

const manifest = 'extensions.v2.json';
const modules = ['extensions.js', 'views.js'] as const;
const reserved = [manifest, ...modules];
const emptyEntry = '\0omniview:route-less-extension';

/** View files that nothing reads: each stands elsewhere than in `src/views` itself. */
function misplacedViews(root: string): string[] {
  const src = path.join(root, 'src');
  if (!existsSync(src)) {
    return [];
  }

  return readdirSync(src, { recursive: true, encoding: 'utf8' })
    .filter(
      (name) =>
        name.endsWith('.view.ts') &&
        path.dirname(name) !== 'views' &&
        readFileSync(path.join(src, name), 'utf8').includes('defineView('),
    )
    .map(
      (name) =>
        `src/${name.replaceAll('\\', '/')} is not read: a view file stands in src/views itself`,
    );
}

function removeBundleFile(bundle: OutputBundle, fileName: string): void {
  if (!Reflect.deleteProperty(bundle, fileName)) {
    throw new TypeError(`Could not remove ${fileName} from the Rollup bundle`);
  }
}

/** Stage all bytes before touching the old build. Withdraw its manifest first and publish the new one last.
 * Each rename is atomic within the output filesystem. A failed update cannot advertise half-written modules. */
async function publish(
  outDir: string,
  assets: ReadonlyMap<string, string>,
  removePage: boolean,
  keep: ReadonlySet<string>,
): Promise<void> {
  const dir = path.join(outDir, 'assets');
  if (assets.size) {
    await mkdir(dir, { recursive: true });
  } else if (!existsSync(dir)) {
    return;
  }

  if (!(await lstat(dir)).isDirectory()) {
    throw new Error('Expected an assets directory inside the configured Vite output');
  }

  if (
    !assets.size &&
    !reserved.some((name) => !keep.has(`assets/${name}`) && existsSync(path.join(dir, name)))
  ) {
    return;
  }

  const stage = assets.size ? await mkdtemp(path.join(dir, '.extensions-v2-')) : undefined;
  try {
    if (stage) {
      for (const [name, bytes] of assets) {
        await writeFile(path.join(stage, name), bytes, { flag: 'wx' });
      }
    }

    if (!keep.has(`assets/${manifest}`)) {
      await rm(path.join(dir, manifest), { force: true });
    }

    for (const name of modules) {
      if (stage && assets.has(name)) {
        await rename(path.join(stage, name), path.join(dir, name));
      } else if (!keep.has(`assets/${name}`)) {
        await rm(path.join(dir, name), { force: true });
      }
    }

    if (removePage) {
      for (const name of ['entry.js', 'entry.js.map']) {
        await rm(path.join(dir, name), { force: true });
      }
    }

    if (stage && assets.has(manifest)) {
      await rename(path.join(stage, manifest), path.join(dir, manifest));
    }
  } finally {
    if (stage) {
      await rm(stage, { recursive: true, force: true });
    }
  }
}

export type PresetOptions = {
  /** The page's entry, from the project root. */
  readonly page: string;
  /** Whether this build compiles the descriptor. A build under another plugin id serves its page and declares nothing. */
  readonly descriptor: () => boolean;
  /** Told at the start of each build what the extension files will say of themselves; the object is filled as they are built. */
  readonly evidence: (read: ExtensionEvidence) => void;
};

/**
 * Compile ui/src/extension.ts and its declared roles. No descriptor means ordinary Vite page behavior.
 * A build writes what it compiles into the package. A dev server serves it to the host, with the page, at /__omniview (see ./dev).
 * It is the last part of `omniviewBundleV1()`.
 */
export function extensionsPreset({
  page: entryPath,
  descriptor: compiles,
  evidence,
}: PresetOptions): Plugin {
  let config: ResolvedConfig;
  let assets = new Map<string, string>();
  let routeLess = false;
  // The build the dev server runs of the page (see ./dev): it emits the page only, and the dev server answers the extension files itself.
  let pageBuild = false;
  let stopDevServer: (() => Promise<void>) | undefined;
  const staged = new WeakMap<OutputBundle, OutputAsset[]>();
  return {
    name: 'omniview-extensions-v2',
    enforce: 'post',
    config(user, env) {
      // The workspace owns the project's node_modules and names where Vite may keep its cache instead (OMNIVIEW_VITE_CACHE_DIRECTORY): a project that has set no directory of its own gets that one, so no project needs a line for it.
      const named = process.env.OMNIVIEW_VITE_CACHE_DIRECTORY;
      const cache =
        named !== undefined && named !== '' && user.cacheDir === undefined
          ? { cacheDir: named }
          : undefined;
      if (env.command !== 'build') {
        return cache;
      }

      // The host's managed build owns where the output goes, of every project: applied here, after the config of the project's own plugins, so none of them takes the build elsewhere. The dev server's build of the page writes to a directory of its own.
      if (
        !user.plugins?.some(
          (plugin) => plugin && 'name' in plugin && plugin.name === devPageBuildMarker,
        )
      ) {
        configureWorkspaceOutput(user);
      }

      const root = path.resolve(user.root ?? process.cwd());
      if (!existsSync(path.join(root, 'src/extension.ts'))) {
        return cache;
      }

      const build = (user.build ??= {}),
        rollup = (build.rollupOptions ??= {});
      const page = path.resolve(root, entryPath);
      if (!existsSync(page)) {
        if (
          rollup.input &&
          !(typeof rollup.input === 'string' && path.resolve(root, rollup.input) === page)
        ) {
          throw new Error('Route-less extensions cannot replace another configured Vite entry');
        }

        rollup.input = emptyEntry;
      }

      return cache;
    },
    configResolved(resolved) {
      config = resolved;
      pageBuild = resolved.plugins.some((plugin) => plugin.name === devPageBuildMarker);
    },
    resolveId(id) {
      if (id === emptyEntry) {
        return id;
      }
    },
    load(id) {
      if (id === emptyEntry) {
        return 'export {};';
      }
    },
    async buildStart() {
      if (config.command !== 'build' || pageBuild) {
        return;
      }

      const root = realpathSync(config.root),
        descriptor = path.join(root, 'src/extension.ts');
      for (const misplaced of misplacedViews(root)) {
        this.warn(misplaced);
      }

      // Views written in TypeScript, and the files they were written to, which are held to their sources.
      if (existsSync(path.join(root, 'src/views')) || existsSync(path.join(root, '../views'))) {
        const { checksViews, writeViews } = await import('./viewfiles');
        // A check writes nothing: what is committed must already be what the sources say.
        writeViews(root, checksViews(), (file) => {
          this.addWatchFile(file);
        });
      }

      this.addWatchFile(descriptor);
      assets = new Map();
      routeLess = false;
      const read = noEvidence();
      evidence(read);
      if (!existsSync(descriptor)) {
        return;
      }

      routeLess = !existsSync(path.resolve(root, entryPath));
      if (!compiles()) {
        return;
      }

      if (
        config.publicDir &&
        reserved.some((name) => existsSync(path.join(config.publicDir, 'assets', name)))
      ) {
        this.error(
          'Extension assets are generated; remove hand-authored copies from public/assets',
        );
      }

      // Loading the compiler here keeps normal page builds and dev servers off the TypeScript/Rollup compiler graph.
      const { prepareExtensions } = await import('./build');
      assets = await prepareExtensions(
        root,
        descriptor,
        !config.isProduction,
        (file) => {
          this.addWatchFile(file);
        },
        read,
        (message) => {
          this.warn(message);
        },
      );
    },
    generateBundle: {
      order: 'post',
      handler(_options, bundle, isWrite) {
        if (pageBuild) {
          return;
        }

        for (const [name, item] of Object.entries(bundle)) {
          if (item.type === 'chunk' && item.facadeModuleId === emptyEntry) {
            removeBundleFile(bundle, name);
            removeBundleFile(bundle, `${name}.map`);
          }
        }

        if (!assets.size) {
          return;
        }

        if (reserved.some((name) => Object.hasOwn(bundle, `assets/${name}`))) {
          this.error('Page build collides with a fixed extension asset');
        }

        if (routeLess && Object.hasOwn(bundle, 'assets/entry.js')) {
          this.error('Unexpected page asset in route-less extension');
        }

        const pending: OutputAsset[] = [];
        for (const [name, source] of assets) {
          const fileName = `assets/${name}`;
          this.emitFile({ type: 'asset', fileName, source });
          if (isWrite) {
            const asset = bundle[fileName];
            if (asset?.type !== 'asset') {
              this.error('Rollup did not produce the fixed extension asset');
            }

            // Rollup would otherwise write each final pathname directly. Restore the real assets after atomic publication.
            pending.push(asset);
            removeBundleFile(bundle, fileName);
          }
        }

        if (isWrite) {
          staged.set(bundle, pending);
        }
      },
    },
    writeBundle: {
      order: 'post',
      async handler(output, bundle) {
        if (pageBuild) {
          return;
        }

        const dir = output.dir ?? path.resolve(config.root, config.build.outDir);
        await publish(dir, assets, routeLess, new Set(Object.keys(bundle)));
        for (const asset of staged.get(bundle) ?? []) {
          bundle[asset.fileName] = asset;
        }

        staged.delete(bundle);
      },
    },
    async configureServer(server) {
      stopDevServer = attachExtensionDevServer(server, entryPath, compiles);
      // A test runner's server writes nothing.
      if (server.config.mode === 'test' || process.env.VITEST) {
        return;
      }

      const root = server.config.root,
        views = path.join(root, 'src/views');
      for (const misplaced of misplacedViews(root)) {
        server.config.logger.warn(`[omniview] ${misplaced}`, { timestamp: true });
      }

      const watch = async () => {
        (await import('./viewfiles')).watchViews(server);
      };

      if (existsSync(views) || existsSync(path.join(root, '../views'))) {
        await watch();
        return;
      }

      // A project's first view starts it.
      const first = (file: string) => {
        if (file.endsWith('.view.ts') && path.dirname(file) === views) {
          server.watcher.off('add', first);
          watch().catch((error: unknown) => {
            server.config.logger.error(`[omniview] ${String(error)}`, { timestamp: true });
          });
        }
      };

      server.watcher.on('add', first);
    },
    async closeBundle() {
      // Rollup also closes the page build after each of its rebuilds, and that is not the end of the dev server.
      if (this.environment.mode === 'dev') {
        await stopDevServer?.();
      }
    },
  };
}
