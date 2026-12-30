import { describe, expect, it } from 'vitest';
import { boundTo, credentialsFor, outcomeOf, replacesWords, slotsFor } from './bindings';
import { rowsOf } from './model';
import { bindingsOf, credentialsOf } from './read';
import type { ConnectionNames, PluginFacts } from './types';
import { BIND, REFUSALS } from './words';

// What the page says of a change of a binding, and which slots and credentials a person may choose for one: a slot takes the types it declares, exactly, and a credential is chosen among those of its own plugin that the host can serve.

const NO_NAMES: ConnectionNames = { loaded: true, find: () => undefined, of: () => [] };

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
const issued = (id: string, type: string): Record<string, unknown> =>
  credential({
    id,
    type,
    kind: 'issued',
    issued: {
      issuerPlugin: 'delta',
      issuer: 'tokens',
      parameters: { candidate: 'renewable', maxLeaseSeconds: 0 },
      lease: { state: 'active', failure: '' },
    },
  });

function plugin(
  id: string,
  credentials: ReadonlyArray<Record<string, unknown>>,
  bindings: ReadonlyArray<Record<string, unknown>> = [],
): PluginFacts {
  return {
    id,
    name: id,
    running: true,
    credentials: credentialsOf(credentials),
    bindings: bindingsOf(bindings),
    damaged: [],
    problem: undefined,
  };
}

