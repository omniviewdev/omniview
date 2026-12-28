import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useEffect, useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { CustomPageContextV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { acme } from '../testing';
import type { ConnectionsApi, StateRecord } from './connections/api';
import { pluginSource, unusedVerbs } from './home/homeTesting';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';

// A connection a person disconnected is held by the host: its pages, in this window or another, are not run, say Disconnected, and offer the person's Connect. The plugin is invented (Acme).

/** How many of the pages are running. */
let running = 0;

/** A page that runs something for as long as it is shown, as one that connects a stopped connection by itself does, and that holds a draft of its own. */
function Body({ context: { route } }: { readonly context: CustomPageContextV1 }) {
  const [draft, setDraft] = useState('');
  useEffect(() => {
    running += 1;
    return () => {
      running -= 1;
    };
  }, [route.connection]);
  return (
    <label>
      Draft
      <input
        value={draft}
        onChange={(event) => {
          setDraft(event.target.value);
        }}
      />
    </label>
  );
}

const contribution = acme({
  pages: {
    ...acme().pages,
    board: { kind: 'custom', scope: 'connection', title: 'Board', icon: 'box', Body },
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

/** The host's list of one connection, as it says it, and the starts asked of the host. */
function host(first: Partial<StateRecord>) {
  let record: StateRecord = {
    connection: { id: 'north', name: 'North' },
    readiness: 'CONNECTED',
    ...first,
  };
  const heard = new Set<() => void>();
  const say = (next: Partial<StateRecord>) => {
    record = { connection: record.connection, readiness: record.readiness, ...next };
    for (const listener of [...heard]) {
      listener();
    }
  };

  const start = vi.fn(async () => {
    say({ readiness: 'CONNECTED' });
    return { status: 'CONNECTED' };
  });
  const holding = new Set<(plugin: string, key: string, held: boolean) => void>();
  const api: ConnectionsApi = {
    ...unusedVerbs,
    onHeld: (listener) => {
      holding.add(listener);
      return () => {
        holding.delete(listener);
      };
    },
    states: async () => ({ acme: [record] }),
    start,
    onStatus: (listener) => {
      heard.add(listener);
      return () => {
        heard.delete(listener);
      };
    },
    onSync: () => () => undefined,
  };
  /** The host's word of a hold, which comes before its list says anything else. */
  const hold = () => {
    act(() => {
      for (const listener of [...holding]) {
        listener('acme', 'north', true);
      }
    });
  };

  return {
    api,
    start,
    hold,
    say: (next: Partial<StateRecord>) => {
      act(() => {
        say(next);
      });
    },
  };
}

function mount(connections: ConnectionsApi) {
  const props: PluginHostProps = {
    plugins: pluginSource([entry]),
    inventory: 'ready',
    link: { plugin: 'acme', page: 'board', connection: 'north', params: {} },
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    terminals: { shells: NO_SHELLS },
    connections,
  };
  render(
    <QueryClientProvider client={new QueryClient()}>
      <PluginHost {...props} />
    </QueryClientProvider>,
  );
}

afterEach(() => {
  cleanup();
});

describe('a page of a connection a person disconnected', () => {
  it('is not run, says Disconnected, and is run once the person connects', async () => {
    const { api, start } = host({ readiness: 'DISCONNECTED', held: true });
    mount(api);

    const connect = await screen.findByRole('button', { name: 'Connect' });
    expect(screen.getByText('Disconnected')).toBeTruthy();
    expect(running).toBe(0);

    fireEvent.click(connect);

    await screen.findByLabelText('Draft');
    expect(start).toHaveBeenCalledExactlyOnceWith('acme', 'north');
    expect(running).toBe(1);
  });

  it('says why the host holds the connection itself, where its plugin keeps stopping', async () => {
    const { api, start } = host({
      readiness: 'FAILED',
      readinessError: {
        type: 'omniview:resource/provider',
        title: 'Provider operation failed',
        status: 502,
        code: 'PROVIDER_ERROR',
        detail: 'Plugin keeps stopping',
      },
      held: true,
    });
    mount(api);

    expect(await screen.findByText('Plugin keeps stopping')).toBeTruthy();
    expect(screen.queryByText('Disconnected')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Connect' }));
    await screen.findByLabelText('Draft');
    expect(start).toHaveBeenCalledExactlyOnceWith('acme', 'north');
  });

  it('is stopped when the connection is disconnected while it is on screen, and keeps what was typed in it', async () => {
    const { api, say } = host({});
    mount(api);
    fireEvent.change(await screen.findByLabelText('Draft'), { target: { value: 'kept' } });

    say({ readiness: 'DISCONNECTED', held: true });

    await screen.findByRole('button', { name: 'Connect' });
    expect(running).toBe(0);

    say({ readiness: 'CONNECTED' });

    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Connect' })).toBeNull();
    });
    expect(screen.getByLabelText<HTMLInputElement>('Draft').value).toBe('kept');
    expect(running).toBe(1);
  });

  it('runs as ever for a connection that is stopped and not held', async () => {
    mount(host({ readiness: 'DISCONNECTED' }).api);

    await screen.findByLabelText('Draft');
    expect(screen.queryByText('Disconnected')).toBeNull();
  });

  it('is stopped and says Disconnected as soon as the host says it holds the connection, before anything else of it is read', async () => {
    const { api, hold, start, say } = host({});
    mount(api);
    await screen.findByLabelText('Draft');
    say({});
    await new Promise((resolve) => {
      setTimeout(resolve, 0);
    });

    hold();

    expect(screen.getByRole('button', { name: 'Connect' })).toBeTruthy();
    expect(running).toBe(0);
    expect(start).not.toHaveBeenCalled();
  });

  it('has the connection in its header, as a control, when it was never drawn', async () => {
    mount(host({ readiness: 'DISCONNECTED', held: true }).api);

    await screen.findByRole('button', { name: 'Connect' });
    expect(await screen.findByRole('button', { name: /North/ })).toBeTruthy();
    expect(running).toBe(0);
  });
});
