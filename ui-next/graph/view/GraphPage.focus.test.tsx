import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import {
  Activity,
  createElement,
  useMemo,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { LinkProvider, MenuHost } from '@omniviewdev/kit';
import { subjectFromJSON } from '../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import { createTabsStore, type TabId, type TabsStore } from '../../shell';
import { createTabContextStore } from '../../shell/core/context';
import { boot } from '../../shell/core/panel/testing';
import type { RecordedStore } from '../../shell/settings/model/recordedConnections';
import { DrawnPageContext, type DrawnPage } from '../../shell/tabs/drawn';
import type { HostConnections } from '../../shell/connections/contracts';
import { createContributions } from '../../plugins/host/context/contributions';
import { type PluginSource } from '../../plugins/loader/pluginSource';
import { createPageContext, PageContextSourceContext } from '../../plugins/host/context/context';
import { registerHostPage, type HostPageDefinition } from '../../plugins/host/hostPages';
import { HOST_PLUGIN } from '../../shell/hostPage';
import { createLinkHandler } from '../../plugins/host/pages/links';
import { Published } from '../../plugins/host/context/published';
import { createGraphDouble } from '../../testing/graphDouble';
import { GRAPH_PAGE, paramsOf } from '../route';
import {
  address,
  edge,
  fakeConnections,
  fakeKinds,
  fakeRecorded,
  info,
  neighbourhood,
  node,
  REQUEST,
  settle,
} from '../testing';
import { graphPageOf } from '../page';
import { createGraphBody, type GraphPageDeps } from './GraphPage';
import type * as Api from '@omniviewdev/runtime/api';
import type * as Subject from '../../../packages/omniviewdev-runtime/src/resource/v2/subject';

// What the page says of itself to the window's page context, through the real source and the real per-tab store: the record of the tab on screen names the resource that is selected, and a page that the tab has left, or is on its way to another request, writes nothing.

const graph = vi.hoisted(() => ({ use: undefined as ((binding: unknown) => unknown) | undefined }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof Api>()),
  useGraphBinding: (binding: unknown) => graph.use?.(binding),
}));
// The decoder of the node's resource, counted: what it is asked for is what the page keeps of a selection.
vi.mock('../../../packages/omniviewdev-runtime/src/resource/v2/subject', async (importOriginal) => {
  const held = await importOriginal<typeof Subject>();
  return { ...held, subjectFromJSON: vi.fn(held.subjectFromJSON) };
});

afterEach(cleanup);

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const READ = neighbourhood(
  [node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)],
  [edge(0, 1)],
);

/** The page host's own layer for a page that stays in its place while its tab moves within it: drawn for the place the tab is at now. */
function Place({
  tabs,
  id,
  children,
}: {
  readonly tabs: TabsStore;
  readonly id: TabId;
  readonly children: ReactNode;
}) {
  const location = useSyncExternalStore(tabs.subscribe, () => tabs.getSnapshot().tabs[id].location);
  const drawn = useMemo<DrawnPage>(
    () => ({ id, location, current: () => tabs.getSnapshot().tabs[id]?.location === location }),
    [tabs, id, location],
  );
  return <DrawnPageContext value={drawn}>{children}</DrawnPageContext>;
}

/** The page host's retaining of a tab that is not on screen: its page is kept and its effects are let go of. */
const visibility: { set: (mode: 'visible' | 'hidden') => void } = { set: () => undefined };
function Retained({ children }: { readonly children: ReactNode }) {
  const [mode, setMode] = useState<'visible' | 'hidden'>('visible');
  visibility.set = setMode;
  return <Activity mode={mode}>{children}</Activity>;
}

