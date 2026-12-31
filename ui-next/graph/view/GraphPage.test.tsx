import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createElement } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { LinkProvider, MenuHost } from '@omniviewdev/kit';
import { graphLenses } from '@omniviewdev/runtime/api';
import type {
  GraphCatalogResult,
  GraphHistoryInfo,
  GraphStatementResult,
  GraphHistoryResult,
} from '@omniviewdev/runtime/models';
import { typeVisualKey } from '@omniviewdev/runtime/ui/v2';
import { createTabsStore, Shell, type Location, type TabsStore } from '../../shell';
import { restoreTabs, STATE_VERSION } from '../../shell/core/tabs';
import type { RecordedStore } from '../../shell/settings/model/recordedConnections';
import { category, fakeHost, setting } from '../../shell/settings/model/testing';
import { liveStatus } from '../../shell/settings/runtime';
import type { HostConnections } from '../../shell/connections/contracts';
import { createContributions } from '../../plugins/host/context/contributions';
import { type PluginSource } from '../../plugins/loader/pluginSource';
import { registerHostPage, type HostPageDefinition } from '../../shell/hostPages';
import { HOST_PLUGIN } from '../../shell/hostPages';
import { createLinkHandler } from '../../plugins/host/pages/links';
import { Published } from '../../plugins/host/context/published';
import { GRAPH_PAGE, paramsOf } from '../route';
import { FIND_PAGE, FIND_ROUND_PAGES } from '../core/model';
import { createGraphDouble, LIVE_STATE } from '../../testing/graphDouble';
import { ownState } from '../../../packages/omniviewdev-runtime/src/viewdata/state';
import {
  expectNoProse,
  MAX_TIP_WORDS,
  watchTips,
  wordsOf,
  type TipWatch,
} from '@omniviewdev/runtime/ui/testing';
import {
  CHOSE_RINGS,
  actionRun,
  address,
  catalogOf,
  COMPLETE,
  changePage,
  changes,
  connection,
  CONNECTION,
  coverageResult,
  edge,
  farNode,
  fakeConnections,
  fakeKinds,
  fakeRecorded,
  fakeTimers,
  HOST_FACTS,
  incarnate,
  info,
  installDialog,
  joinsAnswer,
  keyEdge,
  keyOf,
  match,
  matches,
  neighbourhood,
  node,
  nodeChange,
  off,
  PLUGIN,
  recording,
  REQUEST,
  scanned,
  settle,
  stubNode,
  TIP_NAMES,
  version,
  versions,
} from '../testing';
import { ActionHostContext } from '../../plugins/host/actions/context';
import type { ActionHost } from '../../plugins/host/actions/host';
import { createActionStore, type ActionStore } from '../../plugins/host/actions/store';
import { graphPageOf } from '../page';
import { createGraphBody, type GraphPageDeps } from './GraphPage';
import { TOOLBAR_ROOM } from './Centre';
import { DETAILS_ROOM, STACK_ROOM } from './GraphPage';
import type * as Api from '@omniviewdev/runtime/api';

// What the page binds is what the double of the host says of it, for the window that is mounted (`mount`).
const graph = vi.hoisted(() => ({
  use: undefined as ((binding: unknown) => unknown) | undefined,
  open: undefined as ((resource: unknown) => string) | undefined,
}));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof Api>()),
  useGraphBinding: (binding: unknown) => graph.use?.(binding),
  openResource: (resource: unknown) => graph.open?.(resource) ?? 'unavailable',
}));

// The page over a host whose every answer the test gives: what each pane draws for each state of the history, and what pressing a control does to the model and to the tab's route. The canvas, the axis and the rest are the kit's parts.

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  graph.open = undefined;
});

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const READ = neighbourhood(
  [
    node('widgets', 'w1', 0, 'live', CHECKOUT),
    node('sprockets', 's1', 1),
    node('sprockets', 's2', 1, 'removed'),
  ],
  [edge(0, 1), edge(0, 2)],
);
const NOW_MS = 1_700_000_000_000;
/** What a host that has the history closed answers a read with. */
const NOT_FOUND = {
  type: 'omniview:resource/not-found',
  title: 'Not found',
  status: 404,
  detail: 'No history is recorded for this connection.',
};

/** The text nodes on the page that match: a sentence that is only a tip or a description is a `hidden` span, and is not on the page. */
const visible = (pattern: RegExp): HTMLElement[] =>
  screen.queryAllByText(pattern).filter((element) => element.closest('[hidden]') === null);

/** A window with one Graph tab on `params`, over fakes. */
function mount(
  options: {
    readonly params?: Record<string, string>;
    readonly settings?: boolean;
    readonly recorded?: ReadonlyArray<{ readonly plugin: string; readonly connection: string }>;
    readonly historyOn?: boolean;
    readonly connections?: Parameters<typeof fakeConnections>[0];
    readonly graphVisuals?: GraphPageDeps['graphVisuals'];
    readonly memory?: unknown;
    readonly actionStore?: ActionStore;
  } = {},
) {
  const history = createGraphDouble();
  graph.use = history.bindings.use as (binding: unknown) => unknown;
  const kinds = fakeKinds();
  const connections = fakeConnections(options.connections);
  const recorded = fakeRecorded(options.recorded, options.historyOn);
  const timers = fakeTimers();
  const deps: GraphPageDeps = {
    history: history.reads,
    ...(options.graphVisuals === undefined ? {} : { graphVisuals: options.graphVisuals }),
    kinds: kinds.port,
    recorded: () => recorded.source as unknown as RecordedStore,
    clock: { now: () => NOW_MS, tick: () => 0 },
    timers: timers.timers,
  };
  const page: HostPageDefinition = graphPageOf({ Page: createGraphBody(deps) }, () => undefined);
  registerHostPage(page);
  const plugins: PluginSource = { getSnapshot: () => [], subscribe: () => () => undefined };
  const tabs: TabsStore = createTabsStore({
    contributions: createContributions({ plugins, frames: new Published() }),
  });
  tabs.open(
    {
      route: {
        plugin: HOST_PLUGIN,
        contribution: GRAPH_PAGE,
        params: options.params ?? paramsOf(REQUEST),
      },
    },
    { how: 'new' },
  );
  const tabId = tabs.getSnapshot().order[0] ?? '';
  // A tab whose person chose Rings, which most of these tests are about; a test of the default passes a memory of its own.
  tabs.setPageState(tabId, options.memory ?? CHOSE_RINGS);
  const openSettings = vi.fn();
  const handler = createLinkHandler({
    tabs,
    platform: 'other',
    plugin: HOST_PLUGIN,
    connection: undefined,
  });
  render(
    <ActionHostContext
      value={
        options.actionStore === undefined
          ? undefined
          : ({ store: options.actionStore } as unknown as ActionHost)
      }
    >
      <MenuHost>
        <LinkProvider handler={handler}>
          {createElement(page.Page, {
            tabs,
            tabId,
            plugins,
            onRetry: vi.fn(),
            openPlugin: vi.fn(),
            connections: { store: connections.source } as unknown as HostConnections,
            ...(options.settings === false ? {} : { openSettings }),
          })}
        </LinkProvider>
      </MenuHost>
    </ActionHostContext>,
  );
  const params = () => {
    const route = tabs.getSnapshot().tabs[tabId]?.location.route;
    return route === undefined || route.kind === 'extension-view' ? {} : route.params;
  };

  return { history, kinds, connections, recorded, timers, tabs, tabId, params, openSettings };
}

type Mounted = ReturnType<typeof mount>;

/** The page is about a connection and no resource, its kinds are known, and the kind Widget is chosen: the first page of its find is in flight. */
async function finding(params: Record<string, string> = {}): Promise<Mounted> {
  const made = mount({ params: { plugin: PLUGIN, connection: 'north', ...params } });
  await act(async () => {
    made.history.calls.info[0]?.resolve(info());
    await settle();
  });
  await act(async () => {
    made.kinds.calls[0]?.resolve(new Map([['widgets', 'Widget']]));
    await settle();
  });
  await act(async () => {
    await userEvent.setup().selectOptions(screen.getByRole('combobox', { name: 'Kind' }), 'Widget');
  });
  return made;
}

/** The history answers what the connection records, and the neighbourhood. */
async function ready(made: Mounted, read = READ, answer = info()): Promise<void> {
  await act(async () => {
    made.history.calls.info[0]?.resolve(answer);
    await settle();
  });
  await act(async () => {
    made.history.calls.neighbourhood[0]?.resolve(read);
    await settle();
  });
}

/** Selects the node the keyboard is on, which is the centre until the person moves it: the canvas is one Tab stop, and Enter selects. */
async function selectCentre(): Promise<void> {
  screen.getByRole('group', { name: /^Graph, / }).focus();
  await act(async () => {
    await userEvent.setup().keyboard('{Enter}');
  });
}

/** The Legend, opened as a person opens it: the overflow button, then the one item of its menu. The menu and the Legend sheet are in the top layer, which the test environment draws as hidden. */
async function openLegend(): Promise<HTMLElement> {
  installDialog();
  await act(async () => {
    await userEvent.setup().click(screen.getByRole('button', { name: 'More' }));
  });
  await act(async () => {
    await userEvent
      .setup()
      .click(await screen.findByRole('menuitem', { name: 'Legend', hidden: true }));
  });
  return screen.findByRole('dialog', { name: 'Legend', hidden: true });
}

// Every tip the page sets, in whatever state a test takes it through, is a name: at most three words, and a second line only for a shortcut.
let tips: TipWatch | undefined;
beforeEach(() => {
  tips = watchTips(document.body, { within: '[data-panes]', names: TIP_NAMES });
});
afterEach(() => {
  expect(tips?.stop() ?? [], 'every tip on the page is a name').toEqual([]);
});

// Another plugin's connection is linked to the Ingress by keys: the load balancer is one the window may read, the vault's secret is one it may not (a stub), and the second link is a probable one.
describe('the Graph page: links', () => {
  const CENTRE = node('widgets', 'w1', 0, 'live', CHECKOUT);
  const BALANCER = farNode('orbit', 'east', 'balancers', 'lb-1', 1);
  const LINKED = neighbourhood(
    [CENTRE, BALANCER, stubNode('vault', 'secrets', 1)],
    [keyEdge(0, 1), keyEdge(0, 2, 'weak')],
  );
  const pane = () => within(screen.getByRole('region', { name: 'Graph of resources' }));
  const details = () => within(screen.getByRole('complementary', { name: 'Details' }));
  const list = () => {
    fireEvent.click(pane().getByRole('radio', { name: 'List' }));
    return pane();
  };

  it('asks for nothing of links until one is chosen, says which is on, and asks again once for the choice without touching the route', async () => {
    const made = mount();
    await ready(made, LINKED);
    const choice = () => pane().getByRole('combobox', { name: 'Links' });

    expect(choice()).toHaveDisplayValue('Sure');
    expect(made.history.calls.neighbourhood[0]?.request).not.toHaveProperty('links');
    const reads = made.history.calls.neighbourhood.length;
    fireEvent.change(choice(), { target: { value: 'off' } });
    expect(made.history.calls.neighbourhood).toHaveLength(reads + 1);
    expect(made.history.calls.neighbourhood.at(-1)?.request.links).toBe('off');
    await act(async () => {
      made.history.calls.neighbourhood.at(-1)?.resolve(neighbourhood([CENTRE]));
      await settle();
    });

    expect(choice()).toHaveDisplayValue('None');
    expect(
      screen.getByRole('group', { name: /^Graph, 1 resource and 0 relationships, /u }),
    ).toBeDefined();
    expect(made.params()).not.toHaveProperty('links');
  });

  it('draws what the hub answers for every plugin, with the weak link said as weak and the sure one not', async () => {
    const made = mount();
    await ready(made, LINKED);
    fireEvent.change(pane().getByRole('combobox', { name: 'Links' }), { target: { value: 'all' } });
    await act(async () => {
      made.history.calls.neighbourhood.at(-1)?.resolve(LINKED);
      await settle();
    });
    const rows = list();

    expect(made.history.calls.neighbourhood.at(-1)?.request.links).toBe('all');
    expect(rows.getByRole('rowheader', { name: /^lb-1\b/u })).toBeDefined();
    const connections = rows.getAllByText(/Linked/u).map((cell) => cell.textContent ?? '');
    expect(connections.filter((text) => text.endsWith(', weak'))).toHaveLength(1);
    expect(connections.filter((text) => !text.endsWith(', weak')).length).toBeGreaterThan(0);
  });

  it('draws what it may not read as the kind and nothing else: no name, no link, no facts, not counted as a resource, and the relationship that reaches it', async () => {
    const made = mount();
    await ready(made, neighbourhood([CENTRE, stubNode('vault', 'secrets', 1)], [keyEdge(0, 1)]));

    // One resource and one relationship: the stub is drawn and is not a resource.
    expect(
      screen.getByRole('group', { name: /^Graph, 1 resource and 1 relationship, /u }),
    ).toBeDefined();
    const rows = list();
    const stub = rows.getByRole('rowheader', { name: /^secrets\b/u });
    expect(within(stub).queryByRole('link')).toBeNull();
    fireEvent.click(within(stub).getByRole('button'));

    const panel = details();
    expect(panel.getByRole('heading', { name: 'secrets' })).toBeDefined();
    expect(panel.getByRole('img', { name: 'Not readable' })).toBeDefined();
    expect(panel.queryByRole('link')).toBeNull();
    expect(panel.queryByRole('heading', { name: 'Relationships' })).toBeNull();
    // No version of it is read: the page knows no resource to ask about.
    expect(made.history.calls.history).toHaveLength(0);
    expectNoProse(document.body, {
      ignore: '[data-ov-part="graph-canvas"] [aria-live]',
      tips: true,
      names: TIP_NAMES,
    });
  });

  it('opens the page of a resource of another plugin from the canvas, and a stub opens nothing', async () => {
    const opened: unknown[] = [];
    graph.open = (resource) => {
      opened.push(resource);
      return 'opened';
    };

    const made = mount();
    await ready(made, LINKED);
    const rows = list();
    fireEvent.click(
      within(
        rows.getByRole('rowheader', { name: /^lb-1\b/u }).closest('tr') ?? document.body,
      ).getByRole('button', { name: /^Open/u }),
    );

    expect(opened).toEqual([
      {
        plugin: 'orbit',
        connection: 'east',
        reference: {
          address: expect.objectContaining({ provider: 'orbit', type: 'balancers', id: 'lb-1' }),
        },
      },
    ]);
    expect(
      within(
        rows.getByRole('rowheader', { name: /^secrets\b/u }).closest('tr') ?? document.body,
      ).queryByRole('button', { name: /^Open/u }),
    ).toBeNull();
  });

  it('withholds the details of a resource of another connection: what its connection keeps of them is not known to this page', async () => {
    const made = mount();
    await ready(made, LINKED);
    const rows = list();
    fireEvent.click(within(rows.getByRole('rowheader', { name: /^lb-1\b/u })).getByRole('button'));
    await act(async () => {
      made.history.calls.history
        .at(-1)
        ?.resolve(versions([version('1000', '', { labels: { app: 'checkout-label' } })]));
      await settle();
    });

    const panel = details();
    expect(panel.getByRole('heading', { name: 'lb-1' })).toBeDefined();
    expect(panel.queryByText(/checkout-label/u)).toBeNull();
    expect(panel.getByRole('img', { name: 'Details not shown' })).toBeDefined();
  });

  it('says by one mark that the links are not all known yet while the hub lists a connection, and by no name of it', async () => {
    const made = mount();
    await ready(made, {
      ...LINKED,
      coverage: {
        ...COMPLETE,
        indexing: [{ plugin: 'orbit', connection: 'east', type: 'balancers', state: 'listing' }],
      },
    });

    expect(screen.getAllByRole('img', { name: 'Links incomplete' })).toHaveLength(1);
    expect(screen.queryByText(/east/u)).toBeNull();
  });
});

