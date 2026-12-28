import { describe, expect, it, vi } from 'vitest';
import {
  REMOVE,
  admitDraft,
  admitErrors,
  applies,
  change,
  hiddenOf,
  parseNumber,
  problemsOf,
  readAt,
  shapeOf,
  type SchemaFormObject,
  type SchemaFormValue,
} from './draft';
import {
  SCHEMA_FORM_BUDGETS,
  admitModel,
  type FormModel,
  type SchemaFormBudgets,
  type SchemaFormField,
} from './model';

const model = (fields: unknown, budgets?: SchemaFormBudgets, additional?: unknown): FormModel => {
  const result = admitModel(fields, budgets, additional);
  if ('refusal' in result) {
    throw new Error(result.refusal);
  }

  return result.model;
};

const refusal = (fields: unknown, budgets?: SchemaFormBudgets): string => {
  const result = admitModel(fields, budgets);
  if (!('refusal' in result)) {
    throw new Error('the model was admitted');
  }

  return result.refusal;
};

const draft = (value: unknown, budgets?: SchemaFormBudgets): SchemaFormObject => {
  const result = admitDraft(value, budgets);
  if ('refusal' in result) {
    throw new Error(result.refusal);
  }

  return result.draft;
};

const draftRefusal = (value: unknown, budgets?: SchemaFormBudgets): string => {
  const result = admitDraft(value, budgets);
  if (!('refusal' in result)) {
    throw new Error('the draft was admitted');
  }

  return result.refusal;
};

const small = (over: Partial<SchemaFormBudgets>): SchemaFormBudgets => ({
  ...SCHEMA_FORM_BUDGETS,
  ...over,
});

const SENTINEL = 'sk-live-7f3a9c2e41-SENTINEL';

