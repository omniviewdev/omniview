import { describe, expect, it } from 'vitest';
import { panelOf, rowsOf, rowsOfAll } from './model';
import { bindingsOf, credentialsOf } from './read';
import type { ConnectionName, ConnectionNames, PluginFacts, StoreStatus } from './types';
import { REASONS } from './words';

// What the page draws from what it holds: the panel of a store that cannot be used, and a row for every credential with the connections that use it.

const connected: ConnectionName['face'] = { role: 'healthy', word: 'Connected' };

/** The window's connections: the ones a test lists, by plugin and key. */
function names(listed: Readonly<Record<string, string>>, loaded = true): ConnectionNames {
  return {
    loaded,
    find: (plugin, key) =>
      Object.hasOwn(listed, `${plugin}/${key}`)
        ? { name: listed[`${plugin}/${key}`] ?? '', face: connected, connected: true }
        : undefined,
    of: () => [],
  };
}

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
const lease = (state: string, over: Record<string, unknown> = {}): Record<string, unknown> => ({
  issuerPlugin: 'delta',
  issuer: 'tokens',
  parameters: { candidate: 'renewable', maxLeaseSeconds: 0 },
  lease: { state, failure: '', ...over },
});
const issued = (
  id: string,
  state: string,
  over: Record<string, unknown> = {},
): Record<string, unknown> =>
  credential({
    id,
    kind: 'issued',
    status: state === 'needs-attention' ? 'needs-attention' : 'ready',
    issued: lease(state, over),
  });
const binding = (
  connection: string,
  slot: string,
  credentialId: string,
  over: Record<string, unknown> = {},
): Record<string, unknown> => ({
  connection,
  slot,
  credential: credentialId,
  exists: true,
  status: 'ready',
  damaged: false,
  ...over,
});

function plugin(
  credentials: ReadonlyArray<Record<string, unknown>>,
  bindings: ReadonlyArray<Record<string, unknown>> = [],
  over: Partial<PluginFacts> = {},
): PluginFacts {
  return {
    id: 'atlas',
    name: 'Atlas',
    running: true,
    credentials: credentialsOf(credentials),
    bindings: bindingsOf(bindings),
    damaged: [],
    problem: undefined,
    ...over,
  };
}

describe('panelOf: the state of the store', () => {
  const status = (reason: string, recovery: StoreStatus['recovery']): StoreStatus => ({
    usable: false,
    reason,
    recovery,
  });

  it('draws nothing for a store that can be used', () => {
    expect(panelOf({ usable: true, reason: '', recovery: 'none' })).toBeUndefined();
  });

  it('says what the host says the keystore is missing in place of its own line, and never calls a key that another keyring application may hold only missing', () => {
    const advice =
      'The keyring application that is running now has no key for these credentials. Start the earlier one before you reset.';

    expect(panelOf({ ...status('key-missing', 'user'), advice })).toMatchObject({
      tone: 'error',
      title: 'Key not in this keyring',
      line: advice,
      recovery: 'person',
      resettable: true,
    });
    expect(
      panelOf({
        ...status('custody-locked', 'retry'),
        advice: 'A keyring other than the default one is locked.',
      }),
    ).toMatchObject({
      title: 'Keychain locked',
      line: 'A keyring other than the default one is locked.',
    });
    expect(panelOf(status('key-missing', 'user'))).toMatchObject({ title: 'Key missing' });
  });

  it('says a locked keychain in a title and one line, as a warning that clears by itself', () => {
    expect(panelOf(status('custody-locked', 'retry'))).toEqual({
      tone: 'warning',
      title: 'Keychain locked',
      line: 'Unlock it, then try again.',
      recovery: 'clears',
      reason: 'custody-locked',
      resettable: false,
    });
  });

  it('tells the keychain that did not answer (which clears) from the build that has none (which only another build ends), by the one thing the host says: whether it clears', () => {
    expect(panelOf(status('no-custody', 'retry'))).toMatchObject({
      tone: 'warning',
      title: 'No keychain answered',
      recovery: 'clears',
    });
    expect(panelOf(status('no-custody', 'user'))).toMatchObject({
      tone: 'info',
      title: 'No keychain',
      recovery: 'build',
      line: "This build can't keep credentials.",
    });
  });

  it('says a store that only a person ends as an error, and never that it clears by itself', () => {
    for (const reason of ['key-missing', 'kind-mismatch', 'damaged', 'owed-list-unreadable']) {
      const panel = panelOf(status(reason, 'user'));
      expect(panel).toMatchObject({ tone: 'error', recovery: 'person' });
      expect(panel?.line).toBe(REASONS[reason]?.line);
    }

    expect(panelOf(status('unsupported-version', 'user'))).toMatchObject({
      tone: 'warning',
      recovery: 'person',
      title: 'Store from a newer version',
    });
  });

  it('marks as resettable exactly the states that only a reset ends: the ones the host says only a person ends, a build with no keychain included', () => {
    for (const reason of [
      'key-missing',
      'kind-mismatch',
      'damaged',
      'unsupported-version',
      'owed-list-unreadable',
      'no-custody',
    ]) {
      expect({ reason, resettable: panelOf(status(reason, 'user'))?.resettable }).toEqual({
        reason,
        resettable: true,
      });
    }

    for (const [reason, recovery] of [
      ['custody-locked', 'retry'],
      ['no-custody', 'retry'],
      ['io', 'retry'],
      ['unavailable', 'retry'],
      ['damaged', 'unknown'],
    ] as const) {
      expect({
        reason,
        recovery,
        resettable: panelOf(status(reason, recovery))?.resettable,
      }).toEqual({ reason, recovery, resettable: false });
    }
  });

  it('says the failures of the file system and of the store as warnings that clear', () => {
    expect(panelOf(status('io', 'retry'))).toMatchObject({ tone: 'warning', recovery: 'clears' });
    expect(panelOf(status('unavailable', 'retry'))).toMatchObject({
      tone: 'warning',
      recovery: 'clears',
      line: 'Try again in a moment.',
    });
  });

  it('claims nothing of whether a reason this page has no words for clears, when the host says a word it does not know', () => {
    expect(panelOf(status('from-the-future', 'unknown'))).toMatchObject({
      title: 'Store unavailable',
      recovery: 'unknown',
    });
    expect(panelOf(status('constructor', 'user'))).toMatchObject({
      title: 'Store unavailable',
      recovery: 'person',
    });
  });
});

