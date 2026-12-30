import { describe, test } from 'vitest';
import { allGroupIds, filterTree, flatten, type TreeLike, type TreeRow } from './tree';

// pnpm bench packages/kit/src/tree/tree.bench.ts --run
// 10,000 nodes: 100 groups of 99 children, every group open. Budget: `flatten` at most 8 ms per pass.
const nodes: readonly TreeLike[] = Array.from({ length: 100 }, (_, group): TreeLike => ({
  id: `g${group}`,
  children: Array.from({ length: 99 }, (_, leaf): TreeLike => ({ id: `g${group}-${leaf}` })),
}));
const open = allGroupIds(nodes);
const reused: TreeRow[] = [];

describe('tree over 10,000 nodes', () => {
  test('flatten, new array', async ({ bench }) => {
    await bench('flatten, new array', () => {
      flatten(nodes, open);
    }).run();
  });

  test('flatten, reused array', async ({ bench }) => {
    await bench('flatten, reused array', () => {
      flatten(nodes, open, reused);
    }).run();
  });

  test('filterTree, 1% hits', async ({ bench }) => {
    await bench('filterTree, 1% hits', () => {
      filterTree(nodes, (node) => node.id.endsWith('7'));
    }).run();
  });
});