describe('admitModel', () => {
  it('reads each field once into a model of its own', () => {
    const fields: SchemaFormField[] = [
      { name: 'name', label: 'Name', types: ['string'], required: true, default: 'widget' },
      { name: 'size', types: ['integer'] },
      { name: 'mode', types: ['string'], enum: ['a', 'b'] },
      { name: 'on', types: ['boolean'] },
      { name: 'secret', types: ['string'], writeOnly: true },
    ];
    const read = model(fields).nodes;
    expect(read.map((node) => [node.name, node.control, node.required])).toEqual([
      ['name', 'text', true],
      ['size', 'number', false],
      ['mode', 'choice', false],
      ['on', 'choice', false],
      ['secret', 'secret', false],
    ]);
    expect(read[0]?.placeholder).toBe('widget');
    expect(read[1]?.integer).toBe(true);
    expect(read[3]?.choices?.map((choice) => choice.value)).toEqual([true, false]);
    // The caller's objects are not the model's.
    expect(read[0]).not.toBe(fields[0]);
  });

  it('never keeps the default of a write-only field', () => {
    const read = model([
      {
        name: 'token',
        types: ['string'],
        writeOnly: true,
        default: SENTINEL,
        description: 'A token.',
      },
    ]);
    expect(read.nodes[0]?.control).toBe('secret');
    expect(read.nodes[0]?.placeholder).toBeUndefined();
    expect(JSON.stringify(read)).not.toContain(SENTINEL);
  });

  it('does not draw a read-only field, nor read what is under it', () => {
    const trap = vi.fn(() => []);
    const hidden = Object.defineProperty(
      { name: 'internal', types: ['object'], readOnly: true },
      'children',
      { get: trap, enumerable: true },
    );
    const read = model([
      { name: 'a', types: ['string'] },
      hidden,
      {
        name: 'b',
        types: ['object'],
        children: [{ name: 'c', types: ['string'], readOnly: true }],
      },
    ]);
    expect(trap).not.toHaveBeenCalled();
    // `b` holds nothing that can be drawn, so it is not drawn either.
    expect(read.nodes.map((node) => node.name)).toEqual(['a']);
  });

  it('refuses a getter and never runs it', () => {
    const run = vi.fn(() => 'string');
    const field = Object.defineProperty({ name: 'a' }, 'types', {
      get: () => [run()],
      enumerable: true,
    });
    expect(refusal([field])).toContain('getter');
    expect(run).not.toHaveBeenCalled();
  });

  it('reads own members only, never an inherited one', () => {
    const inherited = Object.create({
      label: 'From the prototype',
      required: true,
      readOnly: true,
    }) as Record<string, unknown>;
    inherited.name = 'a';
    inherited.types = ['string'];
    const [node] = model([inherited]).nodes;
    expect(node?.label).toBe('a');
    expect(node?.required).toBe(false);
  });

  it('refuses a Proxy whose trap throws', () => {
    const proxy = new Proxy(
      { name: 'a' },
      {
        getOwnPropertyDescriptor() {
          throw new Error('trap');
        },
      },
    );
    expect(refusal([proxy])).toContain('could not be read');
  });

  it.each([
    ['a name twice', [{ name: 'a' }, { name: 'a' }], 'twice'],
    ['no name', [{ types: ['string'] }], 'no name'],
    [
      'read-only and write-only',
      [{ name: 'a', readOnly: true, writeOnly: true }],
      'both read-only and write-only',
    ],
    [
      'conditional with no condition',
      [{ name: 'a', applicability: 'conditional' }],
      'names no condition',
    ],
    [
      'conditions on an unconditional field',
      [{ name: 'a', conditions: [{ when: [{ path: ['b'], present: true }] }] }],
      'is not conditional',
    ],
    [
      'a condition with no test',
      [{ name: 'a', applicability: 'conditional', conditions: [{ when: [] }] }],
      'no tests',
    ],
    [
      'a test that says both words',
      [
        {
          name: 'a',
          applicability: 'conditional',
          conditions: [{ when: [{ path: ['b'], present: true, equals: [1] }] }],
        },
      ],
      'exactly one',
    ],
    [
      'a choice of the wrong type',
      [{ name: 'a', types: ['integer'], enum: ['x'] }],
      'not of the field',
    ],
    ['an empty enum', [{ name: 'a', enum: [] }], 'empty'],
    ['an object default', [{ name: 'a', types: ['string'], default: { x: 1 } }], 'must be text'],
    ['a type that is no type', [{ name: 'a', types: ['text'] }], 'no type'],
    ['members and elements', [{ name: 'a', children: [], items: {} }], 'both members and elements'],
    [
      'members on a string',
      [{ name: 'a', types: ['string'], children: [{ name: 'b' }] }],
      'not an object',
    ],
    ['a field that is not an object', ['a'], 'must be an object'],
    ['fields that are not a list', { name: 'a' }, 'must be a list'],
    ['a list with a gap', [, { name: 'a' }], 'gap'],
    ['a label that is not text', [{ name: 'a', label: 4 }], 'must be text'],
  ])('refuses %s', (_what, fields, sentence) => {
    expect(refusal(fields)).toContain(sentence);
  });

  it('refuses a model over a budget whole, level by level and without recursion', () => {
    expect(refusal([{ name: 'a' }, { name: 'b' }, { name: 'c' }], small({ fields: 2 }))).toContain(
      'more than 2',
    );
    let nested: SchemaFormField = { name: 'leaf', types: ['string'] };
    for (let depth = 0; depth < 20_000; depth += 1) {
      nested = { name: 'n', types: ['object'], children: [nested] };
    }

    expect(refusal([nested])).toContain('levels deep');
    expect(refusal([{ name: 'a', enum: ['x', 'y', 'z'] }], small({ choices: 2 }))).toContain(
      'more than 2',
    );
    expect(refusal([{ name: 'a', label: 'long text' }], small({ text: 3 }))).toContain(
      'characters of text',
    );
  });

  it('draws a control and bidi formatting character in a name as its escape', () => {
    const [node] = model([
      {
        name: 'a',
        label: 'Admin\u202Eenabled\u0000',
        description: 'x\u2066y',
        types: ['string'],
        enum: ['p\u202Eq'],
      },
    ]).nodes;
    expect(node?.label).toBe('Admin\\u202Eenabled\\u0000');
    expect(node?.description).toBe('x\\u2066y');
    expect(node?.choices?.[0]?.label).toBe('p\\u202Eq');
  });

  it('says why a field is not one a form can edit', () => {
    const read = model([
      { name: 'free', types: ['object'] },
      { name: 'either', types: ['string', 'integer'] },
      { name: 'secretNumber', types: ['integer'], writeOnly: true },
    ]).nodes;
    expect(read.map((node) => node.control)).toEqual(['unsupported', 'unsupported', 'unsupported']);
    expect(read.map((node) => node.reason)).toEqual([
      'The schema does not describe its members.',
      'The schema says it may be more than one type.',
      'It is a secret that is not text.',
    ]);
  });

  it('reads the members an object does not name, and takes a field with no type as any JSON value', () => {
    const read = model([
      { name: 'env', types: ['object'], additional: { types: ['string'] } },
      { name: 'free', types: ['object'], additional: {} },
      { name: 'any' },
      { name: 'auth', types: ['object'], writeOnly: true, additional: { types: ['string'] } },
    ]);
    expect(read.nodes.map((node) => [node.name, node.control, node.extra?.control])).toEqual([
      ['env', 'group', 'text'],
      ['free', 'group', 'json'],
      ['any', 'json', undefined],
    ]);
    expect(model([], undefined, {}).extra?.control).toBe('json');
    expect(
      refusal([
        {
          name: 'm',
          types: ['object'],
          additional: { types: ['object'], children: [{ name: 'x', types: ['string'] }] },
        },
      ]),
    ).toContain('one value');
  });

  it('does not draw a list whose elements cannot be changed', () => {
    expect(
      model([{ name: 'l', types: ['array'], items: { types: ['string'], readOnly: true } }]).nodes,
    ).toEqual([]);
  });

  it('reads each descriptor of a list once, and refuses a list whose trap throws or that was revoked', () => {
    const reads = new Map<PropertyKey, number>();
    const fields = new Proxy(
      [
        { name: 'a', types: ['string'] },
        { name: 'b', types: ['string'] },
      ],
      {
        getOwnPropertyDescriptor: (target, key) => {
          reads.set(key, (reads.get(key) ?? 0) + 1);
          return Reflect.getOwnPropertyDescriptor(target, key);
        },
      },
    );
    model(fields);
    expect(Object.fromEntries(reads)).toEqual({ length: 1, 0: 1, 1: 1 });
    const throwing = new Proxy([{ name: 'a', types: ['string'] }], {
      getOwnPropertyDescriptor: (target, key) => {
        if (key === '0') {
          throw new Error('trap');
        }

        return Reflect.getOwnPropertyDescriptor(target, key);
      },
    });
    expect(refusal(throwing)).toContain('could not be read');
    const revoked = Proxy.revocable([], {});
    revoked.revoke();
    expect(refusal(revoked.proxy)).toContain('could not be read');
  });

  it('makes every field under a write-only one a secret: text is a secret input, anything else is not edited, and no default is kept', () => {
    const read = model([
      {
        name: 'auth',
        types: ['object'],
        writeOnly: true,
        children: [
          { name: 'user', types: ['string'], default: SENTINEL },
          { name: 'pin', types: ['integer'] },
          { name: 'keys', types: ['array'], items: { types: ['string'] } },
        ],
      },
      { name: 'tokens', types: ['array'], items: { types: ['string'], writeOnly: true } },
      {
        name: 'creds',
        types: ['array'],
        items: {
          types: ['object'],
          writeOnly: true,
          children: [{ name: 'key', types: ['string'] }],
        },
      },
    ]);
    const [auth, tokens, creds] = read.nodes;
    expect(auth?.kids.map((kid) => [kid.name, kid.control, kid.secret])).toEqual([
      ['user', 'secret', true],
      ['pin', 'unsupported', true],
      ['keys', 'unsupported', true],
    ]);
    // A list whose element is a secret is not edited, and is a secret itself: an error under it is not drawn as written.
    expect([tokens?.control, tokens?.secret, tokens?.item]).toEqual([
      'unsupported',
      true,
      undefined,
    ]);
    expect([creds?.control, creds?.secret, creds?.item]).toEqual(['unsupported', true, undefined]);
    expect(JSON.stringify(read)).not.toContain(SENTINEL);
  });

  it('keeps the model it made frozen', () => {
    const read = model([
      { name: 'a', types: ['object'], children: [{ name: 'b', types: ['string'] }] },
    ]);
    expect(Object.isFrozen(read.nodes[0])).toBe(true);
    expect(Object.isFrozen(read.nodes[0]?.kids)).toBe(true);
  });
});