describe('rowsOf: a credential', () => {
  it("says an entered credential in its status, with its type in the host's word and what it is used by", () => {
    const [row] = rowsOf(
      plugin(
        [credential({ id: 'a', label: 'ci-token' })],
        [binding('production', 'api', 'a'), binding('staging', 'api', 'a')],
      ),
      names({ 'atlas/production': 'Production', 'atlas/staging': 'Staging' }),
    );
    expect(row).toMatchObject({
      form: 'credential',
      label: 'ci-token',
      typeWord: 'Bearer token',
      type: 'core.bearer/v1',
      kind: 'stored',
      kindWord: 'Entered',
      face: { role: 'healthy', word: 'Ready' },
      attention: false,
      pluginName: 'Atlas',
    });
    expect(row?.usedBy.map((use) => [use.name, use.slot, use.known])).toEqual([
      ['Production', 'api', 'listed'],
      ['Staging', 'api', 'listed'],
    ]);
  });

  it('says an issued credential in the state of its lease, with a line only where the state has something to explain, and not in its status', () => {
    const rows = rowsOf(
      plugin(
        [
          'idle',
          'issuing',
          'active',
          'renewing',
          'expired',
          'needs-attention',
          'issuer-unavailable',
        ].map((state) => issued(`c-${state}`, state)),
      ),
      names({}),
    );
    expect(rows.map((row) => [row.face.word, row.face.role, row.attention])).toEqual([
      ['Idle', 'stopped', false],
      ['Requesting', 'progress', false],
      ['Active', 'healthy', false],
      ['Renewing', 'progress', false],
      ['Expired', 'error', true],
      ['Needs attention', 'attention', true],
      ['Issuer unavailable', 'attention', true],
    ]);
    expect(rows.every((row) => row.kind === 'issued' && row.kindWord === 'Issued')).toBe(true);
    expect(rows.map((row) => row.note !== '')).toEqual([
      false,
      false,
      false,
      false,
      true,
      true,
      true,
    ]);
  });

  it('falls back to the status of an issued credential whose lease state this version does not know', () => {
    const [row] = rowsOf(plugin([issued('a', 'dreaming')]), names({}));
    expect(row?.face).toEqual({ role: 'healthy', word: 'Ready' });
  });

  it('says a credential that needs attention, and what is wrong in one line', () => {
    const [row] = rowsOf(plugin([credential({ id: 'a', status: 'needs-attention' })]), names({}));
    expect(row).toMatchObject({
      face: { role: 'attention', word: 'Needs attention' },
      attention: true,
    });
    expect(row?.note).toBe('Its target rejected it. Replace it.');
  });

  it("names the plugin that issues a credential by its manifest's name where the page lists it, and by its cleaned id where not", () => {
    const rows = rowsOf(
      plugin([issued('a', 'idle'), issued('b', 'idle')]),
      names({}),
      new Map([['delta', 'Delta Vault']]),
    );
    expect(rows.map((row) => row.issuerName)).toEqual(['Delta Vault', 'Delta Vault']);
    expect(rowsOf(plugin([issued('a', 'idle')]), names({}))[0]?.issuerName).toBe('delta');
  });
});