describe('outcomeOf: what became of the connection, in a title and one short line', () => {
  it('says each answer the host gives, for a bind and for a clear', () => {
    expect(outcomeOf('bind', 'next-start', false, undefined)).toEqual({
      severity: 'success',
      title: 'Bound',
      line: 'The connection uses it from its next start.',
    });
    expect(outcomeOf('clear', 'next-start', false, undefined)).toEqual({
      severity: 'success',
      title: 'Cleared',
      line: 'The connection has none from its next start.',
    });
    // A built-in has no process to start again: its connection uses the change at once.
    expect(outcomeOf('bind', 'next-start', false, undefined, undefined, true)).toEqual({
      severity: 'success',
      title: 'Bound',
      line: 'The connection uses it from now on.',
    });
    expect(outcomeOf('clear', 'next-start', false, undefined, undefined, true)).toEqual({
      severity: 'success',
      title: 'Cleared',
      line: 'The connection has none from now on.',
    });
    expect(
      outcomeOf('bind', 'next-start', false, undefined, { from: 'old', to: 'new' }, true),
    ).toEqual({ severity: 'success', title: 'Replaced', line: 'new replaces old from now on.' });
    expect(outcomeOf('bind', 'restarted', false, undefined)).toEqual({
      severity: 'success',
      title: 'Restarted',
      line: 'The connection restarted on this credential.',
    });
    expect(outcomeOf('clear', 'restarted', false, undefined)).toEqual({
      severity: 'success',
      title: 'Restarted',
      line: 'The connection restarted with none.',
    });
    expect(outcomeOf('bind', 'unchanged', false, undefined)).toEqual({
      severity: 'info',
      title: 'Nothing changed',
      line: 'It was bound this way already.',
    });
    expect(outcomeOf('clear', 'unchanged', false, undefined)).toEqual({
      severity: 'info',
      title: 'Nothing changed',
      line: 'Nothing was bound there.',
    });
  });

  it('says a connection that stopped before it could restart as a warning: it takes the change when it is started', () => {
    expect(outcomeOf('bind', 'next-start', true, undefined)).toEqual({
      severity: 'warning',
      title: 'Saved',
      line: 'The connection stopped first. It uses it when started.',
    });
    expect(outcomeOf('clear', 'next-start', true, undefined)).toMatchObject({
      severity: 'warning',
      line: 'The connection stopped first. It starts with none.',
    });
  });

  it("says a restart that failed as saved but not started, with the page's title for the host's code when it has one, and a plain line when it has none", () => {
    for (const [code, words] of Object.entries(REFUSALS)) {
      expect(outcomeOf('bind', 'restarted', false, { code })).toEqual({
        severity: 'warning',
        title: "Saved, but it didn't start",
        line: words.label,
      });
    }

    expect(outcomeOf('bind', 'next-start', false, { code: '' })).toEqual({
      severity: 'warning',
      title: "Saved, but it didn't start",
      line: 'The connection did not start.',
    });
    expect(
      outcomeOf('clear', 'restarted', false, { code: 'CREDENTIAL_SOMETHING_NEW' }),
    ).toMatchObject({ severity: 'warning', line: 'The connection did not start.' });
    // A code is looked up in a table the page has, never as a member an object inherits.
    expect(outcomeOf('bind', 'restarted', false, { code: 'constructor' })).toMatchObject({
      line: 'The connection did not start.',
    });
    expect(outcomeOf('bind', 'restarted', false, { code: '__proto__' })).toMatchObject({
      line: 'The connection did not start.',
    });
  });

  it('says an answer it has no word for as saved, which is all it knows', () => {
    expect(outcomeOf('bind', 'unknown', false, undefined)).toEqual({
      severity: 'info',
      title: 'Saved',
      line: 'The host did not say when it applies.',
    });
  });

  it('keeps every title to 32 characters and every line to 80: a state of this page is a title and one short line', () => {
    const all = [
      ...(['bind', 'clear'] as const).flatMap((verb) => [
        outcomeOf(verb, 'unchanged', false, undefined),
        outcomeOf(verb, 'next-start', false, undefined),
        outcomeOf(verb, 'next-start', true, undefined),
        outcomeOf(verb, 'restarted', false, undefined),
        outcomeOf(verb, 'unknown', false, undefined),
        outcomeOf(verb, 'restarted', false, { code: '' }),
        ...Object.keys(REFUSALS).map((code) => outcomeOf(verb, 'restarted', false, { code })),
      ]),
    ];
    for (const { title, line } of all) {
      expect({ title, long: title.length > 32 }).toEqual({ title, long: false });
      expect({ line, long: line.length > 80 }).toEqual({ line, long: false });
    }
  });

  it('names both credentials when a bind took a slot off another one, in every way the change can have come out, and says nothing of them for a clear or for a bind that replaced nothing', () => {
    const replaced = { from: 'ci-token', to: 'dev-login' };
    expect(outcomeOf('bind', 'next-start', false, undefined, replaced)).toEqual({
      severity: 'success',
      title: 'Replaced',
      line: 'dev-login replaces ci-token from its next start.',
    });
    expect(outcomeOf('bind', 'next-start', true, undefined, replaced)).toEqual({
      severity: 'warning',
      title: 'Saved',
      line: 'dev-login replaces ci-token. The connection stopped first.',
    });
    expect(outcomeOf('bind', 'restarted', false, undefined, replaced)).toEqual({
      severity: 'success',
      title: 'Restarted',
      line: 'dev-login replaced ci-token. The connection restarted.',
    });
    expect(
      outcomeOf('bind', 'restarted', false, { code: 'CREDENTIAL_TARGET_MISMATCH' }, replaced),
    ).toEqual({
      severity: 'warning',
      title: "Saved, but it didn't start",
      line: 'Approved for another server. dev-login replaced ci-token.',
    });
    expect(outcomeOf('bind', 'restarted', false, { code: '' }, replaced)).toMatchObject({
      line: 'The connection did not start. dev-login replaced ci-token.',
    });
    // Nothing was replaced, or nothing is said of it.
    expect(outcomeOf('bind', 'next-start', false, undefined, undefined)).toEqual({
      severity: 'success',
      title: 'Bound',
      line: 'The connection uses it from its next start.',
    });
    expect(outcomeOf('clear', 'next-start', false, undefined, replaced)).toEqual({
      severity: 'success',
      title: 'Cleared',
      line: 'The connection has none from its next start.',
    });
    expect(outcomeOf('bind', 'unchanged', false, undefined, replaced)).toEqual({
      severity: 'info',
      title: 'Nothing changed',
      line: 'It was bound this way already.',
    });
  });

  it('cuts a long name so that a title and one line stay short whatever a person called a credential, and cuts by characters, never through one', () => {
    const long = {
      from: 'a credential with a very long name indeed',
      to: 'another credential with a longer name still',
    };
    const emoji = { from: '\u{1F511}'.repeat(40), to: '\u{1F512}'.repeat(40) };
    const all = [
      ...(['next-start', 'restarted'] as const).flatMap((result) =>
        [true, false].map((stopped) => outcomeOf('bind', result, stopped, undefined, long)),
      ),
      outcomeOf('bind', 'restarted', false, { code: 'CREDENTIAL_RECORD_DAMAGED' }, long),
      outcomeOf('bind', 'restarted', false, { code: 'CREDENTIAL_RECORD_DAMAGED' }, emoji),
      outcomeOf('bind', 'next-start', false, undefined, emoji),
    ];
    for (const { title, line } of all) {
      expect({ title, long: title.length > 32 }).toEqual({ title, long: false });
      expect({ line, long: line.length > 80 }).toEqual({ line, long: false });
    }

    expect(outcomeOf('bind', 'next-start', false, undefined, long).line).toBe(
      'another credentia\u2026 replaces a credential with\u2026 from its next start.',
    );
    expect(outcomeOf('bind', 'next-start', false, undefined, emoji).line).not.toMatch(
      /[\ud800-\udbff](?![\udc00-\udfff])/,
    );
  });

  it('has the words of the sheet and of the apply choice that the page draws', () => {
    expect(BIND.apply).toEqual({
      label: 'Apply',
      next: 'At next start',
      now: 'Now',
      off: 'The connection is not running.',
    });
    expect(BIND.warn.bind).toContain('Stops the connection and starts it again');
  });
});