describe('the Graph page: the Legend', () => {
  it('is one sheet behind the overflow menu of the toolbar, with no i button: a name for each mark, and a line of at most eight words for the few a name does not explain', async () => {
    const made = mount();
    await ready(made);

    expect(screen.queryByRole('button', { name: 'About this page' })).toBeNull();
    const legend = await openLegend();
    const rows = Array.from(legend.querySelectorAll('[data-ov-part="list-row"]'));
    for (const name of [
      'Not observed',
      'Only referenced',
      'Limit reached',
      'Plan cost',
      'Preview cut',
      'Copy failed',
    ]) {
      expect(within(legend).getByText(name)).toBeDefined();
    }

    let lines = 0;
    for (const row of rows) {
      const name = row.querySelector('[data-ov-part="title"]')?.textContent ?? '';
      const line = row.querySelector('[data-ov-part="detail"]')?.textContent ?? '';
      expect(wordsOf(name).length, name).toBeLessThanOrEqual(MAX_TIP_WORDS);
      expect(wordsOf(line).length, line).toBeLessThanOrEqual(8);
      lines += line === '' ? 0 : 1;
    }

    // A line for each mark reads as a manual.
    expect(lines).toBeLessThanOrEqual(10);
    expect(Array.from(legend.querySelectorAll('h3'), (heading) => heading.textContent)).toEqual(
      expect.arrayContaining(['Time', 'Graph', 'Recorded', 'Query']),
    );
  });
});

