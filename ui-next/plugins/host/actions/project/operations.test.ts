import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it, vi } from 'vitest';
import type { ActivityRecordLike } from '../../../../shell/panel/activity';
import { task } from '../../../../shell/panel/operations/testing';
import type { ActionItemV1 } from '../types';
import { createOperationRetry, projectOperationRetry } from './operations';

const catalogDigests = vi.hoisted(() => new WeakMap<ActionDescriptor, string>());
vi.mock('../../../../../packages/omniviewdev-runtime/src/action/host', () => ({
  actionDescriptorDigestOf: (descriptor: ActionDescriptor) => catalogDigests.get(descriptor),
}));

const route = { connection: 'c-1' };
const reference = {
  address: {
    provider: 'provider',
    authority: 'authority',
    type: 'widgets',
    id: 'a',
    scope: [{ dimension: 'zone', value: 'north' }],
  },
  incarnation: 'original',
};
const action = {
  id: 'sync',
  label: 'Sync',
  scope: 'instance',
  effect: 'write',
  streaming: false,
  digest: 'pinned',
} as const;
const attempt: ActivityRecordLike = {
  ...task('second-attempt', {
    state: 'failed',
    source: { pluginID: 'alpha', connectionID: 'c-1', resource: { route, reference } },
  }),
  actor: { kind: 'you' },
  action,
  retryRootId: 'root',
  attempt: 2,
  retryEligible: true,
};
const item: ActionItemV1 = {
  ref: { action: 'sync', target: { pluginID: 'alpha', route, reference } },
  descriptor: {
    id: 'sync',
    label: 'Sync',
    scope: 'instance',
    effect: 'write',
    streaming: false,
    icon: 'refresh',
    description: '',
  },
};
catalogDigests.set(item.descriptor, action.digest);

function atTarget(target: ActionItemV1['ref']['target']): ActionItemV1 {
  return { ...item, ref: { ...item.ref, target } };
}

