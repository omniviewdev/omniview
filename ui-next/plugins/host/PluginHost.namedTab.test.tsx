import { Link } from '@omniviewdev/kit';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPanelStore, type TabsStore } from '../../shell';
import { openSession, SESSION_VERSION } from '../../shell/session';
import type { CustomPageV1, SidebarNodeV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { acme, answering, widgetPage, WIDGETS } from '../testing';
import type { ConnectionsApi } from './connections/api';
import { pluginSource, unusedVerbs } from './home/homeTesting';
import { PluginHost } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { NO_ROUTE, type HostRoute } from './pages/route';

// A tab whose route names no connection is given the plugin's only one, once, as soon as the window knows it: from then on the tab says where it is, and is never read in another.

const seen = { connection: undefined as string | undefined, mounts: 0 };
const notes: CustomPageV1 = {
  kind: 'custom',
  scope: 'connection',
  title: 'Notes',
  icon: 'box',
  Body: ({ context }) => {
    seen.connection = context.route.connection;
    const [text, setText] = useState(() => {
      seen.mounts += 1;
      return '';
    });
    return (
      <>
        <input
          aria-label="Note"
          value={text}
          onChange={(event) => {
            setText(event.target.value);
          }}
        />
        <button
          type="button"
          onClick={() => {
            context.setParams({ step: '2' });
          }}
        >
          Next step
        </button>
        <Link to={{ page: 'widgets' }}>To the widgets</Link>
      </>
    );
  },
};
const landing: CustomPageV1 = {
  kind: 'custom',
  scope: 'plugin',
  title: 'Welcome',
  icon: 'box',
  Body: () => <p>Welcome</p>,
};
const nodes: readonly SidebarNodeV1[] = [
  { id: 'widgets', label: 'Widgets', icon: 'box' },
  { id: 'notes', label: 'Notes', icon: 'box' },
];
const ENTRY: PluginEntry = {
  id: 'acme',
  name: 'Acme plugin',
  phase: 'ready',
  contribution: acme({
    landing: 'welcome',
    sidebar: { label: 'Acme navigation', title: 'Acme', nodes },
    pages: { widgets: widgetPage('Widgets', answering(WIDGETS)), notes, welcome: landing },
  }),
};

type Row = { readonly id: string; readonly listUnread?: boolean };
const route = (contribution: string, connection?: string) => ({
  plugin: 'acme',
  contribution,
  params: connection === undefined ? {} : { connection },
});
type Saved = {
  readonly id: string;
  readonly route: ReturnType<typeof route>;
  readonly history?: {
    readonly entries: ReadonlyArray<ReturnType<typeof route>>;
    readonly index: number;
  };
};

const settle = async () => {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(400);
  });
};

/** A window that came back with `saved` on screen, and a host whose list is `rows` until the test says another; none: the list has not come. */
async function open(
  saved: readonly Saved[],
  rows: readonly Row[] | undefined,
  link: HostRoute = NO_ROUTE,
  entry: PluginEntry = ENTRY,
) {
  let list = rows;
  let changed: () => void = () => undefined;
  const first = Promise.withResolvers<void>();
  if (rows !== undefined) {
    first.resolve();
  }

  const connections = {
    ...unusedVerbs,
    states: async () => {
      await first.promise;
      return {
        acme: (list ?? []).map(({ id, listUnread }) => ({
          connection: { id, name: id },
          readiness: 'CONNECTED',
          ...(listUnread === true ? { listUnread } : {}),
        })),
      };
    },
    onSync: () => () => undefined,
    onStatus: (listener: () => void) => {
      changed = listener;
      return () => undefined;
    },
  } as unknown as ConnectionsApi;
  const text = JSON.stringify({
    version: SESSION_VERSION,
    tabs: {
      version: 2,
      active: saved[0].id,
      tabs: saved.map((tab) => ({ ...tab, pinned: false, preview: false })),
    },
    panel: { version: 1 },
  });
  const session = openSession(
    { read: async () => text, write: async () => undefined, keep: async () => undefined },
    text,
  );
  let tabs: TabsStore | undefined;
  render(
    <PluginHost
      plugins={pluginSource([entry])}
      inventory="ready"
      link={link}
      panel={createPanelStore()}
      connections={connections}
      onRetry={vi.fn()}
      onRetryInventory={vi.fn()}
      session={{
        ...session,
        attach: (parts) => {
          tabs = parts.tabs as TabsStore;
          return session.attach(parts);
        },
      }}
    />,
  );
  await settle();
  return {
    tabs: () => tabs!,
    connectionOf: (id: string) =>
      (tabs!.getSnapshot().tabs[id].location.route as { params: Record<string, unknown> }).params
        .connection,
    lists: async (next: readonly Row[]) => {
      list = next;
      first.resolve();
      changed();
      await settle();
    },
  };
}

const note = () => screen.queryByRole<HTMLInputElement>('textbox', { name: 'Note' });
const type = (text: string) => {
  fireEvent.change(note()!, { target: { value: text } });
};

