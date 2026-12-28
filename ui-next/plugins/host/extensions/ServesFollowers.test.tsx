import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, render, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { ExtensionAuthority } from './extensionAuthority';
import ServesFollowers from './ServesFollowers';

const host = vi.hoisted(() => ({
  reads: [] as string[],
  types: ['acme:cogs/Cog'],
  revision: '1',
  connected: true,
  /** The server stopped answering: the connection stays connected and says so (`silent`). */
  silent: false,
  /** The catalog cannot be read. */
  fails: false,
  readers: new Set<() => void>(),
  told: new Map<string, (event: { data: unknown }) => void>(),
}));

/** Ends or opens the connection, as the readiness store does: what reads it is drawn again. */
function connect(connected: boolean) {
  host.connected = connected;
  act(() => {
    host.readers.forEach((changed) => {
      changed();
    });
  });
}

vi.mock('@wailsio/runtime', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  Events: {
    On: (name: string, listener: (event: { data: unknown }) => void) => {
      host.told.set(name, listener);
      return () => {
        if (host.told.get(name) === listener) {
          host.told.delete(name);
        }
      };
    },
    Emit: () => undefined,
  },
}));
vi.mock('../../../../packages/omniviewdev-runtime/src/resource/v2/client', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  Catalog: async (plugin: string, request: { route: { connection: string } }) => {
    host.reads.push(`${plugin}/${request.route.connection}`);
    if (host.fails) {
      throw new Error('out of reach');
    }

    return {
      provider: 'acme',
      revision: host.revision,
      coverage: { kind: 'complete' },
      types: host.types.map((type) => ({ type })),
    };
  },
}));
vi.mock(
  '../../../../packages/omniviewdev-runtime/src/hooks/connection/useConnectionReadiness',
  async () => {
    const { useSyncExternalStore } = await import('react');
    const subscribe = (changed: () => void) => {
      host.readers.add(changed);
      return () => {
        host.readers.delete(changed);
      };
    };

    return {
      useConnectionReadiness: () => ({
        phase: useSyncExternalStore(subscribe, () => host.connected) ? 'connected' : 'disconnected',
        silent: useSyncExternalStore(subscribe, () => host.silent),
      }),
    };
  },
);
vi.mock(
  '../../../../packages/omniviewdev-runtime/src/hooks/resource/useConnectionGeneration',
  () => ({ useConnectionGeneration: () => (host.connected ? 1 : 2) }),
);
vi.mock(
  '../../../../packages/omniviewdev-runtime/src/hooks/resource/useConnectionQueryGuard',
  () => ({
    useConnectionQueryGuard: () => (_key: unknown, _signal: unknown, read: () => unknown) => read(),
  }),
);

const asked = vi.hoisted(() => ({
  calls: [] as unknown[][],
  released: [] as unknown[][],
  answer: 'no',
  refuse: false,
  hold: false,
  held: [] as Array<(answer: string) => void>,
}));
vi.mock('../../../../packages/omniviewdev-runtime/src/resource/v2/shown', () => ({
  askShown: async (...args: unknown[]) => {
    asked.calls.push(args);
    const tests = args[4] as unknown[];
    if (asked.refuse) {
      throw new Error('refused');
    }

    if (asked.hold) {
      const { promise, resolve } = Promise.withResolvers<string[]>();
      asked.held.push((answer) => {
        resolve(tests.map(() => answer));
      });
      return promise.then((labels) => ({ labels, resource: null }));
    }

    return { labels: tests.map(() => asked.answer), resource: null };
  },
  releaseShown: async (...args: unknown[]) => {
    asked.released.push(args);
  },
}));
const setServed = vi.hoisted(() => vi.fn());
vi.mock('./servedNeeds', () => ({
  servedNeeds: (authority: { needs: string }) => authority.needs,
  setServed: (_: unknown, key: string, catalog: unknown) => {
    setServed(key, catalog);
  },
  setReading: () => undefined,
  setFailed: () => undefined,
  failuresOf: () => 0,
  setReadingAgain: () => undefined,
  isServed: (_: unknown, key: string) =>
    setServed.mock.calls.findLast(([need]) => need === key)?.[1] !== undefined,
  readingHeld: () => undefined,
}));

