import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import type {
  DetailPageDefinition,
  DetailState,
  DetailView,
  ListPageDefinition,
} from '@omniviewdev/runtime/ui/pages/v1';
import { DetailPage, ListPage } from '../../../page';
import { createConnectionsStore, type ConnectionsApi } from '../connections';
import { type HostConnections } from '../../../shell/connections/contracts';
import { faceOf, loginActOf } from '../../../shell/connections/words';
import type { StateRecord } from '../connections/api';
import { HeldPage } from './HeldPage';
import { unusedVerbs } from '../home/homeTesting';

afterEach(cleanup);

const definition: DetailPageDefinition = {
  kind: 'Widget',
  tile: { icon: 'box' },
  identity: { name: 'name' },
  tabs: [{ id: 'overview', label: 'Overview' }],
};

// Asking again with a login that was refused does nothing. The page of the plugin still says Retry, and the host knows better.
it('offers the sign-in in the place of Retry while the login of the connection is refused', async () => {
  let record: Omit<StateRecord, 'connection'> = {
    readiness: 'FAILED',
    readinessError: {
      type: 'omniview:resource/unauthorized',
      title: 'Authentication required',
      status: 401,
      detail: 'The connection needs you to sign in.',
      code: 'UNAUTHORIZED',
    },
  };
  let answer = (): void => undefined;
  const asked = new Promise<void>((resolve) => {
    answer = resolve;
  });
  const start = vi.fn(async () => {
    await asked;
    record = { readiness: 'CONNECTED' };
    return { status: 'CONNECTED' };
  });
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({ acme: [{ connection: { id: 'north', name: 'North' }, ...record }] }),
    start,
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  const store = createConnectionsStore(api);
  await store.refresh();
  const retry = vi.fn();
  render(
    <HeldPage
      connections={{ store } as HostConnections}
      plugin="acme"
      connection="north"
      header={{} as never}
    >
      <DetailPage
        definition={definition}
        params={{ name: 'lathe-4' }}
        source={{
          state: { kind: 'failed', message: 'The connection needs you to sign in.', retry },
          view: undefined,
          refreshing: false,
          refresh: async () => undefined,
        }}
      />
    </HeldPage>,
  );
  expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }));
  });
  expect(start).toHaveBeenCalledExactlyOnceWith('acme', 'north');
  // The host can ask before it ends what runs, and a login takes its time.
  expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
  expect(screen.getByRole('button', { name: 'Sign in' })).toBeInTheDocument();
  await act(async () => {
    answer();
    await store.refresh();
  });
  expect(retry).not.toHaveBeenCalled();
  expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument();
});

// The login program can wait for a person who closed its page. Nothing on the page moves then, and asking again waits as well.
it('says that the connection logs in, and starts over at a press alone', async () => {
  let record: Omit<StateRecord, 'connection'> = { readiness: 'CONNECTED', pending: 'login' };
  const start = vi.fn(async () => {
    record = { readiness: 'CONNECTED' };
    return { status: 'CONNECTED' };
  });
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({ acme: [{ connection: { id: 'north', name: 'North' }, ...record }] }),
    start,
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  const store = createConnectionsStore(api);
  await store.refresh();
  const [row] = store.getSnapshot().connections;
  expect(faceOf(row)).toEqual({ role: 'progress', word: 'Logging in' });
  await expect(store.connect('acme', 'north')).resolves.toEqual({ status: 'connected' });
  expect(start).not.toHaveBeenCalled();
  const page = (state: DetailState, view?: DetailView) => (
    <HeldPage
      connections={{ store } as HostConnections}
      plugin="acme"
      connection="north"
      header={{} as never}
    >
      <DetailPage
        definition={definition}
        params={{ name: 'lathe-4' }}
        source={{ state, view, refreshing: false, refresh: async () => undefined }}
      />
    </HeldPage>
  );
  const { rerender } = render(page({ kind: 'loading' }));
  expect(screen.getByText('Logging in', { selector: 'b' })).toBeInTheDocument();
  rerender(page({ kind: 'failed', message: 'Late.', retry: () => undefined }));
  expect(screen.getByText('Logging in', { selector: 'b' })).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name: 'Start over' }));
  });
  expect(start).toHaveBeenCalledExactlyOnceWith('acme', 'north');
  expect(screen.queryByText('Logging in', { selector: 'b' })).toBeNull();
});

