// `omniview.ui.query.failure`: a query of the host's one QueryClient that failed for good (its retries spent). The key and the
// message never leave this function: the record is the error's class and a closed category of the key.

import { classifyBindingError, type Classified } from './bindingTracer';
import { ATTR, METRIC, type QueryCategory } from './registry';
import type { Recorder } from './types';

/** Host keys lead with their namespace: `['settings', kind, …]`, `['metric', …]`, `['resource', …]`, `['plugins']`. */
const HOST_NAMESPACES: Readonly<Record<string, QueryCategory>> = {
  plugins: 'plugin',
  plugin: 'plugin',
  settings: 'settings',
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
 * Plugin-scoped keys lead with the plugin id, then the namespace: `[pluginID, 'connection', …]`, `[pluginID, 'resource-v2', …]`
 * (packages/omniviewdev-runtime: useConnectionProfiles, resourceQueryKeys). `plugin` and `settings` are not among them: they
 * follow a host namespace (`['settings', 'plugin', id]`), never a plugin id.
 */
const PLUGIN_NAMESPACES: Readonly<Record<string, QueryCategory>> = {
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
 * A query key's closed category from its first two elements. A key whose second element is a plugin-scoped namespace is
 * plugin-scoped, and that namespace decides whatever its first element (the plugin id) spells: a plugin named `logs` does not
 * turn `['logs', 'connection', 'profiles']` into a logs query. Otherwise the first element is the host namespace. Anything
 * else is `other`.
 */
export function queryCategory(key: readonly unknown[] | undefined): QueryCategory {
  const [first, second] = key ?? [];
  if (typeof second === 'string' && Object.hasOwn(PLUGIN_NAMESPACES, second)) {
    return PLUGIN_NAMESPACES[second];
  }

  if (typeof first === 'string' && Object.hasOwn(HOST_NAMESPACES, first)) {
    return HOST_NAMESPACES[first];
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
