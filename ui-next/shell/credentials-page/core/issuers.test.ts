import { describe, expect, it } from 'vitest';
import {
  askedOutcome,
  candidatesOf,
  claimWords,
  createdOutcome,
  hasIssuedProblems,
  inputChoices,
  issuersOf,
  leaseProblem,
  MAX_PARAMETER_BYTES,
  pluginsFor,
  printable,
  problemsOfIssued,
  refusedAskOutcome,
  requestOf,
  secondsOf,
  tierWords,
  type IssuedDraft,
  type IssuerFacts,
} from './issuers';
import { rowsOf } from './model';
import { bindingsOf, credentialsOf } from './read';
import type { ConnectionNames, PluginFacts, Row, WireCandidate, WireIssuer } from './types';
import { ISSUED } from './words';

// What the page makes of the issuers the plugins declare and the candidates they offer, and what it checks of a recipe before it asks the host to keep one: a text of a plugin's is plain, an order is the one a person reads, a draft has its problems in short lines and
// a value is never in one.

const NO_NAMES: ConnectionNames = { loaded: true, find: () => undefined, of: () => [] };

const wireIssuer = (over: Partial<WireIssuer> = {}): WireIssuer => ({
  plugin: 'vault',
  issuer: 'tokens',
  produces: 'core.bearer/v1',
  serving: true,
  reason: '',
  parameters: [],
  inputs: [],
  ...over,
});