// A first start gives up after a while, and its login program still runs. Another start would only wait for the same one.
it('asks the host to start over after a start that gave up', async () => {
  const did: string[] = [];
  const failed = {
    type: 'omniview:resource/conflict',
    title: 'Conflict',
    status: 409,
    detail: 'The login command has not finished. Sign in, then connect again.',
    code: 'CONFLICT',
  };
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({
      acme: [
        { connection: { id: 'north', name: 'North' }, readiness: 'FAILED', readinessError: failed },
      ],
    }),
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
    start: async () => {
      did.push('start');
      return { status: 'CONNECTED' };
    },
    startOver: async () => {
      did.push('start over');
      return { status: 'CONNECTED' };
    },
  };
  const store = createConnectionsStore(api);
  await store.refresh();
  expect(loginActOf(store.getSnapshot().connections[0])).toBe('Start over');
  await store.connect('acme', 'north');
  expect(did).toEqual(['start']);
  await store.startOver('acme', 'north');
  expect(did).toEqual(['start', 'start over']);
});

// The host cancels the start whose login it ends. Whoever waited for that one waits for a connection, and not for that login.
it.each(['before', 'after'] as const)(
  'has all that wait for a start follow the one that starts over, where the old one ends %s it',
  async (order) => {
    let connects = false;
    let endOld: (() => void) | undefined;
    let endNew: (() => void) | undefined;
    const start = vi.fn(
      async () =>
        new Promise<never>((_, reject) => {
          endOld = () => {
            reject(
              Object.assign(new Error('x'), {
                type: 'omniview:cancelled',
                title: 'Cancelled',
                status: 499,
                detail: 'The operation was cancelled.',
                code: 'CANCELLED',
              }),
            );
          };
        }),
    );
    const startOver = vi.fn(
      async () =>
        new Promise<{ status: string }>((resolve) => {
          endNew = () => {
            connects = true;
            resolve({ status: 'CONNECTED' });
          };
        }),
    );
    const api: ConnectionsApi = {
      ...unusedVerbs,
      start,
      startOver,
      onStatus: () => () => undefined,
      onSync: () => () => undefined,
      states: async () => ({
        acme: [
          {
            connection: { id: 'north', name: 'North' },
            ...(connects ? { readiness: 'CONNECTED' } : { readiness: 'PENDING', pending: 'login' }),
          },
        ],
      }),
    };
    const store = createConnectionsStore(api);
    await store.refresh();
    const waits = store.connect('acme', 'north');
    await act(async () => store.refresh());
    const over = store.startOver('acme', 'north');
    const steps =
      order === 'before'
        ? [() => endOld?.(), () => endNew?.()]
        : [() => endNew?.(), () => endOld?.()];
    steps[0]();
    await act(async () => store.refresh());
    // One more press of Connect joins, and begins no start beside the one that runs.
    const joins = store.connect('acme', 'north');
    steps[1]();
    await expect(Promise.all([waits, over, joins])).resolves.toEqual([
      { status: 'connected' },
      { status: 'connected' },
      { status: 'connected' },
    ]);
    expect(start).toHaveBeenCalledOnce();
    expect(startOver).toHaveBeenCalledOnce();
    expect(store.getSnapshot().connections[0]).toMatchObject({ state: 'connected' });
    expect(store.getSnapshot().connections[0]?.busy).toBeUndefined();
  },
);

// A person can close the page of the login again. The host ends each start for the next, and the last one is the answer to all.
it('gives all that wait the answer of the last start over, and lets a press go on beside an unasked start that was taken over', async () => {
  let connects = false;
  const calls: Array<{
    readonly how: string;
    readonly connects: () => void;
    readonly ends: () => void;
  }> = [];
  const call = (how: string) => async () =>
    new Promise<{ status: string }>((resolve, reject) => {
      calls.push({
        how,
        connects: () => {
          connects = true;
          resolve({ status: 'CONNECTED' });
        },
        ends: () => {
          reject(
            Object.assign(new Error('x'), {
              type: 'omniview:cancelled',
              title: 'Cancelled',
              status: 499,
              detail: 'The operation was cancelled.',
              code: 'CANCELLED',
            }),
          );
        },
      });
    });
  const api: ConnectionsApi = {
    ...unusedVerbs,
    start: call('start'),
    startUnasked: call('unasked'),
    startOver: call('over'),
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
    states: async () => ({
      acme: [
        {
          connection: { id: 'north', name: 'North' },
          ...(connects ? { readiness: 'CONNECTED' } : { readiness: 'PENDING', pending: 'login' }),
        },
      ],
    }),
  };
  const store = createConnectionsStore(api);
  await store.refresh();
  const waits = [store.startUnasked('acme', 'north')];
  await store.refresh();
  for (let press = 1; press <= 3; press += 1) {
    waits.push(store.startOver('acme', 'north'));
    expect(calls).toHaveLength(press + 1);
    calls[press - 1]?.ends();
    await store.refresh();
    waits.push(store.connect('acme', 'north'));
  }

  calls[3]?.connects();
  await expect(Promise.all(waits)).resolves.toEqual(waits.map(() => ({ status: 'connected' })));
  expect(calls.map(({ how }) => how)).toEqual(['unasked', 'over', 'over', 'over']);
  expect(store.getSnapshot().connections[0]?.busy).toBeUndefined();
});