describe('admitDraft', () => {
  it("is a frozen copy: later changes to the caller's object do not reach it", () => {
    const source = { a: { b: [1, 2] }, c: 'x' };
    const copy = draft(source);
    expect(copy).not.toBe(source);
    expect(copy.a).not.toBe(source.a);
    source.a.b.push(3);
    source.c = 'y';
    expect(copy).toEqual({ a: { b: [1, 2] }, c: 'x' });
    expect(Object.isFrozen(copy)).toBe(true);
    expect(Object.isFrozen((copy.a as { b: unknown }).b)).toBe(true);
  });

  it('keeps the members no field describes', () => {
    expect(draft({ known: 1, other: { deep: [true, null] } })).toEqual({
      known: 1,
      other: { deep: [true, null] },
    });
  });

  it('hands back a draft the form made as it is, so a change is not read again', () => {
    const first = draft({ a: 1 });
    expect(draft(first)).toBe(first);
    const next = change(first, ['a'], 2);
    expect(draft(next)).toBe(next);
  });

  it('is the empty object when there is no draft', () => {
    expect(draft(undefined)).toEqual({});
  });

  it('refuses a getter and never runs it', () => {
    const run = vi.fn(() => 'secret');
    const source = Object.defineProperty({ a: { b: 1 } }, 'c', { get: run, enumerable: true });
    expect(draftRefusal(source)).toContain('/c as a getter');
    expect(run).not.toHaveBeenCalled();
    const nested = { a: Object.defineProperty({}, 'g', { get: run, enumerable: true }) };
    expect(draftRefusal(nested)).toContain('/a/g as a getter');
    expect(run).not.toHaveBeenCalled();
  });

  it('refuses what JSON cannot hold, and says where', () => {
    expect(draftRefusal({ a: [1, { b: undefined }] })).toContain('/a/1/b');
    expect(draftRefusal({ a: Number.NaN })).toContain('not finite');
    expect(draftRefusal({ a: 1n })).toContain('JSON cannot hold');
    expect(draftRefusal({ a: () => 1 })).toContain('JSON cannot hold');
    expect(draftRefusal({ a: new Date(0) })).toContain('not plain data');
    expect(draftRefusal({ a: new Map() })).toContain('not plain data');
    expect(draftRefusal({ [Symbol('s')]: 1 })).toContain('symbol');
    expect(draftRefusal(null)).toContain('must be an object');
    expect(draftRefusal([1])).toContain('must be an object');
    expect(draftRefusal('text')).toContain('must be an object');
  });

  it('refuses a list with a gap or an extra member', () => {
    expect(draftRefusal({ a: [1, , 3] })).toContain('gap');
    const extra: unknown[] = [1];
    (extra as unknown as Record<string, unknown>).tag = 'x';
    expect(draftRefusal({ a: extra })).toContain('extra member');
  });

  it('refuses a cycle, and copies an object that is held in two places twice', () => {
    const cycle: Record<string, unknown> = { a: 1 };
    cycle.self = { inner: cycle };
    expect(draftRefusal(cycle)).toContain('holds itself at /self/inner');
    const shared = { x: 1 };
    const both = draft({ first: shared, second: shared });
    expect(both.first).toEqual(both.second);
    expect(both.first).not.toBe(both.second);
  });

  it('keeps a member named __proto__ as a member', () => {
    const copy = draft(JSON.parse('{"__proto__": {"polluted": true}, "a": 1}') as unknown);
    expect(Object.hasOwn(copy, '__proto__')).toBe(true);
    expect(Object.getPrototypeOf(copy)).toBe(Object.prototype);
    expect(Object.hasOwn({}, 'polluted')).toBe(false);
    expect('polluted' in {}).toBe(false);
  });

  it('refuses a draft over a budget whole, level by level and without recursion', () => {
    expect(draftRefusal({ a: 1, b: 2, c: 3 }, small({ nodes: 3 }))).toContain('more than 3 values');
    expect(draftRefusal({ a: 'long text' }, small({ valueText: 4 }))).toContain(
      'characters of text',
    );
    let nested: Record<string, unknown> = {};
    for (let depth = 0; depth < 20_000; depth += 1) {
      nested = { n: nested };
    }

    expect(draftRefusal(nested)).toContain('levels deep');
  });

  it('refuses a Proxy whose trap throws', () => {
    const proxy = new Proxy(
      { a: 1 },
      {
        ownKeys() {
          throw new Error('trap');
        },
      },
    );
    expect(draftRefusal({ p: proxy })).toContain('could not be read');
  });
});

