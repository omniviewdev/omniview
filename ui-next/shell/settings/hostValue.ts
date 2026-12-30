import { HOST_SCOPE, touches, type HostCategory, type SettingsClient } from './model/types';

// A value of the host's settings that code outside the settings window reads (the notices' toast duration): the one category it comes from, read from the host's snapshot, kept current by the host's events. It holds no timer,
// and no listener and no request until `start`; `stop` lets go of all of them. A host that cannot answer leaves what the value held (the fallback at first), and the next change or reconnect asks again.

export type HostValue<T> = {
  /** What the host says now, or what `read` makes of a missing category until the host has answered. */
  readonly get: () => T;
  /** Starts following the host. Answers the function that stops it. */
  readonly start: () => () => void;
};

export type HostValueOptions<T> = {
  /** The category of the host's settings the value is read from. */
  readonly category: string;
  /** What the value is for a category: the one the host sent, or `undefined` while it has sent none. */
  readonly read: (category: HostCategory | undefined) => T;
  /** The settings client; the settings window's chunk is loaded with the first `start`, not before. */
  readonly client: () => Promise<SettingsClient>;
  /** Where a failure is said. Default: the console. */
  readonly warn?: ((message: string, error: unknown) => void) | undefined;
};

export function createHostValue<T>(options: HostValueOptions<T>): HostValue<T> {
  const warn =
    options.warn ??
    ((message: string, error: unknown): void => {
      console.warn(message, error);
    });
  let current = options.read(undefined);

  const start = (): (() => void) => {
    let stopped = false;
    let asked = 0;
    const stops: Array<() => void> = [];

    const ask = async (settings: SettingsClient): Promise<void> => {
      asked += 1;
      const mine = asked;
      try {
        const snapshot = await settings.snapshot(HOST_SCOPE);
        if (!stopped && mine === asked) {
          current = options.read(snapshot.categories[options.category]);
        }
      } catch (error) {
        if (!stopped && mine === asked) {
          warn(`[settings] the ${options.category} settings could not be read`, error);
        }
      }
    };

    void (async () => {
      try {
        const settings = await options.client();
        if (stopped) {
          return;
        }

        stops.push(
          settings.onChanged((change) => {
            if (touches(change, options.category)) {
              void ask(settings);
            }
          }),
        );
        const reconnect = settings.onReconnect?.(() => {
          void ask(settings);
        });
        if (reconnect !== undefined) {
          stops.push(reconnect);
        }

        // The host replays nothing: what changed before the registration is asked for now.
        await ask(settings);
      } catch (error) {
        warn(`[settings] the ${options.category} settings could not be listened to`, error);
      }
    })();

    return () => {
      stopped = true;
      for (const stop of stops.splice(0)) {
        stop();
      }
    };
  };

  return { get: () => current, start };
}