describe('the Graph page', () => {
  it('draws three landmarks in the order a person reads them: what to find and filter, the graph, and the details', async () => {
    const made = mount();
    await ready(made);

    const regions = [
      screen.getByRole('complementary', { name: 'Find and filter' }),
      screen.getByRole('region', { name: 'Graph of resources' }),
      screen.getByRole('complementary', { name: 'Details' }),
    ];
    for (const [index, region] of regions.entries()) {
      const next = regions[index + 1];
      if (next !== undefined) {
        expect(
          region.compareDocumentPosition(next) & Node.DOCUMENT_POSITION_FOLLOWING,
        ).toBeTruthy();
      }
    }

    // The canvas is a group named by what it draws, around what, and when.
    expect(
      screen.getByRole('group', {
        name: /^Graph, 3 resources and 2 relationships, centred on widgets w1\. 2 steps\. Showing now\./u,
      }),
    ).toBeDefined();
    // The toolbar repeats nothing the canvas says: no chip names the centre (the canvas's name does), and its controls are the select, the switch, the views and the overflow menu.
    expect(visible(/^Centred on/u)).toHaveLength(0);
    expect(
      Array.from(
        screen.getByRole('group', { name: 'Graph view' }).querySelectorAll('[data-ov-shape]'),
      ).map((control) => control.getAttribute('aria-label')),
    ).toEqual(['More']);
    // The switch of the filters is a line: its label and the switch at the two ends of one centred line, with no slot after it.
    const removed = within(regions[0]).getByRole('switch', { name: 'Show removed resources' });
    expect(removed.closest('[data-ov-layout]')?.getAttribute('data-ov-layout')).toBe('line');
    // Nothing is selected: the details say what is at the centre, with nothing to close, and the filters count what was read.
    expect(within(regions[2]).getByRole('heading', { name: 'w1' })).toBeDefined();
    expect(within(regions[2]).queryByRole('button', { name: 'Close' })).toBeNull();
    expect(within(regions[0]).getByRole('checkbox', { name: 'sprockets 2' })).toBeDefined();
  });

  it('changes structure without losing the original selection, and keeps the choices in this tab only', async () => {
    const made = mount();
    const up = node('sprockets', 'before', -1);
    const centre = node('widgets', 'w1', 0, 'live', CHECKOUT);
    const down = node('sprockets', 'after', 1);
    await ready(
      made,
      neighbourhood([centre, down, up], [edge(2, 0, 'exposes'), edge(0, 1, 'uses')]),
    );
    const pane = within(screen.getByRole('region', { name: 'Graph of resources' }));
    expect(pane.getByRole('radio', { name: 'Rings' })).toBeChecked();
    expect(pane.queryByRole('combobox', { name: 'Lens' })).toBeNull();
    fireEvent.click(pane.getByRole('radio', { name: 'Structure' }));
    const lens = () => pane.getByRole('combobox', { name: 'Lens' });
    expect(lens()).toHaveDisplayValue('Automatic');
    fireEvent.change(lens(), { target: { value: 'dependencies' } });
    fireEvent.keyDown(pane.getByRole('group', { name: /^Graph, /u }), { key: 'l' });
    expect(pane.getByRole('radio', { name: 'List' })).toBeChecked();
    const rows = () =>
      pane.getAllByRole('rowheader').map((cell) => cell.closest('tr')?.getAttribute('data-ov-id'));
    expect(rows()).toEqual([
      up.resource.addressKey,
      centre.resource.addressKey,
      down.resource.addressKey,
    ]);
    const pick = () =>
      within(pane.getByRole('rowheader', { name: /^before\b/u })).getByRole('button');
    fireEvent.click(pick());
    fireEvent.change(pane.getByRole('combobox', { name: 'Group by' }), {
      target: { value: 'connection' },
    });
    expect(pane.getAllByRole('cell', { name: CONNECTION })).toHaveLength(3);
    expect(pane.getByRole('table').querySelectorAll('[data-ov-edge]')).toHaveLength(4);
    fireEvent.change(lens(), { target: { value: 'traffic' } });
    expect(pane.getByRole('table').querySelectorAll('[data-ov-edge]')).toHaveLength(2);
    expect(rows().sort()).toEqual(
      [up.resource.addressKey, centre.resource.addressKey, down.resource.addressKey].sort(),
    );
    fireEvent.click(pane.getByRole('radio', { name: 'Rings' }));
    expect(pick()).toHaveAttribute('aria-pressed', 'true');
    fireEvent.click(pane.getByRole('radio', { name: 'Structure' }));
    expect(lens()).toHaveDisplayValue('Traffic');
    expect(pane.getByRole('combobox', { name: 'Group by' })).toHaveDisplayValue('Connection');
    expect(pick()).toHaveAttribute('aria-pressed', 'true');
    expect(
      within(screen.getByRole('complementary', { name: 'Details' })).getByRole('heading', {
        name: 'before',
      }),
    ).toBeDefined();
    // Only a change of drawing asks again, for the facts that drawing says: not the lens, the frames or the list.
    expect(made.history.calls.neighbourhood.map(({ request }) => request.attributes)).toEqual([
      ['displayName'],
      HOST_FACTS,
      ['displayName'],
      HOST_FACTS,
    ]);
    cleanup();

    await ready(mount());
    expect(screen.getByRole('radio', { name: 'Rings' })).toBeChecked();
    expect(screen.getByRole('radio', { name: 'Graph' })).toBeChecked();
  });

  it('draws the views and the structure choices as glyphs with the same names where the toolbar has little room, and with words where it has room', async () => {
    const room = vi
      .spyOn(Element.prototype, 'clientWidth', 'get')
      .mockReturnValue(TOOLBAR_ROOM - 1);
    await ready(mount());
    const toolbar = () => within(screen.getByRole('group', { name: 'Graph view' }));
    for (const name of ['Graph', 'List', 'Rings', 'Structure']) {
      expect(toolbar().getByRole('radio', { name })).toHaveTextContent('');
    }

    // The lens and the grouping keep their words, and the room the glyphs left.
    fireEvent.click(toolbar().getByRole('radio', { name: 'Structure' }));
    expect(toolbar().getByRole('combobox', { name: 'Lens' })).toBeInTheDocument();
    expect(toolbar().getByRole('combobox', { name: 'Group by' })).toBeInTheDocument();
    cleanup();

    room.mockReturnValue(TOOLBAR_ROOM);
    await ready(mount());
    for (const name of ['Graph', 'List', 'Rings', 'Structure']) {
      expect(toolbar().getByRole('radio', { name })).toHaveTextContent(name);
    }
  });

  it('uses the centre’s pack without forcing a preset, keeps focus while its facts arrive and lets the person turn frames off', async () => {
    const visual = {
      id: 1,
      graph: {
        types: [{ target: { provider: PLUGIN, type: 'widgets' }, groupBy: { fact: 'pool' } }],
        lenses: [{ ...graphLenses.ownership, id: 'regional', label: 'Regional' }],
      },
    };
    const made = mount({
      graphVisuals: {
        get: (key) => (key === typeVisualKey(PLUGIN, 'widgets') ? visual : undefined),
        subscribe: () => () => undefined,
      },
    });
    const centre = node('widgets', 'w1', 0, 'live', CHECKOUT);
    const other = node('sprockets', 's1', 1);
    await ready(made, neighbourhood([centre, other], [edge(0, 1)]));
    fireEvent.click(screen.getByRole('radio', { name: 'Structure' }));
    const lenses = within(screen.getByRole('combobox', { name: 'Lens' }));
    expect(lenses.getByRole('option', { name: 'Regional' })).toBeDefined();
    expect(lenses.queryByRole('option', { name: 'Traffic' })).toBeNull();
    expect(lenses.queryByRole('option', { name: 'Dependencies' })).toBeNull();
    expect(made.history.calls.neighbourhood[1]?.request.attributes).toEqual([
      'pool',
      ...HOST_FACTS,
    ]);
    const graph = screen.getByRole('group', { name: /^Graph, /u });
    act(() => {
      graph.focus();
    });
    fireEvent.keyDown(graph, { key: 'n' });
    await act(async () => {
      made.history.calls.neighbourhood[1]?.resolve(
        neighbourhood([{ ...centre, attributes: { pool: 'Blue' } }, other], [edge(0, 1)]),
      );
      await settle();
    });
    expect(graph).toHaveFocus();
    fireEvent.keyDown(graph, { key: 'Enter' });
    expect(
      within(screen.getByRole('complementary', { name: 'Details' })).getByRole('heading', {
        name: 's1',
      }),
    ).toBeDefined();
    fireEvent.click(screen.getByRole('radio', { name: 'List' }));
    const pane = within(screen.getByRole('region', { name: 'Graph of resources' }));
    expect(pane.getByRole('cell', { name: 'Blue' })).toBeDefined();
    fireEvent.change(pane.getByRole('combobox', { name: 'Group by' }), {
      target: { value: 'none' },
    });
    expect(pane.queryByRole('columnheader', { name: 'Group' })).toBeNull();
    expect(pane.getAllByRole('rowheader')).toHaveLength(2);
  });

  it('draws what a resource leads to and the connection does not have, now and as no resource, with its words in the inspector', async () => {
    // The kit says on the cards above it that something below needs attention, in its own tip.
    tips?.stop();
    tips = undefined;
    const visual = {
      id: 1,
      graph: {
        types: [
          {
            target: { provider: PLUGIN, type: 'sprockets' },
            missing: {
              fact: 'target',
              label: 'Load balancer',
              relations: ['exposes'],
              types: ['balancers'],
            },
          },
        ],
      },
    };
    const made = mount({
      graphVisuals: {
        get: (key) => (key === typeVisualKey(PLUGIN, 'sprockets') ? visual : undefined),
        subscribe: () => () => undefined,
      },
    });
    const centre = node('widgets', 'w1', 0, 'live', CHECKOUT);
    const other = {
      ...node('sprockets', 's1', 1),
      attributes: { target: 'gone-lb' },
      unanswered: ['exposes'],
    };
    const answer = neighbourhood([centre, other], [edge(0, 1)], {
      listed: [{ plugin: PLUGIN, connection: CONNECTION, types: ['balancers'] }],
    });
    await ready(made, answer);
    const pane = within(screen.getByRole('region', { name: 'Graph of resources' }));
    expect(pane.queryByText('gone-lb')).toBeNull();
    fireEvent.click(screen.getByRole('radio', { name: 'Structure' }));
    expect(made.history.calls.neighbourhood[1]?.request.attributes).toContain('target');
    await act(async () => {
      made.history.calls.neighbourhood[1]?.resolve(answer);
      await settle();
    });
    expect(
      screen.getByRole('group', { name: /^Graph, 2 resources and 1 relationship, /u }),
    ).toBeDefined();
    fireEvent.click(pane.getByRole('radio', { name: 'List' }));
    const row = pane.getByRole('rowheader', { name: /^gone-lb\b/u });
    expect(within(row).queryByRole('link')).toBeNull();
    fireEvent.click(within(row).getByRole('button'));
    const panel = within(screen.getByRole('complementary', { name: 'Details' }));
    expect(panel.getByRole('heading', { name: 'gone-lb' })).toBeDefined();
    expect(panel.getByText('Load balancer')).toBeDefined();
    expect(panel.getByRole('img', { name: 'Not found' })).toBeDefined();
  });

  it('draws a cycle of dependencies in both directions: every resource and each line once from each end, the selection kept, nothing read again but the facts of the flow', async () => {
    const made = mount();
    const centre = node('widgets', 'w1', 0, 'live', CHECKOUT);
    const other = node('sprockets', 's1', 1);
    await ready(made, neighbourhood([centre, other], [edge(0, 1, 'uses'), edge(1, 0, 'uses')]));
    const pane = within(screen.getByRole('region', { name: 'Graph of resources' }));
    fireEvent.click(pane.getByRole('radio', { name: 'Structure' }));
    fireEvent.change(pane.getByRole('combobox', { name: 'Lens' }), {
      target: { value: 'dependencies' },
    });
    const graph = () => pane.getByRole('group', { name: /^Graph, /u });
    // Dependencies rank down by default, and the person can turn the same drawing to the right and back.
    expect(pane.getByRole('radio', { name: 'Down' })).toBeChecked();
    act(() => {
      graph().focus();
    });
    fireEvent.keyDown(graph(), { key: 'n' });
    fireEvent.keyDown(graph(), { key: 'Enter' });
    const selected = within(screen.getByRole('complementary', { name: 'Details' })).getByRole(
      'heading',
      { name: 's1' },
    );
    expect(selected).toBeDefined();
    for (const direction of ['Right', 'Down', 'Right']) {
      fireEvent.click(pane.getByRole('radio', { name: direction }));
      expect(pane.getByRole('radio', { name: direction })).toBeChecked();
      expect(
        graph().querySelectorAll('[data-ov-camera] > svg g[data-ov-id]:not([data-ov-hue])'),
      ).toHaveLength(2);
      fireEvent.keyDown(graph(), { key: 'l' });
      const table = pane.getByRole('table');
      expect(
        [...table.querySelectorAll('tbody tr')].map((row) => row.getAttribute('data-ov-id')).sort(),
      ).toEqual([centre, other].map((resource) => resource.resource.addressKey).sort());
      expect(table.querySelectorAll('li[data-ov-edge]')).toHaveLength(4);
      fireEvent.keyDown(table, { key: 'l' });
    }

    expect(
      within(screen.getByRole('complementary', { name: 'Details' })).getByRole('heading', {
        name: 's1',
      }),
    ).toBeDefined();
    expect(made.history.calls.neighbourhood.map(({ request }) => request.attributes)).toEqual([
      ['displayName'],
      HOST_FACTS,
    ]);
  });

  it('says history is off by a glyph, a title and the one way to turn it on, keeps the sentence off the page, and turns it on', async () => {
    const made = mount();
    await act(async () => {
      made.history.calls.info[0]?.resolve(off());
      await settle();
    });

    expect(screen.getByText('History is off')).toBeDefined();
    expect(visible(/^Turn it on to record/u)).toHaveLength(0);
    expect(
      screen.getByText('History is off').closest('[aria-describedby]'),
    ).toHaveAccessibleDescription(expect.stringMatching(/^Turn it on to record/u));
    expect(screen.queryByRole('complementary', { name: 'Details' })).toBeNull();
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Turn on' }));
    });
    expect(made.recorded.written).toEqual([{ plugin: PLUGIN, connection: 'north', on: true }]);
  });

  it('offers the page of Settings, and no switch of the connection, when the whole history is off: the switch of the history is the one way to turn it on', async () => {
    const made = mount({ historyOn: false });
    await act(async () => {
      made.history.calls.info[0]?.resolve(off());
      await settle();
    });

    expect(screen.getByText('History is off')).toBeDefined();
    expect(screen.queryByRole('button', { name: 'Turn on history' })).toBeNull();
    expect(visible(/^History is turned off/u)).toHaveLength(0);
    expect(
      screen.getByText('History is off').closest('[aria-describedby]'),
    ).toHaveAccessibleDescription(
      expect.stringMatching(/^History is turned off for every connection/u),
    );
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Open settings' }));
    });

    expect(made.openSettings).toHaveBeenCalledWith('/settings?category=graphHistory');
    expect(made.recorded.written).toEqual([]);
  });

  it('offers the page of Settings that holds what is recorded as the one action of the screen that says nothing is recorded, where the window has one', async () => {
    const made = mount({ params: {}, recorded: [] });
    await act(async () => {
      await settle();
    });
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Open settings' }));
    });

    expect(made.openSettings).toHaveBeenCalledWith('/settings?category=graphHistory');
  });

  it('says a failed read of what the connection records, in the host’s words, and asks again when told to: never an empty page', async () => {
    const made = mount();
    await act(async () => {
      made.history.calls.info[0]?.reject({
        type: 'omniview:internal',
        title: 'Busy',
        status: 503,
        detail: 'Too many reads are running.',
      });
      await settle();
    });

    expect(screen.getByText('Read failed')).toBeDefined();
    expect(
      screen.getByText('Read failed').closest('[data-ov-part="notice"]'),
    ).toHaveAccessibleDescription('Too many reads are running.');
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Try again' }));
    });
    expect(made.history.calls.info).toHaveLength(2);
  });

  it('says a failed read of the graph in the canvas, with the host’s sentence and what failed, and reads again on Try again', async () => {
    const made = mount();
    await act(async () => {
      made.history.calls.info[0]?.resolve(info());
      await settle();
    });
    await act(async () => {
      made.history.bindings.status(
        'neighbourhood',
        ownState('unavailable', LIVE_STATE, {
          code: 'TIMEOUT',
          class: 'offline',
          message: 'The read took longer than 5 s and was stopped.',
          traceId: 'req_8f3a91c2',
        }),
      );
      await settle();
    });

    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Details' }));
    });
    expect(screen.getByText('The read took longer than 5 s and was stopped.')).toBeDefined();
    expect(screen.getByText('req_8f3a91c2')).toBeDefined();
    await act(async () => {
      await userEvent
        .setup()
        .click(screen.getAllByRole('button', { name: 'Try again' })[0] ?? document.body);
    });
    expect(made.history.calls.neighbourhood).toHaveLength(2);
  });

  it('says it shows a past state, and goes back to live with the route’s time taken away', async () => {
    const at = '1699996400000000';
    const made = mount({ params: { ...paramsOf(REQUEST), at } });
    await ready(made);

    const past = document.querySelector('[data-ov-part="notice"]');
    expect(past).toHaveAccessibleDescription(
      expect.stringContaining('This is a past state of the graph, not what is there now.'),
    );
    expect(visible(/past state of the graph/u)).toHaveLength(0);
    expect(made.params().at).toBe(at);
    await act(async () => {
      await userEvent
        .setup()
        .click(screen.getAllByRole('button', { name: 'Back to live' })[0] ?? document.body);
    });

    expect(made.params().at).toBeUndefined();
    expect(made.history.calls.neighbourhood.at(-1)?.request.at).toBe('');
  });

  it('draws a time nobody observed on the canvas itself: a warning with an eye-off glyph before the time, a hatched frame, and every resource drawn as last seen', async () => {
    const at = '1699996400000000';
    const made = mount({ params: { ...paramsOf(REQUEST), at } });
    await ready(made);
    const canvas = document.querySelector('[data-ov-part="graph-canvas"]');
    const states = (): string[] =>
      [...document.querySelectorAll('[data-ov-part="graph-canvas"] g[data-ov-state]')].map(
        (node) => node.getAttribute('data-ov-state') ?? '',
      );
    expect(canvas?.getAttribute('data-ov-time')).toBe('past');
    expect(states()).toContain('present');

    await act(async () => {
      made.history.calls.coverage
        .at(-1)
        ?.resolve(
          coverageResult([
            {
              population: { type: 'widgets', scope: 'region=checkout' },
              firstObserved: '1',
              observedSince: '',
              gaps: [{ from: '1699995000000000', to: '1699997000000000' }],
            },
          ]),
        );
      await settle();
    });

    const notice = document.querySelector('[data-ov-part="notice"]');
    expect(notice?.getAttribute('data-ov-tone')).toBe('warning');
    expect(notice?.querySelector('svg[data-ov-glyph="eye-off"]')).not.toBeNull();
    // Said once: the banner has the glyph beside the time, and the readout under the canvas draws no mark for it.
    expect(
      document.querySelector(
        '[data-ov-part="time-axis"] [data-ov-part="readout"] [data-ov-part="badge"]',
      ),
    ).toBeNull();
    expect(canvas?.getAttribute('data-ov-time')).toBe('gap');
    expect(states().length).toBeGreaterThan(0);
    expect(states().every((state) => state !== 'present')).toBe(true);
    expect(states()).toContain('last-seen');
    // One signal: the nodes that stand carry no clock (the badge circle), and the key names the frame.
    expect(
      document.querySelector(
        '[data-ov-part="graph-canvas"] g[data-ov-state="last-seen"] circle[r="7.5"]',
      ),
    ).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Key' }));
    const key = screen.getByRole('group', { name: 'Key' });
    expect(within(key).getByText('Time not observed')).toBeDefined();
    expect(within(key).queryByText('Exists')).toBeNull();
    fireEvent.click(screen.getByRole('radio', { name: 'Structure' }));
    expect(document.querySelector('[data-ov-part="graph-canvas"]')).toHaveAttribute(
      'data-ov-time',
      'gap',
    );
    expect(states()).toContain('last-seen');
    expect(states()).not.toContain('present');
  });

  it('finds a resource by the start of its name within a kind, and centres on the one chosen: a new entry in the tab’s history', async () => {
    const made = await finding();

    expect(made.history.calls.find.at(-1)?.request).toEqual({
      target: { pluginID: PLUGIN, route: { connection: 'north' } },
      type: 'widgets',
      prefix: '',
      at: '',
      limit: FIND_PAGE,
      cursor: '',
      attributes: ['displayName'],
      includeRemoved: true,
    });
    const other = address('widgets', 'checkout-api', CHECKOUT);
    await act(async () => {
      made.history.calls.find
        .at(-1)
        ?.resolve(
          matches([
            {
              ...match('widgets', 'checkout-api', CHECKOUT),
              attributes: { displayName: 'Checkout' },
            },
          ]),
        );
      await settle();
    });
    // What its plugin calls it, with the id second.
    expect(screen.getByText('Checkout', { exact: true })).toBeDefined();
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: /checkout-api/u }));
    });

    expect(made.params().resource).toBe(keyOf(other));
    expect(made.tabs.canBack()).toBe(true);
  });

  it('says nothing of what the finder finds, and marks how each match stands now when the time shown is a past one', async () => {
    await finding();
    expect(screen.queryByText(/by the start of their name/u)).toBeNull();
    cleanup();

    const made = await finding({ at: '1699996400000000' });
    expect(screen.queryByText(/by the start of their name/u)).toBeNull();
    await act(async () => {
      made.history.calls.find
        .at(-1)
        ?.resolve(
          matches([
            match('widgets', 'old', CHECKOUT, 'removed'),
            match('widgets', 'kept', CHECKOUT),
          ]),
        );
      await settle();
    });

    expect(screen.getByRole('img', { name: 'Removed since' })).toBeDefined();
    expect(
      within(screen.getByRole('list', { name: 'Matching resources' })).getAllByRole('button'),
    ).toHaveLength(2);
  });

  it('adds the next page to the list when asked, and says what the history could not observe', async () => {
    const made = await finding();
    await act(async () => {
      made.history.calls.find
        .at(-1)
        ?.resolve(
          matches([match('widgets', 'aa', CHECKOUT)], 'c1', {
            partial: true,
            unobserved: [],
            unobservedTotal: 1,
          }),
        );
      await settle();
    });
    expect(screen.getByRole('img', { name: 'Partly observed' })).toHaveAccessibleDescription(
      expect.stringContaining('Part of this kind was not observed at this time'),
    );
    expect(visible(/^Part of this kind/u)).toHaveLength(0);

    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Show more' }));
    });
    expect(made.history.calls.find.at(-1)?.request.cursor).toBe('c1');
    await act(async () => {
      made.history.calls.find.at(-1)?.resolve(matches([match('widgets', 'bb', CHECKOUT)]));
      await settle();
    });

    expect(screen.getByRole('button', { name: /^aa/u })).toBeDefined();
    expect(screen.getByRole('button', { name: /^bb/u })).toBeDefined();
    expect(screen.queryByRole('button', { name: 'Show more' })).toBeNull();
  });

  it('says it is still looking while the history keeps stopping before it has looked through everything, and never that nothing matches', async () => {
    const made = await finding();
    await act(async () => {
      made.history.calls.find.at(-1)?.resolve(matches([], 'c1', {}, ['scan']));
      await settle();
    });

    expect(screen.queryByText('No matching ID')).toBeNull();
    expect(screen.getByRole('img', { name: 'Still looking' })).toHaveAccessibleDescription(
      expect.stringContaining(
        '1 page read, and the history has not looked through everything yet.',
      ),
    );
    expect(made.history.calls.find.map((call) => call.request.cursor)).toEqual(['', 'c1']);
  });

  it('stops after the stated number of pages, says so, and keeps looking when the person asks', async () => {
    const made = await finding();
    for (let page = 0; page < FIND_ROUND_PAGES; page += 1) {
      await act(async () => {
        made.history.calls.find[page]?.resolve(matches([], `c${String(page + 1)}`, {}, ['scan']));
        await settle();
      });
    }

    expect(screen.getByRole('img', { name: 'Cut short' })).toHaveAccessibleDescription(
      expect.stringContaining(
        `The search read ${String(FIND_ROUND_PAGES)} pages and stopped before it had looked through all of them.`,
      ),
    );
    expect(screen.queryByText('No matching ID')).toBeNull();
    expect(screen.queryByRole('img', { name: 'Still looking' })).toBeNull();
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Keep looking' }));
    });

    expect(made.history.calls.find).toHaveLength(FIND_ROUND_PAGES + 1);
    expect(made.history.calls.find.at(-1)?.request.cursor).toBe(`c${String(FIND_ROUND_PAGES)}`);
  });

  it('says that nothing matches when the history looked through everything', async () => {
    const made = await finding();
    await act(async () => {
      made.history.calls.find.at(-1)?.resolve(matches([]));
      await settle();
    });

    expect(screen.getByText('No matching ID')).toBeDefined();
  });

  it('says no match for a past time as it does for now, and not that nothing was found at it: the time is the banner’s', async () => {
    const made = await finding({ at: '1699990000000000' });
    await act(async () => {
      made.history.calls.find.at(-1)?.resolve(matches([]));
      await settle();
    });

    expect(screen.getByText('No matching ID')).toBeDefined();
  });

  it('has one switch of the removed resources, which says what the finder finds as it says what the canvas draws', async () => {
    const made = await finding();
    const removed = () => screen.getByRole('switch', { name: 'Show removed resources' });

    expect(screen.queryByRole('switch', { name: 'Include removed resources' })).toBeNull();
    expect(screen.getAllByRole('switch', { name: /removed resources/u })).toHaveLength(1);
    expect(removed().getAttribute('aria-checked')).toBe('true');
    expect(made.history.calls.find.at(-1)?.request).toMatchObject({
      prefix: '',
      attributes: ['displayName'],
      includeRemoved: true,
    });

    await userEvent.setup().click(removed());

    expect(removed().getAttribute('aria-checked')).toBe('false');
    expect(made.history.calls.find.at(-1)?.request).toMatchObject({
      prefix: '',
      attributes: ['displayName'],
      includeRemoved: false,
    });
  });

  it('lists a resource that was removed with when it was, and opens the graph as it was just before, with a banner that says it was removed', async () => {
    const made = await finding();
    const removedAt = '1699990000000000';
    await act(async () => {
      made.history.calls.find
        .at(-1)
        ?.resolve(matches([match('widgets', 'old-api', CHECKOUT, 'removed', { at: removedAt })]));
      await settle();
    });

    const row = screen.getByRole('button', { name: /old-api/u });
    expect(row.textContent).toMatch(/old-api.*checkout · .+/u);
    expect(within(row).getByRole('img', { name: 'Removed' })).toBeDefined();
    await act(async () => {
      await userEvent.setup().click(row);
    });
    expect(made.params().at).toBe('1699989999999999');
    expect(made.params().resource).toBe(keyOf(address('widgets', 'old-api', CHECKOUT)));

    await act(async () => {
      made.history.calls.neighbourhood
        .at(-1)
        ?.resolve(neighbourhood([node('widgets', 'old-api', 0, 'removed', CHECKOUT)]));
      await settle();
    });
    expect(screen.queryByRole('img', { name: /^Removed .+/u })).toBeNull();
    await act(async () => {
      made.history.calls.history
        .at(-1)
        ?.resolve(versions([version('1699980000000000', removedAt, { endReason: 'removed' })]));
      await settle();
    });

    expect(screen.getByRole('img', { name: /^Removed .+/u })).toHaveAccessibleDescription(
      expect.stringMatching(
        /It was removed .+\. What is drawn is what was recorded of it: it can’t be opened live\./u,
      ),
    );
  });

  it('names the tab for the resource it shows', () => {
    const made = mount();
    expect(made.tabs.getSnapshot().tabs[made.tabId]?.face.title).toBe('Graph · w1');
  });

  it('draws the filters’ list: a kind with no resource of it left is a real zero, and an unrecorded relationship is a dimmed row with a crossed eye', async () => {
    const made = mount();
    await ready(
      made,
      READ,
      info({ recording: recording({ unrecordedRelationships: ['selects'] }) }),
    );

    expect(screen.getByRole('checkbox', { name: /^Selects/u }).getAttribute('aria-disabled')).toBe(
      'true',
    );
    expect(
      within(
        screen.getByRole('checkbox', { name: /^Selects/u }).closest('label') as HTMLElement,
      ).getByRole('img', { name: 'Not recorded' }),
    ).toBeDefined();
    expect(screen.getByRole('checkbox', { name: 'owns 2' })).toBeDefined();
  });

  it("holds the word of a resource's details that are on their way in the pending part, so that a quick read never flashes it", async () => {
    const made = mount();
    await ready(made);
    await selectCentre();

    const details = within(screen.getByRole('complementary', { name: 'Details' }));
    expect(details.getByText('Reading…').closest('[data-ov-part="pending"]')).not.toBeNull();
  });

  it('draws a label whose value is not recorded by its key alone, behind a lock, and never as no label', async () => {
    const made = mount();
    await ready(made);
    await selectCentre();
    await act(async () => {
      made.history.calls.history[0]?.resolve(
        versions([
          version('1000000', '', { labels: {}, withheldLabels: ['app.example/api-token'] }),
        ]),
      );
      await settle();
    });

    const details = screen.getByRole('complementary', { name: 'Details' });
    expect(within(details).getByText('app.example/api-token')).toBeDefined();
    expect(
      within(details).getByRole('img', { name: 'Value not kept' }),
    ).toHaveAccessibleDescription(expect.stringContaining('their values are not kept'));
    expect(within(details).queryByText('No labels are recorded.')).toBeNull();
  });

  it('marks a sensitive kind with a shield, and draws no labels and no details for it', async () => {
    const made = mount();
    await ready(
      made,
      READ,
      info({
        recording: recording({
          types: [
            { type: 'widgets', state: 'recording', partial: false, details: 'sensitive' },
            { type: 'sprockets', state: 'recording', partial: false, details: 'recorded' },
          ],
        }),
      }),
    );
    await selectCentre();
    await act(async () => {
      made.history.calls.history[0]?.resolve(versions([version('1000000', '')]));
      await settle();
    });

    const details = screen.getByRole('complementary', { name: 'Details' });
    expect(within(details).getByRole('img', { name: 'Sensitive' })).toHaveAccessibleDescription(
      expect.stringContaining('only its identity and its relationships are recorded'),
    );
    expect(within(details).queryByRole('heading', { name: 'Labels' })).toBeNull();
    expect(within(details).queryByRole('heading', { name: 'Recorded details' })).toBeNull();
  });

  it('says a resource that a relationship only names is not recorded at the time shown, reads no versions of it, and draws no details for it', async () => {
    const made = mount({ params: { ...paramsOf(REQUEST), at: '1699999000000000' } });
    await ready(
      made,
      neighbourhood(
        [
          node('widgets', 'w1', 0, 'live', CHECKOUT, true),
          node('sprockets', 's1', 1, 'removed', [], true),
        ],
        [edge(0, 1)],
      ),
    );

    expect(
      within(screen.getByRole('group', { name: 'Graph status' })).getByRole('img', {
        name: 'Only referenced',
      }),
    ).toHaveAccessibleDescription(expect.stringContaining('the history holds no state of it'));
    await selectCentre();

    const details = screen.getByRole('complementary', { name: 'Details' });
    expect(within(details).getAllByRole('img', { name: 'Only referenced' }).length).toBeGreaterThan(
      0,
    );
    expect(within(details).getByText('Only referenced')).toBeDefined();
    expect(within(details).queryByText('Reading what was recorded…')).toBeNull();
    expect(within(details).queryByRole('heading', { name: 'Labels' })).toBeNull();
    expect(made.history.calls.history).toHaveLength(0);
  });

  it('marks in “What is recorded” what is kept of the resources of each kind, by a glyph for each', async () => {
    const made = mount();
    await ready(made);
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'What is recorded' }));
    });

    const kinds = within(screen.getByRole('list', { name: 'Kinds' }));
    expect(kinds.getAllByRole('img', { name: 'Recording' })).toHaveLength(2);
    expect(kinds.getByRole('img', { name: 'Recorded as met' })).toBeDefined();
    expect(kinds.getByRole('img', { name: 'As last changed' })).toBeDefined();
    expect(kinds.getByRole('img', { name: 'No scope listing' })).toBeDefined();
  });
});

