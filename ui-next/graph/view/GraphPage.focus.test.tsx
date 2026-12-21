import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { createElement } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { LinkProvider, MenuHost } from '@omniviewdev/kit';
import { createTabsStore, type Location, type TabsStore } from '../../shell';
import { createTabContextStore } from '../../shell/core/context';
import { boot } from '../../shell/core/panel/testing';
import type { RecordedStore } from '../../shell/settings/model/recordedConnections';
import { DrawnPageContext, type DrawnPage } from '../../shell/tabs/drawn';
import type { HostConnections } from '../../plugins/host/connections';
import { createContributions, type PluginSource } from '../../plugins/host/contributions';
import { createPageContext, PageContextSourceContext } from '../../plugins/host/context';
import { HOST_PLUGIN, registerHostPage, type HostPageDefinition } from '../../plugins/host/hostPages';
import { createLinkHandler } from '../../plugins/host/links';
import { Published } from '../../plugins/host/published';
import { createGraphDouble } from '../../testing/graphDouble';
import { GRAPH_PAGE, paramsOf } from '../route';
import { edge, fakeConnections, fakeKinds, fakeRecorded, info, neighbourhood, node, REQUEST, settle } from '../testing';
import { graphPageOf } from '../page';
import { createGraphBody, type GraphPageDeps } from './GraphPage';
import type * as Api from '@omniviewdev/runtime/api';

// What the page says of itself to the window's page context, through the real source and the real per-tab store: the record of the tab on screen names the resource that is selected, and a page that the tab has left writes nothing.

const graph = vi.hoisted(() => ({ use: undefined as ((binding: unknown) => unknown) | undefined }));
vi.mock('@omniviewdev/runtime/api', async (importOriginal) => ({
  ...(await importOriginal<typeof Api>()),
  useGraphBinding: (binding: unknown) => graph.use?.(binding),
}));

afterEach(cleanup);

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const READ = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)], [edge(0, 1)]);

/** A window with one Graph tab, over fakes, and the window's page context over its tabs. The page is drawn for the place its tab is at, as the page host draws it. */
function mount() {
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
  const tabs: TabsStore = createTabsStore({ contributions: createContributions({ plugins, frames: new Published() }) });
  tabs.open({ route: { plugin: HOST_PLUGIN, contribution: GRAPH_PAGE, params: paramsOf(REQUEST) } }, { how: 'new' });
  const tabId = tabs.getSnapshot().order[0] ?? '';
  const parts = createTabContextStore();
  parts.attach(tabs);
  const source = createPageContext({ tabs, plugins, connections: undefined, scopes: undefined, parts, panel: boot().store, actions: () => undefined });
  const location: Location = tabs.getSnapshot().tabs[tabId].location;
  const drawn: DrawnPage = { id: tabId, location, current: () => tabs.getSnapshot().tabs[tabId]?.location === location };
  const handler = createLinkHandler({ tabs, platform: 'other', plugin: HOST_PLUGIN, connection: undefined });
  const view = render(
    <MenuHost>
      <LinkProvider handler={handler}>
        <PageContextSourceContext value={source}>
          <DrawnPageContext value={drawn}>
            {createElement(page.Page, { tabs, tabId, plugins, onRetry: vi.fn(), openPlugin: vi.fn(), connections: { store: connections.source } as unknown as HostConnections, openSettings: vi.fn() })}
          </DrawnPageContext>
        </PageContextSourceContext>
      </LinkProvider>
    </MenuHost>,
  );
  return { history, tabs, tabId, parts, source, view };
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
    expect(made.source.get()).toMatchObject({ page: { plugin: 'acme', kind: 'graph' }, connection: 'north' });
    expect(made.source.get()?.focus).toBeUndefined();

    choose(/^s1\b/u);
    expect(made.source.get()?.focus).toMatchObject({ kind: 'resource', route: { connection: 'north' }, reference: { address: { provider: 'acme', type: 'sprockets', id: 's1' } }, label: 's1' });

    fireEvent.click(within(screen.getByRole('complementary', { name: 'Details' })).getByRole('button', { name: /close/iu }));
    expect(made.source.get()?.focus).toBeUndefined();
    expect(made.parts.get(made.tabId)).toBeUndefined();
  });

  it('writes nothing of its own while the selection stays and the page is drawn again', async () => {
    const made = mount();
    await ready(made);
    choose(/^s1\b/u);
    let heard = 0;
    made.parts.subscribe(() => {
      heard += 1;
    });
    const record = made.source.get();

    // Another choice of the page's, which draws it again and moves no selection.
    fireEvent.click(pane().getByRole('radio', { name: 'Graph' }));
    fireEvent.click(pane().getByRole('radio', { name: 'List' }));

    expect(heard).toBe(0);
    expect(made.source.get()).toBe(record);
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
      made.tabs.navigate(made.tabId, { route: { plugin: HOST_PLUGIN, contribution: GRAPH_PAGE, params: paramsOf({ ...REQUEST, connection: 'south', resource: undefined }) } });
    });
    expect(made.tabs.getSnapshot().tabs[made.tabId].location).not.toBe(left);

    choose(/^s1\b/u);
    expect(made.parts.get(made.tabId)).toBeUndefined();
  });
});