describe('rowsOf: how the last attempt to make a lease failed', () => {
  it("says a failure that needs a person in a line of its own, whatever the state, and keeps the state's word the host's", () => {
    const [active] = rowsOf(
      plugin([issued('a', 'active', { failure: 'input-sign-in', input: 'login' })]),
      names({}),
    );
    expect(active).toMatchObject({
      face: { role: 'healthy', word: 'Active' },
      attention: true,
      note: "Input \u201clogin\u201d can't be used now. Omniview tries again.",
      failure: { label: "Input can't be used" },
    });
    const [parked] = rowsOf(
      plugin([issued('b', 'needs-attention', { failure: 'sign-in' })]),
      names({}),
    );
    expect(parked).toMatchObject({
      attention: true,
      note: 'Sign in to the issuer. Omniview then asks again.',
      failure: { label: 'Sign-in needed' },
    });
  });

  it('leaves a failure the host tries again by itself to the Lease section: no line, and the row does not ask for attention', () => {
    const [row] = rowsOf(plugin([issued('a', 'active', { failure: 'unavailable' })]), names({}));
    expect(row).toMatchObject({ attention: false, note: '', failure: { label: 'Unavailable' } });
    const [away] = rowsOf(
      plugin([issued('b', 'issuer-unavailable', { failure: 'unavailable' })]),
      names({}),
    );
    expect(away?.note).toBe("The issuer can't be asked.");
  });

  it('says nothing of an attempt that did not fail, and "Other" of a failure this version cannot name, never Unknown', () => {
    const [none, newer] = rowsOf(
      plugin([issued('a', 'idle'), issued('b', 'idle', { failure: 'mood' })]),
      names({}),
    );
    expect(none?.failure).toBeUndefined();
    expect(newer?.failure?.label).toBe('Other');
    expect(newer?.attention).toBe(false);
  });

  it('words a failure of every state the host can park a lease in, and every one names a thing to do', () => {
    const words = ['sign-in', 'refused', 'rejected', 'input-gone'];
    const rows = rowsOf(
      plugin(
        words.map((word) =>
          issued(`c-${word}`, 'needs-attention', { failure: word, input: 'login' }),
        ),
      ),
      names({}),
    );
    expect(rows.map((row) => row.failure?.label)).toEqual([
      'Sign-in needed',
      'Refused',
      'Rejected',
      'Input deleted',
    ]);
    expect(
      rows.every(
        (row) => row.attention && /\b(sign in|make a new|ask again|replace)\b/i.test(row.note),
      ),
    ).toBe(true);
  });
});

