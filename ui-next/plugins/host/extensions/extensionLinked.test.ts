import type { PluginGraphClient } from '@omniviewdev/runtime/api';
import type { GraphCoverage, GraphEdge, GraphNode } from '@omniviewdev/runtime/models';
import { describe, expect, it } from 'vitest';
import {
  askId,
  holdsLink,
  linkedFor,
  linkedTargetOf,
  wantsOf,
  type LinkedAnswer,
} from './extensionLinked';
import { linkedAnswerOf } from './extensionLinkedRows';

const covered: GraphCoverage = {
  partial: false,
  unobserved: [],
  unobservedTotal: 0,
  historyStart: '',
  beforeHistoryStart: false,
  skipped: [],
};
const node = (plugin: string, connection: string, type: string, id: string, handle: string) =>
  ({
    resource: {
      pluginID: plugin,
      route: { connection },
      reference: { address: { provider: plugin, authority: 'a', type, scope: [], id } },
      addressKey: `key-${id}`,
      handle,
    },
    depth: 1,
    state: 'live',
    unresolved: false,
  }) as unknown as GraphNode;
const edge = (
  source: number,
  target: number,
  type: string,
  over: Partial<GraphEdge> = {},
): GraphEdge => ({ source, target, type, label: '', from: '100', to: '', ...over });
const groups = askId(['groups'], undefined, false);
const answered = (
  asks: ReadonlyArray<Omit<PluginGraphClient.AskAnswer, 'coverage'>>,
  unrecorded = false,
): PluginGraphClient.ContributionAnswer => ({
  asks: asks.map((one) => ({ ...one, coverage: covered })),
  unrecorded,
});
const labelOf = (_plugin: string, connection: string) =>
  connection === 'north' ? 'North' : connection;

