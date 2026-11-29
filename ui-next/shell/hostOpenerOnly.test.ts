import { mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, extname, join, relative, sep } from 'node:path';
import ts from 'typescript';
import { describe, expect, it } from 'vitest';

// The page opens an address outside the app through the host's opener (`AppService.OpenExternalURL`, which checks the scheme, the user information, the host's own servers and the
// length), never through the runtime's own `Browser.OpenURL`, whose validator lets `vscode:`, `ms-msdt:` and `smb:` through and knows nothing of the host's servers.

/** Only a source that holds one of these words can hold a finding, so the syntax tree is built for a handful of files, not the whole repo (the full parse took 3.8 s). */
const MENTIONS = /OpenURL|window(?:\s|\/\*[\s\S]*?\*\/|\/\/[^\n]*\n)*\.(?:\s|\/\*[\s\S]*?\*\/|\/\/[^\n]*\n)*open\b/;

/**
 * The places in a source that name Wails' browser opener: any identifier `OpenURL` or `BrowserOpenURL` (a call, a rename on import `Browser as B`, a destructure `const { OpenURL } = Browser`,
 * a call split across lines) and any `['OpenURL']` string key. Read from the syntax tree, so a comment or a longer word (`OpenURLs`, `openExternalURL`) is not one.
 */
export function directOpenerCalls(source: string, fileName = 'source.tsx'): string[] {
  if (!MENTIONS.test(source)) {
    return [];
  }

  const file = ts.createSourceFile(fileName, source, ts.ScriptTarget.Latest, true, fileName.endsWith('x') ? ts.ScriptKind.TSX : ts.ScriptKind.TS);
  const found: string[] = [];
  const visit = (node: ts.Node): void => {
    const named = (ts.isIdentifier(node) && (node.text === 'OpenURL' || node.text === 'BrowserOpenURL')) || (ts.isStringLiteralLike(node) && node.text === 'OpenURL')
      || (ts.isPropertyAccessExpression(node) && node.name.text === 'open' && ts.isIdentifier(node.expression) && node.expression.text === 'window');
    if (named) {
      found.push(`${file.getLineAndCharacterOfPosition(node.getStart(file)).line + 1}: ${node.parent.getText(file).replace(/\s+/g, ' ').slice(0, 120)}`);
    }

    ts.forEachChild(node, visit);
  };

  visit(file);
  return found;
}

const ROOT = join(import.meta.dirname, '..', '..');
/** Every root the page's code lives in: the app, the legacy app, and the packages a page or a plugin imports (the kit, the runtime, the providers: its `lib` and its `index.ts` that re-exports). A file or a directory. */
export const SOURCES = [
  'ui-next',
  'ui',
  join('packages', 'kit', 'src'),
  join('packages', 'kit-docs', 'src'),
  join('packages', 'omniviewdev-runtime', 'src'),
  join('packages', 'omniviewdev-providers', 'lib'),
  join('packages', 'omniviewdev-providers', 'index.ts'),
];
const SKIPPED_DIRECTORIES = new Set(['node_modules', 'dist', 'bindings', 'e2e', 'probes']);

function sourcesUnder(directory: string): string[] {
  if (statSync(directory).isFile()) {
    return [directory];
  }

  return readdirSync(directory).flatMap((name) => {
    const path = join(directory, name);
    if (statSync(path).isDirectory()) {
      return SKIPPED_DIRECTORIES.has(name) ? [] : sourcesUnder(path);
    }

    return /\.(ts|tsx|js|jsx|mjs)$/.test(name) && !/\.(test|spec)\.(ts|tsx|js|jsx|mjs)$/.test(name) && !name.endsWith('.d.ts') ? [path] : [];
  });
}

