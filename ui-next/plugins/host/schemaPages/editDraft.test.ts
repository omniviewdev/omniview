import { jsonToValue, valueToJSON, type Value } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it } from 'vitest';
import {
  DRAFT_TEXT_LIMIT,
  editsOf,
  holdsComment,
  markersOf,
  parseYaml,
  rebase,
  shownPath,
  yamlTextOf,
  type Kept,
} from './editDraft';

const value = (json: unknown): Value => jsonToValue(json);
const parsed = (text: string): Value => {
  const read = parseYaml(text);
  if (!('value' in read)) {
    throw new Error(read.refusal);
  }

  return read.value;
};

const refusal = (text: string): string => {
  const read = parseYaml(text);
  return 'refusal' in read ? read.refusal : '';
};

const stored = value({
  config: { size: 3n, ratio: 0.5, tags: ['a'] },
  phase: 'Spinning',
  owner: 'ada',
});
/** The edits a person made by typing `text` over the YAML of `base`. */
const typed = (base: Value, text: string) => editsOf(parsed(yamlTextOf(base)), parsed(text));

describe('the typed YAML', () => {
  it('keeps whole numbers exactly, past what a double holds, and tells them apart', () => {
    expect(parsed('size: 9007199254740993\nbig: 18446744073709551615\nhalf: 2.0\n')).toEqual({
      kind: 'map',
      value: {
        size: { kind: 'int64', value: '9007199254740993' },
        big: { kind: 'uint64', value: '18446744073709551615' },
        half: { kind: 'double', value: 2 },
      },
    });
    expect(typed(value({ size: 9007199254740993n }), 'size: 9007199254740992\n')).toEqual([
      { path: ['size'], value: { kind: 'int64', value: '9007199254740992' } },
    ]);
  });

  it.each([
    ['is not YAML', 'config: [secret-word\n'],
    ['names a member twice', 'owner: secret-word\nowner: two\n'],
    ['uses an alias', 'one: &a secret-word\ntwo: *a\n'],
    ['has a key that is no text', '1: secret-word\n'],
    ['is no object', '- secret-word\n'],
    ['holds a number that is none', 'owner: secret-word\nsize: .inf\n'],
    ['holds a whole number past 64 bits', 'owner: secret-word\nsize: 18446744073709551616\n'],
    ['holds two documents', 'owner: secret-word\n---\nowner: two\n'],
    ['has a tag of its own', 'owner: !custom secret-word\n'],
    ['is longer than a draft may be', `owner: secret-word${'x'.repeat(DRAFT_TEXT_LIMIT)}\n`],
    ['is deeper than a draft may be', `owner: ${'['.repeat(80)}${']'.repeat(80)}\n`],
  ])('is refused when it %s, in words that hold none of it', (_case, text) => {
    expect(refusal(text)).not.toBe('');
    expect(refusal(text)).not.toContain('secret-word');
  });
});

describe('the edits of a draft', () => {
  it('are the places the person changed and no other', () => {
    expect(
      typed(stored, 'config:\n  size: 4\n  ratio: 0.5\n  tags: [a]\nphase: Spinning\nnote: new\n'),
    ).toEqual([
      { path: ['config', 'size'], value: { kind: 'int64', value: '4' } },
      { path: ['owner'], value: undefined },
      { path: ['note'], value: { kind: 'string', value: 'new' } },
    ]);
    expect(typed(stored, yamlTextOf(stored))).toEqual([]);
  });

  it('keep the kind of what the record held where the text cannot say it', () => {
    const base: Value = {
      kind: 'map',
      value: {
        made: { kind: 'timestamp', value: '2026-12-20T00:00:00Z' },
        list: {
          kind: 'list',
          value: [
            { kind: 'double', value: 1 },
            { kind: 'double', value: 2 },
          ],
        },
      },
    };
    const { document } = rebase(
      base,
      base,
      typed(base, 'made: 2026-12-21T00:00:00Z\nlist: [1, 3]\n'),
      new Map(),
    );
    expect(document).toEqual({
      kind: 'map',
      value: {
        made: { kind: 'timestamp', value: '2026-12-21T00:00:00Z' },
        list: {
          kind: 'list',
          value: [
            { kind: 'double', value: 1 },
            { kind: 'double', value: 3 },
          ],
        },
      },
    });
  });
});

