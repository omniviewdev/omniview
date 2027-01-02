import { LinkProvider } from '@omniviewdev/kit';
import * as RuntimeApi from '@omniviewdev/runtime/api';
import type { GraphCoverage, GraphIndexing, GraphNeighbourhood } from '@omniviewdev/runtime/models';
import type * as RuntimeUi from '@omniviewdev/runtime/ui/v2';
import type { DataState, GraphShowResultV1, ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  farNode,
  HOST_FACTS,
  info,
  neighbourhood,
  node,
  recording,
  stubNode,
} from '../../../graph/testing';
import type { GraphAsk } from '../../../page';
import { ObjectGraphSlot } from './ObjectGraphSlot';
import type { RefreshLinksRequest, RefreshLinksResult } from './graphLinksClient';
import { createRefreshes } from './refreshes';
import { createSourceDouble, link, REQUEST, stateOf } from './testing';

// The graph of a page's own object in a tab, over invented resources and the real port: what it asks of the hub, what it draws of the answer, and what it says where there is no graph to draw. `useGraphBinding` is a double that says what each test says.

const hub = vi.hoisted(() => ({
  use: undefined as unknown as (binding: unknown) => unknown,
  styles: new Map<string, unknown>(),
}));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof RuntimeApi>()),
  useGraphBinding: (binding: unknown) => hub.use(binding),
}));
vi.mock('@omniviewdev/runtime/ui/v2', async (importOriginal) => ({
  ...(await importOriginal<typeof RuntimeUi>()),
  visualSource: { get: (key: string) => hub.styles.get(key), subscribe: () => () => undefined },
}));

afterEach(() => {
  vi.useRealTimers();
  hub.styles.clear();
  cleanup();
  vi.restoreAllMocks();
});

const ZONE = node('widgets', 'alpha', 0);
/** A zone that owns two records: one exposes a target and uses a check, the other exposes the same target. */
const TOPOLOGY = neighbourhood(
  [
    ZONE,
    node('gadgets', 'www', 1),
    node('gadgets', 'api', 1),
    node('sprockets', 'balancer', 2),
    node('sprockets', 'check', 2),
  ],
  [
    link(0, 1, 'owns'),
    link(0, 2, 'owns'),
    link(1, 3, 'exposes'),
    link(2, 3, 'exposes'),
    link(1, 4, 'uses'),
  ],
);

type Options = {
  readonly state?: DataState;
  readonly asked?: Partial<GraphAsk>;
  readonly show?: (reference: ResourceReference) => GraphShowResultV1;
  readonly weak?: boolean;
  readonly present?: boolean;
  readonly relist?: Partial<RefreshLinksResult>;
};

async function open(
  answer: GraphNeighbourhood | undefined,
  { state, asked, show, weak = false, present, relist }: Options = {},
) {
  const { source, double } = createSourceDouble(undefined);
  hub.use = double.use as (binding: unknown) => unknown;
  double.say(answer, state);
  const refreshes = createRefreshes();
  const refreshLinks = vi.fn((_request: RefreshLinksRequest) =>
    relist === undefined
      ? source.refreshLinks()
      : Object.assign(Promise.resolve({ outcome: 'started', retryAt: '', ...relist } as const), {
          cancel: () => undefined,
        }),
  );
  render(
    <LinkProvider handler={{ hrefOf: () => '#', onOpen: () => undefined }}>
      <ObjectGraphSlot
        source={{
          ...source,
          refreshLinks,
          weakLinks: { ...source.weakLinks, getSnapshot: () => weak },
        }}
        request={REQUEST}
        refreshes={refreshes}
        show={show}
        present={present}
        asked={{ walk: { up: 0, down: 4 }, empty: undefined, name: 'example.test', ...asked }}
      />
    </LinkProvider>,
  );
  await waitFor(() => {
    expect(double.asked).not.toHaveLength(0);
  });
  await act(async () => undefined);
  return { double, refreshes, refreshLinks, user: userEvent.setup() };
}

