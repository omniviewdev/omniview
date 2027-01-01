import { lazy, Suspense, useEffect, useSyncExternalStore } from 'react';
import type { NoticesStore } from '../../shell';
import type { Updates } from './store';
import type { PluginUpdate } from './types';

// Loaded when it is first opened: it is not part of a window's first frame.
const UpdatesDialog = lazy(async () => ({
  default: (await import('./UpdatesDialog')).UpdatesDialog,
}));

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
