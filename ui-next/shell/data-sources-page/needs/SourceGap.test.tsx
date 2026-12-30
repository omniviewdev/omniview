// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { connection, fakeConnections } from '../../credentials-page/testing';
import type { TabsStore } from '../../../shell';
import { takeAsk } from './ask';
import { NATIVE, source, TYPED, world, type World } from '../testing';
import type { DatasourcesClient, Health, Provider, Target } from '../types';
import { SourceGap } from './SourceGap';

afterEach(() => {
  cleanup();
  takeAsk();
});

const flush = async () => {
  await act(async () => {
    for (let turn = 0; turn < 40; turn += 1) {
      await Promise.resolve();
    }
  });
};

const EAST = connection('beta', 'b-1', 'East');
const ABOUT = { plugin: 'beta', connection: 'b-1' };
const KEPT = source('ds-1', 'Prod metrics');
const BOUND = {
  'beta/b-1': [
    { provider: { pluginId: 'alpha', connection: 'default' }, datasource: 'ds-1', values: [] },
  ],
};

function tabs() {
  const open = vi.fn(() => ({ status: 'done' as const, id: 'new' }));
  const activate = vi.fn(() => ({ status: 'done' as const, id: 'charted' }));
  return {
    open,
    activate,
    strip: {
      open,
      activate,
      getSnapshot: () => ({ order: ['charted'], active: 'charted', tabs: {} }),
      subscribe: () => () => undefined,
    } as unknown as TabsStore,
  };
}

async function gap(
  over: World = {},
  {
    client,
    listed = [EAST],
  }: {
    client?: (made: DatasourcesClient) => DatasourcesClient;
    listed?: Array<ReturnType<typeof connection>>;
  } = {},
) {
  const made = world(over);
  const window = tabs();
  render(
    <SourceGap
      about={ABOUT}
      client={client?.(made.client) ?? made.client}
      connections={fakeConnections(listed).source}
      tabs={window.strip}
      tabId="charted"
      section={SECTION}
      drawn={<div>the chart</div>}
      delays={[0, 0, 0]}
    />,
  );
  return { ...made, window };
}

const busy = () =>
  new Error(
    JSON.stringify({
      type: 'about:blank',
      code: 'UNAVAILABLE',
      title: 'Unavailable',
      status: 503,
      detail: 'Another operation on this connection is running.',
    }),
  );

/** The host's rule: one operation of a connection at a time, a second is answered as busy and nothing is queued. */
function oneOperation(client: DatasourcesClient, asked: string[] = []): DatasourcesClient {
  const running = new Set<string>();
  const one = async <T,>(target: Target, what: string, call: () => Promise<T>): Promise<T> => {
    const key = `${target.plugin}/${target.connection}`;
    asked.push(`${what} ${key}`);
    if (running.has(key)) {
      throw busy();
    }

    running.add(key);
    return new Promise<T>((resolve, reject) => {
      setTimeout(() => {
        running.delete(key);
        call().then(resolve, reject);
      }, 0);
    });
  };

  return {
    ...client,
    settings: async (target) => one(target, 'settings', async () => client.settings(target)),
    list: async (target) => one(target, 'list', async () => client.list(target)),
  };
}

const settle = async () => {
  for (let turn = 0; turn < 8; turn += 1) {
    await flush();
    await act(
      async () =>
        new Promise((resolve) => {
          setTimeout(resolve, 1);
        }),
    );
  }
};

const MANY = [
  EAST,
  ...Array.from({ length: 100 }, (_, at) =>
    connection('beta', `b-${String(at + 2)}`, `Other ${String(at + 2)}`),
  ),
];

/** The card as the page draws it, which the gap stands in place of while it has something to say or does not know yet. */
const asDrawn = () => screen.queryByText('the chart') !== null;
const SECTION = {
  id: 'history',
  kind: 'chart',
  title: 'CPU, last hour',
  series: [],
  needsSource: 'metrics',
} as const;
const health = (over: Partial<Health>): Health => ({
  pluginId: 'alpha',
  connection: 'default',
  datasource: 'ds-1',
  lastGood: 0,
  since: 0,
  class: '',
  stopped: [],
  unansweredSince: 0,
  ...over,
});

