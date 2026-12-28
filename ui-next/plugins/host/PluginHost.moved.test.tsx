import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import {
  act,
  cleanup,
  render,
  waitFor,
  within,
  type BoundFunctions,
  type queries,
} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState, type ReactNode } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { CustomPageContextV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { acme } from '../testing';
import type { ConnectionsApi, StateRecord } from './connections/api';
import { pluginSource, unusedVerbs } from './home/homeTesting';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';

// Two windows are two hosts in one document here, and the hover card host is one per document.
vi.mock('../../shell/Cards', () => ({
  Cards: ({ children }: { readonly children: ReactNode }) => <>{children}</>,
}));

// A connection that now points at another cluster, in two windows: the answer of one frees the connection, and neither window's page of an object ever shows or acts on the object of the same name there. The plugin is invented (Acme).

/** What was deleted, as `connection/name`. */
const deleted: string[] = [];

function Thing({ context: { route } }: { readonly context: CustomPageContextV1 }) {
  return (
    <button
      type="button"
      onClick={() => {
        deleted.push(`${route.connection ?? ''}/${route.params.name ?? ''}`);
      }}
    >
      Delete {route.params.name}
    </button>
  );
}

function Board({ context }: { readonly context: CustomPageContextV1 }) {
  const [draft, setDraft] = useState('');
  return (
    <>
      <label>
        Draft
        <input
          value={draft}
          onChange={(event) => {
            setDraft(event.target.value);
          }}
        />
      </label>
      <button
        type="button"
        onClick={() => {
          context.openPage?.({ page: 'notes' }, { newTab: true });
        }}
      >
        Notes beside
      </button>
    </>
  );
}

const pages = acme().pages;
const contribution = acme({
  pages: {
    ...pages,
    board: { kind: 'custom', scope: 'connection', title: 'Board', icon: 'box', Body: Board },
    notes: {
      kind: 'custom',
      scope: 'connection',
      title: 'Notes',
      icon: 'box',
      Body: () => <p>Notes</p>,
    },
    thing: {
      kind: 'custom',
      scope: 'connection',
      title: 'Thing',
      icon: 'box',
      definition: {
        kind: 'Thing',
        tile: { icon: 'box', tone: 'blue' },
        identity: { name: 'name' },
        list: { label: 'Board', page: 'board' },
      },
      Body: Thing,
    },
  },
});
const entry: PluginEntry = {
  id: 'acme',
  name: 'Acme',
  phase: 'ready',
  generation: 'first',
  contribution,
};
const NONE: readonly never[] = [];
const NO_SHELLS = { subscribe: () => () => undefined, getSnapshot: () => NONE };

/** One host for both windows: its list of one connection, and the answers it was given. */
function host() {
  const at = (server: string) => ({
    id: 'north',
    name: 'North',
    labels: { 'acme.server': server },
  });
  let record: StateRecord = { connection: at('https://a:6443'), readiness: 'CONNECTED' };
  const heard = new Set<() => void>();
  const say = (next: StateRecord) => {
    record = next;
    for (const listener of [...heard]) {
      listener();
    }
  };

  const accept = vi.fn(async () => {
    say({ ...record, moved: false });
  });
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({ acme: [record] }),
    accept,
    start: async () => {
      say({ ...record, readiness: 'CONNECTED' });
      return { status: 'CONNECTED' };
    },
    onStatus: (listener) => {
      heard.add(listener);
      return () => {
        heard.delete(listener);
      };
    },
    onSync: () => () => undefined,
  };
  return {
    api,
    accept,
    move: (more: Partial<StateRecord> = {}) => {
      act(() => {
        say({
          connection: at('https://b:6443'),
          readiness: 'DISCONNECTED',
          moved: true,
          moveID: 'move-1',
          ...more,
        });
      });
    },
  };
}

type Within = BoundFunctions<typeof queries>;

function openWindow(
  connections: ConnectionsApi,
  page: string,
  params: Record<string, string> = {},
): Within {
  const props: PluginHostProps = {
    plugins: pluginSource([entry]),
    inventory: 'ready',
    link: { plugin: 'acme', page, connection: 'north', params },
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    terminals: { shells: NO_SHELLS },
    connections,
  };
  const { container } = render(
    <QueryClientProvider client={new QueryClient()}>
      <PluginHost {...props} />
    </QueryClientProvider>,
  );
  return within(container);
}

afterEach(() => {
  cleanup();
  deleted.length = 0;
});

