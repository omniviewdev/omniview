import type { AccessRoute } from '../resource/v2/domain';
import { decodePinnedActionCatalog } from './catalogJSON';
import { invokeAction } from './service';
import type { ActionDescriptor } from './types';

const descriptorDigests = new WeakMap<ActionDescriptor, string>();

/** The native pin belongs to this observation, not to copies or to an action ID. */
export function actionDescriptorDigestOf(descriptor: ActionDescriptor): string | undefined {
  return descriptorDigests.get(descriptor);
}

/** An empty type discovers connection actions, or plugin actions if the route is also empty. */
export const GetActions = (pluginID: string, route: AccessRoute, type: string) =>
  invokeAction<string>('ListPinned', pluginID, route, type).then(encoded =>
    decodePinnedActionCatalog(encoded).map(({ descriptor, digest }) => {
      descriptorDigests.set(descriptor, digest);
      return descriptor;
    }));