describe('the Graph page while the host has not started to record', () => {
  it('lists each kind with why it is not recorded, where a page that waits for ever would be, and says so in the pane', async () => {
    const made = mount();
    await act(async () => {
      made.history.calls.info[0]?.resolve(
        info({
          recording: recording({
            environment: false,
            types: [
              { type: 'widgets', state: 'unsupportedScope', partial: false },
              { type: 'sprockets', state: 'overLimit', partial: false },
            ],
          }),
        }),
      );
      await settle();
    });
    await act(async () => {
      made.kinds.calls[0]?.resolve(new Map([['widgets', 'Widget']]));
      await settle();
    });

    expect(screen.getAllByText('Can’t record')).toHaveLength(2);
    expect(screen.getByText('Widget')).toBeDefined();
    expect(
      within(screen.getByRole('list', { name: 'Kinds of this connection' }))
        .getAllByRole('img')
        .map((mark) => mark.getAttribute('aria-label')),
    ).toEqual(['Over kind limit', 'No scope listing']);
    expect(screen.getAllByText('Can’t record')).toHaveLength(2);
    expect(screen.queryByText('Not recording')).toBeNull();
  });

  it('says on the screen and in the pane that nothing can be recorded with the connection’s access, though the host names an environment, when every kind is stopped', async () => {
    const made = mount();
    await act(async () => {
      made.history.calls.info[0]?.resolve(
        info({
          recording: recording({
            environment: true,
            types: [
              { type: 'widgets', state: 'stopped', partial: false },
              { type: 'sprockets', state: 'stopped', partial: false },
            ],
          }),
        }),
      );
      await settle();
    });
    await act(async () => {
      made.kinds.calls[0]?.resolve(new Map([['widgets', 'Widget']]));
      await settle();
    });

    expect(screen.getAllByText('No access')).toHaveLength(2);
    expect(screen.getByText('Widget')).toBeDefined();
    expect(
      within(screen.getByRole('list', { name: 'Kinds of this connection' })).getAllByRole('img', {
        name: 'No access',
      }),
    ).toHaveLength(2);
    expect(screen.getAllByText('No access')).toHaveLength(2);
    expect(screen.queryByText('Recording')).toBeNull();
    expect(screen.queryByText('Nothing can be recorded')).toBeNull();
  });

  it('says in the pane how many of the kinds are recorded when some are stopped, and "Recording" only when every kind the host means to record is', async () => {
    const some = mount();
    await act(async () => {
      some.history.calls.info[0]?.resolve(
        info({
          recording: recording({
            environment: true,
            types: [
              { type: 'widgets', state: 'recording', partial: false },
              { type: 'sprockets', state: 'stopped', partial: false },
              { type: 'gadgets', state: 'stopped', partial: false },
            ],
          }),
        }),
      );
      await settle();
    });
    expect(screen.getByText('Recording 1/3')).toBeDefined();
    expect(screen.queryByText('Recording')).toBeNull();
    cleanup();

    // A kind the host never meant to record is not one it fails to record.
    const all = mount();
    await act(async () => {
      all.history.calls.info[0]?.resolve(
        info({
          recording: recording({
            environment: true,
            types: [
              { type: 'widgets', state: 'recording', partial: false },
              { type: 'gadgets', state: 'unsupportedScope', partial: false },
            ],
          }),
        }),
      );
      await settle();
    });
    expect(screen.getByText('Recording')).toBeDefined();
    cleanup();

    const starting = mount();
    await act(async () => {
      starting.history.calls.info[0]?.resolve(
        info({
          recording: recording({
            environment: true,
            types: [
              { type: 'widgets', state: 'starting', partial: false },
              { type: 'sprockets', state: 'stopped', partial: false },
            ],
          }),
        }),
      );
      await settle();
    });
    expect(screen.getByText('Starting')).toBeDefined();
    expect(screen.queryByText('Recording')).toBeNull();
  });

  it('does not say recording of a connection whose kinds are listed only in part, and says so beside each kind', async () => {
    const made = mount();
    await act(async () => {
      made.history.calls.info[0]?.resolve(
        info({
          recording: recording({
            environment: true,
            types: [
              { type: 'widgets', state: 'incomplete', partial: false },
              { type: 'sprockets', state: 'stopped', partial: false },
            ],
          }),
        }),
      );
      await settle();
    });
    await act(async () => {
      made.kinds.calls[0]?.resolve(new Map([['widgets', 'Widget']]));
      await settle();
    });

    expect(screen.getAllByText('No access')).toHaveLength(2);
    expect(
      within(screen.getByRole('list', { name: 'Kinds of this connection' })).getByRole('img', {
        name: 'Partly listed',
      }),
    ).toBeDefined();
    expect(screen.queryByText('Recording')).toBeNull();
    cleanup();

    const some = mount();
    await act(async () => {
      some.history.calls.info[0]?.resolve(
        info({
          recording: recording({
            environment: true,
            types: [
              { type: 'widgets', state: 'recording', partial: false },
              { type: 'sprockets', state: 'incomplete', partial: false },
            ],
          }),
        }),
      );
      await settle();
    });
    expect(screen.getByText('Recording 1/2')).toBeDefined();
  });

  it('says in the pane that recording is starting, not that it is off, while the host has not named the environment', async () => {
    const made = mount();
    await act(async () => {
      made.history.calls.info[0]?.resolve(info({ recording: recording({ environment: false }) }));
      await settle();
    });

    expect(screen.getByText('Starting')).toBeDefined();
    expect(screen.queryByText('Not recording')).toBeNull();
  });

  it('says in the pane, once, that the history is being cleared, in the one word and with the glyph of a clearing, and not that it is starting or that nothing was recorded yet', async () => {
    const made = mount();
    await act(async () => {
      made.history.calls.info[0]?.resolve(
        info({
          recording: recording({
            environment: false,
            clearing: true,
            types: [{ type: 'widgets', state: 'starting', partial: false }],
          }),
        }),
      );
      await settle();
    });

    expect(
      screen.getAllByText('Clearing'),
      'the pane says it, and the rail does not say it twice',
    ).toHaveLength(1);
    expect(screen.queryByText('Starting')).toBeNull();
    expect(screen.queryByText('Nothing recorded yet')).toBeNull();
    expect(screen.queryByText('Not recording')).toBeNull();
    expect(document.querySelector('[data-ov-glyph="loader-circle"]')).not.toBeNull();
  });

  it('says nothing of a failure when the history is cleared while the rail lists: the rail goes quiet, the name that was typed stays, and the list comes back by itself when the host says the kind records', async () => {
    const made = await finding();
    const searchbox = () => screen.getByRole<HTMLInputElement>('searchbox', { name: 'Find by ID' });
    await act(async () => {
      await userEvent.setup().type(searchbox(), 'c');
    });
    await act(async () => {
      made.timers.rest();
      await settle();
    });
    expect(made.history.calls.find.at(-1)?.request).toMatchObject({ prefix: 'c' });

    // The host closes the history for the clearing, and the list that was asked for is refused before the page knows it.
    await act(async () => {
      made.history.bindings.signal({ recording: true });
      made.history.calls.find.at(-1)?.reject(NOT_FOUND);
      await settle();
    });
    expect(screen.queryByText('List failed')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();

    // The host says it is clearing: the pane says so once, and the rail draws nothing.
    await act(async () => {
      made.history.calls.info
        .at(-1)
        ?.resolve(
          info({
            recording: recording({
              environment: false,
              clearing: true,
              cleared: '1772366400000000',
            }),
          }),
        );
      await settle();
    });
    expect(screen.getAllByText('Clearing')).toHaveLength(1);
    expect(screen.queryByText('List failed')).toBeNull();
    expect(screen.queryByRole('searchbox', { name: 'Find by ID' })).toBeNull();
    expectNoProse(document.body, { ignore: '[data-ov-part="graph-canvas"] [aria-live]' });

    // The history is open again and the kind is being listed: nothing is asked of it, and the rail says what the host says of it by a mark.
    const finds = made.history.calls.find.length;
    await act(async () => {
      made.history.bindings.signal({ recording: true });
      await settle();
    });
    await act(async () => {
      made.history.calls.info.at(-1)?.resolve(
        info({
          recording: recording({
            cleared: '1772366400000000',
            types: [
              { type: 'widgets', state: 'starting', partial: false },
              { type: 'sprockets', state: 'recording', partial: false },
            ],
          }),
        }),
      );
      await settle();
    });
    await act(async () => {
      made.kinds.calls.at(-1)?.resolve(new Map([['widgets', 'Widget']]));
      await settle();
    });
    expect(searchbox().value, 'what the person typed is theirs').toBe('c');
    expect(
      within(screen.getByRole('region', { name: 'Find by ID' })).getByRole('img', {
        name: 'Starting',
      }),
    ).toBeDefined();
    expect(made.history.calls.find).toHaveLength(finds);
    expect(screen.queryByText('List failed')).toBeNull();
    expectNoProse(document.body, { ignore: '[data-ov-part="graph-canvas"] [aria-live]' });

    // The kind records: the list comes back by itself, for the name that was typed.
    await act(async () => {
      made.history.bindings.signal({ recording: true });
      await settle();
    });
    await act(async () => {
      made.history.calls.info
        .at(-1)
        ?.resolve(info({ recording: recording({ cleared: '1772366400000000' }) }));
      await settle();
    });
    expect(made.history.calls.find.at(-1)?.request).toMatchObject({ type: 'widgets', prefix: 'c' });
    await act(async () => {
      made.history.calls.find
        .at(-1)
        ?.resolve(matches([match('widgets', 'checkout-api', CHECKOUT)]));
      await settle();
    });
    expect(screen.getByRole('button', { name: /checkout-api/u })).toBeDefined();
    expect(screen.queryByText('List failed')).toBeNull();
    expect(searchbox().value).toBe('c');
    expectNoProse(document.body, { ignore: '[data-ov-part="graph-canvas"] [aria-live]' });
  });

  it('offers to connect a connection that is not connected, shows the start while it runs, and says why it failed', async () => {
    // Held: a person disconnected it, so the page waits for their press.
    const away = mount({
      connections: [{ ...connection(CONNECTION, 'disconnected'), held: true }],
    });
    await act(async () => {
      away.history.calls.info[0]?.resolve(info({ recording: recording({ connected: false }) }));
      await settle();
    });
    expect(screen.getByText('Not connected')).toBeDefined();

    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Connect' }));
    expect(away.connections.starts.map(({ plugin, key }) => ({ plugin, key }))).toEqual([
      { plugin: PLUGIN, key: CONNECTION },
    ]);

    await act(async () => {
      away.connections.set({ connections: [connection(CONNECTION, 'connecting')] });
      await settle();
    });
    expect(screen.getByText('Connecting')).toBeDefined();
    expect(screen.queryByRole('button', { name: 'Connect' })).toBeNull();

    await act(async () => {
      away.connections.set({
        connections: [
          { ...connection(CONNECTION, 'unreachable'), reason: 'The server did not answer.' },
        ],
      });
      await settle();
    });
    expect(screen.getByText('Could not connect')).toBeDefined();
    expect(screen.getByText('The server did not answer.')).toBeDefined();
    expect(screen.getByRole('button', { name: 'Connect' })).toBeDefined();
  });

  it('says in the pane that it records when the connection is connected, and that it does not record when history is off', async () => {
    const away = mount();
    await act(async () => {
      away.history.calls.info[0]?.resolve(info({ recording: recording({ connected: false }) }));
      await settle();
    });
    expect(screen.getByText('Recording when connected')).toBeDefined();
    cleanup();

    const idle = mount();
    await act(async () => {
      idle.history.calls.info[0]?.resolve(off());
      await settle();
    });
    expect(screen.getByText('Not recording')).toBeDefined();
  });
});

describe('the Graph page: the axis and what was left out', () => {
  it('draws no axis, no steps and no comparison while no resource is centred: there is no time to move yet', async () => {
    const made = mount({ params: { plugin: PLUGIN, connection: 'north' } });
    await act(async () => {
      made.history.calls.info[0]?.resolve(info());
      await settle();
    });

    expect(screen.queryByRole('img', { name: 'Choose a resource' })).toBeNull();
    expect(screen.queryByRole('group', { name: 'Time axis' })).toBeNull();
    expect(screen.queryByRole('combobox', { name: 'Steps from the centre' })).toBeNull();
    expect(screen.queryByRole('switch', { name: 'Compare two times' })).toBeNull();
    expect(screen.queryByRole('radio', { name: 'Structure' })).toBeNull();
  });

  const JOINED = joinsAnswer([['owns', 'widgets', 'sprockets', false, 9]]);

  /** A page on a connection with nothing centred, answered what it records, the names of its kinds, what the history holds and how the kinds are joined: as the test says, or as an ordinary connection's. */
  async function firstOpen(
    answers: {
      readonly info?: GraphHistoryInfo;
      readonly catalog?: GraphCatalogResult;
      readonly joins?: GraphStatementResult | 'fail';
    } = {},
  ): Promise<Mounted> {
    const made = mount({ params: { plugin: PLUGIN, connection: 'north' } });
    await act(async () => {
      made.history.calls.info[0]?.resolve(answers.info ?? info());
      await settle();
    });
    await act(async () => {
      made.kinds.calls[0]?.resolve(
        new Map([
          ['widgets', 'Widget'],
          ['sprockets', 'Sprocket'],
          ['gadgets', 'Gadget'],
        ]),
      );
      made.history.calls.catalog[0]?.resolve(answers.catalog ?? catalogOf());
      if (answers.joins === 'fail') {
        made.history.calls.joins[0]?.reject(new Error('boom'));
      } else {
        made.history.calls.joins[0]?.resolve(answers.joins ?? JOINED);
      }

      await settle();
    });
    return made;
  }

  /** What a surface of the map says: no sentence, and every tip a name. */
  const NO_PROSE = {
    ignore: '[data-ov-part="graph-canvas"] [aria-live]',
    tips: true,
    names: TIP_NAMES,
  } as const;

  /** The kind at the centre of the map is chosen, as the keyboard chooses it. */
  async function chooseCentre(): Promise<void> {
    screen.getByRole('group', { name: /^Map of / }).focus();
    await act(async () => {
      await userEvent.setup().keyboard('{Enter}');
    });
  }

  it('draws the first open: the map of the kinds, the card of the connection with nothing to close, and no sentence', async () => {
    await firstOpen();

    expect(
      screen.getByRole('group', { name: /^Map of 2 kinds and 1 relationship\./u }),
    ).toBeDefined();
    const card = within(screen.getByRole('complementary', { name: 'Details' }));
    expect(card.getByRole('heading', { name: 'North' })).toBeDefined();
    // Recording is the dot, as the rail draws it, and its word.
    expect(card.getByRole('img', { name: 'Recording' })).toBeDefined();
    expect(card.getByText('Recording')).toBeDefined();
    expect(card.getByText('15')).toBeDefined();
    expect(card.queryByRole('button', { name: 'Close' })).toBeNull();
    expectNoProse(document.body, {
      ignore: '[data-ov-part="graph-canvas"] [aria-live]',
      tips: true,
      names: TIP_NAMES,
    });
  });

  it('says on the closed toggle that a kind chosen on the map has a card', async () => {
    vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(DETAILS_ROOM - 1);
    await firstOpen();
    expect(screen.getByRole('button', { name: 'Details pane' })).toBeDefined();
    await chooseCentre();
    expect(screen.queryByRole('complementary', { name: 'Details' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Details pane: selection' })).toBeDefined();
  });

  it('chooses a kind on the map: its card says its token and count, the finder lists its resources 50 to a page, and choosing one centres Explore', async () => {
    const made = await firstOpen();
    screen.getByRole('group', { name: /^Map of / }).focus();
    await act(async () => {
      await userEvent.setup().keyboard('{Enter}');
    });

    const card = within(screen.getByRole('complementary', { name: 'Details' }));
    expect(card.getByRole('heading', { name: 'Widget' })).toBeDefined();
    expect(card.getByText('widgets')).toBeDefined();
    expect(made.history.calls.find[0]?.request).toMatchObject({
      type: 'widgets',
      prefix: '',
      limit: FIND_PAGE,
    });
    expectNoProse(document.body, {
      ignore: '[data-ov-part="graph-canvas"] [aria-live]',
      tips: true,
      names: TIP_NAMES,
    });

    await act(async () => {
      made.history.calls.find[0]?.resolve(matches([match('widgets', 'w1', CHECKOUT)]));
      await settle();
    });
    await act(async () => {
      await userEvent
        .setup()
        .click(within(screen.getByRole('region', { name: 'Find by ID' })).getByText('w1'));
    });

    expect(made.params().resource).toBe(keyOf(address('widgets', 'w1', CHECKOUT)));
  });

  /** The kind of the map is chosen (the centre of it), the finder answers one resource, and choosing it centres Explore. */
  async function centredFromTheMap(made: Mounted): Promise<void> {
    screen.getByRole('group', { name: /^Map of / }).focus();
    await act(async () => {
      await userEvent.setup().keyboard('{Enter}');
    });
    await act(async () => {
      made.history.calls.find[0]?.resolve(matches([match('widgets', 'w1', CHECKOUT)]));
      await settle();
    });
    await act(async () => {
      await userEvent
        .setup()
        .click(within(screen.getByRole('region', { name: 'Find by ID' })).getByText('w1'));
    });
    await act(async () => {
      made.history.calls.neighbourhood[0]?.resolve(READ);
      await settle();
    });
  }

  it('lists the resources centred earlier in the window under the card of the connection, as links that centre them again', async () => {
    const made = await firstOpen();
    expect(
      within(screen.getByRole('complementary', { name: 'Details' })).queryByRole('heading', {
        name: 'Recent',
      }),
    ).toBeNull();
    await centredFromTheMap(made);
    // Back to the map: the kind stays chosen, and closing its card leaves the card of the connection.
    await act(async () => {
      made.tabs.back(made.tabId);
      await settle();
    });
    await act(async () => {
      await userEvent
        .setup()
        .click(
          within(screen.getByRole('complementary', { name: 'Details' })).getByRole('button', {
            name: 'Close',
          }),
        );
    });

    const card = within(screen.getByRole('complementary', { name: 'Details' }));
    expect(card.getByRole('heading', { name: 'Recent' })).toBeDefined();
    expect(card.getAllByRole('link')).toHaveLength(1);
    expectNoProse(document.body, {
      ignore: '[data-ov-part="graph-canvas"] [aria-live]',
      tips: true,
      names: TIP_NAMES,
    });
    await act(async () => {
      await userEvent.setup().click(card.getByRole('link', { name: /w1/u }));
    });
    expect(made.params().resource).toBe(keyOf(address('widgets', 'w1', CHECKOUT)));
  });

  it('copies the token of the chosen kind from its card', async () => {
    const user = userEvent.setup();
    await firstOpen();
    screen.getByRole('group', { name: /^Map of / }).focus();
    await act(async () => {
      await user.keyboard('{Enter}');
    });
    await act(async () => {
      await user.click(
        within(screen.getByRole('complementary', { name: 'Details' })).getByRole('button', {
          name: /^Copy/u,
        }),
      );
    });

    expect(await navigator.clipboard.readText()).toBe('widgets');
  });

  it('marks what the map may get wrong with a glyph and a name each, and a tip that is the name: a list the history cut, part not observed, how the kinds are joined not read', async () => {
    await firstOpen({
      catalog: catalogOf({
        truncation: { truncated: true, causes: ['rows'] },
        coverage: { ...COMPLETE, partial: true },
      }),
      joins: 'fail',
    });

    for (const name of ['Not all listed', 'Partly observed', 'Joins not read']) {
      expect(screen.getByRole('img', { name }).getAttribute('data-ov-tip'), name).toBe(name);
    }

    expectNoProse(document.body, NO_PROSE);
  });

  it('marks that the history stopped looking before it knew which way some relationships read with the mark of what was partly observed, and no sentence', async () => {
    await firstOpen({
      joins: joinsAnswer([['owns', 'widgets', 'sprockets', null, 9, false]], {
        meta: { truncated: ['scan'] },
      }),
    });

    expect(screen.getByRole('img', { name: 'Partly observed' }).getAttribute('data-ov-tip')).toBe(
      'Partly observed',
    );
    expectNoProse(document.body, NO_PROSE);
  });

  it('draws the card of a kind that is starting with its status and no count, and the card of a kind that a relationship only names with the dotted ring', async () => {
    await firstOpen({
      info: info({
        recording: recording({ types: [{ type: 'widgets', state: 'starting', partial: false }] }),
      }),
      catalog: catalogOf({ types: [], relationships: [] }),
      joins: joinsAnswer([]),
    });
    await chooseCentre();
    const starting = within(screen.getByRole('complementary', { name: 'Details' }));
    expect(starting.getByRole('heading', { name: 'Widget' })).toBeDefined();
    expect(starting.getByText('Starting', { selector: '[data-ov-role="progress"]' })).toBeDefined();
    expect(starting.queryByText('Count')).toBeNull();
    expectNoProse(document.body, NO_PROSE);

    cleanup();
    await firstOpen({
      catalog: catalogOf({
        types: [{ name: 'widgets', count: 0 }],
        relationships: [{ name: 'owns', count: 3 }],
      }),
      joins: joinsAnswer([['owns', 'widgets', 'gadgets', false, 3]]),
    });
    await chooseCentre();
    const named = within(screen.getByRole('complementary', { name: 'Details' }));
    expect(named.getByRole('heading', { name: 'Gadget' })).toBeDefined();
    expect(named.getByRole('img', { name: 'Not recorded' }).getAttribute('data-ov-tip')).toBe(
      'Not recorded',
    );
    expect(named.queryByText('Count')).toBeNull();
    expectNoProse(document.body, NO_PROSE);
  });

  it('says that the label keys of a kind could not be read with a mark and a name, and not that it has none', async () => {
    const made = await firstOpen();
    await chooseCentre();
    await act(async () => {
      made.history.calls.carriers[0]?.reject(new Error('boom'));
      await settle();
    });

    const card = within(screen.getByRole('complementary', { name: 'Details' }));
    expect(card.getByRole('img', { name: 'Not read' }).getAttribute('data-ov-tip')).toBe(
      'Not read',
    );
    expectNoProse(document.body, NO_PROSE);
  });

  it('says that a read again of the map failed with a banner of a title and a way out, and keeps the map', async () => {
    const made = await firstOpen();
    await act(async () => {
      made.history.bindings.signal({ data: true });
      await settle();
    });
    await act(async () => {
      made.history.calls.catalog[1]?.reject(new Error('boom'));
      await settle();
    });

    const banner = screen.getByText('Read failed').closest('[data-ov-part="notice"]');
    expect(banner).not.toBeNull();
    expect(within(banner as HTMLElement).getByRole('button')).toBeDefined();
    expect(screen.getByRole('group', { name: /^Map of / })).toBeDefined();
    expectNoProse(document.body, NO_PROSE);
  });

  it('marks that the graph goes on beyond the steps asked for by a plus, with no banner: the steps are the select’s to change', async () => {
    const made = mount();
    await ready(
      made,
      neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)], [], {}, ['depth']),
    );

    expect(
      within(screen.getByRole('group', { name: 'Graph status' })).getByRole('img', {
        name: 'More beyond',
      }),
    ).toBeDefined();
    expect(document.querySelector('[data-ov-part="notice"]')).toBeNull();
    expect(screen.queryByText(/Some are left out/u)).toBeNull();
  });
});

describe('the Graph page: the axis of a young history', () => {
  it('offers all of a history that is ten minutes old, with its age, and no preset that would show the same', async () => {
    const made = mount();
    await ready(
      made,
      READ,
      info({ historyStart: String(BigInt(NOW_MS) * 1000n - 10n * 60_000_000n) }),
    );

    expect(screen.getByRole('radio', { name: 'All · 10 min' })).toBeDefined();
    expect(screen.queryByRole('radio', { name: '7 d' })).toBeNull();
    expect(screen.queryByRole('radio', { name: '24 h' })).toBeNull();
  });
});

describe('the Graph page: what the history could not date', () => {
  it('says a resource was recorded some time between two moments when the history found it after a gap, and that a bound on the answer left gaps unread', async () => {
    const made = mount();
    await ready(made);
    await selectCentre();
    await act(async () => {
      made.history.calls.history[0]?.resolve(
        scanned(versions([version('1699999000000000', '', { fromGap: '1699998000000000' })])),
      );
      await settle();
    });

    const details = screen.getByRole('complementary', { name: 'Details' });
    expect(within(details).getByText(/^~ .+ – .+$/u)).toBeDefined();
    expect(within(details).getByRole('img', { name: 'Times approximate' })).toBeDefined();
  });

  it('says a removed resource went some time between two moments when its last version ended after a gap', async () => {
    const made = mount({ params: { ...paramsOf(REQUEST), at: '1699996400000000' } });
    await ready(
      made,
      neighbourhood(
        [node('widgets', 'w1', 0, 'removed', CHECKOUT), node('sprockets', 's1', 1)],
        [edge(0, 1)],
      ),
    );
    await selectCentre();
    const ended = versions([
      version('1699990000000000', '1699999000000000', {
        endReason: 'removed',
        toGap: '1699998000000000',
      }),
    ]);
    await act(async () => {
      for (const call of made.history.calls.history) {
        call.resolve(ended);
      }

      await settle();
    });

    expect(
      within(screen.getByRole('complementary', { name: 'Details' })).getByRole('img', {
        name: /^Removed /,
      }),
    ).toHaveAccessibleDescription(
      expect.stringMatching(/It was removed some time between .+ and .+\./u),
    );
  });

  it('lists a change found after a gap as found after a gap, time unknown, in the axis as a list', async () => {
    const made = mount();
    await ready(made);
    await act(async () => {
      made.history.calls.changes[0]?.resolve(changes(['1699999000000000'], '', '1699998000000000'));
      await settle();
    });
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Show as a list' }));
    });

    expect(
      within(screen.getByRole('region', { name: 'The time axis as a list' })).getByText(
        /^Found after a gap, time unknown, from /u,
      ),
    ).toBeDefined();
  });

  it('says the bars of a range may place a change later than it happened when the read of the changes named the bound on its work', async () => {
    const made = mount();
    await ready(made);
    await act(async () => {
      made.history.calls.changes[0]?.resolve(scanned(changes(['1699999000000000'])));
      await settle();
    });

    expect(
      within(screen.getByRole('group', { name: 'Graph status' })).getByRole('img', {
        name: 'Times approximate',
      }),
    ).toHaveAccessibleDescription(
      expect.stringContaining(
        'The history did not read every gap in what it observed for this range',
      ),
    );
  });
});

