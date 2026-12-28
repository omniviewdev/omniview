import { readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

// The model keeps its rules independent of React and the DOM. The shared text matcher has no UI dependencies.

const directory = path.dirname(fileURLToPath(import.meta.url));
const sources = readdirSync(directory)
  .filter((name) => name.endsWith('.ts') && !name.endsWith('.test.ts'))
  .map((name) => ({ name, text: readFileSync(path.join(directory, name), 'utf8') }));

const imports = (text: string) =>
  [...text.matchAll(/(?:^|\n)\s*(?:import|export)\b[^;]*?\bfrom\s+'([^']+)'/g)].map(
    (match) => match[1] ?? '',
  );

/** What the palette model may take from its neighbours in `core`: the tab model's plain data helpers, its route, its subject and its modifier rule, and the shell's saver. Nothing from the tree above. */
const NEIGHBOURS = [
  '../tabs/json',
  '../tabs/persist',
  '../tabs/route',
  '../tabs/subject',
  '../tabs/types',
  '../tabs/disposition',
  '../saver',
];
const KIT_MATCH: Readonly<Record<string, true | undefined>> = {
  highlightText: true,
  scoreExactTextMatch: true,
  scoreTextMatch: true,
  searchWords: true,
  splitMatchedText: true,
  TextMatchFields: true,
  TextMatchPart: true,
  TextMatchRange: true,
};
const kitImports = /^import (?:type )?\{([^}]+)\} from '@omniviewdev\/kit';$/gm;

describe("the model's sources", () => {
  it('imports only its siblings, the plain helpers of core, and the shared text matcher', () => {
    expect(sources.length).toBeGreaterThan(8);
    for (const { name, text } of sources.filter((source) => source.name !== 'testing.ts')) {
      const checked = text.replace(kitImports, (declaration: string, members: string) =>
        members
          .split(',')
          .map((member) => member.trim())
          .filter(Boolean)
          .every((member) => KIT_MATCH[/^(?:type )?(\w+)/.exec(member)?.[1] ?? ''] === true)
          ? ''
          : declaration,
      );
      const foreign = imports(checked).filter(
        (specifier) => !specifier.startsWith('./') && !NEIGHBOURS.includes(specifier),
      );
      expect({ name, foreign }).toEqual({ name, foreign: [] });
    }
  });

  it('touch no browser global: no document, window, navigator, storage or animation frame', () => {
    // A global is a bare name: not a string, not a property (`row.location`), not a comment.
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

  it("read no timer but the scheduler they are given, and the platform's only as its default", () => {
    for (const { name, text } of sources.filter(
      (source) => !['store.ts', 'testing.ts', 'types.ts'].includes(source.name),
    )) {
      const code = text.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, '');
      expect({
        name,
        found: /(?<![.\w])(?:setTimeout|clearTimeout|setInterval|performance|Date\.now)\b/.exec(
          code,
        )?.[0],
      }).toEqual({ name, found: undefined });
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
