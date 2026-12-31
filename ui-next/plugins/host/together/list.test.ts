import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type { DataPhase } from '../../../../packages/omniviewdev-runtime/src/viewdata/state';
import type {
  UnionBinding,
  UnionSnapshot,
  UnionViewClient,
} from '../../../../packages/omniviewdev-runtime/src/viewdata/unionView';
import { ANSWER_MS, openList, STILL_MS, type Members } from './list';

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

const state = (phase: DataPhase) =>
  ({ phase, freshness: 'live', coverage: 'complete' }) as unknown as UnionSnapshot['state'];

/** As the host refuses a folder that Home does not have. */
const notFound = () =>
  new Error(
    JSON.stringify({
      type: 'omniview:resource/not-found',
      title: 'Not found',
      status: 404,
      detail: 'The folder is not there.',
      code: 'NOT_FOUND',
    }),
  );

/** What a change to a folder waits for. */
let slow: Promise<void> | undefined;

/** A host that opens what it is asked for, and says of each what the test says. */
function world(
  members: Members,
  refuse: (wish: UnionBinding) => Error | undefined = () => undefined,
) {
  const clients: Array<{ tell: (phase: DataPhase) => void; closed: boolean }> = [];
  const open = vi.fn(async (binding: UnionBinding): Promise<UnionViewClient> => {
    const refusal = refuse(binding);
    if (refusal !== undefined) {
      throw refusal;
    }

    const listeners = new Set<() => void>();
    let snapshot: UnionSnapshot = { parts: [], state: state('loading') };
    const one = {
      closed: false,
      tell: (phase: DataPhase) => {
        snapshot = { parts: [], state: state(phase), answer: { members: [], maxRows: 1 } };
        for (const listener of [...listeners]) {
          listener();
        }
      },
    };
    clients.push(one);
    return {
      subscribe: (listener) => {
        listeners.add(listener);
        return () => listeners.delete(listener);
      },
      getSnapshot: () => snapshot,
      change: async (wish) => {
        await (wish.folder === undefined ? undefined : slow);
        const refusal = refuse(wish as UnionBinding);
        if (refusal !== undefined) {
          throw refusal;
        }
      },
      refresh: async () => undefined,
      visible: async () => undefined,
      close: async () => {
        one.closed = true;
      },
    };
  });
  const list = openList({ open }, { plugin: 'acme', type: 'x' }, members, []);
  const settle = async () => vi.advanceTimersByTimeAsync(0);
  return { list, open, clients, settle };
}

it('is opened again once when the host ended it, goes on without a folder that is gone, and says so', async () => {
  let gone = false;
  const { list, open, clients, settle } = world({ folder: 'store', known: ['eu', 'us'] }, (wish) =>
    gone && wish.folder !== undefined ? notFound() : undefined,
  );
  await settle();
  clients[0].tell('ready');
  list.visible(false);
  gone = true;
  list.visible(true);
  // The host takes the call and only then says that the view failed.
  clients[0].tell('failed');
  await settle();
  expect(open.mock.calls.at(-1)?.[0]).toMatchObject({ connections: ['eu', 'us'] });
  expect(clients[0].closed).toBe(true);
  clients[1].tell('ready');
  expect(list.getSnapshot()).toMatchObject({ gone: true, union: { state: { phase: 'ready' } } });
});

it('is not opened again and again by itself, and is when a person asks', async () => {
  const { list, open, clients, settle } = world({ connections: ['eu', 'us'] });
  await settle();
  for (const at of [0, 1]) {
    clients[at].tell('ready');
    clients[at].tell('failed');
    await settle();
  }

  expect(open).toHaveBeenCalledTimes(2);
  expect(list.getSnapshot().union?.state.phase).toBe('failed');
  await list.refresh();
  expect(open).toHaveBeenCalledTimes(3);
});

it('does not ask again for one that may not be seen', async () => {
  const { open, clients, settle } = world({ connections: ['eu', 'us'] });
  await settle();
  clients[0].tell('denied');
  await settle();
  expect(open).toHaveBeenCalledTimes(1);
});

it('says that it failed where the host has no answer in time, and can be tried again', async () => {
  const { list, open, clients, settle } = world({ connections: ['eu', 'us'] });
  await settle();
  await vi.advanceTimersByTimeAsync(ANSWER_MS);
  expect(list.getSnapshot().failed).toBeDefined();
  expect(clients[0].closed).toBe(true);
  await list.refresh();
  expect(open).toHaveBeenCalledTimes(2);
  expect(list.getSnapshot().failed).toBeUndefined();
});

