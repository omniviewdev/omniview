import { BINDING_VERSION } from '../../../../packages/omniviewdev-runtime/src/viewdata/binding';
import { openWhenFree } from '../../../../packages/omniviewdev-runtime/src/viewdata/retry';
// The service and the view are the host's own, and not exported from the runtime that plugins import.
import * as Organization from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/organization/desktop/service';
import type { OrganizationApi } from '../../../shell/organization/contracts';
import type {
  CardResult,
  SaidCard,
  SaidFolderCard,
  SaidPage,
} from '../../../shell/organization/types';

/** Follows the answer of one binding. */
function follow<T>(
  read: Readonly<Record<string, unknown>>,
  told: (answer: T | undefined) => void,
): () => void {
  const stop = new AbortController();
  const binding = JSON.stringify({ binding: BINDING_VERSION, source: 'organization', ...read });
  // With the first window that follows, not with the application's start.
  openWhenFree(
    async () =>
      (
        await import('../../../../packages/omniviewdev-runtime/src/viewdata/answerView')
      ).openAnswerView(
        { request: { binding }, pluginID: '', resourceType: '' },
        'organization',
        stop.signal,
      ),
    stop.signal,
  ).then(
    (view) => {
      if (stop.signal.aborted) {
        void view?.close();
        return;
      }

      let held: unknown;
      const tell = (): void => {
        const { answer, state } = view.getSnapshot();
        if (state.phase === 'failed' || state.phase === 'denied' || state.phase === 'unavailable') {
          held = undefined;
          told(undefined);
        } else if (answer !== undefined && answer !== held) {
          held = answer;
          told(answer as unknown as T);
        }
      };

      const unsubscribe = view.subscribe(tell);
      stop.signal.addEventListener('abort', () => {
        unsubscribe();
        void view.close();
      });
      tell();
    },
    () => {
      if (!stop.signal.aborted) {
        told(undefined);
      }
    },
  );
  return () => {
    stop.abort();
  };
}

/** The one binding of the organization store to the host. It adapts and decides nothing. */
export const organizationHost: OrganizationApi = {
  follow: (page, told) => follow<SaidPage>({ read: 'home', page }, told),
  followCard: (plugin, key, told) =>
    follow<{ readonly card: SaidCard }>({ read: 'card', plugin, connection: key }, (answer) => {
      told(answer?.card);
    }),
  followFolder: (id, told) =>
    follow<{ readonly folder: SaidFolderCard }>({ read: 'folder', folder: id }, (answer) => {
      told(answer?.folder);
    }),
  folder: async (id) => (await Organization.Folder(id)) as unknown as SaidFolderCard,
  card: async (plugin, key) => (await Organization.Card(plugin, key)) as unknown as SaidCard,
  change: async (change) =>
    (await Organization.Change(
      change as unknown as Parameters<typeof Organization.Change>[0],
    )) as unknown as CardResult,
  undo: async (operation, revision) =>
    (await Organization.Undo(operation, revision)) as unknown as CardResult,
  opened: async (plugin, key) => Organization.Opened(plugin, key),
  putAway: async (plugin, key, away) => Organization.PutAway(plugin, key, away),
  setLook: async (look) =>
    Organization.SetLook(look as unknown as Parameters<typeof Organization.SetLook>[0]),
  confirm: async (noted) => Organization.Confirm(noted),
};
