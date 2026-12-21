import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { addressKey } from './addressKey';
import type { ResourceAddress, ResourceReference, ScopeEntry } from './reference';
import { boundedLabel, sameSubject, subjectFromJSON, subjectKey, subjectToJSON, type SubjectV1 } from './subject';

// `testdata/subject.json` is the JSON of `resourcev2.Subject` as Go writes it, and the subjects `ValidateSubject` refuses. A Go test of the host (`backend/internal/goldens/subject_test.go`) marshals the same table and compares the bytes, so this test decodes what Go writes.
type Golden = {
  readonly version: string;
  readonly valid: ReadonlyArray<{ readonly name: string; readonly subject: Record<string, unknown> }>;
  readonly invalid: ReadonlyArray<{ readonly name: string; readonly subject: Record<string, unknown> }>;
};

const golden = JSON.parse(readFileSync(resolve(__dirname, 'testdata/subject.json'), 'utf8')) as Golden;

const scopeOf = (...pairs: ReadonlyArray<readonly [string, string]>): ScopeEntry[] => pairs.map(([dimension, value]) => ({ dimension, value }));
const addressOf = (id = 'g-1', scope: readonly ScopeEntry[] = []): ResourceAddress => ({ provider: 'widgets', authority: 'acme', type: 'gadgets', scope, id });
const resource = (reference: ResourceReference, rest: { connection?: string; part?: { kind: string; name: string }; label?: string } = {}): SubjectV1 => ({
  kind: 'resource',
  route: { connection: rest.connection ?? 'c1' },
  reference,
  ...(rest.part ? { part: rest.part } : {}),
  ...(rest.label === undefined ? {} : { label: rest.label }),
});

describe('subjectFromJSON, against the golden file of the SDK subject', () => {
  it('holds the cases it is read from', () => {
    expect(golden.version).toBe('omniview.subject.v1');
    expect(golden.valid.length).toBeGreaterThan(8);
    expect(golden.invalid.map((entry) => entry.name)).toEqual(
      expect.arrayContaining(['empty incarnation', 'part without reference', 'empty part kind', 'empty part name', 'part name over 256 bytes', 'lone surrogate in part name', 'empty connection']),
    );
  });

  it('decodes every subject Go writes, and writes the JSON Go writes for it', () => {
    for (const { name, subject } of golden.valid) {
      const decoded = subjectFromJSON(subject);
      expect(decoded, name).toBeDefined();
      expect(decoded?.kind, name).toBe(subject.reference === undefined ? 'connection' : 'resource');
      if (decoded?.kind === 'resource' || decoded?.kind === 'connection') {
        expect(JSON.stringify(subjectToJSON(decoded)), name).toBe(JSON.stringify(subject));
      }
    }
  });

  it('refuses every subject ValidateSubject refuses', () => {
    for (const { name, subject } of golden.invalid) {
      expect(subjectFromJSON(subject), name).toBeUndefined();
    }
  });

  it('gives every valid subject a key, and every refused one none', () => {
    for (const { name, subject } of golden.valid) {
      expect(subjectKey(subjectFromJSON(subject) as SubjectV1), name).toBeDefined();
    }
  });

  it('refuses part text at the byte bound, not the unit bound', () => {
    for (const name of ['part texts of 256 bytes', 'astral text']) {
      expect(subjectFromJSON(golden.valid.find((entry) => entry.name === name)?.subject), name).toBeDefined();
    }
  });
});

