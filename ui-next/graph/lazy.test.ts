import { existsSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import ts from 'typescript';
import { describe, expect, it } from 'vitest';

// The Graph page's body is a chunk of its own (`body.ts`, loaded by `lazyBody` in `page.tsx`), so that the window's entry holds only what registers the page and restores a tab of it. This reads the sources and follows the static imports of the
// window's frame the way the bundler does (a dynamic `import()` starts another chunk and is not followed, and neither is a type): the files of this area that the entry holds are exactly the ones below. A file added to the list is added to every window's entry,
// which is a decision to make here, and not a side effect of an import.

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const ENTRIES = ['ui-next/main.tsx', 'ui-next/App.tsx'] as const;

/** What the entry holds of this area, and why. */
const EAGER: readonly string[] = [
  'ui-next/graph/index.ts', // the registration and the offer, which `PluginHost` and `PluginHostScreen` read
  'ui-next/graph/offer.ts',
  'ui-next/graph/page.tsx', // the page's definition and the loading of its body
  'ui-next/graph/pageWords.ts',
  'ui-next/graph/recordingActivity.ts', // the status bar's task, shared by the Graph page and the detail pages
  'ui-next/graph/route.ts', // what a tab and a link say, read to restore a tab and to name it
];

/** The relative specifiers that a file's text imports or re-exports from at load time, read with the compiler's own parser: a statement that names a module, whichever its quotes, lines or form, unless the whole statement is a type. */
function staticImportsOf(text: string): string[] {
  const source = ts.createSourceFile(
    'file.tsx',
    text,
    ts.ScriptTarget.Latest,
    false,
    ts.ScriptKind.TSX,
  );
  return source.statements.flatMap((statement) => {
    const named = ts.isImportDeclaration(statement)
      ? statement.importClause?.isTypeOnly !== true
      : ts.isExportDeclaration(statement) && !statement.isTypeOnly;
    const specifier =
      ts.isImportDeclaration(statement) || ts.isExportDeclaration(statement)
        ? statement.moduleSpecifier
        : undefined;
    return named &&
      specifier !== undefined &&
      ts.isStringLiteral(specifier) &&
      specifier.text.startsWith('.')
      ? [specifier.text]
      : [];
  });
}

function resolved(from: string, specifier: string): string | undefined {
  const base = path.posix.normalize(path.posix.join(path.posix.dirname(from), specifier));
  return [`${base}.ts`, `${base}.tsx`, `${base}/index.ts`, `${base}/index.tsx`, base].find(
    (candidate) => /\.tsx?$/.test(candidate) && existsSync(path.join(root, candidate)),
  );
}

/** Every file that `files` reach through static imports of relative paths. */
function closureOf(files: readonly string[]): ReadonlySet<string> {
  const seen = new Set<string>();
  const pending = [...files];
  for (let file = pending.pop(); file !== undefined; file = pending.pop()) {
    if (seen.has(file)) {
      continue;
    }

    seen.add(file);
    const text = readFileSync(path.join(root, file), 'utf8');
    for (const specifier of staticImportsOf(text)) {
      const next = resolved(file, specifier);
      if (next !== undefined) {
        pending.push(next);
      }
    }
  }

  return seen;
}

describe('the reading of static imports', () => {
  it('finds every form that the bundler loads with the file: either quote, several lines, side effects, re-exports and mixed type imports', () => {
    const text = [
      'import a from "./double";',
      'import { b,',
      '  c } from "./lines";',
      "import './effect';",
      "export * from './star';",
      'export { d } from "./reexport";',
      "import e, { type F } from './mixed';",
      "import * as g from './everything';",
      "/* import h from './commented'; */",
      'const note = "import i from \'./quoted\'";',
    ].join('\n');

    expect(staticImportsOf(text).sort()).toEqual([
      './double',
      './effect',
      './everything',
      './lines',
      './mixed',
      './reexport',
      './star',
    ]);
  });

  it('leaves what the bundler does not load with the file: types and dynamic imports', () => {
    const text = [
      "import type { A } from './type';",
      'import { type B } from "./only-types";',
      "export type { C } from './type-export';",
      "const later = async () => import('./dynamic');",
    ].join('\n');

    // `import { type B }` is kept as a side-effect import by `verbatimModuleSyntax`, so it is read as one: the check errs towards the entry holding more.
    expect(staticImportsOf(text)).toEqual(['./only-types']);
  });
});

describe("the window's entry", () => {
  const held = [...closureOf(ENTRIES)].filter((file) => file.startsWith('ui-next/graph/')).sort();

  it('holds the registration of the Graph page and its route, and none of its body', () => {
    expect(held).toEqual([...EAGER].sort());
  });

  it('reaches the body only through a dynamic import', () => {
    expect(readFileSync(path.join(root, 'ui-next/graph/index.ts'), 'utf8')).toMatch(
      /lazyBody\(async \(\) => import\('\.\/body'\)\)/,
    );
    expect(closureOf(['ui-next/graph/body.ts'])).toContain('ui-next/graph/view/GraphPage.tsx');
  });
});