describe('the labels that conditions ask about', () => {
  it('asks a resource once for all its tests, again when told they changed, and releases it', async () => {
    host.connected = true;
    const asking = (needs: string) =>
      ({
        needs,
        retries: () => 0,
        subscribeSlots: () => () => undefined,
      }) as unknown as ExtensionAuthority;
    const lines = [
      JSON.stringify(['owner', 'c1', 'one', 'app', null]),
      JSON.stringify(['owner', 'c1', 'one', 'tier', 'web']),
    ];
    const client = new QueryClient();
    const shown = render(
      <QueryClientProvider client={client}>
        <ServesFollowers authority={asking(lines.join('\n'))} />
      </QueryClientProvider>,
    );
    await waitFor(() => {
      expect(setServed).toHaveBeenLastCalledWith(lines[1], false);
    });
    const number = asked.calls.at(-1)![3];
    expect(asked.calls.at(-1)).toEqual([
      'owner',
      'c1',
      'one',
      number,
      [{ label: 'app' }, { label: 'tier', equals: 'web' }],
      [],
    ]);
    const before = asked.calls.length;

    const tell = (key: string) => {
      act(() => {
        host.told.get('resource/shown/changed')!({
          data: { pluginId: 'owner', connectionId: 'c1', key },
        });
      });
    };

    asked.answer = 'yes';
    tell('two');
    expect(asked.calls).toHaveLength(before);
    tell('one');
    await waitFor(() => {
      expect(setServed).toHaveBeenLastCalledWith(lines[1], true);
    });

    // A refused ask is made once more, and then says nothing new: what was answered stands.
    asked.refuse = true;
    const logged = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const asksBefore = asked.calls.length;
    const answered = setServed.mock.calls.length;
    tell('one');
    await waitFor(() => {
      expect(asked.calls).toHaveLength(asksBefore + 2);
    });
    await act(async () => undefined);
    expect(setServed).toHaveBeenCalledTimes(answered);
    logged.mockRestore();
    asked.refuse = false;

    const last = asked.calls.at(-1)![3];
    shown.unmount();
    expect(asked.released.at(-1)).toEqual(['owner', 'c1', 'one', last]);
    expect(setServed).toHaveBeenLastCalledWith(lines[1], undefined);
  });

  it('asks at most 64 tests, keeps the newest answer, asks again for a browser page and a new catalog revision', async () => {
    host.connected = true;
    host.revision = '1';
    asked.answer = 'unknown';
    const asking = (needs: string) =>
      ({
        needs,
        retries: () => 0,
        subscribeSlots: () => () => undefined,
      }) as unknown as ExtensionAuthority;
    const lines = Array.from({ length: 65 }, (_, at) =>
      JSON.stringify(['owner', 'c1', 'one', `label${at}`, null]),
    );
    const shown = render(
      <QueryClientProvider client={new QueryClient()}>
        <ServesFollowers authority={asking(lines.join('\n'))} />
      </QueryClientProvider>,
    );
    // 'unknown' is no answer, which is not 'no'.
    await waitFor(() => {
      expect(setServed).toHaveBeenLastCalledWith(lines[63], null);
    });
    expect(asked.calls.at(-1)![4]).toHaveLength(64);

    const changed = (data: Record<string, unknown>) => {
      act(() => {
        host.told.get('resource/shown/changed')!({ data });
      });
    };

    asked.hold = true;
    asked.held.length = 0;
    changed({ pluginId: '', connectionId: '', key: '' });
    changed({ pluginId: '', connectionId: '', key: '' });
    expect(asked.held).toHaveLength(2);
    await act(async () => {
      asked.held[1]('yes');
      asked.held[0]('no');
    });
    expect(setServed).toHaveBeenLastCalledWith(lines[63], true);
    asked.hold = false;

    const before = asked.calls.length;
    host.revision = '2';
    act(() => {
      host.told.get('resource/catalog/revision')!({
        data: { pluginId: 'owner', connectionId: 'c1', revision: '2' },
      });
    });
    await waitFor(() => {
      expect(asked.calls.length).toBeGreaterThan(before);
    });
    shown.unmount();
  });

  it('keeps what it was answered when the connection ends, asks of no connection that is not open, and keeps it while the host does not know', async () => {
    host.connected = true;
    asked.answer = 'yes';
    const asking = (needs: string) =>
      ({
        needs,
        retries: () => 0,
        subscribeSlots: () => () => undefined,
      }) as unknown as ExtensionAuthority;
    const line = JSON.stringify(['owner', 'c1', 'one', 'app', null]);
    const client = new QueryClient();
    const authority = asking(line);
    const shown = render(
      <QueryClientProvider client={client}>
        <ServesFollowers authority={authority} />
      </QueryClientProvider>,
    );
    await waitFor(() => {
      expect(setServed).toHaveBeenLastCalledWith(line, true);
    });
    const made = asked.calls.length;
    const answered = vi.mocked(setServed).mock.calls.length;
    connect(false);
    await act(async () => undefined);
    expect(setServed).toHaveBeenCalledTimes(answered);
    expect(asked.calls).toHaveLength(made);
    connect(true);
    shown.unmount();
  });
});

