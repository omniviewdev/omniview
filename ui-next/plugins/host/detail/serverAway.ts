import {
  connectionReadinessStore,
  followConnectionSnapshot,
} from '../../../../packages/omniviewdev-runtime/src/connection/connectionReadiness';

/** Whether a connection's server stopped answering, as a menu reads and follows it: what would be sent to the server is not to be pressed meanwhile. */
export type Away = {
  readonly now: () => string | undefined;
  readonly subscribe: (changed: () => void) => () => void;
};

export function awayOf(plugin: string, connection: string): Away {
  const store = connectionReadinessStore(plugin, connection);
  return {
    now: () => (store.getSnapshot().silent ? 'The source is unavailable.' : undefined),
    // Followed, not asked for: a menu that opens checks no connection.
    subscribe: (changed) => followConnectionSnapshot(plugin, connection, changed),
  };
}
