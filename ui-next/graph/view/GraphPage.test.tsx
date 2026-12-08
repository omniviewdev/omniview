import { act, cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createElement } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { GraphHistoryVersions } from '@omniviewdev/runtime/models';
import { createTabsStore, type TabsStore } from '../../shell';
import type { RecordedStore } from '../../shell/settings/model/recordedConnections';
import type { HostConnections } from '../../plugins/host/connections';
import { createContributions, type PluginSource } from '../../plugins/host/contributions';
import { HOST_PLUGIN, registerHostPage, type HostPageDefinition } from '../../plugins/host/hostPages';
import { Published } from '../../plugins/host/published';
import { addressKeyOf, GRAPH_PAGE, paramsOf } from '../route';
import { FIND_PAGE, FIND_ROUND_PAGES } from '../core/model';
import { address, changePage, changes, coverageResult, edge, fakeConnections, fakeHistory, fakeKinds, fakeRecorded, fakeTimers, info, match, matches, neighbourhood, node, nodeChange, off, PLUGIN, recording, REQUEST, scanned, settle, version, versions } from '../testing';
import { createGraphPage, type GraphPageDeps } from './GraphPage';

// The page over a host whose every answer the test gives: what each pane draws for each state of the history, and what pressing a control does to the model and to the tab's route. The canvas, the axis and the rest are the kit's parts.

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const CHECKOUT: ReadonlyArray<readonly [string, string]> = [['region', 'checkout']];
const READ = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1), node('sprockets', 's2', 1, 'removed')], [edge(0, 1), edge(0, 2)]);
const NOW_MS = 1_700_000_000_000;