describe('a connection whose server stopped answering while it stays connected', () => {
  it('asks nothing of it and keeps what was answered, also when the host says that something changed', async () => {
    host.connected = true;
    host.silent = false;
    asked.answer = 'yes';
    const line = JSON.stringify(['owner', 'c1', 'silent', 'app', null]);
    const authority = {
      needs: line,
      retries: () => 0,
      subscribeSlots: () => () => undefined,
    } as unknown as ExtensionAuthority;
    const shown = render(
      <QueryClientProvider client={new QueryClient()}>
        <ServesFollowers authority={authority} />
      </QueryClientProvider>,
    );
    await waitFor(() => {
      expect(setServed).toHaveBeenLastCalledWith(line, true);
    });
    const [made, answered] = [asked.calls.length, setServed.mock.calls.length];
    host.silent = true;
    connect(true);
    asked.answer = 'unknown';
    await act(async () => {
      host.told.get('resource/shown/changed')?.({
        data: { pluginId: '', connectionId: '', key: '' },
      });
    });
    expect(asked.calls).toHaveLength(made);
    expect(setServed).toHaveBeenCalledTimes(answered);
    host.silent = false;
    connect(true);
    shown.unmount();
  });
});

describe('an answer of not known while the connection counts as open', () => {
  it('takes nothing away that was known, also before the window hears that the server is silent', async () => {
    host.connected = true;
    host.silent = false;
    asked.answer = 'yes';
    const line = JSON.stringify(['owner', 'c1', 'race', 'app', null]);
    const authority = {
      needs: line,
      retries: () => 0,
      subscribeSlots: () => () => undefined,
    } as unknown as ExtensionAuthority;
    const shown = render(
      <QueryClientProvider client={new QueryClient()}>
        <ServesFollowers authority={authority} />
      </QueryClientProvider>,
    );
    await waitFor(() => {
      expect(setServed).toHaveBeenLastCalledWith(line, true);
    });
    const [made, answered] = [asked.calls.length, setServed.mock.calls.length];
    const changed = async () => {
      await act(async () => {
        host.told.get('resource/shown/changed')?.({
          data: { pluginId: '', connectionId: '', key: '' },
        });
      });
    };

    asked.answer = 'unknown';
    await changed();
    expect(asked.calls).toHaveLength(made + 1);
    expect(setServed).toHaveBeenCalledTimes(answered);
    asked.refuse = true;
    await changed();
    expect(setServed).toHaveBeenCalledTimes(answered);
    asked.refuse = false;
    asked.answer = 'no';
    await changed();
    expect(setServed).toHaveBeenLastCalledWith(line, false);
    shown.unmount();
  });
});

