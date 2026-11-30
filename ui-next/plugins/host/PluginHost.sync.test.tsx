import { act, cleanup, render, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { acme } from '../testing';
import type { ConnectionsApi } from './connections/api';
import { unusedVerbs } from './homeTesting';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from './pluginStore';
import { NO_ROUTE } from './route';

// The host tells every window a plugin's connection list once, when a person renames a connection (LH3b): a window that does not follow the plugin at that moment never learns the name. So the window follows every plugin it has, whatever
// its page is doing, and reads the list once more for one that comes after its first read.

const loading: PluginEntry = { id: 'acme', name: 'Acme plugin', phase: 'loading' };
const ready: PluginEntry = { id: 'acme', name: 'Acme plugin', phase: 'ready', contribution: acme() };

function mount(first: readonly PluginEntry[]) {
  let entries = first;
  const changed = new Set<() => void>();
  const heard = new Set<() => void>();
  const reads = { count: 0 };
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => {
      reads.count += 1;
      return Promise.resolve({});
    },
    start: async () => Promise.resolve({ status: 'CONNECTED' }),
    onStatus: () => () => undefined,
    onSync: (_plugin, listener) => {
      heard.add(listener);
      return () => {
        heard.delete(listener);
      };
    },
  };
  const plugins = {
    getSnapshot: () => entries,
    subscribe: (listener: () => void) => {
      changed.add(listener);
      return () => {
        changed.delete(listener);
      };
    },
  };
  const props: PluginHostProps = { plugins, inventory: 'ready', link: NO_ROUTE, onRetry: vi.fn(), onRetryInventory: vi.fn(), connections: api };
  render(<PluginHost {...props} />);
  return {
    heard,
    reads,
    set: (next: readonly PluginEntry[]) => {
      act(() => {
        entries = next;
        for (const listener of [...changed]) {
          listener();
        }
      });
    },
    tell: () => {
      act(() => {
        for (const listener of [...heard]) {
          listener();
        }
      });
    },
  };
}

beforeEach(() => {
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('the connections a window follows', () => {
  it('follow a plugin whose page is still loading: what the host tells of it is read', async () => {
    const host = mount([loading]);
    await waitFor(() => {
      expect(host.reads.count).toBe(1);
    });
    expect(host.heard.size).toBe(1);

    host.tell();

    await waitFor(() => {
      expect(host.reads.count).toBe(2);
    });
  });

  it('follow a plugin that comes after the first read as soon as the window has it, and read the list once more for it', async () => {
    const host = mount([]);
    await waitFor(() => {
      expect(host.reads.count).toBe(1);
    });
    expect(host.heard.size).toBe(0);

    host.set([loading]);

    expect(host.heard.size).toBe(1);
    await waitFor(() => {
      expect(host.reads.count).toBe(2);
    });
    host.set([ready]);
    expect(host.heard.size).toBe(1);
  });
});
