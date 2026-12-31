import { MenuHost } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi, type Mock } from 'vitest';
import type { TabsStore } from '../../../shell';
import type { HostConnection } from '../../../shell/connections/types';
import type { LoadFailure } from '../../loader/failure';
import type { PluginEntry } from '../../loader/pluginStore';
import { createActivityFeed } from '../../../shell/panel/activity';
import { createOperations } from '../../../shell/panel/operations';
import { followNeeds } from './followNeeds';
import { HomeContent, homePage } from './homePage';
import {
  connection,
  connectionStore,
  hostConnections,
  pageTabs,
  pluginSource,
  readyEntry,
  saidOf,
  type FakeHost,
  type FakePlugins,
} from './homeTesting';
import { NoTabs } from '../pages/NoTabs';
import { labelled } from '../../../shell/connections/labels';
import { createHostProblems } from '../problems/store';
import { fakeProblemsService } from '../problems/testing';
import { folderCard } from '../organization/folderTesting';

// Home as the window makes it (homePage.tsx): what it reads of the plugins and the connections, what a choice does, the menu of a row, the Retry, and what it tells a person who cannot see it. The tab's page and the empty window are one
// component (decision A17), so each thing here is held in both. What a page draws of the rows it is given is `Home.test.tsx`; what the rows are made of is `homeModel.test.ts`.

const acme = readyEntry('acme', 'Acme', { order: 1, icon: 'layers', accent: 'green' });
const beta = readyEntry('beta', 'Beta', { order: 2, icon: 'box' });

const STARTING = [
  connection('acme', 'a1', 'staging', 'connected', { detail: 'managed · north-1' }),
  connection('acme', 'a2', 'production'),
  connection('beta', 'b1', 'sandbox', 'disconnected'),
];

// The page loads this code when it is first asked for. On a busy machine that takes longer than a test may, and is none of what the tests are about.
beforeAll(async () => {
  await Promise.all([
    import('../organization/FolderPlace'),
    import('../leftopen/HomeLeftOpen'),
    import('../problems/HomeResolved'),
    import('../problems/resolved'),
  ]);
}, 60_000);

type Surface = 'tab' | 'window';
type Mounted = {
  readonly plugins: FakePlugins;
  readonly host: FakeHost;
  readonly openPlugin: Mock<(plugin: string, event: unknown) => void>;
  readonly load: Mock<(plugin: string) => void>;
  readonly settings: Mock<(target: string) => void>;
};

/** What the window knows: `connections: null` is a window with no connection API; `menu: false` mounts no menu host. */
type Options = {
  readonly connections?: readonly HostConnection[] | null;
  readonly loaded?: boolean;
  readonly entries?: readonly PluginEntry[];
  readonly failed?: boolean;
  readonly menu?: boolean;
  readonly reading?: readonly string[];
  /** The tabs of the window, which keep what the page gives them. */
  readonly tabs?: TabsStore;
};

/** Home in the surface, over fake stores. */
function mount(surface: Surface, options: Options = {}): Mounted {
  const plugins = pluginSource(options.entries ?? [acme, beta]);
  const host = hostConnections(
    connectionStore(options.connections ?? STARTING, {
      loaded: options.loaded ?? true,
      failed: options.failed ?? false,
      reading: options.reading,
    }),
  );
  const openPlugin = vi.fn<(plugin: string, event: unknown) => void>();
  const load = vi.fn<(plugin: string) => void>();
  const settings = vi.fn<(target: string) => void>();
  const connections = options.connections === null ? undefined : host;
  const { Page } = homePage;
  const tabs = options.tabs ?? pageTabs();
  const content =
    surface === 'tab' ? (
      <Page
        tabs={tabs}
        tabId="tab-1"
        plugins={plugins}
        onRetry={load}
        openSettings={settings}
        openPlugin={openPlugin}
        connections={connections}
      />
    ) : (
      <NoTabs
        none
        plugins={plugins}
        connections={connections}
        onRetry={load}
        openSettings={settings}
        onOpen={(id) => {
          openPlugin(id, undefined);
        }}
      />
    );
  render(options.menu === false ? content : <MenuHost>{content}</MenuHost>);
  return { plugins, host, openPlugin, load, settings };
}

const connections = () => screen.getByRole('region', { name: 'Connections' });
const recent = () => screen.getByRole('region', { name: 'Recent' });
/** The row of each connection in the region: of the table, or the button of a part. */
const rowsOf = (region: HTMLElement): HTMLElement[] =>
  [...region.querySelectorAll<HTMLElement>('[data-home-part="connection"]')].map(
    (drawn) => drawn.closest('tr') ?? drawn,
  );
const nameOf = (row: HTMLElement): string | null | undefined =>
  row.querySelector('[data-home-part="name"]')?.textContent;
/** What a row of the table says beside its name. */
const cellsOf = (row: HTMLElement): string =>
  [...row.querySelectorAll('td:not([data-ov-kind="select"])')]
    .map(
      (one) =>
        one.querySelector('[role="img"]')?.getAttribute('aria-label') ??
        (one.querySelector('[data-ov-role], [data-home-part="details"]') ?? one).textContent,
    )
    .join('|');
/** The row of the connection called `name`, in `region` (the whole page by default): by its name, so that a test of what a row does does not depend on what else the row says. */
const row = (name: string, region: HTMLElement = document.body): HTMLElement => {
  const found = rowsOf(region).find((each) => nameOf(each) === name);
  if (found === undefined) {
    throw new Error(`no row is called ${name}`);
  }

  return found;
};

const announced = (): string =>
  document.querySelector('[data-home-part="announcement"]')?.textContent ?? '';
const menu = (name: string) => screen.queryByRole('menu', { name });
const item = (name: string) => screen.getByRole('menuitem', { name });
const focus = (element: HTMLElement) => {
  act(() => {
    element.focus();
  });
};

const rightClick = (element: Element) =>
  fireEvent.contextMenu(element, { button: 2, clientX: 30, clientY: 40 });

let shown: HTMLStyleElement;

beforeEach(() => {
  // A table that is not laid out draws no row of a long list.
  vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(800);
  // jsdom has no Popover API: the setup's stand-in marks an element and nothing shows it, and a popover is `display: none` until a rule says otherwise, which makes it inaccessible to the queries (the terminal's menu tests do the same).
  shown = document.createElement('style');
  shown.textContent = '[popover] { display: block !important; }';
  document.head.append(shown);
});