/** A window with one Graph tab, over fakes, and the window's page context over its tabs. `follow`: the page is drawn for the place its tab is at, as it moves; else for the one it was opened at, and is held there. `retained`: the page can be hidden and shown again, as a retained tab is. */
function mount(follow = false, retained = false) {
  const history = createGraphDouble();
  graph.use = history.bindings.use as (binding: unknown) => unknown;
  const kinds = fakeKinds();
  const connections = fakeConnections();
  const recorded = fakeRecorded();
  const deps: GraphPageDeps = {
    history: history.reads,
    kinds: kinds.port,
    recorded: () => recorded.source as unknown as RecordedStore,
    clock: { now: () => 1_700_000_000_000, tick: () => 0 },
    timers: { after: () => () => undefined },
  };
  const page: HostPageDefinition = graphPageOf({ Page: createGraphBody(deps) }, () => undefined);
  registerHostPage(page);
  const plugins: PluginSource = { getSnapshot: () => [], subscribe: () => () => undefined };
  const tabs: TabsStore = createTabsStore({
    contributions: createContributions({ plugins, frames: new Published() }),
  });
  tabs.open(
    { route: { plugin: HOST_PLUGIN, contribution: GRAPH_PAGE, params: paramsOf(REQUEST) } },
    { how: 'new' },
  );
  const tabId = tabs.getSnapshot().order[0] ?? '';
  const parts = createTabContextStore();
  parts.attach(tabs);
  const real = createPageContext({
    tabs,
    plugins,
    connections: undefined,
    scopes: undefined,
    parts,
    panel: boot().store,
    actions: () => undefined,
  });
  const setFocus = vi.fn(real.setFocus);
  const source = { ...real, setFocus };
  const location = tabs.getSnapshot().tabs[tabId].location;
  const drawn: DrawnPage = {
    id: tabId,
    location,
    current: () => tabs.getSnapshot().tabs[tabId]?.location === location,
  };
  const handler = createLinkHandler({
    tabs,
    platform: 'other',
    plugin: HOST_PLUGIN,
    connection: undefined,
  });
  const shown = createElement(page.Page, {
    tabs,
    tabId,
    plugins,
    onRetry: vi.fn(),
    openPlugin: vi.fn(),
    connections: { store: connections.source } as unknown as HostConnections,
    openSettings: vi.fn(),
  });
  const body = retained ? <Retained>{shown}</Retained> : shown;
  const view = render(
    <MenuHost>
      <LinkProvider handler={handler}>
        <PageContextSourceContext value={source}>
          {follow ? (
            <Place tabs={tabs} id={tabId}>
              {body}
            </Place>
          ) : (
            <DrawnPageContext value={drawn}>{body}</DrawnPageContext>
          )}
        </PageContextSourceContext>
      </LinkProvider>
    </MenuHost>,
  );
  return { history, tabs, tabId, parts, source, setFocus, view };
}

type Mounted = ReturnType<typeof mount>;

async function ready(made: Mounted): Promise<void> {
  await act(async () => {
    made.history.calls.info[0]?.resolve(info());
    await settle();
  });
  await act(async () => {
    made.history.calls.neighbourhood[0]?.resolve(READ);
    await settle();
  });
}

const pane = () => within(screen.getByRole('region', { name: 'Graph of resources' }));

/** Selects the resource in the list view of the canvas, as a person does. */
function choose(name: RegExp): void {
  fireEvent.click(pane().getByRole('radio', { name: 'List' }));
  fireEvent.click(within(pane().getByRole('rowheader', { name })).getByRole('button'));
}