const graph = () => screen.getByRole('group', { name: /^Graph, / });
const card = (name: RegExp) => within(graph()).getByRole('img', { name });

describe('what is read', () => {
  it('is the walk the page asks for, over the sure links, and the probable ones for a person who turned them on', async () => {
    const walk = { up: 0, down: 4, relationships: ['owns'] };
    const { double } = await open(TOPOLOGY, { asked: { walk } });
    expect(double.asked[0]).toMatchObject({
      ...walk,
      links: 'strong',
      target: { reference: { address: { id: 'alpha', authority: 'current' } } },
    });
    cleanup();

    const probable = await open(TOPOLOGY, { weak: true });
    expect(probable.double.asked[0]).toMatchObject({ up: 0, down: 4, links: 'all' });
  });

  it("is read again with the page's Refresh", async () => {
    const { double, refreshes } = await open(TOPOLOGY);
    await act(async () => {
      refreshes.ask();
    });
    expect(double.refreshed()).toBeGreaterThan(0);
  });
});

describe('what is drawn', () => {
  it('is every step of the walk from the object, by the name the page gives it, with the relationships between what it reaches', async () => {
    await open(TOPOLOGY);
    expect(graph()).toHaveAccessibleName(
      'Graph, 5 resources and 5 relationships, centred on example.test. 2 steps.',
    );
    for (const name of ['example.test', 'www', 'api', 'balancer', 'check']) {
      expect(within(graph()).getByText(name, { exact: true })).toBeInTheDocument();
    }

    expect(within(graph()).queryByText('alpha')).toBeNull();
    expect(graph().querySelectorAll('[data-ov-part="line"]')).toHaveLength(5);
  });

  it('is the same as a list, on the toolbar’s List', async () => {
    const { user } = await open(TOPOLOGY);
    await user.click(screen.getByRole('radio', { name: 'List' }));
    const table = screen.getByRole('table');
    expect(within(table).getByText('balancer')).toBeInTheDocument();
    expect(within(table).getAllByText('Gadget')).toHaveLength(2);
  });

  it('follows the answer that the host keeps current', async () => {
    const { double } = await open(TOPOLOGY);
    act(() => {
      double.say(neighbourhood([ZONE, node('gadgets', 'new', 1)], [link(0, 1, 'owns')]));
    });
    expect(graph()).toHaveAccessibleName(/2 resources and 1 relationship,/);
    expect(within(graph()).getByText('new')).toBeInTheDocument();
  });

  it('keeps two resources of one address in two connections apart', async () => {
    await open(
      neighbourhood(
        [
          ZONE,
          farNode('other', 'south', 'sprockets', 'one', 1),
          farNode('other', 'west', 'sprockets', 'one', 1),
        ].map((held) => ({
          ...held,
          resource: { ...held.resource, addressKey: held.depth === 0 ? 'zone' : 'one' },
        })),
        [link(0, 1, 'uses'), link(0, 2, 'uses')],
      ),
    );
    expect(graph()).toHaveAccessibleName(/3 resources and 2 relationships/);
  });

  it('calls a resource what its plugin calls it, with the id in the tip of the card and in the row of the selected one, and not on the card, once the host says that it records the kind', async () => {
    const called = (id: string, displayName: string) => ({
      ...node('gadgets', id, 1),
      attributes: { displayName },
    });
    const { double, user } = await open(
      neighbourhood(
        [
          { ...ZONE, attributes: { displayName: 'the plugin’s own' } },
          called('Z1/www./A', 'www'),
          called('Z1/www./TXT', 'www'),
        ],
        [link(0, 1, 'owns'), link(0, 2, 'owns')],
      ),
    );
    expect(double.asked).toHaveLength(1);
    expect(within(graph()).getByText('Z1/www./A', { exact: true })).toBeInTheDocument();

    act(() => {
      double.sayInfo(info({ recording: recording() }));
    });
    expect(double.asked[1]).toMatchObject({ up: 0, down: 4, attributes: HOST_FACTS });
    expect(card(/^www, Gadget, Z1\/www\.\/A,/)).toBeInTheDocument();
    expect(card(/^www, Gadget, Z1\/www\.\/TXT,/)).toBeInTheDocument();
    expect(graph()).not.toHaveTextContent('Z1/www.');
    // The page's own object keeps the name its page gives.
    expect(within(graph()).getByText('example.test')).toBeInTheDocument();

    act(() => {
      graph().focus();
    });
    await user.keyboard('{ArrowRight}{Enter}');
    const selected = screen.getByRole('list', { name: 'Selected resource' });
    expect(within(selected).getByText('www')).toBeInTheDocument();
    expect(selected).toHaveTextContent(/Z1\/www\.\/(A|TXT)/);
  });

  it('has the chips that the pack of a type declares, from the read that says the names', async () => {
    hub.styles.set('type:acme/gadgets', {
      graph: {
        types: [{ target: { provider: 'acme', type: 'gadgets' }, chips: [{ fact: 'policy' }] }],
      },
    });
    const { double } = await open(
      neighbourhood(
        [ZONE, { ...node('gadgets', 'www', 1), attributes: { policy: 'Weighted' } }],
        [link(0, 1, 'owns')],
      ),
    );
    expect(graph()).not.toHaveTextContent('Weighted');

    act(() => {
      double.sayInfo(info({ recording: recording() }));
    });
    expect(double.asked[1]?.attributes).toEqual(['policy', ...HOST_FACTS]);
    expect(
      await within(graph()).findByRole('img', { name: /^www, Gadget.*Weighted/ }),
    ).toHaveTextContent('Weighted');
  });

  it('says the health of the resources that have a role, in a glyph and a word on the line of the kind, and nothing of one that has none', async () => {
    const stated = (id: string, statusRole: string) => ({
      ...node('gadgets', id, 1),
      attributes: { statusRole },
    });
    const { double } = await open(
      neighbourhood(
        [
          ZONE,
          stated('well', 'healthy'),
          stated('warm', 'attention'),
          stated('down', 'error'),
          { ...node('sprockets', 'mute', 1), attributes: {} },
        ],
        [1, 2, 3, 4].map((target) => link(0, target, 'owns')),
      ),
    );
    act(() => {
      double.sayInfo(info({ recording: recording() }));
    });
    for (const [id, word, glyph] of [
      ['well', 'Healthy', 'status-success'],
      ['warm', 'Needs attention', 'status-warning'],
      ['down', 'Error', 'status-error'],
    ] as const) {
      const drawn = await within(graph()).findByRole('img', {
        name: new RegExp(`^${id}\\b.*${word}`),
      });
      expect(drawn.querySelector(`[data-ov-glyph="${glyph}"]`)).not.toBeNull();
      const words = within(drawn).getByText(word);
      // One line under the name, with the kind beside the word.
      expect(words.closest('[data-ov-part="status"]')?.parentElement).toHaveTextContent(
        new RegExp(`^${word}Gadget`),
      );
    }
    expect(card(/^mute\b/).querySelector('[data-ov-part="status"]')).toBeNull();
  });

  it('has the line colours that the pack of a type declares, listed on the drawing with what they mean', async () => {
    hub.styles.set('type:acme/gadgets', {
      graph: {
        types: [
          {
            target: { provider: 'acme', type: 'gadgets' },
            when: [{ field: 'policy', op: 'eq', value: 'Weighted' }],
            line: { tone: 'orange', label: 'Weighted', relations: ['exposes'] },
          },
        ],
      },
    });
    const { double } = await open({
      ...TOPOLOGY,
      nodes: TOPOLOGY.nodes.map((one, index) =>
        index === 1 ? { ...one, attributes: { policy: 'Weighted' } } : one,
      ),
    });
    expect(graph().querySelector('g[data-ov-tone]')).toBeNull();
    act(() => {
      double.sayInfo(info({ recording: recording() }));
    });
    expect(await screen.findByRole('list', { name: 'Lines' })).toHaveTextContent('Weighted');
    expect(graph().querySelectorAll('g[data-ov-state][data-ov-tone="orange"]')).toHaveLength(1);
  });

  describe('what the object leads to and the connection does not have', () => {
    const SAID =
      'Nothing in this connection has this name. It may be deleted, or belong elsewhere.';
    const listed = [{ plugin: 'acme', connection: 'north', types: ['gadgets', 'sprockets'] }];
    const named = (id: string, target: string, over = {}) => ({
      ...node('gadgets', id, 1),
      attributes: { target },
      unanswered: ['exposes'],
      ...over,
    });
    const answer = (...records: ReadonlyArray<ReturnType<typeof named>>) =>
      neighbourhood(
        [ZONE, ...records],
        records.map((_, index) => link(0, index + 1, 'owns')),
        { listed },
      );
    const say = async (given: GraphNeighbourhood, state?: DataState) => {
      hub.styles.set('type:acme/gadgets', {
        graph: {
          types: [
            {
              target: { provider: 'acme', type: 'gadgets' },
              missing: {
                fact: 'target',
                label: 'Load balancer',
                relations: ['exposes'],
                types: ['sprockets'],
              },
            },
          ],
        },
      });
      const opened = await open(given, state === undefined ? {} : { state });
      act(() => {
        opened.double.sayInfo(info({ recording: recording() }));
      });
      await act(async () => undefined);
      return opened;
    };

    it('is one card for all that name it, that says so in words and opens nothing, and is counted as no resource', async () => {
      const { double, user } = await say(answer(named('www', 'gone-lb'), named('api', 'gone-lb')));
      expect(double.asked[1]?.attributes).toContain('target');
      const drawn = card(/^gone-lb\b/);
      expect(drawn).toHaveTextContent('Not found');
      expect(drawn).toHaveTextContent('Load balancer');
      expect(drawn.querySelector('[data-ov-glyph="status-warning"]')).not.toBeNull();
      expect(drawn).toHaveAccessibleName(expect.stringContaining(SAID));
      expect(graph()).toHaveAccessibleName(
        'Graph, 3 resources and 2 relationships, centred on example.test. 1 step.',
      );
      const openResource = vi.spyOn(RuntimeApi, 'openResource');
      await user.dblClick(drawn);
      expect(openResource).not.toHaveBeenCalled();
      await user.click(screen.getByRole('radio', { name: 'List' }));
      expect(screen.getByRole('table')).toHaveTextContent(SAID);
    });

    it('is not said by an answer that is not kept current', async () => {
      await say(answer(named('www', 'gone-lb')), stateOf({ freshness: 'stale' }));
      expect(within(graph()).queryByText('gone-lb')).toBeNull();
    });

    it('is not said by the host of a build that follows no keys', async () => {
      const { unanswered: _, ...plain } = named('www', 'gone-lb');
      await say(neighbourhood([ZONE, plain], [link(0, 1, 'owns')]));
      expect(within(graph()).queryByText('gone-lb')).toBeNull();
    });
  });

  it('draws no frame of a scope: a card is of a resource that the walk reached, and of nothing else', async () => {
    const east = [['region', 'east']] as const;
    await open(
      neighbourhood(
        [ZONE, node('gadgets', 'www', 1, 'live', east), node('gadgets', 'api', 1, 'live', east)],
        [link(0, 1, 'owns'), link(0, 2, 'owns')],
      ),
    );
    expect(graph().querySelector('[data-ov-group-id]')).toBeNull();
    expect(card(/^www, Gadget · east,/)).toBeInTheDocument();
    expect(graph()).toHaveAccessibleName(/3 resources and 2 relationships/);
  });

  it('is a card of the kind alone for a resource the person may not read', async () => {
    await open(neighbourhood([ZONE, stubNode('acme', 'gadgets', 1)], [link(0, 1, 'uses')]));
    expect(card(/^Gadget, Gadget, Not readable$/)).toBeInTheDocument();
  });

  it('names a selected card in a row over the drawing, and opens it on a second press', async () => {
    const opened = vi.fn<Parameters<typeof RuntimeApi.provideResourceOpener>[0]>(() => 'opened');
    const withdraw = RuntimeApi.provideResourceOpener(opened);
    const { user } = await open(TOPOLOGY);
    act(() => {
      graph().focus();
    });
    await user.keyboard('{ArrowRight}{Enter}');
    const selected = screen.getByRole('list', { name: 'Selected resource' });
    const name = /www|api/.exec(selected.textContent)?.[0];
    expect(name).toBeDefined();
    expect(opened).not.toHaveBeenCalled();
    act(() => {
      graph().focus();
    });
    await user.keyboard('{Enter}');
    expect(opened).toHaveBeenCalledOnce();
    expect(opened.mock.calls[0]?.[0]).toMatchObject({
      plugin: 'acme',
      connection: 'north',
      reference: { address: { id: name } },
    });
    withdraw();
  });

  it('offers the Graph page for the object where the page may show it, and says why it was refused', async () => {
    const show = vi.fn(() => ({ ok: false, reason: 'Too many tabs.' }) as const);
    const { user } = await open(TOPOLOGY, { show });
    await user.click(screen.getByRole('button', { name: 'Open in Graph' }));
    expect(show).toHaveBeenCalledExactlyOnceWith(REQUEST.reference);
    expect(screen.getByRole('alert')).toHaveTextContent('Too many tabs.');
    cleanup();

    await open(TOPOLOGY);
    expect(screen.queryByRole('button', { name: 'Open in Graph' })).toBeNull();
  });
});