describe('a list the person changed', () => {
  const id = (n: string): Value => ({ kind: 'uint64', value: n });
  const element = (n: string, name: string, weight = 1): Value => ({
    kind: 'map',
    value: {
      id: id(n),
      name: { kind: 'string', value: name },
      weight: { kind: 'double', value: weight },
    },
  });
  const base: Value = {
    kind: 'map',
    value: {
      parts: { kind: 'list', value: [element('1', 'a'), element('2', 'b'), element('3', 'c')] },
    },
  };
  const written = (text: string) => {
    const { document } = rebase(base, base, typed(base, text), new Map());
    return document.kind === 'map' ? document.value.parts : undefined;
  };

  const row = (n: number, name: string) =>
    `  - id: ${String(n)}\n    name: ${name}\n    weight: 1\n`;

  it.each<[string, string, readonly Value[]]>([
    [
      'one element changed',
      row(1, 'a') + row(2, 'z') + row(3, 'c'),
      [element('1', 'a'), element('2', 'z'), element('3', 'c')],
    ],
    ['the first taken away', row(2, 'b') + row(3, 'c'), [element('2', 'b'), element('3', 'c')]],
    [
      'one put first',
      row(4, 'd') + row(1, 'a') + row(2, 'b') + row(3, 'c'),
      [
        {
          kind: 'map',
          value: {
            id: id('4'),
            name: { kind: 'string', value: 'd' },
            weight: { kind: 'double', value: 1 },
          },
        },
        element('1', 'a'),
        element('2', 'b'),
        element('3', 'c'),
      ],
    ],
    [
      'two swapped',
      row(2, 'b') + row(1, 'a') + row(3, 'c'),
      [element('2', 'b'), element('1', 'a'), element('3', 'c')],
    ],
  ])('keeps the typed kinds of what was not changed: %s', (_case, rows, parts) => {
    expect(written(`parts:\n${rows}`)).toEqual({ kind: 'list', value: parts });
  });

  it('keeps an element that did not move before it matches the others, so two that read alike keep their own kinds', () => {
    const alike: Value = {
      kind: 'map',
      value: {
        pair: {
          kind: 'list',
          value: [
            { kind: 'int64', value: '1' },
            { kind: 'uint64', value: '1' },
          ],
        },
      },
    };
    const { document } = rebase(alike, alike, typed(alike, 'pair: [2, 1]\n'), new Map());
    expect(document).toEqual({
      kind: 'map',
      value: {
        pair: {
          kind: 'list',
          value: [
            { kind: 'int64', value: '2' },
            { kind: 'uint64', value: '1' },
          ],
        },
      },
    });
  });
});