describe('issuersOf: the issuers the host listed', () => {
  it('keeps what the host said of each, in its order: the type it makes, whether it is served and why not, its parameters and its inputs', () => {
    const [served, asks, revokes, later] = issuersOf([
      wireIssuer({
        parameters: [{ name: 'audience', required: true, format: 'url' }],
        inputs: [{ name: 'login', accepts: ['vendor.login/v1'] }],
      }),
      wireIssuer({ issuer: 'sso', serving: false, reason: 'asks-a-person' }),
      wireIssuer({ issuer: 'burst', serving: false, reason: 'revokes' }),
      wireIssuer({ issuer: 'newer', serving: false, reason: 'a-word-of-a-newer-host' }),
    ]);
    expect(served).toMatchObject({
      plugin: 'vault',
      issuer: 'tokens',
      produces: 'core.bearer/v1',
      serving: true,
      reason: '',
      parameters: [{ name: 'audience', required: true, format: 'url' }],
      inputs: [{ name: 'login', accepts: ['vendor.login/v1'] }],
    });
    expect([asks?.reason, revokes?.reason, later?.reason]).toEqual([
      'asks-a-person',
      'revokes',
      'unknown',
    ]);
    expect([asks?.serving, revokes?.serving, later?.serving]).toEqual([false, false, false]);
  });

  it('keeps the words an issuer declares for itself, its parameters and its inputs, and the id or the name where it declares none; the parameters are in the order they state', () => {
    const [issuer] = issuersOf([
      wireIssuer({
        title: 'Short-lived tokens',
        description: 'Exchanges a login for a token.',
        parameters: [
          {
            name: 'scope',
            required: false,
            format: '',
            label: 'Scope',
            help: 'What the token may do.',
            placeholder: 'read',
            default: 'read',
            order: 2,
            choices: [{ value: 'read', label: 'Read' }],
          },
          { name: 'audience', required: true, format: 'url', order: 1 },
          { name: 'region', required: false, format: '' },
        ],
        inputs: [
          {
            name: 'login',
            accepts: [],
            title: 'Login',
            description: 'The login it signs in with.',
          },
          { name: 'second', accepts: [] },
        ],
      }),
    ]);
    expect(issuer).toMatchObject({
      title: 'Short-lived tokens',
      description: 'Exchanges a login for a token.',
    });
    expect(issuer?.parameters.map((parameter) => parameter.name)).toEqual([
      'audience',
      'scope',
      'region',
    ]);
    expect(issuer?.parameters[1]).toMatchObject({
      label: 'Scope',
      help: 'What the token may do.',
      placeholder: 'read',
      initial: 'read',
      order: 2,
      choices: [{ value: 'read', label: 'Read' }],
    });
    expect(issuer?.parameters[0]).toMatchObject({
      label: 'audience',
      help: '',
      placeholder: '',
      initial: '',
      choices: [],
    });
    expect(issuer?.inputs).toMatchObject([
      { name: 'login', title: 'Login', description: 'The login it signs in with.' },
      { name: 'second', title: 'second', description: '' },
    ]);
    expect(issuersOf([wireIssuer()])[0]).toMatchObject({ title: 'tokens', description: '' });
  });

  it('keeps what a parameter starts with and the values of its choices as the issuer declared them, because the issuer is sent them, and cleans the words that name a choice', () => {
    const [issuer] = issuersOf([
      wireIssuer({
        parameters: [
          {
            name: 'region',
            required: true,
            format: '',
            default: 'eu  west',
            choices: [
              { value: 'eu  west', label: 'Europe  West' },
              { value: 'us', label: '' },
            ],
          },
        ],
      }),
    ]);
    expect(issuer?.parameters[0]).toMatchObject({
      initial: 'eu  west',
      choices: [
        { value: 'eu  west', label: 'Europe West' },
        { value: 'us', label: 'us' },
      ],
    });
  });

  it("cleans every text of a plugin's before it is held, leaves out an issuer with no plugin or no id, and keeps each issuer, parameter and input once", () => {
    const issuers = issuersOf([
      wireIssuer({
        plugin: 'vault\u202e',
        issuer: 'to\u0000kens',
        parameters: [
          { name: 'a\u001b[31mudience', required: false, format: 'ur\u200bl' },
          { name: 'audience', required: false, format: '' },
          { name: 'audience', required: true, format: '' },
        ],
        inputs: [
          { name: 'login', accepts: ['x', 'y'] },
          { name: 'login', accepts: [] },
          { name: '', accepts: [] },
        ],
      }),
      wireIssuer({ plugin: '', issuer: 'orphan' }),
      wireIssuer({ plugin: 'vault', issuer: '' }),
      wireIssuer({ plugin: 'vault\u202e', issuer: 'to\u0000kens' }),
    ]);
    expect(issuers).toHaveLength(1);
    expect(JSON.stringify(issuers)).not.toMatch(/[\u0000-\u001f\u200b\u202e]/);
    // A name that cleaning makes the same as another is the first one: the host is asked by a name, so one name is one parameter.
    expect(issuers[0]?.parameters).toEqual([
      {
        name: 'audience',
        required: false,
        format: 'url',
        label: 'audience',
        help: '',
        placeholder: '',
        initial: '',
        order: 0,
        choices: [],
      },
    ]);
    expect(issuers[0]?.inputs).toHaveLength(1);
  });

  it('holds nothing for a host that listed nothing or said nothing, and a bounded number of issuers', () => {
    expect(issuersOf(null)).toEqual([]);
    expect(issuersOf(undefined)).toEqual([]);
    expect(
      issuersOf(
        Array.from({ length: 200 }, (_, index) => wireIssuer({ issuer: `i${String(index)}` })),
      ),
    ).toHaveLength(64);
  });
});

const candidate = (over: Partial<WireCandidate> = {}): WireCandidate => ({
  key: 'k',
  type: 'core.bearer/v1',
  identityLabel: 'A candidate',
  provenance: 'Somewhere',
  privilegeTier: null,
  targetClaims: [],
  ...over,
});

