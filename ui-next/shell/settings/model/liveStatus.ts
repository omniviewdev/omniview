import { HOST_SCOPE, touches, type SettingsClient } from './types';

export type LiveStatusClient = Pick<SettingsClient, 'snapshot' | 'onChanged' | 'onReconnect'>;

export type LiveStatusStore = {
  readonly getSnapshot: () => boolean;
  readonly subscribe: (listener: () => void) => () => void;
};

/** Only a current host snapshot can opt the window into reading status facts. */
export function createLiveStatusStore(client: LiveStatusClient): LiveStatusStore {
  const listeners = new Set<() => void>();
  let enabled = false;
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
          enabled = false;
          stop?.();
          stop = undefined;
        }
      };
    },
  };
}