describe('a rebase onto the latest record', () => {
  const edits = typed(stored, yamlTextOf(stored).replace('size: 3', 'size: 7'));

  it('puts only the changed places onto the latest, so a change elsewhere stays', () => {
    const latest = value({
      config: { size: 3n, ratio: 0.9, tags: ['a'] },
      phase: 'Stopped',
      owner: 'ada',
      seen: true,
    });
    const { document, conflicts } = rebase(stored, latest, edits, new Map());
    expect(conflicts).toEqual([]);
    expect(valueToJSON(document)).toEqual({
      config: { size: 7, ratio: 0.9, tags: ['a'] },
      phase: 'Stopped',
      owner: 'ada',
      seen: true,
    });
  });

  it('is a conflict where an edited place changed underneath, until the person keeps their value against what they saw', () => {
    const latest = value({ config: { size: 5n }, phase: 'Spinning', owner: 'ada' });
    const first = rebase(stored, latest, edits, new Map());
    expect(first.conflicts).toEqual([
      {
        path: ['config', 'size'],
        pointer: '/config/size',
        current: value(5n),
        mine: value(7n),
        orphaned: false,
      },
    ]);
    expect(valueToJSON(first.document)).toEqual({
      config: { size: 5 },
      phase: 'Spinning',
      owner: 'ada',
    });

    const kept: Kept = new Map([['/config/size', { current: value(5n), orphaned: false }]]);
    const second = rebase(stored, latest, edits, kept);
    expect(second.conflicts).toEqual([]);
    expect(valueToJSON(second.document)).toEqual({
      config: { size: 7 },
      phase: 'Spinning',
      owner: 'ada',
    });
    // The record moves again: what was kept was kept against the value shown, not against any value.
    expect(rebase(stored, value({ config: { size: 6n } }), edits, kept).conflicts).toHaveLength(1);
  });

  it('is nothing to do where the latest already holds the typed value', () => {
    const latest = value({
      config: { size: 7n, ratio: 0.5, tags: ['a'] },
      phase: 'Spinning',
      owner: 'ada',
    });
    expect(rebase(stored, latest, edits, new Map())).toEqual({ document: latest, conflicts: [] });
  });

  it('is a conflict where what held an edited place is gone, a new member too', () => {
    const added = typed(stored, `${yamlTextOf(stored)}`.replace('size: 3', 'size: 3\n  extra: 1'));
    const { conflicts } = rebase(stored, value({ phase: 'Spinning' }), added, new Map());
    expect(conflicts).toEqual([
      {
        path: ['config', 'extra'],
        pointer: '/config/extra',
        current: undefined,
        mine: value(1n),
        orphaned: true,
      },
    ]);
    const kept: Kept = new Map([['/config/extra', { current: undefined, orphaned: true }]]);
    expect(valueToJSON(rebase(stored, value({ phase: 'Spinning' }), added, kept).document)).toEqual(
      { phase: 'Spinning', config: { extra: 1 } },
    );
  });

  it("takes a member named as one of an object's own words as data", () => {
    const base = value({ config: {} });
    const { document } = rebase(
      base,
      base,
      typed(base, 'config:\n  __proto__: one\n  constructor: two\n'),
      new Map(),
    );
    expect(
      document.kind === 'map' &&
        document.value.config?.kind === 'map' &&
        Object.keys(document.value.config.value),
    ).toEqual(['__proto__', 'constructor']);
  });
});

it('shows a path as its names, one after the other', () => {
  expect(shownPath('/spec/ports/0/a~1b~0c')).toBe('spec › ports › 0 › a/b~c');
});

it.each([
  ['# top\na: 1\n', true],
  ['a: 1 # why\n', true],
  ['a: "# not one"\n', false],
  ['run: |\n  #!/bin/sh\n  # in the script\nb: 1\n', false],
  ['a: 1\n', false],
])('tells a comment from a # in a text: %j', (text, holds) => {
  expect(holdsComment(text)).toBe(holds);
});

it('marks the line a refusal names, and none where the text holds no such place', () => {
  const text = 'spec:\n  replicas: -1\n  ports:\n    - port: 0\n';
  expect(markersOf(text, 'spec.replicas: must be 0 or more', [])).toEqual([
    {
      startLineNumber: 2,
      startColumn: 13,
      severity: 'error',
      message: 'spec.replicas: must be 0 or more',
    },
  ]);
  expect(markersOf(text, 'spec.ports[0].port: too small', [])?.[0]?.startLineNumber).toBe(4);
  expect(markersOf(text, 'spec.paused: not here', [])).toBeUndefined();
  expect(markersOf(text, 'The cluster did not answer.', [])).toBeUndefined();
});
