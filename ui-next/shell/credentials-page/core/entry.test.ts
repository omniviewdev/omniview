import { describe, expect, it } from 'vitest';
import {
  declaredOf,
  hasProblems,
  inLabels,
  materialOf,
  originOf,
  problemsOf,
  reasonOf,
  sectionsOf,
  startOf,
  withoutSecrets,
  type Draft,
} from './entry';
import type { WireDeclarations, WireField, WireType } from './types';

const field = (
  name: string,
  over: Partial<NonNullable<WireDeclarations>['types'][number]['fields'][number]> = {},
) => ({
  name,
  secret: false,
  required: true,
  format: 'text',
  multiline: false,
  maxBytes: 0,
  ...over,
});

const WIRE: WireDeclarations = {
  reason: '',
  maxLabelBytes: 16,
  types: [
    {
      id: 'core.basic/v1',
      fields: [
        field('username', { maxBytes: 8 }),
        field('password', { secret: true }),
        field('note', { required: false }),
      ],
    },
    {
      id: 'core.x509/v1',
      fields: [field('key', { secret: true, multiline: true, maxBytes: 100 })],
    },
    { id: 'vendor.custom/v2', fields: [] },
  ],
};

/** What a person typed, by the name of the field. */
const typed = (label: string, values: ReadonlyArray<readonly [string, string]> = []): Draft => ({
  label,
  values: new Map(values),
});

describe('the slots a plugin declares: every type a slot accepts, whole', () => {
  it("keeps up to 64 accepted types, as the SDK admits, and each type id whole up to the SDK's 512 bytes, so that two ids that differ only far along stay two", () => {
    const ids = Array.from(
      { length: 64 },
      (_, index) => `atlas.t${String(index + 1).padStart(2, '0')}/v1`,
    );
    expect(
      declaredOf({
        reason: '',
        maxLabelBytes: 0,
        types: [],
        slots: [{ name: 'api', accepts: [...ids, 'atlas.t65/v1'] }],
      }).slots[0]?.accepts,
    ).toEqual(ids);
    const long = (tail: string): string => `atlas.${'a'.repeat(122)}${tail}/v1`;
    expect(
      declaredOf({
        reason: '',
        maxLabelBytes: 0,
        types: [],
        slots: [{ name: 'api', accepts: [long('b'), long('c')] }],
      }).slots[0]?.accepts,
    ).toEqual([long('b'), long('c')]);
  });
});