describe('the Graph page and the page context', () => {
  it('says the resource that is selected, as the record of its tab, and says none once it is closed', async () => {
    const made = mount();
    await ready(made);
    expect(made.source.get()).toMatchObject({
      page: { plugin: 'acme', kind: 'graph' },
      connection: 'north',
    });
    expect(made.source.get()?.focus).toBeUndefined();

    choose(/^s1\b/u);
    expect(made.source.get()?.focus).toMatchObject({
      kind: 'resource',
      route: { connection: 'north' },
      reference: { address: { provider: 'acme', type: 'sprockets', id: 's1' } },
      label: 's1',
    });

    fireEvent.click(
      within(screen.getByRole('complementary', { name: 'Details' })).getByRole('button', {
        name: /close/iu,
      }),
    );
    expect(made.source.get()?.focus).toBeUndefined();
    expect(made.parts.get(made.tabId)).toBeUndefined();
  });

  it('asks the window for nothing while the selection stays and the page is drawn again, and decodes the node once', async () => {
    const made = mount();
    await ready(made);
    choose(/^s1\b/u);
    const writes = made.setFocus.mock.calls.length;
    const decoded = vi.mocked(subjectFromJSON).mock.calls.length;
    expect(writes).toBeGreaterThan(0);

    // Another choice of the page's, which draws it again and moves no selection.
    fireEvent.click(pane().getByRole('radio', { name: 'Graph' }));
    fireEvent.click(pane().getByRole('radio', { name: 'List' }));

    expect(made.setFocus.mock.calls.length).toBe(writes);
    expect(vi.mocked(subjectFromJSON).mock.calls.length).toBe(decoded);
  });

  it('lets go of its focus when the page is let go of, and leaves the tab its entry', async () => {
    const made = mount();
    await ready(made);
    choose(/^s1\b/u);
    expect(made.parts.get(made.tabId)?.focus).toBeDefined();

    made.view.unmount();
    expect(made.parts.get(made.tabId)).toBeUndefined();
    expect(made.tabs.getSnapshot().tabs[made.tabId]).toBeDefined();
  });

  it('writes nothing once the tab has moved on, though the page stays drawn while the next one loads', async () => {
    const made = mount();
    await ready(made);
    const left = made.tabs.getSnapshot().tabs[made.tabId].location;
    act(() => {
      made.tabs.navigate(made.tabId, {
        route: {
          plugin: HOST_PLUGIN,
          contribution: GRAPH_PAGE,
          params: paramsOf({ ...REQUEST, connection: 'south', resource: undefined }),
        },
      });
    });
    expect(made.tabs.getSnapshot().tabs[made.tabId].location).not.toBe(left);

    choose(/^s1\b/u);
    expect(made.parts.get(made.tabId)).toBeUndefined();
  });

  it('says nothing of a retained page when it is shown again, until the page has been told again and has read again: every notification across hiding and showing', async () => {
    const made = mount(false, true);
    await ready(made);
    choose(/^s1\b/u);
    expect(made.source.get()?.focus).toBeDefined();

    const told: Array<string | undefined> = [];
    made.source.subscribe(() => {
      const focus = made.source.get()?.focus;
      told.push(focus?.kind === 'resource' ? focus.reference.address.id : undefined);
    });
    act(() => {
      visibility.set('hidden');
    });
    expect(made.source.get()?.focus, 'a page that is not shown leaves no focus').toBeUndefined();

    const reads = made.history.calls.neighbourhood.length;
    act(() => {
      visibility.set('visible');
    });
    expect(
      made.source.get()?.focus,
      'what the page held is what it read before it was away',
    ).toBeUndefined();
    expect(
      told.filter((said) => said !== undefined),
      'at no notification',
    ).toEqual([]);

    await act(async () => {
      for (const call of made.history.calls.neighbourhood.slice(reads)) {
        call.resolve(READ);
      }

      await settle();
    });
    expect(made.source.get()?.focus).toMatchObject({ kind: 'resource', label: 's1' });
  });

  it('never says a resource it selected under a request it has not yet moved to: every notification of the record, through a step to another connection, another resource, and Back', async () => {
    const made = mount(true);
    await ready(made);
    choose(/^s1\b/u);
    expect(made.source.get()?.focus).toBeDefined();

    // What a person reading the record is told, in each notification: the connection and resource the page is on, and what it is focused on.
    const told: Array<{
      readonly connection: string | undefined;
      readonly centre: string | undefined;
      readonly focus: string | undefined;
    }> = [];
    made.source.subscribe(() => {
      const record = made.source.get();
      const subject = record?.subject;
      told.push({
        connection: record?.connection,
        centre: subject?.kind === 'resource' ? subject.reference.address.id : undefined,
        focus: record?.focus?.kind === 'resource' ? record.focus.reference.address.id : undefined,
      });
    });

    act(() => {
      made.tabs.navigate(made.tabId, {
        route: {
          plugin: HOST_PLUGIN,
          contribution: GRAPH_PAGE,
          params: paramsOf({ ...REQUEST, connection: 'south', resource: undefined }),
        },
      });
    });
    await act(async () => {
      await settle();
    });
    act(() => {
      made.tabs.back(made.tabId);
    });
    await act(async () => {
      await settle();
    });
    act(() => {
      made.tabs.navigate(made.tabId, {
        route: {
          plugin: HOST_PLUGIN,
          contribution: GRAPH_PAGE,
          params: paramsOf({ ...REQUEST, resource: address('widgets', 'w2', CHECKOUT) }),
        },
      });
    });
    await act(async () => {
      await settle();
    });

    expect(told.length, 'the record was told of each step').toBeGreaterThan(0);
    // The only node selected was a sprocket of the widget w1 of the connection north.
    expect(
      told.filter(
        (one) => one.focus !== undefined && (one.connection !== 'north' || one.centre !== 'w1'),
      ),
    ).toEqual([]);
    expect(made.source.get()?.focus).toBeUndefined();
  });
});
