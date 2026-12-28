import { execFile } from 'node:child_process';
import { copyFile, mkdir, mkdtemp, readFile, rm, symlink, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { promisify } from 'node:util';
import { expect, it } from 'vitest';

// Exercise the installed Vite CLI and both native compiler projects on a tiny
// package. A main bundle that cleans a fresh stage would erase earlier outputs.
it('keeps all three outputs and checks files outside the declaration project', async () => {
  const root = await mkdtemp(path.join(os.tmpdir(), 'kit-compiler-'));
  const out = path.join(root, 'stage');
  const build = async (...args: string[]) =>
    promisify(execFile)(process.execPath, ['scripts/build.ts', ...args], {
      cwd: root,
      env: {
        ...process.env,
        OMNIVIEW_BUILD_OUTPUT_DIRECTORY: out,
        OMNIVIEW_VITE_CACHE_DIRECTORY: path.join(root, 'cache'),
      },
    });
  try {
    await mkdir(path.join(root, 'scripts'));
    await symlink(
      path.resolve(import.meta.dirname, '../node_modules'),
      path.join(root, 'node_modules'),
      'junction',
    );
    for (const file of ['build.ts', 'build-declarations.ts', 'outputDirectory.ts']) {
      await copyFile(path.join(import.meta.dirname, file), path.join(root, 'scripts', file));
    }

    const put = async (file: string, text: string) => writeFile(path.join(root, file), text);
    await put('package.json', '{"type":"module"}');
    await put('entry.ts', 'export const value = 42;');
    await put('extra.ts', 'const bad: string = 42;');
    await put(
      'tsconfig.json',
      JSON.stringify({ compilerOptions: { types: [] }, files: ['entry.ts', 'extra.ts'] }),
    );
    await put(
      'tsconfig.build.json',
      JSON.stringify({
        compilerOptions: { types: [], declaration: true, emitDeclarationOnly: true },
        files: ['entry.ts'],
      }),
    );
    for (const editor of [false, true]) {
      const config = {
        build: {
          outDir: editor ? path.join(out, 'editor') : out,
          emptyOutDir: true,
          lib: { entry: 'entry.ts', formats: ['es'], fileName: 'entry' },
        },
      };
      await put(
        editor ? 'vite.editor.config.ts' : 'vite.config.ts',
        `export default ${JSON.stringify(config)};`,
      );
    }

    await build();
    for (const file of ['entry.js', 'editor/entry.js', 'types/entry.d.ts']) {
      expect(await readFile(path.join(out, file), 'utf8')).toContain('42');
    }

    await expect(build('--check')).rejects.toMatchObject({
      stdout: expect.stringContaining('extra.ts'),
    });
  } finally {
    await rm(root, { recursive: true, force: true });
  }
}, 30_000);
