import { spawnSync } from 'node:child_process';
import { mkdtemp, rm } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { moduleImports } from './moduleImports.ts';

const script = path.resolve(import.meta.dirname, 'check-dist.ts');
let staged = '';

beforeEach(async () => {
  staged = await mkdtemp(path.join(os.tmpdir(), 'kit-check-dist-'));
});

afterEach(async () => {
  await rm(staged, { recursive: true, force: true });
});

describe('check-dist', () => {
  it('finds static, re-exported and lazy dependencies without admitting comments or strings', () => {
    const script = [
      'import "./side.js";',
      'export * from "./all.js";',
      'export { a, b } from "./named.js";',
      'const text = "import(\'fake\')";',
      '// import "./comment.js";',
      'const load = () => import(/* lazy */ "./lazy\\x2ejs");',
      'import(`./template.js`);',
      'import(`./${name}.js`);',
    ].join('\n');
    expect(moduleImports('chunk.js', script).sort()).toEqual([
      './all.js',
      './lazy.js',
      './named.js',
      './side.js',
      './template.js',
    ]);
  });

  it('keeps side effects of empty re-exports and rejects malformed chunks', () => {
    expect(moduleImports('chunk.js', 'export /* comment */ {} from "external";')).toEqual([
      'external',
    ]);
    expect(() => moduleImports('chunk.js', 'import {')).toThrow(/chunk.js/);
  });

  // The negative control of the staged build: a check that ignored the variable would read the package's own dist, which the build before it wrote, and pass.
  it(
    'checks the directory a managed workspace stages the build in: an empty one fails, and it is that one it reads',
    { timeout: 30_000 },
    () => {
      const result = spawnSync(process.execPath, [script], {
        env: { ...process.env, OMNIVIEW_BUILD_OUTPUT_DIRECTORY: staged },
        encoding: 'utf8',
      });

      expect(result.status).not.toBe(0);
      expect(result.stderr).toContain(staged);
    },
  );
});
