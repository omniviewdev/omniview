import type { Catalog as ResourceCatalog } from '@omniviewdev/runtime/models';
import { describe, expect, it, vi } from 'vitest';
import { cancellable } from './core/lane';
import { createKindsPort } from './kinds';

// The names of the kinds over a plugin whose catalog is invented.

const CATALOG = {
  provider: 'acme',
  revision: 'r1',
  coverage: { kind: 'complete', paths: [] },
  types: [
    { type: 'widgets', displayName: 'Widget' },
    { type: 'bare', displayName: '' },
  ],
} as unknown as ResourceCatalog;

describe('the names of the kinds', () => {
  it('are the types the plugin’s catalog names, by the name it gives them, and the type’s own token when it gives none', async () => {
    const catalog = vi.fn(() => cancellable(Promise.resolve(CATALOG), () => undefined));
    const { names } = await createKindsPort({ catalog })('acme', 'north');

    expect([...names]).toEqual([
      ['widgets', 'Widget'],
      ['bare', 'bare'],
    ]);
    expect(catalog).toHaveBeenCalledWith('acme', { connection: 'north' });
  });

  it('come with the provider that serves them, which the address of a resource names', async () => {
    const { provider } = await createKindsPort({
      catalog: () => cancellable(Promise.resolve(CATALOG), () => undefined),
    })('acme', 'north');

    expect(provider).toBe('acme');
  });

  it('end the call in flight when the read is cancelled', () => {
    const cancelled = vi.fn();
    const read = createKindsPort({
      catalog: () => cancellable(new Promise<ResourceCatalog>(() => undefined), cancelled),
    })('acme', 'north');
    read.cancel();

    expect(cancelled).toHaveBeenCalledTimes(1);
  });
});