describe('what is said', () => {
  const empty = { title: 'No records', hint: 'Create one.' };

  it('is that it is read, until the first answer', async () => {
    await open(undefined, {
      state: stateOf({ phase: 'loading', freshness: 'stale', coverage: 'unknown' }),
    });
    expect(
      screen.getByRole('status', { name: 'Loading the graph of example.test' }),
    ).toBeInTheDocument();
  });

  it('is the words of the plugin where nothing is related, and the host’s own where it gives none', async () => {
    await open(neighbourhood([ZONE]), { asked: { empty } });
    expect(screen.getByText('No records')).toBeInTheDocument();
    expect(screen.getByText('Create one.')).toBeInTheDocument();
    cleanup();

    await open(neighbourhood([ZONE]));
    expect(screen.getByText('Nothing related')).toBeInTheDocument();
  });

  it('is never the words of the plugin where something was not read: that is said in words, with the kinds that were not read', async () => {
    await open(
      neighbourhood([ZONE], [], {
        unread: [{ connection: 'north', type: 'gadgets', reason: 'refused' }],
      }),
      { asked: { empty } },
    );
    expect(screen.queryByText('No records')).toBeNull();
    expect(screen.getByText('Not everything could be read')).toBeInTheDocument();
    expect(screen.getByRole('list', { name: 'Not read' })).toHaveTextContent('Gadget');
    expect(screen.getByRole('img', { name: 'Refused' })).toBeInTheDocument();
  });

  it('is that an object which no list has had yet is not listed, and Retry has its kind listed and then reads', async () => {
    const { double, user, refreshLinks } = await open(neighbourhood([], []));
    expect(screen.getByText('Not listed yet')).toBeInTheDocument();
    expect(screen.queryByText('Couldn’t read the graph')).toBeNull();

    await user.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => {
      expect(refreshLinks).toHaveBeenCalled();
    });
    expect(refreshLinks).toHaveBeenCalledExactlyOnceWith({
      pluginID: 'acme',
      route: { connection: 'north' },
      types: ['widgets'],
    });
    await waitFor(() => {
      expect(double.refreshed()).toBeGreaterThan(0);
    });
  });

  it.each([
    ['scheduled', /^Lists again at/],
    ['started', 'It is being listed now.'],
    ['joined', 'It is being listed now.'],
    ['none', /^There was nothing to list/],
  ] as const)(
    'says what came of the Retry of an object that is not listed: %s',
    async (outcome, said) => {
      vi.useFakeTimers({ toFake: ['Date'], now: 1_700_000_000_000 });
      const { user } = await open(neighbourhood([], []), {
        relist: { outcome, retryAt: outcome === 'scheduled' ? '1700000020000000' : '' },
      });
      await user.click(screen.getByRole('button', { name: 'Retry' }));
      expect(await screen.findByText(said)).toBeInTheDocument();
      expect(screen.getByText('Not listed yet')).toBeInTheDocument();
    },
  );

  it.each(['not-found', 'replaced'] as const)(
    'is not that an object is gone which the page has just read: %s',
    async (phase) => {
      const { double } = await open(undefined, { state: stateOf({ phase }), present: true });
      expect(screen.getByText('Not listed yet')).toBeInTheDocument();
      expect(screen.queryByText('This resource is gone')).toBeNull();
      expect(double.asked).not.toHaveLength(0);
      cleanup();

      await open(undefined, { state: stateOf({ phase: 'replaced' }), present: false });
      expect(screen.getByText('This resource is gone')).toBeInTheDocument();
    },
  );

  it.each<readonly [string, Partial<GraphCoverage>]>([
    ['a reference that matched nothing', { dangling: [{ kind: 'k', rule: 'r', count: 1 }] }],
    ...(['unread', 'overCap', 'tooLong', 'withheld'] as const).map(
      (reason) =>
        [
          `keys left out: ${reason}`,
          { keysLeft: [{ plugin: 'acme', connection: 'north', kind: 'k', reason, count: 1 }] },
        ] as const,
    ),
  ])(
    'is not the words of the plugin for an object that stands alone with %s',
    async (_, coverage) => {
      await open(neighbourhood([ZONE], [], coverage), {
        asked: { empty: { title: 'No records', hint: undefined } },
      });
      expect(screen.queryByText('No records')).toBeNull();
      expect(screen.queryByRole('group', { name: /^Graph, / })).toBeNull();
      expect(
        screen.getByText(/^(Refers to something not found|Not everything could be read)$/),
      ).toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument();
    },
  );

  it('is that nothing is recorded yet for an object that stands alone while a kind is being listed, and Retry has the kinds it reaches listed', async () => {
    const { user, refreshLinks } = await open(
      neighbourhood([ZONE], [], {
        indexing: ['widgets', 'gadgets', 'queues'].map((type) => ({
          plugin: 'acme',
          connection: 'north',
          type,
          state: 'listing' as const,
          polled: true,
        })),
        unobserved: [{ type: 'gadgets', scope: '' }],
        unobservedTotal: 1,
      }),
    );
    expect(screen.getByText('Nothing recorded yet')).toBeInTheDocument();
    expect(screen.queryByRole('group', { name: /^Graph, / })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => {
      expect(refreshLinks).toHaveBeenCalled();
    });
    expect(refreshLinks).toHaveBeenCalledExactlyOnceWith({
      pluginID: 'acme',
      route: { connection: 'north' },
      types: ['widgets', 'gadgets'],
    });
  });

  it('is that it shows now only where all of it was read from the connection', async () => {
    await open(TOPOLOGY);
    expect(graph()).not.toHaveAccessibleName(/Showing now/);
    cleanup();
    await open({
      ...TOPOLOGY,
      edges: TOPOLOGY.edges.map((edge) => ({ ...edge, origin: 'live' as const })),
    });
    expect(graph()).toHaveAccessibleName(/Showing now/);
  });

  it('is the words of the plugin where the only key left out is one that names nothing', async () => {
    await open(
      neighbourhood([ZONE], [], {
        keysLeft: [
          { plugin: 'acme', connection: 'north', kind: 'k', reason: 'unresolved', count: 1 },
        ],
      }),
      { asked: { empty: { title: 'No records', hint: undefined } } },
    );
    expect(screen.getByText('No records')).toBeInTheDocument();
  });

  it('is why a read failed, with a Retry only where asking again can help', async () => {
    const failed = (code: string, phase: 'failed' | 'denied') => {
      const error: NonNullable<DataState['error']> = {
        code,
        class: phase === 'denied' ? 'denied' : 'offline',
        message: 'The host said so.',
      };
      return stateOf({ phase, error });
    };

    const { double, user } = await open(undefined, { state: failed('TIMEOUT', 'failed') });
    expect(screen.getByText('Couldn’t read the graph')).toBeInTheDocument();
    expect(screen.getByText(/The host said so\..*TIMEOUT/)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(double.refreshed()).toBe(1);
    cleanup();

    await open(undefined, { state: failed('FORBIDDEN', 'denied') });
    expect(screen.getByText(/The host said so\..*FORBIDDEN/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
  });

  it('is, in words, that links are not all known or are as of a time', async () => {
    const indexing = (state: GraphIndexing['state']): Pick<GraphCoverage, 'indexing'> => ({
      indexing: [{ plugin: 'acme', connection: 'north', type: 'gadgets', state, polled: true }],
    });
    await open({ ...TOPOLOGY, coverage: { ...TOPOLOGY.coverage, ...indexing('listing') } });
    expect(screen.getByText('Links incomplete')).toBeInTheDocument();
    cleanup();

    await open({ ...TOPOLOGY, coverage: { ...TOPOLOGY.coverage, ...indexing('indexed') } });
    expect(screen.getByText('Links as of')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Refresh links' })).toBeInTheDocument();
  });

  it('is the time of the list, once, for kinds that nothing keeps current: they are drawn as they are and are not said to be unread', async () => {
    await open({
      ...TOPOLOGY,
      coverage: {
        ...TOPOLOGY.coverage,
        partial: true,
        unobserved: [{ type: 'gadgets', scope: '' }],
        unobservedTotal: 1,
        indexing: [
          {
            plugin: 'acme',
            connection: 'north',
            type: 'gadgets',
            state: 'indexed',
            polled: true,
            listedAt: '1700000000000000',
          },
        ],
      },
    });
    expect(screen.getAllByText('As of')).toHaveLength(1);
    expect(screen.queryByText('Links as of')).toBeNull();
    expect(screen.queryByRole('list', { name: 'Not read' })).toBeNull();
    expect(graph().querySelectorAll('[data-ov-state="last-seen"]')).toHaveLength(0);
  });

  it('is that a limit cut it, and how many of each kind are not shown, of the ways that were walked', async () => {
    const count = (n: number) => ({ n, atLeast: false });
    await open({
      ...TOPOLOGY,
      truncation: { truncated: true, causes: ['nodes', 'depth'] },
      counts: {
        total: count(60),
        byRelationship: [
          {
            relationship: 'owns',
            sense: 'forward',
            direction: 'down',
            type: 'gadgets',
            count: count(52),
          },
          {
            relationship: 'uses',
            sense: 'forward',
            direction: 'up',
            type: 'sprockets',
            count: count(8),
          },
        ],
      },
    });
    expect(screen.getByText('Node limit: 5+')).toBeInTheDocument();
    expect(screen.getByText('More beyond')).toBeInTheDocument();
    const left = screen.getByRole('list', { name: 'Not all shown' });
    expect(within(left).getAllByRole('listitem')).toHaveLength(1);
    expect(left).toHaveTextContent('Gadget');
    expect(left).toHaveTextContent('52 in all, 2 shown');
  });

  it('keeps the drawing while the window is out of sight', async () => {
    const { double } = await open(TOPOLOGY);
    act(() => {
      double.sayState(stateOf({ phase: 'loading', freshness: 'paused' }));
    });
    expect(graph()).toBeInTheDocument();
  });
});