afterEach(() => {
  cleanup();
  shown.remove();
  window.localStorage.clear();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('one component for the tab and for the empty window', () => {
  const column = (name: string): string =>
    (document.querySelector(`[data-home-part="${name}"]`)?.outerHTML ?? '').replace(/_r_\w+_/g, '');
  /** What the two columns of the page hold. The ids that the menu's hook makes for each mounted component are left out: they say nothing of what is drawn. */
  const drawn = (): string[] => [column('main'), column('side')];

  it('draws the same two columns in both, whatever the connections, Recent and the Retry hold', () => {
    const drawnWith = (surface: Surface, state: Options): string[] => {
      const { host } = mount(surface, { ...state, menu: false });
      act(() => {
        host.organization.say(saidOf(STARTING, { recents: [['beta', 'b1']] }));
      });
      const columns = drawn();
      cleanup();
      return columns;
    };

    for (const state of [
      {},
      { failed: true },
      { loaded: false, connections: [] },
      { connections: null },
    ] as const) {
      const tab = drawnWith('tab', state);
      expect(tab.join(''), 'the plugins').toContain('Plugins you can open');
      expect(drawnWith('window', state)).toEqual(tab);
    }
  });

  it('puts a part that comes late under those that are there', () => {
    const { host } = mount('tab');
    const parts = (): Array<string | null> =>
      [...document.querySelectorAll('[data-home-part="side"] section')].map((part) =>
        part.getAttribute('aria-label'),
      );
    act(() => {
      host.organization.say(saidOf(STARTING));
    });
    expect(parts()).toEqual(['Plugins you can open']);
    act(() => {
      host.organization.say(saidOf(STARTING, { recents: [['beta', 'b1']] }));
    });
    expect(parts()).toEqual(['Plugins you can open', 'Recent']);
  });

  it('says that no tab is open in the window, and not in the tab', () => {
    mount('window', { menu: false });
    expect(screen.getByText('No tabs are open.')).toBeInTheDocument();
    cleanup();

    mount('tab', { menu: false });
    expect(screen.queryByText('No tabs are open.')).toBeNull();
  });
});

describe('several connections at once', () => {
  const FOLDERS = [
    {
      key: 'g_pay',
      name: 'Payments',
      of: [
        ['acme', 'a1'],
        ['acme', 'a2'],
      ],
      count: 2,
    },
    {
      key: 'g_lab',
      name: 'Lab',
      of: [
        ['acme', 'a2'],
        ['beta', 'b1'],
      ],
      count: 2,
    },
  ] as const;
  const several = (options: Options = {}, more: Parameters<typeof saidOf>[1] = {}): Mounted => {
    const mounted = mount('tab', options);
    act(() => {
      mounted.host.organization.say(saidOf(STARTING, { folders: FOLDERS, ...more }));
    });
    return mounted;
  };

  const boxes = (name: string) => screen.getAllByRole('checkbox', { name: `Select ${name}` });
  const footer = () => screen.getByText(/ selected$/).textContent;
  const label = (one: HTMLElement) => one.textContent;

  it('are ticked wherever they stand, and count once', () => {
    several();
    const [inPayments, inLab] = boxes('production');
    fireEvent.click(inPayments);
    expect(inLab).toBeChecked();
    expect(footer()).toBe('1 selected');
    expect(screen.getByText('Also ticked in Payments, Lab')).toBeInTheDocument();
    fireEvent.click(boxes('Lab')[0]);
    expect(footer(), 'a heading takes all below it').toBe('2 selected');
    expect(boxes('Payments')[0]).toHaveProperty('indeterminate', true);
  });

  it('stay ticked while something is searched for, and with the tab', () => {
    const tabs = pageTabs();
    several({ tabs });
    fireEvent.click(boxes('staging')[0]);
    fireEvent.click(boxes('sandbox')[0]);
    fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'sand' } });
    expect(footer()).toBe('2 selected');
    expect(screen.getByText('1 not shown')).toBeInTheDocument();
    cleanup();
    several({ tabs, reading: ['beta'] });
    fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'sand' } });
    expect(screen.getByText(/^1 not shown · Reading connections of Beta/)).toBeInTheDocument();
    cleanup();
    several({ tabs });
    expect(footer()).toBe('2 selected');
    expect(boxes('staging')[0]).toBeChecked();
  });

  it('are what the menu of a ticked row is for, and no other row', async () => {
    const { host } = several({}, { keepers: ['beta'] });
    fireEvent.click(boxes('staging')[0]);
    fireEvent.click(boxes('production')[0]);
    fireEvent.click(boxes('sandbox')[0]);
    rightClick(row('staging'));
    expect(screen.getByRole('group', { name: '3 connections' })).toBeInTheDocument();
    expect(screen.getAllByRole('menuitem').map(label)).toEqual([
      'Add to favorites',
      'Add to folder…',
      'Move 2 to folder…',
      'Remove 2 from Payments',
      'Clear selection',
    ]);
    fireEvent.click(item('Remove 2 from Payments'));
    expect(host.folders.remove).toHaveBeenCalledWith(expect.objectContaining({ key: 'g_pay' }), [
      expect.objectContaining({ key: 'a1' }),
      expect.objectContaining({ key: 'a2' }),
    ]);
    // One change ends before the next one begins.
    await act(async () => Promise.resolve());
    rightClick(row('staging'));
    fireEvent.click(item('Add to favorites'));
    expect(host.cards.favourites).toHaveBeenCalledWith(
      [expect.objectContaining({ key: 'a1' }), expect.objectContaining({ key: 'a2' })],
      true,
      '1 is left out: Beta keeps its own favorites.',
    );
    rightClick(row('staging'));
    fireEvent.click(item('Clear selection'));
    expect(screen.queryByText(/ selected$/)).toBeNull();
    fireEvent.click(boxes('staging')[0]);
    rightClick(row('sandbox'));
    expect(item('Open')).toBeInTheDocument();
  });

  it('that are taken out say so after half a second, and no second change begins until that has ended', async () => {
    const { host } = several();
    const list = () => document.querySelector('[data-home-part="list"]');
    const answer = Promise.withResolvers<boolean>();
    vi.mocked(host.folders.remove).mockReturnValue(answer.promise);
    vi.useFakeTimers();
    try {
      const first = row('staging');
      fireEvent.keyDown(first, { key: 'Delete' });
      fireEvent.keyDown(first, { key: 'Delete' });
      expect(host.folders.remove).toHaveBeenCalledOnce();
      act(() => {
        vi.advanceTimersByTime(400);
      });
      expect(list()).not.toHaveTextContent('Removing');
      act(() => {
        vi.advanceTimersByTime(200);
      });
      expect(list()).toHaveTextContent('Removing staging from Payments…');
      expect(announced()).toBe('Removing staging from Payments…');
      await act(async () => {
        answer.resolve(true);
      });
      expect(list()).not.toHaveTextContent('Removing');
      fireEvent.keyDown(first, { key: 'Delete' });
      expect(host.folders.remove).toHaveBeenCalledTimes(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it('say in the menu of a single row too that a favorite has to wait for a change that is under way', () => {
    const { host } = several();
    vi.mocked(host.folders.remove).mockReturnValue(new Promise(() => undefined));
    fireEvent.keyDown(row('staging'), { key: 'Delete' });
    fireEvent.contextMenu(row('production'));
    const star = item('Add to favorites');
    expect(star).toHaveAttribute('aria-disabled', 'true');
    fireEvent.click(star);
    expect(host.cards.favourites).not.toHaveBeenCalled();
  });

  it('are taken by the keys: Space, all, and Escape gives them back', () => {
    several();
    const first = row('staging');
    focus(first);
    fireEvent.keyDown(first, { key: ' ' });
    expect(footer()).toBe('1 selected');
    fireEvent.keyDown(first, { key: 'a', ctrlKey: true });
    expect(footer()).toBe('3 selected');
    fireEvent.keyDown(first, { key: 'Escape' });
    expect(screen.queryByText(/ selected$/)).toBeNull();
    expect(first).toHaveFocus();
  });

  it('leave a search first by Escape, and are given back with the next one', () => {
    several();
    fireEvent.click(boxes('staging')[0]);
    const field = screen.getByRole('searchbox');
    fireEvent.change(field, { target: { value: 'sand' } });
    focus(row('sandbox'));
    fireEvent.keyDown(row('sandbox'), { key: 'Escape' });
    expect(field).toHaveValue('');
    expect(field).toHaveFocus();
    expect(footer()).toBe('1 selected');
    fireEvent.keyDown(field, { key: 'Escape' });
    expect(screen.queryByText(/ selected$/)).toBeNull();
  });

  it('are ticked by the box alone: a press on the row does what it does with nothing ticked', () => {
    const { host } = several();
    fireEvent.click(boxes('staging')[0]);
    fireEvent.click(within(row('sandbox')).getByText('sandbox'));
    expect(host.go).toHaveBeenCalledTimes(1);
    expect(footer()).toBe('1 selected');
    fireEvent.click(boxes('sandbox')[0].closest('td')!);
    expect(host.go).toHaveBeenCalledTimes(1);
    expect(footer()).toBe('2 selected');
  });

  it('say why the star is off where an app keeps its own', () => {
    several({}, { keepers: ['beta'] });
    fireEvent.click(boxes('sandbox')[0]);
    expect(screen.getByRole('button', { name: 'Add to favorites' })).toHaveAccessibleDescription(
      'Beta keeps its own favorites. Open Beta and mark them there.',
    );
    cleanup();
    several({}, { keepers: ['acme', 'beta'] });
    fireEvent.click(boxes('sandbox')[0]);
    fireEvent.click(boxes('staging')[0]);
    expect(screen.getByRole('button', { name: 'Add to favorites' })).toHaveAccessibleDescription(
      'Acme and Beta keep their own favorites. Open them and mark them there.',
    );
  });

  it('leave their folder by Delete, once, and Backspace takes nothing away', () => {
    const { host } = several();
    const first = row('staging');
    focus(first);
    fireEvent.keyDown(first, { key: 'Delete', repeat: true });
    fireEvent.keyDown(first, { key: 'Backspace' });
    expect(host.folders.remove).not.toHaveBeenCalled();
    fireEvent.keyDown(first, { key: 'Delete' });
    expect(host.folders.remove).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ key: 'g_pay' }),
      [expect.objectContaining({ key: 'a1' })],
    );
    const heading = boxes('Payments')[0].closest('tr')!;
    fireEvent.keyDown(heading, { key: 'Delete' });
    expect(host.folders.remove).toHaveBeenCalledTimes(1);
  });

  it('give the focus to the list when Clear selection leaves with them', () => {
    several();
    fireEvent.click(boxes('staging')[0]);
    const clear = screen.getByRole('button', { name: 'Clear selection' });
    focus(clear);
    fireEvent.click(clear);
    expect(document.activeElement).toBe(boxes('Payments')[0].closest('tr')!);
  });
});