describe('slotsFor: the slots that take a credential of a type', () => {
  const slots = [
    { name: 'api', accepts: ['core.bearer/v1', 'core.basic/v1'] },
    { name: 'deploy', accepts: ['core.bearer/v1'] },
    { name: 'login', accepts: ['core.basic/v1'] },
    { name: 'none', accepts: [] },
  ];

  it('keeps the slots that name the type exactly, in the order the plugin declares them', () => {
    expect(slotsFor(slots, 'core.bearer/v1').map((slot) => slot.name)).toEqual(['api', 'deploy']);
    expect(slotsFor(slots, 'core.basic/v1').map((slot) => slot.name)).toEqual(['api', 'login']);
  });

  it('keeps none for a type no slot takes, for a type that only looks like one, and for a type that is empty', () => {
    expect(slotsFor(slots, 'core.opaque/v1')).toEqual([]);
    expect(slotsFor(slots, 'core.bearer/v')).toEqual([]);
    expect(slotsFor(slots, 'CORE.BEARER/V1')).toEqual([]);
    expect(slotsFor(slots, '')).toEqual([]);
  });
});

describe('credentialsFor: the credentials a slot takes', () => {
  const facts = plugin(
    'atlas',
    [
      credential({ id: 'b', label: 'Beta token' }),
      credential({ id: 'a', label: 'alpha token', status: 'needs-attention' }),
      credential({ id: 'c', label: 'login', type: 'core.basic/v1' }),
      issued('d', 'core.bearer/v1'),
      credential({ id: 'e', label: '', type: '', status: 'unreadable', kind: '' }),
      credential({ id: 'f', label: '', type: '', status: 'damaged', kind: '' }),
      credential({ id: 'g', label: 'opaque value', type: 'core.opaque/v1' }),
    ],
    [
      {
        connection: 'old',
        slot: 'api',
        credential: 'gone',
        exists: false,
        status: '',
        damaged: false,
      },
    ],
  );
  const rows = rowsOf(facts, NO_NAMES);

  it('keeps the credentials of the types the slot takes, entered and issued ones alike, by name, and the ones that need attention among them', () => {
    expect(
      credentialsFor(rows, 'atlas', { name: 'api', accepts: ['core.bearer/v1'] }).map(
        (row) => row.label,
      ),
    ).toEqual(['alpha token', 'Beta token', 'd']);
    expect(
      credentialsFor(rows, 'atlas', {
        name: 'login',
        accepts: ['core.basic/v1', 'core.opaque/v1'],
      }).map((row) => row.label),
    ).toEqual(['login', 'opaque value']);
  });

  it('keeps no record the host cannot read, no binding whose credential is gone and nothing of another plugin', () => {
    const all = credentialsFor(rows, 'atlas', {
      name: 'any',
      accepts: ['core.bearer/v1', 'core.basic/v1', 'core.opaque/v1', ''],
    });
    expect(all.map((row) => row.id).sort()).toEqual(['a', 'b', 'c', 'd', 'g']);
    expect(credentialsFor(rows, 'borealis', { name: 'api', accepts: ['core.bearer/v1'] })).toEqual(
      [],
    );
  });

  it('keeps none for a slot that takes nothing', () => {
    expect(credentialsFor(rows, 'atlas', { name: 'closed', accepts: [] })).toEqual([]);
  });
});