/** A window with one Graph tab on `params`, over fakes. */
function mount(options: { readonly params?: Record<string, string>; readonly settings?: boolean } = {}) {
  const history = fakeHistory();
  const kinds = fakeKinds();
  const connections = fakeConnections();
  const recorded = fakeRecorded();
  const timers = fakeTimers();
  const deps: GraphPageDeps = {
    history: history.port,
    kinds: kinds.port,
    recorded: () => recorded.source as unknown as RecordedStore,
    clock: { now: () => NOW_MS, tick: () => 0 },
    timers: timers.timers,
    unavailable: () => undefined,
  };
  const page: HostPageDefinition = createGraphPage(deps);
  registerHostPage(page);
  const plugins: PluginSource = { getSnapshot: () => [], subscribe: () => () => undefined };
  const tabs: TabsStore = createTabsStore({ contributions: createContributions({ plugins, frames: new Published() }) });
  tabs.open({ route: { plugin: HOST_PLUGIN, contribution: GRAPH_PAGE, params: options.params ?? paramsOf(REQUEST) } }, { how: 'new' });
  const tabId = tabs.getSnapshot().order[0] ?? '';
  const openSettings = vi.fn();
  render(createElement(page.Page, { tabs, tabId, plugins, onRetry: vi.fn(), openPlugin: vi.fn(), connections: { store: connections.source } as unknown as HostConnections, ...(options.settings === false ? {} : { openSettings }) }));
  const params = () => {
    const route = tabs.getSnapshot().tabs[tabId]?.location.route;
    return route === undefined || route.kind === 'extension-view' ? {} : route.params;
  };

  return { history, kinds, recorded, timers, tabs, tabId, params, openSettings };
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

describe('the Graph page', () => {
  it('draws three landmarks in the order a person reads them: what to find and filter, the graph, and the details', async () => {
    const made = mount();
    await ready(made);

    const regions = [screen.getByRole('complementary', { name: 'Find and filter' }), screen.getByRole('region', { name: 'Graph of resources' }), screen.getByRole('complementary', { name: 'Details' })];
    for (const [index, region] of regions.entries()) {
      const next = regions[index + 1];
      if (next !== undefined) {
        expect(region.compareDocumentPosition(next) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
      }
    }

    // The canvas is a group named by what it draws, around what, and when.
    expect(screen.getByRole('group', { name: /^Graph, 3 resources and 2 relationships, centred on w1\. 2 steps\. Showing now\./u })).toBeDefined();
    // Nothing is selected: the details say so, and the filters count what was read.
    expect(within(regions[2]).getByText('Nothing selected')).toBeDefined();
    expect(within(regions[0]).getByRole('checkbox', { name: 'sprockets 2' })).toBeDefined();
  });

  it('says history is off for the connection, in words, with the way to turn it on, and turns it on', async () => {
    const made = mount();
    await act(async () => {
      made.history.calls.info[0]?.resolve(off());
      await settle();
    });

    expect(screen.getByText('History is off for North')).toBeDefined();
    expect(screen.queryByRole('complementary', { name: 'Details' })).toBeNull();
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Turn on history' }));
    });
    expect(made.recorded.written).toEqual([{ plugin: PLUGIN, connection: 'north', on: true }]);
  });

  it('offers the page of Settings that holds what is recorded, where the window has one', async () => {
    const made = mount();
    await act(async () => {
      made.history.calls.info[0]?.resolve(off());
      await settle();
    });
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Choose what is recorded' }));
    });

    expect(made.openSettings).toHaveBeenCalledWith('/settings?category=graphHistory');
  });

  it('says a failed read of what the connection records, in the host’s words, and asks again when told to: never an empty page', async () => {
    const made = mount();
    await act(async () => {
      made.history.calls.info[0]?.reject({ type: 'omniview:internal', title: 'Busy', status: 503, detail: 'Too many reads are running.' });
      await settle();
    });

    expect(screen.getByText('Graph history couldn’t be read')).toBeDefined();
    expect(screen.getAllByText('Too many reads are running.').length).toBeGreaterThan(0);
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
      made.history.calls.neighbourhood[0]?.reject({ type: 'omniview:internal', title: 'Timed out', status: 504, detail: 'The read took longer than 5 s and was stopped.', requestId: 'req_8f3a91c2' });
      await settle();
    });

    expect(screen.getAllByText('The read took longer than 5 s and was stopped.').length).toBeGreaterThan(0);
    expect(screen.getByText('req_8f3a91c2')).toBeDefined();
    await act(async () => {
      await userEvent.setup().click(screen.getAllByRole('button', { name: 'Try again' })[0] ?? document.body);
    });
    expect(made.history.calls.neighbourhood).toHaveLength(2);
  });

  it('says it shows a past state, and goes back to live with the route’s time taken away', async () => {
    const at = '1699996400000000';
    const made = mount({ params: { ...paramsOf(REQUEST), at } });
    await ready(made);

    expect(screen.getByText(/^As it was at /u)).toBeDefined();
    expect(made.params().at).toBe(at);
    await act(async () => {
      await userEvent.setup().click(screen.getAllByRole('button', { name: 'Back to live' })[0] ?? document.body);
    });

    expect(made.params().at).toBeUndefined();
    expect(made.history.calls.neighbourhood.at(-1)?.request.at).toBe('');
  });

  it('finds a resource by the start of its name within a kind, and centres on the one chosen: a new entry in the tab’s history', async () => {
    const made = await finding();

    expect(made.history.calls.find.at(-1)?.request).toEqual({ target: { pluginID: PLUGIN, route: { connection: 'north' } }, type: 'widgets', prefix: '', at: '', limit: FIND_PAGE, cursor: '', includeRemoved: false });
    const other = address('widgets', 'checkout-api', CHECKOUT);
    await act(async () => {
      made.history.calls.find.at(-1)?.resolve(matches([match('widgets', 'checkout-api', CHECKOUT)]));
      await settle();
    });
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: /checkout-api/u }));
    });

    expect(made.params().resource).toBe(addressKeyOf(other));
    expect(made.tabs.canBack()).toBe(true);
  });

  it('says what the finder finds for the time shown, and how each match stands now when that time is a past one', async () => {
    await finding();
    expect(screen.getByText(/^Finds the resources that exist now, by the start of their name\./u)).toBeDefined();
    cleanup();

    const made = await finding({ at: '1699996400000000' });
    expect(screen.getByText(/^Finds the resources that existed at the time shown, by the start of their name\./u)).toBeDefined();
    await act(async () => {
      made.history.calls.find.at(-1)?.resolve(matches([match('widgets', 'old', CHECKOUT, 'removed'), match('widgets', 'kept', CHECKOUT)]));
      await settle();
    });

    expect(screen.getByText('removed since')).toBeDefined();
    expect(within(screen.getByRole('list', { name: 'Matching resources' })).getAllByRole('button')).toHaveLength(2);
  });

  it('adds the next page to the list when asked, and says what the history could not observe', async () => {
    const made = await finding();
    await act(async () => {
      made.history.calls.find.at(-1)?.resolve(matches([match('widgets', 'aa', CHECKOUT)], 'c1', { partial: true, unobserved: [], unobservedTotal: 1 }));
      await settle();
    });
    expect(screen.getByText(/^Part of this kind was not observed at this time/u)).toBeDefined();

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

    expect(screen.queryByText('No resource of this kind matches.')).toBeNull();
    expect(screen.getByText('Still looking… 1 page read, and the history has not looked through everything yet.')).toBeDefined();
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

    expect(screen.getByText(`The search read ${String(FIND_ROUND_PAGES)} pages and stopped before it had looked through all of them.`)).toBeDefined();
    expect(screen.queryByText('No resource of this kind matches.')).toBeNull();
    expect(screen.queryByText(/^Still looking/u)).toBeNull();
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

    expect(screen.getByText('No resource of this kind matches.')).toBeDefined();
  });

  it('says the time when nothing of the kind matched at the past time the page shows, and not that nothing matches', async () => {
    const made = await finding({ at: '1699990000000000' });
    await act(async () => {
      made.history.calls.find.at(-1)?.resolve(matches([]));
      await settle();
    });

    expect(screen.getByText(/^No resource of this kind matched at .+\.$/u)).toBeDefined();
    expect(screen.queryByText('No resource of this kind matches.')).toBeNull();
  });

  it('offers to include the resources that were removed, on once a name is typed, and says what the finder finds for each choice', async () => {
    const made = await finding();
    const include = () => screen.getByRole('switch', { name: 'Include removed resources' });

    expect(include().getAttribute('aria-checked')).toBe('false');
    expect(screen.getByText(/^Finds the resources that exist now, by the start of their name\. Turn on “Include removed resources” to find the ones that were removed too\./u)).toBeDefined();
    await act(async () => {
      await userEvent.setup().type(screen.getByRole('searchbox', { name: 'Find by name' }), 'c');
    });
    await act(async () => {
      made.timers.rest();
      await settle();
    });

    expect(include().getAttribute('aria-checked')).toBe('true');
    expect(made.history.calls.find.at(-1)?.request).toMatchObject({ prefix: 'c', includeRemoved: true });
    expect(screen.getByText(/^Finds the resources that exist now and the ones that were removed, by the start of their name\. A resource removed before the history started is not found\./u)).toBeDefined();

    await act(async () => {
      await userEvent.setup().click(include());
    });
    expect(include().getAttribute('aria-checked')).toBe('false');
    expect(made.history.calls.find.at(-1)?.request).toMatchObject({ prefix: 'c', includeRemoved: false });
  });

  it('lists a resource that was removed with when it was, and opens the graph as it was just before, with a banner that says it was removed', async () => {
    const made = await finding();
    const removedAt = '1699990000000000';
    await act(async () => {
      made.history.calls.find.at(-1)?.resolve(matches([match('widgets', 'old-api', CHECKOUT, 'removed', { at: removedAt })]));
      await settle();
    });

    const row = screen.getByRole('button', { name: /old-api/u });
    expect(row.textContent).toMatch(/Removed .+/u);
    await act(async () => {
      await userEvent.setup().click(row);
    });
    expect(made.params().at).toBe('1699989999999999');
    expect(made.params().resource).toBe(addressKeyOf(address('widgets', 'old-api', CHECKOUT)));

    await act(async () => {
      made.history.calls.neighbourhood.at(-1)?.resolve(neighbourhood([node('widgets', 'old-api', 0, 'removed', CHECKOUT)]));
      await settle();
    });
    expect(screen.queryByText('This resource was removed')).toBeNull();
    await act(async () => {
      made.history.calls.history.at(-1)?.resolve(versions([version('1699980000000000', removedAt, { endReason: 'removed' })]));
      await settle();
    });

    expect(screen.getByText('This resource was removed')).toBeDefined();
    expect(screen.getByText(/^It was removed .+\. What is drawn is what was recorded of it: it can’t be opened live\.$/u)).toBeDefined();
  });

  it('names the tab for the resource it shows', () => {
    const made = mount();
    expect(made.tabs.getSnapshot().tabs[made.tabId]?.face.title).toBe('Graph · w1');
  });

  it('draws the inspector of a resource of the filters’ list: a kind with no resource of it left is a real zero, and an unrecorded relationship is said so', async () => {
    const made = mount();
    await ready(made, READ, info({ recording: recording({ unrecordedRelationships: ['selects'] }) }));

    expect(screen.getByRole('checkbox', { name: 'Selects Not recorded yet' }).getAttribute('aria-disabled')).toBe('true');
    expect(screen.getByRole('checkbox', { name: 'owns 2' })).toBeDefined();
  });

  it('draws a label whose value is not recorded by its key alone, with the sentence that says so, and never as no label', async () => {
    const made = mount();
    await ready(made);
    await selectCentre();
    await act(async () => {
      made.history.calls.history[0]?.resolve(versions([version('1000000', '', { labels: {}, withheldLabels: ['app.example/api-token'] })]));
      await settle();
    });

    const details = screen.getByRole('complementary', { name: 'Details' });
    expect(within(details).getByText('app.example/api-token')).toBeDefined();
    expect(within(details).getByText('These labels are recorded by name only: their values are not kept.')).toBeDefined();
    expect(within(details).queryByText('No labels are recorded.')).toBeNull();
  });

  it('says a sensitive kind is recorded by identity and relationships only, and draws no labels and no details for it', async () => {
    const made = mount();
    await ready(made, READ, info({ recording: recording({ types: [{ type: 'widgets', state: 'recording', partial: false, details: 'sensitive' }, { type: 'sprockets', state: 'recording', partial: false, details: 'recorded' }] }) }));
    await selectCentre();
    await act(async () => {
      made.history.calls.history[0]?.resolve(versions([version('1000000', '')]));
      await settle();
    });

    const details = screen.getByRole('complementary', { name: 'Details' });
    expect(within(details).getByText('This kind of resource is sensitive: only its identity and its relationships are recorded, with no labels and no details.')).toBeDefined();
    expect(within(details).queryByRole('heading', { name: 'Labels' })).toBeNull();
    expect(within(details).queryByRole('heading', { name: 'Recorded details' })).toBeNull();
  });

  it('says a resource that a relationship only names is not recorded at the time shown, reads no versions of it, and draws no details for it', async () => {
    const made = mount({ params: { ...paramsOf(REQUEST), at: '1699999000000000' } });
    await ready(made, neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT, true), node('sprockets', 's1', 1, 'removed', [], true)], [edge(0, 1)]));

    const banner = screen.getByText('Only referred to at this time').closest('[role]');
    expect(banner?.textContent).toContain('A relationship names this resource at this time, and the history holds no state of it');
    await selectCentre();

    const details = screen.getByRole('complementary', { name: 'Details' });
    expect(within(details).getByText('Not recorded at this time')).toBeDefined();
    expect(within(details).getByText('Not recorded')).toBeDefined();
    expect(within(details).queryByText('Reading what was recorded…')).toBeNull();
    expect(within(details).queryByRole('heading', { name: 'Labels' })).toBeNull();
    expect(made.history.calls.history).toHaveLength(0);
  });

  it('says in “What is recorded” what is kept of the resources of each kind', async () => {
    const made = mount();
    await ready(made);
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'What is recorded' }));
    });

    expect(screen.getByText('Labels and details')).toBeDefined();
    expect(screen.getByText('Recorded as its resources are met · Labels, and details as of the last recorded change')).toBeDefined();
  });
});