it('calls a check that waits for something else connecting, and offers nothing for it', async () => {
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({
      acme: [
        {
          connection: { id: 'north', name: 'North' },
          readiness: 'CONNECTED',
          pending: 'connecting',
        },
      ],
    }),
    start: async () => ({ status: 'CONNECTED' }),
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  const store = createConnectionsStore(api);
  await store.refresh();
  const [row] = store.getSnapshot().connections;
  expect(row?.state).toBe('connected');
  expect(faceOf(row)).toEqual({ role: 'progress', word: 'Connecting' });
  expect(loginActOf(row)).toBeUndefined();
});

it('ends a start under way at Cancel', async () => {
  let end: ((error: Error) => void) | undefined;
  const start = vi.fn(
    async () =>
      new Promise<never>((_, reject) => {
        end = reject;
      }),
  );
  const cancel = vi.fn(async () => {
    end?.(new Error('Canceled'));
  });
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({
      acme: [{ connection: { id: 'north', name: 'North' }, readiness: 'DISCONNECTED' }],
    }),
    start,
    cancel,
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  const store = createConnectionsStore(api);
  await store.refresh();
  const started = store.connect('acme', 'north');
  expect(store.getSnapshot().connections[0]?.state).toBe('connecting');
  await store.cancel('acme', 'north');
  await expect(started).resolves.toMatchObject({ status: 'failed' });
  expect(cancel).toHaveBeenCalledExactlyOnceWith('acme', 'north');
  expect(store.getSnapshot().connections[0]?.state).toBe('disconnected');
});

it('offers to cancel a start that takes long, in the place of what does not come', async () => {
  vi.useFakeTimers();
  try {
    const cancel = vi.fn(async () => undefined);
    const api: ConnectionsApi = {
      ...unusedVerbs,
      states: async () => ({
        acme: [{ connection: { id: 'north', name: 'North' }, readiness: 'DISCONNECTED' }],
      }),
      start: async () => new Promise<never>(() => undefined),
      cancel,
      onStatus: () => () => undefined,
      onSync: () => () => undefined,
    };
    const store = createConnectionsStore(api);
    await store.refresh();
    void store.connect('acme', 'north');
    render(
      <HeldPage
        connections={{ store } as HostConnections}
        plugin="acme"
        connection="north"
        header={{} as never}
      >
        <DetailPage
          definition={definition}
          params={{ name: 'lathe-4' }}
          source={{
            state: { kind: 'loading' },
            view: undefined,
            refreshing: false,
            refresh: async () => undefined,
          }}
        />
      </HeldPage>,
    );
    await act(async () => vi.advanceTimersByTimeAsync(1_000));
    expect(screen.queryByRole('button', { name: 'Cancel' })).toBeNull();
    await act(async () => vi.advanceTimersByTimeAsync(1_500));
    expect(screen.getByText('Connecting', { selector: 'b' })).toBeInTheDocument();
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    });
    expect(cancel).toHaveBeenCalledExactlyOnceWith('acme', 'north');
  } finally {
    vi.useRealTimers();
  }
});

it('says in the place of the start why it was not cancelled', async () => {
  const cancel = vi.fn(async () =>
    Promise.reject(
      new Error(
        '{"type":"omniview:action/declined","title":"Declined","status":409,"detail":"The request was not approved.","code":"DECLINED"}',
      ),
    ),
  );
  let finish: ((status: { status: string }) => void) | undefined;
  let readiness = 'DISCONNECTED';
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({ acme: [{ connection: { id: 'north', name: 'North' }, readiness }] }),
    start: async () =>
      new Promise((resolve) => {
        finish = resolve;
      }),
    cancel,
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  const store = createConnectionsStore(api);
  await store.refresh();
  const started = store.connect('acme', 'north');
  await store.cancel('acme', 'north');
  expect(store.getSnapshot().connections[0]).toMatchObject({
    state: 'connecting',
    reason: 'Not cancelled',
  });
  cancel.mockRejectedValueOnce(
    new Error(
      '{"type":"omniview:resource/conflict","title":"Conflict","status":409,"detail":"The start has already ended.","code":"CONFLICT"}',
    ),
  );
  await store.cancel('acme', 'north');
  expect(store.getSnapshot().connections[0]).toMatchObject({
    state: 'connecting',
    reason: 'The start has already ended.',
  });
  readiness = 'CONNECTED';
  finish?.({ status: 'CONNECTED' });
  await started;
  expect(store.getSnapshot().connections[0]).toMatchObject({
    state: 'connected',
    reason: undefined,
  });
});

