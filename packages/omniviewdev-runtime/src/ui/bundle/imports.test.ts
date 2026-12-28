import { describe, expect, it } from 'vitest';
import { readDependencies } from './imports';

// What a bundle states about itself before it runs: the dependency list of its first `System.register`. The samples are what Rollup writes for the
// `system` format (the plugin builds' output), minified and not, and what an old-shell bundle looks like to the new one.

const MINIFIED =
  'System.register(["react/compiler-runtime","@omniviewdev/kit","react","react/jsx-runtime"],(function(h,N){"use strict";return{setters:[],execute:(function(){})}}));';
const READABLE = `System.register(['react', 'react/jsx-runtime', './chunk.js'], function (exports, module) {
  'use strict';
  return { setters: [], execute: function () {} };
});`;

const registration = (list: string) => `System.register([${list}],function(){});`;
const quoted = (names: readonly string[]) =>
  registration(names.map((name) => `'${name}'`).join(','));
/** The whole message: nothing of the text that was refused is in it. */
const REFUSED = /^The bundle's dependency list cannot be read\.$/;

describe('the dependencies a bundle declares', () => {
  it('reads a minified registration', () => {
    expect(readDependencies(MINIFIED)).toEqual([
      'react/compiler-runtime',
      '@omniviewdev/kit',
      'react',
      'react/jsx-runtime',
    ]);
  });

  it('reads single quotes, spaces and a local chunk', () => {
    expect(readDependencies(READABLE)).toEqual(['react', 'react/jsx-runtime', './chunk.js']);
  });

  it('reads a registration that follows other code', () => {
    expect(readDependencies(`var __style = 1;\n${MINIFIED}`)).toEqual([
      'react/compiler-runtime',
      '@omniviewdev/kit',
      'react',
      'react/jsx-runtime',
    ]);
  });

  it('reads an empty list', () => {
    expect(
      readDependencies('System.register([],function(e){return{execute:function(){}}});'),
    ).toEqual([]);
  });

  it('reads the dependencies of a named registration', () => {
    expect(readDependencies('System.register("shared://react", ["a"], function(){});')).toEqual([
      'a',
    ]);
  });

  it('answers nothing for a text that registers nothing', () => {
    expect(readDependencies('console.log("hello")')).toBeUndefined();
  });

  it('passes over a mention that is not followed by a list', () => {
    expect(
      readDependencies(`// System.register(name, deps) is the format\n${registration('"a"')}`),
    ).toEqual(['a']);
  });

  it('reads a list over lines with a trailing comma', () => {
    expect(readDependencies(registration('\n  "a",\n  "b",\n'))).toEqual(['a', 'b']);
  });

  it('reads a quote of the other kind and a bracket as part of a name', () => {
    expect(readDependencies(registration(`"./it's.js", './[id].js'`))).toEqual([
      "./it's.js",
      './[id].js',
    ]);
  });
});

describe('the caps of a dependency list', () => {
  const many = (count: number) =>
    Array.from({ length: count }, (_, index) => `./c${String(index)}.js`);

  it('reads 256 names and refuses 257', () => {
    expect(readDependencies(quoted(many(256)))).toHaveLength(256);
    expect(() => readDependencies(quoted(many(257)))).toThrow(REFUSED);
  });

  it('reads a name of 512 characters and refuses one of 513', () => {
    expect(readDependencies(quoted(['x'.repeat(512)]))).toEqual(['x'.repeat(512)]);
    expect(() => readDependencies(quoted(['x'.repeat(513)]))).toThrow(REFUSED);
  });

  it.each([
    ['a bidi override', 'a\u202eb'],
    ['a zero-width space', 'a\u200bb'],
    ['a format character outside the basic plane', 'a\u{e0001}b'],
    ['a newline', 'a\nb'],
    ['a tab', 'a\tb'],
    ['a delete character', 'a\u007fb'],
    ['a line separator', 'a\u2028b'],
  ])('refuses a name with %s', (_, name) => {
    expect(() => readDependencies(quoted([name]))).toThrow(REFUSED);
  });
});