describe('the Graph page while the host has not started to record', () => {
  it('lists each kind with why it is not recorded, where a page that waits for ever would be, and says so in the pane', async () => {
    const made = mount();
    await act(async () => {
      made.history.calls.info[0]?.resolve(info({ recording: recording({ environment: false, types: [{ type: 'widgets', state: 'unsupportedScope', partial: false }, { type: 'sprockets', state: 'overLimit', partial: false }] }) }));
      await settle();
    });
    await act(async () => {
      made.kinds.calls[0]?.resolve(new Map([['widgets', 'Widget']]));
      await settle();
    });

    expect(screen.getByText('Nothing of North can be recorded yet')).toBeDefined();
    expect(screen.getByText('Widget')).toBeDefined();
    expect(screen.getByText('Not recorded: its resources can’t be listed by scope')).toBeDefined();
    expect(screen.getByText('Not recorded: more kinds than are recorded for one connection')).toBeDefined();
    expect(screen.getByText('Nothing can be recorded')).toBeDefined();
    expect(screen.queryByText('Not recording')).toBeNull();
  });

  it('says on the screen and in the pane that nothing can be recorded with the connection’s access, though the host names an environment, when every kind is stopped', async () => {
    const made = mount();
    await act(async () => {
      made.history.calls.info[0]?.resolve(info({ recording: recording({ environment: true, types: [{ type: 'widgets', state: 'stopped', partial: false }, { type: 'sprockets', state: 'stopped', partial: false }] }) }));
      await settle();
    });
    await act(async () => {
      made.kinds.calls[0]?.resolve(new Map([['widgets', 'Widget']]));
      await settle();
    });

    expect(screen.getByText('Nothing of North can be recorded with its access')).toBeDefined();
    expect(screen.getByText('Widget')).toBeDefined();
    expect(screen.getAllByText('Stopped: this connection can’t read it')).toHaveLength(2);
    expect(screen.getByText('Nothing can be recorded with this connection’s access')).toBeDefined();
    expect(screen.queryByText('Recording')).toBeNull();
    expect(screen.queryByText('Nothing can be recorded')).toBeNull();
  });

  it('says in the pane how many of the kinds are recorded when some are stopped, and "Recording" only when every kind the host means to record is', async () => {
    const some = mount();
    await act(async () => {
      some.history.calls.info[0]?.resolve(info({ recording: recording({ environment: true, types: [{ type: 'widgets', state: 'recording', partial: false }, { type: 'sprockets', state: 'stopped', partial: false }, { type: 'gadgets', state: 'stopped', partial: false }] }) }));
      await settle();
    });
    expect(screen.getByText('Recording 1 of 3 kinds')).toBeDefined();
    expect(screen.queryByText('Recording')).toBeNull();
    cleanup();

    // A kind the host never meant to record is not one it fails to record.
    const all = mount();
    await act(async () => {
      all.history.calls.info[0]?.resolve(info({ recording: recording({ environment: true, types: [{ type: 'widgets', state: 'recording', partial: false }, { type: 'gadgets', state: 'unsupportedScope', partial: false }] }) }));
      await settle();
    });
    expect(screen.getByText('Recording')).toBeDefined();
    cleanup();

    const starting = mount();
    await act(async () => {
      starting.history.calls.info[0]?.resolve(info({ recording: recording({ environment: true, types: [{ type: 'widgets', state: 'starting', partial: false }, { type: 'sprockets', state: 'stopped', partial: false }] }) }));
      await settle();
    });
    expect(screen.getByText('Starting to record')).toBeDefined();
    expect(screen.queryByText('Recording')).toBeNull();
  });

  it('does not say recording of a connection whose kinds are listed only in part, and says so beside each kind', async () => {
    const made = mount();
    await act(async () => {
      made.history.calls.info[0]?.resolve(info({ recording: recording({ environment: true, types: [{ type: 'widgets', state: 'incomplete', partial: false }, { type: 'sprockets', state: 'stopped', partial: false }] }) }));
      await settle();
    });
    await act(async () => {
      made.kinds.calls[0]?.resolve(new Map([['widgets', 'Widget']]));
      await settle();
    });

    expect(screen.getByText('Nothing can be recorded with this connection’s access')).toBeDefined();
    expect(screen.getByText('Listed in part: not read until the whole list is')).toBeDefined();
    expect(screen.queryByText('Recording')).toBeNull();
    cleanup();

    const some = mount();
    await act(async () => {
      some.history.calls.info[0]?.resolve(info({ recording: recording({ environment: true, types: [{ type: 'widgets', state: 'recording', partial: false }, { type: 'sprockets', state: 'incomplete', partial: false }] }) }));
      await settle();
    });
    expect(screen.getByText('Recording 1 of 2 kinds')).toBeDefined();
  });

  it('says in the pane that recording is starting, not that it is off, while the host has not named the environment', async () => {
    const made = mount();
    await act(async () => {
      made.history.calls.info[0]?.resolve(info({ recording: recording({ environment: false }) }));
      await settle();
    });

    expect(screen.getByText('Starting to record')).toBeDefined();
    expect(screen.queryByText('Not recording')).toBeNull();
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
  it('draws the axis as off, with the reason, while no resource is chosen, and never as one that could not be read', async () => {
    const made = mount({ params: { plugin: PLUGIN, connection: 'north' } });
    await act(async () => {
      made.history.calls.info[0]?.resolve(info());
      await settle();
    });

    expect(screen.getAllByText('Choose a resource to see when it changed').length).toBeGreaterThan(0);
    expect(screen.queryByText(/could not be read/u)).toBeNull();
  });

  it('offers one more step as an information banner when the graph stops at the steps asked for, and shows it', async () => {
    const made = mount();
    await ready(made, neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)], [], {}, ['depth']));

    expect(screen.getByText('More beyond 2 steps')).toBeDefined();
    expect(screen.queryByText(/Some are left out/u)).toBeNull();
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Show 3 steps' }));
    });

    expect(made.params().depth).toBe('3');
  });
});