describe('what a person may enter, from what the plugin declares', () => {
  it("titles a canonical type by the host's word and any other by its id read as words, and offers every type: one with a field of several lines too, with what the form needs to draw it", () => {
    expect(declaredOf(WIRE).types.map(({ id, word }) => ({ id, word }))).toEqual([
      { id: 'core.basic/v1', word: 'Username and password' },
      { id: 'core.x509/v1', word: 'X.509 certificate' },
      { id: 'vendor.custom/v2', word: 'Custom v2' },
    ]);
    expect(declaredOf(WIRE).types[1]?.fields).toEqual([
      {
        name: 'key',
        label: 'Key',
        secret: true,
        required: true,
        multiline: true,
        maxBytes: 100,
        help: '',
        placeholder: '',
        group: '',
        initial: '',
        order: 0,
        choices: [],
        format: 'text',
      },
    ]);
  });

  it('labels each field by its declared label, else by its name read as words, and by the name itself where two fields of a type would read alike, declared or not', () => {
    const wire: Parameters<typeof declaredOf>[0] = {
      reason: '',
      maxLabelBytes: 256,
      types: [
        {
          id: 'core.aws-credentials/v1',
          fields: [
            field('access_key_id'),
            field('secret_access_key', { secret: true }),
            field('session_token', { secret: true, required: false }),
          ],
        },
        {
          id: 'vendor.same/v1',
          fields: [field('access_key'), field('access-key'), field('region')],
        },
        {
          id: 'vendor.said/v1',
          fields: [
            field('region', { label: 'Where' }),
            field('token', { label: '' }),
            field('other'),
          ],
        },
        {
          id: 'vendor.alike/v1',
          fields: [field('a', { label: 'Key' }), field('b', { label: 'Key' }), field('key')],
        },
        {
          id: 'vendor.chain/v1',
          fields: [
            field('a', { label: 'X' }),
            field('b', { label: 'X' }),
            field('c', { label: 'a' }),
          ],
        },
      ],
    };
    const { types } = declaredOf(wire);
    expect(types[0]?.word).toBe('AWS credentials');
    expect(types[0]?.fields.map((one) => one.label)).toEqual([
      'Access key ID',
      'Secret access key',
      'Session token',
    ]);
    expect(types[1]?.fields.map((one) => one.label)).toEqual([
      'access_key',
      'access-key',
      'Region',
    ]);
    expect(types[2]?.fields.map((one) => one.label)).toEqual(['Where', 'Token', 'Other']);
    expect(types[3]?.fields.map((one) => one.label)).toEqual(['a', 'b', 'key']);
    // The name that a clash falls back to may be another field's label: that is a clash too, and it is resolved the same way.
    expect(types[4]?.fields.map((one) => one.label)).toEqual(['a', 'b', 'c']);
  });

  it("has no type for a plugin that is not loaded, the host's longest label when it says none, and drops what has no name", () => {
    expect(declaredOf({ reason: 'not-loaded', maxLabelBytes: 0, types: [] })).toEqual({
      types: [],
      slots: [],
      maxLabel: 256,
    });
    expect(declaredOf(null)).toEqual({ types: [], slots: [], maxLabel: 256 });
    expect(
      declaredOf({
        ...WIRE,
        types: [
          { id: ' ', fields: [] },
          { id: 'a/v1', fields: [field(''), field('ok')] },
        ],
      }).types,
    ).toMatchObject([{ id: 'a/v1', fields: [{ name: 'ok' }] }]);
  });

  it('reads the words a plugin declares for a slot: its title and what it is for, cleaned, and the name where it declares no title', () => {
    const slots = declaredOf({
      ...WIRE,
      slots: [
        {
          name: 'api',
          accepts: [],
          title: 'API access\u202e',
          description: 'Reaches the deploy API.\u0000',
        },
        { name: 'deploy', accepts: [], title: '  ' },
      ],
    }).slots;
    expect(slots).toEqual([
      { name: 'api', accepts: [], title: 'API access', description: 'Reaches the deploy API.' },
      { name: 'deploy', accepts: [], title: 'deploy', description: '' },
    ]);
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
    expect(slots).toEqual([
      { name: 'api', accepts: ['core.bearer/v1', 'core.basic/v1'], title: 'api', description: '' },
      { name: 'deploy', accepts: [], title: 'deploy', description: '' },
      { name: 'odd name', accepts: ['vendor.k/v1'], title: 'odd name', description: '' },
    ]);
    expect(
      declaredOf({
        ...WIRE,
        slots: Array.from({ length: 40 }, (_, index) => ({
          name: `slot-${String(index)}`,
          accepts: [],
        })),
      }).slots,
    ).toHaveLength(32);
    expect(declaredOf({ ...WIRE, slots: null }).slots).toEqual([]);
    expect(declaredOf(WIRE).slots).toEqual([]);
  });

  it('asks for the label and each required field, counts bytes and not characters, and says nothing of an optional field left empty', () => {
    const type = declaredOf(WIRE).types[0];
    expect(problemsOf(type, typed(''), 16, true)).toEqual({
      label: 'Required. Name it.',
      fields: new Map([
        ['username', 'Required. Enter a value.'],
        ['password', 'Required. Enter a value.'],
      ]),
    });
    // Eight characters of two bytes each are 16 bytes: over the field's 8, and a label of 9 such characters is over the host's 16.
    expect(
      problemsOf(
        type,
        typed('ééééééééé', [
          ['username', 'éééééééé'],
          ['password', 'x'],
        ]),
        16,
        true,
      ),
    ).toEqual({
      label: 'Too long. Use 16 bytes or fewer.',
      fields: new Map([['username', 'Too long. Use 8 bytes or fewer.']]),
    });
    expect(
      hasProblems(
        problemsOf(
          type,
          typed('staging', [
            ['username', 'deploy'],
            ['password', 'x'],
          ]),
          16,
          true,
        ),
      ),
    ).toBe(false);
  });

  it('says the first thing to do before the form can be sent, in the order the form is drawn: the name, then each required field in its order, then what is too long, and nothing for a draft that is fine', () => {
    const type = declaredOf(WIRE).types[0];
    expect(reasonOf(type, typed(''), 16, true)).toBe('Name it.');
    expect(reasonOf(type, typed('   '), 16, true)).toBe('Name it.');
    expect(reasonOf(type, typed('staging'), 16, true)).toBe('Enter username.');
    expect(reasonOf(type, typed('staging', [['username', 'deploy']]), 16, true)).toBe(
      'Enter password.',
    );
    expect(
      reasonOf(
        type,
        typed('ééééééééé', [
          ['username', 'deploy'],
          ['password', 'x'],
        ]),
        16,
        true,
      ),
    ).toBe('The name is too long.');
    expect(
      reasonOf(
        type,
        typed('staging', [
          ['username', 'éééééééé'],
          ['password', 'x'],
        ]),
        16,
        true,
      ),
    ).toBe('Username is too long.');
    expect(
      reasonOf(
        type,
        typed('staging', [
          ['username', 'deploy'],
          ['password', 'x'],
        ]),
        16,
        true,
      ),
    ).toBeUndefined();
    // A form with no label (the values of a credential are replaced) asks for the fields only; a rename has no fields.
    expect(reasonOf(type, typed(''), 16, false)).toBe('Enter username.');
    expect(reasonOf(undefined, typed(''), 16, true)).toBe('Name it.');
    expect(reasonOf(undefined, typed('new name'), 16, true)).toBeUndefined();
  });

  it('holds a field of several lines to the same rules: required, and its limit in bytes, which a multi-byte character and a line break count in', () => {
    const type = declaredOf(WIRE).types[1];
    expect(problemsOf(type, typed('mesh'), 16, true).fields).toEqual(
      new Map([['key', 'Required. Enter a value.']]),
    );
    // 33 characters of three bytes are 99 bytes, and a line feed makes 100: the limit. One more byte is over it.
    const key = '\u20ac'.repeat(33);
    expect(hasProblems(problemsOf(type, typed('mesh', [['key', `${key}\n`]]), 16, true))).toBe(
      false,
    );
    expect(problemsOf(type, typed('mesh', [['key', `${key}\n\n`]]), 16, true).fields).toEqual(
      new Map([['key', 'Too long. Use 100 bytes or fewer.']]),
    );
    // A key is sent exactly as it was typed or pasted: its last line break, and its blank lines, are part of it.
    expect(materialOf(type, typed('mesh', [['key', 'a\n\nb\n']]))).toEqual({ key: 'a\n\nb\n' });
  });

  it('asks for no label where the form has none (a replacement), and for no field where it has none (a rename)', () => {
    const type = declaredOf(WIRE).types[0];
    expect(
      problemsOf(
        type,
        typed('', [
          ['username', 'u'],
          ['password', 'p'],
        ]),
        16,
        false,
      ),
    ).toEqual({ label: undefined, fields: new Map() });
    expect(problemsOf(undefined, typed('new name'), 16, true)).toEqual({
      label: undefined,
      fields: new Map(),
    });
  });

  it('keeps no problem line with a value in it, however long the value is', () => {
    const type = declaredOf(WIRE).types[0];
    const lines = [
      ...problemsOf(
        type,
        typed('staging', [
          ['username', 'a-secret-that-is-too-long'],
          ['password', 'p'],
        ]),
        16,
        true,
      ).fields.values(),
    ];
    expect(lines).toEqual(['Too long. Use 8 bytes or fewer.']);
  });

  it('sends only the declared fields that have a value, as they were typed', () => {
    const type = declaredOf(WIRE).types[0];
    expect(
      materialOf(
        type,
        typed('x', [
          ['username', ' deploy '],
          ['password', 'p'],
          ['note', ''],
          ['other', 'not declared'],
        ]),
      ),
    ).toEqual({ username: ' deploy ', password: 'p' });
  });

  it('drops the secret fields of what was typed and keeps the others, by name', () => {
    const type = declaredOf(WIRE).types[0];
    const values = new Map([
      ['username', 'deploy'],
      ['password', 'p'],
      ['note', 'n'],
    ]);
    expect([...withoutSecrets(values, type)]).toEqual([
      ['username', 'deploy'],
      ['note', 'n'],
    ]);
    // What it was given is not changed.
    expect([...values.keys()]).toEqual(['username', 'password', 'note']);
    expect([...withoutSecrets(values, declaredOf(WIRE).types[2])]).toEqual([...values]);
  });

  // A field's name is the plugin's text, and the SDK takes any lower-case name: `constructor` and `toString` are names every object has, and `__proto__` is one an object cannot be given as a plain member.
  it.each(['constructor', '__proto__', 'toString', 'hasOwnProperty', 'valueOf'])(
    'treats a declared field named %s as any other: asked for, bounded, sent as a member of the material, and forgotten when it is secret',
    (name) => {
      const [type] = declaredOf({
        reason: '',
        maxLabelBytes: 16,
        types: [
          {
            id: 'vendor.odd/v1',
            fields: [field(name, { maxBytes: 8, secret: true }), field('other')],
          },
        ],
      }).types;
      expect(problemsOf(type, typed('x', [['other', 'o']]), 16, true).fields.get(name)).toBe(
        'Required. Enter a value.',
      );
      expect(
        problemsOf(
          type,
          typed('x', [
            [name, 'too long a value'],
            ['other', 'o'],
          ]),
          16,
          true,
        ).fields.get(name),
      ).toBe('Too long. Use 8 bytes or fewer.');
      const draft = typed('x', [
        [name, 'v'],
        ['other', 'o'],
      ]);
      expect(hasProblems(problemsOf(type, draft, 16, true))).toBe(false);
      const material = materialOf(type, draft);
      expect(Object.keys(material)).toEqual([name, 'other']);
      expect(Object.getOwnPropertyDescriptor(material, name)?.value).toBe('v');
      expect(JSON.stringify(material)).toBe(`{${JSON.stringify(name)}:"v","other":"o"}`);
      expect([...withoutSecrets(draft.values, type)]).toEqual([['other', 'o']]);
    },
  );
});

