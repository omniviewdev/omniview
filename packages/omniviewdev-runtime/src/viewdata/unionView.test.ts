import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ViewDataEvent, ViewDataOpened, ViewDataRecord } from '../resource/v2/host';

const mocks = vi.hoisted(() => ({
  on: vi.fn(),
  open: vi.fn(),
  sync: vi.fn(),
  refresh: vi.fn(),
  visible: vi.fn(),
  close: vi.fn(),
  change: vi.fn(),
  onReconnect: vi.fn(),
}));
vi.mock('@wailsio/runtime', async (importOriginal) => ({
  ...(await importOriginal<object>()),
  Events: { On: mocks.on },
}));
vi.mock('./client', async (importOriginal) => ({
  ...(await importOriginal<object>()),
  Open: mocks.open,
  Sync: mocks.sync,
  Refresh: mocks.refresh,
  Visible: mocks.visible,
  Close: mocks.close,
  Change: mocks.change,
}));
vi.mock('../eventsReconnect', () => ({ onEventsReconnect: mocks.onReconnect }));
vi.mock('../visuals/host', () => ({
  visualStore: { admit: vi.fn(), hold: vi.fn(), release: vi.fn() },
}));
import type { DataState } from './state';
import { openUnionView, type UnionMember, type UnionViewClient } from './unionView';

// A list of several connections against the host's transport. Only the calls to the host and its one topic are stand-ins.

const ready: DataState = {
  phase: 'ready',
  freshness: 'live',
  coverage: 'complete',
  asOf: '2026-12-16T01:00:00Z',
  source: { owner: 'sessions', key: 'audience:digest' },
};
let emit: (event: { data: { events: ViewDataEvent[] } }) => void;
let list: UnionViewClient;
let sequence = 0;

const viewOf = (connection: string, id = `view-${connection}`): ViewDataOpened => ({
  viewId: id,
  mode: 'snapshotAndUpdates',
  pullCursor: '',
  target: {
    route: { connection },
    provider: 'p',
    authority: `authority-${connection}`,
    type: 'pods',
    scope: [],
    representation: 'native',
  },
  targetId: `target-${connection}`,
});
const member = (
  connection: string,
  state: UnionMember['state'],
  extra: Partial<UnionMember> = {},
): UnionMember => ({ connection, state, rows: 0, ...extra });
const record = (connection: string, name: string): ViewDataRecord => ({
  key: `row:${connection}/${name}`,
  addressKey: `${connection}/${name}`,
  record: {
    reference: {
      address: {
        provider: 'p',
        authority: `authority-${connection}`,
        type: 'pods',
        scope: [],
        id: name,
      },
    },
    body: { name },
    representation: { id: 'native', revision: '1' },
    coverage: { kind: 'complete', paths: [] },
  },
});
const event = (viewId: string, extra: Partial<ViewDataEvent>): ViewDataEvent => ({
  viewId,
  viewGeneration: 'g1',
  sequence: '1',
  kind: 'union',
  ...extra,
});
const stands = (...members: UnionMember[]) => {
  sequence++;
  emit({
    data: {
      events: [
        event('list', { sequence: `${sequence}`, union: { members, maxRows: 10 }, state: ready }),
      ],
    },
  });
};
/** The end of a snapshot of so many rows. */
const ends = (connection: string, viewId: string, rows: number, sequence = '2') =>
  event(viewId, {
    kind: 'snapshotEnd',
    sequence,
    route: { connection },
    targetId: `target-${connection}`,
    status: {
      state: 'following',
      mode: 'snapshotAndUpdates',
      count: { kind: 'exact', value: `${rows}` },
    },
    state: ready,
  });
const gives = (connection: string, names: string[], viewId = `view-${connection}`) => {
  const events = [
    event(viewId, { kind: 'snapshot', records: names.map((name) => record(connection, name)) }),
    ends(connection, viewId, names.length),
  ];
  emit({ data: { events } });
};
const settled = () => new Promise((resolve) => setTimeout(resolve, 20));
const shown = () =>
  list
    .getSnapshot()
    .parts.map(
      ({ member: { connection, state }, records }) =>
        `${connection}:${state}[${[...records.values()].map(({ route, record: { body } }) => `${route.connection}/${(body as { name: string }).name}`).join()}]`,
    )
    .join(' ');

