import assert from 'node:assert/strict';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import test from 'node:test';

import ts from 'typescript';

import { keptReads, problemsOf } from './reads.mjs';

const SOURCE = `
type Places = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly here: () => string;
  readonly has: (id: string) => boolean;
  readonly maybe?: () => string;
  readonly all: ReadonlyArray<() => string>;
  readonly several?: { readonly label: () => string };
  readonly rows: Readonly<Record<string, { readonly label: () => string }>>;
};
type Format = { readonly word: (text: string) => string };
declare function useSyncExternalStore<T>(subscribe: Places['subscribe'], read: () => T): T;
`;

/** The calls that are reported of a file that holds `component`. */
function reported(component) {
  const root = mkdtempSync(path.join(tmpdir(), 'compiled-reads-'));
  try {
    const file = path.join(root, 'Part.tsx');
    writeFileSync(file, SOURCE + component);
    const program = ts.createProgram([file], {
      strict: true,
      jsx: ts.JsxEmit.Preserve,
      target: ts.ScriptTarget.ESNext,
    });
    return keptReads(program, [file], root).map(({ call }) => call);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
}

test('a store that is asked by a plain call in a component is reported, and so is a part of one', () => {
  assert.deepEqual(
    reported(`export function Part({ places, open }: { places: Places; open: boolean }) {
      const at = places.here();
      const label = open ? places.several?.label() : undefined;
      return <p title={label}>{at}</p>;
    }`),
    ['places.here()', 'places.several?.label()'],
  );
});

test('a store that is asked for each item of a list while the list is drawn is reported', () => {
  assert.deepEqual(
    reported(`export function Part({ places, ids }: { places: Places; ids: readonly string[] }) {
      const open = ids.filter((id) => places.has(id)).length;
      return <ul title={String(open)}>{ids.map((id) => <li key={id} title={ids.some((one) => places.has(one + id)) ? places.here() : id} />)}</ul>;
    }`),
    ['places.has(id)', 'places.has(one + id)', 'places.here()'],
  );
});

test('a store that is asked by any other call that runs its callback at once is reported', () => {
  assert.deepEqual(
    reported(`export function Part({ places, ids }: { places: Places; ids: readonly string[] }) {
      const last = ids.findLastIndex((id) => places.has(id));
      const all = ids.reduceRight<string[]>((said, one) => (places.has(one) ? [...said, one] : said), []);
      return <ul title={all.join() + String(last)}>{Array.from(ids, (each) => <li key={each} title={String(places.has(each))} />)}</ul>;
    }`),
    ['places.has(id)', 'places.has(one)', 'places.has(each)'],
  );
});

test('a store that is asked by a name in brackets is reported', () => {
  assert.deepEqual(
    reported(`export function Part({ places, open, how }: { places: Places; open: boolean; how: 'here' }) {
      const at = places['here']();
      const now = open ? places['here']() : '';
      const then = open ? places[how]() : '';
      return <p title={now + then}>{at}{places[how]()}</p>;
    }`),
    ["places['here']()", "places['here']()", 'places[how]()', 'places[how]()'],
  );
});

test('a store that is asked by a call that is wrapped, or by a name that is put together, is reported', () => {
  assert.deepEqual(
    reported(`export function Part({ places, open }: { places: Places; open: boolean }) {
      const name = 'here';
      const maybe = places.maybe!();
      const at = (places.here)();
      const known = open ? places[name]() : '';
      const first = open ? places.all[0]!() : '';
      return <p title={maybe} lang={at}>{known}{first}</p>;
    }`),
    ['places.maybe!()', '(places.here)()', 'places[name]()', 'places.all[0]!()'],
  );
});

test('a part of a store that is found by its key is reported', () => {
  assert.deepEqual(
    reported(`export function Part({ places, id }: { places: Places; id: string }) {
      return <p title={places.rows['one']!.label()}>{places.rows[id]?.label()}</p>;
    }`),
    ["places.rows['one']!.label()", 'places.rows[id]?.label()'],
  );
});

test('a store whose type is not known ends the run: it could be any object', () => {
  assert.throws(
    () =>
      reported(
        'export function Part({ places }: { places: any }) {\n  return <p>{places.here()}</p>;\n}',
      ),
    /Part\.tsx:\d+ `places` is `any`, .*: give it a type\.$/,
  );
});

test('a store that is followed, a component that is not compiled, a press and an object that cannot be followed are not', () => {
  assert.deepEqual(
    reported(`export function Followed({ places }: { places: Places }) {
      return <p>{useSyncExternalStore(places.subscribe, () => places.here())}</p>;
    }
    export function Uncompiled({ places }: { places: Places }) {
      'use no memo';
      useSyncExternalStore(places.subscribe, places.here);
      return <p>{places.here()}</p>;
    }
    export function Pressed({ places, go }: { places: Places; go: (to: string) => void }) {
      return <ul>{['a', 'b'].map((id) => <li key={id} onClick={() => { go(places.here() + id); }}>Go</li>)}</ul>;
    }
    export function Plain({ format, text }: { format: Format; text: string }) {
      return <p>{format.word(text)}</p>;
    }`),
    [],
  );
});

test('the list lets a known read pass as often as it says, and a read that is gone has to leave it', () => {
  const read = { file: 'Part.tsx', line: 3, call: 'places.here()' };
  const known = { 'Part.tsx': { 'places.here()': 1 } };
  assert.deepEqual(problemsOf([read], known), []);
  assert.match(
    problemsOf([read, { ...read, line: 9 }], known).join('\n'),
    /^Part\.tsx:9 `places\.here\(\)` .*useSyncExternalStore.*$/,
  );
  assert.match(
    problemsOf([], known).join('\n'),
    /^Part\.tsx `places\.here\(\)` .*take it off the list.*$/,
  );
});
