import { useConnections, type Connection } from '@omniviewdev/runtime/ui/v2';
import type { ShellScopeFace } from '@omniviewdev/runtime/ui/pages/v1';

// The connection a page of the connections fixture reads, chosen the way a plugin with real connections chooses it: a route holds a connection's ID (`<name>-<10 hex>`), the frame prints its NAME and never
// the id. A route that names none, or one the plugin does not know, takes the plugin's first connection; while the connections are on their way there is none and the lane says so.

export type PageConnection = {
  /** The connection the page reads. Absent while the plugin's connections are on their way, and when the plugin has none. */
  readonly chosen: Connection | undefined;
  /** The plugin's connections are on their way. */
  readonly pending: boolean;
  /** The name the frame gives the connection: what the host lists it as, which a person may have changed. Undefined while the connections are on their way, and when the plugin has none. */
  readonly named: string | undefined;
  /** What the plugin's own data of the connection is keyed by: its name at its source (the first part of its ID, `sourceOf`), which a person's name for the connection never changes. Undefined with `chosen`. */
  readonly source: string | undefined;
};

/** What a connection is called when it has no name. */
const UNNAMED = 'Unnamed';

/** The connection a route names, or the first of the list. */
export function chooseConnection(
  list: readonly Connection[],
  route: string | undefined,
): Connection | undefined {
  return list.find((candidate) => candidate.id === route) ?? list[0];
}

/** The name a connection has at its source: its ID without the hex that ends it (`<name>-<10 hex>`). A real plugin keys its data by the ID; the fixture keys its static rows by this, so that they stay the connection's when a person gives it another name. */
export function sourceOf(connection: Connection): string {
  return connection.id.replace(/-[0-9a-f]{10}$/, '');
}

export function useChosenConnection(plugin: string, route: string | undefined): PageConnection {
  const { connections } = useConnections({ plugin });
  const list = connections.data ?? [];
  const chosen = chooseConnection(list, route);
  const pending = connections.isPending;
  return {
    chosen,
    pending,
    named: chosen === undefined ? undefined : chosen.name.trim() || UNNAMED,
    source: chosen === undefined ? undefined : sourceOf(chosen),
  };
}

/** What the Connection face says before the plugin's connections have answered, and when the plugin has none. */
const WAITING_TEXT = 'Loading…';
const NO_CONNECTION_TEXT = 'None';

/** The scope lane's one face, always there from the first render so the host never moves the page for it. */
export function connectionFace({
  named,
  pending,
}: Pick<PageConnection, 'named' | 'pending'>): ShellScopeFace {
  return {
    label: 'Connection',
    icon: 'server',
    text: named ?? (pending ? WAITING_TEXT : NO_CONNECTION_TEXT),
    role: 'connection',
  };
}