describe('rowsOfAll: the chain, from an issued credential to the credentials it reads', () => {
  const reading = (
    id: string,
    state: string,
    inputs: Record<string, string>,
    over: Record<string, unknown> = {},
  ): Record<string, unknown> =>
    credential({
      id,
      kind: 'issued',
      label: id,
      status: state === 'needs-attention' ? 'needs-attention' : 'ready',
      issued: { ...lease(state, over), inputs },
    });
  const issuer = (
    credentials: ReadonlyArray<Record<string, unknown>> | undefined,
  ): PluginFacts => ({
    ...plugin([]),
    id: 'delta',
    name: 'Delta Vault',
    credentials: credentials === undefined ? undefined : credentialsOf(credentials),
  });
  const login = credential({
    id: 'cr-login',
    label: 'vault login',
    type: 'delta.login/v1',
    status: 'needs-attention',
  });

  it('shows the credential an issued credential reads, by its label and state, though it is a credential of another plugin', () => {
    const rows = rowsOfAll(
      [plugin([reading('deploy', 'active', { login: 'cr-login' })]), issuer([login])],
      names({}),
    );
    const deploy = rows.find((row) => row.label === 'deploy');
    expect(deploy?.inputs).toEqual([
      {
        name: 'login',
        title: 'login',
        known: 'listed',
        key: JSON.stringify(['delta', 'cr-login']),
        label: 'vault login',
        face: { role: 'attention', word: 'Needs attention' },
        rejected: true,
      },
    ]);
  });

  it('says a slot, an input, an issuer and a type by the words their plugins declare', () => {
    const words = {
      typeTitle: (type: string) => (type === 'delta.login/v1' ? 'Vault login' : type),
      slotTitle: (owner: string, slot: string) => `${owner} slot ${slot}`,
      issuerTitle: (owner: string, issuerId: string) => `${owner} issuer ${issuerId}`,
      inputTitle: (owner: string, issuerId: string, input: string) =>
        `${owner} ${issuerId} input ${input}`,
    };
    const rows = rowsOfAll(
      [plugin([reading('deploy', 'active', { login: 'cr-login' })]), issuer([login])],
      names({}),
      new Set(),
      words,
    );
    expect(rows.find((row) => row.label === 'deploy')?.inputs.map((input) => input.title)).toEqual([
      expect.stringMatching(/ input login$/),
    ]);
    expect(rows.find((row) => row.label === 'deploy')?.issuerTitle).toMatch(/^delta issuer /);
    expect(rows.find((row) => row.label === 'vault login')?.typeWord).toBe('Vault login');
    expect(
      rows.find((row) => row.label === 'vault login')?.readBy.map((reader) => reader.inputTitle),
    ).toEqual([expect.stringMatching(/ input login$/)]);
  });

  it('shows the issued credentials that read a credential, in the order of their names, one for each input it fills', () => {
    const rows = rowsOfAll(
      [
        plugin([
          reading('zeta', 'active', { login: 'cr-login' }),
          reading('Alpha', 'needs-attention', { login: 'cr-login', backup: 'cr-login' }),
        ]),
        issuer([login]),
      ],
      names({}),
    );
    const read = rows.find((row) => row.label === 'vault login');
    expect(read?.readBy.map((reader) => [reader.label, reader.input, reader.face.word])).toEqual([
      ['Alpha', 'backup', 'Needs attention'],
      ['Alpha', 'login', 'Needs attention'],
      ['zeta', 'login', 'Active'],
    ]);
    expect(read?.readBy[0]?.key).toBe(JSON.stringify(['atlas', 'Alpha']));
    expect(rows.find((row) => row.label === 'Alpha')?.readBy).toEqual([]);
  });

  it("says an input whose credential the issuer's plugin no longer holds as missing, and one whose plugin was not read as unread, which claims nothing", () => {
    const missing = rowsOfAll(
      [
        plugin([
          reading(
            'a',
            'needs-attention',
            { login: 'cr-gone' },
            { failure: 'input-gone', input: 'login' },
          ),
        ]),
        issuer([login]),
      ],
      names({}),
    );
    expect(missing.find((row) => row.label === 'a')).toMatchObject({
      inputs: [
        {
          name: 'login',
          known: 'missing',
          key: '',
          label: 'login',
          face: { word: 'Missing' },
          rejected: false,
        },
      ],
      note: 'Input \u201clogin\u201d was deleted. Make a new issued credential.',
      failure: { label: 'Input deleted' },
    });
    const unread = rowsOfAll(
      [plugin([reading('a', 'active', { login: 'cr-login' })]), issuer(undefined)],
      names({}),
    );
    expect(unread.find((row) => row.label === 'a')?.inputs).toEqual([
      {
        name: 'login',
        title: 'login',
        known: 'unread',
        key: '',
        label: 'login',
        face: undefined,
        rejected: false,
      },
    ]);
    expect(
      rowsOfAll([plugin([reading('a', 'active', { login: 'cr-login' })])], names({})).find(
        (row) => row.label === 'a',
      )?.inputs[0]?.known,
    ).toBe('unread');
  });

  it('names the credential an input failure is about by its label, where the page lists it, and bounds what it says of it', () => {
    const rows = rowsOfAll(
      [
        plugin([
          reading(
            'a',
            'active',
            { login: 'cr-login' },
            { failure: 'input-sign-in', input: 'login' },
          ),
        ]),
        issuer([login]),
      ],
      names({}),
    );
    expect(rows.find((row) => row.label === 'a')?.note).toBe(
      '\u201cvault login\u201d was rejected. Replace it.',
    );
    const long = rowsOfAll(
      [
        plugin([
          reading(
            'a',
            'active',
            { login: 'cr-login' },
            { failure: 'input-sign-in', input: 'login' },
          ),
        ]),
        issuer([credential({ id: 'cr-login', label: 'x'.repeat(200) })]),
      ],
      names({}),
    );
    // A label of 200 characters is cut to what a line can hold: the note stays one short sentence, which the label's length does not set.
    expect(long.find((row) => row.label === 'a')?.note.length).toBeLessThan(100);
  });

  it('reads only the credential of the plugin that issues, never one of another plugin with the same id', () => {
    const other: PluginFacts = {
      ...plugin([credential({ id: 'cr-login', label: "someone else's" })]),
      id: 'borealis',
      name: 'Borealis',
    };
    const rows = rowsOfAll(
      [plugin([reading('a', 'active', { login: 'cr-login' })]), issuer([login]), other],
      names({}),
    );
    expect(rows.find((row) => row.label === 'a')?.inputs[0]).toMatchObject({
      label: 'vault login',
    });
    expect(rows.find((row) => row.label === "someone else's")?.readBy).toEqual([]);
  });

  it('has no chain for a credential that was entered, or for one a plugin cannot read', () => {
    const rows = rowsOfAll(
      [
        plugin([
          credential({ id: 'a', label: 'ci-token' }),
          credential({ id: 'cr-d', status: 'damaged', kind: '', label: '' }),
        ]),
      ],
      names({}),
    );
    expect(rows.map((row) => [row.inputs, row.readBy])).toEqual([
      [[], []],
      [[], []],
    ]);
  });

  it('words a recipe whose input the page knows was deleted as the host words it once it asks, and only for what is known: a list that does not hold the input is not enough, because it may be older than the recipe', () => {
    const held = [plugin([reading('a', 'idle', { login: 'cr-gone' })]), issuer([login])];
    expect(rowsOfAll(held, names({})).find((row) => row.label === 'a')).toMatchObject({
      face: { word: 'Idle' },
      issued: { lease: { state: 'idle', failure: 'none' } },
    });
    const gone = new Set([JSON.stringify(['delta', 'cr-gone'])]);
    expect(rowsOfAll(held, names({}), gone).find((row) => row.label === 'a')).toMatchObject({
      face: { word: 'Needs attention' },
      attention: true,
      issued: { lease: { state: 'needs-attention', failure: 'input-gone', input: 'login' } },
      failure: { label: 'Input deleted' },
      note: 'Input \u201clogin\u201d was deleted. Make a new issued credential.',
    });
    // A recipe whose issuer is away is worded the same, and one whose input the list holds is not.
    const rows = rowsOfAll(
      [
        plugin([
          reading('away', 'issuer-unavailable', { login: 'cr-gone' }),
          reading('fine', 'idle', { login: 'cr-login' }),
        ]),
        issuer([login]),
      ],
      names({}),
      gone,
    );
    expect(rows.find((row) => row.label === 'away')?.issued?.lease).toMatchObject({
      state: 'needs-attention',
      failure: 'input-gone',
    });
    expect(rows.find((row) => row.label === 'fine')?.issued?.lease).toMatchObject({
      state: 'idle',
      failure: 'none',
    });
  });

  it("keeps the host's word for a lease it holds or is making, and for a reason it gave", () => {
    const gone = new Set([JSON.stringify(['delta', 'cr-gone'])]);
    const rows = rowsOfAll(
      [
        plugin([
          reading('held', 'active', { login: 'cr-gone' }),
          reading('making', 'issuing', { login: 'cr-gone' }),
          reading('refused', 'idle', { login: 'cr-gone' }, { failure: 'access-required' }),
        ]),
        issuer([login]),
      ],
      names({}),
      gone,
    );
    const leaseOf = (label: string) => rows.find((row) => row.label === label)?.issued?.lease;
    expect(leaseOf('held')).toMatchObject({ state: 'active', failure: 'none' });
    expect(leaseOf('making')).toMatchObject({ state: 'issuing', failure: 'none' });
    expect(leaseOf('refused')).toMatchObject({ state: 'idle', failure: 'access-required' });
  });
});