describe('the Graph page: the axis of a young history', () => {
  it('offers all of a history that is ten minutes old, with its age, and no preset that would show the same', async () => {
    const made = mount();
    await ready(made, READ, info({ historyStart: String(BigInt(NOW_MS) * 1000n - 10n * 60_000_000n) }));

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
      made.history.calls.history[0]?.resolve(scanned(versions([version('1699999000000000', '', { fromGap: '1699998000000000' })])));
      await settle();
    });

    const details = screen.getByRole('complementary', { name: 'Details' });
    expect(within(details).getByText(/^Some time between .+ and .+$/u)).toBeDefined();
    expect(within(details).getByText(/^The history did not read every gap in what it observed for this answer/u)).toBeDefined();
  });

  it('says a removed resource went some time between two moments when its last version ended after a gap', async () => {
    const made = mount({ params: { ...paramsOf(REQUEST), at: '1699996400000000' } });
    await ready(made, neighbourhood([node('widgets', 'w1', 0, 'removed', CHECKOUT), node('sprockets', 's1', 1)], [edge(0, 1)]));
    await selectCentre();
    const ended = versions([version('1699990000000000', '1699999000000000', { endReason: 'removed', toGap: '1699998000000000' })]);
    await act(async () => {
      for (const call of made.history.calls.history) {
        call.resolve(ended);
      }

      await settle();
    });

    expect(within(screen.getByRole('complementary', { name: 'Details' })).getByText(/It was removed some time between .+ and .+\./u)).toBeDefined();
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

    expect(within(screen.getByRole('region', { name: 'The time axis as a list' })).getByText(/^Found after a gap, time unknown, from /u)).toBeDefined();
  });

  it('says the bars of a range may place a change later than it happened when the read of the changes named the bound on its work', async () => {
    const made = mount();
    await ready(made);
    await act(async () => {
      made.history.calls.changes[0]?.resolve(scanned(changes(['1699999000000000'])));
      await settle();
    });

    expect(screen.getByText(/^The history did not read every gap in what it observed for this range/u)).toBeDefined();
  });
});

