import { HOST_SCOPE, touches, type SettingsClient } from './types';

export type LiveStatusClient = Pick<SettingsClient, 'snapshot' | 'onChanged' | 'onReconnect'>;

export type LiveStatusStore = {
  /** What the host last said, and nothing while it has not answered: a setting that is not known is not off. */
  readonly getSnapshot: () => boolean | undefined;
  readonly subscribe: (listener: () => void) => () => void;
};

/** Only a current host snapshot can opt the window into reading status facts. */
export function createLiveStatusStore(client: LiveStatusClient): LiveStatusStore {
  const listeners = new Set<() => void>();
  let enabled: boolean | undefined;
  let reads = 0;
  let stop: (() => void) | undefined;

  const publish = (read: number, next: boolean): void => {
    if (read !== reads || next === enabled) {
      return;
    }

    enabled = next;
    for (const listener of [...listeners]) {
      listener();
    }
  };

  const refresh = (): void => {
    const read = ++reads;
    void client.snapshot(HOST_SCOPE).then(
      (snapshot) => {
        const setting = snapshot.categories.graph?.settings.liveStatus;
        publish(read, (setting?.value ?? setting?.default) === true);
      },
      () => {
        publish(read, false);
      },
    );
  };

  return {
    getSnapshot: () => enabled,
    subscribe: (listener) => {
      listeners.add(listener);
      if (stop === undefined) {
        const offChanged = client.onChanged((change) => {
          if (touches(change, 'graph')) {
            refresh();
          }
        });
        const offReconnect = client.onReconnect?.(refresh);
        stop = () => {
          offChanged();
          offReconnect?.();
        };

        refresh();
      }

      return () => {
        if (listeners.delete(listener) && listeners.size === 0) {
          // The host can change while every graph is hidden. Invalidate pending reads and the previous opt-in.
          ++reads;
          enabled = undefined;
          stop?.();
          stop = undefined;
        }
      };
    },
  };
}

/**
 * Tell a page what the host answers about live status, and nothing before. A page that was shown before, or is shown again after the window retained it hidden, keeps the choice it held while the host is asked once more:
 * told "off" in between, it would blank the status it draws and read it again for the answer that says "on". Says the same answer again harmlessly. Returns the end of the page's interest.
 */
export function followLiveStatus(
  store: LiveStatusStore,
  apply: (enabled: boolean) => void,
): () => void {
  const tell = (): void => {
    const enabled = store.getSnapshot();
    if (enabled !== undefined) {
      apply(enabled);
    }
  };

  const stop = store.subscribe(tell);
  tell();
  return stop;
}