describe('change', () => {
  const start = draft({
    spec: { replicas: 1, image: 'x' },
    other: { keep: true },
    list: [1, 2, 3],
  });

  it('copies only what lies on the path', () => {
    const next = change(start, ['spec', 'replicas'], 2);
    expect(next).toEqual({
      spec: { replicas: 2, image: 'x' },
      other: { keep: true },
      list: [1, 2, 3],
    });
    expect(next.other).toBe(start.other);
    expect(next.list).toBe(start.list);
    expect(next.spec).not.toBe(start.spec);
    expect(Object.isFrozen(next.spec)).toBe(true);
  });

  it('returns the draft itself when nothing changes', () => {
    expect(change(start, ['spec', 'replicas'], 1)).toBe(start);
    expect(change(start, ['spec', 'missing'], REMOVE)).toBe(start);
    expect(change(start, ['nothing', 'deeper'], REMOVE)).toBe(start);
  });

  it('starts an object that is not there', () => {
    expect(change(start, ['new', 'inner'], 'v')).toEqual({ ...start, new: { inner: 'v' } });
  });

  it('removes a member, and the object it leaves empty, but never the top', () => {
    expect(change(start, ['spec', 'replicas'], REMOVE)).toEqual({
      spec: { image: 'x' },
      other: { keep: true },
      list: [1, 2, 3],
    });
    expect(change(start, ['other', 'keep'], REMOVE)).toEqual({
      spec: { replicas: 1, image: 'x' },
      list: [1, 2, 3],
    });
    expect(change(draft({ only: { one: 1 } }), ['only', 'one'], REMOVE)).toEqual({});
  });

  it('tells -0 from 0', () => {
    const zero = draft({ a: 0 });
    expect(Object.is(change(zero, ['a'], -0).a, -0)).toBe(true);
  });

  it('keeps an element of a list whose last member is removed: only an object member is taken with it', () => {
    expect(
      change(draft({ list: [{ only: 1 }], g: { only: 1 } }), ['list', 0, 'only'], REMOVE),
    ).toEqual({ list: [{}], g: { only: 1 } });
  });

  it('changes, adds and removes an element of a list', () => {
    expect(change(start, ['list', 1], 9).list).toEqual([1, 9, 3]);
    expect(change(start, ['list', 3], 4).list).toEqual([1, 2, 3, 4]);
    expect(change(start, ['list', 0], REMOVE).list).toEqual([2, 3]);
  });

  it('keeps a member named __proto__ a member', () => {
    const next = change(start, ['__proto__', 'x'], 1);
    expect(Object.hasOwn(next, '__proto__')).toBe(true);
    expect('x' in {}).toBe(false);
  });
});

