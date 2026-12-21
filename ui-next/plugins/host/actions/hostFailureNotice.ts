import type { NoticesStore } from '../../../shell';
import type { ActionHost } from './host';
import type { ActionStore } from './store';

type Notices = Pick<NoticesStore, 'notify'>;
type Watched = Pick<ActionHost, 'subscribe'> & { readonly store: Pick<ActionStore, 'hostState' | 'readHost'> };

/** One key for the one notice: a failure that is told again replaces it, never stacks. */
const KEY = 'host-actions-unreadable';

/**
 * Says in the window's notices when the host's list of its own actions could not be read: Delete is not offered without it, and nothing else would tell the person why. It is shown once for a failure,
 * with a Retry that reads the list again, and taken away when the list is read. Answers what ends the watch.
 */
export function watchHostCatalogFailure(host: Watched, notices: Notices): () => void {
  let shown: { readonly dismiss: () => void } | undefined;
  const check = (): void => {
    const failed = host.store.hostState() === 'failed';
    if (failed && shown === undefined) {
      shown = notices.notify({
        title: 'Host actions could not be read.',
        detail: 'Delete is unavailable.',
        severity: 'warning',
        initiator: 'system',
        key: KEY,
        actions: [{ id: 'retry', label: 'Retry', primary: true, run: () => {
          host.store.readHost();
        } }],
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