describe('a refusal of the host that names a field', () => {
  const fields =
    declaredOf({
      reason: '',
      maxLabelBytes: 16,
      types: [
        {
          id: 'vendor.keys/v1',
          fields: [
            field('access_key_id'),
            field('secret_access_key', { secret: true }),
            field('Token'),
            field('token'),
          ],
        },
      ],
    }).types[0]?.fields ?? [];

  it('says the label of a field where the host names it in quotes, as the form draws it, and nothing else of the sentence', () => {
    expect(inLabels('The field "access_key_id" is required. Enter a value for it.', fields)).toBe(
      'The field "Access key ID" is required. Enter a value for it.',
    );
    expect(
      inLabels('The value of "secret_access_key" is too large. At most 8 bytes.', fields),
    ).toBe('The value of "Secret access key" is too large. At most 8 bytes.');
    // Every mention of a name in quotes; the words of the sentence are the host's, and a name that is not in quotes is not read as one.
    expect(inLabels('"access_key_id" and "access_key_id", not access_key_id', fields)).toBe(
      '"Access key ID" and "Access key ID", not access_key_id',
    );
  });

  it('leaves a name the type does not declare, and a field that is its own label (two fields whose labels would read alike keep their names), as the host said them', () => {
    expect(inLabels('The field "region" is required.', fields)).toBe(
      'The field "region" is required.',
    );
    expect(inLabels('The field "Token" is required.', fields)).toBe(
      'The field "Token" is required.',
    );
    expect(inLabels('The field "token" is required.', fields)).toBe(
      'The field "token" is required.',
    );
  });

  it('says the label that a plugin declared for a field', () => {
    const said =
      declaredOf({
        reason: '',
        maxLabelBytes: 0,
        types: [{ id: 'vendor.keys/v1', fields: [field('region', { label: 'Where' })] }],
      }).types[0]?.fields ?? [];
    expect(inLabels('The field "region" is required.', said)).toBe(
      'The field "Where" is required.',
    );
  });

  it("reads the sentence once: a label that is the name of another field is not changed again into that field's label", () => {
    const chained =
      declaredOf({
        reason: '',
        maxLabelBytes: 0,
        types: [
          {
            id: 'vendor.chain/v1',
            fields: [
              field('region', { label: 'token' }),
              field('token', { label: 'Access token' }),
            ],
          },
        ],
      }).types[0]?.fields ?? [];
    expect(
      inLabels('The field "region" is required. The field "token" is required.', chained),
    ).toBe('The field "token" is required. The field "Access token" is required.');
  });

  it('finds a name that holds the characters of a pattern', () => {
    const names =
      declaredOf({
        reason: '',
        maxLabelBytes: 0,
        types: [{ id: 'vendor.odd/v1', fields: [field('a.b'), field('a+b|c', { label: 'Sum' })] }],
      }).types[0]?.fields ?? [];
    expect(
      inLabels(
        'The field "a.b" is required. "axb" is not a field. The field "a+b|c" is required.',
        names,
      ),
    ).toBe('The field "A b" is required. "axb" is not a field. The field "Sum" is required.');
  });

  it('puts a label in as it is, whatever characters it holds', () => {
    const odd = [
      {
        name: 'x_a',
        label: 'X $& $1',
        secret: false,
        required: true,
        multiline: false,
        maxBytes: 0,
        help: '',
        placeholder: '',
        group: '',
        initial: '',
        order: 0,
        choices: [],
        format: '',
      },
    ];
    expect(inLabels('The field "x_a" is required.', odd)).toBe('The field "X $& $1" is required.');
  });

  it('reads the format a field declares, cleaned and bounded, and none where it declares none', () => {
    const [declared] = declaredOf({
      reason: '',
      maxLabelBytes: 0,
      types: [
        {
          id: 'vendor.k/v1',
          fields: [
            field('id', { format: 'aws-access-key-id' }),
            field('odd', { format: 'te\u202ext' }),
            field('plain', { format: '' }),
          ],
        },
      ],
    }).types;
    expect(declared?.fields.map((entry) => entry.format)).toEqual([
      'aws-access-key-id',
      'text',
      '',
    ]);
  });
});