/** The direct calls under the given roots of a tree, as `path:line: text`. A root that does not exist in the tree is an error, never an empty scan. */
function pageCallsUnder(tree: string, roots: string[]): string[] {
  return roots.flatMap((source) => sourcesUnder(join(tree, source))).flatMap((file) => directOpenerCalls(readFileSync(file, 'utf8'), file).map((line) => `${relative(tree, file).split(sep).join('/')}:${line}`));
}

describe('the page opens addresses through the host\'s opener', () => {
  it('finds a direct call of the runtime\'s browser opener, and not a comment that names it (the control of the scan)', () => {
    expect(directOpenerCalls('await Browser.OpenURL(url);')).toHaveLength(1);
    expect(directOpenerCalls('onClick={() => { void Browser.OpenURL(x); }}')).toHaveLength(1);
    expect(directOpenerCalls('export const BrowserOpenURL = (url) => BrowserOpenURL(url);')).toHaveLength(2);
    expect(directOpenerCalls(' * the host\'s own call (`Browser.OpenURL`), which opens it')).toHaveLength(0);
    expect(directOpenerCalls('// Browser.OpenURL(url) is what it was')).toHaveLength(0);
    expect(directOpenerCalls('/* Browser.OpenURL(url)\n */ await openExternalURL(url);')).toHaveLength(0);
    expect(directOpenerCalls('await openExternalURL(url); const OpenURLs = 1;')).toHaveLength(0);
    expect(directOpenerCalls('window.open(url, \'_blank\');')).toHaveLength(1);
    expect(directOpenerCalls('// window.open(url)')).toHaveLength(0);
    expect(directOpenerCalls('window/* c */.open(url);')).toHaveLength(1);
    expect(directOpenerCalls('window // c\n  .open(url);')).toHaveLength(1);
  });

  it('finds the three shapes a line pattern missed: a renamed import, a destructure, a call split across lines', () => {
    expect(directOpenerCalls('import { Browser as B } from \'@wailsio/runtime\';\nvoid B.OpenURL(url);')).toHaveLength(1);
    expect(directOpenerCalls('import { OpenURL as open } from \'@wailsio/runtime/browser\';')).toHaveLength(1);
    expect(directOpenerCalls('const { OpenURL } = Browser;\nOpenURL(url);')).toHaveLength(2);
    expect(directOpenerCalls('await Browser\n  .OpenURL(\n    url,\n  );')).toHaveLength(1);
    expect(directOpenerCalls('await Browser[\'OpenURL\'](url);')).toHaveLength(1);
  });

  it('scans the kit, the kit docs and the providers\' index: a call planted in each root is found (the control of the roots)', () => {
    const tree = mkdtempSync(join(tmpdir(), 'host-opener-roots-'));
    try {
      for (const source of SOURCES) {
        const path = join(tree, source);
        if (extname(source) === '') {
          mkdirSync(path, { recursive: true });
          writeFileSync(join(path, 'planted.tsx'), 'void Browser.OpenURL(url);\n');
        } else {
          mkdirSync(dirname(path), { recursive: true });
          writeFileSync(path, 'void Browser.OpenURL(url);\n');
        }
      }

      const found = pageCallsUnder(tree, SOURCES).map((call) => call.split(':')[0]);
      expect(found).toEqual(expect.arrayContaining(['packages/kit/src/planted.tsx', 'packages/kit-docs/src/planted.tsx', 'packages/omniviewdev-providers/index.ts', 'packages/omniviewdev-providers/lib/planted.tsx', 'packages/omniviewdev-runtime/src/planted.tsx', 'ui-next/planted.tsx', 'ui/planted.tsx']));
      expect(found).toHaveLength(SOURCES.length);
    } finally {
      rmSync(tree, { recursive: true, force: true });
    }
  });

  it('has no page code that calls Browser.OpenURL, in any root, and every root exists', () => {
    for (const source of SOURCES) {
      expect(statSync(join(ROOT, source)).isDirectory() || statSync(join(ROOT, source)).isFile()).toBe(true);
    }

    expect(pageCallsUnder(ROOT, SOURCES)).toEqual([]);
  });
});