it('changes nothing while it is scrolled, and is up to date when it stands still', async () => {
  const { list, clients, settle } = world({ connections: ['eu', 'us'] });
  let moving = true;
  list.watch(() => ({ engaged: true, touched: true, moving }));
  await settle();
  clients[0].tell('ready');
  const before = list.getSnapshot();
  clients[0].tell('ready');
  await vi.advanceTimersByTimeAsync(STILL_MS * 4);
  expect(list.getSnapshot()).toBe(before);
  moving = false;
  await vi.advanceTimersByTimeAsync(STILL_MS);
  expect(list.getSnapshot()).not.toBe(before);
});

it('has nobody to go on with where the folder is gone and had none', async () => {
  const { list, open, settle } = world({ folder: 'store', known: [] }, notFound);
  await settle();
  expect(open).toHaveBeenCalledTimes(1);
  expect(list.getSnapshot()).toMatchObject({ gone: true, union: undefined });
});

it('forgets that a folder was deleted when it opens again', async () => {
  let gone = true;
  const { list, open, settle } = world({ folder: 'store', known: [] }, () =>
    gone ? notFound() : undefined,
  );
  await settle();
  expect(list.getSnapshot().gone).toBe(true);
  gone = false;
  await list.refresh();
  expect(open).toHaveBeenCalledTimes(2);
  expect(list.getSnapshot().gone).not.toBe(true);
});

it('starts again when it is shown after it ended unseen', async () => {
  const { list, open, clients, settle } = world({ connections: ['eu', 'us'] });
  await settle();
  list.visible(false);
  await vi.advanceTimersByTimeAsync(ANSWER_MS);
  expect(list.getSnapshot().failed).toBeDefined();
  list.visible(true);
  await settle();
  expect(open).toHaveBeenCalledTimes(2);
  clients[1].tell('ready');
  expect(list.getSnapshot().failed).toBeUndefined();
});

it.each(['refresh', 'change'] as const)(
  'follows a folder that is back in Home again, from the list of who was in it: %s',
  async (how) => {
    let gone = true;
    const members: Members = { folder: 'store', known: ['eu', 'us'] };
    const { list, clients, settle } = world(members, (wish) =>
      gone && wish.folder !== undefined ? notFound() : undefined,
    );
    await settle();
    clients[0].tell('ready');
    expect(list.getSnapshot().gone).toBe(true);
    await list.refresh();
    await settle();
    // The rows of who was in it stay meanwhile.
    expect(clients).toHaveLength(1);
    expect(clients[0].closed).toBe(false);
    expect(list.getSnapshot().gone).toBe(true);
    gone = false;
    if (how === 'refresh') {
      await list.refresh();
    } else {
      list.change(members);
    }

    await settle();
    expect(list.getSnapshot().gone).not.toBe(true);
    expect(clients).toHaveLength(1);
  },
);

it('opens the list with its new connections where the host refused to change the one there is', async () => {
  let full = false;
  const { list, open, clients, settle } = world({ connections: ['eu', 'us'] }, () =>
    full ? new Error('refused') : undefined,
  );
  await settle();
  clients[0].tell('ready');
  full = true;
  list.change({ connections: ['eu', 'lab'] });
  await settle();
  // It is not left with the rows of others than it is said to have.
  expect(clients[0].closed).toBe(true);
  expect(open.mock.calls.at(-1)?.[0]).toMatchObject({ connections: ['eu', 'lab'] });
  expect(list.getSnapshot().failed).toBeDefined();
});

it('does not take the end of an old change for a folder that is there', async () => {
  let gone = false;
  const members: Members = { folder: 'store', known: ['eu', 'us'] };
  const { list, clients, settle } = world(members, (wish) =>
    gone && wish.folder !== undefined ? notFound() : undefined,
  );
  await settle();
  clients[0].tell('ready');
  let done = (): void => undefined;
  slow = new Promise((resolve) => {
    done = resolve;
  });
  list.change({ ...members });
  // The list ends meanwhile and is opened anew, and its folder was deleted.
  gone = true;
  clients[0].tell('failed');
  await settle();
  expect(list.getSnapshot().gone).toBe(true);
  gone = false;
  done();
  await settle();
  slow = undefined;
  expect(list.getSnapshot().gone).toBe(true);
});
