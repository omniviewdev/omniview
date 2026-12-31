import { LinkProvider, type LinkHandler, type ResourceLinkHandler } from '@omniviewdev/kit';
import type * as RuntimeApi from '@omniviewdev/runtime/api';
import type {
  GraphEdge,
  GraphIndexing,
  GraphNeighbourhood,
  GraphNode,
  GraphVia,
} from '@omniviewdev/runtime/models';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { neighbourhood, node } from '../../../graph/testing';
import type { KindNames } from './model';
import { createRefreshes } from './refreshes';
import { RelationshipsSection } from './RelationshipsSection';
import {
  createBindingDouble,
  createPortDouble,
  link,
  REQUEST,
  type PortOptions,
  type Relist,
  type RelistAnswer,
} from './testing';

// The Relationships section over the links that keys make, as a person meets it: how a row matched and why, the links that only evidence makes, what the caller may not read, and what the host's index of keys says of the connections the links come from. Invented
// resources and an invented kind of key (`acme.serial`); `useGraphBinding` is a double that says what each test says. The words are the Graph page's: `Sure`, `Probable`, `Not readable`, `Links incomplete`.

const hub = vi.hoisted(() => ({ use: undefined as unknown as (binding: unknown) => unknown }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof RuntimeApi>()),
  useGraphBinding: (binding: unknown) => hub.use(binding),
}));

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

const alpha = node('widgets', 'alpha', 0);
const gadget = node('gadgets', 'g', 1);

/** A resource of another plugin and connection: the page is `acme`'s, this is `cloud`'s. */
const abroad = (type: string, id: string): GraphNode => {
  const held = node(type, id, 1);
  const { address } = held.resource.reference;
  return {
    ...held,
    resource: {
      ...held.resource,
      pluginID: 'cloud',
      route: { connection: 'c1' },
      reference: { address: { ...address, provider: 'cloud' } },
    },
  };
};

const via = (over: Partial<GraphVia> = {}): GraphVia => ({
  kind: 'acme.serial',
  value: 'S-1',
  rule: 'uses-acme.serial',
  strength: 'strong',
  ...over,
});
const keyed = (target: number, over: Partial<GraphEdge> = {}): GraphEdge =>
  link(0, target, 'uses', { origin: 'keys', via: via(), ...over });
const indexing = (over: Partial<GraphIndexing> = {}): GraphIndexing => ({
  plugin: 'cloud',
  connection: 'c1',
  type: 'groups',
  state: 'indexed',
  ...over,
});
const rowsOf = (list: string): HTMLElement[] =>
  within(screen.getByRole('list', { name: list })).getAllByRole('listitem');
const POLLED = [indexing({ polled: true, listedAt: '1700000000000000' })];
const AS_OF = neighbourhood([alpha, gadget], [keyed(1)], { indexing: POLLED });

/** The window's side of a link: every resource has a page, and what was opened is kept. */
function hostOf() {
  const onOpen = vi.fn<ResourceLinkHandler['onOpen']>();
  const links: LinkHandler = {
    hrefOf: () => '#',
    onOpen: () => undefined,
    resources: {
      hrefOf: ({ plugin, connection, reference: { address } }) =>
        `#/${plugin}/${connection}/${address.id}`,
      onOpen,
    },
  };
  return { links, onOpen };
}

type Options = PortOptions;

/** Draws the section over a binding that says `answer`, once what it asks at once has answered. */
async function open(answer: GraphNeighbourhood, options: Options = {}) {
  const binding = createBindingDouble(answer);
  hub.use = binding.use as (use: unknown) => unknown;
  const double = createPortDouble(options);
  const host = hostOf();
  const refreshes = createRefreshes();
  await act(async () => {
    render(
      <LinkProvider handler={host.links}>
        <RelationshipsSection port={double.port} request={REQUEST} refreshes={refreshes} />
      </LinkProvider>,
    );
  });

  return { refreshes, ...double, ...host, binding, user: userEvent.setup() };
}

