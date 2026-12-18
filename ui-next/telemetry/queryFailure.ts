// `omniview.ui.query.failure`: a query of the host's one QueryClient that failed for good (its retries spent). The key and the
// message never leave this function: the record is the error's class and a closed category of the key.

import { classifyBindingError, type Classified } from './bindingTracer';
import { ATTR, METRIC, type QueryCategory } from './registry';
import type { Recorder } from './types';

/** Host keys lead with their prefix: `['settings', kind, …]`, `['metric', …]`, `['resource', …]`, `['plugins']`. */
const HOST_PREFIXES: Readonly<Record<string, QueryCategory>> = {
  plugins: 'plugin',
  plugin: 'plugin',
  settings: 'settings',
  connection: 'connection',
  connections: 'connection',
  metric: 'metric',
  metrics: 'metric',
  logs: 'logs',
  exec: 'exec',
  executions: 'exec', // useNativeExec: ['executions', pluginID, resourceKey, 'actions']
  networker: 'networker',
  resource: 'resource',
  'resource-v2': 'resource',
  resources: 'resource',
};

/**
 * Plugin-scoped keys lead with the plugin id, then the prefix: `[pluginID, 'connection', …]`, `[pluginID, 'resource-v2', …]`
 * (packages/omniviewdev-runtime: useConnectionProfiles, resourceQueryKeys). `plugin` and `settings` are not among them: they
 * follow a host prefix (`['settings', 'plugin', id]`), never a plugin id.
 */
const PLUGIN_SCOPED_PREFIXES: Readonly<Record<string, QueryCategory>> = {
  connection: 'connection',
  connections: 'connection',
  metric: 'metric',
  metrics: 'metric',
  logs: 'logs',
  exec: 'exec',
  networker: 'networker',
  resource: 'resource',
  'resource-v2': 'resource',
  resources: 'resource',
};

/**
 * A query key's closed category from its first two elements. A key whose second element is a plugin-scoped prefix is
 * plugin-scoped, and that prefix decides whatever its first element (the plugin id) spells: a plugin named `logs` does not
 * turn `['logs', 'connection', 'profiles']` into a logs query. Otherwise the first element is the host prefix. Anything
 * else is `other`.
 */
export function queryCategory(key: readonly unknown[] | undefined): QueryCategory {
  const [first, second] = key ?? [];
  if (typeof second === 'string' && Object.hasOwn(PLUGIN_SCOPED_PREFIXES, second)) {
    return PLUGIN_SCOPED_PREFIXES[second];
  }

  if (typeof first === 'string' && Object.hasOwn(HOST_PREFIXES, first)) {
    return HOST_PREFIXES[first];
  }

  return 'other';
}

export function recordQueryFailure(recorder: Recorder, error: unknown, key: readonly unknown[] | undefined, classify: (error: unknown) => Classified = classifyBindingError): void {
  try {
    recorder.count(METRIC.QUERY_FAILURE, 1, { [ATTR.ERROR_TYPE]: classify(error).errorType, [ATTR.QUERY_CATEGORY]: queryCategory(key) });
  } catch {
    /* telemetry must not turn one failure into two */
  }
}
