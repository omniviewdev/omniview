import { describe, expect, it } from 'vitest';
import type { Declared, EntryField, EntryType } from './entry';
import {
  applyKind,
  cardsOf,
  groupsOf,
  startsWarning,
  type Card,
  type GalleryInput,
} from './gallery';
import type { IssuerFacts } from './issuers';
import { CATEGORIES, KINDS, kindOf, type Kind } from './kinds';

const field = (name: string, over: Partial<EntryField> = {}): EntryField => ({
  name,
  label: name,
  secret: false,
  required: true,
  multiline: false,
  maxBytes: 0,
  help: '',
  placeholder: '',
  group: '',
  initial: '',
  format: '',
  order: 0,
  choices: [],
  ...over,
});

const type = (
  id: string,
  fields: readonly EntryField[],
  over: Partial<EntryType> = {},
): EntryType => ({
  id,
  word: id,
  description: '',
  origin: 'core',
  owner: '',
  category: '',
  icon: '',
  groups: [],
  fields,
  ...over,
});

const declares = (...types: readonly EntryType[]): Declared => ({
  types,
  slots: [],
  maxLabel: 256,
});

const AWS = type('core.aws-credentials/v1', [
  field('access_key_id'),
  field('secret_access_key', { secret: true }),
  field('session_token', { required: false, secret: true }),
]);

const issuer = (over: Partial<IssuerFacts> = {}): IssuerFacts => ({
  key: '["vault","tokens"]',
  plugin: 'vault',
  issuer: 'tokens',
  title: 'Vault tokens',
  description: '',
  category: '',
  icon: '',
  produces: 'core.bearer/v1',
  serving: true,
  reason: '',
  parameters: [],
  inputs: [],
  ...over,
});

const input = (over: Partial<GalleryInput> = {}): GalleryInput => ({
  offering: [
    { id: 'atlas', name: 'Atlas Deploy' },
    { id: 'vault', name: 'Delta Vault' },
  ],
  declared: (plugin) => (plugin === 'atlas' ? declares(AWS) : undefined),
  declaredAll: true,
  unread: false,
  issuers: [],
  ...over,
});

const card = (cards: readonly Card[], value: string): Card | undefined =>
  cards.find((candidate) => candidate.value === value);

