import { ResourceClient } from '@omniviewdev/runtime/api';
import { Events } from '@omniviewdev/runtime/runtime';

/**
 * The connections of every plugin as the host lists them, for the one page of Settings that draws a switch for each (Resource history). The same calls and event as the shell's own connection list
 * (`plugins/host/connections/api.ts`), which Settings does not import: a connection store belongs to the shell, and this page asks once and again when a status changes.
 */
export type ListedConnection = { readonly id: string; readonly name: string };

export type ListedPlugin = {
  readonly plugin: string;
  readonly connections: readonly ListedConnection[];
};

export type ConnectionsClient = {
  /** The plugins that have connections, by id, with the connections each lists. Rejects when the host cannot answer. */
  readonly list: () => Promise<readonly ListedPlugin[]>;
  /** Calls `listener` whenever the host says the status of a connection changed. Answers the function that stops it. */
  readonly onChanged: (listener: () => void) => () => void;
};

const byCode = (a: string, b: string): number => (a < b ? -1 : a > b ? 1 : 0);

export const runtimeConnections: ConnectionsClient = {
  list: async () =>
    Object.entries(await ResourceClient.GetAllConnectionStates())
      .map(([plugin, states]) => ({
        plugin,
        connections: states
          .map(({ connection }) => ({
            id: connection.id,
            name: connection.name === '' ? connection.id : connection.name,
          }))
          .sort((a, b) => byCode(a.name, b.name) || byCode(a.id, b.id)),
      }))
      .filter(({ connections }) => connections.length > 0)
      .sort((a, b) => byCode(a.plugin, b.plugin)),
  onChanged: (listener) =>
    Events.On('connection/status', () => {
      listener();
    }),
};
