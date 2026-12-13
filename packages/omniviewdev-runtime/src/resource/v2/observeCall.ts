import type { CancellablePromise } from '@wailsio/runtime';
import type { FrontendSpanAttributes } from '../../telemetry/frontendSpanSchema';
import { observeFrontendOperation } from '../../telemetry/frontendSpans';

export function observeResourceCall<T>(
  operation: 'get' | 'enumerate' | 'native_query' | 'mutate' | 'action' | 'stream_action',
  pluginID: string,
  call: CancellablePromise<T>,
  resourceType?: string,
): CancellablePromise<T> {
  const attrs: FrontendSpanAttributes = { operation, plugin_id: pluginID };
  if (resourceType) attrs.resource_type = resourceType;
  return observeFrontendOperation('frontend.resource.call', attrs, call);
}