describe('the Graph page: the History view', () => {
  const NEWEST = version('1699999000000000', '', {
    labels: { app: 'checkout', tier: 'web' },
    withheldLabels: ['owner'],
  });
  const OLDER = version('1699990000000000', '1699999000000000', {
    labels: { app: 'checkout' },
    withheldLabels: [],
  });

  /** The page on the History view of the centre, with its versions and gaps answered. */
  async function listed(
    read: GraphHistoryResult = versions([NEWEST, OLDER]),
    options: { readonly actionStore?: ActionStore } = {},
  ): Promise<Mounted> {
    const made = mount({ params: { ...paramsOf(REQUEST), view: 'history' }, ...options });
    await act(async () => {
      made.history.calls.info[0]?.resolve(info());
      await settle();
    });
    await act(async () => {
      made.history.calls.history[0]?.resolve(read);
      made.history.calls.coverage[0]?.resolve(coverageResult([]));
      await settle();
    });
    return made;
  }

  it('lists the versions of the resource, and says the current one in full: what changed from the one before it, a label held by name only as a lock', async () => {
    await listed();

    expect(screen.getByRole('tab', { name: 'History', selected: true })).toBeDefined();
    expect(
      screen.getByRole('listbox', { name: /^Versions of .+ w1, newest first$/u }),
    ).toBeDefined();
    const pane = within(screen.getByRole('complementary', { name: 'Version details' }));
    expect(pane.getByRole('heading', { name: 'Changed' })).toBeDefined();
    expect(pane.getByText('Current version')).toBeDefined();
    expect(pane.getAllByRole('img', { name: /Value not kept/u }).length).toBeGreaterThan(0);
    // What a version does not hold is said nowhere on the pane.
    expect(visible(/does not hold the relationships/u)).toHaveLength(0);
  });

  it('shows terminal actions with the actor and evidence separate from the outcome', async () => {
    const made = await listed(versions([{ ...NEWEST, incarnation: 'uid-1' }]));
    const actions = within(screen.getByRole('region', { name: 'Actions' }));
    expect(actions.getByText('Reading actions')).toBeDefined();
    await act(async () => {
      made.history.calls.actionRuns[0]?.resolve({
        runs: [
          actionRun('widget.repair', {
            actorKind: 'agent',
            sessionLabel: 'a1b2c3d4',
            outcome: 'unknown',
            role: 'affected',
            disposition: 'uncertain',
            incomplete: true,
          }),
          actionRun('widget.delete', { finished: '1700000001000000', outcome: 'denied' }),
          actionRun('widget.fix', { actorKind: 'automation', sessionLabel: 'grant-00' }),
          actionRun('widget.future', { actorKind: 'future' as never, sessionLabel: 'private' }),
          actionRun('widget.population', { role: '' }),
        ],
        next: '',
        skipped: [],
      });
      await settle();
    });

    const list = within(actions.getByRole('list', { name: 'Action runs' }));
    const [repair, remove, fix, future, population] = list
      .getAllByRole('listitem')
      .map((item) => within(item));
    expect(repair?.getByText('widget.repair')).toBeDefined();
    expect(repair?.getByText('Agent · a1b2c3d4')).toBeDefined();
    expect(repair?.getByText(/^Finished .*:22$/u)).toBeDefined();
    expect(repair?.getByText('Unknown')).toBeDefined();
    expect(repair?.getByText('Uncertain effect')).toBeDefined();
    expect(repair?.getByText('Incomplete evidence')).toBeDefined();
    expect(remove?.getByText('widget.delete')).toBeDefined();
    expect(remove?.getByText('Person')).toBeDefined();
    expect(remove?.getByText('Denied')).toBeDefined();
    expect(remove?.queryByText('Uncertain effect')).toBeNull();
    expect(fix?.getByText('Automation · grant-00')).toBeDefined();
    expect(future?.getByText('—')).toBeDefined();
    expect(future?.queryByText(/Person|private/u)).toBeNull();
    expect(population?.getByText('widget.population')).toBeDefined();
    expect(population?.queryByText(/Affected|Target|Uncertain effect/u)).toBeNull();
    expectNoProse(screen.getByRole('region', { name: 'Actions' }));
  });

  it('titles a page of runs from one catalog read, and says which action is offered no longer', async () => {
    const load = vi.fn(async () => [
      {
        id: 'widget.repair',
        label: 'Repair',
        description: '',
        icon: '',
        scope: 'instance' as const,
        streaming: false,
        effect: 'write' as const,
      },
    ]);
    const made = await listed(versions([{ ...NEWEST, incarnation: 'uid-1' }]), {
      actionStore: createActionStore(load),
    });
    const actions = within(screen.getByRole('region', { name: 'Actions' }));

    await act(async () => {
      const runs = Array.from({ length: 48 }, (_, index) =>
        actionRun('widget.repair', { runID: `run-${String(index)}`, role: 'target' }),
      );
      runs.push(
        actionRun('widget.gone', { role: 'target' }),
        actionRun('widget.elsewhere', { role: 'affected' }),
      );
      made.history.calls.actionRuns[0]?.resolve({ runs, next: '', skipped: [] });
      await settle();
    });

    expect(actions.getAllByText('Repair')).toHaveLength(48);
    expect(actions.getByText('widget.gone (no longer offered)')).toBeDefined();
    expect(actions.getByText('widget.elsewhere')).toBeDefined();
    expect(load).toHaveBeenCalledTimes(1);
  });

  it('shows the ids when the catalog of the type is not read, and asks once', async () => {
    const load = vi.fn(async (): Promise<never> => {
      throw new Error('unreachable');
    });
    const made = await listed(versions([{ ...NEWEST, incarnation: 'uid-1' }]), {
      actionStore: createActionStore(load),
    });
    const actions = within(screen.getByRole('region', { name: 'Actions' }));

    await act(async () => {
      made.history.calls.actionRuns[0]?.resolve({
        runs: [actionRun('widget.repair', { role: 'target' })],
        next: '',
        skipped: [],
      });
      await settle();
    });

    expect(actions.getByText('widget.repair')).toBeDefined();
    expect(load).toHaveBeenCalledTimes(1);
  });

  it('distinguishes an unread identity from the absence of action runs', async () => {
    const made = await listed();
    const actions = within(screen.getByRole('region', { name: 'Actions' }));
    expect(actions.getByText('No recorded identity')).toBeDefined();
    expect(actions.queryByText('No action runs')).toBeNull();
    expect(made.history.calls.actionRuns).toHaveLength(0);
  });

  it('uses the action cursor, keeps the first page on a failed next page, and retries that cursor', async () => {
    const made = await listed(versions([{ ...NEWEST, incarnation: 'uid-1' }]));
    const actions = within(screen.getByRole('region', { name: 'Actions' }));
    const user = userEvent.setup();
    await act(async () => {
      made.history.calls.actionRuns[0]?.resolve({
        runs: [actionRun('widget.repair')],
        next: 'next-actions',
        skipped: [],
      });
      await settle();
    });
    await user.click(actions.getByRole('button', { name: 'Load more actions' }));
    expect(made.history.calls.actionRuns[1]?.request).toMatchObject({
      cursor: 'next-actions',
      target: { reference: { incarnation: 'uid-1' } },
    });
    expect(made.history.calls.history).toHaveLength(1);

    await act(async () => {
      made.history.calls.actionRuns[1]?.reject(new Error('Connection interrupted'));
      await settle();
    });
    expect(actions.getByText('More actions not read')).toBeDefined();
    expect(actions.getByText('widget.repair')).toBeDefined();
    await user.click(actions.getByRole('button', { name: 'Retry actions' }));
    expect(made.history.calls.actionRuns[2]?.request.cursor).toBe('next-actions');

    await act(async () => {
      made.history.calls.actionRuns[2]?.resolve({
        runs: [
          actionRun('widget.create', { finished: '1699999999000000', started: '1699999998000000' }),
        ],
        next: '',
        skipped: [],
      });
      await settle();
    });
    expect(actions.getByText('widget.repair')).toBeDefined();
    expect(actions.getByText('widget.create')).toBeDefined();
    expect(actions.queryByRole('button', { name: 'Load more actions' })).toBeNull();
  });

  it.each([
    ['forbidden', 403],
    ['unauthorized', 401],
  ] as const)(
    'does not keep an earlier action page or reveal details on a %s refusal',
    async (code, status) => {
      const made = await listed(versions([{ ...NEWEST, incarnation: 'uid-1' }]));
      const actions = within(screen.getByRole('region', { name: 'Actions' }));
      const user = userEvent.setup();
      await act(async () => {
        made.history.calls.actionRuns[0]?.resolve({
          runs: [actionRun('widget.repair')],
          next: 'next-actions',
          skipped: [],
        });
        await settle();
      });
      await user.click(actions.getByRole('button', { name: 'Load more actions' }));
      await act(async () => {
        made.history.calls.actionRuns[1]?.reject({
          type: `omniview:resource/${code}`,
          title: 'Access denied',
          status,
          detail: 'Private resource name',
        });
        await settle();
      });

      expect(actions.getByText('Actions not read')).toBeDefined();
      expect(actions.queryByText('Private resource name')).toBeNull();
      expect(actions.queryByText('widget.repair')).toBeNull();
      expect(actions.queryByText('No action runs')).toBeNull();
      await user.click(actions.getByRole('button', { name: 'Retry actions' }));
      expect(made.history.calls.actionRuns[2]?.request.cursor).toBe('');
    },
  );

  it('says the first version recorded has nothing before it to compare with, by a glyph and two words, when it is chosen', async () => {
    await listed();
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('option', { name: /First recorded/u }));
    });

    const pane = within(screen.getByRole('complementary', { name: 'Version details' }));
    expect(pane.getByText('First version')).toBeDefined();
    expect(
      pane.getByText('First version').closest('[aria-describedby]'),
    ).toHaveAccessibleDescription(
      'Nothing was recorded before it, so there is nothing to compare it with.',
    );
    expect(visible(/Nothing was recorded before it/u)).toHaveLength(0);
    expect(pane.queryByRole('heading', { name: 'Details' })).toBeNull();
  });

  it('shows the graph at the time the version began, which leaves History for Explore at that time and writes it to the route', async () => {
    const made = await listed();
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Show graph' }));
    });

    expect(made.params()).toMatchObject({ at: '1699999000000000' });
    expect(made.params().view).toBeUndefined();
    expect(screen.getByRole('tab', { name: 'Explore', selected: true })).toBeDefined();
  });

  it('opens History from the strip of views and writes the view to the route, and Explore takes it out again', async () => {
    const made = mount();
    await ready(made);
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('tab', { name: 'History' }));
    });

    expect(made.params()).toMatchObject({ view: 'history' });
    expect(made.history.calls.history).toHaveLength(1);
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('tab', { name: 'Explore' }));
    });
    expect(made.params().view).toBeUndefined();
  });

  it('says the versions could not be read, with a way to ask again, and not that there are none', async () => {
    const made = mount({ params: { ...paramsOf(REQUEST), view: 'history' } });
    await act(async () => {
      made.history.calls.info[0]?.resolve(info());
      await settle();
    });
    await act(async () => {
      made.history.calls.history[0]?.reject(new Error('boom'));
      await settle();
    });

    expect(screen.getByRole('button', { name: /retry|try again/iu })).toBeDefined();
    expect(screen.queryByRole('listbox')).toBeNull();
  });

  it('says the gaps could not be read, which is unknown and not absent, while the versions are listed', async () => {
    const made = mount({ params: { ...paramsOf(REQUEST), view: 'history' } });
    await act(async () => {
      made.history.calls.info[0]?.resolve(info());
      await settle();
    });
    await act(async () => {
      made.history.calls.history[0]?.resolve(versions([NEWEST, OLDER]));
      made.history.calls.coverage[0]?.reject(new Error('boom'));
      await settle();
    });

    expect(
      screen.getByText(/^The gaps in what was observed couldn’t be read/u).closest('[hidden]'),
    ).not.toBeNull();
    expect(screen.getByText('Gaps not read')).toBeDefined();
    expect(screen.getByRole('listbox', { name: /^Versions of/u })).toBeDefined();
  });

  it('lists the newest versions and offers the older ones when the history holds more, and asks for them with the cursor', async () => {
    const made = await listed({ ...versions([NEWEST]), next: 'page-2' });
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: /^Load more/u }));
    });

    expect(made.history.calls.history[1]?.request).toMatchObject({ cursor: 'page-2' });
  });
});

