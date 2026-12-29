import { execFileSync } from 'node:child_process';
import { rmSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { sharedBuild } from './build-cache.mjs';
import { repo } from './serve.mjs';
import { editorPreloadDependencies } from '../scripts/editorAssets.ts';

const script = fileURLToPath(import.meta.url);

export function buildEditorFixture(fixture) {
  const defaultKit = path.join(repo, 'packages/kit/dist');
  const kit = path.resolve(process.env.EDITOR_KIT_DIST ?? defaultKit);
  // Only the workspace kit is part of the shard's build key.
  const env = kit === defaultKit ? process.env : { ...process.env, BUILD_CACHE: '' };
  const output = sharedBuild({
    kind: path.basename(fixture, '.html'),
    mode: 'production',
    env,
    build: (out, buildEnv) =>
      execFileSync(process.execPath, [script, fixture, out, kit], {
        cwd: repo,
        env: buildEnv,
        stdio: 'inherit',
      }),
  });
  return {
    output,
    cleanup: () => {
      if (!env.BUILD_CACHE) rmSync(output, { recursive: true, force: true });
    },
  };
}

if (process.argv[1] === script) {
  const [fixture, outDir, kit] = process.argv.slice(2);
  const { build } = await import('vite');
  await build({
    root: repo,
    configFile: false,
    publicDir: false,
    logLevel: 'warn',
    resolve: {
      alias: [
        { find: /^@omniviewdev\/kit$/, replacement: path.join(kit, 'index.js') },
        { find: /^@omniviewdev\/kit\/styles\.css$/, replacement: path.join(kit, 'styles.css') },
      ],
      dedupe: ['react', 'react-dom'],
    },
    build: {
      outDir,
      emptyOutDir: true,
      assetsInlineLimit: 0,
      rollupOptions: { input: path.join(repo, fixture) },
      modulePreload: { resolveDependencies: editorPreloadDependencies },
    },
  });
}