describe('candidatesOf: what an issuer offers', () => {
  // The key is what a recipe asks the issuer for: the host compares it with what the issuer offers, byte for byte.
  it('keeps a key as the issuer declared it, spaces and all, so two that differ in them are two', () => {
    expect(
      candidatesOf([candidate({ key: 'team  admin ' }), candidate({ key: 'team admin' })])
        .map((entry) => entry.key)
        .sort(),
    ).toEqual(['team  admin ', 'team admin']);
  });

  it('reads them in the order a person reads them: by the scale of the tier, the lower level first within a scale, the ones with no tier last, then by name', () => {
    const labels = candidatesOf([
      candidate({ key: 'e', identityLabel: 'Zed', privilegeTier: null }),
      candidate({ key: 'd', identityLabel: 'High', privilegeTier: { scale: 'vault', ordinal: 9 } }),
      candidate({ key: 'c', identityLabel: 'Low', privilegeTier: { scale: 'vault', ordinal: 1 } }),
      candidate({
        key: 'b',
        identityLabel: 'Other scale',
        privilegeTier: { scale: 'aws', ordinal: 5 },
      }),
      candidate({ key: 'a', identityLabel: 'Alpha', privilegeTier: null }),
    ]).map((entry) => entry.label);
    expect(labels).toEqual(['Other scale', 'Low', 'High', 'Alpha', 'Zed']);
  });

  it('keeps each candidate once by its key, leaves out one with none, falls back to the key for a candidate with no name, and cleans every text', () => {
    const [only, ...rest] = candidatesOf([
      candidate({
        key: 'k\u0000ey',
        identityLabel: '',
        provenance: 'Pro\u202evenance',
        privilegeTier: { scale: 'sc\u001bale', ordinal: 2 },
        targetClaims: [
          { kind: 'aud\u200bience', value: 'https://x\u0007.example' },
          { kind: '', value: '' },
        ],
      }),
      candidate({ key: 'k\u0000ey' }),
      candidate({ key: '' }),
    ]);
    expect(rest).toEqual([]);
    expect(only?.label).toBe(only?.key);
    expect(JSON.stringify(only)).not.toMatch(/[\u0000-\u001f\u200b\u202e]/);
    expect(only?.claims).toHaveLength(1);
  });

  it("says a tier as a level of the issuer's own scale, and a claim as its kind and what the issuer says of it", () => {
    expect(tierWords({ scale: 'vault', ordinal: 3 })).toBe('level 3 of vault');
    expect(claimWords({ kind: 'audience', value: 'https://deploy.example' })).toBe(
      'audience: https://deploy.example',
    );
    expect(claimWords({ kind: '', value: 'only a value' })).toBe('only a value');
    expect(claimWords({ kind: 'only a kind', value: '' })).toBe('only a kind');
  });

  it('is bounded, and reads nothing from nothing', () => {
    expect(
      candidatesOf(
        Array.from({ length: 500 }, (_, index) => candidate({ key: `k${String(index)}` })),
      ),
    ).toHaveLength(200);
    expect(candidatesOf(null)).toEqual([]);
  });
});

const issuerFacts = (over: Partial<IssuerFacts> = {}): IssuerFacts => ({
  key: '["vault","tokens"]',
  plugin: 'vault',
  issuer: 'tokens',
  title: 'tokens',
  description: '',
  category: '',
  icon: '',
  produces: 'core.bearer/v1',
  serving: true,
  reason: '',
  parameters: [
    {
      name: 'audience',
      required: true,
      format: 'url',
      label: 'audience',
      help: '',
      placeholder: '',
      initial: '',
      order: 0,
      choices: [],
    },
    {
      name: 'scope',
      required: false,
      format: '',
      label: 'scope',
      help: '',
      placeholder: '',
      initial: '',
      order: 0,
      choices: [],
    },
  ],
  inputs: [{ name: 'login', accepts: ['vendor.login/v1'], title: 'login', description: '' }],
  ...over,
});

