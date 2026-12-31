/**
 * Run after the build: the curated entry `@omniviewdev/runtime/ui/v2` must be what its manifest says, and no UI library beside the kit may be
 * reachable from it, in any form a plugin meets it in:
 *
 *   - `exports["./ui/v2"]` names its three targets, and each exists
 *   - source: `src/ui/v2.ts` and every file it imports
 *   - declarations: `dist/ui-v2/ui/v2.d.ts` (what a plugin's type check reads) and everything it imports; the main program's own `dist/ui/v2.d.ts`,
 *     which would name the host\'s own entry, is not written
 *   - scripts: `dist/ui/v2.js` and `dist/ui/v2.cjs` with the chunks they import (what a plugin's test run loads)
 *
 * Each form may import React, the data client's own dependencies and nothing else (`ALLOWED`), so a new dependency of the entry is a decision made
 * here. `ui-v2-graph.ts` holds the crawler and its own tests, among them the probe that this check can fail.
 *
 *   node scripts/check-ui-v2.ts          after `pnpm run build`
 */
import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { gzipSync } from 'node:zlib';
import { crawl, violations, type ModuleGraph } from './ui-v2-graph.ts';

const root = path.resolve(import.meta.dirname, '..');
const dist = path.resolve(root, process.env.OMNIVIEW_BUILD_OUTPUT_DIRECTORY || 'dist');

/**
 * What the entry may import besides its own files: React (and its compiler runtime, which every compiled hook imports), the query client, Wails. The kit is named by its TYPES alone (`import type`, which the source and the declarations show and the scripts do not): the graph helpers return its
 * data types, and the kit's functions that they call are an argument (`GraphKit`). The scripts import nothing of it, since it carries a stylesheet that the stable build's `api` and a plugin's test run must not load (`scripts/ui-flavour.test.mjs`).
 */
const ALLOWED = {
  // The declarations name the types of the hooks' results: the query client's and the kit's data types and the pages' contract (a view opens and keeps parameters in a page's words), what the one component answers (React's `ReactElement`), and nothing of Wails.
  declarations: [
    'react',
    '@tanstack/react-query',
    '@omniviewdev/kit',
    '@omniviewdev/runtime/ui/pages/v1',
  ],
  // The source reads Wails in the generated bindings, the kit's types and the pages' contract's. A bundled build folds its runtime into a chunk, so the scripts do not import it.
  source: [
    'react',
    '@tanstack/react-query',
    '@wailsio/runtime',
    '@omniviewdev/kit',
    '@omniviewdev/runtime/ui/pages/v1',
  ],
  script: [
    'react',
    'react/compiler-runtime',
    'react/jsx-runtime',
    '@tanstack/react-query',
    '@wailsio/runtime',
  ],
} as const;

const manifest = JSON.parse(readFileSync(path.join(root, 'package.json'), 'utf8')) as {
  exports: Record<string, Record<string, string> | undefined>;
};
const entry = manifest.exports['./ui/v2'];
assert.ok(entry !== undefined, 'package.json has no exports["./ui/v2"]');
assert.deepEqual(
  entry,
  { types: './dist/ui-v2/ui/v2.d.ts', import: './dist/ui/v2.js', require: './dist/ui/v2.cjs' },
  'exports["./ui/v2"] names the declarations, the module and the CommonJS file',
);
assert.ok(
  !Object.hasOwn(manifest.exports, './ui/v1'),
  'package.json must not export the previous curated entry',
);