beforeEach(async () => {
  sequence = 0;
  for (const mock of Object.values(mocks)) mock.mockReset().mockResolvedValue(undefined);
  mocks.onReconnect.mockReturnValue(() => {});
  mocks.on.mockImplementation((_topic: string, listener: typeof emit) => {
    emit = listener;
    return () => {};
  });
  mocks.open.mockResolvedValue({ ...viewOf(''), viewId: 'list' });
  list = await openUnionView(
    { plugin: 'p', type: 'pods', connections: ['a', 'b'] },
    { fields: ['/name'] },
  );
});
afterEach(() => list.close());

it('asks the host for one list, and syncs the view of each connection that it names', async () => {
  expect(mocks.open.mock.calls).toEqual([
    [
      {
        binding:
          '{"plugin":"p","type":"pods","connections":["a","b"],"binding":"omniview.binding/v1","source":"union"}',
        projection: '{"fields":["/name"]}',
      },
      undefined,
    ],
  ]);
  stands(member('a', 'reading', { view: viewOf('a') }), member('b', 'notConnected'));
  await settled();
  expect(mocks.open).toHaveBeenCalledTimes(1);
  expect(mocks.sync.mock.calls).toEqual([['list'], ['view-a']]);
  expect(shown()).toBe('a:reading[] b:notConnected[]');
});

it('shows the rows of each connection whole, and keeps those of the others as they are', async () => {
  stands(
    member('a', 'ready', { view: viewOf('a') }),
    member('b', 'reading', { view: viewOf('b') }),
  );
  await settled();
  gives('a', ['web', 'api']);
  await settled();
  expect(shown()).toBe('a:ready[a/web,a/api] b:reading[]');
  const [first] = list.getSnapshot().parts;
  stands(member('a', 'ready', { view: viewOf('a') }), member('b', 'ready', { view: viewOf('b') }));
  gives('b', ['web']);
  await settled();
  expect(shown()).toBe('a:ready[a/web,a/api] b:ready[b/web]');
  expect(list.getSnapshot().parts[0]).toBe(first);
});

it.each(['accessLost', 'moved', 'notConnected', 'removed'] as const)(
  'lets the rows go when a connection is %s, and keeps them when it is stale',
  async (state) => {
    const view = viewOf('a');
    stands(member('a', 'ready', { view }));
    await settled();
    gives('a', ['web']);
    stands(member('a', 'stale', { view, since: '2026-12-29T02:14:00Z' }));
    await settled();
    expect(shown()).toBe('a:stale[a/web]');
    stands(member('a', state));
    await settled();
    expect(shown()).toBe(`a:${state}[]`);
    expect(mocks.close).toHaveBeenCalledWith('view-a');
  },
);

it('shows nothing of a view that another one replaced', async () => {
  stands(member('a', 'ready', { view: viewOf('a') }));
  await settled();
  gives('a', ['old']);
  await settled();
  stands(member('a', 'ready', { view: viewOf('a', 'other') }));
  await settled();
  expect(shown()).toBe('a:ready[]');
  gives('a', ['late']);
  gives('a', ['new'], 'other');
  await settled();
  expect(shown()).toBe('a:ready[a/new]');
});

it('changes the connections of the list it has', async () => {
  await list.change({ connections: ['a', 'c'] });
  expect(mocks.change.mock.calls).toEqual([
    [
      'list',
      '{"plugin":"p","type":"pods","connections":["a","c"],"binding":"omniview.binding/v1","source":"union"}',
    ],
  ]);
  expect(mocks.open).toHaveBeenCalledTimes(1);
});

it('closes the views of its connections with it', async () => {
  stands(member('a', 'ready', { view: viewOf('a') }));
  await settled();
  await list.close();
  expect(mocks.close.mock.calls.map(([id]) => id as string).toSorted()).toEqual(['list', 'view-a']);
});

it('asks once a second, and not in a circle, for a view that the host names and no longer has', async () => {
  mocks.sync.mockImplementation((id: string) =>
    id === 'view-a' && mocks.sync.mock.calls.length < 4
      ? Promise.reject(
          Object.assign(new Error('gone'), { code: 'NOT_FOUND', title: '', message: 'gone' }),
        )
      : Promise.resolve(),
  );
  stands(member('a', 'ready', { view: viewOf('a') }));
  await settled();
  const asked = () => mocks.sync.mock.calls.filter(([id]) => id === 'view-a').length;
  expect(asked()).toBe(1);
  expect(shown()).toBe('a:ready[]');
  await vi.waitFor(() => expect(asked()).toBe(3), { timeout: 4000 });
  gives('a', ['web']);
  await settled();
  expect(shown()).toBe('a:ready[a/web]');
});

