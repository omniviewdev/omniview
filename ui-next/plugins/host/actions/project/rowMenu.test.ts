import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { expect, it } from 'vitest';
import { createActionStore } from '../store';
import type { ActionTargetV1 } from '../types';
import { joinRowMenu, projectRowMenu } from './rowMenu';

const target = (index: number): ActionTargetV1 => ({
  pluginID: 'fixture', route: { connection: 'west' },
  reference: { address: { provider: 'fixture', authority: 'realm', type: 'fixture/item', scope: [], id: `item-${index}` }, incarnation: `birth-${index}` },
});

it('keeps a warm row menu projection below one frame at p95 for a 5,000-row list', async () => {
  let loads = 0;
  const descriptors = Array.from({ length: 30 }, (_, index): ActionDescriptor => ({
    id: `inspect-${index}`, label: `Inspect ${index}`, description: '', icon: '', scope: 'instance', streaming: false,
    effect: index >= 28 ? 'destructive' : 'read', group: index % 2 === 0 ? 'inspect' : 'maintenance', order: 30 - index,
    ...(index >= 28 ? { confirmation: { title: 'Remove item?', label: 'Remove' } } : {}),
  }));
  const store = createActionStore(async () => {
    loads += 1;
    return descriptors;
  });
  const targets = Array.from({ length: 5_000 }, (_, index) => target(index));
  const stop = store.retain(targets[0]);
  try {
    await Promise.resolve();
    const select = () => undefined;
    const open = (target: ActionTargetV1) => {
      const sections = projectRowMenu(store.items(target), select);
      return sections === undefined ? [] : joinRowMenu([], sections);
    };

    for (const target of targets.slice(0, 20)) {
      open(target);
    }

    const samples = Array.from({ length: 100 }, (_, index) => {
      const start = performance.now();
      const menu = open(targets[targets.length - 1 - index]);
      const elapsed = performance.now() - start;
      expect(menu.filter(item => item.kind === 'action')).toHaveLength(descriptors.length);
      return elapsed;
    }).sort((a, b) => a - b);
    expect(samples[Math.ceil(samples.length * 0.95) - 1]).toBeLessThan(16);
    expect(loads).toBe(1);
  } finally {
    stop();
    store.dispose();
  }
});