describe('how a row matched', () => {
  it("opens why two resources are linked, in the Graph page's words: the key that joined them, its value, the reason, the rule and how sure the link is", async () => {
    await open(neighbourhood([alpha, gadget], [keyed(1, { from: '1700000000000000' })]));

    const [row] = rowsOf('Uses');
    fireEvent.click(within(row).getByRole('button', { name: 'Why linked: acme.serial' }));

    // The panel is in the top layer through the popover API, which the test engine does not draw, so it has no accessible name here: it is found as it is, open, by its label.
    const why = screen.getByRole('dialog', { hidden: true });
    expect(why).toHaveAttribute('aria-label', 'Why linked: acme.serial');
    expect(within(why).getByText('Joined by')).toBeInTheDocument();
    expect(within(why).getByText('acme.serial')).toBeInTheDocument();
    expect(within(why).getByText('S-1')).toBeInTheDocument();
    expect(within(why).getByText('Reason')).toBeInTheDocument();
    expect(within(why).getByText('Joined by keys')).toBeInTheDocument();
    expect(within(why).getByText('uses-acme.serial')).toBeInTheDocument();
    expect(within(why).getByText('Sure')).toBeInTheDocument();
    expect(within(why).queryByText(/not proof/u)).toBeNull();
    expect(screen.queryByRole('img', { name: 'Probable' })).toBeNull();
  });

  it('names the trigger of the popover by the text it draws and by its key, so that two rows are not named alike', async () => {
    await open(
      neighbourhood(
        [alpha, gadget, node('gadgets', 'h', 1)],
        [keyed(1), keyed(2, { via: via({ kind: 'acme.tag', rule: 'uses-acme.tag' }) })],
      ),
    );

    const [first, second] = rowsOf('Uses');
    expect(
      within(first).getByRole('button', { name: 'Why linked: acme.serial' }),
    ).toHaveTextContent('acme.serial');
    expect(within(second).getByRole('button', { name: 'Why linked: acme.tag' })).toHaveTextContent(
      'acme.tag',
    );
  });

  it('says in the open that a probable link is a suggestion and no proof', async () => {
    await open(
      neighbourhood(
        [alpha, gadget],
        [keyed(1, { via: via({ strength: 'weak', rule: 'uses-acme.shared' }) })],
      ),
    );

    fireEvent.click(
      within(rowsOf('Uses')[0]).getByRole('button', { name: 'Why linked: acme.serial' }),
    );

    const why = screen.getByRole('dialog', { hidden: true });
    expect(
      within(why).getByText('Probable: a shared value suggests it; not proof'),
    ).toBeInTheDocument();
  });

  it('says the second key of a rule of a pair, and the keys of a row that two rules joined', async () => {
    await open(
      neighbourhood(
        [alpha, gadget],
        [
          keyed(1, { via: via({ with: { kind: 'acme.origin', value: 'O-9' } }) }),
          keyed(1, { via: via({ kind: 'acme.tag', value: 'T-1', rule: 'uses-acme.tag' }) }),
        ],
      ),
    );

    const [row] = rowsOf('Uses');
    const trigger = within(row).getByRole('button', { name: 'Why linked: acme.serial' });
    expect(trigger).toHaveTextContent('+1');
    fireEvent.click(trigger);

    const why = screen.getByRole('dialog', { hidden: true });
    expect(within(why).getByText('acme.origin · O-9')).toBeInTheDocument();
    expect(within(why).getByText('T-1')).toBeInTheDocument();
  });

  it('marks a link that only evidence makes as probable, and no row that an identity proves', async () => {
    const other = node('gadgets', 'h', 1);
    await open(
      neighbourhood(
        [alpha, gadget, other],
        [keyed(1, { via: via({ strength: 'weak', rule: 'uses-acme.shared' }) }), keyed(2)],
      ),
    );

    const [first, second] = rowsOf('Uses');
    expect(within(first).getByRole('img', { name: 'Probable' })).toBeInTheDocument();
    expect(within(second).queryByRole('img', { name: 'Probable' })).toBeNull();
  });

  it('says a conflict between the resources that are one thing', async () => {
    await open(neighbourhood([alpha, gadget], [keyed(1, { conflict: true })]));

    expect(within(rowsOf('Uses')[0]).getByRole('img', { name: 'Conflict' })).toBeInTheDocument();
  });

  it("opens a resource of another plugin under that plugin and its connection, not the page's", async () => {
    const double = await open(neighbourhood([alpha, abroad('balancers', 'lb-1')], [keyed(1)]));

    await double.user.click(within(rowsOf('Uses')[0]).getByRole('link', { name: /lb-1/u }));

    expect(double.onOpen).toHaveBeenCalledTimes(1);
    expect(double.onOpen.mock.calls[0]?.[0]).toMatchObject({
      plugin: 'cloud',
      connection: 'c1',
      reference: { address: { type: 'balancers', id: 'lb-1' } },
    });
  });

  it("names a resource of another plugin from that plugin's catalog, asked once for it, and not from the page's plugin's", async () => {
    const double = await open(
      neighbourhood(
        [alpha, abroad('gadgets', 'g-far'), abroad('gadgets', 'g-near')],
        [keyed(1), keyed(2)],
      ),
      { kinds: { cloud: new Map([['gadgets', 'Cloud gadget']]) } },
    );

    expect(
      within(rowsOf('Uses')[0]).getByRole('link', { name: 'Cloud gadget g-far' }),
    ).toBeInTheDocument();
    expect(double.namedBy.filter(({ plugin }) => plugin === 'cloud')).toEqual([
      { plugin: 'cloud', connection: 'c1' },
    ]);
  });

  it('draws at once with the tokens while a catalog of another plugin is slow, and names the rows as it arrives', async () => {
    const slow = Promise.withResolvers<KindNames>();
    await open(neighbourhood([alpha, abroad('gadgets', 'g-far')], [keyed(1)]), {
      kinds: { cloud: slow.promise },
    });

    expect(
      within(rowsOf('Uses')[0]).getByRole('link', { name: 'gadgets g-far' }),
    ).toBeInTheDocument();
    await act(async () => {
      slow.resolve(new Map([['gadgets', 'Cloud gadget']]));
    });

    expect(
      within(rowsOf('Uses')[0]).getByRole('link', { name: 'Cloud gadget g-far' }),
    ).toBeInTheDocument();
  });

  it('names a row by the catalog of its own connection: one whose catalog was refused says the token, and takes no label from another connection of the plugin', async () => {
    const north = abroad('gadgets', 'north-gadget');
    const south = {
      ...abroad('gadgets', 'south-gadget'),
      resource: { ...abroad('gadgets', 'south-gadget').resource, route: { connection: 'c2' } },
    };
    await open(neighbourhood([alpha, north, south], [keyed(1), keyed(2)]), {
      kinds: {
        'cloud/c1': new Map([['gadgets', 'North gadget']]),
        'cloud/c2': new Error('refused'),
      },
    });

    const [first, second] = rowsOf('Uses');
    expect(within(first).getByRole('link', { name: 'gadgets south-gadget' })).toBeInTheDocument();
    expect(
      within(second).getByRole('link', { name: 'North gadget north-gadget' }),
    ).toBeInTheDocument();
  });

  it('names a resource of another plugin by its own token while that plugin has no catalog to give', async () => {
    await open(neighbourhood([alpha, abroad('gadgets', 'g-far')], [keyed(1)]), {
      kinds: { cloud: new Map() },
    });

    expect(
      within(rowsOf('Uses')[0]).getByRole('link', { name: 'gadgets g-far' }),
    ).toBeInTheDocument();
  });

  it('draws a declared relationship exactly as before: no key mark, no probable mark', async () => {
    await open(neighbourhood([alpha, gadget], [link(0, 1, 'uses')]));

    const [row] = rowsOf('Uses');
    expect(within(row).queryByRole('button', { name: /Why linked/u })).toBeNull();
    expect(within(row).queryByRole('img', { name: 'Probable' })).toBeNull();
    expect(screen.queryByRole('img', { name: 'Links incomplete' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Refresh links' })).toBeNull();
  });
});

describe('what the caller may not read', () => {
  /** What the hub sends of a resource the caller may not read: the plugin and the kind. The node holds a resource of a name that must never be drawn. */
  const hidden: GraphNode = {
    ...node('gadgets', 'secret-name', 1),
    stub: { plugin: 'cloud', type: 'balancers' },
  };

  it('says it by its kind alone, with nothing of what it is and nothing to open', async () => {
    const { user, onOpen } = await open(
      neighbourhood([alpha, hidden], [keyed(1, { sense: 'symmetric', via: via({ value: '' }) })]),
    );

    const [row] = rowsOf('Not readable');
    expect(row).toHaveTextContent('balancers');
    expect(within(row).getByRole('img', { name: 'Not readable' })).toBeInTheDocument();
    expect(within(row).queryByRole('link')).toBeNull();
    expect(screen.queryByRole('list', { name: 'Uses' })).toBeNull();
    await user.click(row);
    expect(onOpen).not.toHaveBeenCalled();
  });

  it('puts none of what the node holds, nor the link that reaches it, in the page or in a name a screen reader says', async () => {
    await open(
      neighbourhood(
        [alpha, hidden],
        [keyed(1, { sense: 'symmetric', via: via({ value: 'S-1' }) })],
      ),
    );

    const everyName = [...document.body.querySelectorAll('[aria-label],[title],[data-testid],[id]')]
      .map((one) => [one.getAttribute('aria-label'), one.getAttribute('title'), one.id].join(' '))
      .join(' ');
    expect(document.body.innerHTML).not.toMatch(/secret-name|S-1|acme\.serial/u);
    expect(everyName).not.toMatch(/secret-name|S-1/u);
    expect(screen.queryByRole('button', { name: /Why linked/u })).toBeNull();
  });

  it('is one row for each stub the hub returns, which is one for each rule that reaches it, and says no number of what stands behind them', async () => {
    await open(
      neighbourhood(
        [alpha, hidden, { ...hidden }],
        [
          keyed(1, { sense: 'symmetric', via: via({ value: '', rule: 'one' }) }),
          keyed(2, { sense: 'symmetric', via: via({ value: '', rule: 'two' }) }),
        ],
      ),
    );

    expect(rowsOf('Not readable')).toHaveLength(2);
    const block = screen.getByRole('region', { name: 'Not readable' });
    expect(within(block).queryByText(/^\d+\+?$/u)).toBeNull();
  });
});

describe('what the index of keys says', () => {
  it('says that the links are incomplete while a connection is being indexed, in place of showing none', async () => {
    await open(neighbourhood([alpha], [], { indexing: [indexing({ state: 'cold' })] }));

    expect(screen.getByRole('heading', { level: 2, name: 'Relationships' })).toBeInTheDocument();
    expect(screen.getByRole('img', { name: 'Links incomplete' })).toBeInTheDocument();
    expect(screen.queryByRole('list')).toBeNull();
  });

  it('says that a count is at least what is listed while a connection is not all listed', async () => {
    await open(
      neighbourhood([alpha, gadget], [keyed(1)], { indexing: [indexing({ state: 'listing' })] }),
    );

    expect(screen.queryByText('1')).toBeNull();
    expect(
      within(screen.getByRole('region', { name: 'Uses' })).getByText('1+'),
    ).toBeInTheDocument();
  });

  it('says a connection with no source of updates is as of its last list, and lists it again when the person asks, once for each ask', async () => {
    const double = await open(AS_OF);

    expect(screen.getByRole('img', { name: 'Links as of' })).toBeInTheDocument();
    await double.user.click(screen.getByRole('button', { name: 'Refresh links' }));

    expect(double.relisted).toEqual([{ plugin: 'cloud', connection: 'c1' }]);
    expect(screen.queryByText('Lists again at')).toBeNull();
    expect(screen.queryByRole('img', { name: 'Refresh failed' })).toBeNull();
  });

  it('offers no refresh for a connection whose types are kept current by their own updates', async () => {
    await open(neighbourhood([alpha], [], { indexing: [indexing({ state: 'listing' })] }));

    expect(screen.queryByRole('button', { name: 'Refresh links' })).toBeNull();
  });

  it('says when the references that matched nothing are, even when nothing else is to be said, and names none', async () => {
    await open(
      neighbourhood([alpha], [], {
        dangling: [{ kind: 'acme.serial', rule: 'dangling-rule', count: 3 }],
      }),
    );

    expect(screen.getByRole('img', { name: 'Points elsewhere: 3' })).toBeInTheDocument();
    expect(document.body.innerHTML).not.toMatch(/dangling-rule|acme\.serial/u);
  });
});

describe('the ask to list a connection again', () => {
  /** The page's connection lists by asking five kinds: the page's own, the one drawn, one that the read depends on, and two that nothing here reaches. A sixth has updates of its own. */
  const MINE = neighbourhood([alpha, gadget], [keyed(1)], {
    indexing: [
      ...['widgets', 'gadgets', 'records', 'buckets', 'queues'].map((type) =>
        indexing({ plugin: 'acme', connection: 'north', type, polled: true }),
      ),
      indexing({ plugin: 'acme', connection: 'north', type: 'streams', state: 'listing' }),
    ],
    unobserved: [{ type: 'records', scope: '' }],
    unobservedTotal: 1,
  });

  it('is not made by the page’s Refresh where nothing that the answer reaches is listed by asking', async () => {
    const double = await open(
      neighbourhood([alpha, gadget], [keyed(1)], {
        indexing: [indexing({ plugin: 'acme', connection: 'north', type: 'queues', polled: true })],
      }),
    );
    await act(async () => {
      double.refreshes.press();
      double.refreshes.ask();
    });
    expect(double.relisted).toEqual([]);
  });

  it('is made of the kinds that the answer reaches in the page’s own connection when the person presses Refresh, and not when the page reads again by itself', async () => {
    const double = await open(MINE);
    await act(async () => {
      double.refreshes.ask();
    });
    expect(double.relisted).toEqual([]);

    await act(async () => {
      double.refreshes.press();
      double.refreshes.ask();
    });
    expect(double.relisted).toEqual([
      { plugin: 'acme', connection: 'north', types: ['widgets', 'gadgets', 'records'] },
    ]);
    expect(double.binding.refreshed()).toBe(2);
  });

  it('says it of the read that went with the Refresh, also when that read answers after the host did', async () => {
    vi.useFakeTimers({ toFake: ['Date'], now: 1_700_000_000_000 });
    const double = await open(MINE, { relist: () => SCHEDULED() });
    const answer = double.binding.holdRefresh();
    await act(async () => {
      double.refreshes.ask();
      double.refreshes.press();
    });
    await act(async () => {
      double.binding.say(
        neighbourhood([alpha, gadget, node('gadgets', 'h', 1)], [keyed(1), keyed(2)], {
          indexing: MINE.coverage.indexing,
        }),
      );
      answer();
    });
    expect(screen.getByRole('img', { name: 'Lists again at' })).toBeInTheDocument();
  });

  it('says when it lists again after the page’s Refresh as after its own button, and is no failure', async () => {
    vi.useFakeTimers({ toFake: ['Date'], now: 1_700_000_000_000 });
    const mine = [
      indexing({
        plugin: 'acme',
        connection: 'north',
        type: 'gadgets',
        polled: true,
        listedAt: '1700000000000000',
      }),
    ];
    const double = await open(neighbourhood([alpha, gadget], [keyed(1)], { indexing: mine }), {
      relist: () => SCHEDULED(),
    });
    await act(async () => {
      double.refreshes.press();
    });
    expect(screen.getByRole('img', { name: 'Lists again at' })).toBeInTheDocument();
    expect(screen.queryByRole('img', { name: 'Refresh failed' })).toBeNull();
  });

  const SCHEDULED = (_plugin?: string, _connection?: string): RelistAnswer => ({
    outcome: 'scheduled',
    retryAt: '1700000600000000',
  });

  it('is made once while it is under way: a press while it is busy asks nothing', async () => {
    const answer = Promise.withResolvers<{ outcome: 'started' }>();
    const double = await open(AS_OF, { relist: async () => answer.promise });

    await double.user.click(screen.getByRole('button', { name: 'Refresh links' }));
    await double.user.click(screen.getByRole('button', { name: 'Refresh links' }));
    await double.user.click(screen.getByRole('button', { name: 'Refresh links' }));
    expect(double.relisted).toHaveLength(1);

    await act(async () => {
      answer.resolve({ outcome: 'started' });
    });
    await double.user.click(screen.getByRole('button', { name: 'Refresh links' }));
    expect(double.relisted).toHaveLength(2);
  });

  it('says when the connection lists what was asked, and hands the host each later press, which it adds to that', async () => {
    vi.useFakeTimers({ toFake: ['Date'], now: 1_700_000_000_000 });
    const double = await open(AS_OF, { relist: SCHEDULED });
    const press = async (): Promise<void> => {
      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Refresh links' }));
      });
    };

    await press();
    expect(double.relisted).toHaveLength(1);
    expect(screen.getByRole('img', { name: 'Lists again at' })).toBeInTheDocument();
    expect(document.querySelector('[data-relist="scheduled"]')?.textContent).toMatch(
      /\d{4}-\d\d-\d\d \d\d:\d\d:\d\d$/u,
    );

    await press();
    expect(double.relisted).toHaveLength(2);
    expect(screen.getByRole('img', { name: 'Lists again at' })).toBeInTheDocument();
  });

  it('forgets the time when the next answer comes', async () => {
    vi.useFakeTimers({ toFake: ['Date'], now: 1_700_000_000_000 });
    const double = await open(AS_OF, { relist: SCHEDULED });
    await double.user.click(screen.getByRole('button', { name: 'Refresh links' }));
    expect(screen.getByRole('img', { name: 'Lists again at' })).toBeInTheDocument();

    await act(async () => {
      double.binding.say(
        neighbourhood([alpha, gadget, node('gadgets', 'h', 1)], [keyed(1), keyed(2)], {
          indexing: POLLED,
        }),
      );
    });

    expect(screen.queryByRole('img', { name: 'Lists again at' })).toBeNull();
  });

  it('says what a connection answered as it answers: a time is not held back for the slowest of the calls', async () => {
    vi.useFakeTimers({ toFake: ['Date'], now: 1_700_000_000_000 });
    const slow = Promise.withResolvers<{ outcome: 'started' }>();
    const two = neighbourhood([alpha, gadget], [keyed(1)], {
      indexing: [
        indexing({ polled: true, listedAt: '1700000000000000' }),
        indexing({ plugin: 'other', connection: 'c2', polled: true, listedAt: '1700000000000000' }),
      ],
    });
    const double = await open(two, {
      relist: (plugin, connection): RelistAnswer | PromiseLike<RelistAnswer> =>
        plugin === 'cloud' ? SCHEDULED(plugin, connection) : slow.promise,
    });

    await double.user.click(screen.getByRole('button', { name: 'Refresh links' }));

    expect(screen.getByRole('img', { name: 'Lists again at' })).toBeInTheDocument();
    await act(async () => {
      slow.resolve({ outcome: 'started' });
    });
  });

  it('does not bring back a time that the next answer cleared, nor show one for a connection that is no longer there', async () => {
    vi.useFakeTimers({ toFake: ['Date'], now: 1_700_000_000_000 });
    const both = neighbourhood([alpha, gadget], [keyed(1)], {
      indexing: [
        indexing({ polled: true, listedAt: '1700000000000000' }),
        indexing({ plugin: 'other', connection: 'c2', polled: true, listedAt: '1700000000000000' }),
      ],
    });
    const double = await open(both, {
      relist: (plugin, connection) => (plugin === 'cloud' ? SCHEDULED(plugin, connection) : {}),
    });
    await double.user.click(screen.getByRole('button', { name: 'Refresh links' }));
    expect(screen.getByRole('img', { name: 'Lists again at' })).toBeInTheDocument();

    // The next answer clears it, and the connection that was asked is not in it any more.
    await act(async () => {
      double.binding.say(
        neighbourhood([alpha, gadget, node('gadgets', 'h', 1)], [keyed(1), keyed(2)], {
          indexing: [
            indexing({
              plugin: 'other',
              connection: 'c2',
              polled: true,
              listedAt: '1700000000000000',
            }),
          ],
        }),
      );
    });
    await double.user.click(screen.getByRole('button', { name: 'Refresh links' }));

    expect(double.relisted.filter(({ plugin }) => plugin === 'other')).toHaveLength(2);
    expect(screen.queryByRole('img', { name: 'Lists again at' })).toBeNull();
  });

  it('keeps what each connection answered when another failed: a time is not lost with a failure', async () => {
    vi.useFakeTimers({ toFake: ['Date'], now: 1_700_000_000_000 });
    const two = neighbourhood([alpha, gadget], [keyed(1)], {
      indexing: [
        indexing({ polled: true, listedAt: '1700000000000000' }),
        indexing({ plugin: 'other', connection: 'c2', polled: true, listedAt: '1700000000000000' }),
      ],
    });
    const double = await open(two, {
      relist: (plugin) =>
        plugin === 'cloud' ? SCHEDULED('cloud', 'c1') : new Error('The call failed.'),
    });

    await double.user.click(screen.getByRole('button', { name: 'Refresh links' }));

    expect(double.relisted).toHaveLength(2);
    expect(screen.getByRole('img', { name: 'Lists again at' })).toBeInTheDocument();
    expect(screen.getByRole('img', { name: 'Refresh failed' })).toBeInTheDocument();
  });

  it('says that a call failed, and is asked again by the next press', async () => {
    let fails = true;
    const double = await open(AS_OF, {
      relist: () => (fails ? new Error('The call failed.') : {}),
    });

    await double.user.click(screen.getByRole('button', { name: 'Refresh links' }));
    expect(screen.getByRole('img', { name: 'Refresh failed' })).toBeInTheDocument();

    fails = false;
    await double.user.click(screen.getByRole('button', { name: 'Refresh links' }));
    expect(screen.queryByRole('img', { name: 'Refresh failed' })).toBeNull();
    expect(double.relisted).toHaveLength(2);
  });
});

describe('the links that only evidence makes', () => {
  it('are read only when the person turned them on, and read again when they change it', async () => {
    const double = await open(neighbourhood([alpha, gadget], [keyed(1)]));
    expect(double.linksBound).toEqual(['strong']);

    await act(async () => {
      double.turnWeak(true);
    });
    expect(double.linksBound).toEqual(['strong', 'all']);

    await act(async () => {
      double.turnWeak(false);
    });
    expect(double.linksBound).toEqual(['strong', 'all', 'strong']);
  });

  it('leave the section live while they are on: the hub tells a change that only they make', async () => {
    const live = neighbourhood([alpha, gadget], [keyed(1, { origin: 'live' })]);
    const double = await open(live);

    await act(async () => {
      double.turnWeak(true);
    });

    expect(screen.getByRole('img', { name: 'Live' })).toBeInTheDocument();
    expect(screen.queryByRole('img', { name: 'Probable as read' })).toBeNull();
  });

  it('are gone at once when the person turns them off: the answer that held them is not drawn while the strong links are read', async () => {
    const double = await open(
      neighbourhood(
        [alpha, gadget],
        [keyed(1, { via: via({ strength: 'weak', rule: 'uses-acme.shared' }) })],
      ),
    );
    await act(async () => {
      double.turnWeak(true);
    });
    expect(within(rowsOf('Uses')[0]).getByRole('img', { name: 'Probable' })).toBeInTheDocument();

    const release = double.holdBinding();
    await act(async () => {
      double.turnWeak(false);
    });

    expect(screen.queryByRole('list', { name: 'Uses' })).toBeNull();
    expect(screen.queryByRole('img', { name: 'Probable' })).toBeNull();

    await act(async () => {
      release();
    });
    await act(async () => {
      double.binding.say(neighbourhood([alpha, gadget], [keyed(1)]));
    });
    expect(within(rowsOf('Uses')[0]).queryByRole('img', { name: 'Probable' })).toBeNull();
  });
});
