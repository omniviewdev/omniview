import type { NoticesStore } from '../../../shell';
import type { ActionHost } from './host';
import type { ActionStore } from './store';
import { HOST_DELETE_ENTRY } from './types';

type Notices = Pick<NoticesStore, 'notify'>;
type Watched = Pick<ActionHost, 'subscribe'> & {
  readonly store: Pick<ActionStore, 'hostState' | 'readHost' | 'hostEntry'>;
};

/** The notice's burst: a failure after a recovery is news again. A key would hold a second failure back for ten minutes, and this watcher already shows one notice at a time. */
const GROUP = 'host-actions-unreadable';

/**
 * Says in the window's notices when the host's list of its own actions could not be read and Delete is not offered because of it. A failed refresh that still holds the last list says nothing: Delete
 * is there, and the retry it is owed is made on the next signal. It is shown once for a failure, with a Retry that reads the list again, and taken away when Delete is offered again. Answers what ends the watch.
 */
export function watchHostCatalogFailure(host: Watched, notices: Notices): () => void {
  let shown: { readonly dismiss: () => void } | undefined;
  const check = (): void => {
    const failed =
      host.store.hostState() === 'failed' && host.store.hostEntry(HOST_DELETE_ENTRY) === undefined;
    if (failed && shown === undefined) {
      shown = notices.notify({
        title: 'Host actions could not be read.',
        detail: 'Delete is unavailable.',
        severity: 'warning',
        initiator: 'system',
        group: GROUP,
        actions: [
          {
            id: 'retry',
            label: 'Retry',
            primary: true,
            run: () => {
              host.store.readHost();
            },
          },
        ],
      });
    } else if (!failed && shown !== undefined) {
      shown.dismiss();
      shown = undefined;
    }
  };

  const stop = host.subscribe(check);
  check();
  return () => {
    stop();
    shown?.dismiss();
    shown = undefined;
  };
}