describe('boundTo: what a slot of a connection is bound to now, from the rows the page holds', () => {
  const facts = plugin(
    'atlas',
    [
      credential({ id: 'a', label: 'ci-token' }),
      credential({ id: 'b', label: 'dev-login', type: 'core.basic/v1' }),
      credential({ id: 'u', label: '', type: '', status: 'unreadable', kind: '' }),
    ],
    [
      {
        connection: 'production',
        slot: 'api',
        credential: 'a',
        exists: true,
        status: 'ready',
        damaged: false,
      },
      {
        connection: 'production',
        slot: 'deploy',
        credential: 'u',
        exists: true,
        status: 'unreadable',
        damaged: false,
      },
      {
        connection: 'staging',
        slot: 'api',
        credential: 'gone',
        exists: false,
        status: '',
        damaged: false,
      },
    ],
  );
  const rows = [
    ...rowsOf(facts, NO_NAMES),
    ...rowsOf(
      plugin(
        'borealis',
        [credential({ id: 'a', label: 'other plugin' })],
        [
          {
            connection: 'production',
            slot: 'api',
            credential: 'a',
            exists: true,
            status: 'ready',
            damaged: false,
          },
        ],
      ),
      NO_NAMES,
    ),
  ];

  it('finds the credential by plugin, connection and slot, and the use that says so', () => {
    expect(boundTo(rows, 'atlas', 'production', 'api')).toMatchObject({
      row: { id: 'a', label: 'ci-token', form: 'credential' },
      use: { connection: 'production', slot: 'api' },
    });
    expect(boundTo(rows, 'borealis', 'production', 'api')?.row.label).toBe('other plugin');
  });

  it('finds what stands for a credential that is gone or that the host cannot read, and nothing for a slot nothing is bound to, a slot of another connection or an unknown plugin', () => {
    expect(boundTo(rows, 'atlas', 'staging', 'api')?.row).toMatchObject({
      form: 'missing',
      id: 'gone',
    });
    expect(boundTo(rows, 'atlas', 'production', 'deploy')?.row.form).toBe('unreadable');
    expect(boundTo(rows, 'atlas', 'staging', 'deploy')).toBeUndefined();
    expect(boundTo(rows, 'atlas', 'review', 'api')).toBeUndefined();
    expect(boundTo(rows, 'nobody', 'production', 'api')).toBeUndefined();
  });

  it('follows the rows: the same question after another window moved the binding has the other answer', () => {
    const moved = rowsOf(
      plugin(
        'atlas',
        [
          credential({ id: 'a', label: 'ci-token' }),
          credential({ id: 'b', label: 'dev-login', type: 'core.basic/v1' }),
        ],
        [
          {
            connection: 'production',
            slot: 'api',
            credential: 'b',
            exists: true,
            status: 'ready',
            damaged: false,
          },
        ],
      ),
      NO_NAMES,
    );
    expect(boundTo(rows, 'atlas', 'production', 'api')?.row.id).toBe('a');
    expect(boundTo(moved, 'atlas', 'production', 'api')?.row.id).toBe('b');
  });

  it('says what a bind replaces in the words beside its button: the credential by name, and by what it is where it is gone or cannot be read', () => {
    expect(replacesWords(boundTo(rows, 'atlas', 'production', 'api')!.row)).toBe(
      'Replaces ci-token',
    );
    expect(replacesWords(boundTo(rows, 'atlas', 'staging', 'api')!.row)).toBe(
      'Replaces a credential that is gone',
    );
    expect(replacesWords(boundTo(rows, 'atlas', 'production', 'deploy')!.row)).toBe(
      "Replaces a credential Omniview can't read",
    );
  });
});

describe('a type id is compared whole', () => {
  it('offers a slot only for the exact type it accepts, though two ids differ only after 128 characters', () => {
    const long = (tail: string): string => `atlas.${'a'.repeat(122)}${tail}/v1`;
    const slots = [{ name: 'api', accepts: [long('b')] }];
    expect(slotsFor(slots, long('b')).map((slot) => slot.name)).toEqual(['api']);
    expect(slotsFor(slots, long('c'))).toEqual([]);
  });
});
