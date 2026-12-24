import { SettingsService, type ConnectionResult } from '@omniviewdev/runtime/api';
import { Events, onEventsReconnect } from '@omniviewdev/runtime/runtime';
import type { ConnectionSettingsResetV1, ConnectionSettingsResultV1, ConnectionSettingsV1, ConnectionsHostV1 } from '@omniviewdev/runtime/ui/pages/v1';

// What a plugin's own pages ask of the host about the settings each of its connections holds (LH5, `ConnectionSettingsV1`): the host's settings service, asked for ONE plugin and a key of its own list of connections, whatever a page names. Nothing rejects, and nothing is said of a value but in the answer.
const REASONS = ['invalid', 'notRunning', 'unsupported', 'corrupt'] as const;
const failed = () => ({ ok: false, reason: 'failed' }) as const; // a new object for each answer: a page may change the one it was given, and no other page reads it
const reasonOf = (refusal: string) => REASONS.find((word) => word === refusal) ?? 'failed';

const resultOf = ({ refusal, fields, settings, running, inSync, withheld }: ConnectionResult): ConnectionSettingsResultV1 =>
  refusal === undefined || refusal === '' ? { ok: true, settings, running, inSync, withheld } : { ok: false, reason: reasonOf(refusal), fields: { ...fields } };
const resetOf = ({ refusal }: ConnectionResult): ConnectionSettingsResetV1 => (refusal === undefined || refusal === '' ? { ok: true } : { ok: false, reason: reasonOf(refusal) });

/** What `context.settings.connection` is for each plugin: one handle for each, made on the first ask and given again. `connections` is the window's list of the plugin's own connections: a key not in it is `failed` and never asked of the host. */
export function connectionSettingsOf(connections: (plugin: string) => ConnectionsHostV1): (plugin: string) => ConnectionSettingsV1 {
  const made = new Map<string, ConnectionSettingsV1>();
  return (plugin) => {
    const known = made.get(plugin);
    if (known !== undefined) {
      return known;
    }

    const own = (key: string) => connections(plugin).getSnapshot().connections.some((connection) => connection.key === key);
    const ask = async (key: string, call: () => Promise<ConnectionResult>) => (own(key) ? call().then(resultOf, failed) : failed());
    const handle: ConnectionSettingsV1 = Object.freeze({
      read: async (key) => ask(key, async () => SettingsService.GetConnectionSettings(plugin, key)),
      write: async (key, { set, clear, clearAll }) => ask(key, async () => SettingsService.CommitConnectionSettings(plugin, key, set ?? {}, [...(clear ?? [])], clearAll === true)),
      resetAll: async () => SettingsService.ResetConnectionSettings(plugin).then(resetOf, failed),
      // The host tells every window once, for the plugin; an event missed while the events connection was down is made up for when it comes back. Every change told for the plugin is the page's, whatever it wrote: a connection holds no value but its own
      // and the plugin's (the one it inherits), and a plugin's settings name no host category to tell them apart by. The host's own changes are none of it. The listener is the page's: one that throws does not stop the others, and two subscriptions of one function are two.
      subscribe: (listener) => {
        const told = () => {
          try {
            listener();
          } catch {
            // the page's failure is the page's own
          }
        };

        const stops = [Events.On('settings/changed', ({ data }) => {
          if (typeof data === 'object' && data !== null && Reflect.get(data, 'pluginId') === plugin && ['plugin', 'connection'].includes(String(Reflect.get(data, 'kind')))) {
            told();
          }
        }), onEventsReconnect(told)];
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