// Whoever sees a browser that asks for a login has to find who opened it, also where nobody pressed anything here.
it.each([
  [
    'over a failure that stands',
    {
      readiness: 'FAILED',
      readinessError: {
        type: 'omniview:connection/failed',
        title: 'Source unavailable',
        status: 503,
        detail: 'The source is unavailable.',
        code: 'UNAVAILABLE',
      },
    },
  ],
  ['in a first start', { readiness: 'PENDING' }],
] as const)('says that a start waits for a login, %s', async (_, stands) => {
  let record: Omit<StateRecord, 'connection'> = { ...stands };
  const startOver = vi.fn(async () => {
    record = { readiness: 'CONNECTED' };
    return { status: 'CONNECTED' };
  });
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({ acme: [{ connection: { id: 'north', name: 'North' }, ...record }] }),
    start: async () => new Promise<never>(() => undefined),
    startUnasked: async () => new Promise<never>(() => undefined),
    startOver,
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  const store = createConnectionsStore(api);
  await store.refresh();
  render(
    <HeldPage
      connections={{ store } as HostConnections}
      plugin="acme"
      connection="north"
      header={{} as never}
    >
      <DetailPage
        definition={definition}
        params={{ name: 'lathe-4' }}
        source={{
          state: { kind: 'failed', message: 'The source is unavailable.', retry: () => undefined },
          view: undefined,
          refreshing: false,
          refresh: async () => undefined,
        }}
      />
    </HeldPage>,
  );
  act(() => {
    void store.startUnasked('acme', 'north');
  });
  expect(screen.queryByText('Logging in', { selector: 'b' })).toBeNull();
  record = { ...stands, pending: 'login' };
  await act(async () => store.refresh());
  expect(screen.getByText('Logging in', { selector: 'b' })).toBeInTheDocument();
  expect(faceOf(store.getSnapshot().connections[0]).word).toBe('Logging in');
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name: 'Start over' }));
  });
  expect(startOver).toHaveBeenCalledExactlyOnceWith('acme', 'north');
  expect(screen.queryByText('Logging in', { selector: 'b' })).toBeNull();
});

// A start can run a login program, so only a person's press makes one. A page that read again by its own Retry would begin the next login as each one fails, for ever.
it('presses nothing on a page by itself: it reads again once the connection is up, and never by Retry', async () => {
  let record: Omit<StateRecord, 'connection'> = { readiness: 'CONNECTED' };
  const start = vi.fn(async () => ({ status: 'CONNECTED' }));
  const api: ConnectionsApi = {
    ...unusedVerbs,
    states: async () => ({ acme: [{ connection: { id: 'north', name: 'North' }, ...record }] }),
    start,
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
  };
  const store = createConnectionsStore(api);
  await store.refresh();
  const retry = vi.fn(() => {
    void store.connect('acme', 'north');
  });
  const reread = vi.fn();
  const refresh = vi.fn(async () => undefined);
  const list: ListPageDefinition<{ readonly key: string }> = {
    title: 'Widgets',
    nouns: { one: 'Widget', other: 'Widgets' },
    columns: [
      { id: 'name', header: 'Name', fit: 'id', text: ({ key }) => key, cell: ({ key }) => key },
    ],
    lines: 1,
    getRowKey: ({ key }) => key,
    searchText: ({ key }) => key,
  };
  const pages = (kind: 'loading' | 'failed') => {
    const state =
      kind === 'loading' ? { kind } : { kind, message: 'Nobody answered.', retry, reread };
    return (
      <HeldPage
        connections={{ store } as HostConnections}
        plugin="acme"
        connection="north"
        header={{} as never}
      >
        <DetailPage
          definition={definition}
          params={{ name: 'lathe-4' }}
          source={{ state, view: undefined, refreshing: false, refresh }}
        />
        <ListPage
          definition={list}
          source={{ state, rows: [], complete: false, refreshing: false, refresh }}
        />
      </HeldPage>
    );
  };

  const { rerender } = render(pages('loading'));
  const stands = async (next: typeof record) =>
    act(async () => {
      record = next;
      await store.refresh();
    });
  const failed = {
    type: 'omniview:connection/failed',
    title: 'Source unavailable',
    status: 503,
    detail: 'The source is unavailable.',
    code: 'UNAVAILABLE',
  };
  for (let login = 0; login < 3; login += 1) {
    await stands({ readiness: 'CONNECTED', pending: 'login' });
    expect(screen.getAllByText('Logging in', { selector: 'b' })).toHaveLength(2);
    rerender(pages('failed'));
    await stands({ readiness: 'FAILED', readinessError: failed });
    expect(screen.queryByText('Logging in', { selector: 'b' })).toBeNull();
  }

  expect(reread).not.toHaveBeenCalled();
  await stands({ readiness: 'CONNECTED', pending: 'login' });
  await stands({ readiness: 'CONNECTED' });
  expect(reread).toHaveBeenCalledTimes(2);
  expect([retry, refresh, start].map((call) => call.mock.calls.length)).toEqual([0, 0, 0]);
});