describe('the Graph page: no sentence in the History view', () => {
  // The same limit as the rest of the page: at most four words in a text node and eight in a banner. A version is a time, a title of a word or two, and the facts that changed; what is not known is a hatch, a tilde, a glyph and a count, and its words are tips.
  const noProse = (): void => {
    expectNoProse(document.body, { ignore: '[data-ov-part="graph-canvas"] [aria-live]' });
  };

  async function inHistory(
    read: GraphHistoryResult,
    coverage = coverageResult([]),
  ): Promise<Mounted> {
    const made = mount({ params: { ...paramsOf(REQUEST), view: 'history' } });
    await act(async () => {
      made.history.calls.info[0]?.resolve(info());
      await settle();
    });
    await act(async () => {
      made.history.calls.history[0]?.resolve(read);
      made.history.calls.coverage[0]?.resolve(coverage);
      await settle();
    });
    return made;
  }

  const GAPPED = coverageResult([
    {
      population: { type: 'widgets', scope: 'region=checkout' },
      firstObserved: '1',
      observedSince: '',
      gaps: [{ from: '1699994000000000', to: '1699995000000000' }],
    },
  ]);

  it('says no sentence over the list with a gap, the current version, the first, a removal, and a version found after a gap', async () => {
    const made = await inHistory(
      versions([
        version('1699999000000000', '', {
          labels: { app: 'checkout', tier: 'web' },
          withheldLabels: ['owner'],
          attributes: { phase: 'Running', restarts: 2 },
        }),
        version('1699997000000000', '1699999000000000', {
          fromGap: '1699996000000000',
          attributes: { phase: 'Pending', restarts: 1 },
        }),
        version('1699990000000000', '1699993000000000', {
          endReason: 'removed',
          attributes: { phase: 'Pending' },
        }),
      ]),
      GAPPED,
    );
    noProse();
    for (const name of [/Changed/u, /Replaced|Returned|First recorded/u, /Removed/u]) {
      await act(async () => {
        await userEvent.setup().click(screen.getAllByRole('option', { name })[0] ?? document.body);
      });
      noProse();
    }

    expect(made.params().view).toBe('history');
  });

  it('says no sentence when the versions could not be read, there are none, no resource is chosen, or what could not be read is the gaps', async () => {
    const failed = mount({ params: { ...paramsOf(REQUEST), view: 'history' } });
    await act(async () => {
      failed.history.calls.info[0]?.resolve(info());
      await settle();
    });
    await act(async () => {
      failed.history.calls.history[0]?.reject({
        type: 'omniview:internal',
        title: 'Timed out',
        status: 504,
        detail: 'The read took longer than 5 s and was stopped.',
      });
      await settle();
    });
    noProse();
    cleanup();

    await inHistory(versions([]));
    noProse();
    cleanup();

    const none = mount({ params: { plugin: PLUGIN, connection: 'north', view: 'history' } });
    await act(async () => {
      none.history.calls.info[0]?.resolve(info());
      await settle();
    });
    noProse();
    cleanup();

    const gaps = mount({ params: { ...paramsOf(REQUEST), view: 'history' } });
    await act(async () => {
      gaps.history.calls.info[0]?.resolve(info());
      await settle();
    });
    await act(async () => {
      gaps.history.calls.history[0]?.resolve(scanned(versions([version('1699999000000000', '')])));
      gaps.history.calls.coverage[0]?.reject(new Error('boom'));
      await settle();
    });
    noProse();
  });

  it('marks a bound on the history’s work and gaps that were left out beside the name, and not as a sentence', async () => {
    await inHistory(scanned(versions([version('1699999000000000', '')])));
    expect(screen.getByRole('img', { name: 'Times approximate' })).toHaveAccessibleDescription(
      expect.stringContaining('The history did not read every gap'),
    );
    noProse();
  });
});

