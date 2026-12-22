import { jsonToValue } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it } from 'vitest';
import { formModelOf, formValueOf, readOnlyChange } from './typeSchema';

const ref = (id: number) => ({ $ref: `#/definitions/n${String(id)}` });
// The shape the host renders: nodes by number, the whole type at `$ref`, a reference with words of its own as an `allOf`.
const document = {
  $ref: '#/definitions/n1',
  definitions: {
    n1: { type: 'object', required: ['config'], properties: { config: ref(2), status: ref(7), locked: ref(9), items: ref(10) } },
    n2: { allOf: [ref(3)], description: 'How it is set.' },
    n3: { type: 'object', required: ['size'], properties: { size: ref(4), peer: ref(5), mode: ref(6), labels: ref(8), again: ref(2), token: ref(12) } },
    n4: { type: 'integer' },
    n5: { type: 'string', readOnly: true },
    n6: { type: 'string', enum: ['fast', 'slow'] },
    n7: { type: 'object', properties: { phase: ref(13) } },
    n8: { type: 'object', additionalProperties: ref(13) },
    n9: { allOf: [ref(13)], readOnly: true },
    n10: { type: 'array', items: ref(11) },
    n11: { type: 'object', properties: { name: ref(13), seen: ref(5) } },
    n12: { type: 'string', writeOnly: true },
    n13: { type: 'string' },
  },
};

const value = jsonToValue;

describe('the form of a type', () => {
  it('has the fields of the schema through its references, with what it says of each', () => {
    const model = formModelOf(document, [['status']]);
    expect(model?.fields.map((field) => [field.name, field.readOnly ?? false])).toEqual([['config', false], ['status', true], ['locked', true], ['items', false]]);
    const config = model?.fields[0];
    expect(config).toMatchObject({ types: ['object'], description: 'How it is set.' });
    expect(config?.children?.map((field) => [field.name, field.readOnly ?? false, field.writeOnly ?? false, field.required ?? false])).toEqual([
      ['size', false, false, true], ['peer', true, false, false], ['mode', false, false, false], ['labels', false, false, false], ['again', false, false, false], ['token', false, true, false],
    ]);
    expect(config?.children?.[2]?.enum).toEqual(['fast', 'slow']);
    expect(config?.children?.[3]?.additional).toMatchObject({ types: ['string'] });
    // A type that holds itself ends at the place where it comes back.
    expect(config?.children?.[4]?.children).toBeUndefined();
  });

  it('is none for a schema that draws more fields than a form holds', () => {
    const wide = Object.fromEntries(Array.from({ length: 80 }, (_, at) => [`f${String(at)}`, ref(2)]));
    const wider = Object.fromEntries(Array.from({ length: 80 }, (_, at) => [`g${String(at)}`, ref(3)]));
    expect(formModelOf({ $ref: '#/definitions/n1', definitions: { n1: { type: 'object', properties: wide }, n2: { type: 'object', properties: wider }, n3: { type: 'string' } } }, [])).toBeUndefined();
  });

  it('holds the values of the record, and none when a whole number cannot be held exactly', () => {
    expect(formValueOf(value({ config: { size: 3n, ratio: 0.5 }, list: [true, null] }))).toEqual({ config: { size: 3, ratio: 0.5 }, list: [true, null] });
    expect(formValueOf(value({ config: { size: 9007199254740993n } }))).toBeUndefined();
  });
});

describe('a change of what the server owns', () => {
  const stored = value({ config: { size: 3n, peer: 'a', again: { peer: 'b' } }, status: { phase: 'On' }, locked: 'x', items: [{ name: 'one', seen: 's1' }, { name: 'two', seen: 's2' }] });
  const change = (next: unknown, paths: ReadonlyArray<readonly string[]> = [['status']]) => readOnlyChange(stored, value(next), paths, document);
  const base = { config: { size: 3n, peer: 'a', again: { peer: 'b' } }, status: { phase: 'On' }, locked: 'x', items: [{ name: 'one', seen: 's1' }, { name: 'two', seen: 's2' }] };

  it.each<[string, unknown, string]>([
    ['a path the type names', { ...base, status: { phase: 'Off' } }, '/status'],
    ['a path the type names, taken away', { config: base.config, locked: 'x', items: base.items }, '/status'],
    ['a field the schema marks, through references', { ...base, config: { ...base.config, peer: 'z' } }, '/config/peer'],
    ['a field the schema marks, at a place the type comes back to', { ...base, config: { ...base.config, again: { peer: 'z' } } }, '/config/again/peer'],
    ['a field marked beside its reference', { ...base, locked: 'y' }, '/locked'],
    ['a marked field taken away with what holds it', { status: base.status, locked: 'x', items: base.items }, '/config/peer'],
    ['a marked field of an element of a list', { ...base, items: [{ name: 'one', seen: 'mine' }, base.items[1]] }, '/items/0/seen'],
    ['a marked field written into a new element', { ...base, items: [...base.items, { name: 'three', seen: 'mine' }] }, '/items/2/seen'],
  ])('is found: %s', (_case, next, pointer) => {
    expect(change(next)).toBe(pointer);
  });

  it('is not found in a change of what is the person\'s', () => {
    expect(change(base)).toBeUndefined();
    expect(change({ ...base, config: { ...base.config, size: 4n }, items: [base.items[0]] })).toBeUndefined();
  });

  it('holds the paths of the type where there is no schema', () => {
    expect(readOnlyChange(stored, value({ ...base, status: { phase: 'Off' } }), [['status']], undefined)).toBe('/status');
  });
});
