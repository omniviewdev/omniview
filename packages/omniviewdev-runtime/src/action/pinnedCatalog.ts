import type { AccessRoute } from '../resource/v2/domain';
import { decodeHostActionCatalog, decodePinnedActionCatalog } from './catalogJSON';
import { invokeAction } from './service';
import type { ActionDescriptor } from './types';

const descriptorDigests = new WeakMap<ActionDescriptor, string>();

/** The native pin belongs to this observation, not to copies or to an action ID. */
export function actionDescriptorDigestOf(descriptor: ActionDescriptor): string | undefined {
  return descriptorDigests.get(descriptor);
}

/** The host's own entries, as `Service.ListHost` listed them: the list is the host's word, and the revision says which list it is. */
export type HostActionCatalog = {
  readonly revision: number;
  readonly actions: readonly ActionDescriptor[];
};

/**
 * The entries of the host's own catalog that a window may see (the hub's, and a family tool only if it opts into the palette). Host only: never export it from a shared module.
 * Every descriptor is kept as the host declared it and carries its native pin.
 */
export const GetHostActions = (): Promise<HostActionCatalog> =>
  invokeAction<string>('ListHost').then((encoded) => {
    const { revision, entries } = decodeHostActionCatalog(encoded);
    if (!Number.isSafeInteger(revision) || revision < 0 || !Array.isArray(entries)) {
      throw new TypeError('Invalid host action catalog.');
    }

    return {
      revision,
      actions: entries.map(({ descriptor, digest }) => {
        descriptorDigests.set(descriptor, digest);
        return descriptor;
      }),
    };
  });

/** An empty type discovers connection actions, or plugin actions if the route is also empty. */
export const GetActions = (pluginID: string, route: AccessRoute, type: string) =>
  invokeAction<string>('ListPinned', pluginID, route, type).then((encoded) =>
    decodePinnedActionCatalog(encoded).map(({ descriptor, digest }) => {
      descriptorDigests.set(descriptor, digest);
      return descriptor;
    }),
  );