describe('a list that is not all plain strings', () => {
  it.each([
    ['an identifier', 'dependency,"a"', ['a']],
    ['a number', '"a",1', ['a']],
    ['a hole', ',"a"', ['a']],
    ['each part of a joined string', '"react"+"-dom"', ['react', '-dom']],
    ['the names of a nested list and what follows it', '["a"],"b"', ['a', 'b']],
    ['a comment beside a name', '"a",/* "not-a-name" ] */"c" // "nor-this"\n', ['a', 'c']],
    ['a constant template literal', '`react`,"a"', ['react', 'a']],
    ['the strings inside a template that is not constant', '`./${"a"}.js`,"b"', ['a', 'b']],
  ])('reads %s', (_, list, names) => {
    expect(readDependencies(registration(list))).toEqual(names);
  });

  it('reads no list from a registration that does not close: it does not parse, so none of it runs', () => {
    expect(readDependencies('System.register(["a"')).toBeUndefined();
  });

  it('refuses a quote that opens no literal', () => {
    expect(() => readDependencies('System.register(["a')).toThrow(REFUSED);
  });
});

describe('an escaped name', () => {
  it.each([
    ['the ascii charset of a Vite build', '"./\\xDCbersicht-Ab1.js"', './Übersicht-Ab1.js'],
    ['the quote of an unminified Vite build', "'./it\\'s-Ab1.js'", "./it's-Ab1.js"],
    ['a double quote', '"a\\"b"', 'a"b'],
    ['a backslash', '"a\\\\b"', 'a\\b'],
    ['a code unit', '"./\\u002e\\u002e/other.js"', './../other.js'],
    ['a code point', '"./\\u{1F600}.js"', './😀.js'],
    ['a surrogate pair', '"./\\uD83D\\uDE00.js"', './😀.js'],
    ['a constant template literal', '`./a\\`b\\${c}.js`', './a`b${c}.js'],
    ['a line continued with a line feed', '"./a\\\nb.js"', './ab.js'],
    ['a line continued with a carriage return', '"./a\\\rb.js"', './ab.js'],
    ['a line continued with both', "'./a\\\r\nb.js'", './ab.js'],
    ['a line continued with a line separator', '"./a\\\u2028b.js"', './ab.js'],
    ['a line continued with a paragraph separator', '"./a\\\u2029b.js"', './ab.js'],
  ])('is decoded as the bundle reads it: %s', (_, list, name) => {
    expect(readDependencies(registration(list))).toEqual([name]);
  });

  it.each([
    ['a newline escape', '"a\\nb"'],
    ['an octal escape', '"a\\101b"'],
    ['a needless escape', '"a\\/b"'],
    ['a short hex escape', '"a\\x4"'],
    ['a code point out of range', '"a\\u{110000}"'],
    ['an escaped control character', '"a\\x07b"'],
    ['an escaped bidi override', '"a\\u202eb"'],
    ['513 escaped characters', `"${'\\x78'.repeat(513)}"`],
    ['a code point written over 5120 characters', `"\\u{${'0'.repeat(5120)}41}"`],
  ])('is refused with %s', (_, list) => {
    expect(() => readDependencies(registration(list))).toThrow(REFUSED);
  });

  it('counts its 512 characters after decoding', () => {
    expect(readDependencies(registration(`"${'\\u0078'.repeat(512)}"`))).toEqual(['x'.repeat(512)]);
    expect(readDependencies(registration(`"${'x\\\n'.repeat(512)}"`))).toEqual(['x'.repeat(512)]);
  });
});