describe('readAt', () => {
  it('reads own members only', () => {
    const value = draft({ a: { b: [10, 20] } });
    expect(readAt(value, ['a', 'b', 1])).toBe(20);
    expect(readAt(value, ['a', 'toString'])).toBeUndefined();
    expect(readAt(value, ['a', 'b', 'length'])).toBeUndefined();
    expect(readAt(value, ['a', 'b', 9])).toBeUndefined();
    expect(readAt(value, ['x', 'y'])).toBeUndefined();
  });
});

describe('applicability', () => {
  const read = model([
    { name: 'mode', types: ['string'], enum: ['plain', 'tls'] },
    {
      name: 'cert',
      types: ['string'],
      applicability: 'conditional',
      conditions: [{ when: [{ path: ['mode'], equals: ['tls'] }] }],
    },
    {
      name: 'either',
      types: ['string'],
      applicability: 'conditional',
      conditions: [
        {
          when: [
            { path: ['mode'], equals: ['plain'] },
            { path: ['cert'], present: false },
          ],
        },
        { when: [{ path: ['cert'], present: true }] },
      ],
    },
  ]);
  const [, cert, either] = read.nodes;

  it('holds while a condition holds: any condition, every test of it', () => {
    expect([
      applies(cert!, draft({ mode: 'tls' })),
      applies(cert!, draft({ mode: 'plain' })),
      applies(cert!, draft({})),
    ]).toEqual([true, false, false]);
    expect([
      applies(either!, draft({ mode: 'plain' })),
      applies(either!, draft({ mode: 'plain', cert: 'x' })),
      applies(either!, draft({ mode: 'tls', cert: 'x' })),
      applies(either!, draft({ mode: 'tls' })),
    ]).toEqual([true, true, true, false]);
  });

  it('says in one key which fields changed shape, and who is hidden', () => {
    expect(shapeOf(read, draft({ mode: 'tls' }))).toBe('10');
    expect(shapeOf(read, draft({ mode: 'plain' }))).toBe('01');
    expect([...hiddenOf(read, '01')]).toEqual([cert!.id]);
    expect([...hiddenOf(read, '00')]).toEqual([cert!.id, either!.id]);
  });
});

