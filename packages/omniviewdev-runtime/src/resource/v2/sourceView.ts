import { resourcesOpenRequest } from '../../viewdata/open';
import { openView, type SourceViewClient } from '../../viewdata/store';
import type { HostSourceViewRequest } from './host';

/**
 * Opens the view of a resolved target, as a reader that holds one asks for it: the binding that the target says, the label of its records and the provider and authority it was resolved for. The main entry keeps it for the
 * old app, which resolves its own targets, and `useResources` opens its views through it; a panel that names what it reads reads it through `useBinding`, and both are views of the one binding store.
 */
export function openSourceView(pluginID: string, request: HostSourceViewRequest, signal?: AbortSignal): Promise<SourceViewClient> {
  const { target } = request;
  return openView({ request: resourcesOpenRequest(pluginID, request), pluginID, resourceType: target.type, connection: target.route?.connection }, signal);
}
