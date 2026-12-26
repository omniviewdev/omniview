import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import type { DetailPageDefinition } from '@omniviewdev/runtime/ui/pages/v1';
import { DetailPage } from '../../page';
import { createConnectionsStore, type ConnectionsApi, type HostConnections } from './connections';
import type { StateRecord } from './connections/api';
import { HeldPage } from './HeldPage';
import { unusedVerbs } from './homeTesting';

afterEach(cleanup);

const definition: DetailPageDefinition = { kind: 'Widget', tile: { icon: 'box' }, identity: { name: 'name' }, tabs: [{ id: 'overview', label: 'Overview' }] };

// Asking again with a login that was refused does nothing. The page of the plugin still says Retry, and the host knows better.
it('offers the sign-in in the place of Retry while the login of the connection is refused', async () => {
  let record: Omit<StateRecord, 'connection'> = { readiness: 'FAILED', readinessError: { type: 'omniview:resource/unauthorized', title: 'Authentication required', status: 401, detail: 'The connection needs you to sign in.', code: 'UNAUTHORIZED' } };
  let answer = (): void => undefined;
  const asked = new Promise<void>((resolve) => {
    answer = resolve;
  });
  const start = vi.fn(async () => {
    await asked;
    record = { readiness: 'CONNECTED' };
    return { status: 'CONNECTED' };
  });
  const api: ConnectionsApi = { ...unusedVerbs, states: async () => ({ acme: [{ connection: { id: 'north', name: 'North' }, ...record }] }), start, onStatus: () => () => undefined, onSync: () => () => undefined };
  const store = createConnectionsStore(api);
  await store.refresh();
  const retry = vi.fn();
  render(
    <HeldPage connections={{ store } as HostConnections} plugin="acme" connection="north" header={{} as never}>
      <DetailPage definition={definition} params={{ name: 'lathe-4' }} source={{ state: { kind: 'failed', message: 'The connection needs you to sign in.', retry }, view: undefined, refreshing: false, refresh: async () => undefined }} />
    </HeldPage>,
  );
  expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }));
  });
  expect(start).toHaveBeenCalledExactlyOnceWith('acme', 'north');
  // The host can ask before it ends what runs, and a login takes its time.
  expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
  expect(screen.getByRole('button', { name: 'Sign in' })).toBeInTheDocument();
  await act(async () => {
    answer();
    await store.refresh();
  });
  expect(retry).not.toHaveBeenCalled();
  expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument();
});