describe('the catalog that conditions ask about', () => {
  it('stands while its connection is silent', async () => {
    host.connected = true;
    const line = JSON.stringify(['owner', 'c1']);
    const authority = {
      needs: line,
      retries: () => 0,
      subscribeSlots: () => () => undefined,
    } as unknown as ExtensionAuthority;
    const shown = render(
      <QueryClientProvider client={new QueryClient()}>
        <ServesFollowers authority={authority} />
      </QueryClientProvider>,
    );
    await waitFor(() => {
      expect(setServed).toHaveBeenLastCalledWith(
        line,
        expect.objectContaining({ provider: expect.any(String) }),
      );
    });
    const answered = vi.mocked(setServed).mock.calls.length;
    connect(false);
    await act(async () => undefined);
    expect(setServed).toHaveBeenCalledTimes(answered);
    connect(true);
    shown.unmount();
  });
});

describe('the labels of a resource while the offers that ask change', () => {
  it('takes back the answer of a test that went, and of no other', async () => {
    host.connected = true;
    asked.answer = 'yes';
    const [app, tier] = [
      JSON.stringify(['owner', 'c1', 'kept', 'app', null]),
      JSON.stringify(['owner', 'c1', 'kept', 'tier', 'web']),
    ];
    const client = new QueryClient();
    const slots = new Set<() => void>();
    let needs: readonly string[] = [app];
    const one = {
      get needs() {
        return needs.join('\n');
      },
      retries: () => 0,
      subscribeSlots: (changed: () => void) => {
        slots.add(changed);
        return () => slots.delete(changed);
      },
    } as unknown as ExtensionAuthority;
    const change = async (next: readonly string[]) => {
      needs = next;
      await act(async () => {
        slots.forEach((changed) => {
          changed();
        });
      });
    };

    const shown = render(
      <QueryClientProvider client={client}>
        <ServesFollowers authority={one} />
      </QueryClientProvider>,
    );
    await waitFor(() => {
      expect(setServed).toHaveBeenLastCalledWith(app, true);
    });
    setServed.mockClear();

    await change([app, tier]);
    await waitFor(() => {
      expect(setServed).toHaveBeenCalledWith(tier, true);
    });
    expect(setServed).not.toHaveBeenCalledWith(app, undefined);

    setServed.mockClear();
    await change([app]);
    await waitFor(() => {
      expect(setServed).toHaveBeenCalledWith(app, true);
    });
    expect(setServed).toHaveBeenCalledWith(tier, undefined);
    expect(setServed).not.toHaveBeenCalledWith(app, undefined);

    setServed.mockClear();
    shown.unmount();
    expect(setServed).toHaveBeenCalledWith(app, undefined);
  });
});

describe('the 64 label tests of a resource', () => {
  it('answers a test that another pushed past them as not known, and what it was answered no more', async () => {
    host.connected = true;
    asked.answer = 'yes';
    const line = (label: string) => JSON.stringify(['owner', 'c1', 'full', label, null]);
    const lines = Array.from({ length: 64 }, (_, at) => line(`label${at}`));
    const slots = new Set<() => void>();
    let needs = lines;
    const authority = {
      get needs() {
        return needs.join('\n');
      },
      retries: () => 0,
      subscribeSlots: (changed: () => void) => {
        slots.add(changed);
        return () => slots.delete(changed);
      },
    } as unknown as ExtensionAuthority;
    const shown = render(
      <QueryClientProvider client={new QueryClient()}>
        <ServesFollowers authority={authority} />
      </QueryClientProvider>,
    );
    await waitFor(() => {
      expect(setServed).toHaveBeenCalledWith(lines[63], true);
    });
    setServed.mockClear();
    needs = [line('first'), ...lines];
    await act(async () => {
      slots.forEach((changed) => {
        changed();
      });
    });
    expect(setServed).toHaveBeenCalledWith(lines[63], null);
    expect(setServed).not.toHaveBeenCalledWith(lines[62], null);
    shown.unmount();
  });
});