it('sends one change at a time, and of those that wait the last', async () => {
  const answers: ((error?: Error) => void)[] = [];
  mocks.change.mockImplementation(
    () =>
      new Promise<void>((resolve, reject) => {
        answers.push((error) => (error ? reject(error) : resolve()));
      }),
  );
  const asked = () =>
    mocks.change.mock.calls.map(([, binding]) =>
      (JSON.parse(binding as string) as { connections: string[] }).connections.join(''),
    );
  const changes = ['ab', 'abc', 'abd'].map((set) => list.change({ connections: [...set] }));
  await settled();
  expect(asked()).toEqual(['ab']);
  answers[0]?.();
  await settled();
  expect(asked()).toEqual(['ab', 'abd']);
  answers[1]?.();
  await expect(Promise.all(changes)).resolves.toBeDefined();

  const refused = list.change({ connections: ['x'] });
  await settled();
  answers[2]?.(new Error('no'));
  await expect(refused).rejects.toThrow('no');
  void list.change({ connections: ['y'] });
  await settled();
  expect(asked().at(-1)).toBe('y');
  answers[3]?.();
});

it('says how many rows of a connection have come before all of them are here', async () => {
  stands(member('a', 'ready', { view: viewOf('a'), rows: 3 }));
  await settled();
  const part = () => list.getSnapshot().parts[0];
  expect(part()).toMatchObject({ arrived: false, arriving: 0 });
  const chunk = (sequence: string, names: string[]) =>
    emit({
      data: {
        events: [
          event('view-a', {
            kind: 'snapshot',
            sequence,
            records: names.map((name) => record('a', name)),
          }),
        ],
      },
    });
  chunk('1', ['web', 'api']);
  await settled();
  expect(part()).toMatchObject({ arrived: false, arriving: 2 });
  expect(part()?.first?.size).toBe(2);
  expect(part()?.records.size).toBe(0);
  chunk('2', ['db']);
  await settled();
  expect(part()).toMatchObject({ arrived: false, arriving: 3 });
  emit({ data: { events: [ends('a', 'view-a', 3, '3')] } });
  await settled();
  expect(part()).toMatchObject({ arrived: true, arriving: 0 });
  expect(part()?.first).toBeUndefined();
  expect(part()?.records.size).toBe(3);
});

/** The host refuses the view of a connection, which the list's own answer has not said so far. */
const refuses = (sequence: string) => {
  const status = {
    state: 'failed',
    mode: 'snapshotAndUpdates',
    count: { kind: 'unknown' },
    error: { code: 'FORBIDDEN', class: 'denied', message: 'no' },
  } as unknown as ViewDataEvent['status'];
  const state: DataState = { ...ready, phase: 'denied', coverage: 'unknown' };
  emit({ data: { events: [event('view-a', { kind: 'status', sequence, status, state })] } });
};

it.each([['once they are here'], ['on their way']])(
  'gives no row back that a refusal took away, %s',
  async (when) => {
    stands(member('a', 'ready', { view: viewOf('a'), rows: 2, complete: true }));
    await settled();
    const names = ['web', 'api'];
    if (when === 'on their way') {
      const records = names.map((name) => record('a', name));
      emit({ data: { events: [event('view-a', { kind: 'snapshot', records })] } });
      await settled();
      expect(list.getSnapshot().parts[0]?.first?.size).toBe(2);
      refuses('2');
    } else {
      gives('a', names);
      await settled();
      expect(list.getSnapshot().parts[0]?.records.size).toBe(2);
      refuses('3');
    }

    await settled();
    const [after] = list.getSnapshot().parts;
    expect(after).toMatchObject({ member: { state: 'ready' }, arrived: false, arriving: 0 });
    expect(after?.first).toBeUndefined();
    expect(after?.records.size).toBe(0);
  },
);

