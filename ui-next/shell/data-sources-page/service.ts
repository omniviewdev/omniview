import * as SignalService from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/signals/desktop/service';
import type { Datasource, DatasourcesClient, Target } from './types';

// The datasource calls of the signals service as the page uses them. Plugin code runs in this realm and imports `@omniviewdev/runtime`, so a binding exported from there is one every plugin can call: these calls are not exported from it, and are imported
// from here alone, as the host's other private bindings are. That keeps them out of the shared modules; it is NOT an access check. The host asks a person before it saves, deletes or tests.

const request = (target: Target, more?: Readonly<Record<string, unknown>>): string => JSON.stringify({ pluginId: target.plugin, connection: target.connection, ...more });

export const datasourcesClient: DatasourcesClient = {
  providers: async () => (await SignalService.Providers())?.providers ?? [],
  settings: async (target) => await SignalService.Settings(request(target)) ?? { fields: [], credentialSlots: [] },
  list: async (target) => await SignalService.ListDatasources(request(target)) ?? { datasources: [], droppedValues: 0 },
  save: async (target, datasource: Datasource) => {
    await SignalService.SaveDatasource(request(target, { datasource }));
  },
  remove: async (target, id) => {
    await SignalService.DeleteDatasource(request(target, { id }));
  },
  test: async (target, datasource) => await SignalService.TestDatasource(request(target, { datasource })) ?? { ok: false, issues: [] },
};