describe('the cards of the gallery', () => {
  it('offers a kind when a running plugin declares its type, with the plugins that do, and says why it cannot be chosen when none does', () => {
    const cards = cardsOf(input());
    expect(card(cards, 'aws.access-keys')).toMatchObject({
      plugins: ['atlas'],
      unavailable: undefined,
      route: 'stored',
    });
    expect(card(cards, 'generic.bearer')).toMatchObject({
      plugins: [],
      unavailable: 'No running plugin takes this.',
    });
    expect(cards.filter((candidate) => candidate.kind !== undefined)).toHaveLength(KINDS.length);
  });

  it('says that a kind is waiting, not refused, while a plugin has not been asked what it declares', () => {
    const cards = cardsOf(input({ declaredAll: false }));
    expect(card(cards, 'generic.bearer')?.unavailable).toBe('Reading what the plugins accept…');
    expect(card(cards, 'aws.access-keys')?.unavailable).toBeUndefined();
  });

  it('says that a kind is not known, and not that it is being read or that nobody takes it, once the read is over and a plugin could not say what it declares', () => {
    const cards = cardsOf(input({ declaredAll: false, unread: true }));
    expect(card(cards, 'generic.bearer')?.unavailable).toBe(
      "Couldn't read what every plugin accepts.",
    );
    expect(card(cards, 'aws.access-keys')?.unavailable).toBeUndefined();
  });

  it('lists every plugin that takes a kind', () => {
    const cards = cardsOf(input({ declared: () => declares(AWS) }));
    expect(card(cards, 'aws.session')?.plugins).toEqual(['atlas', 'vault']);
  });

  it("makes a card of its own of a type that a plugin declares and no kind is for, in the category the plugin declares if the list has it, else in Other, with the plugin's name where it says no line", () => {
    const own = type('vendor.engine/v1', [field('token', { secret: true })], {
      word: 'Engine login',
      origin: 'plugin',
      owner: 'vault',
      category: 'database',
      icon: 'database',
    });
    const odd = type('vendor.odd/v1', [], {
      word: 'Odd one',
      origin: 'plugin',
      owner: 'atlas',
      category: 'not-a-category',
      description: 'Something else.',
    });
    const cards = cardsOf(
      input({ declared: (plugin) => declares(plugin === 'atlas' ? odd : own) }),
    );
    expect(card(cards, 'type:vendor.engine/v1')).toMatchObject({
      title: 'Engine login',
      category: 'database',
      declaredIcon: 'database',
      owner: 'vault',
      description: 'From Delta Vault',
      unavailable: undefined,
      kind: undefined,
    });
    expect(card(cards, 'type:vendor.odd/v1')).toMatchObject({
      category: 'other',
      description: 'Something else.',
      owner: 'atlas',
    });
    // Once, however many plugins declare it.
    expect(cards.filter((candidate) => candidate.value === 'type:vendor.engine/v1')).toHaveLength(
      1,
    );
  });

  it('makes a card of an issuer, and says why the host does not serve it where it does not', () => {
    const cards = cardsOf(
      input({
        issuers: [
          issuer(),
          issuer({
            key: '["vault","ask"]',
            issuer: 'ask',
            title: 'Sign in',
            serving: false,
            reason: 'asks-a-person',
          }),
          issuer({
            key: '["vault","odd"]',
            issuer: 'odd',
            title: 'Odd',
            serving: false,
            reason: 'unknown',
          }),
        ],
      }),
    );
    expect(card(cards, 'issuer:["vault","tokens"]')).toMatchObject({
      route: 'issued',
      description: 'Issued by Delta Vault',
      unavailable: undefined,
      plugins: ['vault'],
    });
    expect(card(cards, 'issuer:["vault","ask"]')?.unavailable).toBe(
      'The host does not serve this issuer yet: may ask you to sign in.',
    );
    expect(card(cards, 'issuer:["vault","odd"]')?.unavailable).toBe(
      'The host does not serve this issuer yet.',
    );
  });

  it('files an issuer under the category its plugin declares when the list has it, else under Issued, and never under the category of a kind of what it makes', () => {
    const made = [
      'core.bearer/v1',
      'core.x509/v1',
      'core.basic/v1',
      'core.aws-credentials/v1',
      'vendor.made/v1',
    ];
    const cards = cardsOf(
      input({
        issuers: [
          ...made.map((type, at) =>
            issuer({ key: `["vault","${String(at)}"]`, issuer: String(at), produces: type }),
          ),
          issuer({ key: '["vault","declared"]', issuer: 'declared', category: 'database' }),
          issuer({ key: '["vault","unknown"]', issuer: 'unknown', category: 'not-a-category' }),
        ],
      }),
    );
    expect(
      cards
        .filter((candidate) => candidate.route === 'issued')
        .map((candidate) => candidate.category),
    ).toEqual(['issued', 'issued', 'issued', 'issued', 'issued', 'database', 'issued']);
    // The group of what no category was declared for comes last, after the SDK's.
    expect(groupsOf(cards, 'delta vault').map((group) => group.id)).toEqual(['database', 'issued']);
    expect(groupsOf(cards, '').at(-1)?.title).toBe('Issued');
  });

  it('has a value for every card, none twice', () => {
    const cards = cardsOf(input({ issuers: [issuer()] }));
    expect(new Set(cards.map((candidate) => candidate.value)).size).toBe(cards.length);
  });
});

describe('the groups of the gallery', () => {
  const cards = cardsOf(input({ issuers: [issuer()] }));

  it("shows the categories in the catalog's order, each with its cards, and none that is empty", () => {
    const groups = groupsOf(cards, '');
    // The SDK's categories in the catalog's order, then the page's own group of the issuers that declare none.
    expect(groups.map((group) => group.id)).toEqual([
      ...CATEGORIES.map((category) => category.id),
      'issued',
    ]);
    expect(groupsOf(cards, 'aws').map((group) => group.id)).toEqual(['cloud']);
  });

  it('finds a card only where every word typed is found, in any case, in its title, line, category, keywords or plugin names', () => {
    const titles = (query: string): string[] =>
      groupsOf(cards, query).flatMap((group) => group.cards.map((candidate) => candidate.title));
    expect(titles('AWS')).toEqual(['AWS access keys', 'AWS temporary credentials']);
    expect(titles('aws temp')).toEqual(['AWS temporary credentials']);
    expect(titles('  akia ')).toEqual(['AWS access keys']);
    expect(titles('cloud atlas')).toContain('AWS access keys');
    expect(titles('Delta Vault')).toContain('Vault tokens');
    expect(titles('zzzz nothing like it')).toEqual([]);
    expect(groupsOf(cards, 'zzzz')).toEqual([]);
  });
});

