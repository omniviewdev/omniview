import { readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

// The page context model is pure TypeScript: no React, no DOM, no plugin host. A model that imports a framework cannot be run in a worker, in a plain test, or by another UI; one that imports the plugin host knows a plugin.

const directory = path.dirname(fileURLToPath(import.meta.url));
const sources = readdirSync(directory)
  .filter((name) => name.endsWith('.ts') && !name.endsWith('.test.ts') && !name.endsWith('.bench.ts'))
  .map((name) => ({ name, text: readFileSync(path.join(directory, name), 'utf8') }));

const imports = (text: string) => [...text.matchAll(/(?:^|\n)\s*(?:import|export)\b[^;]*?\bfrom\s+'([^']+)'/g)].map((match) => match[1] ?? '');

/** What the model may take from its neighbours: the tab model's types, store and plain helpers, and the runtime's subject (source path, not a public entry: it is not exported). */
const NEIGHBOURS = [
  '../tabs/store',
  '../tabs/types',
  '../tabs/json',
  '../../../../packages/omniviewdev-runtime/src/resource/v2/subject',
];

describe('the page context model\'s sources', () => {
  it('import nothing but their own siblings, the tab model and the runtime\'s subject', () => {
    expect(sources.length).toBeGreaterThanOrEqual(6);
    for (const { name, text } of sources) {
      const foreign = imports(text).filter((specifier) => !specifier.startsWith('./') && !NEIGHBOURS.includes(specifier));
      expect({ name, foreign }).toEqual({ name, foreign: [] });
    }
  });

  it('touch no browser global and no timer', () => {
    const globals = /(?<![.\w])(?:document|window|navigator|location|localStorage|sessionStorage|requestAnimationFrame|setTimeout|setInterval|queueMicrotask|HTMLElement)\b(?!\s*:)/;
    for (const { name, text } of sources) {
      const code = text.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, '').replace(/'(?:[^'\\\n]|\\.)*'/g, '\'\'');
      expect({ name, found: globals.exec(code)?.[0] }).toEqual({ name, found: undefined });
    }
  });

  it('know no plugin: nothing chooses by a plugin id, a resource type or a resource key', () => {
    for (const { name, text } of sources) {
      const code = text.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, '');
      expect({ name, plugin: /acme|widgets|gadgets|fixture-plugin/i.exec(code)?.[0] }).toEqual({ name, plugin: undefined });
    }
  });
});