describe('rowsOf: what the host cannot read', () => {
  it('says an unreadable record and a damaged one by their words, with the id and nothing else known, no type and no kind', () => {
    const rows = rowsOf(
      plugin([
        credential({ id: 'cr-u', status: 'unreadable', kind: '', type: '', label: '' }),
        credential({ id: 'cr-d', status: 'damaged', kind: '', type: '', label: '' }),
      ]),
      names({}),
    );
    expect(rows).toMatchObject([
      {
        form: 'unreadable',
        label: 'Unreadable credential',
        id: 'cr-u',
        type: '',
        typeWord: '',
        kind: 'none',
        kindWord: 'Unreadable',
        face: { role: 'error', word: 'Unreadable' },
        attention: true,
      },
      {
        form: 'damaged',
        label: 'Damaged credential',
        id: 'cr-d',
        face: { role: 'error', word: 'Damaged' },
        attention: true,
      },
    ]);
    expect(rows[0]?.note).toBe("This version can't read the record.");
    expect(rows[1]?.note).toBe('The record failed authentication.');
  });

  it('names the connections that use a damaged credential, when the bindings say so', () => {
    const [row] = rowsOf(
      plugin(
        [credential({ id: 'cr-d', status: 'damaged', kind: '', label: '' })],
        [binding('sandbox', 'api', 'cr-d', { status: 'damaged' })],
      ),
      names({ 'atlas/sandbox': 'Sandbox' }),
    );
    expect(row?.usedBy.map((use) => use.name)).toEqual(['Sandbox']);
  });
});

