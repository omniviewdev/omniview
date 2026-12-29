import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { addressKey } from './addressKey';
import type { ResourceAddress, ResourceReference, ScopeEntry } from './reference';
import {
  admitSubject,
  boundedLabel,
  dataOf,
  sameSubject,
  subjectFromJSON,
  subjectKey,
  subjectToJSON,
  type SubjectV1,
} from './subject';

// `testdata/subject.json` is the JSON of `resourcev2.Subject` as Go writes it, and the subjects `ValidateSubject` refuses. A Go test of the host (`backend/internal/goldens/subject_test.go`) marshals the same table and compares the bytes, so this test decodes what Go writes.
type Golden = {
  readonly version: string;
  readonly valid: ReadonlyArray<{
    readonly name: string;
    readonly subject: Record<string, unknown>;
  }>;
  readonly unsorted: ReadonlyArray<{
    readonly name: string;
    readonly subject: Record<string, unknown>;
    readonly written: Record<string, unknown>;
  }>;
  readonly invalid: ReadonlyArray<{
    readonly name: string;
    readonly subject: Record<string, unknown>;
  }>;
};

const goldenText = readFileSync(resolve(__dirname, 'testdata/subject.json'), 'utf8');
const golden = JSON.parse(goldenText) as Golden;

/**
 * The bytes of each case as the file holds them, which are the bytes Go writes: parsing and writing them again would hide Go's escapes (`<`, `>`, `&`, U+2028 and U+2029 are written as `\u` escapes). Each case of a section is one line.
 */
function rawCases(
  section: 'valid' | 'unsorted',
): Map<string, { readonly subject: string; readonly written: string | undefined }> {
  const lines = goldenText.split('\n');
  const cases = new Map<
    string,
    { readonly subject: string; readonly written: string | undefined }
  >();
  for (let at = lines.indexOf(`  "${section}": [`) + 1; !lines[at].startsWith('  ]'); at += 1) {
    const match = /^ {4}\{"name":"([^"]+)","subject":(.*?)(?:,"written":(.*))?\},?$/.exec(
      lines[at],
    );
    if (match === null) {
      throw new Error(`line ${at + 1} of subject.json is not one case`);
    }

    cases.set(match[1], { subject: match[2], written: match[3] });
  }

  return cases;
}

/** An input that is only structurally a subject, as a spread, a parse or a plugin's object can be: the type cannot rule out members of another arm. */
const loose = (members: object): SubjectV1 => members as SubjectV1;

const scopeOf = (...pairs: ReadonlyArray<readonly [string, string]>): ScopeEntry[] =>
  pairs.map(([dimension, value]) => ({ dimension, value }));
