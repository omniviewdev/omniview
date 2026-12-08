import { describe, expect, it } from 'vitest';
import { declaredOf, hasProblems, materialOf, problemsOf, withoutSecrets, type Draft } from './entry';
import type { WireDeclarations } from './types';

const field = (name: string, over: Partial<NonNullable<WireDeclarations>['types'][number]['fields'][number]> = {}) => ({ name, secret: false, required: true, format: 'text', multiline: false, maxBytes: 0, ...over });

const WIRE: WireDeclarations = {
  reason: '',
  maxLabelBytes: 16,
  types: [
    { id: 'core.basic/v1', fields: [field('username', { maxBytes: 8 }), field('password', { secret: true }), field('note', { required: false })] },
    { id: 'core.x509/v1', fields: [field('key', { secret: true, multiline: true, maxBytes: 100 })] },
    { id: 'vendor.custom/v2', fields: [] },
  ],
};

/** What a person typed, by the name of the field. */
const typed = (label: string, values: ReadonlyArray<readonly [string, string]> = []): Draft => ({ label, values: new Map(values) });

describe('what a person may enter, from what the plugin declares', () => {
  it('names a canonical type by the host\'s word and any other by its id, and lists a type with a field of several lines as one the form cannot draw yet', () => {
    expect(declaredOf(WIRE).types.map(({ id, word, enterable }) => ({ id, word, enterable }))).toEqual([
      { id: 'core.basic/v1', word: 'Username and password', enterable: true },
      { id: 'core.x509/v1', word: 'X.509 certificate', enterable: false },
      { id: 'vendor.custom/v2', word: 'vendor.custom/v2', enterable: true },
    ]);
  });

  it('has no type for a plugin that is not loaded, the host\'s longest label when it says none, and drops what has no name', () => {
    expect(declaredOf({ reason: 'not-loaded', maxLabelBytes: 0, types: [] })).toEqual({ types: [], maxLabel: 256 });
    expect(declaredOf(null)).toEqual({ types: [], maxLabel: 256 });
    expect(declaredOf({ ...WIRE, types: [{ id: ' ', fields: [] }, { id: 'a/v1', fields: [field(''), field('ok')] }] }).types).toMatchObject([{ id: 'a/v1', fields: [{ name: 'ok' }] }]);
  });

  it('asks for the label and each required field, counts bytes and not characters, and says nothing of an optional field left empty', () => {
    const type = declaredOf(WIRE).types[0];
    expect(problemsOf(type, typed(''), 16, true)).toEqual({ label: 'Required. Name it.', fields: new Map([['username', 'Required. Enter a value.'], ['password', 'Required. Enter a value.']]) });
    // Eight characters of two bytes each are 16 bytes: over the field's 8, and a label of 9 such characters is over the host's 16.
    expect(problemsOf(type, typed('ééééééééé', [['username', 'éééééééé'], ['password', 'x']]), 16, true)).toEqual({ label: 'Too long. Use 16 bytes or fewer.', fields: new Map([['username', 'Too long. Use 8 bytes or fewer.']]) });
    expect(hasProblems(problemsOf(type, typed('staging', [['username', 'deploy'], ['password', 'x']]), 16, true))).toBe(false);
  });

  it('asks for no label where the form has none (a replacement), and for no field where it has none (a rename)', () => {
    const type = declaredOf(WIRE).types[0];
    expect(problemsOf(type, typed('', [['username', 'u'], ['password', 'p']]), 16, false)).toEqual({ label: undefined, fields: new Map() });
    expect(problemsOf(undefined, typed('new name'), 16, true)).toEqual({ label: undefined, fields: new Map() });
  });

  it('keeps no problem line with a value in it, however long the value is', () => {
    const type = declaredOf(WIRE).types[0];
    const lines = [...problemsOf(type, typed('staging', [['username', 'a-secret-that-is-too-long'], ['password', 'p']]), 16, true).fields.values()];
    expect(lines).toEqual(['Too long. Use 8 bytes or fewer.']);
  });

  it('sends only the declared fields that have a value, as they were typed', () => {
    const type = declaredOf(WIRE).types[0];
    expect(materialOf(type, typed('x', [['username', ' deploy '], ['password', 'p'], ['note', ''], ['other', 'not declared']]))).toEqual({ username: ' deploy ', password: 'p' });
  });

  it('drops the secret fields of what was typed and keeps the others, by name', () => {
    const type = declaredOf(WIRE).types[0];
    const values = new Map([['username', 'deploy'], ['password', 'p'], ['note', 'n']]);
    expect([...withoutSecrets(values, type)]).toEqual([['username', 'deploy'], ['note', 'n']]);
    // What it was given is not changed.
    expect([...values.keys()]).toEqual(['username', 'password', 'note']);
    expect([...withoutSecrets(values, declaredOf(WIRE).types[2])]).toEqual([...values]);
  });

  // A field's name is the plugin's text, and the SDK takes any lower-case name: `constructor` and `toString` are names every object has, and `__proto__` is one an object cannot be given as a plain member.
  it.each(['constructor', '__proto__', 'toString', 'hasOwnProperty', 'valueOf'])('treats a declared field named %s as any other: asked for, bounded, sent as a member of the material, and forgotten when it is secret', (name) => {
    const [type] = declaredOf({ reason: '', maxLabelBytes: 16, types: [{ id: 'vendor.odd/v1', fields: [field(name, { maxBytes: 8, secret: true }), field('other')] }] }).types;
    expect(problemsOf(type, typed('x', [['other', 'o']]), 16, true).fields.get(name)).toBe('Required. Enter a value.');
    expect(problemsOf(type, typed('x', [[name, 'too long a value'], ['other', 'o']]), 16, true).fields.get(name)).toBe('Too long. Use 8 bytes or fewer.');
    const draft = typed('x', [[name, 'v'], ['other', 'o']]);
    expect(hasProblems(problemsOf(type, draft, 16, true))).toBe(false);
    const material = materialOf(type, draft);
    expect(Object.keys(material)).toEqual([name, 'other']);
    expect(Object.getOwnPropertyDescriptor(material, name)?.value).toBe('v');
    expect(JSON.stringify(material)).toBe(`{${JSON.stringify(name)}:"v","other":"o"}`);
    expect([...withoutSecrets(draft.values, type)]).toEqual([['other', 'o']]);
  });
});
