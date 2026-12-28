import { lazy, Suspense, useEffect, useMemo, useSyncExternalStore } from 'react';
import type { NoticesStore } from '../../shell';
import { useHostBarItem, type HostBarSpec } from '../../plugins/host/placements/hostItems';
import type { Updates } from './store';
import type { PluginUpdate } from './types';
import { channelName, percentOf, restartLabel } from './words';

// Loaded when it is first opened: it is not part of a window's first frame.
const UpdatesDialog = lazy(async () => ({
  default: (await import('./UpdatesDialog')).UpdatesDialog,
}));

/** The status bar's item: absent unless there is an app update to tell of, or the plugins are being updated, which goes on with the dialog closed. */
function useStatusItem(updates: Updates): void {
  const { status, progress, updating } = useSyncExternalStore(
    updates.subscribe,
    updates.getSnapshot,
  );
  const state = status?.state;
  // A download that failed by itself leaves the update there to be taken.
  const offered = state === 'available' || (state === 'error' && status?.availableVersion !== '');
  const percent = percentOf(progress);
  const what =
    status === undefined || status.switchTarget === ''
      ? 'update'
      : channelName(status.switchTarget);
  const downloading =
    percent === 'indeterminate' ? `Downloading ${what}` : `Downloading ${what} ${percent}%`;
  const word = updating
    ? 'Updating plugins'
    : offered
      ? 'Update available'
      : status?.state === 'ready'
        ? restartLabel(status)
        : state === 'downloading'
          ? downloading
          : undefined;
  const spec = useMemo(
    (): HostBarSpec | undefined =>
      word === undefined
        ? undefined
        : {
            id: 'host/updates',
            point: 'status-bar',
            label: 'Software update',
            face: { icon: 'download', text: word, tip: 'Open Software update' },
            press: {
              kind: 'press',
              run: () => {
                updates.request();
              },
            },
          },
    [updates, word],
  );
  useHostBarItem(spec);
}

export type UpdatesHostProps = {
  readonly updates: Updates;
  /** Whether this window owns the dialog and the notices. Stable for the life of the window. */
  readonly isMain: () => Promise<boolean> | boolean;
  readonly notices: NoticesStore;
  readonly onReview: (update: PluginUpdate) => void;
};

/** How long after a failed answer the window is asked again who it is. */
export const IDENTIFY_RETRY_MS = 1000;

/** Asked twice; a window that still cannot say is not the main one, so that what it is asked goes to the host. */
async function identify(isMain: UpdatesHostProps['isMain']): Promise<boolean> {
  try {
    return await isMain();
  } catch (error) {
    console.warn('[updates] the window could not be identified', error);
    await new Promise((resolve) => {
      setTimeout(resolve, IDENTIFY_RETRY_MS);
    });
    return Promise.resolve(isMain()).catch(() => false);
  }
}

export function UpdatesHost({ updates, isMain, notices, onReview }: UpdatesHostProps) {
  useStatusItem(updates);
  useEffect(() => {
    const main = identify(isMain);
    let stopNotices: (() => void) | undefined;
    let live = true;
    const stop = updates.attach({ main });
    // Loaded after the first frame's code: nothing is said of an update before the host answered.
    void main.then(async (own) => {
      if (own && live) {
        const { watchUpdateNotices } = await import('./notices');
        if (live) {
          stopNotices = watchUpdateNotices(updates, notices);
        }
      }
    });
    return () => {
      live = false;
      stopNotices?.();
      stop();
    };
  }, [updates, isMain, notices]);
  const { open } = useSyncExternalStore(updates.subscribe, updates.getSnapshot);
  return open ? (
    <Suspense fallback={null}>
      <UpdatesDialog
        updates={updates}
        onReview={(update) => {
          updates.close();
          // One task later the dialog is gone and the focus is back where it was: opened now, the page would be under the modal.
          setTimeout(onReview, 0, update);
        }}
      />
    </Suspense>
  ) : null;
}