describe('the rows of a contribution', () => {
  it('are each resource of an ask with what joined it, its handle, and no address', () => {
    const answer = linkedAnswerOf(
      answered([
        {
          id: groups,
          linked: 'yes',
          truncated: true,
          nodes: [
            node('acme', 'north', 'groups', 'web', 'h1'),
            node('acme', 'south', 'groups', 'db', 'h3'),
          ],
          edges: [
            edge(0, 1, 'uses', {
              via: { kind: 'aws.arn', value: 'arn:1', rule: 'holds', strength: 'strong' },
            }),
            edge(2, 0, 'serves', {
              via: { kind: 'dns', value: '', rule: 'named', strength: 'weak' },
            }),
          ],
        },
      ]),
      labelOf,
    );
    const linked = linkedFor(answer, { kinds: ['groups'] });
    expect(linked).toMatchObject({ state: 'ready', truncated: true });
    expect(linked.state === 'ready' && linked.rows).toStrictEqual([
      {
        relationship: 'uses',
        sense: 'outgoing',
        via: { kind: 'aws.arn', rule: 'holds', strength: 'strong', value: 'arn:1' },
        plugin: 'acme',
        type: 'groups',
        connectionLabel: 'North',
        name: 'web',
        displayName: 'web',
        handle: 'h1',
      },
      {
        relationship: 'serves',
        sense: 'incoming',
        via: { kind: 'dns', rule: 'named', strength: 'weak' },
        plugin: 'acme',
        type: 'groups',
        connectionLabel: 'south',
        name: 'db',
        displayName: 'db',
        handle: 'h3',
      },
    ]);
    expect(JSON.stringify(linked)).not.toMatch(/authority|addressKey|reference|route/);
    // What each handle names stays with the host: it is what a press on the row opens.
    expect(linkedTargetOf(answer, { kinds: ['groups'] }, 'h3')).toStrictEqual({
      plugin: 'acme',
      connection: 'south',
      reference: {
        address: { provider: 'acme', authority: 'a', type: 'groups', scope: [], id: 'db' },
      },
    });
  });

  it('keeps the handle a row had while a later answer names the same object', () => {
    const held = new Map<string, string>();
    const read = (handle: string, incarnation: string) => {
      const listed = node('acme', 'north', 'groups', 'web', handle);
      const resource = {
        ...listed.resource,
        reference: { ...listed.resource.reference, incarnation },
      };
      const answer = linkedAnswerOf(
        answered([
          {
            id: groups,
            linked: 'yes',
            truncated: false,
            nodes: [{ ...listed, resource }],
            edges: [edge(0, 1, 'uses')],
          },
        ]),
        labelOf,
        held,
      );
      const linked = linkedFor(answer, { kinds: ['groups'] });
      return linked.state === 'ready' ? linked.rows[0]?.handle : undefined;
    };

    // Each answer seals a new handle; what a view holds of the row is the first one, for as long as the object is the same.
    expect([read('h1', 'one'), read('h2', 'one'), read('h3', 'two'), read('h4', 'two')]).toEqual([
      'h1',
      'h1',
      'h3',
      'h3',
    ]);
  });

  it('leaves out a row that the host gave no reference or no handle', () => {
    const bare = {
      ...node('acme', 'north', 'groups', 'web', 'h1'),
      resource: { pluginID: 'acme', route: { connection: 'north' }, addressKey: 'k', handle: 'h' },
    } as unknown as GraphNode;
    const answer = linkedAnswerOf(
      answered([
        { id: groups, linked: 'yes', truncated: false, nodes: [bare], edges: [edge(0, 1, 'uses')] },
      ]),
      labelOf,
    );
    expect(linkedFor(answer, { kinds: ['groups'] })).toMatchObject({ state: 'ready', rows: [] });
  });

  it('are those of the ask the offer makes, and nothing before it is answered', () => {
    const answer = linkedAnswerOf(
      answered([
        { id: groups, linked: 'no', truncated: false, nodes: [], edges: [] },
        {
          id: askId(['groups'], ['serves', 'uses'], true),
          linked: 'yes',
          truncated: false,
          nodes: [node('acme', 'north', 'groups', 'web', 'h1')],
          edges: [edge(0, 1, 'serves')],
        },
      ]),
      labelOf,
    );
    expect(
      linkedFor(answer, {
        kinds: ['groups'],
        relationships: ['uses', 'serves'],
        includeWeak: true,
      }),
    ).toMatchObject({ rows: [{ name: 'web' }] });
    expect(linkedFor(answer, { kinds: ['groups'] })).toMatchObject({ rows: [] });
    expect(linkedFor(answer, { kinds: ['volumes'] })).toEqual({ state: 'loading' });
    expect(linkedFor(undefined, { kinds: ['groups'] })).toEqual({ state: 'loading' });
    expect(linkedFor({ state: 'not-recorded' }, { kinds: ['groups'] })).toEqual({
      state: 'not-recorded',
    });
  });

  it('says that nothing is recorded, which is no failure', () => {
    expect(linkedAnswerOf(answered([], true), labelOf)).toEqual({ state: 'not-recorded' });
  });
});

describe('an ask of the types that the page’s plugin lends', () => {
  const uses = [
    {
      contributor: 'peer',
      load: 'one',
      linked: { of: 'acme', kinds: ['groups'] } as const,
      when: [{ linked: 'groups', of: 'acme' }, { linked: 'groups' }],
    },
  ];
  const lent = askId(['groups'], undefined, false, 'acme');

  it('names the plugin, and is another ask than that of the contributor’s own type of the same name', () => {
    expect(wantsOf(uses)).toEqual([
      {
        contributor: 'peer',
        load: 'one',
        asks: [
          { id: lent, of: 'acme', kinds: ['groups'] },
          { id: groups, kinds: ['groups'] },
        ],
      },
    ]);
  });

  it('shows the offer the rows of its own ask and the types that are not shared', () => {
    const answer = linkedAnswerOf(
      answered([
        {
          id: groups,
          linked: 'yes',
          truncated: false,
          nodes: [node('peer', 'north', 'groups', 'own', 'h1')],
          edges: [edge(0, 1, 'uses')],
        },
        { id: lent, linked: 'no', truncated: false, nodes: [], edges: [], notLent: ['groups'] },
      ]),
      labelOf,
    );

    expect(linkedFor(answer, { of: 'acme', kinds: ['groups'] })).toMatchObject({
      state: 'ready',
      rows: [],
      notLent: ['groups'],
    });
    expect(linkedFor(answer, { kinds: ['groups'] })).not.toHaveProperty('notLent');
    expect(holdsLink(answer, 'groups', false, 'acme')).toBe(false);
    expect(holdsLink(answer, 'groups', false)).toBe(true);
  });
});