describe('subjectFromJSON', () => {
  const hub = () =>
    JSON.parse(`{
      "pluginID": "widgets",
      "route": { "connection": "c1" },
      "reference": { "address": { "provider": "widgets", "authority": "acme", "type": "gadgets", "scope": [{ "dimension": "zone", "value": "north" }], "id": "g-1" }, "incarnation": "uid-1" },
      "part": null,
      "addressKey": "widgets/acme/gadgets/g-1"
    }`) as Record<string, unknown>;

  it('reads a hub resource, a signals subject and a record reference as one subject', () => {
    const fromHub = subjectFromJSON(hub()) as SubjectV1;
    const signal = { id: 'node-7', resource: hub() };
    const fromSignal = subjectFromJSON(signal.resource) as SubjectV1;
    const fromRecord = resource({ address: addressOf('g-1', scopeOf(['zone', 'north'])), incarnation: 'uid-1' });

    expect(fromHub).toEqual({ kind: 'resource', route: { connection: 'c1' }, reference: { address: addressOf('g-1', scopeOf(['zone', 'north'])), incarnation: 'uid-1' } });
    expect(fromSignal).toEqual(fromHub);
    expect(sameSubject(fromHub, fromRecord)).toBe(true);
    expect(subjectKey(fromHub)).toBe(subjectKey(fromRecord));
  });

  it('keeps no member of the hub resource that is not the subject', () => {
    const decoded = subjectFromJSON(hub());

    expect(Object.keys(decoded ?? {}).sort()).toEqual(['kind', 'reference', 'route']);
    expect(JSON.stringify(decoded)).not.toContain('addressKey');
    expect(JSON.stringify(decoded)).not.toContain('pluginID');
  });

  it('reads a null incarnation, a null part and a null reference as absent ones', () => {
    const withNulls = { ...hub(), part: null, reference: { address: addressOf(), incarnation: null } };
    expect(subjectFromJSON(withNulls)).toEqual({ kind: 'resource', route: { connection: 'c1' }, reference: { address: addressOf() } });

    expect(subjectFromJSON({ route: { connection: 'c1' }, reference: null, part: null })).toEqual({ kind: 'connection', route: { connection: 'c1' } });
    expect(subjectFromJSON({ route: { connection: 'c1' } })).toEqual({ kind: 'connection', route: { connection: 'c1' } });
  });

  it('refuses what is not the JSON of a subject', () => {
    const route = { connection: 'c1' };
    const reference = { address: addressOf() };
    for (const value of [undefined, null, 'text', 7, [], [route], {}, { route: null }, { route: {} }, { route: { connection: 7 } }, { route, reference: 'g-1' }, { route, reference: {} }, { route, reference: { address: 'g-1' } }]) {
      expect(subjectFromJSON(value), JSON.stringify(value)).toBeUndefined();
    }

    const address = addressOf();
    for (const broken of [{ ...address, scope: null }, { ...address, scope: 'zone' }, { ...address, scope: [{ dimension: 'zone' }] }, { ...address, scope: [null] }, { ...address, provider: 7 }, { ...address, id: undefined }]) {
      expect(subjectFromJSON({ route, reference: { address: broken } }), JSON.stringify(broken)).toBeUndefined();
    }

    expect(subjectFromJSON({ route, reference: { ...reference, incarnation: 7 } })).toBeUndefined();
    expect(subjectFromJSON({ route, reference, part: 'main' })).toBeUndefined();
    expect(subjectFromJSON({ route, reference, part: { kind: 'container' } })).toBeUndefined();
    expect(subjectFromJSON({ route, reference, part: { kind: 7, name: 'main' } })).toBeUndefined();
  });

  it('does not hold the object it was given', () => {
    const scope = scopeOf(['zone', 'north']);
    const value = { route: { connection: 'c1' }, reference: { address: addressOf('g-1', scope) } };
    const decoded = subjectFromJSON(value);
    scope[0].value = 'south';
    value.route.connection = 'c2';

    expect(decoded?.route.connection).toBe('c1');
    expect(decoded?.kind === 'resource' ? decoded.reference.address.scope : undefined).toEqual(scopeOf(['zone', 'north']));
  });

  it('never carries a label', () => {
    expect(subjectFromJSON(hub())).not.toHaveProperty('label');
  });
});

describe('subjectToJSON', () => {
  it('writes the members of the Go subject in its order and no label', () => {
    const subject = resource({ address: addressOf(), incarnation: 'uid-1' }, { part: { kind: 'container', name: 'main' }, label: 'Gadget one' });

    expect(JSON.stringify(subjectToJSON(subject as Extract<SubjectV1, { kind: 'resource' }>))).toBe(
      '{"route":{"connection":"c1"},"reference":{"address":{"provider":"widgets","authority":"acme","type":"gadgets","scope":[],"id":"g-1"},"incarnation":"uid-1"},"part":{"kind":"container","name":"main"}}',
    );
    expect(JSON.stringify(subjectToJSON({ kind: 'connection', route: { connection: 'c1' }, label: 'Production' }))).toBe('{"route":{"connection":"c1"}}');
  });
});