const credential = (over: Record<string, unknown>): Record<string, unknown> => ({
  type: 'core.bearer/v1',
  label: over.id,
  created: '2026-12-01T09:30:00.000Z',
  updated: '2026-12-01T09:30:00.000Z',
  revision: 1,
  status: 'ready',
  kind: 'stored',
  ...over,
});
const issued = (id: string): Record<string, unknown> =>
  credential({
    id,
    type: 'vendor.login/v1',
    kind: 'issued',
    issued: {
      issuerPlugin: 'other',
      issuer: 'tokens',
      parameters: { candidate: 'k', maxLeaseSeconds: 0 },
      lease: { state: 'active', failure: '' },
    },
  });

function plugin(id: string, credentials: ReadonlyArray<Record<string, unknown>>): PluginFacts {
  return {
    id,
    name: id,
    running: true,
    credentials: credentialsOf(credentials),
    bindings: bindingsOf([]),
    damaged: [],
    problem: undefined,
  };
}

describe('pluginsFor and inputChoices: where a recipe may go and what an issuer may read', () => {
  it('marks the plugins that have a slot that takes what the issuer makes, and the others not, in the order given', () => {
    const slots = (id: string) =>
      id === 'atlas'
        ? [{ name: 'api', accepts: ['core.bearer/v1', 'core.basic/v1'] }]
        : [{ name: 'login', accepts: ['core.opaque/v1'] }];
    expect(
      pluginsFor(
        issuerFacts(),
        [
          { id: 'atlas', name: 'Atlas' },
          { id: 'borealis', name: 'Borealis' },
          { id: 'none', name: 'None' },
        ],
        (id) => (id === 'none' ? [] : slots(id)),
      ),
    ).toEqual([
      { id: 'atlas', name: 'Atlas', takes: true },
      { id: 'borealis', name: 'Borealis', takes: false },
      { id: 'none', name: 'None', takes: false },
    ]);
  });

  it("offers for an input only the credentials of the issuer's plugin that a person entered, of a type it takes, that the host can read, by name: an issued credential does not fill an input", () => {
    const rows = [
      ...rowsOf(
        plugin('vault', [
          credential({ id: 'b', label: 'Beta', type: 'vendor.login/v1' }),
          credential({ id: 'a', label: 'alpha', type: 'vendor.login/v1' }),
          credential({ id: 'wrong', label: 'Another type', type: 'core.bearer/v1' }),
          issued('minted'),
          credential({ id: 'gone', status: 'unreadable', type: '', label: '', kind: '' }),
        ]),
        NO_NAMES,
      ),
      ...rowsOf(
        plugin('elsewhere', [
          credential({ id: 'x', label: 'Other plugin', type: 'vendor.login/v1' }),
        ]),
        NO_NAMES,
      ),
    ];
    expect(inputChoices(rows, 'vault', ['vendor.login/v1']).map((row) => row.label)).toEqual([
      'alpha',
      'Beta',
    ]);
    expect(inputChoices(rows, 'vault', [])).toEqual([]);
  });
});

const draftOf = (over: Partial<IssuedDraft> = {}): IssuedDraft => ({
  plugin: 'atlas',
  candidate: 'renewable',
  label: 'deploy token',
  lease: '0',
  parameters: new Map([['audience', 'https://deploy.example']]),
  inputs: new Map([['login', 'cr-login']]),
  ...over,
});
const choices = (): readonly Row[] =>
  rowsOf(plugin('vault', [credential({ id: 'cr-login', type: 'vendor.login/v1' })]), NO_NAMES);

