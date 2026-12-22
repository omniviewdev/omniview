import { describe, expect, it } from 'vitest';
import { readDependencies } from './imports';

// What a bundle states about itself before it runs: the dependency list of its first `System.register`. The samples are what Rollup writes for the
// `system` format (the plugin builds' output), minified and not, and what an old-shell bundle looks like to the new one.

const MINIFIED = 'System.register(["react/compiler-runtime","@omniviewdev/kit","react","react/jsx-runtime"],(function(h,N){"use strict";return{setters:[],execute:(function(){})}}));';
const READABLE = `System.register(['react', 'react/jsx-runtime', './chunk.js'], function (exports, module) {
  'use strict';
  return { setters: [], execute: function () {} };
});`;

const registration = (list: string) => `System.register([${list}],function(){});`;
const quoted = (names: readonly string[]) => registration(names.map((name) => `'${name}'`).join(','));
/** The whole message: nothing of the text that was refused is in it. */
const REFUSED = /^The bundle's dependency list cannot be read\.$/;

describe('the dependencies a bundle declares', () => {
  it('reads a minified registration', () => {
    expect(readDependencies(MINIFIED)).toEqual(['react/compiler-runtime', '@omniviewdev/kit', 'react', 'react/jsx-runtime']);
  });

  it('reads single quotes, spaces and a local chunk', () => {
    expect(readDependencies(READABLE)).toEqual(['react', 'react/jsx-runtime', './chunk.js']);
  });

  it('reads a registration that follows other code', () => {
    expect(readDependencies(`var __style = 1;\n${MINIFIED}`)).toEqual(['react/compiler-runtime', '@omniviewdev/kit', 'react', 'react/jsx-runtime']);
  });

  it('reads an empty list', () => {
    expect(readDependencies('System.register([],function(e){return{execute:function(){}}});')).toEqual([]);
  });

  it('reads the dependencies of a named registration', () => {
    expect(readDependencies('System.register("shared://react", ["a"], function(){});')).toEqual(['a']);
  });

  it('answers nothing for a text that registers nothing', () => {
    expect(readDependencies('console.log("hello")')).toBeUndefined();
  });

  it('passes over a mention that is not followed by a list', () => {
    expect(readDependencies(`// System.register(name, deps) is the format\n${registration('"a"')}`)).toEqual(['a']);
  });

  it('reads a list over lines with a trailing comma', () => {
    expect(readDependencies(registration('\n  "a",\n  "b",\n'))).toEqual(['a', 'b']);
  });

  it('reads a quote of the other kind and a bracket as part of a name', () => {
    expect(readDependencies(registration(`"./it's.js", './[id].js'`))).toEqual(["./it's.js", './[id].js']);
  });
});

describe('the caps of a dependency list', () => {
  const many = (count: number) => Array.from({ length: count }, (_, index) => `./c${String(index)}.js`);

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

describe('a list the parser does not cover', () => {
  it.each([
    ['an identifier', 'dependency'],
    ['a number', '"a",1'],
    ['a template literal', '`@acme/widgets`'],
    ['a joined string', '"react"+"-dom"'],
    ['a comment', '"a",/* b */"c"'],
    ['a hole', ',"a"'],
    ['two names with no comma', '"a" "b"'],
    ['an escaped name', '"./\\u002e\\u002e/other.js"'],
    ['an escaped quote', '"a\\"b"'],
    ['a string that does not close', '"a'],
    ['a nested list', '["a"]'],
  ])('is refused when it holds %s', (_, list) => {
    expect(() => readDependencies(registration(list))).toThrow(REFUSED);
  });

  it('is refused when the list does not close, however often the text opens one', () => {
    expect(() => readDependencies('System.register(["a"')).toThrow(REFUSED);
    expect(() => readDependencies('System.register(['.repeat(20_000))).toThrow(REFUSED);
  });
});
