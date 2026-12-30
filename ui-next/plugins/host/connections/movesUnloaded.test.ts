import { describe, expect, it, vi } from 'vitest';
import type { ConnectionsApi, StateRecord } from './api';
import { unusedVerbs } from '../home/homeTesting';
import { createConnectionsStore } from './store';

// What a window does about a moved connection is loaded at the first move; a window that cannot load it must not go on with the pages of the old cluster.

vi.mock('./moves', () => {
  throw new Error('the chunk did not load');
});

describe('a window that cannot load what it does about a moved connection', () => {
  it('takes the pages of the connection away, also after a start of it, and leaves the others as they are', async () => {
    let records: StateRecord[] = [
      { connection: { id: 'north', name: 'North' }, readiness: 'CONNECTED' },
      { connection: { id: 'south', name: 'South' }, readiness: 'CONNECTED' },
    ];
    const api: ConnectionsApi = { ...unusedVerbs, states: async () => ({ acme: records }), start: async () => ({ status: 'CONNECTED' }), onStatus: () => () => undefined, onSync: () => () => undefined };
    const store = createConnectionsStore(api);
    await store.refresh();

    // Another window answered the move: the host would start it.
    records = [{ ...records[0], moveID: 'move-1' }, records[1]];
    await store.changed();

    const [north, south] = store.getSnapshot().connections;
    expect([north?.held, north?.state]).toEqual([true, 'disconnected']);
    expect([south?.held, south?.state]).toEqual([undefined, 'connected']);
    // Whether the host still waits is the host's to say; the pages stay away either way.
    await store.connect('acme', 'north');
    expect(store.getSnapshot().connections[0]?.held).toBe(true);
  });
});