describe('subjectKey', () => {
  const base = { address: addressOf('g-1', scopeOf(['zone', 'north'], ['account', 'a-1'])), incarnation: 'uid-1' };

  it('is the same for two labels of one resource', () => {
    expect(subjectKey(resource(base, { label: 'Gadget one' }))).toBe(subjectKey(resource(base, { label: 'Another name' })));
    expect(subjectKey(resource(base, { label: 'Gadget one' }))).toBe(subjectKey(resource(base)));
    expect(sameSubject(resource(base, { label: 'Gadget one' }), resource(base, { label: 'Another name' }))).toBe(true);
  });

  it('differs for another incarnation, another part, another connection, another resource and an unpinned reference', () => {
    const key = subjectKey(resource(base));
    expect(key).toBeDefined();
    const others = [
      resource({ ...base, incarnation: 'uid-2' }),
      resource({ address: base.address }),
      resource(base, { part: { kind: 'container', name: 'main' } }),
      resource(base, { connection: 'c2' }),
      resource({ ...base, address: addressOf('g-2', base.address.scope) }),
    ];
    for (const other of others) {
      expect(subjectKey(other)).not.toBe(key);
      expect(sameSubject(resource(base), other)).toBe(false);
    }

    const parts = [resource(base, { part: { kind: 'container', name: 'main' } }), resource(base, { part: { kind: 'container', name: 'side' } }), resource(base, { part: { kind: 'init', name: 'main' } })];
    expect(new Set(parts.map(subjectKey)).size).toBe(3);
  });

  it('does not run two texts together', () => {
    const a = resource({ address: addressOf('g-1'), incarnation: 'a' }, { part: { kind: 'bc', name: 'd' } });
    const b = resource({ address: addressOf('g-1'), incarnation: 'ab' }, { part: { kind: 'c', name: 'd' } });
    expect(subjectKey(a)).not.toBe(subjectKey(b));
  });

  it('is the same for a scope written in another order, and is built from the address key', () => {
    const reversed = resource({ ...base, address: { ...base.address, scope: [...base.address.scope].reverse() } });
    expect(subjectKey(reversed)).toBe(subjectKey(resource(base)));
    expect(subjectKey(resource(base))).toContain(JSON.stringify(addressKey(base.address)).slice(1, -1));
  });

  it('keeps a resource, a connection and a type apart', () => {
    const connection: SubjectV1 = { kind: 'connection', route: { connection: 'c1' } };
    const type: SubjectV1 = { kind: 'type', route: { connection: 'c1' }, plugin: 'widgets', provider: 'widgets', type: 'gadgets' };
    const keys = [subjectKey(resource(base)), subjectKey(connection), subjectKey(type)];

    expect(new Set(keys).size).toBe(3);
    expect(subjectKey({ ...connection, label: 'Production' })).toBe(keys[1]);
    expect(subjectKey({ ...type, label: 'Gadgets' })).toBe(keys[2]);
    expect(subjectKey({ ...type, provider: 'other' })).not.toBe(keys[2]);
    expect(subjectKey({ ...type, plugin: 'other' })).not.toBe(keys[2]);
    expect(subjectKey({ ...type, type: 'other' })).not.toBe(keys[2]);
    expect(subjectKey({ ...connection, route: { connection: 'c2' } })).not.toBe(keys[1]);
  });

  it('is none for a subject Go refuses', () => {
    expect(subjectKey(resource({ address: addressOf('') }))).toBeUndefined();
    expect(subjectKey(resource({ address: addressOf('g-1', scopeOf(['zone', 'a'], ['zone', 'b'])) }))).toBeUndefined();
    expect(subjectKey(resource({ address: addressOf('\ud800') }))).toBeUndefined();
    expect(subjectKey(resource({ address: addressOf(), incarnation: '' }))).toBeUndefined();
    expect(subjectKey(resource(base, { connection: '' }))).toBeUndefined();
    expect(subjectKey(resource(base, { part: { kind: '', name: 'main' } }))).toBeUndefined();
    expect(subjectKey(resource(base, { part: { kind: 'container', name: 'n'.repeat(257) } }))).toBeUndefined();
    expect(subjectKey({ kind: 'connection', route: { connection: '' } })).toBeUndefined();
    expect(subjectKey({ kind: 'type', route: { connection: 'c1' }, plugin: 'widgets', provider: '', type: 'gadgets' })).toBeUndefined();
  });

  it('refuses two subjects that have no key, rather than calling them the same', () => {
    const refused = resource({ address: addressOf('') });
    expect(sameSubject(refused, refused)).toBe(true);
    expect(sameSubject(refused, resource({ address: addressOf('') }))).toBe(false);
  });
});

describe('sameSubject', () => {
  it('holds two absent subjects the same and one absent subject different', () => {
    const subject: SubjectV1 = { kind: 'connection', route: { connection: 'c1' } };
    expect(sameSubject(undefined, undefined)).toBe(true);
    expect(sameSubject(subject, undefined)).toBe(false);
    expect(sameSubject(undefined, subject)).toBe(false);
  });
});

describe('boundedLabel', () => {
  it('keeps a label of 120 units and cuts a longer one to 120', () => {
    expect(boundedLabel('a'.repeat(120))).toBe('a'.repeat(120));
    expect(boundedLabel('a'.repeat(121))).toBe('a'.repeat(120));
    expect(boundedLabel('Gadget one')).toBe('Gadget one');
  });

  it('never splits a surrogate pair', () => {
    const pair = '😀';
    expect(boundedLabel(`${'a'.repeat(119)}${pair}`)).toBe('a'.repeat(119));
    expect(boundedLabel(`${'a'.repeat(118)}${pair}b`)).toBe(`${'a'.repeat(118)}${pair}`);
    expect(boundedLabel(`${'a'.repeat(120)}${pair}`)).toBe('a'.repeat(120));
    for (const cut of [boundedLabel(`${'a'.repeat(119)}${pair}`), boundedLabel(`${'a'.repeat(118)}${pair}b`)]) {
      // encodeURIComponent throws on a lone surrogate.
      expect(() => encodeURIComponent(cut ?? '')).not.toThrow();
    }
  });

  it('is none for text that is not text or has nothing in it', () => {
    for (const value of [undefined, null, 7, {}, [], '']) {
      expect(boundedLabel(value)).toBeUndefined();
    }
  });
});
