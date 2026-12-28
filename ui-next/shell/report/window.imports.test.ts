import { mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, relative, resolve, sep } from 'node:path';
import { describe, expect, it } from 'vitest';

// The Report a problem window loads no plugin code (plan 05 section 2.8, plan 01 section 2.11). A plugin runs in the main window's realm and could read the draft the window shows, which holds the logs a person is about to share, so the window
// is a window of its own whose page imports no plugin loader and no plugin host. This walks every module the window's chunk can reach, static imports and dynamic ones, and fails on any that is a plugin's: nothing under `ui-next/plugins`.

const ROOT = resolve(import.meta.dirname, '..', '..', '..');
const ENTRY = join(ROOT, 'ui-next', 'shell', 'report', 'window.tsx');
const RUNTIME = join(ROOT, 'packages', 'omniviewdev-runtime', 'src');

/** The package specifiers the page's own build resolves to source (`vite.config.ts`, `resolve.alias`): the walk follows them into the packages. */
const ALIASES: Readonly<Record<string, string>> = {
  '@omniviewdev/runtime/api': join(RUNTIME, 'api.ts'),
  '@omniviewdev/runtime/models': join(RUNTIME, 'models.ts'),
  '@omniviewdev/runtime/runtime': join(RUNTIME, 'runtime.ts'),
  '@omniviewdev/kit': join(ROOT, 'packages', 'kit', 'src', 'index.ts'),
};

/** What a module of the window must never be: a module of the plugin host or loader. The runtime's root entry is the plugin-facing hook layer, and is as forbidden. */
const FORBIDDEN_DIRECTORY = `${join(ROOT, 'ui-next', 'plugins')}${sep}`;
const FORBIDDEN_SPECIFIERS = new Set(['@omniviewdev/runtime', '@omniviewdev/vite-plugin']);

const SPECIFIER = /(?:\bfrom\s*|\bimport\s*\(\s*|\bimport\s+)(['"])([^'"\n]+)\1/g;
const EXTENSIONS = ['', '.ts', '.tsx', '.js', '.mjs', '/index.ts', '/index.tsx', '/index.js'];

function resolveFile(from: string, specifier: string): string | undefined {
  const base = specifier.startsWith('.') ? resolve(dirname(from), specifier) : ALIASES[specifier];
  if (base === undefined) {
    return undefined;
  }

  for (const extension of EXTENSIONS) {
    const candidate = `${base}${extension}`;
    try {
      if (statSync(candidate).isFile()) {
        return candidate;
      }
    } catch {
      // Try the next spelling.
    }
  }

  return undefined;
}

/** Every module the entry reaches, and every bare specifier it names that the walk does not follow, as `file -> specifier`. */
export function reachable(
  entry: string,
  forbiddenDirectory = FORBIDDEN_DIRECTORY,
): { readonly files: ReadonlySet<string>; readonly violations: readonly string[] } {
  const files = new Set<string>();
  const violations: string[] = [];
  const queue = [entry];
  while (queue.length > 0) {
    const file = queue.pop()!;
    if (files.has(file)) {
      continue;
    }

    files.add(file);
    if (file.startsWith(forbiddenDirectory)) {
      violations.push(relative(ROOT, file));
      continue;
    }

    if (!/\.(ts|tsx|js|mjs)$/.test(file)) {
      continue;
    }

    for (const match of readFileSync(file, 'utf8').matchAll(SPECIFIER)) {
      const specifier = match[2];
      if (FORBIDDEN_SPECIFIERS.has(specifier)) {
        violations.push(`${relative(ROOT, file)} -> ${specifier}`);
        continue;
      }

      const next = resolveFile(file, specifier);
      if (next !== undefined) {
        queue.push(next);
      }
    }
  }

  return { files, violations };
}

describe('the Report a problem window loads no plugin code', () => {
  it('reaches no module of the plugin host or loader from its chunk', () => {
    const { files, violations } = reachable(ENTRY);
    expect(violations).toEqual([]);
    // Not vacuous: the walk reached the window's own modules, the runtime's bindings and the kit.
    const names = [...files].map((file) => relative(ROOT, file).split(sep).join('/'));
    expect(names).toEqual(
      expect.arrayContaining([
        'ui-next/shell/report/window.tsx',
        'ui-next/shell/report/runtime.ts',
        'ui-next/shell/report/hostReportClient.ts',
        'packages/omniviewdev-runtime/src/api.ts',
        'packages/kit/src/index.ts',
      ]),
    );
    expect(files.size).toBeGreaterThan(50);
  });

  it('finds a plugin module behind a relative import, a dynamic import and a re-export (the control of the walk)', () => {
    const dir = mkdtempSync(join(tmpdir(), 'report-imports-'));
    try {
      const forbidden = join(dir, 'plugins');
      mkdirSync(join(forbidden, 'loader'), { recursive: true });
      writeFileSync(join(forbidden, 'loader', 'load.ts'), 'export const load = 1;\n');
      writeFileSync(join(dir, 'a.ts'), "export * from './b';\n");
      writeFileSync(
        join(dir, 'b.ts'),
        "export async function f() { return import('./plugins/loader/load'); }\n",
      );
      writeFileSync(
        join(dir, 'c.ts'),
        "import { x } from '@omniviewdev/runtime';\nexport const y = x;\n",
      );
      expect(reachable(join(dir, 'a.ts'), `${forbidden}${sep}`).violations).toEqual([
        relative(ROOT, join(forbidden, 'loader', 'load.ts')),
      ]);
      expect(reachable(join(dir, 'c.ts'), `${forbidden}${sep}`).violations).toEqual([
        `${relative(ROOT, join(dir, 'c.ts'))} -> @omniviewdev/runtime`,
      ]);
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });
});