describe('rowsOf: what is bound to a credential that is not there', () => {
  it('says a binding whose credential the plugin no longer has as a row of its own, with the connections that name it', () => {
    const rows = rowsOf(
      plugin(
        [credential({ id: 'a' })],
        [
          binding('legacy', 'api', 'gone', { exists: false, status: '' }),
          binding('old', 'api', 'gone', { exists: false, status: '' }),
        ],
      ),
      names({ 'atlas/legacy': 'Legacy' }),
    );
    expect(rows).toHaveLength(2);
    expect(rows[1]).toMatchObject({
      form: 'missing',
      label: 'Missing credential',
      id: 'gone',
      face: { role: 'attention', word: 'Missing' },
      attention: true,
      kindWord: '',
    });
    expect(rows[1]?.note).toBe('The credential was deleted.');
    expect(rows[1]?.usedBy.map((use) => [use.name, use.known])).toEqual([
      ['Legacy', 'listed'],
      ['Unlisted connection', 'unlisted'],
    ]);
  });

  it('does not take a binding for dangling when its credential is listed or the plugin says it exists (a credential made after the list was read)', () => {
    const rows = rowsOf(
      plugin(
        [credential({ id: 'a' })],
        [binding('k', 's', 'a', { exists: false }), binding('k', 't', 'late', { exists: true })],
      ),
      names({}),
    );
    expect(rows.map((row) => row.form)).toEqual(['credential']);
  });
});

describe('rowsOf: the connections that use a credential', () => {
  it('names a connection the window does not list by a word, never by its key, and one it has not read yet by another', () => {
    const [row] = rowsOf(
      plugin([credential({ id: 'a' })], [binding('kind-kind-57a082bd74', 'api', 'a')]),
      names({}),
    );
    expect(row?.usedBy).toMatchObject([
      { name: 'Unlisted connection', known: 'unlisted', connection: 'kind-kind-57a082bd74' },
    ]);
    expect(JSON.stringify(row?.usedBy.map((use) => use.name))).not.toContain('57a082bd74');
    const [early] = rowsOf(
      plugin([credential({ id: 'a' })], [binding('k', 'api', 'a')]),
      names({}, false),
    );
    expect(early?.usedBy).toMatchObject([{ name: 'Connection', known: 'unread' }]);
  });

  it('orders the connections by name as plain text, then slot', () => {
    const [row] = rowsOf(
      plugin(
        [credential({ id: 'a' })],
        [binding('3', 'z', 'a'), binding('2', 'a', 'a'), binding('1', 'a', 'a')],
      ),
      names({ 'atlas/1': 'beta', 'atlas/2': 'Alpha', 'atlas/3': 'Alpha' }),
    );
    expect(row?.usedBy.map((use) => [use.name, use.slot])).toEqual([
      ['Alpha', 'a'],
      ['Alpha', 'z'],
      ['beta', 'a'],
    ]);
  });

  it('reads a connection of another plugin with the same key as another connection', () => {
    const [row] = rowsOf(
      plugin([credential({ id: 'a' })], [binding('prod', 'api', 'a')]),
      names({ 'other/prod': "Not this plugin's" }),
    );
    expect(row?.usedBy[0]?.known).toBe('unlisted');
  });
});

