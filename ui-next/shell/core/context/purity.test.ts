import { readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

// The page context model is pure TypeScript: no React, no DOM, no plugin host. A model that imports a framework cannot be run in a worker, in a plain test, or by another UI; one that imports the plugin host knows a plugin.

const directory = path.dirname(fileURLToPath(import.meta.url));
const sources = readdirSync(directory)
  .filter(
    (name) => name.endsWith('.ts') && !name.endsWith('.test.ts') && !name.endsWith('.bench.ts'),
  )
  .map((name) => ({ name, text: readFileSync(path.join(directory, name), 'utf8') }));

/**
 * Every module a source names: `import x from 'a'`, `export * from "a"`, a side-effect `import './a'`, a dynamic `import('a')`, and `require('a')`, in single, double or backtick quotes.
 */
const imports = (text: string): string[] => {
  const code = text.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, '');
  const quoted = '([\'"`])([^\'"`\\n]+)\\1';
  const patterns = [
    new RegExp(`(?:^|[\\n;{}])\\s*(?:import|export)\\b[^;]*?\\bfrom\\s*${quoted}`, 'g'),
    new RegExp(`(?:^|[\\n;{}])\\s*import\\s*${quoted}`, 'g'),
    new RegExp(`\\bimport\\s*\\(\\s*${quoted}`, 'g'),
    new RegExp(`\\brequire\\s*\\(\\s*${quoted}`, 'g'),
  ];
  return patterns.flatMap((pattern) => [...code.matchAll(pattern)].map((match) => match[2] ?? ''));
};

/** A source with its comments and its strings taken out, for a search of the code. */
const codeOf = (text: string): string =>
  text
    .replace(/\/\*[\s\S]*?\*\//g, '')
    .replace(/^\s*\/\/.*$/gm, '')
    .replace(/'(?:[^'\\\n]|\\.)*'/g, "''")
    .replace(/"(?:[^"\\\n]|\\.)*"/g, '""')
    .replace(/`(?:[^`\\]|\\.)*`/g, '``');

/** A browser global, a global object that holds them (`globalThis.document`), and a timer: a bare name, not a property of something else and not a member being declared. */
const GLOBALS =
  /(?<![.\w])(?:document|window|self|globalThis|navigator|location|localStorage|sessionStorage|requestAnimationFrame|requestIdleCallback|setTimeout|setInterval|setImmediate|queueMicrotask|HTMLElement)\b(?!\s*:)/;

/** What the model may take from its neighbours: the tab model's types, store and plain helpers, and the runtime's subject (source path, not a public entry: it is not exported). */
const NEIGHBOURS = [
  '../tabs/state',
  '../tabs/store',
  '../tabs/types',
  '../tabs/json',
  '../../../../packages/omniviewdev-runtime/src/resource/v2/subject',
];

describe('the scanner of these tests', () => {
  it('finds a module however it is named', () => {
    const found = imports(`
      import a from './a';
      import { b } from "./b";
      import './side-effect';
      import "./side-effect-double";
      export * from './c';
      export type { D } from "../d";
      import type { E } from '../e';
      const lazy = await import('./lazy');
      const both = require("./required");
      // import ignored from './in-a-comment';
      /* import ignored from './in-a-block'; */
    `);

    expect(found.sort()).toEqual([
      '../d',
      '../e',
      './a',
      './b',
      './c',
      './lazy',
      './required',
      './side-effect',
      './side-effect-double',
    ]);
  });

  it('finds a browser global however it is reached, and no word in a string or a comment', () => {
    for (const code of [
      'document.title',
      'const x = globalThis.document',
      'self.postMessage(1)',
      'window?.open()',
      'setTimeout(() => 1, 5)',
      'queueMicrotask(f)',
    ]) {
      expect(GLOBALS.exec(codeOf(code)), code).not.toBeNull();
    }

    for (const code of [
      'const note = "document"',
      "const note = 'window'",
      'const note = `setTimeout`',
      '// globalThis',
      'a.document',
      'const location: string = ""',
    ]) {
      expect(GLOBALS.exec(codeOf(code)), code).toBeNull();
    }
  });
});

describe("the page context model's sources", () => {
  it("import nothing but their own siblings, the tab model and the runtime's subject", () => {
    expect(sources.length).toBeGreaterThanOrEqual(6);
    for (const { name, text } of sources) {
      const foreign = imports(text).filter(
        (specifier) => !specifier.startsWith('./') && !NEIGHBOURS.includes(specifier),
      );
      expect({ name, foreign }).toEqual({ name, foreign: [] });
    }
  });

  it('touch no browser global and no timer', () => {
    for (const { name, text } of sources) {
      expect({ name, found: GLOBALS.exec(codeOf(text))?.[0] }).toEqual({ name, found: undefined });
    }
  });

  it('know no plugin: nothing chooses by a plugin id, a resource type or a resource key', () => {
    for (const { name, text } of sources) {
      const code = text.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, '');
      expect({ name, plugin: /acme|widgets|gadgets|fixture-plugin/i.exec(code)?.[0] }).toEqual({
        name,
        plugin: undefined,
      });
    }
  });
});