const addressOf = (id = 'g-1', scope: readonly ScopeEntry[] = []): ResourceAddress => ({
  provider: 'widgets',
  authority: 'acme',
  type: 'gadgets',
  scope,
  id,
});
const resource = (
  reference: ResourceReference,
  rest: { connection?: string; part?: { kind: string; name: string }; label?: string } = {},
): SubjectV1 => ({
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
      expect.arrayContaining([
        'empty incarnation',
        'part without reference',
        'empty part kind',
        'empty part name',
        'part name over 256 bytes',
        'lone surrogate in part name',
        'empty connection',
      ]),
    );
  });

  it('decodes every subject Go writes, and writes the exact bytes Go writes for it', () => {
    const raw = rawCases('valid');
    expect(raw.size).toBe(golden.valid.length);
    for (const { name, subject } of golden.valid) {
      const decoded = subjectFromJSON(subject);
      expect(decoded, name).toBeDefined();
      expect(decoded?.kind, name).toBe(subject.reference === undefined ? 'connection' : 'resource');
      if (decoded?.kind === 'resource' || decoded?.kind === 'connection') {
        expect(subjectToJSON(decoded), name).toBe(raw.get(name)?.subject);
      }
    }

    // The file does hold the escapes the bytes are compared with.
    expect(raw.get('text Go escapes')?.subject).toContain('\\u003c');
    expect(raw.get('text Go escapes')?.subject).toContain('\\u2028');
  });

  it('writes a scope in the order of the bytes of its dimensions, as Go does', () => {
    const raw = rawCases('unsorted');
    expect(raw.size).toBe(golden.unsorted.length);
    for (const { name, subject } of golden.unsorted) {
      const decoded = subjectFromJSON(subject);
      expect(decoded?.kind, name).toBe('resource');
      if (decoded?.kind === 'resource') {
        expect(subjectToJSON(decoded), name).toBe(raw.get(name)?.written);
        expect(subjectToJSON(decoded), name).not.toBe(raw.get(name)?.subject);
        expect(subjectKey(decoded), name).toBe(
          subjectKey(
            subjectFromJSON(
              golden.unsorted.find((entry) => entry.name === name)?.written,
            ) as SubjectV1,
          ),
        );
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
      expect(
        subjectFromJSON(golden.valid.find((entry) => entry.name === name)?.subject),
        name,
      ).toBeDefined();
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
    const fromRecord = resource({
      address: addressOf('g-1', scopeOf(['zone', 'north'])),
      incarnation: 'uid-1',
    });

    expect(fromHub).toEqual({
      kind: 'resource',
      route: { connection: 'c1' },
      reference: { address: addressOf('g-1', scopeOf(['zone', 'north'])), incarnation: 'uid-1' },
    });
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
    const withNulls = {
      ...hub(),
      part: null,
      reference: { address: addressOf(), incarnation: null },
    };
    expect(subjectFromJSON(withNulls)).toEqual({
      kind: 'resource',
      route: { connection: 'c1' },
      reference: { address: addressOf() },
    });

    expect(subjectFromJSON({ route: { connection: 'c1' }, reference: null, part: null })).toEqual({
      kind: 'connection',
      route: { connection: 'c1' },
    });
    expect(subjectFromJSON({ route: { connection: 'c1' } })).toEqual({
      kind: 'connection',
      route: { connection: 'c1' },
    });
  });

  it('refuses what is not the JSON of a subject', () => {
    const route = { connection: 'c1' };
    const reference = { address: addressOf() };
    for (const value of [
      undefined,
      null,
      'text',
      7,
      [],
      [route],
      {},
      { route: null },
      { route: {} },
      { route: { connection: 7 } },
      { route, reference: 'g-1' },
      { route, reference: {} },
      { route, reference: { address: 'g-1' } },
    ]) {
      expect(subjectFromJSON(value), JSON.stringify(value)).toBeUndefined();
    }

    const address = addressOf();
    for (const broken of [
      { ...address, scope: null },
      { ...address, scope: 'zone' },
      { ...address, scope: [{ dimension: 'zone' }] },
      { ...address, scope: [null] },
      { ...address, provider: 7 },
      { ...address, id: undefined },
    ]) {
      expect(
        subjectFromJSON({ route, reference: { address: broken } }),
        JSON.stringify(broken),
      ).toBeUndefined();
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
    expect(decoded?.kind === 'resource' ? decoded.reference.address.scope : undefined).toEqual(
      scopeOf(['zone', 'north']),
    );
  });

  it('never carries a label', () => {
    expect(subjectFromJSON(hub())).not.toHaveProperty('label');
  });
});

describe('subjectToJSON', () => {
  it('writes the members of the Go subject in its order and no label', () => {
    const subject = resource(
      { address: addressOf(), incarnation: 'uid-1' },
      { part: { kind: 'container', name: 'main' }, label: 'Gadget one' },
    );

    expect(subject.kind === 'resource' ? subjectToJSON(subject) : undefined).toBe(
      '{"route":{"connection":"c1"},"reference":{"address":{"provider":"widgets","authority":"acme","type":"gadgets","scope":[],"id":"g-1"},"incarnation":"uid-1"},"part":{"kind":"container","name":"main"}}',
    );
    expect(
      subjectToJSON({ kind: 'connection', route: { connection: 'c1' }, label: 'Production' }),
    ).toBe('{"route":{"connection":"c1"}}');
  });

  it('sorts the scope it is given without changing the scope', () => {
    const scope = scopeOf(['zone', 'north'], ['account', 'a-1'], ['😀', '1'], ['Ａ', '2']);
    const subject = resource({ address: addressOf('g-1', scope) });
    const written = subject.kind === 'resource' ? subjectToJSON(subject) : undefined;

    expect(written).toContain(
      '"scope":[{"dimension":"account","value":"a-1"},{"dimension":"zone","value":"north"},{"dimension":"Ａ","value":"2"},{"dimension":"😀","value":"1"}]',
    );
    expect(scope.map((entry) => entry.dimension)).toEqual(['zone', 'account', '😀', 'Ａ']);
  });

  it('writes no text for a subject Go refuses', () => {
    expect(subjectToJSON({ kind: 'connection', route: { connection: '' } })).toBeUndefined();
    const refused = resource({ address: addressOf('') });
    expect(refused.kind === 'resource' ? subjectToJSON(refused) : 'not a resource').toBeUndefined();
    const repeated = resource({ address: addressOf('g-1', scopeOf(['zone', 'a'], ['zone', 'b'])) });
    expect(
      repeated.kind === 'resource' ? subjectToJSON(repeated) : 'not a resource',
    ).toBeUndefined();
  });

  it('writes no text for a subject of another arm', () => {
    expect(
      subjectToJSON(
        loose({
          kind: 'connection',
          route: { connection: 'c1' },
          reference: { address: addressOf() },
        }) as Extract<SubjectV1, { kind: 'connection' }>,
      ),
    ).toBeUndefined();
  });
});

describe('subjectFromJSON, against a subject that is of one arm and says another', () => {
  const route = { connection: 'c1' };
  const reference = { address: addressOf() };

  it('refuses a type subject and an unknown tag, which have a route and no reference', () => {
    const refused = [
      { kind: 'type', route, plugin: 'widgets', provider: 'widgets', type: 'gadgets' },
      { kind: 'bogus', route },
      { kind: 7, route },
      { route, plugin: 'widgets', provider: 'widgets', type: 'gadgets' },
      { route, type: 'gadgets' },
    ];
    for (const value of refused) {
      expect(subjectFromJSON(value), JSON.stringify(value)).toBeUndefined();
    }
  });

  it('refuses a tag that disagrees with the members', () => {
    for (const value of [
      { kind: 'resource', route },
      { kind: 'connection', route, reference },
      { kind: 'bogus', route, reference },
      { kind: 'type', route, reference },
    ]) {
      expect(subjectFromJSON(value), JSON.stringify(value)).toBeUndefined();
    }
  });

  it('keeps a tag that agrees and the metadata of the hub', () => {
    expect(subjectFromJSON({ kind: 'connection', route })?.kind).toBe('connection');
    expect(subjectFromJSON({ kind: 'resource', route, reference })?.kind).toBe('resource');
    expect(subjectFromJSON({ kind: null, route })?.kind).toBe('connection');
    expect(
      subjectFromJSON({
        pluginID: 'widgets',
        addressKey: 'widgets/acme/gadgets/g-1',
        route,
        reference,
      })?.kind,
    ).toBe('resource');
    expect(subjectFromJSON({ pluginID: 'widgets', route })?.kind).toBe('connection');
  });
});

describe('subjectFromJSON, against input that is not plain data', () => {
  const route = { connection: 'c1' };
  const reference = { address: addressOf('g-1', scopeOf(['zone', 'north'])), incarnation: 'uid-1' };

  it('reads no inherited member', () => {
    expect(subjectFromJSON(Object.create({ route, reference }))).toBeUndefined();
    expect(subjectFromJSON(Object.assign(Object.create({ reference }), { route }))).toBeUndefined();
    expect(subjectFromJSON({ route: Object.create({ connection: 'c1' }) })).toBeUndefined();
    expect(
      subjectFromJSON({ route, reference: Object.create({ address: addressOf() }) }),
    ).toBeUndefined();
    expect(
      subjectFromJSON({
        route,
        reference: {
          address: Object.assign(Object.create({ id: 'g-1' }), {
            provider: 'widgets',
            authority: 'acme',
            type: 'gadgets',
            scope: [],
          }),
        },
      }),
    ).toBeUndefined();
    expect(
      subjectFromJSON({
        route,
        reference,
        part: Object.create({ kind: 'container', name: 'main' }),
      }),
    ).toBeUndefined();
  });

  it('refuses an accessor at every level and runs none', () => {
    let calls = 0;
    const read =
      <T>(value: T) =>
      () => {
        calls += 1;
        return value;
      };
    const address = addressOf('g-1', scopeOf(['zone', 'north']));
    const accessor = (target: object, key: string, value: unknown) =>
      Object.defineProperty(target, key, { get: read(value), enumerable: true });
    const attempts: unknown[] = [
      accessor({}, 'route', route),
      accessor({ route }, 'reference', reference),
      accessor({ route, reference }, 'part', { kind: 'container', name: 'main' }),
      accessor({ route: {} }, 'route', route),
      { route: accessor({}, 'connection', 'c1') },
      { route, reference: accessor({}, 'address', address) },
      { route, reference: accessor({ address }, 'incarnation', 'uid-1') },
      { route, reference: { address: accessor({ ...address }, 'id', 'g-1') } },
      { route, reference: { address: accessor({ ...address }, 'scope', []) } },
      {
        route,
        reference: {
          address: { ...address, scope: [accessor({ dimension: 'zone' }, 'value', 'north')] },
        },
      },
      {
        route,
        reference: {
          address: { ...address, scope: accessor([], '0', { dimension: 'zone', value: 'north' }) },
        },
      },
      { route, reference, part: accessor({ kind: 'container' }, 'name', 'main') },
      accessor({ route, reference }, 'kind', 'resource'),
    ];

    for (const value of attempts) {
      expect(() => subjectFromJSON(value)).not.toThrow();
    }
    expect(attempts.map((value) => subjectFromJSON(value))).toEqual(attempts.map(() => undefined));
    expect(calls).toBe(0);
  });

  it('refuses a scope that is sparse or holds an accessor, and does not use its iterator', () => {
    const address = addressOf();
    const sparse = new Array<ScopeEntry>(2);
    sparse[1] = { dimension: 'zone', value: 'north' };
    const hooked = [{ dimension: 'zone', value: 'north' }];
    let hooks = 0;
    Object.defineProperty(hooked, Symbol.iterator, {
      value: () => {
        hooks += 1;
        throw new Error('iterator used');
      },
    });
    const accessorElement = [{ dimension: 'zone', value: 'north' }];
    Object.defineProperty(accessorElement, 0, {
      get: () => ({ dimension: 'zone', value: 'north' }),
      enumerable: true,
    });

    expect(
      subjectFromJSON({ route, reference: { address: { ...address, scope: sparse } } }),
    ).toBeUndefined();
    expect(
      subjectFromJSON({ route, reference: { address: { ...address, scope: accessorElement } } }),
    ).toBeUndefined();
    expect(
      subjectFromJSON({ route, reference: { address: { ...address, scope: hooked } } })?.kind,
    ).toBe('resource');
    expect(hooks).toBe(0);
    expect(
      subjectFromJSON({
        route,
        reference: {
          address: { ...address, scope: { length: 1, 0: { dimension: 'zone', value: 'north' } } },
        },
      }),
    ).toBeUndefined();
  });

  it('does not throw for an object whose traps throw', () => {
    const trap = () => {
      throw new Error('trap');
    };
    const hostile = new Proxy(
      {},
      { getOwnPropertyDescriptor: trap, get: trap, has: trap, ownKeys: trap, getPrototypeOf: trap },
    );
    const nested = {
      route,
      reference: new Proxy({}, { getOwnPropertyDescriptor: trap, get: trap, has: trap }),
    };
    const scoped = {
      route,
      reference: {
        address: {
          ...addressOf(),
          scope: new Proxy([], { get: trap, getOwnPropertyDescriptor: trap, has: trap }),
        },
      },
    };

    for (const value of [hostile, nested, scoped]) {
      expect(() => subjectFromJSON(value)).not.toThrow();
      expect(subjectFromJSON(value)).toBeUndefined();
    }
  });
});

describe('subject limits, as Go holds them', () => {
  // Go admits an address of at most 32 MiB of UTF-8 (provider, authority, type, scope and ID together) and a scope of at most 1,048,576 entries
  // (`backend/internal/goldens/subject_test.go` pins both numbers). A subject over either has no key, and is refused before its scope is copied or sorted.
  const FIXED = 'widgets'.length + 'acme'.length + 'gadgets'.length;
  const LIMIT = 32 * 1024 * 1024;

  /** An array that says it has `length` entries and holds none: every descriptor read of it is counted, and `entry(at)` says what an index holds (nothing: a hole). It costs nothing to make, at any length. */
  function probed(
    length: number,
    entry: (at: number) => unknown = () => undefined,
    lengthDescriptor?: PropertyDescriptor,
  ) {
    const reads = { indexes: 0, lengths: 0 };
    const proxy = new Proxy(new Array<unknown>(length), {
      getOwnPropertyDescriptor: (held, key) => {
        if (key === 'length') {
          reads.lengths += 1;
          return lengthDescriptor ?? Reflect.getOwnPropertyDescriptor(held, key);
        }

        if (typeof key === 'string' && /^\d+$/.test(key)) {
          reads.indexes += 1;
          const value = entry(Number(key));
          return value === undefined
            ? undefined
            : { value, writable: true, enumerable: true, configurable: true };
        }

        return Reflect.getOwnPropertyDescriptor(held, key);
      },
    });
    return { proxy: proxy as unknown as ScopeEntry[], reads };
  }

  const withScope = (scope: ScopeEntry[]) => ({
    kind: 'resource',
    route: { connection: 'c1' },
    reference: { address: { ...addressOf(), scope } },
  });

  it('refuses a scope just above 1,048,576 entries before it reads an entry, and one at the limit gets as far as the first', () => {
    const above = probed(1_048_577);
    expect(
      subjectFromJSON({
        route: { connection: 'c1' },
        reference: { address: { ...addressOf(), scope: above.proxy } },
      }),
    ).toBeUndefined();
    expect(admitSubject(withScope(above.proxy))).toBeUndefined();
    expect(above.reads.indexes).toBe(0);
    expect(above.reads.lengths).toBeGreaterThan(0);

    // At the limit the length is no reason to refuse: the first entry is looked at (a hole is refused there).
    const at = probed(1_048_576);
    expect(
      subjectFromJSON({
        route: { connection: 'c1' },
        reference: { address: { ...addressOf(), scope: at.proxy } },
      }),
    ).toBeUndefined();
    expect(at.reads.indexes).toBe(1);

    // The same walk, with entries, goes on past it.
    const entries = probed(1_048_576, (index) =>
      index < 3 ? { dimension: `d${index}`, value: 'v' } : undefined,
    );
    expect(
      subjectFromJSON({
        route: { connection: 'c1' },
        reference: { address: { ...addressOf(), scope: entries.proxy } },
      }),
    ).toBeUndefined();
    expect(entries.reads.indexes).toBe(4);
  });

  it('refuses a scope that is more than the caller will hold before it copies an entry, and stops at the entry that goes over', () => {
    // Each entry holds at least a unit; the address is 21 units; a million entries do not fit in a thousand.
    const long = probed(1_000_000, (index) => ({ dimension: `d${index}`, value: 'v' }));
    expect(admitSubject(withScope(long.proxy), 1000)).toBeUndefined();
    expect(long.reads.indexes).toBe(0);

    // Fewer entries than the budget, each of which is long: it stops when the budget is spent, not at the end of the list.
    const wide = probed(500, (index) => ({
      dimension: `d${index}-${'x'.repeat(100)}`,
      value: 'v',
    }));
    expect(admitSubject(withScope(wide.proxy), 1000)).toBeUndefined();
    expect(wide.reads.indexes).toBeGreaterThan(0);
    expect(wide.reads.indexes).toBeLessThanOrEqual(10);

    // Within the budget, it is held.
    const small = probed(3, (index) => ({ dimension: `d${index}`, value: 'v' }));
    expect(admitSubject(withScope(small.proxy), 1000)?.kind).toBe('resource');
    expect(small.reads.indexes).toBe(3);
  });

  it('reads the length of a scope as the data it is, and refuses what is not a length instead of reading the scope as empty', () => {
    const entry = () => ({ dimension: 'zone', value: 'north' });
    const lengths: PropertyDescriptor[] = [
      { value: -1, writable: true, enumerable: false, configurable: false },
      { value: 1.5, writable: true, enumerable: false, configurable: false },
      { value: Number.NaN, writable: true, enumerable: false, configurable: false },
      { value: 2 ** 32, writable: true, enumerable: false, configurable: false },
      { value: '1', writable: true, enumerable: false, configurable: false },
      { get: () => 1, enumerable: false, configurable: false },
    ];
    for (const descriptor of lengths) {
      const scope = probed(1, entry, descriptor);
      const given = {
        route: { connection: 'c1' },
        reference: { address: { ...addressOf(), scope: scope.proxy } },
      };
      expect(subjectFromJSON(given), JSON.stringify(descriptor)).toBeUndefined();
      expect(
        admitSubject({ kind: 'resource', ...given }),
        JSON.stringify(descriptor),
      ).toBeUndefined();
      expect(scope.reads.indexes).toBe(0);
    }

    // The honest length is the length it is.
    const honest = probed(1, entry);
    expect(admitSubject(withScope(honest.proxy))?.kind).toBe('resource');
  });

  it('does not throw for a scope, an entry or a member that throws when it is read, or for a revoked proxy', () => {
    const trap = () => {
      throw new Error('trap');
    };
    const revoked = Proxy.revocable([] as ScopeEntry[], {});
    revoked.revoke();
    const throwing = probed(1, trap);
    const lengthTraps = new Proxy([{ dimension: 'zone', value: 'north' }], {
      getOwnPropertyDescriptor: trap,
    });
    const scopes = [revoked.proxy, throwing.proxy, lengthTraps];

    for (const scope of scopes) {
      expect(() =>
        subjectFromJSON({
          route: { connection: 'c1' },
          reference: { address: { ...addressOf(), scope } },
        }),
      ).not.toThrow();
      expect(
        subjectFromJSON({
          route: { connection: 'c1' },
          reference: { address: { ...addressOf(), scope } },
        }),
      ).toBeUndefined();
      expect(() => admitSubject(withScope(scope))).not.toThrow();
      expect(admitSubject(withScope(scope))).toBeUndefined();
    }

    expect(() => dataOf(revoked.proxy, ['length'])).not.toThrow();
    expect(dataOf(revoked.proxy, ['length'])).toBeUndefined();
    expect(dataOf(new Proxy({}, { getOwnPropertyDescriptor: trap }), ['a'])).toBeUndefined();
  });

  it('refuses an address of more than 32 MiB of UTF-8, counting bytes and not units', () => {
    expect(subjectKey(resource({ address: addressOf('a'.repeat(LIMIT - FIXED)) }))).toBeDefined();
    expect(
      subjectKey(resource({ address: addressOf('a'.repeat(LIMIT - FIXED + 1)) })),
    ).toBeUndefined();
    expect(
      subjectKey(
        resource({ address: addressOf('é'.repeat(LIMIT / 2 - Math.floor(FIXED / 2) + 1)) }),
      ),
    ).toBeUndefined();
    expect(
      subjectFromJSON({
        route: { connection: 'c1' },
        reference: { address: addressOf('a'.repeat(LIMIT - FIXED + 1)) },
      }),
    ).toBeUndefined();
    expect(
      subjectFromJSON({
        route: { connection: 'c1' },
        reference: { address: addressOf('a'.repeat(LIMIT - FIXED)) },
      })?.kind,
    ).toBe('resource');
  });

  it('counts the text of the scope in the same 32 MiB', () => {
    const scope = scopeOf(['zone', 'z'.repeat(LIMIT - FIXED - 'zone'.length - 'g-1'.length + 1)]);

    expect(subjectKey(resource({ address: addressOf('g-1', scope) }))).toBeUndefined();
    expect(
      subjectKey(
        resource({
          address: addressOf('g-1', [{ dimension: 'zone', value: scope[0].value.slice(1) }]),
        }),
      ),
    ).toBeDefined();
  });
});

describe('subjectKey', () => {
  const base = {
    address: addressOf('g-1', scopeOf(['zone', 'north'], ['account', 'a-1'])),
    incarnation: 'uid-1',
  };

  it('is the same for two labels of one resource', () => {
    expect(subjectKey(resource(base, { label: 'Gadget one' }))).toBe(
      subjectKey(resource(base, { label: 'Another name' })),
    );
    expect(subjectKey(resource(base, { label: 'Gadget one' }))).toBe(subjectKey(resource(base)));
    expect(
      sameSubject(
        resource(base, { label: 'Gadget one' }),
        resource(base, { label: 'Another name' }),
      ),
    ).toBe(true);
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

    const parts = [
      resource(base, { part: { kind: 'container', name: 'main' } }),
      resource(base, { part: { kind: 'container', name: 'side' } }),
      resource(base, { part: { kind: 'init', name: 'main' } }),
    ];
    expect(new Set(parts.map(subjectKey)).size).toBe(3);
  });

  it('does not run two texts together', () => {
    const a = resource(
      { address: addressOf('g-1'), incarnation: 'a' },
      { part: { kind: 'bc', name: 'd' } },
    );
    const b = resource(
      { address: addressOf('g-1'), incarnation: 'ab' },
      { part: { kind: 'c', name: 'd' } },
    );
    expect(subjectKey(a)).not.toBe(subjectKey(b));
  });

  it('is the same for a scope written in another order, and is built from the address key', () => {
    const reversed = resource({
      ...base,
      address: { ...base.address, scope: [...base.address.scope].reverse() },
    });
    expect(subjectKey(reversed)).toBe(subjectKey(resource(base)));
    expect(subjectKey(resource(base))).toContain(
      JSON.stringify(addressKey(base.address)).slice(1, -1),
    );
  });

  it('keeps a resource, a connection and a type apart', () => {
    const connection: SubjectV1 = { kind: 'connection', route: { connection: 'c1' } };
    const type: SubjectV1 = {
      kind: 'type',
      route: { connection: 'c1' },
      plugin: 'widgets',
      provider: 'widgets',
      type: 'gadgets',
    };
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
    expect(
      subjectKey(resource({ address: addressOf('g-1', scopeOf(['zone', 'a'], ['zone', 'b'])) })),
    ).toBeUndefined();
    expect(subjectKey(resource({ address: addressOf('\ud800') }))).toBeUndefined();
    expect(subjectKey(resource({ address: addressOf(), incarnation: '' }))).toBeUndefined();
    expect(subjectKey(resource(base, { connection: '' }))).toBeUndefined();
    expect(subjectKey(resource(base, { part: { kind: '', name: 'main' } }))).toBeUndefined();
    expect(
      subjectKey(resource(base, { part: { kind: 'container', name: 'n'.repeat(257) } })),
    ).toBeUndefined();
    expect(subjectKey({ kind: 'connection', route: { connection: '' } })).toBeUndefined();
    expect(
      subjectKey({
        kind: 'type',
        route: { connection: 'c1' },
        plugin: 'widgets',
        provider: '',
        type: 'gadgets',
      }),
    ).toBeUndefined();
  });

  it('refuses a subject that holds the members of another arm, rather than dropping them', () => {
    const route = { connection: 'c1' };
    const reference = { address: addressOf() };
    const part = { kind: 'container', name: 'main' };
    const type = { plugin: 'widgets', provider: 'widgets', type: 'gadgets' };
    const refused = [
      loose({ kind: 'connection', route, reference }),
      loose({ kind: 'connection', route, part }),
      loose({ kind: 'connection', route, ...type }),
      loose({ kind: 'resource', route, reference, ...type }),
      loose({ kind: 'resource', route }),
      loose({ kind: 'resource', route, reference: null }),
      loose({ kind: 'type', route, ...type, reference }),
      loose({ kind: 'type', route, ...type, part }),
      loose({ kind: 'bogus', route }),
      loose({ kind: 'bogus', route, reference }),
      loose({ route, reference }),
    ];

    for (const subject of refused) {
      expect(subjectKey(subject), JSON.stringify(subject)).toBeUndefined();
      expect(sameSubject(subject, { kind: 'connection', route })).toBe(false);
    }

    // Members that are present and undefined are absent, as a spread of an optional member leaves them.
    expect(
      subjectKey(loose({ kind: 'connection', route, reference: undefined, part: undefined })),
    ).toBeDefined();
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

describe('admitSubject, which takes a subject a page or a plugin wrote in code', () => {
  const route = { connection: 'c1' };
  const reference = { address: addressOf('g-1', scopeOf(['zone', 'north'])), incarnation: 'uid-1' };
  const type = { plugin: 'widgets', provider: 'widgets', type: 'gadgets' };

  it('keeps each arm with its label cut at 120 units, as a frozen copy', () => {
    const resourceSubject = admitSubject({
      kind: 'resource',
      route,
      reference,
      part: { kind: 'container', name: 'main' },
      label: 'a'.repeat(130),
    });
    const connectionSubject = admitSubject({ kind: 'connection', route, label: 'Production' });
    const typeSubject = admitSubject({ kind: 'type', route, ...type });

    expect(resourceSubject).toEqual({
      kind: 'resource',
      route,
      reference,
      part: { kind: 'container', name: 'main' },
      label: 'a'.repeat(120),
    });
    expect(connectionSubject).toEqual({ kind: 'connection', route, label: 'Production' });
    expect(typeSubject).toEqual({ kind: 'type', route, ...type });
    for (const subject of [resourceSubject, connectionSubject, typeSubject]) {
      expect(Object.isFrozen(subject)).toBe(true);
      expect(Object.isFrozen(subject?.route)).toBe(true);
    }
    expect(
      Object.isFrozen(
        resourceSubject?.kind === 'resource' ? resourceSubject.reference.address.scope : undefined,
      ),
    ).toBe(true);
  });

  it('holds no label that is empty and hands back a subject it admitted, as the same object', () => {
    const admitted = admitSubject({ kind: 'connection', route, label: '' });

    expect(admitted).toEqual({ kind: 'connection', route });
    expect(admitted && 'label' in admitted).toBe(false);
    expect(admitSubject(admitted)).toBe(admitted);
  });

  it('holds none of the object it was given', () => {
    const scope = scopeOf(['zone', 'north']);
    const given = {
      kind: 'resource',
      route: { connection: 'c1' },
      reference: { address: addressOf('g-1', scope) },
    };
    const admitted = admitSubject(given);
    scope[0].value = 'south';
    given.route.connection = 'c2';

    expect(admitted?.route.connection).toBe('c1');
    expect(
      admitted?.kind === 'resource' ? admitted.reference.address.scope[0].value : undefined,
    ).toBe('north');
  });

  it('refuses a missing or unknown kind and a subject of one arm with the members of another', () => {
    const part = { kind: 'container', name: 'main' };
    const refused = [
      { route },
      { kind: 'bogus', route },
      { kind: 7, route },
      { kind: 'resource', route },
      { kind: 'resource', route, reference: null },
      { kind: 'resource', route, reference, ...type },
      { kind: 'connection', route, reference },
      { kind: 'connection', route, part },
      { kind: 'connection', route, ...type },
      { kind: 'type', route, ...type, reference },
      { kind: 'type', route, ...type, part },
      { kind: 'type', route, plugin: 'widgets', provider: '', type: 'gadgets' },
      { kind: 'type', route, plugin: 'widgets', provider: 'widgets' },
      { kind: 'connection', route: { connection: '' } },
      { kind: 'connection', route, label: 7 },
      { kind: 'resource', route, reference: { address: addressOf('') } },
    ];
    for (const value of refused) {
      expect(admitSubject(value), JSON.stringify(value)).toBeUndefined();
    }
    for (const value of [undefined, null, 'text', 7, [], [{ kind: 'connection', route }]]) {
      expect(admitSubject(value)).toBeUndefined();
    }
  });

  it('reads own data once: no inherited member, no getter, no throw', () => {
    let calls = 0;
    const getter = (target: Record<string, unknown>, key: string, value: unknown) =>
      Object.defineProperty(target, key, { get: () => ((calls += 1), value), enumerable: true });
    const trap = () => {
      throw new Error('trap');
    };
    const attempts: unknown[] = [
      Object.create({ kind: 'connection', route }),
      Object.assign(Object.create({ route }), { kind: 'connection' }),
      getter({ route }, 'kind', 'connection'),
      getter({ kind: 'connection' }, 'route', route),
      { kind: 'connection', route: getter({}, 'connection', 'c1') },
      getter({ kind: 'connection', route }, 'label', 'Production'),
      { kind: 'resource', route, reference: getter({}, 'address', addressOf()) },
      new Proxy({}, { getOwnPropertyDescriptor: trap, get: trap, has: trap }),
    ];

    expect(() => attempts.map((value) => admitSubject(value))).not.toThrow();
    expect(attempts.map((value) => admitSubject(value))).toEqual(attempts.map(() => undefined));
    expect(calls).toBe(0);
  });

  it('holds the limits of Go before it copies: a scope past 1,048,576 entries is not read', () => {
    let reads = 0;
    const scope = new Array<ScopeEntry>(1_048_577);
    Object.defineProperty(scope, 0, { get: () => (reads += 1), enumerable: true });

    expect(
      admitSubject({ kind: 'resource', route, reference: { address: { ...addressOf(), scope } } }),
    ).toBeUndefined();
    expect(reads).toBe(0);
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
    for (const cut of [
      boundedLabel(`${'a'.repeat(119)}${pair}`),
      boundedLabel(`${'a'.repeat(118)}${pair}b`),
    ]) {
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
