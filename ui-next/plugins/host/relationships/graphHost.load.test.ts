import type { Cancellable } from '@omniviewdev/runtime/api';
import { expect, it, vi } from 'vitest';
import { pageGraphsOf, type PageGraphSource } from './graphHost';

// The code of a handle's reads comes with its first one, and may fail to come.

const failing = vi.hoisted(() => ({ loads: 1 }));
vi.mock('./graphReads', async (original) => {
  if (failing.loads > 0) {
    failing.loads -= 1;
    throw new Error('the chunk did not load');
  }

  return original();
});

it('loads the reads again after a load that failed', async () => {
  const catalog = vi.fn<PageGraphSource['reads']['catalog']>(
    () =>
      Object.assign(Promise.resolve({} as never), {
        cancel: () => undefined,
      }) as Cancellable<never>,
  );
  const graph = pageGraphsOf(
    {
      reads: { catalog } as unknown as PageGraphSource['reads'],
      authority: { resolve: vi.fn<PageGraphSource['authority']['resolve']>() },
    },
    () => ({ ok: true }),
  )('acme');
  const request = { target: { pluginID: 'acme', route: { connection: 'north' } } };

  await expect(graph.catalog(request)).rejects.toThrow();
  await graph.catalog(request);

  expect(catalog).toHaveBeenCalledOnce();
});
