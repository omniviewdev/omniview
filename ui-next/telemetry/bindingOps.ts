// The binding allow-list: every Wails method in bindingNames.gen.ts, placed in an `omniview.op.domain` by its service.
// A method id missing from the table (bindings regenerated, table not) is `other`/`other`, so nothing unbounded reaches a label.
// `omniview.op.name` on a `binding.call` span is the table's `<Service>.<Method>`: a closed set, since only these names exist.
//
// Service names are those genBindingNames.ts gives: the api.ts export name, or `_<go package>_<file>` for a module that api.ts
// reaches only through a hand-written wrapper. A service not listed here is `other`; bindingOps.test.ts fails when a listed
// service no longer exists, so a renamed Go service is noticed rather than silently becoming `other`.

import type { BindingAllowList, BindingOp } from './bindingTracer';
import { BINDING_NAMES } from './bindingNames.gen';
import type { OpDomain } from './registry';

export const SERVICE_DOMAINS: Readonly<Record<string, OpDomain>> = Object.freeze({
  _resource_servicewrapper: 'resource',
  _resource_observedresourcesearch: 'resource',
  _resource_estateinventorybinding: 'resource',
  _derived_resourcevisuals: 'resource',
  _viewdata_service: 'resource',
  _resource_graphqueryservice: 'graph',
  _resource_graphhistoryadminservice: 'graph',
  _exec_servicewrapper: 'exec',
  _logs_servicewrapper: 'logs',
  _logsv2_servicewrapper: 'logs',
  _metric_servicewrapper: 'metric',
  _networker_servicewrapper: 'networker',
  _actions_service: 'action',
  _plugin_credentialservice: 'credential',
  PluginManager: 'plugin',
  DevServerManager: 'plugin',
  _pluginlog_servicewrapper: 'plugin',
  _data_servicewrapper: 'plugin',
  ExtensionDiagnosticsClient: 'plugin',
  _plugin_registryservice: 'plugin',
  _devtools_servicewrapper: 'plugin',
  SettingsService: 'settings',
  WindowClient: 'ui',
  _uiinspection_service: 'ui',
  _plugin_themeservice: 'ui',
  _activity_frontendservice: 'ui',
  _views_service: 'plugin',
});

export function buildAllowList(names: Readonly<Record<number, string>>): BindingAllowList {
  const allow: Record<string, BindingOp> = {};
  for (const qualified of Object.values(names)) {
    const dot = qualified.indexOf('.');
    if (dot <= 0) {
      continue;
    }

    const service = qualified.slice(0, dot);
    const domain = Object.hasOwn(SERVICE_DOMAINS, service) ? SERVICE_DOMAINS[service] : 'other';
    allow[qualified] = Object.freeze({ domain, name: qualified });
  }

  return Object.freeze(allow);
}

export const BINDING_ALLOW_LIST: BindingAllowList = buildAllowList(BINDING_NAMES);