describe('problemsOfIssued: what is wrong with a recipe before anything is sent', () => {
  it('has none for a recipe that is complete, and for an optional setting nobody gave', () => {
    expect(hasIssuedProblems(problemsOfIssued(issuerFacts(), draftOf(), choices, 256))).toBe(false);
  });

  it('says what is missing in short lines for the name, a required setting and a credential for each input, and not for an optional setting', () => {
    const problems = problemsOfIssued(
      issuerFacts(),
      draftOf({ label: '  ', parameters: new Map(), inputs: new Map() }),
      choices,
      256,
    );
    expect(problems.label).toBe('Required. Name it.');
    expect([...problems.parameters]).toEqual([['audience', 'Required. Enter a value.']]);
    expect([...problems.inputs]).toEqual([['login', 'Required. Choose a credential.']]);
    expect(hasIssuedProblems(problems)).toBe(true);
  });

  it('refuses a credential for an input that is not among the ones offered, whatever was chosen', () => {
    expect([
      ...problemsOfIssued(
        issuerFacts(),
        draftOf({ inputs: new Map([['login', 'cr-not-offered']]) }),
        choices,
        256,
      ).inputs.keys(),
    ]).toEqual(['login']);
  });

  it('measures a name and a setting in UTF-8 bytes, as the host counts', () => {
    expect(
      problemsOfIssued(issuerFacts(), draftOf({ label: 'é'.repeat(129) }), choices, 256).label,
    ).toBe('Too long. Use 256 bytes or fewer.');
    expect(
      problemsOfIssued(issuerFacts(), draftOf({ label: 'é'.repeat(128) }), choices, 256).label,
    ).toBeUndefined();
    const tooLong = problemsOfIssued(
      issuerFacts(),
      draftOf({ parameters: new Map([['audience', 'x'.repeat(MAX_PARAMETER_BYTES + 1)]]) }),
      choices,
      256,
    );
    expect(tooLong.parameters.get('audience')).toBe('Too long. Use 2048 bytes or fewer.');
    expect(
      problemsOfIssued(
        issuerFacts(),
        draftOf({ parameters: new Map([['audience', 'é'.repeat(MAX_PARAMETER_BYTES / 2)]]) }),
        choices,
        256,
      ).parameters.size,
    ).toBe(0);
    expect(
      problemsOfIssued(
        issuerFacts(),
        draftOf({ parameters: new Map([['audience', `${'é'.repeat(MAX_PARAMETER_BYTES / 2)}x`]]) }),
        choices,
        256,
      ).parameters.get('audience'),
    ).toBe('Too long. Use 2048 bytes or fewer.');
  });

  it('counts a setting of spaces as given, as the host does: nothing is trimmed, and only an empty setting is missing', () => {
    expect(
      problemsOfIssued(
        issuerFacts(),
        draftOf({ parameters: new Map([['audience', '   ']]) }),
        choices,
        256,
      ).parameters.size,
    ).toBe(0);
    expect(
      problemsOfIssued(
        issuerFacts(),
        draftOf({ parameters: new Map([['audience', ' '.repeat(MAX_PARAMETER_BYTES)]]) }),
        choices,
        256,
      ).parameters.size,
    ).toBe(0);
    expect(
      problemsOfIssued(
        issuerFacts(),
        draftOf({ parameters: new Map([['audience', ' '.repeat(MAX_PARAMETER_BYTES + 1)]]) }),
        choices,
        256,
      ).parameters.get('audience'),
    ).toBe('Too long. Use 2048 bytes or fewer.');
    expect(
      problemsOfIssued(
        issuerFacts(),
        draftOf({ parameters: new Map([['audience', '']]) }),
        choices,
        256,
      ).parameters.get('audience'),
    ).toBe('Required. Enter a value.');
  });

  it('never says a value that was typed', () => {
    const problems = problemsOfIssued(
      issuerFacts(),
      draftOf({ label: '', parameters: new Map([['audience', 'secret-looking\nvalue']]) }),
      choices,
      256,
    );
    expect(JSON.stringify([...problems.parameters, problems.label, problems.lease])).not.toContain(
      'secret-looking',
    );
  });
});

