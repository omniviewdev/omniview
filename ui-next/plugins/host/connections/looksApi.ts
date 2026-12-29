import { PutPicture } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/derived/resourcevisuals';
// The bindings of the look are the host's own, not exported from the runtime that plugins import: they are imported by their path, as the visual engine's are (`shell/settings/visualService.ts`).
import {
  GetConnectionLook,
  OfferConnectionTone,
  SetConnectionIdentity,
} from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper';
import type { ConnectionLooksApi, ConnectionLookState } from '../../../shell/connections/contracts';

/** The runtime's own calls. Needs the Wails runtime, so nothing tests it: the editor's tests use a fake. */
export const productionLooks: ConnectionLooksApi = {
  read: async (plugin, key, name) =>
    (await GetConnectionLook(plugin, key, name)) as unknown as ConnectionLookState,
  save: async (plugin, key, change) =>
    (await SetConnectionIdentity(
      plugin,
      key,
      change as Parameters<typeof SetConnectionIdentity>[2],
    )) as unknown as ConnectionLookState | null,
  offerTone: async (plugin, key, tone) =>
    OfferConnectionTone(plugin, key, tone as Parameters<typeof OfferConnectionTone>[2]),
  put: async (name, base64) => PutPicture(name, base64),
};