describe('the Graph page: the comparison of two times', () => {
  const A = '1699990000000000';
  const B = '1699999000000000';
  const THEN = neighbourhood(
    [node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)],
    [edge(0, 1)],
  );
  const NOW = neighbourhood(
    [node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's2', 1)],
    [edge(0, 1)],
  );
  const CHANGED = changePage([
    nodeChange('modified', '1699995000000000', 'widgets', 'w1', '', CHECKOUT),
    nodeChange('added', '1699996000000000', 'sprockets', 's2'),
  ]);

  /** The page on a comparison of A and B, its two neighbourhoods and the changes between them answered. */
  async function comparing(
    read: {
      readonly then?: typeof THEN;
      readonly now?: typeof NOW;
      readonly changes?: typeof CHANGED;
    } = {},
  ): Promise<Mounted> {
    const made = mount({ params: { ...paramsOf(REQUEST), at: A, compare: B } });
    await act(async () => {
      made.history.calls.info[0]?.resolve(info());
      await settle();
    });
    await act(async () => {
      made.history.calls.neighbourhood[0]?.resolve(read.then ?? THEN);
      made.history.calls.neighbourhood[1]?.resolve(read.now ?? NOW);
      made.history.calls.changes
        .filter((call) => call.request.from === A)
        .at(-1)
        ?.resolve(read.changes ?? CHANGED);
      await settle();
    });
    return made;
  }

  it('says on the closed toggle that the versions of what is compared could not be read', async () => {
    vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(DETAILS_ROOM - 1);
    const made = await comparing();
    await selectCentre();
    await act(async () => {
      for (const call of made.history.calls.history) {
        call.reject(new Error('no'));
      }

      await settle();
    });

    expect(made.history.calls.history.length).toBeGreaterThan(0);
    expect(screen.queryByRole('complementary', { name: 'Details' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Details pane: failed' })).toBeDefined();
  });

  it('holds the word of the two versions that are on their way in the pending part', async () => {
    await comparing();
    await selectCentre();

    const pane = within(screen.getByRole('complementary', { name: 'Details' }));
    expect(pane.getByText('Reading…').closest('[data-ov-part="pending"]')).not.toBeNull();
  });

  it('lists the changes between the two times beside the graph, counts what was added, removed and changed, and draws no note of what is compared', async () => {
    await comparing();

    expect(screen.getByRole('switch', { name: 'Compare two times', checked: true })).toBeDefined();
    expect(
      screen.queryByText(
        'Only what is around the centre at the earlier time or at the later one is compared.',
      ),
    ).toBeNull();
    expect(screen.getByRole('listbox', { name: /^Changes between/u })).toBeDefined();
    expect(screen.getAllByRole('option').length).toBeGreaterThanOrEqual(2);
    for (const count of ['1 added', '1 removed', '1 changed']) {
      expect(screen.getByText(count)).toBeDefined();
    }
  });

  it('draws no note over the graph, and the Legend names the marks of a comparison', async () => {
    await comparing();

    expect(screen.queryByRole('button', { name: 'Dismiss this note' })).toBeNull();
    expect(document.querySelector('[data-ov-part="notice"]')).toBeNull();
    const legend = await openLegend();
    expect(within(legend).getByText('Added, removed, changed')).toBeDefined();
  });

  it('says no change was found, and not that nothing changed, when part of what it compares was not observed; and that nothing changed only when all of it was', async () => {
    const unobserved = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)], [], {
      partial: true,
      unobserved: [{ type: 'sprockets', scope: '' }],
      unobservedTotal: 1,
    });
    await comparing({ then: unobserved, changes: changePage() });

    expect(screen.getByText('No change found')).toBeDefined();
    expect(screen.queryByText('Nothing changed')).toBeNull();
    expect(screen.getByRole('img', { name: 'Not known: 1' })).toHaveAccessibleDescription(
      expect.stringContaining('1 resource is drawn as last known, with no mark'),
    );

    cleanup();
    const seen = await comparing({ then: THEN, now: THEN, changes: changePage() });
    expect(screen.queryByText('Nothing changed')).toBeNull();
    await act(async () => {
      seen.history.calls.coverage
        .at(-1)
        ?.resolve(
          coverageResult([
            {
              population: { type: 'widgets', scope: 'region=checkout' },
              firstObserved: '1',
              observedSince: '',
              gaps: [],
            },
          ]),
        );
      await settle();
    });
    expect(screen.getByText('Nothing changed')).toBeDefined();
  });

  it('does not say that nothing changed when only a link to a resource it may not read came or went: the line is marked and has no row', async () => {
    const holding = (rule: string) =>
      neighbourhood(
        [node('widgets', 'w1', 0, 'live', CHECKOUT), stubNode('vault', 'secrets', 1)],
        [keyEdge(0, 1, 'strong', 'network.address', rule)],
      );
    const seen = await comparing({
      then: holding('one'),
      now: holding('two'),
      changes: changePage(),
    });
    await act(async () => {
      seen.history.calls.coverage
        .at(-1)
        ?.resolve(
          coverageResult([
            {
              population: { type: 'widgets', scope: 'region=checkout' },
              firstObserved: '1',
              observedSince: '',
              gaps: [],
            },
          ]),
        );
      await settle();
    });

    expect(screen.queryByText('Nothing changed')).toBeNull();
    expect(screen.getByText('Only links changed')).toBeDefined();
  });

  it('says only links changed only when all of it was seen: with the links of either time incomplete, or a resource that came, the line is no such summary', async () => {
    const holding = (rule: string, over: Record<string, unknown> = {}) => ({
      ...neighbourhood(
        [node('widgets', 'w1', 0, 'live', CHECKOUT), stubNode('vault', 'secrets', 1)],
        [keyEdge(0, 1, 'strong', 'network.address', rule)],
      ),
      ...over,
    });
    const covered = [
      {
        population: { type: 'widgets', scope: 'region=checkout' },
        firstObserved: '1',
        observedSince: '',
        gaps: [],
      },
    ];
    const incomplete = {
      coverage: {
        ...COMPLETE,
        indexing: [
          { plugin: 'orbit', connection: 'east', type: 'balancers', state: 'cold' as const },
        ],
      },
    };
    const seen = await comparing({
      then: holding('one'),
      now: holding('two', incomplete),
      changes: changePage(),
    });
    await act(async () => {
      seen.history.calls.coverage.at(-1)?.resolve(coverageResult(covered));
      await settle();
    });

    expect(screen.queryByText('Only links changed')).toBeNull();
    expect(screen.getByText('No change found')).toBeDefined();
    expect(screen.getAllByRole('img', { name: 'Links incomplete' }).length).toBeGreaterThan(0);
    cleanup();

    const added = neighbourhood(
      [
        node('widgets', 'w1', 0, 'live', CHECKOUT),
        node('sprockets', 's9', 1),
        stubNode('vault', 'secrets', 1),
      ],
      [edge(0, 1), keyEdge(0, 2, 'strong', 'network.address', 'two')],
    );
    const resource = await comparing({ then: holding('one'), now: added, changes: changePage() });
    await act(async () => {
      resource.history.calls.coverage.at(-1)?.resolve(coverageResult(covered));
      await settle();
    });
    expect(screen.queryByText('Only links changed')).toBeNull();
  });

  it('does not say that nothing changed while the links of either time are not all known, and says by the one mark that they are not', async () => {
    const incomplete = {
      ...THEN,
      coverage: {
        ...COMPLETE,
        indexing: [
          { plugin: 'orbit', connection: 'east', type: 'balancers', state: 'cold' as const },
        ],
      },
    };
    const seen = await comparing({ then: THEN, now: incomplete, changes: changePage() });
    await act(async () => {
      seen.history.calls.coverage
        .at(-1)
        ?.resolve(
          coverageResult([
            {
              population: { type: 'widgets', scope: 'region=checkout' },
              firstObserved: '1',
              observedSince: '',
              gaps: [],
            },
          ]),
        );
      await settle();
    });

    expect(screen.queryByText('Nothing changed')).toBeNull();
    expect(screen.getByText('No change found')).toBeDefined();
    expect(screen.getAllByRole('img', { name: 'Links incomplete' }).length).toBeGreaterThan(0);
  });

  it('says how a resource that changed stands at the two times, by comparing the versions it had at each', async () => {
    const made = await comparing();
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('option', { name: /w1/u }));
    });
    await act(async () => {
      made.history.calls.history
        .at(-2)
        ?.resolve(versions([version(A, '', { attributes: { phase: 'Running', restarts: 1 } })]));
      made.history.calls.history
        .at(-1)
        ?.resolve(versions([version(B, '', { attributes: { phase: 'Running', restarts: 3 } })]));
      await settle();
    });

    const pane = within(screen.getByRole('complementary', { name: 'Details' }));
    expect(pane.getAllByText('Changed').length).toBeGreaterThan(0);
    expect(pane.getByText('Earlier time')).toBeDefined();
    expect(pane.getByText('Later time')).toBeDefined();
    expect(pane.getByText('restarts')).toBeDefined();
  });

  it('says a resource whose name holds another object now is replaced, by a mark and a count, and compares none of its versions', async () => {
    const then = neighbourhood(
      [
        incarnate(node('widgets', 'w1', 0, 'historical', CHECKOUT), 'old'),
        node('sprockets', 's1', 1),
      ],
      [edge(0, 1)],
    );
    const now = neighbourhood(
      [incarnate(node('widgets', 'w1', 0, 'live', CHECKOUT), 'new'), node('sprockets', 's2', 1)],
      [edge(0, 1)],
    );
    const made = await comparing({ then, now });
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('option', { name: /w1/u }));
    });

    const pane = within(screen.getByRole('complementary', { name: 'Details' }));
    expect(pane.getByRole('img', { name: 'Replaced' })).toHaveAccessibleDescription(
      'Replaced: its name holds another object now.',
    );
    expect(pane.queryByText('Earlier time')).toBeNull();
    expect(pane.queryByText('No change')).toBeNull();
    expect(made.history.calls.history).toHaveLength(0);
    expect(screen.getByText('1 replaced')).toBeDefined();
    expect(screen.queryByText('1 changed')).toBeNull();

    // The canvas has no mark of its own for it: it draws the mark of a change, and the list that is its text alternative says it is replaced.
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('radio', { name: 'List' }));
    });
    expect(within(screen.getByRole('table')).getByText('Replaced · Changed')).toBeDefined();
    expect(screen.getByRole('radio', { name: 'List' })).toBeChecked();
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('radio', { name: 'Graph' }));
    });
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('turns the comparison off with the same switch, which keeps the later time', async () => {
    const made = await comparing();
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('switch', { name: 'Compare two times' }));
    });

    expect(made.params().compare).toBeUndefined();
    expect(made.params()).toMatchObject({ at: B });
    expect(screen.queryByRole('listbox', { name: /^Changes between/u })).toBeNull();
  });
});

describe('the Graph page: no sentence on a main surface', () => {
  // At most four words in one text node, and eight in a banner (docs/ui-next/AGENTS.md): a sentence that finds its way back on to the page fails here, whatever state the page is in. The words are the tips, the names and the details popover, which are not read. The canvas
  // keeps a live region that announces a node to a screen reader and is visually hidden: it is the canvas's own, and is not read.
  const noProse = (): void => {
    expectNoProse(document.body, { ignore: '[data-ov-part="graph-canvas"] [aria-live]' });
  };

  it('says no sentence for a graph read now: whole, cut and partly observed, with the details of a resource that holds every kind of mark', async () => {
    const made = mount();
    await ready(made, READ);
    noProse();
    await selectCentre();
    await act(async () => {
      made.history.calls.history[0]?.resolve(
        versions([
          version('1000000', '', { labels: { app: 'checkout' }, withheldLabels: ['owner'] }),
        ]),
      );
      await settle();
    });
    noProse();
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'What is recorded' }));
    });
    noProse();
    cleanup();

    const cut = mount();
    await ready(
      cut,
      neighbourhood(
        [node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)],
        [edge(0, 1)],
        { partial: true, unobserved: [{ type: 'sprockets', scope: '' }], unobservedTotal: 1 },
        ['nodes', 'edges'],
      ),
    );
    noProse();
  });

  it('says no sentence for a past graph, one that is gone, one a relationship only names, and a time before the history starts', async () => {
    const at = '1699996400000000';
    const past = mount({ params: { ...paramsOf(REQUEST), at } });
    await ready(past);
    noProse();
    cleanup();

    const gone = mount({ params: { ...paramsOf(REQUEST), at } });
    await ready(
      gone,
      neighbourhood(
        [node('widgets', 'w1', 0, 'removed', CHECKOUT), node('sprockets', 's1', 1)],
        [edge(0, 1)],
      ),
    );
    await act(async () => {
      gone.history.calls.history[0]?.resolve(
        versions([version('1699980000000000', '1699990000000000', { endReason: 'removed' })]),
      );
      await settle();
    });
    noProse();
    cleanup();

    const named = mount({ params: { ...paramsOf(REQUEST), at } });
    await ready(named, neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT, true)]));
    await selectCentre();
    noProse();
    cleanup();

    const before = mount({ params: { ...paramsOf(REQUEST), at } });
    await ready(before, neighbourhood([], [], { beforeHistoryStart: true }));
    noProse();
  });

  it('says no sentence in the finder: with its marks, its removed rows, a search that was cut, and nothing found', async () => {
    const made = await finding({ at: '1699996400000000' });
    await act(async () => {
      made.history.calls.find
        .at(-1)
        ?.resolve(
          matches(
            [
              match('widgets', 'old', CHECKOUT, 'removed', { at: '1699990000000000' }),
              match('widgets', 'kept', CHECKOUT, 'live'),
            ],
            'c1',
            { partial: true, beforeHistoryStart: true },
            ['scan'],
          ),
        );
      await settle();
    });
    noProse();
    cleanup();

    const none = await finding();
    await act(async () => {
      none.history.calls.find.at(-1)?.resolve(matches([]));
      await settle();
    });
    noProse();
  });

  it('says no sentence on any screen where there is no graph: history off, a failed read, not connected, starting, nothing that can be recorded, and a failed graph', async () => {
    const off1 = mount();
    await act(async () => {
      off1.history.calls.info[0]?.resolve(off());
      await settle();
    });
    noProse();
    cleanup();

    const failed = mount();
    await act(async () => {
      failed.history.calls.info[0]?.reject({
        type: 'omniview:internal',
        title: 'Busy',
        status: 503,
        detail: 'Too many reads are running.',
        requestId: 'req_41',
      });
      await settle();
    });
    noProse();
    cleanup();

    for (const answer of [
      info({ recording: recording({ connected: false }) }),
      info({ recording: recording({ environment: false }) }),
      info({
        recording: recording({
          environment: true,
          types: [
            { type: 'widgets', state: 'stopped', partial: false },
            { type: 'sprockets', state: 'overLimit', partial: false },
          ],
        }),
      }),
    ]) {
      const screens = mount();
      await act(async () => {
        screens.history.calls.info[0]?.resolve(answer);
        await settle();
      });
      noProse();
      cleanup();
    }

    const graph = mount();
    await act(async () => {
      graph.history.calls.info[0]?.resolve(info());
      await settle();
    });
    await act(async () => {
      graph.history.calls.neighbourhood[0]?.reject({
        type: 'omniview:internal',
        title: 'Timed out',
        status: 504,
        detail: 'The read took longer than 5 s and was stopped.',
      });
      await settle();
    });
    noProse();
  });

  it('says no sentence over a comparison: its counts, its marks and its list, whole and with what could not be seen', async () => {
    const made = mount({
      params: { ...paramsOf(REQUEST), at: '1699990000000000', compare: '1699999000000000' },
    });
    await act(async () => {
      made.history.calls.info[0]?.resolve(info());
      await settle();
    });
    await act(async () => {
      made.history.calls.neighbourhood[0]?.resolve(
        neighbourhood(
          [node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)],
          [edge(0, 1)],
          { partial: true, unobserved: [{ type: 'sprockets', scope: '' }], unobservedTotal: 1 },
          ['depth'],
        ),
      );
      made.history.calls.neighbourhood[1]?.resolve(
        neighbourhood(
          [node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's2', 1)],
          [edge(0, 1)],
        ),
      );
      made.history.calls.changes
        .filter((call) => call.request.from === '1699990000000000')
        .at(-1)
        ?.resolve(
          changePage([
            nodeChange(
              'modified',
              '1699995000000000',
              'widgets',
              'w1',
              '1699994000000000',
              CHECKOUT,
            ),
          ]),
        );
      await settle();
    });
    noProse();
  });
});