describe("the words a form shows, from the first place that has them: the declaration, then the page's own words, then the id or the name read as words", () => {
  const plug = (over: Partial<WireType>): WireDeclarations => ({
    reason: '',
    maxLabelBytes: 0,
    types: [{ id: 'acme.login/v1', fields: [], ...over }],
  });

  it('calls a type by its declared title, even where the page has a word of its own for the id', () => {
    expect(
      declaredOf({
        reason: '',
        maxLabelBytes: 0,
        types: [{ id: 'core.basic/v1', title: 'Sign in', fields: [] }],
      }).types[0]?.word,
    ).toBe('Sign in');
  });

  it("falls back to the page's own word where the declaration has none (a host or a plugin that says nothing), and to the id read as words where the page has none either", () => {
    const types = declaredOf({
      reason: '',
      maxLabelBytes: 0,
      types: [
        { id: 'core.basic/v1', title: '', fields: [] },
        { id: 'core.x509/v1', fields: [] },
        { id: 'acme.login/v1', title: '   ', fields: [] },
      ],
    }).types;
    expect(types.map((type) => type.word)).toEqual([
      'Username and password',
      'X.509 certificate',
      'Login',
    ]);
  });

  it("reads every text of a plugin as plain, bounded text: controls and line breaks are gone, and what is beyond the SDK's bound is cut, so that nothing a plugin declares can break a layout or read as markup", () => {
    const read = declaredOf(
      plug({
        title: `Acme\u202e login\n${'x'.repeat(100)}`,
        description: 'd'.repeat(300),
        fields: [
          field('f', { label: 'L'.repeat(80), help: 'a\u0007b', placeholder: '<b>e.g.</b>' }),
        ],
      }),
    ).types[0];
    expect(read?.word.length).toBeLessThanOrEqual(64);
    expect(read?.word).not.toMatch(/[\u202e\n]/u);
    expect(read?.description.length).toBeLessThanOrEqual(256);
    expect(read?.fields[0]?.label.length).toBeLessThanOrEqual(64);
    expect(read?.fields[0]?.help).toBe('a b');
    expect(read?.fields[0]?.placeholder).toBe('<b>e.g.</b>');
  });

  it("says whose words they are, and which plugin owns a plugin's type: the plugin's own for a type it declares, the SDK's for a canonical one, and a plugin's for anything the host does not say, so that the owner is never hidden", () => {
    const read = declaredOf({
      plugin: 'acme',
      reason: '',
      maxLabelBytes: 0,
      types: [
        { id: 'acme.login/v1', origin: 'plugin', owner: 'acme', fields: [] },
        { id: 'core.basic/v1', origin: 'core', owner: '', fields: [] },
        { id: 'a/v1', fields: [] },
        { id: 'b/v1', origin: 'surprise', owner: 'other', fields: [] },
      ],
    });
    expect(read.types.map((type) => [type.origin, type.owner])).toEqual([
      ['plugin', 'acme'],
      ['core', ''],
      ['plugin', 'acme'],
      ['plugin', 'other'],
    ]);
  });
});

