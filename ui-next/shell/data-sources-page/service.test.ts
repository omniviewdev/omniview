import { describe, expect, it, vi } from 'vitest';
import { datasourcesClient } from './service';

const host = vi.hoisted(() => ({ asked: [] as string[] }));
vi.mock('../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/service', () => ({
  ConnectionCatalog: async (request: string) => {
    host.asked.push(request);
    return { signals: [{ id: 'cpu.usage' }], failures: [] };
  },
  Catalog: async () => ({ signals: [], failures: [] }),
}));

describe('the signals of a connection', () => {
  it('are asked of the whole connection, not of the connection as one subject', async () => {
    expect(await datasourcesClient.signals({ plugin: 'beta', connection: 'b-1' })).toEqual([{ id: 'cpu.usage' }]);
    expect(host.asked).toEqual(['{"pluginId":"beta","connection":"b-1"}']);
  });
});