it.each([
  ['is bound to another system', undefined],
  ['is gone', { reason: 'reopen', message: '' }],
] as const)('lets the rows on their way go when their view %s', async (_, reset) => {
  stands(member('a', 'ready', { view: viewOf('a'), rows: 2, complete: true }));
  await settled();
  const records = ['web', 'api'].map((name) => record('a', name));
  emit({ data: { events: [event('view-a', { kind: 'snapshot', records })] } });
  await settled();
  expect(list.getSnapshot().parts[0]?.first?.size).toBe(2);
  emit({ data: { events: [event('view-a', { kind: 'reset', sequence: '2', reset })] } });
  await settled();
  const [after] = list.getSnapshot().parts;
  expect(after).toMatchObject({ arrived: false, arriving: 0 });
  expect(after?.first).toBeUndefined();
});

const part = () => list.getSnapshot().parts[0];
const withA = async () => {
  stands(member('a', 'ready', { view: viewOf('a'), rows: 1, complete: true }));
  await settled();
};

it('does not call a list whole while the rows of a connection are on their way', async () => {
  await withA();
  expect(list.getSnapshot().state.coverage).toBe('partial');
  gives('a', ['web']);
  await settled();
  expect(list.getSnapshot().state.coverage).toBe('complete');
});

it('says that a connection failed whose rows the host could not tell', async () => {
  await withA();
  gives('a', ['web']);
  await settled();
  const end = ends('a', 'view-a', 0, '2');
  emit({
    data: {
      events: [
        event('view-a', { kind: 'reset', reset: { reason: 'resync', message: '' } }),
        event('view-a', { kind: 'snapshot', viewGeneration: 'g2', records: [] }),
        {
          ...end,
          viewGeneration: 'g2',
          status: {
            ...end.status!,
            state: 'failed',
            error: { code: 'RESOURCE_LIMIT', title: '', message: 'no' },
          },
          state: { ...ready, phase: 'failed', coverage: 'unknown', asOf: undefined },
          viewSyncFailed: true,
        } as ViewDataEvent,
      ],
    },
  });
  await settled();
  expect(part()).toMatchObject({ arrived: false, arriving: 0, member: { state: 'failed' } });
  expect(part()?.member.code).toBe('RESOURCE_LIMIT');
  expect(list.getSnapshot().state.coverage).toBe('partial');
  const before = part();
  emit({ data: { events: [] } });
  await settled();
  expect(part()).toBe(before);
});

it.each([true, false])(
  'says that a connection failed whose events stay out of order, and reads it again when it is asked (rows before: %s)',
  async (had) => {
    await withA();
    if (had) gives('a', ['web']);
    await settled();
    for (let i = 2; i < 6; i++) {
      emit({
        data: {
          events: [
            event('view-a', { kind: 'snapshot', viewGeneration: `g${i}`, records: [] }),
            event('view-a', { kind: 'snapshot', viewGeneration: `g${i}`, sequence: '7' }),
          ],
        },
      });
    }
    await settled();
    expect(part()).toMatchObject({ arrived: false, arriving: 0, member: { state: 'failed' } });
    expect(part()?.records.size).toBe(0);
    expect(list.getSnapshot().state.coverage).toBe('partial');

    await list.refresh();
    expect(mocks.refresh.mock.calls).toEqual([['list'], ['view-a']]);
    emit({
      data: {
        events: [
          event('view-a', {
            kind: 'snapshot',
            viewGeneration: 'g9',
            records: [record('a', 'web')],
          }),
          { ...ends('a', 'view-a', 1), viewGeneration: 'g9' },
        ],
      },
    });
    await settled();
    expect(part()).toMatchObject({ arrived: true, member: { state: 'ready' } });
    expect(part()?.records.size).toBe(1);
  },
);

it('keeps the rows of a connection whose list has outgrown the host', async () => {
  await withA();
  gives('a', ['web']);
  emit({
    data: {
      events: [
        event('view-a', {
          kind: 'status',
          sequence: '3',
          status: {
            state: 'failed',
            mode: 'snapshotAndUpdates',
            count: { kind: 'unknown' },
            error: { code: 'RESOURCE_LIMIT', title: '', message: 'no' },
          },
          state: { ...ready, phase: 'failed', coverage: 'unknown' },
        }),
      ],
    },
  });
  stands(member('a', 'stale', { view: viewOf('a'), rows: 1, code: 'RESOURCE_LIMIT' }));
  await settled();
  expect(shown()).toBe('a:stale[a/web]');
  expect(part()?.arrived).toBe(true);
});

