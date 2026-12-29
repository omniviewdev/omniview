import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type {
  ContextV1,
  ContributionV1,
  CustomPageContextV1,
  DetailPageV1,
  DetailPageViewV1,
  OverviewPageV1,
  SidebarContextV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createPanelStore } from '../../shell';
import { dropDrafts, keepDraft, keptDraft } from '../../shell/core/keptDrafts';
import { openSession, SESSION_VERSION } from '../../shell/session';
import { acme, answering, WIDGETS, widgetPage } from '../testing';
import type { ConnectionsApi, StateRecord } from './connections/api';
import { unusedVerbs } from './home/homeTesting';
import { iconOfPage } from './context/contributions';
import { PluginHost } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE, type HostRoute } from './pages/route';

afterEach(cleanup);

const connected = (id: string, name = id): StateRecord => ({
  connection: { id, name },
  readiness: 'CONNECTED',
});

/** A window that starts again with one tab that was saved at `page`, its route naming `connection` or none; or from `text`, what a window before it saved. With no `records` the host has not said the plugin's list. */
async function reopen(
  records: readonly StateRecord[] | undefined,
  page: string,
  params: Readonly<Record<string, string>>,
  contribution: ContributionV1 = acme(),
  reading: readonly string[] = [],
  text?: string,
) {
  const entries: readonly PluginEntry[] = [
    { id: 'acme', name: 'Acme plugin', phase: 'ready', contribution },
  ];
  let heard = (): void => undefined;
  let listed: readonly StateRecord[] | undefined = records;
  let read = records;
  let atIt = reading;
  const api: ConnectionsApi = {
    ...unusedVerbs,
    reading: async () => Promise.resolve(atIt),
    states: async () => {
      // Of a plugin that it is still reading, the host says no list.
      read = atIt.includes('acme') ? undefined : listed;
      return Promise.resolve<Awaited<ReturnType<ConnectionsApi['states']>>>(
        read === undefined ? {} : { acme: read },
      );
    },
    start: async () => Promise.resolve({ status: 'CONNECTED' }),
    onStatus: (listener) => {
      heard = listener;
      return () => undefined;
    },
    onSync: () => () => undefined,
  };
  const saved =
    text ??
    JSON.stringify({
      version: SESSION_VERSION,
      tabs: {
        version: 2,
        active: 't',
        tabs: [
          {
            id: 't',
            route: { plugin: 'acme', contribution: page, params },
            key: `acme:${page}:t`,
            pinned: false,
            preview: false,
          },
        ],
      },
      rail: null,
      panel: { version: 1 },
    });
  let kept = saved;
  const session = openSession(
    {
      read: async () => saved,
      write: async (written) => {
        kept = written;
      },
      keep: async () => undefined,
    },
    saved,
  );
  const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
  const panel = createPanelStore();
  const client = new QueryClient();
  const windowAt = (link: HostRoute) => (
    <QueryClientProvider client={client}>
      <PluginHost
        plugins={plugins}
        inventory="ready"
        link={link}
        session={session}
        onRetry={() => undefined}
        onRetryInventory={() => undefined}
        panel={panel}
        connections={api}
      />
    </QueryClientProvider>
  );
  const { rerender, unmount } = render(windowAt(NO_ROUTE));
  await act(async () => Promise.resolve());
  return {
    /** Its address becomes a link to `page` in `connection`. */
    follow: async (connection: string) => {
      rerender(windowAt({ plugin: 'acme', page, connection, params: {} }));
      await act(async () => Promise.resolve());
    },
    /** The window goes. Answers what it saved. */
    close: async () => {
      unmount();
      await act(async () => Promise.resolve());
      return kept;
    },
    /** The host lists `next`, or says nothing of the plugin's connections. */
    list: async (next: readonly StateRecord[] | undefined) => {
      listed = next;
      atIt = [];
      await act(async () => {
        heard();
        // The store gathers a burst of events before it reads.
        await vi.waitFor(() => {
          expect(read).toBe(next);
        });
      });
    },
  };
}

