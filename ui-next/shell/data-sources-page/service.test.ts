import { describe, expect, it, vi } from 'vitest';
import { datasourcesClient } from './service';

const host = vi.hoisted(() => ({ asked: [] as string[] }));
vi.mock('@omniviewdev/runtime/api', () => ({
  PluginManager: {
    ListPlugins: async () => [
      {
        id: 'up',
        phase: 'Running',
        enabled: true,
        metadata: { name: 'Up', capabilities: ['signals'] },
      },
      // The host marks a plugin switched off before it stops it, and announces it in between.
      {
        id: 'leaving',
        phase: 'Running',
        enabled: false,
        metadata: { name: 'Leaving', capabilities: ['signals'] },
      },
      {
        id: 'asleep',
        phase: 'Installed',
        metadata: { name: 'Asleep', capabilities: ['signals', 'ui'] },
      },
      { id: 'other', phase: 'Installed', metadata: { name: 'Other', capabilities: ['ui'] } },
      { id: 'bare', phase: 'Installed', metadata: { name: 'Bare', capabilities: null } },
    ],
  },
}));
vi.mock(
  '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/service',
  () => ({
    ConnectionCatalog: async (request: string) => {
      host.asked.push(request);
      return { signals: [{ id: 'cpu.usage' }], failures: [] };
    },
    Catalog: async () => ({ signals: [], failures: [] }),
    TrySource: async (request: string) => {
      host.asked.push(request);
      return { ok: true, issues: [] };
    },
    SetUpSource: async (request: string) => {
      host.asked.push(request);
      return null;
    },
    TestDatasource: async (request: string) => {
      host.asked.push(request);
      return { ok: true, issues: [] };
    },
    SaveDatasource: async (request: string) => {
      host.asked.push(request);
      return null;
    },
    AddBinding: async (request: string) => {
      host.asked.push(request);
    },
  }),
);

describe('the plugins that serve signals and do not run', () => {
  it('are named', async () => {
    expect(await datasourcesClient.notRunning()).toEqual([
      { plugin: 'leaving', name: 'Leaving' },
      { plugin: 'asleep', name: 'Asleep' },
    ]);
  });
});

describe('the signals of a connection', () => {
  it('are asked of the whole connection, not of the connection as one subject', async () => {
    expect(await datasourcesClient.catalogue({ plugin: 'beta', connection: 'b-1' })).toEqual({
      signals: [{ id: 'cpu.usage' }],
      fills: [],
      failures: [],
    });
    expect(host.asked).toEqual(['{"pluginId":"beta","connection":"b-1"}']);
  });
});

describe('a press on the page\u2019s own form', () => {
  it('is said as one, and what a chart shares from elsewhere is not', async () => {
    const target = { plugin: 'alpha', connection: 'default' };
    const about = { plugin: 'beta', connection: 'b-1' };
    const datasource = { id: '', name: 'n', type: '', credentialSlot: '', settings: [] };
    host.asked.length = 0;

    await datasourcesClient.trySource(target, datasource, null);
    await datasourcesClient.setUp(target, datasource, null, []);
    await datasourcesClient.test(target, datasource);
    await datasourcesClient.save(target, datasource);
    await datasourcesClient.addBinding(about, target, 'ds-1', undefined, true);
    await datasourcesClient.addBinding(about, target, 'ds-1');

    expect(host.asked.map((request) => (JSON.parse(request) as { front?: boolean }).front)).toEqual(
      [true, true, true, true, true, undefined],
    );
  });
});