describe("rowsOf: a connection's damaged record of bindings", () => {
  it('names the connection whose record fails authentication, when the page asked each connection, and says so of the rest as unnamed', () => {
    const damagedRecord = {
      connection: '',
      slot: '',
      credential: '',
      exists: false,
      status: '',
      damaged: true,
    };
    const rows = rowsOf(
      plugin([credential({ id: 'a' })], [damagedRecord, damagedRecord], { damaged: ['sandbox'] }),
      names({ 'atlas/sandbox': 'Sandbox' }),
    );
    expect(rows.map((row) => [row.form, row.usedBy.map((use) => use.name), row.face.word])).toEqual(
      [
        ['credential', [], 'Ready'],
        ['record', ['Sandbox'], 'Damaged'],
        ['record', [], 'Damaged'],
      ],
    );
    expect(rows[1]?.note).toBe('The record failed authentication.');
    expect(rows[2]?.note).toBe('Its connection is not known.');
    expect(new Set(rows.map((row) => row.key)).size).toBe(3);
  });
});

describe('rowsOfAll: the rows of every plugin', () => {
  const facts: PluginFacts[] = [
    plugin(
      [
        credential({ id: 'a', label: 'ci-token' }),
        credential({ id: 'b', label: 'Dev-login', status: 'needs-attention' }),
        issued('c', 'active'),
        credential({ id: 'e', status: 'damaged', kind: '', label: '' }),
      ],
      [binding('p', 'api', 'a'), binding('x', 'api', 'gone', { exists: false })],
    ),
    {
      ...plugin([credential({ id: 'a', label: 'registry key' })]),
      id: 'borealis',
      name: 'Borealis',
    },
  ];

  it('lists them by label as plain text, whatever the case, then by plugin: the order the list opens in', () => {
    expect(
      rowsOfAll(facts, names({ 'atlas/p': 'Production' })).map((row) => [
        row.pluginName,
        row.label,
      ]),
    ).toEqual([
      ['Atlas', 'c'],
      ['Atlas', 'ci-token'],
      ['Atlas', 'Damaged credential'],
      ['Atlas', 'Dev-login'],
      ['Atlas', 'Missing credential'],
      ['Borealis', 'registry key'],
    ]);
  });

  it("names an issued credential's issuer by the manifest's name of the plugin it is made by, where the page lists it", () => {
    const rows = rowsOfAll(
      [plugin([issued('a', 'idle')]), { ...plugin([]), id: 'delta', name: 'Delta Vault' }],
      names({}),
    );
    expect(rows.map((row) => row.issuerName)).toEqual(['Delta Vault']);
  });

  it("says a plugin whose credentials could not be read in a row of its own, in the host's line, and keeps the rows it had", () => {
    const failed: PluginFacts = {
      ...plugin([credential({ id: 'a', label: 'ci-token' })]),
      problem: { kind: 'timeout', text: 'The credential operation took too long. Try again.' },
    };
    const rows = rowsOfAll([failed], names({}));
    expect(rows.map((row) => row.form)).toEqual(['credential', 'problem']);
    expect(rows[0]).toMatchObject({ label: 'ci-token' });
    expect(rows[1]).toMatchObject({
      form: 'problem',
      label: "Couldn't read credentials",
      face: { role: 'error', word: 'Failed' },
      note: 'The credential operation took too long. Try again.',
      attention: true,
      usedBy: [],
      pluginName: 'Atlas',
    });
  });
});