describe('a page of a connection that now points at another cluster', () => {
  it("stays away in every window until that window dismisses it, and never becomes the page of the other cluster's object", async () => {
    const h = host();
    const first = openWindow(h.api, 'thing', { name: 'settings' });
    const second = openWindow(h.api, 'thing', { name: 'settings' });
    await first.findByRole('button', { name: 'Delete settings' });
    await second.findByRole('button', { name: 'Delete settings' });
    const user = userEvent.setup();

    h.move();
    // Each window's tab leaves the object for its list, behind the notice.
    await second.findByRole('tab', { name: /^Board/ });
    await first.findByRole('tab', { name: /^Board/ });
    await second.findByText(/points at another cluster/);
    expect(second.queryByRole('button', { name: 'Delete settings' })).toBeNull();

    await user.click(await first.findByRole('button', { name: 'Reconnect' }));
    expect(h.accept).toHaveBeenCalledExactlyOnceWith('acme', 'north', 'move-1');
    // The other window has heard that the connection is free: its own page is still away.
    await waitFor(() => {
      expect(second.queryByRole('button', { name: 'Reconnect' })).toBeNull();
    });
    expect(second.queryByRole('button', { name: 'Delete settings' })).toBeNull();

    // The window that answered goes to the list: the object was the other cluster's.
    await first.findByRole('textbox', { name: 'Draft' });
    expect(first.queryByRole('button', { name: 'Delete settings' })).toBeNull();

    await user.click(await second.findByRole('button', { name: 'Dismiss' }));
    await second.findByRole('textbox', { name: 'Draft' });
    expect(second.queryByRole('button', { name: 'Delete settings' })).toBeNull();
    // Nor by going back: the place the tab was at is the list too.
    expect(second.queryByText(/points at another cluster/)).toBeNull();
    expect(deleted).toEqual([]);
  });

  it('drops what was typed on the old cluster, says so before it is dismissed, and needs no notice in a window opened after', async () => {
    const h = host();
    const first = openWindow(h.api, 'board');
    const second = openWindow(h.api, 'board');
    const user = userEvent.setup();
    await user.type(await second.findByRole('textbox', { name: 'Draft' }), 'replicas: 3');
    await first.findByRole('textbox', { name: 'Draft' });

    h.move();
    await user.click(await first.findByRole('button', { name: 'Reconnect' }));
    await first.findByRole('textbox', { name: 'Draft' });

    await user.click(await second.findByRole('button', { name: 'Dismiss' }));
    expect((await second.findByRole<HTMLInputElement>('textbox', { name: 'Draft' })).value).toBe(
      '',
    );

    const third = openWindow(h.api, 'thing', { name: 'settings' });
    await third.findByRole('button', { name: 'Delete settings' });
    expect(third.queryByText(/points at another cluster/)).toBeNull();
  });

  it('has one command on it where a person had also disconnected the connection', async () => {
    const h = host();
    const only = openWindow(h.api, 'board');
    await only.findByRole('textbox', { name: 'Draft' });

    h.move({ held: true });
    await only.findByRole('button', { name: 'Reconnect' });

    expect(only.queryByRole('button', { name: 'Connect' })).toBeNull();
    expect(only.queryByText('Disconnected')).toBeNull();
  });

  it('says why a Reconnect the host refused did nothing, beside the button', async () => {
    const h = host();
    const only = openWindow(h.api, 'board');
    const user = userEvent.setup();
    await only.findByRole('textbox', { name: 'Draft' });
    h.move();
    h.accept.mockRejectedValueOnce(new Error('Agent access and data sources could not be reset.'));

    await user.click(await only.findByRole('button', { name: 'Reconnect' }));

    // An error that says nothing of itself says what did not happen; the host's own refusals say theirs.
    await only.findByText(/Port forwards on it are stopped\. The connection was not reconnected\./);
    expect(only.getByRole('button', { name: 'Reconnect' })).toBeTruthy();
  });

  it('drops what was typed in a tab that was behind another while the notice was answered', async () => {
    const h = host();
    const only = openWindow(h.api, 'board');
    const user = userEvent.setup();
    await user.type(await only.findByRole('textbox', { name: 'Draft' }), 'replicas: 3');
    await user.click(only.getByRole('button', { name: 'Notes beside' }));
    await only.findByText('Notes', { selector: 'p' });

    h.move();
    await user.click(await only.findByRole('button', { name: 'Reconnect' }));
    await only.findByText('Notes', { selector: 'p' });
    await user.click(only.getByRole('tab', { name: /^Board/ }));

    expect((await only.findByRole<HTMLInputElement>('textbox', { name: 'Draft' })).value).toBe('');
  });
});
