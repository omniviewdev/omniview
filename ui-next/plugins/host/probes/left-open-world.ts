import { createLeftOpen, type LeftOpenDeps } from '../../../shell/activity/leftopen/model';
import { type LeftOpen } from '../../../shell/activity/leftopen/types';
import type { LeftOpenEntry } from '../../../shell/activity/leftopen/types';

// What was left open, as the Home fixture shows it with `?left=1`: invented entries, their opposites offered by a fake of the window's actions.

const entry = (
  id: string,
  state: LeftOpenEntry['state'],
  verb: readonly [string, string],
  name: string,
  connection: string,
  space: string,
  hoursAgo: number,
): LeftOpenEntry => ({
  id,
  state,
  since: new Date(Date.now() - 72 * 3_600_000).toISOString(),
  at: new Date(Date.now() - hoursAgo * 3_600_000).toISOString(),
  who: { kind: 'person', label: 'You' },
  plugin: 'acme',
  connection: { id: connection, name: connection },
  action: { id: 'hold', label: verb[0] },
  reverse: { id: 'release', label: verb[1] },
  object: {
    type: 'tasks',
    scope: space === '' ? [] : [{ dimension: 'space', value: space }],
    name,
  },
  runId: id,
  target:
    state === 'open'
      ? {
          reference: {
            address: { provider: 'acme', authority: 'a', type: 'tasks', id: name, scope: [] },
          },
          route: { connection },
        }
      : undefined,
});

export function leftOpenWorld(): LeftOpen {
  const entries = [
    entry('a', 'open', ['Suspend', 'Resume'], 'nightly-report', 'prod-eu', 'shop', 49),
    entry('b', 'open', ['Pause', 'Resume'], 'checkout', 'prod-eu', 'shop', 5),
    entry('c', 'not_read', ['Cordon', 'Uncordon'], 'node-7', 'staging', '', 80),
    entry(
      'd',
      'not_known',
      ['Stop', 'Start'],
      'billing-worker-with-a-long-name',
      'staging',
      'payments',
      30,
    ),
    entry('e', 'open', ['Disable', 'Enable'], 'deploy.yml', 'acme/website', '', 3),
    entry('f', 'open', ['Suspend', 'Resume'], 'cleanup', 'prod-eu', 'ops', 1),
  ];
  const item = { descriptor: { id: 'release' } };
  const actions = {
    store: {
      items: () => [item],
      current: () => true,
      retain: () => () => undefined,
      subscribe: () => () => undefined,
    },
    runner: {},
    connectionReady: () => true,
    subscribe: () => () => undefined,
  };
  return createLeftOpen({
    api: {
      list: async () => ({ entries, dropped: 0, unsaved: false }),
      dismiss: async () => undefined,
      subscribe: () => () => undefined,
    },
    actions: actions as unknown as LeftOpenDeps['actions'],
    fail: () => undefined,
  });
}