describe('rowsOf: the connections that use a credential the host cannot serve, or whose lease does not back them now', () => {
  const faceOf: Readonly<Record<string, ConnectionName['face']>> = {
    'atlas/a': connected,
    'atlas/b': { role: 'attention', word: 'Needs sign-in' },
    'atlas/c': { role: 'progress', word: 'Connecting\u2026' },
    'atlas/d': { role: 'stopped', word: 'Disconnected' },
    'atlas/e': { role: 'error', word: 'Connection failed' },
  };
  const states: ConnectionNames = {
    loaded: true,
    find: (owner, key) =>
      Object.hasOwn(faceOf, `${owner}/${key}`)
        ? { name: key, face: faceOf[`${owner}/${key}`] ?? connected, connected: false }
        : undefined,
    of: () => [],
  };
  const uses = ['a', 'b', 'c', 'd', 'e'].map((key) => binding(key, 'api', 'x'));
  const wordsOf = (
    credentials: ReadonlyArray<Record<string, unknown>>,
    over: Partial<PluginFacts> = {},
  ) =>
    rowsOf(plugin(credentials, uses, over), states)
      .find((row) => row.id === 'x' || row.form === 'missing' || row.form === 'record')
      ?.usedBy.map((use) => use.face?.word);
  const SAME = [
    'Connected',
    'Needs sign-in',
    'Connecting\u2026',
    'Disconnected',
    'Connection failed',
  ];
  const CANNOT = [
    "Can't authenticate",
    "Can't authenticate",
    'Connecting\u2026',
    'Disconnected',
    'Connection failed',
  ];

  it('says a connection that says it is connected, or that it needs a sign-in, cannot authenticate where the host stopped asking the issuer and no lease is left to serve, and leaves the faces that already say the connection is not working', () => {
    expect(wordsOf([issued('x', 'needs-attention', { failure: 'refused' })])).toEqual(CANNOT);
    expect(
      rowsOf(plugin([issued('x', 'needs-attention', { failure: 'refused' })], uses), states)[0]
        ?.usedBy[0]?.face,
    ).toEqual({ role: 'error', word: "Can't authenticate" });
  });

  it("keeps the connection's own face for a credential the host can serve: a lease being made, held or renewed, an issuer that cannot be asked now, a lease that ended or was never made (the issuer is asked again), a parked recipe whose lease is served until it ends, and a stored credential that is ready", () => {
    for (const state of [
      'idle',
      'expired',
      'issuing',
      'active',
      'renewing',
      'issuer-unavailable',
    ]) {
      expect({ state, words: wordsOf([issued('x', state)]) }).toEqual({ state, words: SAME });
    }

    expect(
      wordsOf([
        issued('x', 'needs-attention', { failure: 'refused', expires: '2026-12-07T10:42:00.000Z' }),
      ]),
    ).toEqual(SAME);
    expect(wordsOf([credential({ id: 'x' })])).toEqual(SAME);
  });

  it("says where a lease does not back the connection now beside the connection's own state, in the host's meaning, and makes no state of the two: none held, or ended with none made yet", () => {
    const leaseOf = (credentials: ReadonlyArray<Record<string, unknown>>) =>
      rowsOf(plugin(credentials, uses), states)[0]?.usedBy.map((use) => [
        use.face?.word,
        use.lease,
      ]);
    expect(leaseOf([issued('x', 'expired')])).toEqual(SAME.map((word) => [word, 'Lease ended']));
    expect(leaseOf([issued('x', 'idle')])).toEqual(SAME.map((word) => [word, 'No lease']));
    for (const state of ['issuing', 'active', 'renewing', 'issuer-unavailable']) {
      expect({ state, said: leaseOf([issued('x', state)]) }).toEqual({
        state,
        said: SAME.map((word) => [word, undefined]),
      });
    }

    expect(leaseOf([credential({ id: 'x' })])).toEqual(SAME.map((word) => [word, undefined]));
    expect(leaseOf([issued('x', 'needs-attention', { failure: 'refused' })])).toEqual(
      CANNOT.map((word) => [word, undefined]),
    );
  });

  it("says it of the connections that use a stored credential the service rejected, a record the host cannot read, a binding whose credential is gone and a damaged record of a connection's bindings", () => {
    expect(wordsOf([credential({ id: 'x', status: 'needs-attention' })])).toEqual(CANNOT);
    expect(wordsOf([credential({ id: 'x', status: 'unreadable' })])).toEqual(CANNOT);
    expect(wordsOf([credential({ id: 'x', status: 'damaged' })])).toEqual(CANNOT);
    expect(
      wordsOf([], { bindings: bindingsOf(uses.map((use) => ({ ...use, exists: false }))) }),
    ).toEqual(CANNOT);
    const [record] = rowsOf(plugin([], [], { damaged: ['b'] }), states);
    expect(record?.usedBy.map((use) => use.face?.word)).toEqual(["Can't authenticate"]);
  });
});
