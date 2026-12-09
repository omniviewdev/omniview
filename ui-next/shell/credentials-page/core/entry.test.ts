import { describe, expect, it } from 'vitest';
import { declaredOf, hasProblems, materialOf, problemsOf, reasonOf, withoutSecrets, type Draft } from './entry';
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

describe('the slots a plugin declares: every type a slot accepts, whole', () => {
  it('keeps up to 64 accepted types, as the SDK admits, and each type id whole up to the SDK\'s 512 bytes, so that two ids that differ only far along stay two', () => {
    const ids = Array.from({ length: 64 }, (_, index) => `atlas.t${String(index + 1).padStart(2, '0')}/v1`);
    expect(declaredOf({ reason: '', maxLabelBytes: 0, types: [], slots: [{ name: 'api', accepts: [...ids, 'atlas.t65/v1'] }] }).slots[0]?.accepts).toEqual(ids);
    const long = (tail: string): string => `atlas.${'a'.repeat(122)}${tail}/v1`;
    expect(declaredOf({ reason: '', maxLabelBytes: 0, types: [], slots: [{ name: 'api', accepts: [long('b'), long('c')] }] }).slots[0]?.accepts).toEqual([long('b'), long('c')]);
  });
});

describe('what a person may enter, from what the plugin declares', () => {
  it('names a canonical type by the host\'s word and any other by its id, and offers every type: one with a field of several lines too, with what the form needs to draw it', () => {
    expect(declaredOf(WIRE).types.map(({ id, word }) => ({ id, word }))).toEqual([
      { id: 'core.basic/v1', word: 'Username and password' },
      { id: 'core.x509/v1', word: 'X.509 certificate' },
      { id: 'vendor.custom/v2', word: 'vendor.custom/v2' },
    ]);
    expect(declaredOf(WIRE).types[1]?.fields).toEqual([{ name: 'key', secret: true, required: true, multiline: true, maxBytes: 100 }]);
  });

  it('has no type for a plugin that is not loaded, the host\'s longest label when it says none, and drops what has no name', () => {
    expect(declaredOf({ reason: 'not-loaded', maxLabelBytes: 0, types: [] })).toEqual({ types: [], slots: [], maxLabel: 256 });
    expect(declaredOf(null)).toEqual({ types: [], slots: [], maxLabel: 256 });
    expect(declaredOf({ ...WIRE, types: [{ id: ' ', fields: [] }, { id: 'a/v1', fields: [field(''), field('ok')] }] }).types).toMatchObject([{ id: 'a/v1', fields: [{ name: 'ok' }] }]);
  });

  it('reads the slots a plugin declares, in its order: each once by its name, with the ids of the types it takes, cleaned and bounded', () => {
    const slots = declaredOf({
      ...WIRE,
      slots: [
        { name: 'api', accepts: ['core.bearer/v1', 'core.basic/v1', 'core.bearer/v1'] },
        { name: ' ', accepts: ['core.bearer/v1'] },
        { name: 'api', accepts: ['core.opaque/v1'] },
        { name: 'deploy', accepts: null },
        { name: 'odd\u202e name', accepts: ['  ', 'vendor.k/v1'] },
      ],
    }).slots;
    expect(slots).toEqual([{ name: 'api', accepts: ['core.bearer/v1', 'core.basic/v1'] }, { name: 'deploy', accepts: [] }, { name: 'odd name', accepts: ['vendor.k/v1'] }]);
    expect(declaredOf({ ...WIRE, slots: Array.from({ length: 40 }, (_, index) => ({ name: `slot-${String(index)}`, accepts: [] })) }).slots).toHaveLength(32);
    expect(declaredOf({ ...WIRE, slots: null }).slots).toEqual([]);
    expect(declaredOf(WIRE).slots).toEqual([]);
  });

  it('asks for the label and each required field, counts bytes and not characters, and says nothing of an optional field left empty', () => {
    const type = declaredOf(WIRE).types[0];
    expect(problemsOf(type, typed(''), 16, true)).toEqual({ label: 'Required. Name it.', fields: new Map([['username', 'Required. Enter a value.'], ['password', 'Required. Enter a value.']]) });
    // Eight characters of two bytes each are 16 bytes: over the field's 8, and a label of 9 such characters is over the host's 16.
    expect(problemsOf(type, typed('ééééééééé', [['username', 'éééééééé'], ['password', 'x']]), 16, true)).toEqual({ label: 'Too long. Use 16 bytes or fewer.', fields: new Map([['username', 'Too long. Use 8 bytes or fewer.']]) });
    expect(hasProblems(problemsOf(type, typed('staging', [['username', 'deploy'], ['password', 'x']]), 16, true))).toBe(false);
  });

  it('says the first thing to do before the form can be sent, in the order the form is drawn: the name, then each required field in its order, then what is too long, and nothing for a draft that is fine', () => {
    const type = declaredOf(WIRE).types[0];
    expect(reasonOf(type, typed(''), 16, true)).toBe('Name it.');
    expect(reasonOf(type, typed('   '), 16, true)).toBe('Name it.');
    expect(reasonOf(type, typed('staging'), 16, true)).toBe('Enter username.');
    expect(reasonOf(type, typed('staging', [['username', 'deploy']]), 16, true)).toBe('Enter password.');
    expect(reasonOf(type, typed('ééééééééé', [['username', 'deploy'], ['password', 'x']]), 16, true)).toBe('The name is too long.');
    expect(reasonOf(type, typed('staging', [['username', 'éééééééé'], ['password', 'x']]), 16, true)).toBe('username is too long.');
    expect(reasonOf(type, typed('staging', [['username', 'deploy'], ['password', 'x']]), 16, true)).toBeUndefined();
    // A form with no label (the values of a credential are replaced) asks for the fields only; a rename has no fields.
    expect(reasonOf(type, typed(''), 16, false)).toBe('Enter username.');
    expect(reasonOf(undefined, typed(''), 16, true)).toBe('Name it.');
    expect(reasonOf(undefined, typed('new name'), 16, true)).toBeUndefined();
  });

  it('holds a field of several lines to the same rules: required, and its limit in bytes, which a multi-byte character and a line break count in', () => {
    const type = declaredOf(WIRE).types[1];
    expect(problemsOf(type, typed('mesh'), 16, true).fields).toEqual(new Map([['key', 'Required. Enter a value.']]));
    // 33 characters of three bytes are 99 bytes, and a line feed makes 100: the limit. One more byte is over it.
    const key = '\u20ac'.repeat(33);
    expect(hasProblems(problemsOf(type, typed('mesh', [['key', `${key}\n`]]), 16, true))).toBe(false);
    expect(problemsOf(type, typed('mesh', [['key', `${key}\n\n`]]), 16, true).fields).toEqual(new Map([['key', 'Too long. Use 100 bytes or fewer.']]));
    // A key is sent exactly as it was typed or pasted: its last line break, and its blank lines, are part of it.
    expect(materialOf(type, typed('mesh', [['key', 'a\n\nb\n']]))).toEqual({ key: 'a\n\nb\n' });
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