it('does not take a view that has nothing and says why for one without rows', async () => {
  await withA();
  const end = ends('a', 'view-a', 0);
  emit({
    data: {
      events: [
        event('view-a', { kind: 'snapshot', records: [] }),
        {
          ...end,
          status: { ...end.status!, state: 'failed' },
          state: { ...ready, phase: 'unavailable', coverage: 'unknown', asOf: undefined },
        },
      ],
    },
  });
  await settled();
  expect(part()?.arrived).toBe(false);
});

describe('a change while the list is opened again', () => {
  const connectionsOf = (binding: unknown) =>
    (JSON.parse(binding as string) as { connections: string[] }).connections.join('');
  const reconnect = () => (mocks.onReconnect.mock.calls[0]?.[0] as () => void)();
  const next = { ...viewOf(''), viewId: 'next' };

  it('is sent to the view that replaces it', async () => {
    let answer: (view: ViewDataOpened) => void = () => {};
    mocks.open.mockImplementationOnce(
      () => new Promise<ViewDataOpened>((resolve) => (answer = resolve)),
    );
    reconnect();
    const changed = list.change({ connections: ['a', 'b', 'c'] });
    await settled();
    expect(mocks.change).not.toHaveBeenCalled();
    answer(next);
    await changed;
    expect(mocks.change.mock.calls.map(([id, binding]) => [id, connectionsOf(binding)])).toEqual([
      ['next', 'abc'],
    ]);
  });

  it('is told to have failed when the host refuses it, and the list stays', async () => {
    mocks.open.mockResolvedValueOnce(next);
    reconnect();
    mocks.change.mockRejectedValueOnce(
      Object.assign(new Error('no'), { code: 'INVALID_REQUEST', title: '', message: 'no' }),
    );
    await expect(list.change({ folder: 'gone', connections: [] })).rejects.toThrow('no');
    expect(mocks.open).toHaveBeenCalledTimes(2);
    expect(connectionsOf((mocks.open.mock.calls[1]?.[0] as { binding: string }).binding)).toBe(
      'ab',
    );
  });

  it('opens the list with it when nothing could be opened, and says so when that fails too', async () => {
    const no = Object.assign(new Error('no'), {
      code: 'INVALID_REQUEST',
      title: '',
      message: 'no',
    });
    mocks.open.mockRejectedValueOnce(no).mockRejectedValueOnce(no);
    reconnect();
    await expect(list.change({ connections: ['c'] })).rejects.toThrow('no');
    expect(list.getSnapshot().state.phase).toBe('failed');
    mocks.open.mockResolvedValueOnce(next);
    await list.change({ connections: ['d'] });
    expect(connectionsOf((mocks.open.mock.lastCall?.[0] as { binding: string }).binding)).toBe('d');
    expect(mocks.change).not.toHaveBeenCalled();
  });

  const no = (code: string) => Object.assign(new Error('no'), { code, title: '', message: 'no' });
  const opens = () =>
    mocks.open.mock.calls.map(([asked]) => connectionsOf((asked as { binding: string }).binding));

  it('is refused and leaves the list as it was, when the list is opened again during the call', async () => {
    let refuse: (error: Error) => void = () => {};
    mocks.change
      .mockImplementationOnce(() => new Promise<void>((_, reject) => (refuse = reject)))
      .mockRejectedValueOnce(no('INVALID_REQUEST'));
    let answer: (view: ViewDataOpened) => void = () => {};
    mocks.open.mockImplementationOnce(
      () => new Promise<ViewDataOpened>((resolve) => (answer = resolve)),
    );
    const changed = list.change({ connections: ['x'] });
    await settled();
    reconnect();
    refuse(no('INVALID_REQUEST'));
    answer(next);
    await expect(changed).rejects.toThrow('no');
    expect(opens()).toEqual(['ab', 'ab']);
    expect(mocks.change.mock.calls.map(([id]) => id as string)).toEqual(['list', 'next']);
    expect(list.getSnapshot().state.phase).not.toBe('failed');
  });

  it('is sent again when the view that took it was replaced during the call', async () => {
    let took: () => void = () => {};
    mocks.change.mockImplementationOnce(() => new Promise<void>((resolve) => (took = resolve)));
    mocks.open.mockResolvedValueOnce(next);
    const changed = list.change({ connections: ['c'] });
    await settled();
    reconnect();
    took();
    await changed;
    expect(mocks.change.mock.calls.map(([id, to]) => [id, connectionsOf(to)])).toEqual([
      ['list', 'c'],
      ['next', 'c'],
    ]);
  });

  it('opens the list with it when the opening of the list failed during the call', async () => {
    let took: () => void = () => {};
    mocks.change.mockImplementationOnce(() => new Promise<void>((resolve) => (took = resolve)));
    mocks.open.mockRejectedValueOnce(no('INVALID_REQUEST')).mockResolvedValueOnce(next);
    const changed = list.change({ connections: ['c'] });
    await settled();
    reconnect();
    await settled();
    expect(list.getSnapshot().state.phase).toBe('failed');
    took();
    await changed;
    expect(opens()).toEqual(['ab', 'ab', 'c']);
    expect(list.getSnapshot().state.phase).not.toBe('failed');
  });

  it('that cannot be opened leaves the list as it was, which is opened again', async () => {
    mocks.change.mockRejectedValueOnce(no('NOT_FOUND'));
    mocks.open.mockRejectedValueOnce(no('INVALID_REQUEST')).mockResolvedValueOnce(next);
    const phases: string[] = [];
    list.subscribe(() => phases.push(list.getSnapshot().state.phase));
    await expect(list.change({ connections: ['x'] })).rejects.toThrow('no');
    await settled();
    expect(opens()).toEqual(['ab', 'x', 'ab']);
    expect(phases).not.toContain('failed');
    await list.refresh();
    expect(mocks.refresh.mock.calls).toEqual([['next']]);
  });

  it('that is refused, of a list that cannot be opened as it was either, fails once', async () => {
    mocks.change.mockRejectedValueOnce(no('NOT_FOUND'));
    mocks.open
      .mockRejectedValueOnce(no('INVALID_REQUEST'))
      .mockRejectedValueOnce(no('FORBIDDEN'))
      .mockResolvedValueOnce(next);
    await expect(list.change({ connections: ['x'] })).rejects.toThrow('no');
    await settled();
    expect(opens()).toEqual(['ab', 'x', 'ab']);
    expect(list.getSnapshot().state.phase).toBe('denied');
    await list.refresh();
    expect(opens()).toEqual(['ab', 'x', 'ab', 'ab']);
  });

  it('asks again for a list that was refused, and fails when it is refused again', async () => {
    emit({
      data: {
        events: [event('list', { state: { ...ready, phase: 'denied', coverage: 'unknown' } })],
      },
    });
    await settled();
    expect(list.getSnapshot().state.phase).toBe('denied');
    mocks.open.mockRejectedValueOnce(no('FORBIDDEN')).mockResolvedValueOnce(next);
    await expect(list.change({ connections: ['c'] })).rejects.toThrow();
    await list.change({ connections: ['d'] });
    expect(opens()).toEqual(['ab', 'c', 'd']);
  });

  it('is done with when the list closes meanwhile', async () => {
    let answer: (view: ViewDataOpened) => void = () => {};
    mocks.open.mockImplementationOnce(
      () => new Promise<ViewDataOpened>((resolve) => (answer = resolve)),
    );
    reconnect();
    const changed = list.change({ connections: ['c'] });
    void list.close();
    answer(next);
    await changed;
    expect(mocks.change).not.toHaveBeenCalled();
    expect(mocks.close).toHaveBeenCalledWith('next');
  });
});