const state = async (): Promise<void> => {
  await vi.waitFor(() => {
    expect(screen.getByText('Choose a connection')).toBeTruthy();
  });
  expect(screen.queryByRole('alert')).toBeNull();
  expect(screen.getByRole('button', { name: 'Choose connection' })).toBeTruthy();
  expect(screen.getByRole('button', { name: /^Connection: Choose connection/ })).toBeTruthy();
  // The page's button opens the lane's own picker.
  await userEvent.click(screen.getByRole('button', { name: 'Choose connection' }));
  expect(
    screen
      .getByRole('button', { name: /^Connection: Choose connection/ })
      .getAttribute('aria-expanded'),
  ).toBe('true');
  // A popover is hidden to jsdom, open or not.
  expect(screen.getByRole('option', { name: /north/, hidden: true })).toBeTruthy();
};

describe('a page with no connection to be read in', () => {
  it('has the picker and the way to it when its route names a connection that is not listed', async () => {
    await reopen([connected('north')], 'omniview.schema', {
      connection: 'gone',
      type: 'demo/widgets',
    });
    await state();
    expect(screen.queryByText(/not loaded|Couldn't load/)).toBeNull();
  });

  it('says so calmly when its route names none and the plugin has several', async () => {
    await reopen([connected('north'), connected('south')], 'widgets', {});
    await state();
  });

  it("offers no picker where no connection is left, and leads to the plugin's connections", async () => {
    await reopen([], 'omniview.schema', { connection: 'gone', type: 'demo/widgets' });
    await vi.waitFor(() => {
      expect(screen.getByText('No connections')).toBeTruthy();
    });
    expect(screen.queryByRole('button', { name: 'Choose connection' })).toBeNull();
    expect(screen.queryByRole('button', { name: /^Connection:/ })).toBeNull();
  });

  it('waits for a plugin that is still reading its connections, and does not say that there is none', async () => {
    const window = await reopen(
      [],
      'omniview.schema',
      { connection: 'north', type: 'demo/widgets' },
      acme(),
      ['acme'],
    );
    await vi.waitFor(() => {
      expect(screen.getByText('Reading connections…')).toBeTruthy();
    });
    expect(screen.queryByText(/No connections|not in the list|Couldn't load/)).toBeNull();
    await window.list([connected('north')]);
    await vi.waitFor(() => {
      expect(screen.queryByText('Reading connections…')).toBeNull();
    });
  });

  it('keeps the plugin page where there is nothing to choose between', async () => {
    await reopen([connected('north')], 'widgets', {});
    expect(screen.queryByText('Choose a connection')).toBeNull();
  });
});

/** What the hooks of the plugin were called for, by the connection they were told. */
const calls: Array<string | undefined> = [];
const told = ({ route: { connection } }: Pick<ContextV1, 'route'>): void => {
  calls.push(connection);
};

const objectOf = (context: ContextV1): DetailPageViewV1 => {
  told(context);
  return {
    source: {
      state: { kind: 'ready' },
      refreshing: false,
      refresh: async () => undefined,
      view: { tabs: { overview: { kind: 'custom', content: <Typed context={context} /> } } },
    },
  };
};

function Typed({ context }: { readonly context: Pick<ContextV1, 'route'> }) {
  const [text, setText] = useState('');
  return (
    <label>
      {`Note in ${context.route.connection ?? 'none'}`}
      <input
        value={text}
        onChange={(event) => {
          setText(event.target.value);
        }}
      />
    </label>
  );
}

function Board({ context }: { readonly context: CustomPageContextV1 }) {
  told(context);
  return <Typed context={context} />;
}

const plugin = (): ContributionV1 =>
  acme({
    sidebar: {
      ...acme().sidebar,
      useNodes: (context: SidebarContextV1) => {
        told(context);
        return undefined;
      },
    },
    pages: {
      widgets: widgetPage('Widgets', (context) => {
        told(context);
        return answering(WIDGETS)(context);
      }),
      gadgets: widgetPage('Gadgets', answering([])),
      widget: {
        kind: 'detail',
        resourceType: 'demo/widgets',
        definition: {
          kind: 'Widget',
          tile: { icon: 'box' },
          identity: { name: 'name' },
          tabs: [{ id: 'overview', label: 'Overview' }],
        },
        usePage: objectOf,
      } satisfies DetailPageV1,
      region: {
        kind: 'overview',
        definition: {
          title: 'Region',
          tile: { icon: 'box' },
          tabs: [{ id: 'overview', label: 'Overview' }],
        },
        usePage: objectOf,
      } satisfies OverviewPageV1,
      board: { kind: 'custom', scope: 'connection', title: 'Board', icon: 'box', Body: Board },
    },
  });

/** What a window with no tab saved. */
const NO_TABS = JSON.stringify({
  version: SESSION_VERSION,
  tabs: { version: 2, active: null, tabs: [] },
  rail: null,
  panel: { version: 1 },
});

/** The plugin with a `page` that says `text` in its lane whatever connection it is read in: "Choose connection" where it has no name, or the name of another. */
const sayingOn = (page: string, text = 'Choose connection'): ContributionV1 => {
  const scope = [{ label: 'Connection', role: 'connection', icon: 'server', text }] as const;
  const contribution = plugin();
  const list = widgetPage('Widgets', (context) => {
    const view = answering(WIDGETS)(context);
    return { ...view, frame: { ...view.frame, scope } };
  });
  const region = contribution.pages.region as OverviewPageV1;
  const overview: OverviewPageV1 = {
    ...region,
    usePage: (context) => ({ ...region.usePage(context), scope }),
  };
  return {
    ...contribution,
    pages: { ...contribution.pages, [page]: page === 'region' ? overview : list },
  };
};

describe('a page of a plugin whose connection the host lists no more', () => {
  afterEach(() => {
    calls.length = 0;
    dropDrafts(() => true);
  });

  const gone = async (name: string) => {
    expect(await screen.findByText('Choose a connection')).toBeVisible();
    expect(screen.getByText(`${name} is not in the list any more.`)).toBeVisible();
  };

  it.each(['widgets', 'widget', 'region', 'board'])(
    "is the host's to draw, and no hook of the plugin is called for it: %s",
    async (page) => {
      const window = await reopen(
        [connected('north'), connected('south', 'South')],
        page,
        { connection: 'south', name: 'a' },
        plugin(),
      );
      expect(calls).toContain('south');

      // Also not where React draws the hidden page once more.
      calls.length = 0;
      await window.list([connected('north')]);
      await gone('South');
      await window.list([connected('north'), connected('west')]);
      await window.list([connected('north', 'Renamed')]);

      expect(calls).toEqual([]);
      expect(screen.getByRole('button', { name: 'Choose connection' })).toBeVisible();
    },
  );

  it('draws no tile where the connection of the tab is not listed: nothing is chosen', async () => {
    await reopen([connected('north')], 'board', { connection: 'south' }, plugin());
    expect(await screen.findByText('Choose a connection')).toBeVisible();
    const lane = screen.getByRole('button', { name: /^Connection: Choose connection/ });
    expect(lane.querySelector('[data-ov-part="avatar"]')).toBeNull();
  });

  it('never calls a hook for a saved tab once the list is read', async () => {
    await reopen([connected('north')], 'board', { connection: 'south' }, plugin());
    calls.length = 0;
    expect(await screen.findByText('Choose a connection')).toBeVisible();
    expect(screen.getByText('This connection is not in the list any more.')).toBeVisible();
    expect(calls).toEqual([]);
  });

  it.each(['widgets', 'region'])(
    "is not called by a word of the plugin's lane, in the first window that follows a link to it or in the next: %s",
    async (page) => {
      const contribution = sayingOn(page);
      const first = await reopen([connected('north')], page, {}, contribution, [], NO_TABS);
      await first.follow('south');
      await gone('This connection');
      const saved = await first.close();

      const second = await reopen([connected('north')], page, {}, contribution, [], saved);
      await second.follow('south');
      await gone('This connection');
      expect(screen.queryByRole('tab', { name: /Choose connection/ })).toBeNull();
    },
  );

  it.each(['Choose connection', 'north'])(
    'is not called by what the page said of it before the list was read, also not when the list is read anew: %s',
    async (text) => {
      const window = await reopen(undefined, 'widgets', {}, sayingOn('widgets', text), [], NO_TABS);
      await window.follow('south');
      await window.list([connected('north')]);
      await gone('This connection');
      expect(screen.queryByRole('tab', { name: new RegExp(text) })).toBeNull();
      await window.list(undefined);
      await window.list([connected('north'), connected('west')]);
      await gone('This connection');
    },
  );

  it('is not called by the name of another that a page said of it, in the window after one that was closed before the list was read', async () => {
    const contribution = sayingOn('widgets', 'north');
    const first = await reopen(undefined, 'widgets', {}, contribution, [], NO_TABS);
    await first.follow('south');
    expect(screen.getByRole('tab', { name: /north/ })).toBeVisible();
    const saved = await first.close();

    const second = await reopen([connected('north')], 'widgets', {}, contribution, [], saved);
    await gone('This connection');
    expect(await second.close()).not.toContain('"north');
  });

  it('comes back by itself with what was typed in it when the connection is listed again', async () => {
    const window = await reopen(
      [connected('north'), connected('south', 'South')],
      'board',
      { connection: 'south' },
      plugin(),
    );
    await userEvent.type(screen.getByLabelText('Note in south'), 'do not lose');

    await window.list([connected('north')]);
    await gone('South');
    // The lane still names it, by the look that the host keeps.
    expect(
      screen
        .getByRole('button', { name: /^Connection: South/ })
        .querySelector('[data-ov-part="avatar"]'),
    ).not.toBeNull();
    expect(screen.getByLabelText('Note in south')).not.toBeVisible();

    await window.list([connected('north'), connected('south', 'South')]);
    expect(screen.getByLabelText('Note in south')).toBeVisible();
    expect(screen.getByLabelText('Note in south')).toHaveValue('do not lose');
    expect(screen.queryByText('Choose a connection')).toBeNull();
  });

  it("stays while the host says nothing of the plugin's connections, as while the plugin starts again", async () => {
    const window = await reopen(
      [connected('north'), connected('south')],
      'board',
      { connection: 'south' },
      plugin(),
    );
    await window.list(undefined);
    expect(screen.getByLabelText('Note in south')).toBeVisible();

    await window.list([]);
    expect(await screen.findByText('No connections')).toBeVisible();
    expect(screen.getByLabelText('Note in south')).not.toBeVisible();
  });

  it('stays when the connection is renamed, which keeps its key', async () => {
    const window = await reopen(
      [connected('north'), connected('south')],
      'board',
      { connection: 'south' },
      plugin(),
    );
    await window.list([connected('north'), connected('south', 'Another name')]);
    expect(screen.getByLabelText('Note in south')).toBeVisible();
  });

  it('keeps the draft that the window holds for it', async () => {
    const window = await reopen(
      [connected('north'), connected('south')],
      'board',
      { connection: 'south' },
      plugin(),
    );
    keepDraft('note', {
      plugin: 'acme',
      owner: 'acme',
      offer: undefined,
      tab: 't',
      page: 'board',
      connection: 'south',
      text: '"x"',
      value: 'x',
      by: new AbortController().signal,
      name: 'Note',
      writer: 'w',
    });
    await window.list([connected('north')]);
    expect(keptDraft('note')?.value).toBe('x');
  });
});

describe("the glyph of a page the host draws in the place of the plugin's", () => {
  it('is that of the entry that opens the page, by what the entry opens and not its id', () => {
    const contribution = acme();
    const nodes = [
      { id: 'mine', label: 'Mine', icon: 'server', connection: 'north' },
      { id: 'recent', label: 'Recent', icon: 'clock', page: 'items' },
    ] as const;
    expect(
      iconOfPage({ ...contribution, sidebar: { ...contribution.sidebar, nodes } }, 'items'),
    ).toBe('clock');
    expect(
      iconOfPage({ ...contribution, sidebar: { ...contribution.sidebar, nodes } }, 'mine'),
    ).toBe('box');
  });
});