// What the host keeps of a typed text is what Go's `unicode.IsPrint` says: letters, marks, numbers, punctuation, symbols and the ASCII space (`validIssuerParameter` and `validCredentialLabel`, `credential_issued.go` and `credential_stored.go`). The page's rule was looser
// (it refused only controls, format characters and line separators), and let a no-break space through to be refused by the host, by the setting's name, for a character that cannot be seen.
const KEPT: ReadonlyArray<readonly [string, string]> = [
  ['an ASCII space', ' '],
  ['a letter', 'a'],
  ['a letter with an accent', 'é'],
  ['a mark on a letter', 'e\u0301'],
  ['a number', '7'],
  ['a superscript number', '\u00b2'],
  ['punctuation', '.-_/:'],
  ['a symbol', '$+<=>'],
  ['a currency sign', '\u20ac'],
  ['a Chinese character', '\u6f22'],
  ['an emoji', '\u{1f600}'],
  ['the skin tone of an emoji', '\u{1f3fd}'],
  ['the replacement character', '\ufffd'],
];
const NOT_KEPT: ReadonlyArray<readonly [string, string]> = [
  ['a no-break space', '\u00a0'],
  ['an en quad', '\u2000'],
  ['an em space', '\u2003'],
  ['a narrow no-break space', '\u202f'],
  ['an ideographic space', '\u3000'],
  ['a private-use character', '\ue000'],
  ['a private-use character of the last plane', '\u{10fffd}'],
  ['a tab', '\t'],
  ['a line feed', '\n'],
  ['a carriage return', '\r'],
  ['a next line', '\u0085'],
  ['a line separator', '\u2028'],
  ['a paragraph separator', '\u2029'],
  ['a bell', '\u0007'],
  ['a delete', '\u007f'],
  ['a zero-width space', '\u200b'],
  ['a zero-width joiner', '\u200d'],
  ['a soft hyphen', '\u00ad'],
  ['a byte order mark', '\ufeff'],
  ['a left-to-right mark', '\u200e'],
  ['a character nobody has assigned', '\u0378'],
  ['half of a surrogate pair', '\ud83d'],
  ['an emoji sequence joined by zero-width joiners', '\u{1f468}\u200d\u{1f469}\u200d\u{1f467}'],
];

describe('printable: what the host keeps of a typed text, as Go decides it', () => {
  it.each(KEPT)('keeps %s, alone and inside a text', (_what, text) => {
    expect(printable(text)).toBe(true);
    expect(printable(`https://deploy.example/a${text}b`)).toBe(true);
  });

  it.each(NOT_KEPT)('refuses %s, alone and inside a text', (_what, text) => {
    expect(printable(text)).toBe(false);
    expect(printable(`https://deploy.example/a${text}b`)).toBe(false);
  });

  it('says so for a setting by its name and for the name, in one line that holds nothing that was typed, and for nothing else that was typed beside it', () => {
    for (const [, text] of NOT_KEPT) {
      const problems = problemsOfIssued(
        issuerFacts(),
        draftOf({
          label: `ci${text}robot`,
          parameters: new Map([
            ['audience', `a${text}b`],
            ['scope', ' fine '],
          ]),
        }),
        choices,
        256,
      );
      expect([...problems.parameters]).toEqual([
        ['audience', 'Not valid. Use plain text and ordinary spaces.'],
      ]);
      expect(problems.label).toBe('Not valid. Use plain text and ordinary spaces.');
    }
  });

  it('does not trim a setting before it asks, so that a space at its end is not a way past, and a character that is only trimmed off a name is not refused in it', () => {
    expect(
      problemsOfIssued(
        issuerFacts(),
        draftOf({ parameters: new Map([['audience', 'a\u00a0']]) }),
        choices,
        256,
      ).parameters.get('audience'),
    ).toBe('Not valid. Use plain text and ordinary spaces.');
    expect(
      problemsOfIssued(issuerFacts(), draftOf({ label: '\u00a0ci robot\u3000' }), choices, 256)
        .label,
    ).toBeUndefined();
  });
});