describe('rows that were shown', () => {
  const lent = askId(['groups', 'volumes'], undefined, false, 'acme');
  const own = askId(['groups', 'volumes'], undefined, false);
  const shownOf = (
    id: string,
    linked: 'yes' | 'unknown',
    rows: ReadonlyArray<readonly [string, string, string]>,
    coverage: Partial<GraphCoverage> = {},
    notLent?: string[],
  ): PluginGraphClient.ContributionAnswer => ({
    asks: [
      {
        id,
        linked,
        truncated: false,
        coverage: { ...covered, partial: true, ...coverage },
        ...(notLent ? { notLent } : {}),
        nodes: rows.map(([connection, type, name]) =>
          node('acme', connection, type, name, `h-${name}`),
        ),
        edges: rows.map((_, i) => edge(0, i + 1, 'uses')),
      },
    ],
    unrecorded: false,
  });
  const unlisted = (connection: string, type: string) =>
    ({
      plugin: 'acme',
      connection,
      type,
      state: 'warming',
      polled: false,
      stale: false,
      listedAt: '',
      dropped: 0,
    }) as unknown as NonNullable<GraphCoverage['indexing']>[number];
  const names = (answer: LinkedAnswer, id: string) =>
    answer.state === 'ready'
      ? answer.asks.get(id)!.rows.map((row) => `${row.name} ${row.handle}`)
      : [];
  const first = [
    ['north', 'groups', 'web'],
    ['south', 'groups', 'db'],
    ['north', 'volumes', 'disk'],
  ] as const;

  it('stay exactly where the answer names their own type and connection as not listed, whatever its verdict', () => {
    const held = new Map<string, string>();
    const before = linkedAnswerOf(shownOf(own, 'yes', first), labelOf, held);
    const after = (
      linked: 'yes' | 'unknown',
      rows: ReadonlyArray<readonly [string, string, string]>,
      coverage: Partial<GraphCoverage>,
    ) =>
      names(
        linkedAnswerOf(shownOf(own, linked, rows, coverage), labelOf, new Map(held), before),
        own,
      );

    // A type that is listed has lost its row, whatever another type waits for.
    expect(after('unknown', [], { indexing: [unlisted('north', 'groups')] })).toEqual([
      'web h-web',
    ]);
    // A row of an answer that says something is linked stays too where its type waits, and keeps the handle it had.
    expect(
      after('yes', [['north', 'volumes', 'disk']], { indexing: [unlisted('north', 'groups')] }),
    ).toEqual(['disk h-disk', 'web h-web']);
    // Of one type in two connections, the one that is not listed keeps its row.
    expect(after('unknown', [], { indexing: [unlisted('south', 'groups')] })).toEqual(['db h-db']);
    // A connection of which nothing is known keeps what was shown of it, of every type.
    expect(
      after('unknown', [], {
        skipped: [
          { plugin: 'acme', connection: 'north', reason: 'notObserved' },
        ] as GraphCoverage['skipped'],
      }),
    ).toEqual(['web h-web', 'disk h-disk']);
    // A part that names neither the type nor the connection keeps nothing.
    expect(after('unknown', [], {})).toEqual([]);
    // A row that the answer says again is said once.
    expect(
      after('yes', [['north', 'groups', 'web']], { indexing: [unlisted('north', 'groups')] }),
    ).toEqual(['web h-web']);
  });

  it('make no more than the ten rows of an offer, those the answer says first, and say that there are more', () => {
    const held = new Map<string, string>();
    const before = linkedAnswerOf(shownOf(own, 'yes', [['north', 'groups', 'web']]), labelOf, held);
    const volumes = Array.from(
      { length: 10 },
      (_, i) => ['north', 'volumes', `disk-${String(i)}`] as const,
    );
    const after = linkedAnswerOf(
      shownOf(own, 'yes', volumes, { indexing: [unlisted('north', 'groups')] }),
      labelOf,
      held,
      before,
    );
    const ask = after.state === 'ready' ? after.asks.get(own)! : undefined;

    expect(ask?.rows.map((row) => row.name)).toEqual(volumes.map(([, , name]) => name));
    expect([ask?.truncated, ask?.targets.size]).toEqual([true, 10]);
  });

  it('leave with a type that is no longer shared, also where the answer names it as not listed', () => {
    const held = new Map<string, string>();
    const before = linkedAnswerOf(shownOf(lent, 'yes', first), labelOf, held);
    // A lent answer names no connection.
    const after = linkedAnswerOf(
      shownOf(
        lent,
        'unknown',
        [],
        { indexing: [unlisted('', 'groups'), unlisted('', 'volumes')] },
        ['volumes'],
      ),
      labelOf,
      held,
      before,
    );

    expect(names(after, lent)).toEqual(['web h-web', 'db h-db']);
  });
});

