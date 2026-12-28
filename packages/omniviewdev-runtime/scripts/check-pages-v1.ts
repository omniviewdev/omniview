// Run after runtime and Kit build. Compile a plugin against the publish tarballs, without workspace package links or path aliases.
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync } from 'node:fs';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import path from 'node:path';
import ts from 'typescript';
import { crawl, violations } from './ui-v2-graph.ts';

const runtime = path.resolve(import.meta.dirname, '..');
const require = createRequire(import.meta.url);
const base = mkdtempSync(path.join(tmpdir(), 'omniview-pages-v1-'));

function linkPackage(name: string, directory: string): void {
  const link = path.join(base, 'node_modules', name);
  mkdirSync(path.dirname(link), { recursive: true });
  symlinkSync(directory, link, 'dir');
}

function pack(cwd: string): { directory: string; files: ReadonlyArray<{ path: string }> } {
  type Archive = { name: string; filename: string; files: ReadonlyArray<{ path: string }> };
  const archive = JSON.parse(
    execFileSync('pnpm', ['pack', '--ignore-scripts', '--json', '--pack-destination', base], {
      cwd,
      encoding: 'utf8',
    }),
  ) as Archive;
  // Extract outside node_modules so the graph crawler follows the package's relative imports.
  const directory = path.join(base, 'packed', archive.name);
  mkdirSync(directory, { recursive: true });
  execFileSync('tar', ['-xzf', archive.filename, '-C', directory, '--strip-components=1']);
  linkPackage(archive.name, directory);
  return { directory, files: archive.files };
}

try {
  const packed = pack(runtime);
  const manifest = JSON.parse(
    readFileSync(path.join(packed.directory, 'package.json'), 'utf8'),
  ) as { exports: Record<string, unknown>; peerDependencies: Record<string, string> };
  const entry = './pages-v1/index.d.ts';
  assert.deepEqual(
    manifest.exports['./ui/pages/v1'],
    { types: entry },
    'the packed pages entry must have only a types condition',
  );
  for (const [name, range] of Object.entries(manifest.peerDependencies)) {
    assert.ok(
      !range.startsWith('workspace:'),
      `packed peer dependency ${name} still has the workspace protocol: ${range}`,
    );
  }

  const graph = crawl(path.join(packed.directory, entry));
  const problems = violations(
    graph,
    [
      'react',
      '@omniviewdev/kit',
      '@omniviewdev/runtime/ui/v2',
      '@omniviewdev/runtime/ui/extensions/v2',
    ],
    packed.directory,
  );
  for (const file of graph.files) {
    const relative = path.relative(packed.directory, file);
    if (!relative.startsWith(`pages-v1${path.sep}`) || !relative.endsWith('.d.ts')) {
      problems.push(`pages-v1 imports a file outside its declaration directory: ${relative}`);
    }
  }
  for (const { path: file } of packed.files) {
    if (file.startsWith('pages-v1/') && !file.endsWith('.d.ts')) {
      problems.push(`pages-v1 ships a non-declaration file: ${file}`);
    }
  }
  assert.deepEqual(problems, [], 'packed pages declaration graph');

  pack(path.resolve(runtime, '../kit'));
  // Use the installed third-party packages for React and the existing data entry's query types.
  for (const name of ['react', '@types/react', '@tanstack/react-query']) {
    linkPackage(name, path.dirname(require.resolve(`${name}/package.json`)));
  }
  // The contract's types and the test entry of the same pack: a plugin's code and its tests are one program.
  const fixtures = ['pages-v1-author.ts', 'testing-author.ts'].map((name) => {
    const fixture = path.join(base, name);
    copyFileSync(path.join(import.meta.dirname, 'fixtures', name), fixture);
    return fixture;
  });
  const program = ts.createProgram(fixtures, {
    target: ts.ScriptTarget.ES2023,
    lib: ['lib.es2023.d.ts', 'lib.dom.d.ts', 'lib.dom.iterable.d.ts'],
    module: ts.ModuleKind.ESNext,
    moduleResolution: ts.ModuleResolutionKind.Bundler,
    types: [],
    strict: true,
    exactOptionalPropertyTypes: true,
    noUncheckedIndexedAccess: true,
    verbatimModuleSyntax: true,
    skipLibCheck: false,
    noEmit: true,
  });
  const diagnostics = ts.getPreEmitDiagnostics(program);
  if (diagnostics.length > 0) {
    throw new Error(
      ts.formatDiagnosticsWithColorAndContext(diagnostics, {
        getCanonicalFileName: (file) => file,
        getCurrentDirectory: () => base,
        getNewLine: () => ts.sys.newLine,
      }),
    );
  }
  console.log('ui/pages/v1 and ui/testing: packed runtime and Kit typecheck in a strict consumer');
} finally {
  rmSync(base, { recursive: true, force: true });
}
