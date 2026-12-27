import { configDefaults, defineConfig } from 'vitest/config';
import { build as viteBuild, type BuildOptions, type Plugin } from 'vite';
import react from '@vitejs/plugin-react';
import wails from '@wailsio/runtime/plugins/vite';

import { existsSync, realpathSync } from 'node:fs';
import path from 'path';
import { fileURLToPath } from 'url';
import { dirname } from 'path';
import { workspaceViteCacheDirectory, workspaceVitePort, workspaceViteRoots } from './packages/omniviewdev-vite-plugin/src/workspace';
import { managedViteFeedback } from './packages/omniviewdev-vite-plugin/src/feedback';
import { cacheHostReact } from './scripts/cacheHostReact';
import { managedKitFeedback } from './scripts/managedKitFeedback';
import { vitestCaches } from './vitest.cache';
import { themeBootAsset } from './ui-next/themeBootVite';
import { tracedWailsCall } from './ui-next/telemetry/tracedWailsCall';
import { editorPreloadDependencies } from './packages/kit/scripts/editorAssets';
import { consentConfig } from './vite.consent';

// if in ESM context
const __filename = fileURLToPath(import.meta.url);
const __dirname = dirname(__filename);
const reactCompilerSourceRoot = __dirname.split(path.sep)
  .map(segment => segment.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'))
  .join(String.raw`[/\\]`);

const compileReact = () => react({
  // Linked package dist files are already compiled; keep app and benchmark sources live.
  include: new RegExp(String.raw`^${reactCompilerSourceRoot}[/\\](?:ui[/\\]|ui-next[/\\]|consent-ui[/\\]|bench[/\\]|packages[/\\][^/\\]+[/\\]src[/\\]|plugins[/\\][^/\\]+[/\\]ui[/\\]src[/\\]).*\.(?:[jt]sx?|[cm][jt]s)(?:$|\?)`),
  // Test fixtures and generated Wails bindings contain no shipped React components.
  exclude: [/\/node_modules\//, /\.(?:test|spec)\.[jt]sx?(?:$|\?)/, /\/packages\/omniviewdev-runtime\/src\/bindings\//],
  babel: { plugins: [['babel-plugin-react-compiler', { target: '19' }]] },
});

const selectedRoots = workspaceViteRoots(process.env.OMNIVIEW_VITE_ALLOWED_ROOTS);
const ownedVitePort = workspaceVitePort(process.env.WAILS_VITE_PORT);
const stagedYamlWorker = process.env.OMNIVIEW_YAML_WORKER_OUTPUT_FILE;
const testCaches = vitestCaches(__dirname);
const ownedViteCacheDirectory = testCaches.cacheDir ? undefined : workspaceViteCacheDirectory(process.env.OMNIVIEW_VITE_CACHE_DIRECTORY);
if (selectedRoots && !ownedVitePort) {
  throw new Error('Managed host Vite requires its owned WAILS_VITE_PORT');
}

// One input picks the frontend a build ships: OMNIVIEW_UI. `current` is the shell in ui/ and is what
// stable and nightly build: unset means `current`, and desktop-build.yml passes it explicitly. `next`
// is the new tree in ui-next/, passed only by the feature-ui-next channel build
// (.github/workflows/feature-channel.yaml). The selected shell's index.html becomes dist/index.html.
// A separate build emits only the matching native consent page.
// Vitest keeps the whole repository as its root whatever the value.
const uiFlavour = process.env.OMNIVIEW_UI || 'current';
if (uiFlavour !== 'current' && uiFlavour !== 'next') {
  throw new Error(`OMNIVIEW_UI must be "current" or "next", got "${uiFlavour}"`);
}
const uiNextRoot = uiFlavour === 'next' && !process.env.VITEST ? path.join(__dirname, 'ui-next') : undefined;
const managedKit = uiNextRoot && selectedRoots && ownedViteCacheDirectory &&
  process.env.OMNIVIEW_VITE_FEEDBACK && process.env.OMNIVIEW_KIT_HMR === '1';
// The kit's editor lazy entry resolves its workers and styles next to the built package, not .vite/deps.
const nextAssets = uiNextRoot ? ['@omniviewdev/kit', '@omniviewdev/kit/cells', '@omniviewdev/kit/examples'] : [];
const buildOutputDirectory = process.env.OMNIVIEW_BUILD_OUTPUT_DIRECTORY || 'dist';
// The Wails plugin resolves this specifier from the root in the dev server but from the working
// directory in a build, so it cannot be relative while the root moves into ui-next/.
const wailsBindings = path.join(__dirname, 'packages/omniviewdev-runtime/src/bindings').split(path.sep).join('/');

function physicalPath(directory: string): string {
  return existsSync(directory) ? realpathSync.native(directory) : directory;
}

function containsPath(directory: string, child: string): boolean {
  const relative = path.relative(directory, child);
  return relative !== '..' && !relative.startsWith(`..${path.sep}`) && !path.isAbsolute(relative);
}

function protectBuildOutput(viteRoot: string, build: BuildOptions | undefined) {
  const realRoot = physicalPath(viteRoot);
  const repository = physicalPath(__dirname);
  const ownedOutput = path.join(repository, 'dist');
  const sourceRoots = [viteRoot, __dirname, ...['ui', 'ui-next', 'consent-ui'].map(tree => path.join(__dirname, tree))];
  const physicalRoots = sourceRoots.map(physicalPath);
  const output = build?.rollupOptions?.output;
  let isOwnedOutput = true;
  let hasExternalAlias = false;
  // Rollup's per-output directory overrides build.outDir, including for Vite's cleanup.
  for (const options of Array.isArray(output) ? output : [output]) {
    const directory = path.resolve(viteRoot, options?.dir ?? build?.outDir ?? 'dist');
    const physical = physicalPath(directory);
    if (sourceRoots.some(source => containsPath(directory, source))
      || physicalRoots.some(source => containsPath(physical, source))) {
      throw new Error(`Build output directory must not contain a source root: ${directory}`);
    }
    isOwnedOutput &&= physical === ownedOutput;
    hasExternalAlias ||= containsPath(viteRoot, directory) && !containsPath(realRoot, physical);
  }

  if (build?.emptyOutDir == null) {
    // The repo's dist/ is owned by both flavours, though outside the next Vite root.
    if (isOwnedOutput) {
      return { build: { emptyOutDir: true } };
    }
    if (hasExternalAlias) {
      return { build: { emptyOutDir: false } };
    }
  }
}

function nativeConsentBuild(): Plugin {
  const appEntry = path.resolve(__dirname, uiFlavour === 'next' ? 'ui-next/index.html' : 'index.html');
  let viteRoot = __dirname;
  let isAppBuild = false;
  return {
    name: 'native-consent-build',
    apply: 'build',
    config: {
      order: 'post',
      handler(config) {
        viteRoot = path.resolve(config.root ?? process.cwd());
      },
    },
    configEnvironment: {
      order: 'post',
      handler(_name, config) {
        return protectBuildOutput(viteRoot, config.build);
      },
    },
    configResolved(config) {
      const input = config.build.rollupOptions.input;
      const paths = typeof input === 'string' ? [input] : Object.values(input ?? {});
      isAppBuild = paths.length === 0
        ? path.resolve(config.root, 'index.html') === appEntry
        : paths.some(entry => path.resolve(config.root, entry) === appEntry);
    },
    // Build after the application writes outDir, without sharing its modules or assets.
    async writeBundle({ dir }) {
      if (!isAppBuild) {
        return;
      }
      if (dir === undefined) {
        this.error('Native consent requires a build output directory');
      }
      await viteBuild(consentConfig(__dirname, uiFlavour, dir, compileReact()));
    },
  };
}

// The component tests (`pnpm test`), as the files one glob set names. A vm pool (below) is the one setting that takes the jsdom window out of every file: Vitest makes the window once for a
// worker and gives each file a fresh VM context, so a file still has its own module graph and its own window (https://vitest.dev/guide/improving-performance#test-environments).
const componentTests = [
  'ui/**/*.{spec,test}.{ts,tsx}',
  'bench/render/harness/**/*.test.ts',
  'ui-next/**/*.{spec,test}.{ts,tsx}',
  'consent-ui/**/*.{spec,test}.{ts,tsx}',
  'packages/omniviewdev-runtime/src/telemetry/**/*.{spec,test}.{ts,tsx}',
  'packages/omniviewdev-runtime/src/context/plugins/PluginContextProvider.test.tsx',
  'packages/omniviewdev-runtime/src/hooks/connection/useConnectionMetadata.test.tsx',
  'packages/omniviewdev-runtime/src/hooks/connection/useConnections.test.tsx',
  'packages/omniviewdev-runtime/src/hooks/data/usePluginData.test.tsx',
];

// The files that stay in the `forks` pool, each with its reason. Vitest starts the files of a project in the order of the project names, so these start before everything in `vm`.
// - Object.defineProperty(window, 'location', ...): in a VM context `location` is the window's own unforgeable property and cannot be redefined ("Cannot redefine property: location").
// - jsonpath: its Node entry compiles esprima with `new Module('aesprim')._compile(...)`, which a VM context cannot do ("The argument 'filename' must be a file URL object ... Received 'aesprim'").
//   Every file that imports ExecAction.tsx or useResourceDefinition.tsx, which import jsonpath, is here.
// - ui/vite-optimizer.test.ts needs nothing of a VM context. It starts a node subprocess that takes ten seconds to exit after its half-second test, so the smallest file of the run, last in the queue,
//   was alone in the last ten seconds of a cold run. Here it starts first, with the others running beside it.
// - `perf.test.ts`, by name: the files that assert a wall-clock budget (`performance.now() - start < 100`), a bound set for the forks pool. In a VM context one keystroke of the palette took 393 ms on CI against its
//   100 ms bound (globals are slower there, and a pause counts in full). A file that asserts a time budget is named `perf.test.ts` and stays here.
// A file that a VM context cannot run fails at once, and loudly, so a new one is found the first time it runs: add it here with the reason.
const forksOnly = [
  'ui/features/router/components/ErrorBoundary.spec.tsx',
  'ui/hooks/resource/useResourceDefinition.test.tsx',
  'ui/components/tables/Resources/ResourceTableContainer.test.tsx',
  'ui/features/profiling/HostProfilingIndicator.test.tsx',
  'ui/components/tables/Resources/actions/ActionMenu.test.tsx',
  'ui/components/tables/Resources/actions/ExecAction.test.tsx',
  'ui/features/plugins/react/startup.test.tsx',
  'ui/vite-optimizer.test.ts',
  'ui-next/shell/core/native.test.ts',
  '**/perf.test.ts',
];

// Domain suites do not need the browser bootstrap, window mocks or DOM matchers.
// Keep DOM the default for new trees; native.test.ts explicitly checks a browser window.
const domainTests = [
  'ui-next/graph/core/**/*.test.ts',
  'ui-next/shell/core/**/*.test.ts',
  'ui-next/shell/*/core/**/*.test.ts',
  'ui-next/plugins/contract/**/*.test.ts',
  'packages/omniviewdev-runtime/src/ui/bundle/**/*.test.ts',
  'packages/omniviewdev-runtime/scripts/contract-index.test.ts',
  'packages/omniviewdev-runtime/scripts/css-tokens.test.ts',
  'packages/omniviewdev-runtime/scripts/surface.test.ts',
];
const browserSetup = ['./ui/test-setup.ts', './ui-next/test-setup.ts'];

// https://vitejs.dev/config/
export default defineConfig({
  root: uiNextRoot,
  // The new UI's profiling hook (ui-next/perf/wkperf.tsx) exists only in the profiling build: OMNIVIEW_WKPERF=1, set by `task build:wkperf` together with the host's wkperf tag.
  define: { OMNIVIEW_WKPERF_BUILD: JSON.stringify(process.env.OMNIVIEW_WKPERF === '1') },
  // Source transforms must not recompile generated optimized dependencies.
  cacheDir: ownedViteCacheDirectory
    ? path.join(ownedViteCacheDirectory, 'node_modules', '.vite')
    : testCaches.cacheDir,
  test: {
    // The desktop runtime's API without its boot, which a test has no host for (the file says why). Exact match: `@wailsio/runtime/cancellable` stays the package's.
    alias: [{ find: /^@wailsio\/runtime$/, replacement: path.resolve(__dirname, 'ui/wails-runtime.mock.mjs') }],
    fsModuleCachePath: testCaches.fsModuleCachePath,
    globals: true,
    environment: 'jsdom',
    css: false,
    // Inline projects share one Vite transform server. A file belongs to just one project.
    projects: [
      {
        test: {
          name: 'vm',
          pool: 'vmForks',
          setupFiles: browserSetup,
          include: componentTests,
          exclude: [...configDefaults.exclude, ...forksOnly, ...domainTests],
        },
      },
      {
        test: {
          name: 'forks',
          pool: 'forks',
          setupFiles: browserSetup,
          include: forksOnly,
        },
      },
      {
        test: {
          name: 'vm-node',
          environment: 'node',
          pool: 'vmForks',
          include: domainTests,
          exclude: [...configDefaults.exclude, ...forksOnly],
        },
      },
    ],
  },
  build: {
    // Vite resolves outDir against the root, and dist/ is not inside ui-next/.
    outDir: uiNextRoot ? path.resolve(__dirname, buildOutputDirectory) : buildOutputDirectory,
    ...(uiNextRoot ? { modulePreload: { resolveDependencies: editorPreloadDependencies } } : {}),
    minify: 'esbuild',
    // The new UI's production build writes hidden maps (the bundles do not point at them); scripts/strip-sourcemaps.mjs moves them out of the embedded output before packaging.
    sourcemap: uiNextRoot && process.env.PRODUCTION === 'true' ? 'hidden' : false,
  },
  server: {
    // Wails' development asset proxy deliberately dials localhost over IPv4.
    // Bind Vite to the same address instead of letting Node resolve localhost
    // to IPv6-only ::1 on macOS.
    host: '127.0.0.1',
    // Port is set via WAILS_VITE_PORT env var (wails3 dev sets it automatically).
    // Fallback to 9245 to match the default in Taskfile.yml.
    port: ownedVitePort ?? 9245,
    strictPort: true,
    // Transform the entry while the managed host finishes startup, rather
    // than waiting for the browser's first network waterfall.
    warmup: managedKit ? { clientFiles: ['./main.tsx'] } : undefined,
    fs: selectedRoots ? { strict: true, allow: [__dirname, ...selectedRoots] } : undefined,
    // Wails webview loads from wails://localhost. Point HMR at the same IPv4
    // listener used by the asset proxy.
    hmr: {
      host: '127.0.0.1',
      protocol: 'ws',
      clientPort: ownedVitePort,
    },
  },
  optimizeDeps: selectedRoots ? {
    exclude: ['@omniviewdev/base-ui', '@omniviewdev/ai-ui', '@omniviewdev/editors',
      '@omniviewdev/providers', '@omniviewdev/runtime', '@omniviewdev/runtime/api',
      '@omniviewdev/runtime/models', '@omniviewdev/runtime/runtime', '@omniviewdev/runtime/ui/v2', ...nextAssets],
    // Exclusion keeps linked code live but also stops transitive scanning.
    // Scan its real entries so all third-party imports are discovered together.
    entries: [
      'index.html',
      ...['base-ui', 'ai-ui', 'editors', 'providers'].map(name =>
        fileURLToPath(import.meta.resolve(`@omniviewdev/${name}`))),
      ...['index', 'api', 'models', 'runtime', 'ui/v2'].map(name =>
        path.resolve(__dirname, `packages/omniviewdev-runtime/src/${name}.ts`)),
    ],
    // Linked UI stays live; its nested CommonJS shim still needs ESM interop.
    include: [
      '@omniviewdev/base-ui > @base-ui/react > @base-ui/utils > use-sync-external-store/shim',
      '@omniviewdev/base-ui > @base-ui/react > @base-ui/utils > use-sync-external-store/shim/with-selector',
    ],
    force: true,
  } : uiNextRoot ? { exclude: nextAssets } : undefined,
  plugins: [
    uiNextRoot && themeBootAsset(path.join(uiNextRoot, 'themeBootEntry.ts')),
    managedKit ? managedKitFeedback(path.join(__dirname, 'packages/kit/dist')) : managedViteFeedback(),
    {
      name: 'managed-yaml-worker-stage',
      enforce: 'pre',
      resolveId(source, importer) {
        if (stagedYamlWorker && source === './yaml.worker.bundle.js?url'
          && importer && path.dirname(importer.split('?')[0]) === path.resolve(__dirname, 'ui/providers/monaco')) {
          return `${stagedYamlWorker}?url`;
        }
        return null;
      },
    },
    cacheHostReact(compileReact(), managedKit ? ownedViteCacheDirectory : undefined),
    nativeConsentBuild(),
    // ui-next only: the generated binding modules import ui-next/telemetry/wailsCall.ts in place of `@wailsio/runtime`, so every binding call is traced at `Call.ByID` (ui-next/telemetry/tracedWailsCall.ts).
    // The stable build never loads a ui-next module, and the tests check the plugin itself.
    uiNextRoot && tracedWailsCall({ bindingsRoot: wailsBindings, wailsCall: path.join(uiNextRoot, 'telemetry/wailsCall.ts') }),
    // It rewrites one import of the runtime entry, which no test loads (`test.alias` above); under Vitest its startup lookup of that entry would find the alias and fail.
    !process.env.VITEST && wails(wailsBindings),
    {
      name: 'optional-local-react-devtools',
      transformIndexHtml(html, ctx) {
        const marker = '<!-- omniview-react-devtools -->';
        const configured = process.env.VITE_REACT_DEVTOOLS_URL;
        // Never inject tooling into release assets, even with ambient env set.
        if (!ctx.server || !configured) return html.replace(marker, '');
        const url = new URL(configured);
        if (!['http:', 'https:'].includes(url.protocol)
          || !['localhost', '127.0.0.1', '[::1]'].includes(url.hostname)
          || url.username || url.password) {
          throw new Error('VITE_REACT_DEVTOOLS_URL must be an unauthenticated loopback HTTP(S) URL');
        }
        const src = url.href.replace(/[&"<>]/g, (char) => ({
          '&': '&amp;', '"': '&quot;', '<': '&lt;', '>': '&gt;',
        })[char]!);
        return html.replace(marker, `<script src="${src}"></script>`);
      },
    },
  ],
  resolve: {
    dedupe: ['react', 'react-dom', '@tanstack/react-query', '@omniviewdev/runtime', '@omniviewdev/base-ui', '@omniviewdev/ai-ui', '@omniviewdev/editors'],
    alias: {
      '@/providers/monaco/bootstrap': process.env.VITEST
        ? path.resolve(__dirname, './ui/providers/monaco/bootstrap.mock.ts')
        : path.resolve(__dirname, './ui/providers/monaco/bootstrap.ts'),
      // core routes
      '@': path.resolve(__dirname, './ui'),
      '@components': path.resolve(__dirname, './ui/components'),
      '@hooks': path.resolve(__dirname, './ui/hooks'),
      '@layouts': path.resolve(__dirname, './ui/layouts'),
      '@pages': path.resolve(__dirname, './ui/pages'),
      '@theme': path.resolve(__dirname, './ui/theme'),
      '@types': path.resolve(__dirname, './ui/types'),
      '@utils': path.resolve(__dirname, './ui/utils'),

      // Resolve @omniviewdev/runtime to source so vitest uses a single
      // module instance (avoids symlink-induced dual-instance bug where
      // test files and source files get different copies of the registry).
      // NOTE: Subpaths must come BEFORE the parent path (vite uses prefix matching).
      '@omniviewdev/runtime/api': path.resolve(__dirname, 'packages/omniviewdev-runtime/src/api.ts'),
      '@omniviewdev/runtime/models': path.resolve(__dirname, 'packages/omniviewdev-runtime/src/models.ts'),
      '@omniviewdev/runtime/runtime': path.resolve(__dirname, 'packages/omniviewdev-runtime/src/runtime.ts'),
      '@omniviewdev/runtime/ui/v2': path.resolve(__dirname, 'packages/omniviewdev-runtime/src/ui/v2.ts'),
      '@omniviewdev/runtime/ui/extensions/v2': path.resolve(__dirname, 'packages/omniviewdev-runtime/src/ui/extensions/v2.ts'),
      '@omniviewdev/runtime/ui/testing': path.resolve(__dirname, 'packages/omniviewdev-runtime/src/ui/testing.ts'),
      '@omniviewdev/runtime/internal/extensions-v2': path.resolve(__dirname, 'packages/omniviewdev-runtime/src/ui/extensions/wire.ts'),
      '@omniviewdev/runtime/internal/bundle-v1': path.resolve(__dirname, 'packages/omniviewdev-runtime/src/ui/bundle/imports.ts'),
      '@omniviewdev/runtime': path.resolve(__dirname, 'packages/omniviewdev-runtime/src/index.ts'),
    },
  },
});