describe('retry projection', () => {
  it('requires a live available action for the exact route and incarnation, not a recreated object or another provider', () => {
    const { target } = item.ref;
    const candidates = [
      atTarget({ ...target, reference: { ...reference, incarnation: 'replacement' } }),
      atTarget({ ...target, route: { connection: 'different' } }),
      atTarget({
        ...target,
        reference: { ...reference, address: { ...reference.address, authority: 'different' } },
      }),
      atTarget({ ...target, pluginID: 'beta' }),
      { ...item, disabledReason: 'Resource data unavailable' },
      { ...item, descriptor: { ...item.descriptor, effect: 'destructive' as const } },
      { ...item, descriptor: { ...item.descriptor, label: 'A different action' } },
    ];
    expect(projectOperationRetry(candidates, attempt)).toBeUndefined();
    expect(projectOperationRetry([...candidates, item], attempt)).toBe(item);
    expect(
      projectOperationRetry([item], {
        ...attempt,
        task: { state: 'unknown', cancellation: 'unsupported' },
      }),
    ).toBeUndefined();
    expect(
      projectOperationRetry([item], { ...attempt, actor: { kind: 'agent', sessionLabel: 'A' } }),
    ).toBeUndefined();
  });

  it('offers no Retry after the descriptor schema changes under the same action name', () => {
    const descriptor: ActionItemV1['descriptor'] = {
      ...item.descriptor,
      paramsSchema: {
        type: 'object',
        required: ['mode'],
        properties: { mode: { type: 'string' } },
      },
    };
    catalogDigests.set(descriptor, 'changed-descriptor');
    expect(projectOperationRetry([{ ...item, descriptor }], attempt)).toBeUndefined();
    expect(
      projectOperationRetry([{ ...item, descriptor: { ...item.descriptor } }], attempt),
    ).toBeUndefined();
  });

  it('keeps a type query exact rather than retrying against a widened or different scope', () => {
    const typeTarget = {
      provider: 'provider',
      authority: 'authority',
      type: 'widgets',
      scope: [{ dimension: 'zone', match: 'oneOf' as const, values: ['north'] }],
    };
    const saved = {
      ...attempt,
      action: { ...action, scope: 'type' as const },
      source: { pluginID: 'alpha', connectionID: 'c-1' },
      typeTarget,
    };
    const live: ActionItemV1 = {
      ref: { action: 'sync', target: { pluginID: 'alpha', route, typeTarget } },
      descriptor: { ...item.descriptor, scope: 'type' },
    };
    catalogDigests.set(live.descriptor, saved.action.digest);
    const widened: ActionItemV1 = {
      ...live,
      ref: {
        ...live.ref,
        target: {
          ...live.ref.target,
          typeTarget: { ...typeTarget, scope: [{ dimension: 'zone', match: 'any' }] },
        },
      },
    };
    expect(projectOperationRetry([widened], saved)).toBeUndefined();
    expect(projectOperationRetry([widened, live], saved)).toBe(live);
  });

  it.each([
    {
      name: 'duplicate values',
      values: ['north', 'north'],
      savedValues: ['north'],
      dimension: 'zone',
      matches: true,
    },
    {
      name: 'a missing distinct value',
      values: ['north', 'south'],
      savedValues: ['north', 'north'],
      dimension: 'zone',
      matches: false,
    },
    {
      name: 'an extra distinct value',
      values: ['north', 'north'],
      savedValues: ['north', 'south'],
      dimension: 'zone',
      matches: false,
    },
    {
      name: 'reordered duplicate values',
      values: ['south', 'north', 'south'],
      savedValues: ['north', 'north', 'south'],
      dimension: 'zone',
      matches: true,
    },
    {
      name: 'a different dimension',
      values: ['north'],
      savedValues: ['north'],
      dimension: 'region',
      matches: false,
    },
  ])(
    'matches retry scopes by distinct values per dimension: $name',
    ({ values, savedValues, dimension, matches }) => {
      const typeTarget = {
        provider: 'provider',
        authority: 'authority',
        type: 'widgets',
        scope: [{ dimension: 'zone', match: 'oneOf' as const, values: savedValues }],
      };
      const saved = {
        ...attempt,
        action: { ...action, scope: 'type' as const },
        source: { pluginID: 'alpha', connectionID: 'c-1' },
        typeTarget,
      };
      const live: ActionItemV1 = {
        ref: {
          action: 'sync',
          target: {
            pluginID: 'alpha',
            route,
            typeTarget: { ...typeTarget, scope: [{ dimension, match: 'oneOf', values }] },
          },
        },
        descriptor: { ...item.descriptor, scope: 'type' },
      };
      catalogDigests.set(live.descriptor, saved.action.digest);

      expect(projectOperationRetry([live], saved)).toBe(matches ? live : undefined);
    },
  );

  it('reads the foreground actions once for Retry controls until their catalog changes', () => {
    let revision = 0;
    const active = vi.fn<() => readonly ActionItemV1[]>().mockReturnValue([item]);
    const retry = createOperationRetry({
      active,
      snapshot: () => revision,
      gone: () => false,
      pin: () => () => true,
      current: (candidate) => candidate === item && revision === 0,
      subscribe: () => () => undefined,
      runner: { runAction: vi.fn() },
    });
    const independent = { ...attempt, id: 'independent-attempt', retryRootId: 'other-root' };
    expect(retry.available(attempt)).toBe(true);
    expect(retry.available(independent)).toBe(true);
    expect(retry.available({ ...attempt, retryEligible: false })).toBe(false);
    expect(active).toHaveBeenCalledOnce();

    revision += 1;
    active.mockReturnValue([]);
    expect(retry.available(attempt)).toBe(false);
    expect(retry.available(independent)).toBe(false);
    expect(active).toHaveBeenCalledTimes(2);
  });

  it('hands the runner only the current action, attempt ID, and a guard for the fresh input flow', async () => {
    let currentItem: ActionItemV1 | undefined = item;
    let sameAttempt = true;
    const runAction = vi.fn<Parameters<typeof createOperationRetry>[0]['runner']['runAction']>(
      async () => undefined,
    );
    const retry = createOperationRetry({
      active: () => (currentItem ? [currentItem] : []),
      current: (candidate) => candidate === currentItem,
      gone: () => false,
      pin: () => () => true,
      subscribe: () => () => undefined,
      snapshot: () => 0,
      runner: { runAction },
    });
    expect(retry.available(attempt)).toBe(true);
    await retry.run(
      attempt,
      () => sameAttempt,
      () => () => undefined,
    );
    expect(runAction).toHaveBeenCalledExactlyOnceWith(item, {
      retryOf: 'second-attempt',
      retryCurrent: expect.any(Function),
      current: expect.any(Function),
      follow: expect.any(Function),
      watch: expect.any(Function),
    });
    const options = runAction.mock.calls[0][1];
    expect(options?.retryCurrent?.()).toBe(true);
    expect(options?.follow?.()).toBe(item);
    // Native admission supersedes the original before consent can answer.
    sameAttempt = false;
    expect(options?.retryCurrent?.()).toBe(false);
    expect(options?.follow?.()).toBe(item);
    currentItem = undefined;
    expect(options?.follow?.()).toBeUndefined();
    await retry.run(
      attempt,
      () => true,
      () => () => undefined,
    );
    expect(runAction).toHaveBeenCalledTimes(1);
  });
});
