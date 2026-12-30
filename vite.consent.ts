import path from 'node:path';
import { normalizePath, type InlineConfig, type Plugin, type PluginOption } from 'vite';

const CONSENT_ASSETS = 'assets/consent';
/** What the windows and the questions of the host draw in one way. */
const SHARED = ['shell/Plate.tsx', 'shell/Plate.module.css', 'shell/doubt.ts'];
const reactModule = /\/node_modules\/(?:react|react-dom|scheduler)\//;

function isolatedConsent(repository: string, root: string): Plugin {
  const shared = `${normalizePath(path.join(repository, 'consent-ui'))}/`;
  const screen = `${normalizePath(path.join(root, 'consent'))}/`;
  const html = normalizePath(path.join(root, 'consent.html'));
  const drawn = new Set(SHARED.map((file) => normalizePath(path.join(root, file))));
  const library = '@omniviewdev/kit';
  let libraryDirectory: string;

  return {
    name: 'isolated-consent',
    async buildStart() {
      const entry = await this.resolve(library, path.join(root, 'consent/main.tsx'));
      if (!entry || entry.external) this.error(`Unable to resolve ${library} for consent`);
      libraryDirectory = path.posix.dirname(normalizePath(entry.id));
    },
    generateBundle: {
      order: 'post',
      handler(_options, bundle) {
        const files = Object.values(bundle);
        const scripts: string[] = [];
        const referencedAssets = new Set<string>();
        for (const file of files) {
          if (
            file.fileName !== 'consent.html' &&
            !/^assets\/consent\/[^/]+\.(?:js|css|woff2)$/.test(file.fileName)
          ) {
            this.error(`Unexpected consent output: ${file.fileName}`);
          }
          if (file.type !== 'chunk') continue;
          scripts.push(file.code);
          for (const id of file.moduleIds) {
            const source = normalizePath(id.replace(/^\0/, '').split('?')[0]);
            if (
              source === html ||
              source.startsWith(screen) ||
              source.startsWith(shared) ||
              drawn.has(source) ||
              source === 'commonjsHelpers.js' ||
              reactModule.test(source) ||
              path.posix.dirname(source) === libraryDirectory
            )
              continue;
            this.error(`Module outside the consent graph: ${id}`);
          }
          if (file.imports.length || file.dynamicImports.length) {
            this.error(`Consent script must be standalone: ${file.fileName}`);
          }
          if (file.viteMetadata) {
            for (const asset of file.viteMetadata.importedAssets) referencedAssets.add(asset);
            for (const css of file.viteMetadata.importedCss) referencedAssets.add(css);
          }
        }
        // Vite emits workers before tree-shaking and does not list worker URLs
        // in chunk metadata. A retained URL is an error, not an orphan to drop.
        for (const file of files) {
          if (file.type !== 'asset' || file.fileName === 'consent.html') continue;
          const url = `/${encodeURI(file.fileName)}`;
          const referenced =
            referencedAssets.has(file.fileName) || scripts.some((code) => code.includes(url));
          if (!referenced) {
            delete bundle[file.fileName];
          } else if (!/\.(?:css|woff2)$/.test(file.fileName)) {
            this.error(`Unexpected referenced consent asset: ${file.fileName}`);
          }
        }
      },
    },
  };
}

export function consentConfig(
  repository: string,
  outDir: string,
  compiler: PluginOption,
): InlineConfig {
  const root = path.join(repository, 'ui-next');
  return {
    // Do not inherit the Wails plugin, plugin/module loading, or the shell's public files.
    configFile: false,
    envFile: false,
    root,
    base: '/',
    publicDir: false,
    logLevel: 'error',
    plugins: [compiler, isolatedConsent(repository, root)],
    resolve: { dedupe: ['react', 'react-dom'] },
    build: {
      outDir,
      emptyOutDir: false,
      assetsDir: CONSENT_ASSETS,
      assetsInlineLimit: 0,
      modulePreload: false,
      minify: 'esbuild',
      rollupOptions: { input: path.join(root, 'consent.html') },
    },
  };
}