describe('the Graph page while its tab moves to another page', () => {
  const ELSEWHERE = 'elsewhere';
  const graphOf = (location: Location): boolean =>
    location.route.kind !== 'extension-view' && location.route.contribution === GRAPH_PAGE;

  /**
   * The Graph page in a window that draws it as the product does (`Shell`'s page host): the page the tab leaves stays on screen while the page it moved to loads, which here never ends. The tab came to the Graph page (on `params`) from a page of the plugin in the same
   * connection, and to one that names no connection from a page of the host.
   */
  function windowed(
    options: {
      readonly params?: Record<string, string>;
      readonly connections?: Parameters<typeof fakeConnections>[0];
      readonly recorded?: Parameters<typeof fakeRecorded>[0];
    } = {},
  ) {
    const history = createGraphDouble();
    const connections = fakeConnections(options.connections);
    const recorded = fakeRecorded(options.recorded);
    // The host's setting of live status, as the window's store reads it from the host's settings.
    const settings = fakeHost();
    const toggle = setting('liveStatus', 'toggle', 'Live status', '', false);
    const preference = liveStatus({
      onChanged: settings.client.onChanged,
      onReconnect: settings.client.onReconnect,
      snapshot: async () => ({
        categories: {
          graph: category('graph', 'Graph', '', '', [
            { ...toggle, value: settings.values.get('graph.liveStatus') },
          ]),
        },
      }),
    });
    const setLiveStatus = async (enabled: boolean) => {
      await act(async () => {
        settings.change('graph.liveStatus', enabled);
        await settle();
      });
    };

    graph.use = history.bindings.use as (binding: unknown) => unknown;
    const deps: GraphPageDeps = {
      history: history.reads,
      kinds: fakeKinds().port,
      recorded: () => recorded.source as unknown as RecordedStore,
      liveStatus: () => preference,
      clock: { now: () => NOW_MS, tick: () => 0 },
      timers: fakeTimers().timers,
    };
    const page = graphPageOf({ Page: createGraphBody(deps) }, () => undefined);
    registerHostPage(page);
    registerHostPage({ id: ELSEWHERE, title: 'Elsewhere', icon: 'network', Page: () => null });
    const plugins: PluginSource = { getSnapshot: () => [], subscribe: () => () => undefined };
    const params = options.params ?? paramsOf(REQUEST);
    const elsewhere = {
      plugin: params.connection === undefined ? HOST_PLUGIN : PLUGIN,
      contribution: ELSEWHERE,
      params: params.connection === undefined ? {} : { connection: CONNECTION },
    };
    const contributions = {
      ...createContributions({ plugins, frames: new Published() }),
      availability: undefined,
    };
    const tabId = 'graph';
    const route = { plugin: HOST_PLUGIN, contribution: GRAPH_PAGE, params };
    const saved = restoreTabs(
      {
        version: STATE_VERSION,
        active: tabId,
        tabs: [{ id: tabId, route, history: { entries: [elsewhere, route], index: 1 } }],
      },
      { contributions },
    );
    const tabs = createTabsStore({ contributions, initial: saved.ok ? saved.state : undefined });
    tabs.setPageState(tabId, CHOSE_RINGS);
    render(
      createElement(Shell, {
        registration: { plugin: { name: 'Omniview' } },
        tabs,
        // The product's key: the Graph page follows its route, so every route of it is the same page.
        pageKey: ({ location }) => (graphOf(location) ? GRAPH_PAGE : location.key),
        renderPage: ({ id, location }) =>
          graphOf(location)
            ? createElement(page.Page, {
                tabs,
                tabId: id,
                plugins,
                onRetry: vi.fn(),
                openPlugin: vi.fn(),
                connections: { store: connections.source } as unknown as HostConnections,
              })
            : createElement('p', null, 'Elsewhere'),
        empty: null,
      }),
    );
    const leave = () => {
      act(() => {
        tabs.navigate(tabId, { route: elsewhere });
      });
    };

    const back = () => {
      act(() => {
        tabs.back(tabId);
      });
    };

    const at = (): string | undefined => {
      const route = tabs.getSnapshot().tabs[tabId]?.location.route;
      return route === undefined || route.kind === 'extension-view'
        ? undefined
        : route.contribution;
    };

    return { history, connections, settings, setLiveStatus, tabs, tabId, leave, back, at };
  }

  it('asks for no status of the rings it draws, whatever the setting says, and reads nothing again when the setting changes', async () => {
    const made = windowed();
    await act(async () => {
      made.history.calls.info[0]?.resolve(info());
      await settle();
    });
    const { neighbourhood: reads, ...other } = made.history.calls;
    expect(reads.map((call) => call.request.attributes)).toEqual([['displayName']]);
    await act(async () => {
      reads[0]?.resolve(READ);
      await settle();
    });
    const before = Object.entries(other).map(([read, calls]) => ({
      read,
      calls,
      count: calls.length,
    }));
    const held = made.history.bindings.held();

    await made.setLiveStatus(true);
    await made.setLiveStatus(false);
    await made.setLiveStatus(true);
    expect(
      reads,
      'rings draw no status: a read of the facts for it is cost for nothing',
    ).toHaveLength(1);
    expect(
      screen.getByRole('group', { name: /^Graph, 3 resources and 2 relationships/u }),
    ).toBeDefined();
    for (const { read, calls, count } of before) {
      expect(calls, read).toHaveLength(count);
    }

    expect(made.history.bindings.held()).toEqual(held);
    act(() => {
      made.history.bindings.reset();
    });
    expect(reads.map((call) => call.request.attributes)).toEqual([
      ['displayName'],
      ['displayName'],
    ]);
  });

  it('releases the setting while the tab is retained, takes it again when the tab is shown and releases it on close', async () => {
    const made = windowed();
    const { tabs, tabId, settings, history } = made;
    await made.setLiveStatus(true);
    await act(async () => {
      history.calls.info[0]?.resolve(info());
      await settle();
    });
    const reads = history.calls.neighbourhood;
    expect(reads.map((call) => call.request.attributes)).toEqual([['displayName']]);
    expect(settings.listeners()).toBe(1);

    act(() => {
      tabs.open(
        { route: { plugin: HOST_PLUGIN, contribution: ELSEWHERE, params: {} } },
        { how: 'new' },
      );
    });
    expect(reads[0]?.cancelled()).toBe(true);
    expect(history.bindings.held()).toEqual([]);
    expect(settings.listeners()).toBe(0);
    expect(settings.reconnectListeners()).toBe(0);
    await made.setLiveStatus(false);
    expect(reads).toHaveLength(1);

    await act(async () => {
      tabs.activate(tabId);
      await settle();
    });
    expect(reads.map((call) => call.request.attributes)).toEqual([
      ['displayName'],
      ['displayName'],
    ]);
    expect(settings.listeners()).toBe(1);
    act(() => {
      tabs.close(tabId);
    });
    expect(settings.listeners()).toBe(0);
    expect(settings.reconnectListeners()).toBe(0);
    expect(history.bindings.held()).toEqual([]);
  });

  it('leaves the tab where it went: Back to the page before it is not undone by the Graph page held on screen, which would take the tab to the graph of the only connection', () => {
    const made = windowed();
    expect(made.at()).toBe(GRAPH_PAGE);
    made.back();

    expect(made.at()).toBe(ELSEWHERE);
  });

  it('reads nothing for the route of the page the tab went to while it is held on screen, and keeps what it was reading', () => {
    const made = windowed();
    const reads = made.history.calls.info.length;
    made.leave();

    expect(made.history.calls.info).toHaveLength(reads);
    expect(made.history.calls.info.some((call) => call.cancelled())).toBe(false);
    expect(made.at()).toBe(ELSEWHERE);
  });

  it('writes nothing into the route while it is held on screen: a connection that comes to be the only one it could open is not opened in a tab that is at another page', () => {
    const both = [
      { plugin: PLUGIN, connection: CONNECTION },
      { plugin: PLUGIN, connection: 'south' },
    ];
    const made = windowed({
      params: {},
      connections: [connection(CONNECTION), connection('south')],
      recorded: both,
    });
    made.back();
    act(() => {
      made.connections.set({
        connections: [connection(CONNECTION), connection('south', 'disconnected')],
      });
    });

    expect(made.at()).toBe(ELSEWHERE);
  });
});

describe('the Graph page: the layout a tab starts in', () => {
  it('draws Structure for a tab that chose nothing, asking for the facts of its cards in its first read, and keeps Rings for a tab that chose it', async () => {
    const fresh = mount({ memory: {} });
    await ready(fresh);
    expect(screen.getByRole('radio', { name: 'Structure' })).toBeChecked();
    expect(fresh.history.calls.neighbourhood[0]?.request.attributes).toEqual(HOST_FACTS);
    cleanup();

    const chosen = mount();
    await ready(chosen);
    expect(screen.getByRole('radio', { name: 'Rings' })).toBeChecked();
    expect(chosen.history.calls.neighbourhood[0]?.request.attributes).toEqual(['displayName']);
  });

  it('asks a second time, once, for the facts a type of the answer hints at', async () => {
    const visual = {
      id: 1,
      graph: {
        types: [{ target: { provider: PLUGIN, type: 'widgets' }, groupBy: { fact: 'pool' } }],
      },
    };
    const made = mount({
      memory: {},
      graphVisuals: {
        get: (key) => (key === typeVisualKey(PLUGIN, 'widgets') ? visual : undefined),
        subscribe: () => () => undefined,
      },
    });
    await ready(made);
    const reads = made.history.calls.neighbourhood;
    expect(reads.map((call) => call.request.attributes)).toEqual([
      HOST_FACTS,
      ['pool', ...HOST_FACTS],
    ]);
    await act(async () => {
      reads[1]?.resolve(READ);
      await settle();
    });
    expect(reads).toHaveLength(2);
  });

  it('lists the versions in History with the details pane closed by the person', async () => {
    const made = mount({
      memory: { historyDetails: 'closed' },
      params: { ...paramsOf(REQUEST), view: 'history' },
    });
    await act(async () => {
      made.history.calls.info[0]?.resolve(info());
      await settle();
      made.history.calls.history[0]?.resolve(versions([version('1000')]));
      await settle();
    });
    expect(screen.getByRole('region', { name: 'Resource history' })).toBeDefined();
    expect(screen.getByRole('button', { name: 'Details pane' })).toHaveAttribute(
      'aria-pressed',
      'false',
    );
    expect(screen.queryByRole('complementary', { name: 'Version details' })).toBeNull();
  });

  it('draws every resource of a source that answers none of the facts it was asked for, with no failure', async () => {
    const made = mount({ memory: {} });
    await ready(made);
    expect(
      screen.getByRole('group', { name: /^Graph, 3 resources and 2 relationships/u }),
    ).toBeDefined();
    expect(screen.queryByRole('button', { name: 'Try again' })).toBeNull();
  });
});

describe('the Graph page: the details pane on a narrow page', () => {
  const pane = () => screen.queryByRole('complementary', { name: 'Details' });
  const toggle = () => screen.getByRole('button', { name: 'Details pane' });
  const width = (of: number) =>
    vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(of);
  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('starts closed, opens and closes by the toggle with the focus following, and Escape returns to the toggle', async () => {
    width(DETAILS_ROOM - 1);
    const made = mount({ memory: {} });
    await ready(made);
    const user = userEvent.setup();
    expect(pane()).toBeNull();
    expect(toggle()).toHaveAttribute('aria-pressed', 'false');
    expect(screen.getByRole('complementary', { name: 'Find and filter' })).toBeDefined();
    expect(screen.getByRole('region', { name: 'Graph of resources' })).toBeDefined();

    toggle().focus();
    await act(async () => {
      await user.keyboard('{Enter}');
    });
    expect(toggle()).toHaveAttribute('aria-pressed', 'true');
    expect(pane()).toHaveFocus();

    await act(async () => {
      await user.keyboard('{Escape}');
    });
    expect(pane()).toBeNull();
    expect(toggle()).toHaveFocus();

    await act(async () => {
      await user.click(toggle());
    });
    expect(pane()).not.toBeNull();
    await act(async () => {
      await user.click(toggle());
    });
    expect(pane()).toBeNull();
    expect(toggle()).toHaveFocus();
  });

  it('shows what was selected while it was closed, and keeps the choice with the tab', async () => {
    width(DETAILS_ROOM - 1);
    const made = mount({ memory: {} });
    await ready(made);
    await selectCentre();
    expect(pane()).toBeNull();
    await act(async () => {
      await userEvent
        .setup()
        .click(screen.getByRole('button', { name: 'Details pane: selection' }));
    });
    expect(within(pane()!).getByRole('heading', { name: 'w1' })).toBeDefined();
    expect(made.tabs.getSnapshot().tabs[made.tabId]?.pageState).toMatchObject({ details: 'open' });
  });

  it('leaves an open pane as it was when a resource with no page is activated: no choice saved, and no focus taken by the next pane', async () => {
    const made = mount({ memory: {} });
    const open = vi.fn((_resource: unknown) => 'unavailable');
    graph.open = open;
    await ready(made);
    await selectCentre();
    await act(async () => {
      await userEvent.setup().keyboard('{Enter}');
    });
    expect(open).toHaveBeenCalledTimes(1);
    expect(made.tabs.getSnapshot().tabs[made.tabId]?.pageState).not.toHaveProperty(
      'details',
      'open',
    );

    const history = screen.getByRole('tab', { name: 'History' });
    history.focus();
    await act(async () => {
      fireEvent.click(history);
      await settle();
    });
    expect(screen.getByRole('complementary', { name: 'Version details' })).not.toHaveFocus();
    expect(history).toHaveFocus();
  });

  it('stands open in History on a narrow page until the person closes it', async () => {
    width(DETAILS_ROOM - 1);
    const made = mount({ memory: {}, params: { ...paramsOf(REQUEST), view: 'history' } });
    await act(async () => {
      made.history.calls.info[0]?.resolve(info());
      await settle();
    });
    expect(screen.getByRole('complementary', { name: 'Version details' })).toBeDefined();
    await act(async () => {
      await userEvent.setup().click(toggle());
    });
    expect(screen.queryByRole('complementary', { name: 'Version details' })).toBeNull();
  });

  it('keeps History’s choice of the pane apart from Explore’s', async () => {
    const made = mount({ memory: {} });
    await ready(made);
    const view = async (name: string) => {
      await act(async () => {
        fireEvent.click(screen.getByRole('tab', { name }));
        await settle();
      });
    };

    await act(async () => {
      await userEvent.setup().click(toggle());
    });
    await view('History');
    expect(toggle()).toHaveAttribute('aria-pressed', 'true');
    await act(async () => {
      await userEvent.setup().click(toggle());
    });
    await view('Explore');
    expect(toggle()).toHaveAttribute('aria-pressed', 'false');
    await act(async () => {
      await userEvent.setup().click(toggle());
    });
    await view('History');
    expect(toggle()).toHaveAttribute('aria-pressed', 'false');
  });

  it('marks the closed toggle by name and glyph for a hidden selection and for a failed read of its details, and moves no focus', async () => {
    width(DETAILS_ROOM - 1);
    const made = mount({ memory: {} });
    await ready(made);
    expect(screen.queryByRole('button', { name: 'Details pane: selection' })).toBeNull();
    const glyph = toggle().innerHTML;

    await selectCentre();
    const marked = screen.getByRole('button', { name: 'Details pane: selection' });
    expect(marked.innerHTML).not.toBe(glyph);
    expect(screen.getByRole('group', { name: /^Graph, / })).toHaveFocus();

    await act(async () => {
      made.history.calls.history.at(-1)?.reject(new Error('no'));
      await settle();
    });
    expect(screen.getByRole('button', { name: 'Details pane: failed' })).toBeDefined();
    expect(screen.getByRole('group', { name: /^Graph, / })).toHaveFocus();
  });

  it('stacks the panes by the width of the page, not of the window', async () => {
    const room = width(STACK_ROOM - 1);
    await ready(mount({ memory: {} }));
    expect(document.querySelector('[data-panes]')).toHaveAttribute('data-stacked');
    cleanup();

    room.mockReturnValue(STACK_ROOM);
    await ready(mount({ memory: {} }));
    expect(document.querySelector('[data-panes]')).not.toHaveAttribute('data-stacked');
  });

  it('stands open on a wide page, and gives the focus to the toggle when a narrowing page closes it', async () => {
    // Only the observers of the page's own width are told: the kit's observers expect entries.
    const resized: Array<() => void> = [];
    vi.stubGlobal(
      'ResizeObserver',
      class {
        readonly observe: (element: Element) => void;
        readonly unobserve = vi.fn();
        readonly disconnect = vi.fn();
        constructor(notify: () => void) {
          this.observe = (element) => {
            if (element.hasAttribute('data-panes')) {
              resized.push(notify);
            }
          };
        }
      },
    );
    const room = width(DETAILS_ROOM);
    const made = mount({ memory: {} });
    await ready(made);
    pane()!.focus();

    room.mockReturnValue(DETAILS_ROOM - 1);
    act(() => {
      for (const notify of resized) {
        notify();
      }
    });
    expect(pane()).toBeNull();
    expect(toggle()).toHaveFocus();
  });
});