/** `./dist/x` in the manifest is `x` in the directory this build wrote to. */
const inDist = (target: string): string => path.join(dist, target.replace(/^\.\/dist\//, ''));
const problems: string[] = [];
for (const target of Object.values(entry)) {
  if (!existsSync(inDist(target))) {
    problems.push(`exports target ${target} does not exist`);
  }
}

if (existsSync(path.join(dist, 'ui/v2.d.ts'))) {
  problems.push(
    "dist/ui/v2.d.ts exists: the main program emitted it, and its declarations may name the host's own entry (tsconfig.ui-v2.json emits the entry's)",
  );
}

const forms: ReadonlyArray<{
  readonly name: string;
  readonly entry: string;
  readonly allowed: readonly string[];
}> = [
  { name: 'source', entry: path.join(root, 'src/ui/v2.ts'), allowed: ALLOWED.source },
  { name: 'declarations', entry: inDist(entry.types ?? ''), allowed: ALLOWED.declarations },
  { name: 'module', entry: inDist(entry.import ?? ''), allowed: ALLOWED.script },
  { name: 'CommonJS', entry: inDist(entry.require ?? ''), allowed: ALLOWED.script },
];

function scriptSize(graph: ModuleGraph): string {
  let raw = 0;
  let gzip = 0;
  for (const file of graph.files) {
    const contents = readFileSync(file);
    raw += contents.length;
    gzip += gzipSync(contents).length;
  }
  return `, ${String(raw)} B (${String(gzip)} B gzip)`;
}

if (problems.length === 0) {
  for (const { name, entry: file, allowed } of forms) {
    const graph = crawl(file);
    const found = violations(graph, allowed, root);
    problems.push(...found.map((message) => `${name}: ${message}`));
    const size = name === 'source' || name === 'declarations' ? '' : scriptSize(graph);
    console.log(
      `ui/v2 ${name}: ${String(graph.files.length)} files${size}; imports ${[...graph.bare.keys()].join(', ') || 'nothing'}`,
    );
  }
}

// None of these entries is a shared runtime. Contracts packed for a plugin build and outlets bundled for an owner page need no other package. `ui/testing` is what a plugin's tests import: it reads the kit's root (its registry of glyphs
// and statuses, and the link its view double answers) and React (the view double draws), and nothing else: no router, no query client, no host module. Its source is not crawled, since the double names the types of what the host
// reads and a crawl follows a type's import as a module's; its declarations and its module are. The kit has an ES module and no CommonJS file, so `ui/testing` is a module only: its `exports` has no `require` and no `.cjs` is written
// (`vite.config.ts`, `moduleOnly`).
const CONTRACT = ['@omniviewdev/kit'] as const;
const CONTRACT_TYPES = [...CONTRACT, '@omniviewdev/runtime/ui/pages/v1'] as const;
for (const [subpath, source, sourceAllowed, scriptAllowed, commonjs] of [
  ['ui/extensions/v2', 'ui/extensions/v2', [], [], true],
  ['internal/bundle-v1', 'ui/bundle/imports', [], [], true],
  ['internal/extensions-v2', 'ui/extensions/wire', [], [], true],
  [
    'ui/testing',
    'ui/testing',
    [...CONTRACT_TYPES, 'react'],
    [...CONTRACT, 'react', 'react/compiler-runtime'],
    false,
  ],
] as const) {
  const targets = manifest.exports[`./${subpath}`];
  assert.ok(targets, `package.json has no exports["./${subpath}"]`);
  assert.deepEqual(targets, {
    types: `./dist/ui-v2/${source}.d.ts`,
    import: `./dist/${subpath}.js`,
    ...(commonjs ? { require: `./dist/${subpath}.cjs` } : {}),
  });
  const forms: Array<readonly [string, string]> = [
    ['types', inDist(targets.types ?? '')],
    ['module', inDist(targets.import ?? '')],
  ];
  if (subpath !== 'ui/testing') {
    forms.unshift(['source', path.join(root, 'src', `${source}.ts`)]);
  }

  if (commonjs) {
    forms.push(['CommonJS', inDist(targets.require ?? '')]);
  } else if (existsSync(inDist(`./dist/${subpath}.cjs`))) {
    problems.push(
      `${subpath}: dist/${subpath}.cjs exists, and it would require the kit, which has no CommonJS file`,
    );
  }

  for (const [form, file] of forms) {
    if (!existsSync(file)) {
      problems.push(`${subpath}: missing ${path.relative(root, file)}`);
    } else {
      problems.push(
        ...violations(
          crawl(file),
          form === 'module' || form === 'CommonJS' ? scriptAllowed : sourceAllowed,
          root,
        ).map((message) => `${subpath} ${form}: ${message}`),
      );
    }
  }
}

if (problems.length > 0) {
  throw new Error(`Runtime subpath contract failed:\n  ${problems.join('\n  ')}`);
}