describe('the longest lease: 0, or from 2 to 86,400 seconds', () => {
  it('reads whole numbers of seconds and nothing else', () => {
    expect([secondsOf('0'), secondsOf(' 120 '), secondsOf('86400')]).toEqual([0, 120, 86_400]);
    expect([
      secondsOf(''),
      secondsOf('1.5'),
      secondsOf('-3'),
      secondsOf('12 s'),
      secondsOf('1e3'),
      secondsOf('9999999999'),
    ]).toEqual([undefined, undefined, undefined, undefined, undefined, undefined]);
  });

  it('has no problem for 0 and for 2 to 86400, and says one for anything else, as the host does', () => {
    for (const ok of ['0', '2', '300', '86400']) {
      expect(leaseProblem(ok)).toBeUndefined();
    }

    for (const bad of ['', '1', '86401', '-1', 'abc', '2.5']) {
      expect(leaseProblem(bad)).toBe('Not valid. Use 0, or 2 to 86,400.');
    }
  });

  it('offers the presets the host accepts', () => {
    for (const preset of ISSUED.leases) {
      expect(leaseProblem(preset.value)).toBeUndefined();
    }
  });
});

describe('requestOf: what is sent for a recipe', () => {
  it('names the issuer, the candidate and the cap, sends the settings exactly as they were typed and the credential of each input, and trims the name only', () => {
    expect(
      requestOf(
        issuerFacts(),
        draftOf({
          label: '  deploy token ',
          lease: '900',
          parameters: new Map([
            ['audience', ' https://deploy.example '],
            ['scope', '   '],
          ]),
        }),
      ),
    ).toEqual({
      issuerPlugin: 'vault',
      issuer: 'tokens',
      parameters: { candidate: 'renewable', maxLeaseSeconds: 900 },
      issuerParameters: { audience: ' https://deploy.example ', scope: '   ' },
      inputs: { login: 'cr-login' },
      label: 'deploy token',
    });
  });

  it('sends no setting that was left empty: the host refuses an empty one', () => {
    expect(
      requestOf(
        issuerFacts(),
        draftOf({
          parameters: new Map([
            ['audience', 'https://deploy.example'],
            ['scope', ''],
          ]),
        }),
      ).issuerParameters,
    ).toEqual({ audience: 'https://deploy.example' });
    expect(
      requestOf(
        issuerFacts(),
        draftOf({ parameters: new Map([['audience', 'https://deploy.example']]) }),
      ).issuerParameters,
    ).toEqual({ audience: 'https://deploy.example' });
  });

  it('sends only the settings and inputs the issuer declares, whatever else was held', () => {
    const request = requestOf(issuerFacts({ parameters: [], inputs: [] }), draftOf());
    expect(request.issuerParameters).toEqual({});
    expect(request.inputs).toEqual({});
  });
});

describe("how it ended, in the words of the window's short confirmation", () => {
  it('says that nothing is issued yet once the host kept the recipe', () => {
    expect(createdOutcome()).toEqual({
      severity: 'success',
      title: 'Created',
      line: "Nothing is issued yet. The issuer is asked at a connection's start.",
    });
  });

  it('says asking again as the host answers it: it had stopped asking, or it had not, or it refused with no sheet to say it in', () => {
    expect(askedOutcome(true)).toEqual({
      severity: 'info',
      title: 'Asking again',
      line: 'The issuer is asked for a lease again.',
    });
    expect(askedOutcome(false)).toEqual({
      severity: 'info',
      title: 'Nothing changed',
      line: 'Omniview had not stopped asking.',
    });
    expect(refusedAskOutcome('The credential was not found.')).toEqual({
      severity: 'error',
      title: "Couldn't ask again",
      line: 'The credential was not found.',
    });
  });

  it('keeps every title to 32 characters and every line to 80: a state of this page is a title and one short line', () => {
    for (const outcome of [
      createdOutcome(),
      askedOutcome(true),
      askedOutcome(false),
      refusedAskOutcome('x'),
    ]) {
      expect(outcome.title.length).toBeLessThanOrEqual(32);
      expect(outcome.line.length).toBeLessThanOrEqual(80);
    }
  });
});
