import { jsonToValue, valueToJSON, type Value } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it } from 'vitest';
import { changedPointers, DRAFT_TEXT_LIMIT, editsOf, parseYaml, rebase, yamlTextOf, type Kept } from './editDraft';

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

const stored = value({ config: { size: 3n, ratio: 0.5, tags: ['a'] }, phase: 'Spinning', owner: 'ada' });
/** The edits a person made by typing `text` over the YAML of `base`. */
const typed = (base: Value, text: string) => editsOf(parsed(yamlTextOf(base)), parsed(text));

describe('the typed YAML', () => {
  it('keeps whole numbers exactly, past what a double holds, and tells them apart', () => {
    expect(parsed('size: 9007199254740993\nbig: 18446744073709551615\nhalf: 2.0\n')).toEqual({ kind: 'map', value: {
      size: { kind: 'int64', value: '9007199254740993' }, big: { kind: 'uint64', value: '18446744073709551615' }, half: { kind: 'double', value: 2 },
    } });
    expect(typed(value({ size: 9007199254740993n }), 'size: 9007199254740992\n')).toEqual([{ path: ['size'], value: { kind: 'int64', value: '9007199254740992' } }]);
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
    expect(typed(stored, 'config:\n  size: 4\n  ratio: 0.5\n  tags: [a]\nphase: Spinning\nnote: new\n')).toEqual([
      { path: ['config', 'size'], value: { kind: 'int64', value: '4' } },
      { path: ['owner'], value: undefined },
      { path: ['note'], value: { kind: 'string', value: 'new' } },
    ]);
    expect(typed(stored, yamlTextOf(stored))).toEqual([]);
  });

  it('keep the kind of what the record held where the text cannot say it', () => {
    const base: Value = { kind: 'map', value: {
      made: { kind: 'timestamp', value: '2026-12-20T00:00:00Z' },
      list: { kind: 'list', value: [{ kind: 'double', value: 1 }, { kind: 'double', value: 2 }] },
    } };
    const { document } = rebase(base, base, typed(base, 'made: 2026-12-21T00:00:00Z\nlist: [1, 3]\n'), new Map());
    expect(document).toEqual({ kind: 'map', value: {
      made: { kind: 'timestamp', value: '2026-12-21T00:00:00Z' },
      list: { kind: 'list', value: [{ kind: 'double', value: 1 }, { kind: 'double', value: 3 }] },
    } });
  });
});

describe('a rebase onto the latest record', () => {
  const edits = typed(stored, yamlTextOf(stored).replace('size: 3', 'size: 7'));

  it('puts only the changed places onto the latest, so a change elsewhere stays', () => {
    const latest = value({ config: { size: 3n, ratio: 0.9, tags: ['a'] }, phase: 'Stopped', owner: 'ada', seen: true });
    const { document, conflicts } = rebase(stored, latest, edits, new Map());
    expect(conflicts).toEqual([]);
    expect(valueToJSON(document)).toEqual({ config: { size: 7, ratio: 0.9, tags: ['a'] }, phase: 'Stopped', owner: 'ada', seen: true });
  });

  it('is a conflict where an edited place changed underneath, until the person keeps their value against what they saw', () => {
    const latest = value({ config: { size: 5n }, phase: 'Spinning', owner: 'ada' });
    const first = rebase(stored, latest, edits, new Map());
    expect(first.conflicts).toEqual([{ path: ['config', 'size'], pointer: '/config/size', current: value(5n), mine: value(7n), orphaned: false }]);
    expect(valueToJSON(first.document)).toEqual({ config: { size: 5 }, phase: 'Spinning', owner: 'ada' });

    const kept: Kept = new Map([['/config/size', { current: value(5n), orphaned: false }]]);
    const second = rebase(stored, latest, edits, kept);
    expect(second.conflicts).toEqual([]);
    expect(valueToJSON(second.document)).toEqual({ config: { size: 7 }, phase: 'Spinning', owner: 'ada' });
    // The record moves again: what was kept was kept against the value shown, not against any value.
    expect(rebase(stored, value({ config: { size: 6n } }), edits, kept).conflicts).toHaveLength(1);
  });

  it('is nothing to do where the latest already holds the typed value', () => {
    const latest = value({ config: { size: 7n, ratio: 0.5, tags: ['a'] }, phase: 'Spinning', owner: 'ada' });
    expect(rebase(stored, latest, edits, new Map())).toEqual({ document: latest, conflicts: [] });
  });

  it('is a conflict where what held an edited place is gone, a new member too', () => {
    const added = typed(stored, `${yamlTextOf(stored)}`.replace('size: 3', 'size: 3\n  extra: 1'));
    const { conflicts } = rebase(stored, value({ phase: 'Spinning' }), added, new Map());
    expect(conflicts).toEqual([{ path: ['config', 'extra'], pointer: '/config/extra', current: undefined, mine: value(1n), orphaned: true }]);
    const kept: Kept = new Map([['/config/extra', { current: undefined, orphaned: true }]]);
    expect(valueToJSON(rebase(stored, value({ phase: 'Spinning' }), added, kept).document)).toEqual({ phase: 'Spinning', config: { extra: 1 } });
  });

  it('takes a member named as one of an object\'s own words as data', () => {
    const base = value({ config: {} });
    const { document } = rebase(base, base, typed(base, 'config:\n  __proto__: one\n  constructor: two\n'), new Map());
    expect(document.kind === 'map' && document.value.config?.kind === 'map' && Object.keys(document.value.config.value)).toEqual(['__proto__', 'constructor']);
  });

  it('names what changed underneath by its places, never its values, and counts past the most it names', () => {
    const before = value(Object.fromEntries(Array.from({ length: 12 }, (_, at) => [`f${String(at)}`, 'old'])));
    const after = value(Object.fromEntries(Array.from({ length: 12 }, (_, at) => [`f${String(at)}`, 'new'])));
    const changed = changedPointers(before, after, 3);
    expect(changed).toEqual({ pointers: ['/f0', '/f1', '/f2'], more: 9 });
  });
});