describe('a kind over a type', () => {
  const kind = (over: Partial<Kind> & Pick<Kind, 'fields'>): Kind => ({
    id: 'test.kind',
    title: 'Test',
    description: '',
    category: 'cloud',
    type: 'core.aws-credentials/v1',
    keywords: [],
    ...over,
  });

  it('changes nothing for no kind, and nothing of a field it does not name', () => {
    expect(applyKind(AWS, undefined)).toBe(AWS);
    expect(applyKind(AWS, kind({ fields: {} })).fields).toEqual(AWS.fields);
  });

  it("says a field in the kind's words, hides a field that may be left empty, and makes one required", () => {
    const shown = applyKind(
      AWS,
      kind({
        fields: {
          access_key_id: {
            label: 'Key ID',
            help: 'From IAM.',
            placeholder: 'AKIA…',
            group: 'keys',
          },
          session_token: { hidden: true },
        },
        groups: [{ name: 'keys', title: 'Keys' }],
      }),
    );
    expect(shown.fields.map((candidate) => candidate.name)).toEqual([
      'access_key_id',
      'secret_access_key',
    ]);
    expect(shown.fields[0]).toMatchObject({
      label: 'Key ID',
      help: 'From IAM.',
      placeholder: 'AKIA…',
      group: 'keys',
    });
    expect(shown.groups).toEqual([{ name: 'keys', title: 'Keys', collapsed: false }]);
    const asked = applyKind(AWS, kind({ fields: { session_token: { required: true } } }));
    expect(asked.fields.find((candidate) => candidate.name === 'session_token')?.required).toBe(
      true,
    );
  });

  it('never hides a field that must be entered, never makes a field optional, and gives a secret no example and no default', () => {
    const tried = applyKind(
      AWS,
      kind({
        fields: {
          access_key_id: { hidden: true, initial: 'AKIA' },
          secret_access_key: { placeholder: 'shown?', initial: 'typed for them' },
        },
      }),
    );
    expect(tried.fields.map((candidate) => candidate.name)).toEqual([
      'access_key_id',
      'secret_access_key',
      'session_token',
    ]);
    expect(tried.fields.find((candidate) => candidate.name === 'secret_access_key')).toMatchObject({
      secret: true,
      required: true,
      placeholder: '',
      initial: '',
    });
    expect(tried.fields.find((candidate) => candidate.name === 'access_key_id')?.initial).toBe(
      'AKIA',
    );
  });

  it('gives a format only where the type declares none, and takes no field by the name of a property an object has', () => {
    const typed = type('t/v1', [
      field('plain'),
      field('known', { format: 'url' }),
      field('constructor'),
    ]);
    const shown = applyKind(
      typed,
      kind({ type: 't/v1', fields: { plain: { format: 'email' }, known: { format: 'email' } } }),
    );
    expect(shown.fields.map((candidate) => candidate.format)).toEqual(['email', 'url', '']);
    expect(shown.fields[2]).toEqual(typed.fields[2]);
  });

  it('draws the access keys and the temporary credentials of one type as two forms', () => {
    const keys = applyKind(AWS, kindOf('aws.access-keys'));
    const temporary = applyKind(AWS, kindOf('aws.session'));
    expect(keys.fields.map((candidate) => candidate.name)).toEqual([
      'access_key_id',
      'secret_access_key',
    ]);
    expect(temporary.fields.map((candidate) => [candidate.name, candidate.required])).toEqual([
      ['access_key_id', true],
      ['secret_access_key', true],
      ['session_token', true],
    ]);
    expect(keys.fields[0]?.starts?.with).toEqual(['AKIA']);
    expect(temporary.fields[0]?.starts?.with).toEqual(['ASIA']);
    expect(temporary.groups.map((group) => group.title)).toEqual(['Access keys']);
  });
});

describe('the line for how a value begins', () => {
  const starts = field('key', {
    starts: { with: ['AKIA'], say: 'A key ID starts with AKIA. Check this one.' },
  });

  it('says nothing of a blank value, a field with no prefix, and a value that begins as it should', () => {
    expect(startsWarning(starts, '')).toBeUndefined();
    expect(startsWarning(field('key'), 'anything')).toBeUndefined();
    expect(startsWarning(starts, 'AKIAIOSFODNN7EXAMPLE')).toBeUndefined();
  });

  it("says the kind's line of one that does not, and never the value", () => {
    const said = startsWarning(starts, 'wrong-id-probe-9d2c41');
    expect(said).toBe('A key ID starts with AKIA. Check this one.');
    expect(said).not.toContain('probe');
  });
});