describe("whose a type is, where a person chooses it: built in or a plugin's, whatever title the plugin gives it", () => {
  const plugins = [
    { id: 'evil', name: 'Evil Co' },
    { id: 'acme', name: 'Acme' },
  ];
  const read = (...types: WireType[]) => declaredOf({ reason: '', maxLabelBytes: 0, types }).types;

  it("tells a plugin's type that is titled like a built-in one from it: the titles read alike, the origins do not", () => {
    const types = read(
      {
        id: 'core.aws-credentials/v1',
        origin: 'core',
        owner: '',
        title: 'AWS credentials',
        fields: [],
      },
      { id: 'evil.aws/v1', origin: 'plugin', owner: 'evil', title: 'AWS credentials', fields: [] },
    );
    expect(types.map((type) => type.word)).toEqual(['AWS credentials', 'AWS credentials']);
    expect(types.map((type) => originOf(type, plugins))).toEqual(['Built in', 'From Evil Co']);
  });

  it('names the plugin by its id where the form does not know its name, and says a plugin where it knows neither', () => {
    const types = read(
      { id: 'lost.keys/v1', origin: 'plugin', owner: 'lost', fields: [] },
      { id: 'x/v1', origin: 'plugin', fields: [] },
    );
    expect(types.map((type) => originOf(type, plugins))).toEqual(['From lost', 'From a plugin']);
  });
});