describe('a connection whose rows were let go', () => {
  const breaks = (...connections: string[]) => {
    for (const connection of connections) {
      const view = `view-${connection}`;
      for (let i = 2; i < 6; i++) {
        emit({
          data: {
            events: [
              event(view, { kind: 'snapshot', viewGeneration: `g${i}`, records: [] }),
              event(view, { kind: 'snapshot', viewGeneration: `g${i}`, sequence: '7' }),
            ],
          },
        });
      }
    }
  };
  const words = () =>
    list
      .getSnapshot()
      .parts.map(({ member: { connection, state, code } }) => [connection, state, code]);
  const asked = () => mocks.refresh.mock.calls.map(([id]) => id as string);
  const lost = 'sourceViewSyncFailed';

  beforeEach(async () => {
    stands(
      member('a', 'ready', { view: viewOf('a') }),
      member('b', 'ready', { view: viewOf('b') }),
    );
    await settled();
    breaks('a', 'b');
    await settled();
    expect(words()).toEqual([
      ['a', 'failed', lost],
      ['b', 'failed', lost],
    ]);
  });
  afterEach(() => vi.useRealTimers());

  it('is read again by a change that has the same connections, and one that is taken out is not', async () => {
    await list.change({ connections: ['a', 'b'] });
    expect(asked()).toEqual(['view-a', 'view-b']);
    await settled();
    mocks.refresh.mockClear();
    await list.change({ connections: ['b'] });
    expect(asked()).toEqual(['view-b']);
  });

  it('does not hold a change up', async () => {
    mocks.refresh.mockReturnValue(new Promise(() => {}));
    await list.change({ connections: ['a', 'b'] });
    await list.change({ connections: ['a', 'b', 'c'] });
    expect(mocks.change).toHaveBeenCalledTimes(2);
    expect(asked()).toEqual(['view-a', 'view-b']);
  });

  it('says that it did not answer when it does not, and a refresh ends', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    // The host takes the refresh of `a`, and the verdict of the read never comes.
    mocks.refresh.mockImplementation((id: string) =>
      Promise.resolve(id === 'view-a' ? 5 : undefined),
    );
    let ended = false;
    const refreshed = list.refresh().then(() => (ended = true));
    await vi.advanceTimersByTimeAsync(9000);
    expect(ended).toBe(false);
    await vi.advanceTimersByTimeAsync(2000);
    await refreshed;
    expect(words()).toEqual([
      ['a', 'noAnswer', undefined],
      ['b', 'failed', lost],
    ]);
    // It can be asked again, and what comes late counts.
    await vi.advanceTimersByTimeAsync(0);
    mocks.refresh.mockClear();
    void list.refresh('a');
    expect(asked()).toEqual(['view-a']);
    emit({
      data: {
        events: [
          event('view-a', {
            kind: 'snapshot',
            viewGeneration: 'g9',
            records: [record('a', 'web')],
          }),
          { ...ends('a', 'view-a', 1), viewGeneration: 'g9' },
        ],
      },
    });
    await vi.advanceTimersByTimeAsync(50);
    expect(words()[0]).toEqual(['a', 'ready', undefined]);
    await vi.advanceTimersByTimeAsync(20_000);
    expect(words()[0]).toEqual(['a', 'ready', undefined]);
  });

  it('is on its way, and not without an answer, once its rows come again, until they break off', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    mocks.refresh.mockImplementation((id: string) =>
      Promise.resolve(id === 'view-a' ? 5 : undefined),
    );
    void list.refresh('a');
    await vi.advanceTimersByTimeAsync(3000);
    const chunk = (sequence: string, names: string[]) =>
      emit({
        data: {
          events: [
            event('view-a', {
              kind: 'snapshot',
              viewGeneration: 'g9',
              sequence,
              records: names.map((name) => record('a', name)),
            }),
          ],
        },
      });
    const parts = () => list.getSnapshot().parts[0];
    chunk('1', ['web', 'api']);
    await vi.advanceTimersByTimeAsync(50);
    expect(parts()).toMatchObject({ arrived: false, arriving: 2, member: { state: 'ready' } });
    await vi.advanceTimersByTimeAsync(12_000);
    chunk('2', ['db']);
    await vi.advanceTimersByTimeAsync(50);
    expect(parts()).toMatchObject({ arrived: false, arriving: 3, member: { state: 'ready' } });
    expect(parts()?.records.size).toBe(0);
    breaks('a');
    breaks('a');
    await vi.advanceTimersByTimeAsync(50);
    expect(parts()).toMatchObject({ arrived: false, arriving: 0, member: { state: 'failed' } });
  });

  it('says what comes of it also when that comes late', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    let refuse: (error: Error) => void = () => {};
    mocks.refresh.mockImplementation((id: string) =>
      id === 'view-a' ? new Promise((_, reject) => (refuse = reject)) : Promise.resolve(5),
    );
    void list.refresh('a');
    void list.refresh('b');
    await vi.advanceTimersByTimeAsync(12_000);
    expect(words()).toEqual([
      ['a', 'noAnswer', undefined],
      ['b', 'noAnswer', undefined],
    ]);
    refuse(Object.assign(new Error('no'), { code: 'RESOURCE_LIMIT', title: '', message: 'no' }));
    const end = ends('b', 'view-b', 0);
    emit({
      data: {
        events: [
          event('view-b', { kind: 'snapshot', viewGeneration: 'g9', records: [] }),
          {
            ...end,
            viewGeneration: 'g9',
            status: {
              ...end.status!,
              state: 'failed',
              answers: 5,
              error: { code: 'RESOURCE_LIMIT', title: '', message: 'no' },
            },
            state: { ...ready, phase: 'failed', coverage: 'unknown', asOf: undefined },
            viewSyncFailed: true,
          } as ViewDataEvent,
        ],
      },
    });
    await vi.advanceTimersByTimeAsync(50);
    expect(words()).toEqual([
      ['a', 'failed', 'RESOURCE_LIMIT'],
      ['b', 'failed', 'RESOURCE_LIMIT'],
    ]);
  });

  it('is read again by a change to a folder that names no connections', async () => {
    await list.change({ folder: 'f', connections: [] });
    expect(asked()).toEqual(['view-a', 'view-b']);
  });

  it('that refuses to be read says so itself, and the refresh of the others goes on', async () => {
    mocks.refresh.mockImplementation((id: string) =>
      id === 'view-a'
        ? Promise.reject(
            Object.assign(new Error('no'), { code: 'RESOURCE_LIMIT', title: '', message: 'no' }),
          )
        : Promise.resolve(),
    );
    await list.refresh();
    await settled();
    expect(asked()).toEqual(['list', 'view-a', 'view-b']);
    expect(words()).toEqual([
      ['a', 'failed', 'RESOURCE_LIMIT'],
      ['b', 'failed', lost],
    ]);
  });

  it('is asked also when the list refuses, which the refresh tells', async () => {
    mocks.refresh.mockImplementation((id: string) =>
      id === 'list' ? Promise.reject(new Error('the list')) : Promise.resolve(),
    );
    await expect(list.refresh()).rejects.toThrow('the list');
    expect(asked()).toEqual(['list', 'view-a', 'view-b']);
  });

  it('is not waited for by a list that itself does not answer', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    mocks.refresh.mockReturnValue(new Promise(() => {}));
    const refreshed = list.refresh();
    await vi.advanceTimersByTimeAsync(11_000);
    // Whoever asked is told that the time was over.
    await expect(refreshed).resolves.toBe(false);
  });
});

