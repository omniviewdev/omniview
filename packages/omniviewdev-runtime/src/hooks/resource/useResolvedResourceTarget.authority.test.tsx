// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import { createElement, type ReactNode } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { noteAdmittedAuthority } from '../../resource/v2/admittedAuthority';
import { useResolvedResourceTarget } from './useResolvedResourceTarget';

const host = vi.hoisted(() => ({ authority: 'one', resolved: 0 }));

vi.mock('../../resource/v2/client', () => ({
  ResolveTarget: async () => {
    host.resolved += 1;
    return {
      targetId: `target-${String(host.resolved)}`,
      catalogRevision: 'revision',
      target: {
        route: { connection: 'north' },
        provider: 'acme',
        type: 'Widget',
        representation: 'native',
        authority: host.authority,
      },
    };
  },
}));
vi.mock('../useResolvedPluginId', () => ({ useResolvedPluginId: () => 'acme' }));
vi.mock('../connection/useConnectionReadiness', () => ({
  useConnectionReadiness: () => ({ phase: 'connected' }),
}));
vi.mock('./useConnectionGeneration', () => ({ useConnectionGeneration: () => 1 }));
vi.mock('./useConnectionQueryGuard', () => ({
  useConnectionQueryGuard:
    () => async (_key: unknown, _signal: unknown, operation: () => Promise<unknown>) =>
      operation(),
}));
vi.mock('./useResourceCatalog', () => ({
  catalogQueryKey: () => ['catalog'],
  fenceCatalogRevision: () => {},
}));

afterEach(cleanup);

describe('a target resolved before the host admitted the route under another authority', () => {
  it('is resolved again, once, though nothing says that the connection changed', async () => {
    const client = new QueryClient();
    const view = renderHook(
      () =>
        useResolvedResourceTarget({ route: { connection: 'north' }, type: 'Widget', scope: [] }),
      {
        wrapper: ({ children }: { children: ReactNode }) =>
          createElement(QueryClientProvider, { client }, children),
      },
    );
    await waitFor(() => expect(view.result.current.data?.target.authority).toBe('one'));

    // A view of the same type was admitted under what the target names: nothing is asked again.
    act(() => noteAdmittedAuthority('acme', 'north', 'acme', 'Widget', 'one'));
    expect(host.resolved).toBe(1);

    host.authority = 'two';
    act(() => noteAdmittedAuthority('acme', 'north', 'acme', 'Widget', 'two'));
    await waitFor(() => expect(view.result.current.data?.target.authority).toBe('two'));
    expect(host.resolved).toBe(2);
  });
});
