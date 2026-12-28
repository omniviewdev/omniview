import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { HOST_DELETE_ENTRY } from './types';

/** The delete entry as `Service.ListHost` answers it (`actions.DeleteHubEntry` in Go). A test of a window that offers Delete lists it; the real one is Go's. */
export const hostDeleteEntry: ActionDescriptor = {
  id: HOST_DELETE_ENTRY,
  label: 'Delete',
  description: 'Delete the selected resources.',
  icon: 'trash',
  scope: 'instance',
  streaming: false,
  effect: 'destructive',
  paramsSchema: { type: 'object', additionalProperties: false },
  confirmation: {
    title: 'Delete resources?',
    message: 'The selected resources will be deleted.',
    label: 'Delete',
  },
  presentation: { agent: false },
  bulk: true,
};

/** What a window's one read of the host's list answers when the host lists only its delete. */
export const hostCatalogWithDelete = async () => ({ revision: 1, actions: [hostDeleteEntry] });
