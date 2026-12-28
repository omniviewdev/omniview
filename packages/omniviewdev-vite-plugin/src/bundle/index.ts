import { existsSync, readFileSync } from 'node:fs';
import path from 'node:path';
import type { Plugin } from 'vite';
import { parse } from 'yaml';
import { extensionsPreset } from '../extensions/vite';
import { attachManagedViteFeedback } from '../feedback';
import { SHARED_SPECIFIERS_V1 } from '../sharedSpecifiers.gen';
import { configureWorkspaceServer } from '../workspace';
import { foldCssIntoLayer } from './css';
import { noEvidence, uiFacts } from './facts';
import { sealedImports } from './sealed';

export type OmniviewBundleV1Options = {
  /** The id this build is packaged under, when it may differ from `plugin.yaml`'s. */
  readonly pluginId?: string | undefined;
  /** The page's entry, from the project root: `src/entry.ts` unless named. */
  readonly entry?: string | undefined;
  /** The libraries compiled into the bundle, by package name or import path. */
  readonly bundle?: readonly string[] | undefined;
};

const shared: ReadonlySet<string> = new Set(SHARED_SPECIFIERS_V1);
const page = 'assets/entry.js';

/** The `id` of the `plugin.yaml` beside the project, when there is one. */
function manifestId(root: string): string | undefined {
  const file = path.resolve(root, '../plugin.yaml');
  if (!existsSync(file)) {
    return undefined;
  }

  const manifest = parse(readFileSync(file, 'utf8'), { uniqueKeys: true }) as {
    id?: unknown;
  } | null;
  return typeof manifest?.id === 'string' ? manifest.id : undefined;
}

/**
 * The build of a plugin's page for the new UI: one `System.register` entry with its CSS folded into it, which imports
 * the names the host shares and compiles in the libraries it names. It refuses what the host would refuse. The
 * extension descriptor, `src/extension.ts`, is compiled beside it, and `ui-facts.json` beside `assets/` says what the build used of the host.
 */
export function omniviewBundleV1({
  pluginId,
  entry = 'src/entry.ts',
  bundle = [],
}: OmniviewBundleV1Options = {}): Plugin[] {
  const sealed = sealedImports(bundle);
  let id = '';
  let skipped: string | undefined;
  let hasPage = false;
  let evidence = noEvidence();

  const rules: Plugin = {
    name: 'omniview-bundle-v1',
    config(user, env) {
      const root = path.resolve(user.root ?? process.cwd());
      const declared = manifestId(root);
      const named = pluginId ?? declared;
      if (named === undefined) {
        throw new Error(
          '[omniview] no plugin id: state `id` in the plugin.yaml beside the project, or pass `pluginId`.',
        );
      }

      id = named;
      skipped = declared !== undefined && declared !== id ? declared : undefined;
      hasPage = existsSync(path.resolve(root, entry));
      // The page a dev server serves is built by a build of its own: its configuration is the project's, but for what the host's workspace leased it.
      if (env.command !== 'build') {
        configureWorkspaceServer(user);
        return;
      }

      const build = (user.build ??= {}),
        rollup = (build.rollupOptions ??= {});
      build.cssCodeSplit = false;
      // A project with no page and a descriptor is route-less: the preset gives it its input.
      if (hasPage || entry !== 'src/entry.ts' || !existsSync(path.join(root, 'src/extension.ts'))) {
        rollup.input = path.resolve(root, entry);
      }

      rollup.external = [...SHARED_SPECIFIERS_V1];
      rollup.preserveEntrySignatures = 'exports-only';
      rollup.output ??= {};
      for (const output of [rollup.output].flat()) {
        output.format = 'system';
        output.entryFileNames = page;
        // Hashed, so that a directory that holds two builds never mixes their chunks.
        output.chunkFileNames = 'assets/[name]-[hash].js';
        output.assetFileNames = 'assets/[name].[ext]';
      }
    },
    configResolved(config) {
      if (
        config.command === 'build' &&
        skipped !== undefined &&
        existsSync(path.join(config.root, 'src/extension.ts'))
      ) {
        config.logger.info(
          `[omniview] no extensions.v2.json: the descriptor declares plugin "${skipped}" and this build is for "${id}"`,
        );
      }
    },
    configureServer(server) {
      attachManagedViteFeedback(server);
    },
  };

  const checks: Plugin = {
    name: 'omniview-bundle-v1-checks',
    apply: 'build',
    enforce: 'post',
    generateBundle(_options, output) {
      for (const file of Object.values(output)) {
        // The extension files are emitted after this, and stylesheets are folded before it.
        if (file.type === 'asset') {
          if (!file.fileName.endsWith('.map')) {
            this.error(
              `${file.fileName} is left beside the bundle. The host serves ${page} and the chunks it imports, and no other file a build emits: import it with \`?inline\`, or raise \`build.assetsInlineLimit\`, or remove it. A worker cannot be used: its code is not sealed.`,
            );
          }

          continue;
        }

        const stray = [...file.imports, ...file.dynamicImports].find(
          (name) => !Object.hasOwn(output, name) && !shared.has(name),
        );
        if (stray !== undefined) {
          this.error(
            `${file.fileName} imports "${stray}", which the host does not share; the host refuses the bundle.`,
          );
        }

        if (
          hasPage &&
          file.isEntry &&
          file.fileName === page &&
          !file.exports.includes('contributionV1')
        ) {
          this.error(
            `${entry} does not export contributionV1, which is what the host reads of a page.`,
          );
        }
      }
    },
  };

  return [
    rules,
    sealed,
    foldCssIntoLayer(() => id),
    checks,
    extensionsPreset({
      page: entry,
      descriptor: () => skipped === undefined,
      evidence: (read) => (evidence = read),
    }),
    uiFacts({ id: () => id, hasPage: () => hasPage, evidence: () => evidence }),
  ];
}
