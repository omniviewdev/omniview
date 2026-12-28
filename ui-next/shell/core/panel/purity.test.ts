import { readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

// The model is pure TypeScript: no React, no DOM, no other tree. A model that imports a framework cannot be run in a worker, in a plain test, or by another UI.

const directory = path.dirname(fileURLToPath(import.meta.url));
const sources = readdirSync(directory)
  .filter((name) => name.endsWith('.ts') && !name.endsWith('.test.ts'))
  .map((name) => ({ name, text: readFileSync(path.join(directory, name), 'utf8') }));

const imports = (text: string) =>
  [...text.matchAll(/(?:^|\n)\s*(?:import|export)\b[^;]*?\bfrom\s+'([^']+)'/g)].map(
    (match) => match[1] ?? '',
  );

/**
 * What the panel model may take from its neighbours in `core`: the tab model's plain data helpers, context, route and subject, the title's cut, and the shell's saver. Nothing from the tree above. The kit's splitter
 * entry has the arithmetic of a separator's keys and no framework (the kit's `check-dist` fails if it reaches one).
 */
const NEIGHBOURS = [
  '@omniviewdev/kit/splitter',
  '../tabs/context',
  '../tabs/json',
  '../tabs/persist',
  '../tabs/route',
  '../tabs/subject',
  '../tabs/types',
  '../title',
  '../saver',
];

describe("the model's sources", () => {
  it('import nothing but their own siblings and the plain helpers of core', () => {
    expect(sources.length).toBeGreaterThan(8);
    for (const { name, text } of sources) {
      const foreign = imports(text).filter(
        (specifier) => !specifier.startsWith('./') && !NEIGHBOURS.includes(specifier),
      );
      expect({ name, foreign }).toEqual({ name, foreign: [] });
    }
  });

  it('touch no browser global: no document, window, navigator, storage or animation frame', () => {
    // A global is a bare name: not a string, not a property (`session.location`), not a comment.
    const globals =
      /(?<![.\w])(?:document|window|navigator|location|localStorage|sessionStorage|requestAnimationFrame|HTMLElement)\b(?!\s*:)/;
    for (const { name, text } of sources) {
      const code = text
        .replace(/\/\*[\s\S]*?\*\//g, '')
        .replace(/^\s*\/\/.*$/gm, '')
        .replace(/'(?:[^'\\\n]|\\.)*'/g, "''");
      expect({ name, found: globals.exec(code)?.[0] }).toEqual({ name, found: undefined });
    }
  });

  it('keep test support out of the model', () => {
    for (const { name, text } of sources.filter((source) => source.name !== 'testing.ts')) {
      expect({
        name,
        usesTesting: imports(text).some((specifier) => specifier.includes('testing')),
      }).toEqual({ name, usesTesting: false });
    }
  });

  it("know no plugin: the only owner the model names is the host's", () => {
    for (const { name, text } of sources.filter((source) => source.name !== 'testing.ts')) {
      expect({
        name,
        plugin: /acme|beta|gamma/i.exec(
          text.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, ''),
        )?.[0],
      }).toEqual({ name, plugin: undefined });
    }
  });
});
