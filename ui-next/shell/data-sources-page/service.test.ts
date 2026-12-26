import { describe, expect, it, vi } from 'vitest';
import { datasourcesClient } from './service';

const host = vi.hoisted(() => ({ asked: [] as string[] }));
vi.mock('@omniviewdev/runtime/api', () => ({
  PluginManager: {
    ListPlugins: async () => [
      { id: 'up', phase: 'Running', metadata: { name: 'Up', capabilities: ['signals'] } },
      { id: 'asleep', phase: 'Installed', metadata: { name: 'Asleep', capabilities: ['signals', 'ui'] } },
      { id: 'other', phase: 'Installed', metadata: { name: 'Other', capabilities: ['ui'] } },
      { id: 'bare', phase: 'Installed', metadata: { name: 'Bare', capabilities: null } },
    ],
  },
}));
vi.mock('../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/service', () => ({
  ConnectionCatalog: async (request: string) => {
    host.asked.push(request);
    return { signals: [{ id: 'cpu.usage' }], failures: [] };
  },
  Catalog: async () => ({ signals: [], failures: [] }),
}));

describe('the plugins that serve signals and do not run', () => {
  it('are named', async () => {
    expect(await datasourcesClient.notRunning()).toEqual([{ plugin: 'asleep', name: 'Asleep' }]);
  });
});

describe('the signals of a connection', () => {
  it('are asked of the whole connection, not of the connection as one subject', async () => {
    expect(await datasourcesClient.catalogue({ plugin: 'beta', connection: 'b-1' })).toEqual({ signals: [{ id: 'cpu.usage' }], fills: [], failures: [] });
    expect(host.asked).toEqual(['{"pluginId":"beta","connection":"b-1"}']);
  });
});