it('says of each connection what it was refused, and when its source confirmed the rows', async () => {
  stands(
    member('a', 'ready', { view: viewOf('a'), rows: 1 }),
    member('b', 'ready', { view: viewOf('b'), rows: 1, complete: true }),
  );
  await settled();
  const end = ends('a', 'view-a', 1);
  const refused = { dimension: 'zone', values: ['north'] };
  emit({
    data: {
      events: [
        event('view-a', { kind: 'snapshot', records: [record('a', 'web')] }),
        {
          ...end,
          status: { ...end.status, refused } as ViewDataEvent['status'],
          state: { ...ready, asOf: '2026-12-16T02:00:00Z' },
        },
      ],
    },
  });
  gives('b', ['db']);
  await settled();
  const [a, b] = list.getSnapshot().parts;
  expect(a).toMatchObject({ refused, confirmedAt: Date.parse('2026-12-16T02:00:00Z') });
  expect(b?.refused).toBeUndefined();
  expect(b?.confirmedAt).toBe(Date.parse('2026-12-16T01:00:00Z'));
});

it('says that all rows of a connection are here by the word that came with them', async () => {
  // What the list says of it comes later: it is not `complete` by that so far.
  stands(member('a', 'ready', { view: viewOf('a'), rows: 1 }));
  await settled();
  const end = (sequence: string, enumeration: string) => {
    const said = ends('a', 'view-a', 1, sequence);
    return {
      ...said,
      status: { ...said.status, coverage: { enumeration, fields: 'complete' } },
    } as unknown as ViewDataEvent;
  };
  emit({
    data: {
      events: [
        event('view-a', { kind: 'snapshot', records: [record('a', 'web')] }),
        end('2', 'partial'),
      ],
    },
  });
  await settled();
  expect(list.getSnapshot().parts[0]?.whole).toBe(false);
  emit({ data: { events: [{ ...end('3', 'exhausted'), kind: 'status' }] } });
  await settled();
  expect(list.getSnapshot().parts[0]?.whole).toBe(true);
});
