import { describe, expect, it } from 'vitest';
import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { runTitle, type TitledRun } from './runTitle';
import { createActionStore, type ActionStore } from './store';
import { HOST_DELETE_ENTRY, type ActionTargetV1 } from './types';

const PLUGIN = 'example';
const target: ActionTargetV1 = {
  pluginID: PLUGIN,
  route: { connection: 'a' },
  reference: {
    address: { provider: PLUGIN, authority: 'one', type: 'widget', scope: [], id: 'one' },
  },
};

function descriptor(
  id: string,
  label: string,
  patch: Partial<ActionDescriptor> = {},
): ActionDescriptor {
  return {
    id,
    label,
    description: '',
    icon: '',
    scope: 'instance',
    streaming: false,
    effect: 'write',
    ...patch,
  };
}

const run = (actionID: string, role: TitledRun['role'] = 'target'): TitledRun => ({
  actionID,
  role,
});

function storeOf(
  load: () => Promise<readonly ActionDescriptor[]>,
  hostList?: readonly ActionDescriptor[],
) {
  return createActionStore(
    load,
    undefined,
    hostList === undefined ? undefined : async () => ({ revision: 1, actions: hostList }),
  );
}

/** The store observes a read two turns after it is answered. */
async function settled(): Promise<void> {
  await Promise.resolve();
  await Promise.resolve();
}

describe('the title of a run', () => {
  const title = (store: ActionStore, titled: TitledRun) =>
    runTitle(store, PLUGIN, 'a', 'widget', titled);

  it("is the label of the type's catalog, a hidden, page or agents' action included", async () => {
    const store = storeOf(async () => [
      descriptor('scale', 'Scale'),
      descriptor('tidy', 'Tidy', { hidden: true }),
      descriptor('restart', 'Restart', { presentation: { agentOnly: true } }),
      descriptor('open', 'Open', { effect: 'open-ui' }),
    ]);
    store.retain(target);
    await settled();

    expect(title(store, run('scale'))).toEqual({ title: 'Scale' });
    expect(title(store, run('tidy'))).toEqual({ title: 'Tidy' });
    expect(title(store, run('restart'))).toEqual({ title: 'Restart' });
    expect(title(store, run('open'))).toEqual({ title: 'Open' });
  });

  it('is removed only where the catalog was read and lacks the id', async () => {
    const store = storeOf(async () => [descriptor('scale', 'Scale')]);
    store.retain(target);
    await settled();

    expect(title(store, run('drain'))).toEqual({ removed: true });
    // A run that touched the resource may name an action of another type, so a catalog that lacks it proves nothing.
    expect(title(store, run('drain', 'affected'))).toBeUndefined();
    expect(title(store, run('scale', 'affected'))).toBeUndefined();
    expect(title(store, run('drain', ''))).toBeUndefined();
  });

  it('is unknown while the catalog is unread, and where its read failed', async () => {
    const unread = storeOf(async () => new Promise<never>(() => undefined));
    expect(title(unread, run('scale'))).toBeUndefined();
    unread.retain(target);
    expect(title(unread, run('scale'))).toBeUndefined();

    const failed = storeOf(async () => {
      throw new Error('unreachable');
    });
    failed.retain(target);
    await settled();
    expect(title(failed, run('scale'))).toBeUndefined();
  });

  it('is none for a blank label, so that the id is shown, and is bounded', async () => {
    const store = storeOf(
      async () => [
        descriptor('blank', ' \n '),
        descriptor('long', 'é'.repeat(5000)),
        descriptor('wide', '𝒜'.repeat(5000)),
      ],
      [descriptor(HOST_DELETE_ENTRY, '')],
    );
    store.retain(target);
    store.readHost();
    await settled();

    expect(title(store, run('blank'))).toBeUndefined();
    expect(title(store, run(HOST_DELETE_ENTRY))).toBeUndefined();
    expect(title(store, run('long'))).toEqual({ title: `${'é'.repeat(200)}…` });
    expect(title(store, run('wide'))).toEqual({ title: `${'𝒜'.repeat(200)}…` });
  });

  it("of a host action is the host entry's, removed only from a host list that was read", async () => {
    const store = storeOf(async () => [], [descriptor(HOST_DELETE_ENTRY, 'Delete')]);
    expect(title(store, run(HOST_DELETE_ENTRY, 'affected'))).toBeUndefined();
    store.readHost();
    await settled();

    expect(title(store, run(HOST_DELETE_ENTRY, 'affected'))).toEqual({ title: 'Delete' });
    expect(title(store, run('omniview/resource.gone.v1'))).toEqual({ removed: true });
  });
});
