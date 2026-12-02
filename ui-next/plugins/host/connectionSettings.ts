import { SettingsService, type ConnectionResult } from '@omniviewdev/runtime/api';
import { Events, onEventsReconnect } from '@omniviewdev/runtime/runtime';
import type { ConnectionSettingsResultV1, ConnectionSettingsV1, ConnectionsHostV1 } from '../contract/v1';

// What a plugin's own pages ask of the host about the settings each of its connections holds (LH5, `ConnectionSettingsV1`): the host's settings service, asked for ONE plugin and for a key of that plugin's own list of connections,
// whatever a page names. The service answers a refusal as data and so does this: nothing rejects, and nothing is said of a value but in the answer.
const REASONS = ['invalid', 'notRunning', 'unsupported', 'corrupt'] as const;
const FAILED: ConnectionSettingsResultV1 = { ok: false, reason: 'failed' };

/** The service's answer as the contract says it: a refusal word it does not know is `failed`. */
const resultOf = ({ refusal, fields, settings, running, inSync, withheld }: ConnectionResult): ConnectionSettingsResultV1 =>
  refusal === undefined || refusal === '' ? { ok: true, settings, running, inSync, withheld } : { ok: false, reason: REASONS.find((word) => word === refusal) ?? 'failed', fields: { ...fields } };

/**
 * What `context.settings.connection` is for each plugin: one handle for each plugin, made on the first ask and given again as it was. `connections` is the window's list of the plugin's own connections: a key that is not in it is
 * `failed` and is never asked of the host, and a subscription for it hears nothing.
 */
export function connectionSettingsOf(connections: (plugin: string) => ConnectionsHostV1): (plugin: string) => ConnectionSettingsV1 {
  const made = new Map<string, ConnectionSettingsV1>();
  return (plugin) => {
    const known = made.get(plugin);
    if (known !== undefined) {
      return known;
    }

    const own = (key: string) => connections(plugin).getSnapshot().connections.some((connection) => connection.key === key);
    const ask = async (key: string, call: () => Promise<ConnectionResult>) => (own(key) ? call().then(resultOf, () => FAILED) : FAILED);
    const handle: ConnectionSettingsV1 = Object.freeze({
      read: async (key) => ask(key, async () => SettingsService.GetConnectionSettings(plugin, key)),
      write: async (key, { set, clear }) => ask(key, async () => SettingsService.CommitConnectionSettings(plugin, key, set ?? {}, [...(clear ?? [])])),
      reset: async (key) => ask(key, async () => SettingsService.ResetConnectionSettings(plugin, key)),
      // The host tells every window once; an event missed while the events connection was down is made up for when it comes back.
      subscribe: (key, listener) => {
        const stops = own(key) ? [Events.On('settings/changed', ({ data }) => {
          if (typeof data === 'object' && data !== null && Reflect.get(data, 'pluginId') === plugin && ['plugin', 'connection'].includes(String(Reflect.get(data, 'kind')))) {
            listener();
          }
        }), onEventsReconnect(listener)] : [];
        return () => {
          for (const stop of stops) {
            stop();
          }
        };
      },
    });
    made.set(plugin, handle);
    return handle;
  };
}