describe('when a subject is linked', () => {
  const verdict = (linked: 'yes' | 'no' | 'unknown') =>
    linkedAnswerOf(
      answered([{ id: groups, linked, truncated: false, nodes: [], edges: [] }]),
      labelOf,
    );

  it('holds as the host says: a link, or not known', () => {
    expect(holdsLink(verdict('yes'), 'groups', false)).toBe(true);
    expect(holdsLink(verdict('unknown'), 'groups', false)).toBe(true);
    expect(holdsLink(verdict('no'), 'groups', false)).toBe(false);
    expect(holdsLink(verdict('yes'), 'volumes', false)).toBe(false);
    expect(holdsLink(verdict('yes'), 'groups', true), 'another ask').toBe(false);
  });

  it('says nothing before the first answer and where the window reads no links; what was not read is not an absence', () => {
    const answers: Array<[LinkedAnswer | undefined, boolean]> = [
      [undefined, false],
      [{ state: 'loading' }, false],
      [{ state: 'unavailable' }, false],
      [{ state: 'failed' }, true],
      [{ state: 'not-recorded' }, true],
    ];
    for (const [answer, holds] of answers) {
      expect(holdsLink(answer, 'groups', false)).toBe(holds);
    }
  });
});

describe('the asks of each contributor', () => {
  it('are one for each selection its offers and conditions make, and none is widened by another', () => {
    const [acme, other, ...rest] = wantsOf([
      {
        contributor: 'acme',
        load: 'two',
        linked: { kinds: ['groups'], relationships: ['uses'] },
        when: undefined,
      },
      {
        contributor: 'acme',
        load: 'two',
        linked: { kinds: ['groups'], relationships: ['uses'] },
        when: undefined,
      },
      {
        contributor: 'acme',
        load: 'two',
        linked: { kinds: ['certificates'], includeWeak: true },
        when: [{ linked: 'groups' }, { field: 'kind', equals: 'x' }],
      },
      { contributor: 'other', load: 'five', linked: undefined, when: [{ linked: 'volumes' }] },
      {
        contributor: 'plain',
        load: 'one',
        linked: undefined,
        when: [{ field: 'kind', equals: 'x' }],
      },
    ]);
    expect(rest).toEqual([]);
    expect(acme).toStrictEqual({
      contributor: 'acme',
      load: 'two',
      asks: [
        { id: askId(['groups'], ['uses'], false), kinds: ['groups'], relationships: ['uses'] },
        { id: askId(['certificates'], undefined, true), kinds: ['certificates'], weak: true },
        { id: askId(['groups'], undefined, true), kinds: ['groups'], weak: true },
      ],
    });
    expect(other).toStrictEqual({
      contributor: 'other',
      load: 'five',
      asks: [{ id: askId(['volumes'], undefined, false), kinds: ['volumes'] }],
    });
  });
});