describe('the Graph page: the History view', () => {
  const NEWEST = version('1699999000000000', '', { labels: { app: 'checkout', tier: 'web' }, withheldLabels: ['owner'] });
  const OLDER = version('1699990000000000', '1699999000000000', { labels: { app: 'checkout' }, withheldLabels: [] });

  /** The page on the History view of the centre, with its versions and gaps answered. */
  async function listed(read: GraphHistoryVersions = versions([NEWEST, OLDER])): Promise<Mounted> {
    const made = mount({ params: { ...paramsOf(REQUEST), view: 'history' } });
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

  it('lists the versions of the resource, and says the current one in full: what changed from the one before it, a label held by name only as that', async () => {
    await listed();

    expect(screen.getByRole('tab', { name: 'History', selected: true })).toBeDefined();
    expect(screen.getByRole('listbox', { name: /^Versions of .+ w1, newest first$/u })).toBeDefined();
    const pane = within(screen.getByRole('complementary', { name: 'Version details' }));
    expect(pane.getByRole('heading', { name: 'Labels changed' })).toBeDefined();
    expect(pane.getByText('Current version')).toBeDefined();
    expect(pane.getAllByText('Recorded by name only').length).toBeGreaterThan(0);
    expect(pane.getByText(/^A version does not hold the relationships of the resource/u)).toBeDefined();
  });

  it('says the first version recorded has nothing before it to compare with, when it is chosen', async () => {
    await listed();
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('option', { name: /First recorded/u }));
    });

    const pane = within(screen.getByRole('complementary', { name: 'Version details' }));
    expect(pane.getByText('The first version recorded')).toBeDefined();
    expect(pane.getByText('Earlier version')).toBeDefined();
  });

  it('shows the graph at the time the version began, which leaves History for Explore at that time and writes it to the route', async () => {
    const made = await listed();
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('button', { name: 'Show the graph at this time' }));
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

    expect(screen.getByText(/^The gaps in what was observed couldn’t be read/u)).toBeDefined();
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

describe('the Graph page: the comparison of two times', () => {
  const A = '1699990000000000';
  const B = '1699999000000000';
  const THEN = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's1', 1)], [edge(0, 1)]);
  const NOW = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT), node('sprockets', 's2', 1)], [edge(0, 1)]);
  const CHANGED = changePage([nodeChange('modified', '1699995000000000', 'widgets', 'w1', '', CHECKOUT), nodeChange('added', '1699996000000000', 'sprockets', 's2')]);

  /** The page on a comparison of A and B, its two neighbourhoods and the changes between them answered. */
  async function comparing(read: { readonly then?: typeof THEN; readonly now?: typeof NOW; readonly changes?: typeof CHANGED } = {}): Promise<Mounted> {
    const made = mount({ params: { ...paramsOf(REQUEST), at: A, compare: B } });
    await act(async () => {
      made.history.calls.info[0]?.resolve(info());
      await settle();
    });
    await act(async () => {
      made.history.calls.neighbourhood[0]?.resolve(read.then ?? THEN);
      made.history.calls.neighbourhood[1]?.resolve(read.now ?? NOW);
      made.history.calls.changes.filter((call) => call.request.from === A).at(-1)?.resolve(read.changes ?? CHANGED);
      await settle();
    });
    return made;
  }

  it('lists the changes between the two times beside the graph, counts what was added, removed and changed, and says what is compared where it shows them', async () => {
    await comparing();

    expect(screen.getByRole('switch', { name: 'Compare two times', checked: true })).toBeDefined();
    expect(screen.getByText('Only what is around the centre at the earlier time or at the later one is compared.')).toBeDefined();
    expect(screen.getByRole('listbox', { name: /^Changes between/u })).toBeDefined();
    expect(screen.getAllByRole('option').length).toBeGreaterThanOrEqual(2);
    for (const count of ['1 added', '1 removed', '1 changed']) {
      expect(screen.getByText(count)).toBeDefined();
    }
  });

  it('says what is compared in a line of its own, with the rest behind More, and closes the note for good when it is dismissed', async () => {
    await comparing();
    const user = userEvent.setup();

    // One line: the rest is held back, and nothing of it is read until it is asked for.
    expect(screen.queryByText(/A resource that was joined to it only for a while between them is not here/u)).toBeNull();
    expect(screen.queryByText('What is compared')).toBeNull();
    await act(async () => {
      await user.click(screen.getByRole('button', { name: 'More' }));
    });
    expect(screen.getByText(/A resource that was joined to it only for a while between them is not here, and a change to it is not listed\./u)).toBeDefined();

    await act(async () => {
      await user.click(screen.getByRole('button', { name: 'Dismiss this note' }));
    });
    expect(screen.queryByText('Only what is around the centre at the earlier time or at the later one is compared.')).toBeNull();

    // It does not come back when the comparison is turned off and on again.
    await act(async () => {
      await user.click(screen.getByRole('switch', { name: 'Compare two times' }));
    });
    await act(async () => {
      await user.click(screen.getByRole('switch', { name: 'Compare two times' }));
    });
    expect(screen.getByRole('switch', { name: 'Compare two times', checked: true })).toBeDefined();
    expect(screen.queryByText('Only what is around the centre at the earlier time or at the later one is compared.')).toBeNull();
  });

  it('says no change was found, and not that nothing changed, when part of what it compares was not observed; and that nothing changed only when all of it was', async () => {
    const unobserved = neighbourhood([node('widgets', 'w1', 0, 'live', CHECKOUT)], [], { partial: true, unobserved: [{ environment: 'e', type: 'sprockets', scope: '' }], unobservedTotal: 1 });
    await comparing({ then: unobserved, changes: changePage() });

    expect(screen.getByText('No change was found between these times')).toBeDefined();
    expect(screen.queryByText('Nothing changed between these times')).toBeNull();
    expect(screen.getByText(/^1 resource is drawn as last known, with no mark/u)).toBeDefined();

    cleanup();
    const seen = await comparing({ then: THEN, now: THEN, changes: changePage() });
    expect(screen.queryByText('Nothing changed between these times')).toBeNull();
    await act(async () => {
      seen.history.calls.coverage.at(-1)?.resolve(coverageResult([{ population: { environment: 'env', type: 'widgets', scope: 'region=checkout' }, firstObserved: '1', observedSince: '', gaps: [] }]));
      await settle();
    });
    expect(screen.getByText('Nothing changed between these times')).toBeDefined();
  });

  it('says how a resource that changed stands at the two times, by comparing the versions it had at each', async () => {
    const made = await comparing();
    await act(async () => {
      await userEvent.setup().click(screen.getByRole('option', { name: /w1/u }));
    });
    await act(async () => {
      made.history.calls.history.at(-2)?.resolve(versions([version(A, '', { attributes: { phase: 'Running', restarts: 1 } })]));
      made.history.calls.history.at(-1)?.resolve(versions([version(B, '', { attributes: { phase: 'Running', restarts: 3 } })]));
      await settle();
    });

    const pane = within(screen.getByRole('complementary', { name: 'Details' }));
    expect(pane.getByText('Changed between the two times.')).toBeDefined();
    expect(pane.getByText('Earlier time')).toBeDefined();
    expect(pane.getByText('Later time')).toBeDefined();
    expect(pane.getByText('restarts')).toBeDefined();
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
