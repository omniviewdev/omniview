// `omniview.ui.query.failure`: a query of the host's one QueryClient that failed for good (its retries spent). The key and the
// message never leave this function: the record is the error's class and a closed category of the key.

import { classifyBindingError, type Classified } from './bindingTracer';
import { ATTR, METRIC, type QueryCategory } from './registry';
import type { Recorder } from './types';

const SEGMENT_CATEGORIES: Readonly<Record<string, QueryCategory>> = {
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
 * A query key's closed category from its first two elements: a plugin-scoped key leads with the plugin id, so the second decides.
 * Anything else is `other`.
 */
export function queryCategory(key: readonly unknown[] | undefined): QueryCategory {
  const [first, second] = key ?? [];
  for (const segment of [first, second]) {
    if (typeof segment === 'string' && Object.hasOwn(SEGMENT_CATEGORIES, segment)) {
      return SEGMENT_CATEGORIES[segment];
    }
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