beforeAll(async () => {
  await import('./pages/NothingChosen');
});
beforeEach(() => {
  vi.useFakeTimers();
  seen.connection = undefined;
  seen.mounts = 0;
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('a tab that names no connection, of a plugin with one', () => {
  it('names it from then on: when that one goes the page is gone, and what was typed is never shown in another', async () => {
    const window_ = await open([{ id: 't', route: route('notes') }], [{ id: 'north' }]);
    type('for north');
    note()!.focus();
    await window_.lists([{ id: 'south' }]);
    await settle();

    expect(window_.connectionOf('t')).toBe('north');
    expect(note()).toBeNull();
    expect(seen.connection).toBe('north');
    expect(screen.getByText('Choose a connection')).toBeInTheDocument();
    // The keyboard was in what is hidden now: it is in the page, and not lost.
    expect(document.activeElement?.closest('[data-shell-region="island"]')).not.toBeNull();
    expect(document.activeElement).not.toHaveAttribute('aria-label', 'Note');

    await window_.lists([{ id: 'north' }, { id: 'south' }]);
    expect(note()).toHaveValue('for north');
    expect(seen.mounts).toBe(1);
  });

  it('stays in it while the host cannot read the list', async () => {
    const window_ = await open([{ id: 't', route: route('notes') }], [{ id: 'north' }]);
    await window_.lists([{ id: 'north', listUnread: true }]);
    expect(seen.connection).toBe('north');
    expect(note()).toBeInTheDocument();
  });

  it('opens the page that a link on it, and an entry of its sidebar, name', async () => {
    const window_ = await open([{ id: 't', route: route('notes') }], [{ id: 'north' }]);
    fireEvent.click(screen.getByRole('link', { name: 'To the widgets' }));
    expect(window_.tabs().getSnapshot().tabs.t.location.route).toMatchObject(
      route('widgets', 'north'),
    );

    window_.tabs().back('t');
    await settle();
    fireEvent.click(screen.getByRole('treeitem', { name: 'Widgets' }));
    expect(window_.tabs().getSnapshot().tabs.t.location.route).toMatchObject(
      route('widgets', 'north'),
    );
  });

  it('is named with no visit, focus or order of use of its own, on screen, behind it, and in what Back and Forward go to, and nothing is drawn again', async () => {
    const window_ = await open(
      [
        { id: 't', route: route('notes') },
        {
          id: 'b',
          route: route('widgets'),
          history: { entries: [route('notes'), route('widgets'), route('notes')], index: 1 },
        },
      ],
      undefined,
    );
    type('typed before the list came');
    note()!.focus();
    const before = window_.tabs().getSnapshot();
    await window_.lists([{ id: 'north' }]);

    const after = window_.tabs().getSnapshot();
    expect([window_.connectionOf('t'), window_.connectionOf('b')]).toEqual(['north', 'north']);
    expect([after.active, after.activeVisit, after.recent, after.mounted]).toEqual([
      before.active,
      before.activeVisit,
      before.recent,
      before.mounted,
    ]);
    expect(after.tabs.b.history.entries).toEqual([
      route('notes', 'north'),
      route('widgets', 'north'),
      route('notes', 'north'),
    ]);
    expect(after.tabs.b.history.index).toBe(1);
    expect(note()).toHaveValue('typed before the list came');
    expect(note()).toHaveFocus();
    expect(seen).toEqual({ connection: 'north', mounts: 1 });

    // The page stays the same one through its own moves and a link to it.
    fireEvent.click(screen.getByRole('button', { name: 'Next step' }));
    window_.tabs().navigate('t', { route: route('notes', 'north') }, { confirmed: true });
    await settle();
    expect(note()).toHaveValue('typed before the list came');
    expect(seen.mounts).toBe(1);
  });

  it('is chosen by nobody while there are two', async () => {
    const window_ = await open(
      [{ id: 't', route: route('notes') }],
      [{ id: 'north' }, { id: 'south' }],
    );
    expect(window_.connectionOf('t')).toBeUndefined();
    expect(screen.getByText('Choose a connection')).toBeInTheDocument();
  });

  it('has a page that is read in none keep none', async () => {
    const window_ = await open([{ id: 't', route: route('welcome') }], [{ id: 'north' }]);
    expect(window_.connectionOf('t')).toBeUndefined();
    expect(screen.getByText('Welcome', { selector: 'p' })).toBeInTheDocument();
  });

  it('is named also where it comes from another window after the list', async () => {
    const window_ = await open([{ id: 't', route: route('welcome') }], [{ id: 'north' }]);
    act(() => {
      window_.tabs().adopt({ id: 'other', route: route('notes'), pinned: false, preview: false });
    });
    expect(window_.connectionOf('other')).toBe('north');
  });
});

it('opens the link that the window was started with, though the tab on screen was named while it waited', async () => {
  // A plugin with a landing waits for no list.
  const plain: PluginEntry = {
    ...ENTRY,
    contribution: acme({
      sidebar: { label: 'Acme navigation', title: 'Acme', nodes },
      pages: { widgets: widgetPage('Widgets', answering(WIDGETS)), notes },
    }),
  };
  const link = { plugin: 'acme', page: 'notes', connection: undefined, params: {} };
  const window_ = await open([{ id: 't', route: route('widgets') }], undefined, link, plain);
  expect(note()).toBeNull();
  await window_.lists([{ id: 'north' }]);

  expect(note()).toBeVisible();
  expect(seen.connection).toBe('north');
});