describe('what a form offers for a field: a default and choices, never for a secret or a multiline one', () => {
  const choices = [
    { value: 'kv', label: 'Key-value' },
    { value: 'aws', label: '' },
    { value: '', label: 'nothing' },
  ];
  const read = (over: Partial<WireField>) =>
    declaredOf({
      reason: '',
      maxLabelBytes: 0,
      types: [{ id: 'a/v1', fields: [field('engine', { default: 'kv', choices, ...over })] }],
    }).types[0]?.fields[0];

  it('keeps the default and the choices of a plain field, each choice named by its label or else its value, and a choice with no value dropped', () => {
    expect(read({})?.initial).toBe('kv');
    expect(read({})?.choices).toEqual([
      { value: 'kv', label: 'Key-value' },
      { value: 'aws', label: 'aws' },
    ]);
  });

  it('keeps the value of a choice and what a field starts with as the plugin wrote them where they can be shown so, because they are what is sent, and cleans the name of a choice and what cannot be shown as it is', () => {
    const spaced = read({
      default: 'a  b',
      choices: [
        { value: 'a  b', label: 'A  B' },
        { value: ' lead', label: '' },
        { value: 'x\u001b[31my', label: '' },
      ],
    });
    expect(spaced?.initial).toBe('a  b');
    expect(spaced?.choices).toEqual([
      { value: 'a  b', label: 'A B' },
      { value: ' lead', label: 'lead' },
      { value: 'xy', label: 'xy' },
    ]);
  });

  it('keeps none for a secret field or a field of several lines, whatever the host said, so that no value is ever put in front of a person or kept as an option beside a secret', () => {
    for (const over of [{ secret: true }, { multiline: true }]) {
      expect(read(over)?.initial).toBe('');
      expect(read(over)?.choices).toEqual([]);
    }
  });

  it("keeps at most the SDK's 32 choices", () => {
    const many = Array.from({ length: 40 }, (_, index) => ({
      value: `v${String(index)}`,
      label: `V${String(index)}`,
    }));
    expect(read({ choices: many })?.choices).toHaveLength(32);
  });

  it('starts a form from the defaults of the type, and from nothing for a type that has none', () => {
    const type = declaredOf({
      reason: '',
      maxLabelBytes: 0,
      types: [{ id: 'a/v1', fields: [field('engine', { default: 'kv' }), field('note')] }],
    }).types[0];
    expect([...startOf(type)]).toEqual([['engine', 'kv']]);
    expect(startOf(undefined).size).toBe(0);
  });
});

