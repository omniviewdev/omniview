import type { HostOffer } from '../chrome/hostBars';
import type { Updates, UpdatesSnapshot } from './store';
import { channelName, percentOf, restartLabel } from './words';

/** What the item says: nothing unless there is an app update to tell of, or the plugins are being updated, which goes on with the dialog closed. */
function wordOf({ status, progress, updating }: UpdatesSnapshot): string | undefined {
  if (updating) {
    return 'Updating plugins';
  }

  // A download that failed by itself leaves the update there to be taken.
  if (
    status?.state === 'available' ||
    (status?.state === 'error' && status.availableVersion !== '')
  ) {
    return 'Update available';
  }

  if (status?.state === 'ready') {
    return restartLabel(status);
  }

  if (status?.state !== 'downloading') {
    return undefined;
  }

  const what = status.switchTarget === '' ? 'update' : channelName(status.switchTarget);
  const percent = percentOf(progress);
  return percent === 'indeterminate' ? `Downloading ${what}` : `Downloading ${what} ${percent}%`;
}

/** The status bar's item of the app's updates. A press opens the dialog. */
export const updatesItem = (updates: Updates): HostOffer<'status-bar'> => ({
  title: 'Software update',
  watch: (emit, { signal }) => {
    const say = () => {
      const word = wordOf(updates.getSnapshot());
      emit(
        word === undefined ? null : { icon: 'download', text: word, tip: 'Open Software update' },
      );
    };

    signal.addEventListener('abort', updates.subscribe(say), { once: true });
    say();
  },
  run: () => {
    updates.request();
  },
});