describe('what the person puts away', () => {
  const bad = (failure: string) => connection('acme', 'a', 'one', 'failed', { failure });
  const needs = () => screen.queryByRole('region', { name: 'Needs you' });

  it('stays away in the next page and window, and comes back when another start fails', () => {
    const { host } = mount('tab', { connections: [bad('r1')] });
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss one' }));
    expect(needs()).toBeNull();
    cleanup();
    const next = mount('window', { connections: [bad('r1')] });
    expect(needs()).toBeNull();
    act(() => {
      next.host.store.set({ connections: [bad('r2')] });
    });
    expect(needs()).toHaveTextContent('one');
    expect(host.store.startOver).not.toHaveBeenCalled();
  });

  it('keeps a plugin that did not load away in this window, whatever another window has of it', () => {
    const failure = { kind: 'broken', message: '', detail: '' } as const;
    mount('tab', { entries: [acme, { id: 'beta', name: 'Beta', phase: 'failed', failure }] });
    fireEvent.click(screen.getByRole('button', { name: /^Dismiss Beta/ }));
    expect(needs()).toBeNull();
    // Another window, where it runs.
    vi.useFakeTimers();
    const done = async (): Promise<undefined> => Promise.resolve(undefined);
    const operations = createOperations({
      feed: createActivityFeed({ cancel: done, markRead: done, clear: done, restore: done }).feed,
      resolve: { plugin: (id) => ({ id: id ?? 'host', name: 'A' }), connection: () => undefined },
    });
    const stop = followNeeds(pluginSource([acme, beta]), undefined, operations)(vi.fn());
    vi.runAllTimers();
    stop();
    vi.useRealTimers();
    expect(window.localStorage.getItem('ov.home.away')).toBeNull();
  });

  it('is said when a press failed again', async () => {
    const { host } = mount('tab', { connections: [bad('r1')] });
    vi.mocked(host.store.startOver).mockResolvedValue({
      status: 'failed',
      state: 'failed',
      reason: 'No route.',
    });
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await act(async () => Promise.resolve());
    expect(announced()).toBe('one failed again. No route.');
  });

  it('is not said to have failed again where it reaches another system now, for nothing was started', async () => {
    const { host } = mount('tab', { connections: [bad('r1')] });
    vi.mocked(host.store.startOver).mockResolvedValue({
      status: 'failed',
      state: 'failed',
      reason: 'It moved.',
      moved: true,
    });
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await act(async () => Promise.resolve());
    expect(announced()).toBe(
      'one reaches another system now and was not started. Review it first.',
    );
  });

  it('is said when the host did not take the answer to a loss', async () => {
    const { host } = mount('tab', { connections: [] });
    act(() => {
      host.organization.say(saidOf([], { asks: [{ state: 'recovered', noted: 7 }] }));
    });
    vi.mocked(host.organization.confirm).mockRejectedValue(new Error('refused'));
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Keep this copy' }));
      await Promise.resolve();
    });
    expect(announced()).toBe('That could not be saved. Try again.');
  });
});

describe('the connections by region', () => {
  const some = ['a', 'b', 'c'].map((key) => connection('acme', key, `n-${key}`));
  const regions = (of: Readonly<Record<string, string>>, by?: 'region' | 'app') => {
    const known = [...new Set(Object.values(of))].sort();
    const at = (region: string | undefined) =>
      some.flatMap(({ key }, index) => (of[key] === region ? [index] : []));
    return saidOf(some, {
      by: by ?? 'region',
      look: { by: by ?? 'region' },
      offers: ['environment', 'region'],
      rows: Object.fromEntries(
        Object.entries(of).map(([key, region]) => [`acme/${key}`, { region }]),
      ),
      headings: [
        ...known.map((name) => ({
          id: `region:${name}`,
          by: 'region' as const,
          name,
          rows: at(name),
        })),
        ...(at(undefined).length === 0
          ? []
          : [
              {
                id: 'region/unknown',
                by: 'region' as const,
                rest: 'unknown' as const,
                rows: at(undefined),
              },
            ]),
      ],
    });
  };
  const drawn = (): string[] =>
    [...connections().querySelectorAll('tbody tr')].map((one) => {
      const name = nameOf(one as HTMLElement);
      const details = one.querySelector('[data-home-part="details"]')?.textContent;
      return name == null
        ? (one.textContent ?? '').replace(/\d.*$/, '')
        : [name, details].filter(Boolean).join(' ');
    });

  it('stay where they stand when a plugin says another one, which their row says, until Home is opened again or the person chooses', () => {
    const { host } = mount('tab', { connections: some });
    const say = (home: ReturnType<typeof regions>) => {
      act(() => {
        host.organization.say(home);
      });
    };

    say(regions({ a: 'mid' }));
    expect(drawn()).toEqual(['mid', 'n-a', 'Not known', 'n-b', 'n-c']);
    say(regions({ a: 'mid', b: 'alpha', c: 'mid' }));
    expect(drawn()).toEqual(['mid', 'n-a', 'Not known', 'n-b region alpha', 'n-c region mid']);
    say(regions({ a: 'mid', b: 'alpha', c: 'mid' }, 'app'));
    say(regions({ a: 'mid', b: 'alpha', c: 'mid' }));
    expect(drawn()).toEqual(['alpha', 'n-b', 'mid', 'n-a', 'n-c']);
  });
});