describe('the way in from a chart', () => {
  it('shows the loading placeholder in the place of a chart whose readings are on their way, and asks the host nothing', async () => {
    const made = world();
    const asked = vi.spyOn(made.client, 'providers');
    render(
      <SourceGap
        about={ABOUT}
        client={made.client}
        connections={fakeConnections([EAST]).source}
        tabs={tabs().strip}
        tabId="charted"
        section={{
          id: 'history',
          kind: 'chart',
          title: 'CPU, last hour',
          series: [],
          loading: true,
        }}
        drawn={<div>the chart</div>}
      />,
    );
    await flush();

    expect(screen.getByRole('status', { name: 'Loading history' })).toBeTruthy();
    expect(screen.queryByText('No history yet')).toBeNull();
    expect(asDrawn()).toBe(false);
    expect(asked).not.toHaveBeenCalled();
  });

  it("shows that it reads, with the card's title and no chart to read", async () => {
    await gap();
    expect(screen.getByText('CPU, last hour')).toBeTruthy();
    expect(screen.getByRole('status', { name: 'Loading data sources' })).toBeTruthy();
    expect(screen.queryByRole('button')).toBeNull();
    expect(screen.queryByRole('img')).toBeNull();
    expect(asDrawn()).toBe(false);
  });

  it('offers to add a source where none is and an installed type gives metrics, and goes there for this connection', async () => {
    const { window } = await gap();
    await flush();

    expect(screen.getByText('No history yet')).toBeTruthy();
    expect(screen.getAllByRole('button')).toHaveLength(1);
    expect(asDrawn()).toBe(false);
    fireEvent.click(screen.getByRole('button', { name: 'Add source' }));

    const ask = takeAsk();
    expect(ask).toMatchObject({ kind: 'add', about: ABOUT });
    expect(window.open).toHaveBeenCalledOnce();
    if (ask?.kind === 'add') {
      ask.back();
    }

    expect(window.activate).toHaveBeenCalledWith('charted');
  });

  it('keeps the height it held while readings were on their way, when it then has none to draw: nothing under it moves', async () => {
    const made = world();
    const props = {
      about: ABOUT,
      client: made.client,
      connections: fakeConnections([EAST]).source,
      tabs: tabs().strip,
      tabId: 'charted',
      drawn: <div>the chart</div>,
    };
    const shown = render(
      <SourceGap
        {...props}
        section={{
          id: 'history',
          kind: 'chart',
          title: 'CPU, last hour',
          series: [],
          loading: true,
        }}
      />,
    );
    const held = () => document.querySelector('[data-detail-section="history"] [inert]');
    expect(held()).not.toBeNull();

    shown.rerender(<SourceGap {...props} section={SECTION} />);
    await flush();

    expect(screen.getByText('No history yet')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Add source' })).toBeTruthy();
    expect(held()).not.toBeNull();
  });

  it('keeps the height of a card that waited before the way in was there to see it', async () => {
    const made = world();
    render(
      <SourceGap
        about={ABOUT}
        client={made.client}
        connections={fakeConnections([EAST]).source}
        tabs={tabs().strip}
        tabId="charted"
        section={SECTION}
        drawn={<div>the chart</div>}
        waited
      />,
    );
    await flush();

    expect(screen.getByText('No history yet')).toBeTruthy();
    expect(document.querySelector('[data-detail-section="history"] [inert]')).not.toBeNull();
  });

  it('takes one line once no reading is on its way: no chart is held for its height while it reads, offers or says a failure', async () => {
    await gap();
    const held = () => [
      document.querySelector('[data-detail-section="history"] [inert]'),
      screen.queryByRole('radiogroup'),
    ];
    expect(held()).toEqual([null, null]);
    await flush();
    expect(screen.getByText('No history yet')).toBeTruthy();
    expect(held()).toEqual([null, null]);
  });

  it('asks each connection that keeps sources once, however many of them are shared, among a hundred and one connections', async () => {
    const asked: string[] = [];
    const two = {
      'beta/b-1': [
        ...BOUND['beta/b-1'],
        { provider: { pluginId: 'alpha', connection: 'default' }, datasource: 'ds-2', values: [] },
      ],
    };
    await gap(
      {
        saved: [KEPT, source('ds-2', 'Second')],
        bindings: two,
        health: [
          health({ since: 5, class: 'denied' }),
          health({ datasource: 'ds-2', since: 5, class: 'denied' }),
        ],
      },
      { client: (made) => oneOperation(made, asked), listed: MANY },
    );
    await settle();

    expect(asked.filter((each) => each === 'list alpha/default')).toHaveLength(1);
    expect(screen.getByRole('button', { name: 'Open source' })).toBeTruthy();
  });

  it('shows the shared source that fails where the other was not read, which is what the host leaves of the one it did not ask', async () => {
    const two = {
      'beta/b-1': [
        ...BOUND['beta/b-1'],
        { provider: { pluginId: 'alpha', connection: 'default' }, datasource: 'ds-2', values: [] },
      ],
    };
    await gap({
      saved: [KEPT, source('ds-2', 'Second')],
      bindings: two,
      health: [health({ datasource: 'ds-2', since: 5, class: 'denied' })],
    });
    await settle();

    expect(screen.getByText('Second')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Open source' })).toBeTruthy();
  });

  it('offers a saved source that reads, rather than one not read yet, and never one that fails', async () => {
    const saved = [source('ds-1', 'Broken'), source('ds-2', 'Unread'), source('ds-3', 'Reading')];
    await gap({
      saved,
      health: [
        health({ datasource: 'ds-1', since: 5, class: 'unavailable' }),
        health({ datasource: 'ds-3', lastGood: 9 }),
      ],
    });
    await flush();

    expect(screen.getByRole('button', { name: 'Use Reading' })).toBeTruthy();
    cleanup();

    await gap({
      saved: saved.slice(0, 2),
      health: [health({ datasource: 'ds-1', since: 5, class: 'unavailable' })],
    });
    await flush();
    expect(screen.getByRole('button', { name: 'Use Unread' })).toBeTruthy();
    cleanup();

    await gap({
      saved: saved.slice(0, 1),
      health: [health({ datasource: 'ds-1', since: 5, class: 'unavailable' })],
    });
    await flush();
    expect(screen.queryByRole('button', { name: /^Use / })).toBeNull();
    expect(screen.getByRole('button', { name: 'Add source' })).toBeTruthy();
  });

  it('says which plugin a source of a connection of its own is from', async () => {
    const foreign: Provider = { pluginId: 'gamma', name: 'Gamma', connections: [] };
    await gap(
      { saved: [KEPT], providers: [foreign, NATIVE] },
      { listed: [EAST, connection('gamma', 'g-1', 'North')] },
    );
    await settle();

    expect(
      screen.getByRole('button', { name: 'Use Prod metrics from the plugin \u2068Gamma\u2069' }),
    ).toBeTruthy();
  });

  it('asks again of a connection that was busy with another operation', async () => {
    let refusals = 2;
    await gap(
      { saved: [KEPT], bindings: BOUND, health: [health({ since: 5, class: 'unavailable' })] },
      {
        client: (made) => ({
          ...made,
          list: async (target) => {
            if (refusals > 0) {
              refusals -= 1;
              throw busy();
            }

            return made.list(target);
          },
        }),
      },
    );
    await settle();

    expect(screen.getByRole('button', { name: 'Open source' })).toBeTruthy();
  });

  it('says in words that it could not read, and reads again when asked', async () => {
    let down = true;
    await gap(
      { saved: [KEPT], bindings: BOUND, health: [health({ since: 5, class: 'unavailable' })] },
      {
        client: (made) => ({
          ...made,
          list: async (target) => {
            if (down) {
              throw busy();
            }

            return made.list(target);
          },
        }),
      },
    );
    await settle();

    expect(screen.getByText('Could not read the data sources')).toBeTruthy();
    expect(asDrawn()).toBe(false);
    down = false;
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    await settle();

    expect(screen.getByRole('button', { name: 'Open source' })).toBeTruthy();
  });

  it('offers a source that is saved and not used here beside adding one, and uses it at a press', async () => {
    const { client } = await gap({ saved: [KEPT] });
    await flush();

    expect(screen.getByRole('button', { name: 'Add source' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Use Prod metrics' }));
    await flush();

    expect(client.addBinding).toHaveBeenCalledWith(
      ABOUT,
      { plugin: 'alpha', connection: 'default' },
      'ds-1',
    );
    expect(screen.queryByRole('button')).toBeNull();
    expect(asDrawn()).toBe(true);
  });

  it('says why a source could not be used', async () => {
    await gap(
      { saved: [KEPT] },
      {
        client: (made) => ({
          ...made,
          addBinding: async () => {
            throw new Error(
              JSON.stringify({
                type: 'about:blank',
                code: 'FORBIDDEN',
                title: 'Forbidden',
                status: 403,
                detail: 'Nothing was changed.',
              }),
            );
          },
        }),
      },
    );
    await flush();
    fireEvent.click(screen.getByRole('button', { name: 'Use Prod metrics' }));
    await flush();

    expect(screen.getByText('Nothing was changed.')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Use Prod metrics' })).toBeTruthy();
  });

  it.each([
    [
      'no installed type gives metrics',
      { form: { ...TYPED, types: TYPED.types!.map((type) => ({ ...type, kinds: ['logs'] })) } },
    ],
    ['no plugin takes a source', { providers: [NATIVE] }],
    [
      'a source that reads well is shared already',
      { saved: [KEPT], bindings: BOUND, health: [health({ lastGood: 9 })] },
    ],
  ] satisfies Array<[string, World]>)('leaves the chart as it is where %s', async (_, over) => {
    await gap(over);
    await flush();

    expect(screen.queryByRole('button')).toBeNull();
    expect(screen.queryByText('No history yet')).toBeNull();
    expect(asDrawn()).toBe(true);
  });

  it.each([
    [
      'the host cannot be asked',
      (made: DatasourcesClient): DatasourcesClient => ({
        ...made,
        providers: async () => {
          throw new Error('refused');
        },
      }),
    ],
    [
      'a source is shared whose plugin does not run',
      (made: DatasourcesClient): DatasourcesClient => ({
        ...made,
        providers: async () => [NATIVE],
      }),
    ],
  ])('says that it could not read where %s', async (_, client) => {
    await gap({ bindings: BOUND }, { client });
    await settle();

    expect(screen.getByText('Could not read the data sources')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Add source' })).toBeNull();
  });

  it('says the state of a shared source that is unwell, and opens it', async () => {
    const { window, hear } = await gap({
      saved: [KEPT],
      bindings: BOUND,
      health: [health({ since: 5, class: 'unavailable' })],
    });
    await flush();

    expect(screen.getByText('Prod metrics')).toBeTruthy();
    expect(screen.getByText('Unreachable')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Add source' })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Open source' }));
    expect(takeAsk()).toEqual({
      kind: 'open',
      target: { plugin: 'alpha', connection: 'default' },
      id: 'ds-1',
    });
    expect(window.open).toHaveBeenCalledOnce();

    // What the host hears of it next is shown.
    await act(async () => {
      hear([health({ lastGood: 9 })]);
    });
    await flush();
    expect(screen.queryByRole('button')).toBeNull();
  });
});