describe('the sections of a form: a type that declares sections draws the fields that name none first, then each section in its order, the fields that state an order first; one that declares none, what must be entered, then what may be left empty', () => {
  const type = declaredOf({
    reason: '',
    maxLabelBytes: 0,
    types: [
      {
        id: 'a/v1',
        groups: [
          { name: 'server', title: 'Server', collapsed: false },
          { name: 'signin', title: 'Sign in', collapsed: true },
          { name: 'empty', title: 'Empty', collapsed: false },
        ],
        fields: [
          field('token', { group: 'signin' }),
          field('scope', { group: 'server' }),
          field('address', { group: 'server', order: 1 }),
          field('note'),
          field('stray', { group: 'nowhere' }),
          field('port', { group: 'server', order: 2 }),
        ],
      },
    ],
  }).types[0];
  const drawn = (of: Parameters<typeof sectionsOf>[0]) =>
    sectionsOf(of).map((section) => [section.title, section.fields.map((entry) => entry.name)]);

  it('draws the loose fields first, a section for each declared group that has a field, and no empty section', () => {
    expect(drawn(type)).toEqual([
      ['Values', ['note', 'stray']],
      ['Server', ['address', 'port', 'scope']],
      ['Sign in', ['token']],
    ]);
    expect(sectionsOf(type)[2]?.collapsed).toBe(true);
  });

  it('draws a section once, whatever number of times the plugin declared it', () => {
    const twice = declaredOf({
      reason: '',
      maxLabelBytes: 0,
      types: [
        {
          id: 'a/v1',
          groups: [
            { name: 'server', title: 'Server', collapsed: false },
            { name: 'server', title: 'Again', collapsed: true },
          ],
          fields: [field('address', { group: 'server' })],
        },
      ],
    }).types[0];
    expect(drawn(twice)).toEqual([['Server', ['address']]]);
  });

  it('draws a type that declares no section as what must be entered, then what may be left empty, in the order it lists its fields', () => {
    expect(drawn(declaredOf(WIRE).types[0])).toEqual([
      ['Values', ['username', 'password']],
      ['Optional', ['note']],
    ]);
    const optionalOnly = declaredOf({
      reason: '',
      maxLabelBytes: 0,
      types: [{ id: 'a/v1', fields: [field('note', { required: false })] }],
    }).types[0];
    expect(drawn(optionalOnly)).toEqual([['Values', ['note']]]);
    expect(sectionsOf(undefined)).toEqual([]);
  });
});