describe('parseNumber', () => {
  it.each([
    ['12', false, 12],
    ['-0.5', false, -0.5],
    ['.5', false, 0.5],
    ['1e3', false, 1000],
    [' 7 ', true, 7],
    ['1e3', true, 1000],
  ])('reads %s', (text, integer, value) => {
    expect(parseNumber(text, integer)).toEqual({ value });
  });

  it.each([
    ['', false, 'Enter a number.'],
    ['abc', false, 'Enter a number.'],
    ['1e', false, 'Enter a number.'],
    ['0x10', false, 'Enter a number.'],
    ['Infinity', false, 'Enter a number.'],
    ['1.5', true, 'Enter a whole number.'],
    ['x', true, 'Enter a whole number.'],
    ['9007199254740993', true, 'This number cannot be kept exactly.'],
    ['9007199254740993', false, 'This number cannot be kept exactly.'],
    ['0.30000000000000001', false, 'This number cannot be kept exactly.'],
    ['1e999', false, 'Too large to edit here.'],
  ])('says what is wrong with %s', (text, integer, message) => {
    expect(parseNumber(text, integer)).toEqual({ message });
  });

  it('keeps -0, and a decimal point still being typed', () => {
    const negative = parseNumber('-0', false);
    expect('value' in negative && Object.is(negative.value, -0)).toBe(true);
    expect(parseNumber('1.', false)).toEqual({ value: 1 });
    expect(parseNumber('1.50', false)).toEqual({ value: 1.5 });
    expect(parseNumber('0.1', false)).toEqual({ value: 0.1 });
  });
});