describe.each<Surface>(['tab', 'window'])('Home in the %s', (surface) => {
  it('solves what waits: signs in, starts, loads a plugin, and tells the host that a loss is known', () => {
    const waiting = [
      connection('acme', 'a1', 'staging', 'unauthorized'),
      connection('acme', 'a2', 'production', 'forbidden'),
    ];
    const failure: LoadFailure = { kind: 'broken', message: '', detail: '' };
    const { host, plugins, load, settings } = mount(surface, { connections: waiting });
    act(() => {
      host.organization.say(saidOf(waiting, { asks: [{ state: 'lost', noted: 7 }] }));
      plugins.set([acme, { id: 'beta', name: 'Beta', phase: 'failed', failure }]);
    });
    const needs = screen.getByRole('region', { name: 'Needs you' });
    const press = (name: string, at = 0) => {
      const verbs = within(needs).queryAllByRole('button', { name });
      const more = within(needs).queryByRole('button', { name: /more$/ });
      if (verbs[at] === undefined && more !== null) {
        fireEvent.click(more);
      }

      fireEvent.click(within(needs).getAllByRole('button', { name })[at]);
    };

    press('Sign in');
    expect(host.store.startOver).toHaveBeenLastCalledWith('acme', 'a1');
    press('Settings');
    expect(settings).toHaveBeenCalledExactlyOnceWith('/settings?section=plugins&plugin=acme');
    press('Retry');
    expect(load).toHaveBeenCalledExactlyOnceWith('beta');
    press('Dismiss');
    expect(host.organization.confirm).toHaveBeenCalledExactlyOnceWith(7);
  });

  it('has the window read again when the host lists what the window does not hold, and once for each thing that the host says', () => {
    const { host } = mount(surface, { connections: [STARTING[0]] });
    act(() => {
      host.organization.say(saidOf([STARTING[0]]));
    });
    expect(host.store.changed).not.toHaveBeenCalled();
    act(() => {
      host.organization.say(saidOf(STARTING.slice(0, 2)));
    });
    expect(host.store.changed).toHaveBeenCalledTimes(1);
    act(() => {
      host.store.set({ connections: STARTING.slice(0, 2) });
    });
    expect(host.store.changed).toHaveBeenCalledTimes(1);
    expect(rowsOf(connections()).map(nameOf)).toEqual(['staging', 'production']);
  });

  it('reads again while an app does not answer, and stops when it does', async () => {
    vi.useFakeTimers();
    try {
      const { host } = mount(surface, {
        connections: [{ ...STARTING[0], state: 'unreachable', unanswered: true }],
      });
      await act(async () => vi.advanceTimersByTimeAsync(2000));
      expect(host.store.changed).toHaveBeenCalledTimes(1);
      act(() => {
        host.store.set({ connections: [STARTING[0]] });
      });
      await act(async () => vi.advanceTimersByTimeAsync(600_000));
      expect(host.store.changed).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it('offers, of a connection that is not listed, its card, its name and to take it off Home, and of one that is not there for now the first two', async () => {
    const { host } = mount(surface, { connections: [STARTING[0]] });
    act(() => {
      host.organization.say(
        saidOf(STARTING, {
          rows: { 'acme/a2': { place: 'notListed' }, 'beta/b1': { place: 'turnedOff' } },
        }),
      );
    });

    rightClick(row('sandbox'));
    expect(screen.getAllByRole('menuitem').map((one) => one.textContent)).toEqual([
      'Edit details…',
      'Add to favorites',
      'Add to folder…',
      'Copy name',
    ]);
    fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' });
    rightClick(row('production'));
    expect(screen.getAllByRole('menuitem').map((one) => one.textContent)).toEqual([
      'Edit details…',
      'Add to favorites',
      'Add to folder…',
      'Copy name',
      'Remove from Home',
    ]);
    fireEvent.click(item('Remove from Home'));
    expect(host.removeFromHome).toHaveBeenCalledWith('acme', 'a2', 'production');
  });

  it('offers the card and the favourites of a connection where the host keeps them, and the app where that does', async () => {
    const { host, openPlugin } = mount(surface);
    const names = () => screen.getAllByRole('menuitem').map((one) => one.textContent);
    rightClick(row('staging'));
    expect(names(), 'before the host has said which apps keep their own').toEqual([
      'Open',
      'Open in new tab',
      'Disconnect',
      'Copy name',
    ]);
    fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' });
    act(() => {
      host.organization.say({
        ...saidOf(STARTING, { favourites: [['acme', 'a2']] }),
        keepers: ['beta'],
      });
    });

    rightClick(row('staging'));
    expect(names()).toEqual([
      'Open',
      'Open in new tab',
      'Disconnect',
      'Edit details…',
      'Add to favorites',
      'Add to folder…',
      'Copy name',
    ]);
    fireEvent.click(item('Edit details…'));
    expect(host.cards.edit).toHaveBeenCalledWith('acme', 'a1');

    rightClick(row('production'));
    await act(async () => {
      fireEvent.click(item('Remove from favorites'));
      await Promise.resolve();
    });
    expect(host.cards.favourites).toHaveBeenCalledWith(
      [expect.objectContaining({ plugin: 'acme', key: 'a2' })],
      false,
      undefined,
    );
    expect(announced()).toBe('Removed production from favorites');

    rightClick(row('sandbox'));
    expect(names()).toEqual([
      'Open',
      'Open in new tab',
      'Edit in Beta',
      'Add to folder…',
      'Copy name',
    ]);
    fireEvent.click(item('Edit in Beta'));
    expect(openPlugin).toHaveBeenCalledWith('beta', undefined);
    expect(host.cards.edit).toHaveBeenCalledTimes(1);
  });

  it('offers Disconnect in the menu of a failed connection that still runs, and not of a start that failed', () => {
    const { host } = mount(surface, {
      connections: [
        { ...connection('acme', 'a1', 'staging', 'unreachable'), since: 1 },
        connection('acme', 'a2', 'production', 'unreachable'),
      ],
    });
    rightClick(row('production'));
    expect(screen.queryByRole('menuitem', { name: 'Disconnect' })).toBeNull();
    fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' });
    rightClick(row('staging'));
    // A press that slips off Open in new tab does not land on it.
    expect(item('Disconnect').previousElementSibling).toHaveAttribute('role', 'separator');
    fireEvent.click(item('Disconnect'));
    expect(host.disconnect).toHaveBeenCalledExactlyOnceWith('acme', 'a1');
    expect(host.go).not.toHaveBeenCalled();
  });

  it("lists the connections of every plugin that contributes, by name, with the plugin's own text under it and the state each is in, and follows the store", () => {
    const { host } = mount(surface);

    expect(rowsOf(connections()).map(cellsOf)).toEqual([
      'staging||Acme|managed · north-1||Connected|',
      'production||Acme|||Connected|',
      'sandbox||Beta|||Disconnected|',
    ]);

    act(() => {
      host.store.set({
        connections: [
          ...STARTING.slice(0, 1),
          connection('acme', 'a2', 'production', 'unauthorized', {
            reason: 'The connection needs you to sign in.',
          }),
          ...STARTING.slice(2),
        ],
      });
    });

    expect(rowsOf(connections()).map(cellsOf)).toEqual([
      'staging||Acme|managed · north-1||Connected|',
      'production||Acme|The connection needs you to sign in.||Needs sign-in|',
      'sandbox||Beta|||Disconnected|',
    ]);
  });

  it('lists a plugin that arrives later with its connections, where the rail puts it', () => {
    const { plugins } = mount(surface, {
      connections: [...STARTING, connection('gamma', 'g1', 'elsewhere')],
    });
    expect(rowsOf(connections()).map(nameOf)).toEqual(['staging', 'production', 'sandbox']);

    act(() => {
      plugins.set([acme, readyEntry('gamma', 'Gamma', { order: 1.5 }), beta]);
    });

    expect(rowsOf(connections()).map(nameOf)).toEqual([
      'staging',
      'production',
      'elsewhere',
      'sandbox',
    ]);
  });

  it('stays when the card of what resolved cannot be drawn, which is reported, and has the card again when what resolved can be drawn', async () => {
    // The report comes once the code of the two cards is loaded, however long that takes.
    const reported = Promise.withResolvers<readonly unknown[]>();
    vi.spyOn(console, 'error').mockImplementation((...said: readonly unknown[]) => {
      if (said[0] === "[placements] Home's resolved failed to render") {
        reported.resolve(said);
      }
    });
    const service = fakeProblemsService();
    const host = createHostProblems(
      service.api,
      (plugin) => plugin,
      (_plugin, name) => name,
    );
    host.attach();
    const resolves = (label: unknown): void => {
      service.resolves({
        rows: [
          {
            row: {
              id: 'x',
              source: 'alerts',
              key: 'x',
              severity: 'error',
              label: label as string,
              title: 'T',
              sourceName: 'a',
              targetName: 't',
              subject: { kind: 'plugin', plugin: 'a' },
              firstSeen: '2026-12-25T10:00:00Z',
              lastSeen: '',
              count: 1,
              state: '',
            },
            at: '2026-12-25T10:05:00Z',
            times: 1,
          },
        ],
      });
    };
    resolves({ not: 'words' });
    render(
      <HomeContent
        plugins={pluginSource([acme, beta])}
        connections={hostConnections(connectionStore(STARTING))}
        empty={false}
        onOpenPlugin={vi.fn()}
        problems={{ host, open: vi.fn(), showProblems: vi.fn() }}
      />,
    );
    expect(await reported.promise).toEqual([
      expect.any(String),
      expect.any(Error),
      expect.any(String),
    ]);
    expect(rowsOf(connections()).map(nameOf)).toEqual(['staging', 'production', 'sandbox']);
    expect(screen.queryByRole('region', { name: 'Resolved' })).toBeNull();

    resolves('Restarted repeatedly');
    expect(
      await within(await screen.findByRole('region', { name: 'Resolved' })).findByText(
        'Restarted repeatedly',
      ),
    ).toBeInTheDocument();
  });

  it('draws no connections for a window that has no connection API, and says nothing of them', () => {
    mount(surface, { connections: null, menu: false });

    expect(screen.getByRole('region', { name: 'Plugins you can open' })).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Connections' })).toBeNull();
    expect(screen.queryByText('Reading connections…')).toBeNull();
  });

  it("opens a connection through the window's actions: its plugin, its key, from Home, and the disposition the click chose", () => {
    const { host } = mount(surface);

    fireEvent.click(row('staging'));
    expect(host.go).toHaveBeenLastCalledWith('acme', 'a1', { how: 'smart', source: 'home' });
    fireEvent.click(row('production'), { ctrlKey: true });
    expect(host.go).toHaveBeenLastCalledWith('acme', 'a2', { how: 'background', source: 'home' });
    fireEvent.click(row('sandbox'), { ctrlKey: true, shiftKey: true });
    expect(host.go).toHaveBeenLastCalledWith('beta', 'b1', { how: 'new', source: 'home' });
    fireEvent.click(row('sandbox'), { shiftKey: true });
    expect(host.go).toHaveBeenLastCalledWith('beta', 'b1', { how: 'window', source: 'home' });
    expect(host.go).toHaveBeenCalledTimes(4);
  });

  it('opens nothing, and starts nothing, for a connection that is connecting: its row says so and a press on it does nothing', () => {
    const { host } = mount(surface, {
      connections: [
        connection('acme', 'a1', 'staging', 'connecting'),
        connection('acme', 'a2', 'production'),
      ],
    });

    fireEvent.click(row('staging'));

    expect(host.go).not.toHaveBeenCalled();
    expect(row('staging')).toHaveTextContent('Connecting');
  });

  it('opens a plugin through the window', () => {
    const { openPlugin } = mount(surface);

    fireEvent.click(
      within(screen.getByRole('region', { name: 'Plugins you can open' })).getByRole('button', {
        name: 'Beta',
      }),
    );

    expect(openPlugin).toHaveBeenCalledTimes(1);
    expect(openPlugin.mock.calls[0]?.[0]).toBe('beta');
  });

  describe('what the host says is organized', () => {
    it('is drawn as it is said, and follows the host', () => {
      const { host } = mount(surface);
      expect(screen.queryByRole('region', { name: 'Recent' })).toBeNull();

      act(() => {
        host.organization.say(
          saidOf(STARTING, {
            recents: [
              ['beta', 'b1'],
              ['acme', 'a2'],
            ],
            favourites: [['acme', 'a2']],
            rows: { 'acme/a2': { word: 'Production' } },
          }),
        );
      });
      expect(rowsOf(recent()).map(nameOf)).toEqual(['sandbox', 'production']);
      expect(rowsOf(connections()).map(cellsOf)[0], 'the favorite is first').toBe(
        'Favorite|Production|Acme|||Connected|',
      );
      expect(rowsOf(connections()).map(nameOf)).toEqual(['production', 'staging', 'sandbox']);
    });

    it('is waited for once, and its absence hides no connection', () => {
      const { host } = mount(surface);
      act(() => {
        host.organization.say(undefined, 'asked');
      });
      expect(screen.getByText('Reading connections…')).toBeInTheDocument();

      act(() => {
        host.organization.say(undefined, 'unread');
      });
      expect(rowsOf(connections())).toHaveLength(3);
      fireEvent.click(screen.getByRole('button', { name: 'Read again' }));
      expect(host.organization.retry).toHaveBeenCalledTimes(1);
    });

    it('is drawn before the window has read a connection, and one that cannot be opened now offers no way to open it', () => {
      const { host } = mount(surface, { connections: [], loaded: false });
      act(() => {
        host.store.set({ read: new Set() });
        host.organization.say(saidOf(STARTING, { rows: { 'acme/a1': { place: 'starting' } } }));
      });
      expect(rowsOf(connections()).map(nameOf)).toEqual(['staging', 'production', 'sandbox']);
      fireEvent.click(row('staging'));
      expect(host.go).not.toHaveBeenCalled();

      rightClick(row('staging'));
      expect(screen.getAllByRole('menuitem').map((one) => one.textContent)).toEqual([
        'Edit details…',
        'Add to favorites',
        'Add to folder…',
        'Copy name',
      ]);
    });

    it('tells the host that the person knows of a loss', () => {
      const { host } = mount(surface);
      act(() => {
        host.organization.say(saidOf(STARTING, { asks: [{ state: 'lost', noted: 3 }] }));
      });
      fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
      expect(host.organization.confirm).toHaveBeenCalledExactlyOnceWith(3);
    });
  });

  describe('how the list looks', () => {
    const lab = { key: 'g_lab', name: 'Lab', of: [['acme', 'a1']] as const };
    const said = (over: Parameters<typeof saidOf>[1] = {}) =>
      saidOf(STARTING, { folders: [lab], ...over });
    const names = () => rowsOf(connections()).map(nameOf);
    const labHeading = () => screen.getByRole('button', { name: 'Lab actions' }).closest('tr')!;

    const headings = () =>
      [...connections().querySelectorAll('tr[data-ov-heading]')].map((one) =>
        one
          .querySelector('[data-ov-menu-mode]:not(tr)')
          ?.getAttribute('aria-label')
          ?.replace(' actions', ''),
      );
    const folds = (closed: boolean) => ({
      folds: ['folder:g_lab', 'loose'].map((heading) => ({ heading, closed })),
    });

    it('is not changed by what comes late, but for the first folder that the person makes', () => {
      const { host } = mount(surface);
      const kept = { key: 'acme/f', name: 'Theirs', keeper: 'acme', of: [['acme', 'a1']] } as const;
      act(() => {
        host.organization.say(saidOf(STARTING, { by: 'app' }));
      });
      expect(headings()).toEqual(['Acme', 'Beta']);
      act(() => {
        host.organization.say(
          saidOf(STARTING, { by: 'folder', folders: [kept], closed: ['app:acme', 'app:beta'] }),
        );
      });
      expect(headings(), 'an app that keeps folders said them').toEqual(['Acme', 'Beta']);
      expect(names(), 'and none is closed').toHaveLength(3);
      act(() => {
        host.organization.say(
          saidOf(STARTING, {
            by: 'folder',
            folders: [kept, { key: 'g_new', name: 'Mine', of: [] }],
          }),
        );
      });
      expect(headings()).toEqual(['Theirs', 'Mine', 'No folder']);
    });

    it('is settled by the first connections, and not by a list that was empty', () => {
      const { host } = mount(surface);
      act(() => {
        host.organization.say({ ...saidOf(STARTING), rows: [], loose: { rows: [] }, apps: [] });
        host.store.set({ connections: [] });
      });
      act(() => {
        host.store.set({ connections: STARTING });
        host.organization.say(saidOf(STARTING, { by: 'app' }));
      });
      expect(headings()).toEqual(['Acme', 'Beta']);
    });

    it('is shown at once, told to the host, and is what the host says from then on', async () => {
      const { host } = mount(surface);
      act(() => {
        host.organization.say(said());
      });
      await act(async () => {
        fireEvent.click(labHeading());
        await Promise.resolve();
      });
      expect(host.organization.setLook).toHaveBeenCalledExactlyOnceWith({
        folds: [{ heading: 'folder:g_lab', closed: true }],
      });
      expect(names()).toEqual(['production', 'sandbox']);

      act(() => {
        host.organization.say(said({ look: folds(true) }));
      });
      expect(names()).toEqual([]);
      act(() => {
        host.organization.say(said({ look: folds(false) }));
      });
      expect(names(), 'another window opened it').toEqual(['staging', 'production', 'sandbox']);
    });

    it('goes back where the host did not take it', async () => {
      const { host } = mount(surface);
      act(() => {
        host.organization.say(said());
      });
      host.organization.setLook.mockRejectedValue(new Error('no'));
      await act(async () => {
        fireEvent.click(labHeading());
        await Promise.resolve();
      });
      expect(names()).toEqual(['staging', 'production', 'sandbox']);
    });

    it('is another grouping, and all headings closed and open', async () => {
      const { host } = mount(surface);
      act(() => {
        host.organization.say(said());
      });
      fireEvent.change(screen.getByRole('combobox', { name: 'Group by' }), {
        target: { value: 'app' },
      });
      expect(host.organization.setLook).toHaveBeenLastCalledWith({ by: 'app' });
      fireEvent.click(screen.getByRole('button', { name: 'Beta actions' }));
      fireEvent.click(item('Collapse all'));
      expect(names()).toEqual([]);
      expect(host.organization.setLook).toHaveBeenLastCalledWith({
        folds: [
          { heading: 'app:acme', closed: true },
          { heading: 'app:beta', closed: true },
        ],
      });
      await act(async () => Promise.resolve());
    });

    it('is kept by the page alone where the window has no host for it', () => {
      const host = hostConnections(connectionStore(STARTING));
      render(
        <HomeContent
          plugins={pluginSource([acme, beta])}
          connections={{ store: host.store, actions: host.actions }}
          empty={false}
          onOpenPlugin={vi.fn()}
        />,
      );
      expect(names()).toEqual(['staging', 'production', 'sandbox']);
      expect(screen.queryByRole('button', { name: 'Read again' })).toBeNull();
    });
  });

  describe('the folders', () => {
    const lab = { key: 'g_lab', name: 'Lab' };
    const pay = { key: 'g_pay', name: 'Payments' };
    const theirs = { key: 'beta/x', name: 'Mine', keeper: 'beta' };
    const names = () => screen.getAllByRole('menuitem').map((one) => one.textContent);
    const heading = (name: string): HTMLElement =>
      screen.getByRole('button', { name: `${name} actions` }).closest('tr')!;
    /** The row of a connection under a heading. */
    const under = (name: string, of: string): HTMLElement =>
      screen.getByRole('button', { name: `${of} actions in ${name}` }).closest('tr')!;
    const opens = (name: string) => {
      fireEvent.click(screen.getByRole('button', { name: `${name} actions` }));
    };
    const choose = async (name: string) =>
      act(async () => {
        fireEvent.click(item(name));
        await Promise.resolve();
      });
    const withFolders = () => {
      const { host, openPlugin } = mount(surface);
      act(() => {
        host.organization.say({
          ...saidOf(STARTING, {
            folders: [
              {
                ...lab,
                of: [
                  ['acme', 'a1'],
                  ['beta', 'b1'],
                ],
              },
              { ...pay, of: [['acme', 'a1']] },
              { key: 'g_in', name: 'Inside', parent: 'g_lab' },
              { ...theirs, of: [['beta', 'b1']] },
            ],
          }),
          keepers: ['beta'],
        });
      });
      return { host, openPlugin };
    };

    beforeEach(() => {
      (HTMLDialogElement.prototype as unknown as { showModal: () => void }).showModal =
        function showModal(this: HTMLDialogElement) {
          this.setAttribute('open', '');
        };
    });
    afterEach(() => {
      delete (HTMLDialogElement.prototype as unknown as { showModal?: () => void }).showModal;
    });

    it('take a connection out only where it stands in one of them', async () => {
      const { host } = withFolders();
      rightClick(under('Lab', 'staging'));
      expect(names()).toContain('Remove from Lab');
      expect(names()).not.toContain('Remove from Payments');
      await choose('Remove from Lab');
      expect(host.folders.remove).toHaveBeenCalledWith(expect.objectContaining(lab), [
        expect.objectContaining({ plugin: 'acme', key: 'a1' }),
      ]);
      for (const [name, of] of [
        ['No folder', 'production'],
        ['Mine', 'sandbox'],
      ] as const) {
        rightClick(under(name, of));
        expect(names()).toContain('Add to folder…');
        expect(names().filter((name) => name?.startsWith('Remove from'))).toEqual([]);
        fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' });
      }

      rightClick(under('Lab', 'sandbox'));
      expect(names(), 'a connection of an app that keeps its own').toContain('Remove from Lab');
    });

    it('are changed here, but for those that an app keeps', async () => {
      const { host, openPlugin } = withFolders();
      opens('Lab');
      expect(names()).toEqual([
        'Add connections…',
        'Rename',
        'Edit folder…',
        'Move up',
        'Move down',
        'Delete folder',
        'Expand all',
        'Collapse all',
      ]);
      expect(item('Move up')).toHaveAttribute('aria-disabled', 'true');
      await choose('Move down');
      expect(host.folders.move).toHaveBeenCalledWith(expect.objectContaining(lab), 1);
      expect(announced(), 'the notice says it').toBe('');

      opens('Mine');
      expect(names()).toEqual(['Edit in Beta', 'Expand all', 'Collapse all']);
      await choose('Edit in Beta');
      expect(openPlugin).toHaveBeenCalledWith('beta', undefined);
    });

    it('are deleted without a question, but where there is no way back', async () => {
      const { host } = withFolders();
      opens('Lab');
      await choose('Delete folder');
      expect(host.folders.drop).toHaveBeenCalledWith({ ...lab, count: 2, inside: 1 });

      host.folders.card.mockResolvedValue(folderCard({ final: true }));
      opens('Payments');
      await choose('Delete folder');
      const question = screen.getByRole('dialog', { name: 'Delete "Payments"' });
      expect(question).toHaveTextContent('This cannot be undone. Its connection stays.');
      expect(host.folders.drop).toHaveBeenCalledTimes(1);
      fireEvent.click(within(question).getByRole('button', { name: 'Delete' }));
      expect(host.folders.drop).toHaveBeenLastCalledWith({ ...pay, count: 1, inside: 0 });
    });

    it('are not deleted when the host cannot say whether there is a way back', async () => {
      const { host } = withFolders();
      host.folders.card.mockRejectedValue(new Error('Failed to fetch'));
      opens('Lab');
      await choose('Delete folder');
      expect(host.folders.drop).not.toHaveBeenCalled();
      expect(host.folders.undeleted).toHaveBeenCalledWith('Lab');
    });

    it('keep the focus on the folder that a connection leaves, and beside one that is deleted', () => {
      const { host } = withFolders();
      const say = (folders: NonNullable<Parameters<typeof saidOf>[1]>['folders']) => {
        act(() => {
          host.organization.say(saidOf(STARTING, { folders }));
        });
      };

      focus(under('Lab', 'staging'));
      say([{ ...lab, of: [['beta', 'b1']] }, pay]);
      expect(heading('Lab'), 'though it still stands elsewhere').toHaveFocus();
      say([pay]);
      expect(heading('Payments')).toHaveFocus();
    });

    it('open the panel for a connection, and the sheet of a new one from the title', async () => {
      withFolders();
      rightClick(under('Lab', 'staging'));
      await choose('Add to folder…');
      const panel = await screen.findByRole('dialog', { name: 'Add to folder' });
      expect(within(panel).getByText('Kept in Beta')).toBeInTheDocument();
      fireEvent.click(within(panel).getByRole('button', { name: 'Cancel' }));
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument();

      fireEvent.click(screen.getByRole('button', { name: 'Home actions' }));
      expect(names()).toEqual(['New folder…']);
      await choose('New folder…');
      expect(await screen.findByRole('dialog', { name: 'New folder' })).toBeInTheDocument();
    });

    it('offer to undo the last change, by the name that the window has for the connection', async () => {
      const { host } = withFolders();
      act(() => {
        host.organization.say(
          saidOf(STARTING, {
            folders: [lab],
            last: {
              revision: 12,
              verb: 'removed',
              count: 1,
              name: 'Lab',
              plugin: 'acme',
              key: 'a1',
              called: 'arn:staging',
            },
          }),
        );
      });
      fireEvent.click(screen.getByRole('button', { name: 'Home actions' }));
      expect(names()).toEqual(['Undo "Removed staging from Lab"', 'New folder…']);
      await choose('Undo "Removed staging from Lab"');
      expect(host.folders.undo).toHaveBeenCalledWith(12, 'Lab');
    });
  });

  describe('a store that could not be read', () => {
    it('says so, with a Retry that reads the connections again', () => {
      const { host } = mount(surface, { connections: [], failed: true });

      expect(screen.getByText('Connections could not be read.')).toBeInTheDocument();
      fireEvent.click(screen.getByRole('button', { name: 'Retry' }));

      expect(host.store.refresh).toHaveBeenCalledTimes(1);
    });

    it('says that it is reading them until the first read has come back, and then lists them', () => {
      const { host } = mount(surface, { connections: [], loaded: false });
      expect(screen.getByText('Reading connections…')).toBeInTheDocument();
      expect(document.querySelector('[data-home-part="list"]')).toHaveAttribute(
        'aria-busy',
        'true',
      );

      act(() => {
        host.store.set({ loaded: true, connections: STARTING });
      });

      expect(screen.queryByText('Reading connections…')).toBeNull();
      expect(rowsOf(connections())).toHaveLength(3);
    });
  });

  describe('a plugin that is still reading its connections', () => {
    it('is said to be read beside the rows of the others, until its list comes', () => {
      const { host } = mount(surface, { connections: STARTING, reading: ['beta'] });
      expect(screen.getByText('Reading connections of Beta…')).toBeInTheDocument();
      expect(rowsOf(connections())).toHaveLength(3);

      act(() => {
        host.store.set({ reading: undefined });
      });

      expect(screen.queryByText('Reading connections of Beta…')).toBeNull();
    });

    it('is said to be read also where there is no row yet, without holding the page', () => {
      mount(surface, { connections: [], reading: ['beta'] });
      expect(screen.getByText('Reading connections of Beta…')).toBeInTheDocument();
    });
  });

  describe('the menu of a row', () => {
    it('opens on a right click, with Open, Open in new tab and Copy name, named after the connection', () => {
      mount(surface);

      rightClick(row('staging'));

      expect(menu('staging actions')).toBeInTheDocument();
      expect(
        screen.getAllByRole('menuitem').map((each) => each.getAttribute('aria-label')),
      ).toEqual(['Open', 'Open in new tab', 'Disconnect', 'Copy name']);
    });

    it('opens on the Menu key and on Shift+F10 with the focus on the row, and gives the focus back to the row when it closes', () => {
      mount(surface);
      const staging = row('staging');
      focus(staging);

      fireEvent.keyDown(staging, { key: 'ContextMenu' });
      expect(menu('staging actions')).toBeInTheDocument();
      fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
      expect(screen.queryByRole('menu')).toBeNull();
      expect(staging).toHaveFocus();

      fireEvent.keyDown(staging, { key: 'F10', shiftKey: true });
      expect(menu('staging actions')).toBeInTheDocument();
    });

    it('opens on a row of Recent as on any other', () => {
      const { host } = mount(surface);
      act(() => {
        host.organization.say(saidOf(STARTING, { recents: [['beta', 'b1']] }));
      });

      rightClick(row('sandbox', recent()));

      expect(menu('sandbox actions')).toBeInTheDocument();
    });

    it('Open opens the connection the menu is of, as a press on the row does, and closes the menu', () => {
      const { host } = mount(surface);
      rightClick(row('production'));

      fireEvent.click(item('Open'));

      expect(host.go).toHaveBeenCalledExactlyOnceWith('acme', 'a2', {
        how: 'smart',
        source: 'home',
      });
      expect(screen.queryByRole('menu')).toBeNull();
    });

    it('Open in new tab opens it in a tab of its own', () => {
      const { host } = mount(surface);
      rightClick(row('sandbox'));

      fireEvent.click(item('Open in new tab'));

      expect(host.go).toHaveBeenCalledExactlyOnceWith('beta', 'b1', { how: 'new', source: 'home' });
    });

    it("is of the record that was pointed at, not of the row's place: two plugins that use one key are two connections", () => {
      const { host } = mount(surface, {
        connections: [connection('acme', 'same', 'north'), connection('beta', 'same', 'north')],
      });
      const [, second] = rowsOf(connections());
      rightClick(second);

      fireEvent.click(item('Open'));

      expect(host.go).toHaveBeenCalledExactlyOnceWith('beta', 'same', {
        how: 'smart',
        source: 'home',
      });
    });

    it('Copy name puts the name on the clipboard and says Copied <name> politely, and says it again when it is told again', async () => {
      const writeText = vi.fn(async (_text: string) => Promise.resolve());
      vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
      mount(surface);
      expect(announced()).toBe('');

      rightClick(row('staging'));
      await act(async () => {
        fireEvent.click(item('Copy name'));
        await Promise.resolve();
      });

      expect(writeText).toHaveBeenCalledExactlyOnceWith('staging');
      expect(announced()).toBe('Copied staging');
      const live = document.querySelector('[data-home-part="announcement"]');
      expect(live).toHaveAttribute('aria-live', 'polite');
      const first = live?.firstElementChild;

      rightClick(row('staging'));
      await act(async () => {
        fireEvent.click(item('Copy name'));
        await Promise.resolve();
      });
      expect(announced()).toBe('Copied staging');
      expect(live?.firstElementChild).not.toBe(first);
    });

    it('Copy name copies the name alone where the row says more to tell two of it apart', async () => {
      const writeText = vi.fn(async (_text: string) => Promise.resolve());
      vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
      mount(surface, {
        connections: labelled([
          connection('acme', 'a1', 'prod', 'connected', { detail: 'eu' }),
          connection('acme', 'a2', 'prod'),
        ]),
      });
      rightClick(row('prod (eu)'));
      await act(async () => {
        fireEvent.click(item('Copy name'));
        await Promise.resolve();
      });
      expect(writeText).toHaveBeenCalledExactlyOnceWith('prod');
      expect(announced()).toBe('Copied prod');
    });

    it('does not say Copied when the clipboard refused: it says it could not copy', async () => {
      vi.stubGlobal('navigator', {
        ...navigator,
        clipboard: { writeText: vi.fn(async () => Promise.reject(new Error('denied'))) },
      });
      mount(surface);

      rightClick(row('staging'));
      await act(async () => {
        fireEvent.click(item('Copy name'));
        await Promise.resolve();
      });

      expect(announced()).toBe("Couldn't copy the name. The clipboard isn't available here.");
    });

    it('refuses Open and Open in new tab on a connection that is connecting, with the reason on the items, and still copies the name', () => {
      const { host } = mount(surface, {
        connections: [
          connection('acme', 'a1', 'staging', 'connecting'),
          connection('acme', 'a2', 'production'),
        ],
      });
      rightClick(row('staging'));

      for (const name of ['Open', 'Open in new tab']) {
        expect(item(name)).toHaveAttribute('aria-disabled', 'true');
        expect(item(name)).toHaveAttribute(
          'data-ov-tip',
          'This connection is still connecting. Open it when it has connected.',
        );
        fireEvent.click(item(name));
      }

      expect(host.go).not.toHaveBeenCalled();
      expect(item('Copy name')).not.toHaveAttribute('aria-disabled');
    });

    it('offers Open again for the connection that has connected since: the items are made when the menu opens', () => {
      const { host } = mount(surface, {
        connections: [
          connection('acme', 'a1', 'staging', 'connecting'),
          connection('acme', 'a2', 'production'),
        ],
      });
      rightClick(row('staging'));
      expect(item('Open')).toHaveAttribute('aria-disabled', 'true');
      fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });

      act(() => {
        host.store.set({
          connections: [
            connection('acme', 'a1', 'staging', 'connected'),
            connection('acme', 'a2', 'production'),
          ],
        });
      });
      rightClick(row('staging'));

      expect(item('Open')).not.toHaveAttribute('aria-disabled');
    });

    it('puts away a menu that is open when its connection starts connecting: what it offered is not so any more', () => {
      const { host } = mount(surface);
      rightClick(row('production'));
      expect(menu('production actions')).toBeInTheDocument();

      act(() => {
        host.store.set({
          connections: [
            STARTING[0],
            connection('acme', 'a2', 'production', 'connecting'),
            STARTING[2],
          ],
        });
      });

      expect(screen.queryByRole('menu')).toBeNull();
    });

    it('stays open while a connection that it is not about changes its state: only a start puts it away', () => {
      const { host } = mount(surface);
      rightClick(row('production'));

      act(() => {
        host.store.set({
          connections: [
            connection('acme', 'a1', 'staging', 'unauthorized', {
              reason: 'The connection needs you to sign in.',
            }),
            ...STARTING.slice(1),
          ],
        });
      });

      expect(menu('production actions')).toBeInTheDocument();
    });
  });

  describe('what a store update costs', () => {
    it('keeps the rows of the connections that did not change: the same elements, and only the changed one says its new state', () => {
      const { host } = mount(surface);
      const before = rowsOf(connections());

      act(() => {
        host.store.set({
          connections: [
            STARTING[0],
            connection('acme', 'a2', 'production', 'failed', { reason: 'It did not start.' }),
            STARTING[2],
          ],
        });
      });

      const after = rowsOf(connections());
      expect(after[0]).toBe(before[0]);
      expect(after[1]).toBe(before[1]);
      expect(after[2]).toBe(before[2]);
      expect(cellsOf(after[1])).toBe('production||Acme|It did not start.||Connection failed|');
    });
  });
});
