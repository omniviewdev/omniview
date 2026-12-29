import type { DeleteBatchResult } from '../../../../packages/omniviewdev-runtime/src/action/host';
import { describe, expect, it, vi } from 'vitest';
import { makeNotices } from '../../../shell/core/notices/testing';
import type { DeleteActionHost } from '../actions/project/delete';
import { createResourceDeletes } from './resourceDelete';

const runBuiltinDelete = vi.hoisted(() => vi.fn<() => Promise<unknown>>());
vi.mock(import('../actions/project/delete'), async (original) => ({
  ...(await original()),
  runBuiltinDelete: runBuiltinDelete as never,
}));

const error = {
  type: 'omniview:resource/forbidden',
  title: 'Access denied',
  status: 403,
  code: 'FORBIDDEN',
  detail: 'Widgets are protected by a policy.',
};
const OWNER = { id: 'acme' };
const target = (name: string) => ({
  name,
  kind: 'Widget',
  expectedRevision: '7',
  reference: {
    address: {
      provider: 'acme',
      authority: 'workshop',
      type: 'widget',
      scope: [{ dimension: 'bay', value: '2' }],
      id: name,
    },
    incarnation: `first-${name}`,
  },
});

/** Deletes alpha and beta, whose ends are these, and says what the window's notices say of it. */
async function deleted(
  statuses: ReadonlyArray<DeleteBatchResult['outcomes'][number]['status']>,
  isTold: boolean,
  state = 'failed',
  code = 'FORBIDDEN',
) {
  const { store } = makeNotices();
  const tellsEnd = vi.fn(async () => isTold);
  const targets = ['alpha', 'beta'].map(target);
  runBuiltinDelete.mockResolvedValueOnce({
    record: { id: 'delete-1', task: { state } },
    outcomes: targets.map((one, index) => ({
      target: one,
      status: statuses[index],
      ...(statuses[index] === 'accepted'
        ? { reference: one.reference }
        : { error: { ...error, code } }),
    })),
  });
  const refresh = vi.fn();
  const deletes = createResourceDeletes(
    store,
    { runner: { front: () => false } } as unknown as DeleteActionHost,
    tellsEnd,
  );
  const owner = OWNER as never;
  deletes.ask(
    {
      owner,
      connection: 'north',
      current: () => true,
      stillReady: () => true,
      watch: () => () => undefined,
      refresh,
    },
    targets,
  );
  await vi.waitFor(() => {
    expect(deletes.running(owner)?.size).toBe(0);
  });
  return {
    notices: store.getSnapshot().recent.map(({ title }) => title),
    asked: tellsEnd.mock.calls,
  };
}

describe('a delete that did not all go through', () => {
  it.each([
    [['failed', 'failed']],
    [['accepted', 'failed']],
    [['uncertain', 'accepted']],
    [['failed', 'skipped']],
    [['accepted', 'skipped']],
  ] as const)('is told by its run alone where the run is: %j', async (statuses) => {
    expect(await deleted(statuses, true)).toEqual({ notices: [], asked: [['delete-1']] });
  });

  it.each([
    [['failed', 'failed'], 'Couldn’t delete resources'],
    [['accepted', 'failed'], 'Deletion incomplete'],
    [['uncertain', 'accepted'], 'Deletion outcome unverified'],
  ] as const)('has its own notice where the run is not told: %j', async (statuses, title) => {
    expect((await deleted(statuses, false)).notices).toEqual([title]);
  });

  it.each([[['accepted', 'skipped']], [['skipped', 'skipped']]] as const)(
    'says nothing where a person stopped it: %j',
    async (statuses) => {
      expect((await deleted(statuses, false, 'cancelled', 'CANCELLED')).notices).toEqual([]);
    },
  );

  it('has its own notice where nothing was sent', async () => {
    expect(await deleted(['skipped', 'skipped'], true, 'cancelled', 'NOT_FOUND')).toEqual({
      notices: ['Couldn’t delete resources'],
      asked: [],
    });
  });
});