describe('problemsOf', () => {
  const read = model([
    { name: 'name', types: ['string'], required: true },
    { name: 'opt', types: ['string'] },
    {
      name: 'group',
      types: ['object'],
      children: [{ name: 'need', types: ['string'], required: true }],
    },
    {
      name: 'list',
      types: ['array'],
      items: {
        types: ['object'],
        children: [{ name: 'port', types: ['integer'], required: true }],
      },
    },
    {
      name: 'tls',
      types: ['string'],
      required: true,
      applicability: 'conditional',
      conditions: [{ when: [{ path: ['opt'], equals: ['yes'] }] }],
    },
  ]);
  const none = new Set<number>();
  const hidden = hiddenOf(read, '0');

  it('asks nothing before a submit was tried, except the number text that is not one, and only of a field that is drawn', () => {
    expect([...problemsOf(read, draft({}), none, new Map(), false)]).toEqual([]);
    expect([
      ...problemsOf(
        read,
        draft({}),
        none,
        new Map([['/opt', { text: 'x', message: 'Enter a number.' }]]),
        false,
      ),
    ]).toEqual([['/opt', 'Enter a number.']]);
    expect([
      ...problemsOf(
        read,
        draft({}),
        hidden,
        new Map([['/tls', { text: 'x', message: 'Enter a number.' }]]),
        true,
      ),
    ]).toEqual([['/name', 'Required.']]);
  });

  it('asks for a required field that is not there, and for no other', () => {
    expect([...problemsOf(read, draft({ name: 'x' }), hidden, new Map(), true)]).toEqual([]);
    expect([...problemsOf(read, draft({}), hidden, new Map(), true)]).toEqual([
      ['/name', 'Required.'],
    ]);
  });

  it('asks a required field of an object only once the object is started, and each element of a list', () => {
    const found = problemsOf(
      read,
      draft({ name: 'x', group: { other: 1 }, list: [{ port: 1 }, {}] }),
      hidden,
      new Map(),
      true,
    );
    expect([...found].sort()).toEqual([
      ['/group/need', 'Required.'],
      ['/list/1/port', 'Required.'],
    ]);
  });

  it('does not ask a field that does not apply', () => {
    expect(problemsOf(read, draft({ name: 'x' }), hidden, new Map(), true).has('/tls')).toBe(false);
    expect(
      problemsOf(read, draft({ name: 'x', opt: 'yes' }), none, new Map(), true).get('/tls'),
    ).toBe('Required.');
  });
});

describe('admitErrors', () => {
  it('reads the sentences once, each as one line with its escapes', () => {
    const { byPointer, omitted } = admitErrors({ '/a': 'Bad.\nWorse.', '/b': 'x\u202Ey' });
    expect([...byPointer]).toEqual([
      ['/a', 'Bad. ↵ Worse.'],
      ['/b', 'x\\u202Ey'],
    ]);
    expect(omitted).toBe(0);
  });

  it('counts what it does not keep: a getter that is never run, a value that is not text, what is over the budget', () => {
    const run = vi.fn(() => 'run');
    const source = Object.defineProperty({ '/a': 'ok', '/b': 4 }, '/c', {
      get: run,
      enumerable: true,
    });
    expect(admitErrors(source).omitted).toBe(2);
    expect(run).not.toHaveBeenCalled();
    expect(admitErrors({ '/a': '1', '/b': '2', '/c': '3' }, small({ errors: 2 }))).toMatchObject({
      omitted: 1,
    });
    expect(admitErrors(['not', 'a map']).omitted).toBe(1);
  });

  it('keeps only own members', () => {
    const inherited = Object.create({ '/p': 'from the prototype' }) as Record<string, string>;
    inherited['/own'] = 'mine';
    expect([...admitErrors(inherited).byPointer.keys()]).toEqual(['/own']);
  });
});

it('keeps the draft type a plain value', () => {
  const value: SchemaFormValue = draft({ a: [1] });
  expect(value).toEqual({ a: [1] });
});