describe('a catalog that cannot be read', () => {
  it('is passed on as such, and read again when it is asked to be', async () => {
    host.reads.length = 0;
    host.connected = true;
    host.fails = true;
    setServed.mockClear();
    const slots = new Set<() => void>();
    let retries = 0;
    const key = JSON.stringify(['owner', 'c3']);
    const authority = {
      needs: key,
      retries: () => retries,
      subscribeSlots: (changed: () => void) => {
        slots.add(changed);
        return () => slots.delete(changed);
      },
    } as unknown as ExtensionAuthority;
    const shown = render(
      <QueryClientProvider client={new QueryClient()}>
        <ServesFollowers authority={authority} />
      </QueryClientProvider>,
    );
    await waitFor(() => {
      expect(setServed).toHaveBeenLastCalledWith(key, null);
    });
    host.fails = false;
    retries = 1;
    await act(async () => {
      slots.forEach((changed) => {
        changed();
      });
    });
    await waitFor(() => {
      expect(setServed).toHaveBeenLastCalledWith(key, {
        provider: 'acme',
        types: host.types,
        unread: [],
      });
    });
    expect(host.reads).toEqual(['owner/c3', 'owner/c3']);
    shown.unmount();
  });
});

describe('an ask that ends after its page is gone', () => {
  it('is released when its answer comes, and answers nothing', async () => {
    host.connected = true;
    asked.hold = true;
    asked.held.length = 0;
    const line = JSON.stringify(['owner', 'c1', 'gone', 'app', null]);
    const authority = {
      needs: line,
      retries: () => 0,
      subscribeSlots: () => () => undefined,
    } as unknown as ExtensionAuthority;
    const shown = render(
      <QueryClientProvider client={new QueryClient()}>
        <ServesFollowers authority={authority} />
      </QueryClientProvider>,
    );
    await waitFor(() => {
      expect(asked.held).toHaveLength(1);
    });
    const number = asked.calls.at(-1)![3];
    shown.unmount();
    asked.released.length = 0;
    setServed.mockClear();
    await act(async () => {
      asked.held[0]('yes');
    });
    expect(asked.released).toEqual([['owner', 'c1', 'gone', number]]);
    expect(setServed).not.toHaveBeenCalled();
    asked.hold = false;
  });
});

describe('the catalogs that conditions ask about', () => {
  it('reads one catalog for a connection, reads it again when told another revision, and reads none that is not open', async () => {
    host.reads.length = 0;
    host.connected = true;
    const asking = (needs: string) =>
      ({
        needs,
        retries: () => 0,
        subscribeSlots: () => () => undefined,
      }) as unknown as ExtensionAuthority;
    const client = new QueryClient();
    const key = JSON.stringify(['owner', 'c1']);
    const shown = render(
      <QueryClientProvider client={client}>
        <ServesFollowers authority={asking(key)} />
      </QueryClientProvider>,
    );
    await waitFor(() => {
      expect(setServed).toHaveBeenLastCalledWith(key, {
        provider: 'acme',
        types: ['acme:cogs/Cog'],
        unread: [],
      });
    });
    expect(host.reads).toEqual(['owner/c1']);

    host.types = ['acme:cogs/Cog', 'acme:widgets/Widget'];
    host.revision = '2';

    const tell = () => {
      act(() => {
        host.told.get('resource/catalog/revision')!({
          data: { pluginId: 'owner', connectionId: 'c1', revision: '2' },
        });
      });
    };

    tell();
    await waitFor(() => {
      expect(setServed).toHaveBeenLastCalledWith(key, {
        provider: 'acme',
        types: host.types,
        unread: [],
      });
    });
    tell();
    expect(host.reads).toEqual(['owner/c1', 'owner/c1']);

    shown.unmount();
    expect(setServed).toHaveBeenLastCalledWith(key, undefined);

    host.connected = false;
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ServesFollowers authority={asking(JSON.stringify(['owner', 'c2']))} />
      </QueryClientProvider>,
    );
    await act(async () => Promise.resolve());
    expect(host.reads).toHaveLength(2);
  });
});
