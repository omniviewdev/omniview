import { readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

// The core is pure TypeScript: no React, no DOM, no kit, no runtime, no host binding, no timer, no console. A model that imports a framework cannot be run in a worker or a plain test, a core that reads a clock decides by the wall clock, and a core
// that logs could print what a credential carries. Each check is a function over the text of a source, and each has a negative control: a text that breaks the rule must be caught by the same function, or the check proves nothing.

const directory = path.dirname(fileURLToPath(import.meta.url));
const sources = readdirSync(directory)
  .filter((name) => name.endsWith('.ts') && !name.endsWith('.test.ts'))
  .map((name) => ({ name, text: readFileSync(path.join(directory, name), 'utf8') }));

const imports = (text: string): string[] =>
  [...text.matchAll(/(?:^|\n)\s*(?:import|export)\b[^;]*?\bfrom\s+'([^']+)'/g)].map(
    (match) => match[1] ?? '',
  );

/** What the core may take from the shell's own core: the one text gate every plugin's text goes through. Nothing from the tree above. */
const NEIGHBOURS = ['../../core/notices/text'];

const foreign = (text: string): string[] =>
  imports(text).filter(
    (specifier) => !specifier.startsWith('./') && !NEIGHBOURS.includes(specifier),
  );

const code = (text: string): string =>
  text.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, '');

/** A global is a bare name: not a string, not a property (`row.location`), not a comment. */
const browserGlobal = (text: string): string | undefined => {
  const stripped = code(text)
    .replace(/'(?:[^'\\\n]|\\.)*'/g, "''")
    .replace(/`(?:[^`\\]|\\.)*`/g, '``');
  return /(?<![.\w])(?:document|window|navigator|location|localStorage|sessionStorage|requestAnimationFrame|HTMLElement|globalThis)\b(?!\??\s*:)/.exec(
    stripped,
  )?.[0];
};

const timer = (text: string): string | undefined =>
  /(?<![.\w])(?:setTimeout|clearTimeout|setInterval|clearInterval|queueMicrotask|performance|Date\.now|console)\b/.exec(
    code(text),
  )?.[0];

/** Text of the old per-connection credential system and a plugin's own words: the core knows no plugin. */
const plugin = (text: string): string | undefined =>
  /acme|atlas|borealis|cirrus|delta-vault/i.exec(code(text))?.[0];

describe("the core's sources", () => {
  it("import nothing but their own siblings and the shell's text gate", () => {
    expect(sources.length).toBeGreaterThanOrEqual(8);
    for (const { name, text } of sources) {
      expect({ name, foreign: foreign(text) }).toEqual({ name, foreign: [] });
    }
  });

  it('touch no browser global', () => {
    for (const { name, text } of sources) {
      expect({ name, found: browserGlobal(text) }).toEqual({ name, found: undefined });
    }
  });

  it('read no timer, no clock and no console: the core decides by what it is given', () => {
    for (const { name, text } of sources) {
      expect({ name, found: timer(text) }).toEqual({ name, found: undefined });
    }
  });

  it('know no plugin', () => {
    for (const { name, text } of sources) {
      expect({ name, plugin: plugin(text) }).toEqual({ name, plugin: undefined });
    }
  });
});

describe('negative controls: each check catches what it is named for', () => {
  it('a framework, the kit, the runtime or a tree above the shell is foreign, and the text gate is not', () => {
    expect(foreign("import { useState } from 'react';")).toEqual(['react']);
    expect(foreign("import type { StatusRole } from '@omniviewdev/kit';")).toEqual([
      '@omniviewdev/kit',
    ]);
    expect(foreign("import { parseAppError } from '@omniviewdev/runtime/ui/v2';")).toEqual([
      '@omniviewdev/runtime/ui/v2',
    ]);
    expect(foreign("export { x } from '../store';")).toEqual(['../store']);
    expect(
      foreign("import { line } from '../../core/notices/text';\nimport { y } from './types';"),
    ).toEqual([]);
  });

  it('a browser global is found, and a property or a string of the same name is not', () => {
    expect(browserGlobal('const x = document.body;')).toBe('document');
    expect(browserGlobal('const y = window;')).toBe('window');
    expect(browserGlobal('const z = row.location;')).toBeUndefined();
    expect(browserGlobal("const s = 'document';")).toBeUndefined();
    expect(browserGlobal('// the document of the window')).toBeUndefined();
  });

  it('a timer, a clock and the console are found, and a method of another object of the same name is not', () => {
    expect(timer('setTimeout(run, 10);')).toBe('setTimeout');
    expect(timer('const t = Date.now();')).toBe('Date.now');
    expect(timer('console.log(row);')).toBe('console');
    expect(timer('scheduler.setTimeout(run, 10);')).toBeUndefined();
  });

  it("a plugin's name is found", () => {
    expect(plugin("const owner = 'atlas';")).toBe('atlas');
    expect(plugin("const owner = 'cloud';")).toBeUndefined();
  });
});