// A plugin's text, so the reader goes over it once: the work is the characters it looks at, which is bounded by a small multiple of the length
// whatever they are. A reader that rescans does not finish these, or counts far over the bound.
describe('the work of reading', () => {
  const registered = registration('"a"');
  const bar = '/'.repeat(80);
  const heading = [bar, '// File System', bar].join('\n');

  it.each([
    [
      'a heading of slashes in a template, as a minified build keeps it',
      `System.register([],function(e){return{execute:function(){e("doc",\`\n${heading}\n\`)}}});`,
    ],
    ['the same heading as comments', `${heading}\n${registered}`],
    ['5000 slashes', `${'/'.repeat(5000)}\n${registered}`],
    [
      'lines that name an address',
      `${'// see https://example.com//a//b\n'.repeat(2000)}${registered}`,
    ],
    ['System many times in one comment', `/* ${'System '.repeat(20_000)}*/${registered}`],
    ['System many times before an unclosed comment', 'System/*'.repeat(8192)],
    ['regular expressions that do not close', `${'/['.repeat(32_768)}\n${registered}`],
    ['one regular expression full of openings', `var r=/${'/['.repeat(32_768)}]/;${registered}`],
    ['quotes that do not close', `${"'\\".repeat(20_000)}\n${registered}`],
    ['mentions whose name does not close', 'System.register("'.repeat(5000)],
    ['mentions in one comment', `/* ${'System.register("x" '.repeat(5000)}*/`],
    ['a word that only looks like the end', `${registered}${'x.register;'.repeat(5000)}`],
  ])('is linear for %s', (_, source) => {
    const work = { visited: 0 };
    try {
      readDependencies(source, work);
    } catch (refused) {
      expect(refused).toEqual(new Error("The bundle's dependency list cannot be read."));
    }

    expect(work.visited).toBeGreaterThan(0);
    expect(work.visited).toBeLessThanOrEqual(8 * source.length);
  });

  it('reads the list of a bundle whose template holds a heading of slashes', () => {
    expect(
      readDependencies(
        `System.register(["react"],function(e){return{execute:function(){e("doc",\`\n${heading}\n\`)}}});`,
      ),
    ).toEqual(['react']);
  });

  // A large bundle registers once, at its head, and may call other `register`s far into it: none of that is read.
  it('does not read past the last thing that could be a registration', () => {
    expect(
      readDependencies(
        `${registered}\nvar a=${'['.repeat(10_001)};x.registerPoints();x.register();'BlinkMacSystemFont';'System settings'`,
      ),
    ).toEqual(['a']);
  });
});

describe('the nesting a text may hold', () => {
  const nested = (depth: number) =>
    `var a=${'['.repeat(depth)}${']'.repeat(depth)};\n${registration('"a"')}`;

  it('is read to 10000 brackets and refused past them', () => {
    expect(readDependencies(nested(10_000))).toEqual(['a']);
    expect(() => readDependencies(nested(10_001))).toThrow(REFUSED);
    expect(() => readDependencies('System.register(['.repeat(20_000))).toThrow(REFUSED);
    expect(() =>
      readDependencies(registration(`${'['.repeat(10_001)}${']'.repeat(10_001)}`)),
    ).toThrow(REFUSED);
  });
});

// Which registration it is follows SystemJS: `ui-next/plugins/loader/registration.test.ts` holds these readings against SystemJS itself.
describe('the registration that is read', () => {
  it('is not one that a comment or a string mentions', () => {
    expect(
      readDependencies(`/* System.register(["@acme/old"], fn) */\n${registration('"a"')}`),
    ).toEqual(['a']);
    expect(readDependencies(`var note = 'System.register([])';\n${registration('"a"')}`)).toEqual([
      'a',
    ]);
  });

  it('is the last anonymous one', () => {
    expect(readDependencies(`${registration('"a"')}\n${registration('"b"')}`)).toEqual(['b']);
  });

  it('is the first named one when there is one', () => {
    expect(
      readDependencies(
        `System.register("x",["a"],f);System.register("y",["b"],f);${registration('"c"')}`,
      ),
    ).toEqual(['a']);
  });

  it('is not one inside another registration', () => {
    expect(
      readDependencies(
        'System.register(["a"],function(){return{execute:function(){System.register(["b"],f)}}});',
      ),
    ).toEqual(['a']);
  });

  it('is found over spaces and comments between its words', () => {
    expect(readDependencies('System /* a */ . register // b\n ( /* c */ [ "a" ] , f)')).toEqual([
      'a',
    ]);
  });

  // With no registration in the code, the first mention is read, as it always was: a text that was refused for it stays refused.
  it('falls back to the first mention when the code registers nothing', () => {
    expect(readDependencies('// System.register(["@acme/old"], fn)\nconsole.log(1)')).toEqual([
      '@acme/old',
    ]);
  });
});
