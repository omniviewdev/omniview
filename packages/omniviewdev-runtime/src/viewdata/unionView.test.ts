import { afterEach, beforeEach, expect, it, vi } from 'vitest';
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
  expect(part()?.records.size).toBe(0);
  chunk('2', ['db']);
  await settled();
  expect(part()).toMatchObject({ arrived: false, arriving: 3 });
  emit({ data: { events: [ends('a', 'view-a', 3, '3')] } });
  await settled();
  expect(part()).toMatchObject({ arrived: true, arriving: 0 });
  expect(part()?.records.size).toBe(3);
});
