import { ResourceClient } from '@omniviewdev/runtime/api';
import { Events, onEventsReconnect } from '@omniviewdev/runtime/runtime';
import type { ScopeValuesReader, ScopeValuesWatcher } from './values';

/**
 * The runtime's own call (`ResourceClient.ScopeValues`: the SDK's `ScopeValues(plugin, route, dimension)`, which the host makes for the plugin's backend). Needs the Wails runtime, so nothing tests it: the store's tests use a fake. An aborted
 * read is cancelled in the runtime (`cancelOn`), and its answer is not taken whichever way it ends. A list with no value, which Go sends as `null`, is `[]`.
 */
export const productionReader: ScopeValuesReader = async (
  plugin,
  connection,
  dimension,
  signal,
) => {
  // A Go nil slice arrives as null: a list with no value.
  const values = (await ResourceClient.ScopeValues(plugin, { connection }, dimension).cancelOn(
    signal,
  )) as readonly string[] | null;
  return values ?? [];
};

/**
 * The runtime's own calls and event for the host's watch of a dimension (`ResourceClient.WatchScopeValues` and `CloseScopeValuesWatch`; the event `resource/scope-values/changed`, which says which values changed and never what they are). The listeners are on before the host
 * is asked, so a change cannot fall between the host's interest and the listening, and they hear the events connection come back (server mode: what was told while it was down is lost). A host that refuses the watch (the plugin does not watch the dimension, the connection is
 * not started, the user may not list it) leaves nothing listening and nothing changed: the values are read when a picker opens, as without a watch. An interest the host answers after the page let go is let go at once. Needs the Wails runtime, so nothing tests it.
 */
export const productionWatcher: ScopeValuesWatcher = (plugin, connection, dimension, onChanged) => {
  let following = true;
  let held: string | undefined;
  const listening = [
    Events.On('resource/scope-values/changed', ({ data }) => {
      if (
        data.pluginID === plugin &&
        data.connectionID === connection &&
        data.dimension === dimension
      ) {
        onChanged();
      }
    }),
    onEventsReconnect(onChanged),
  ];
  const stopListening = (): void => {
    for (const stop of listening.splice(0)) {
      stop();
    }
  };

  const release = (id: string): void => {
    void ResourceClient.CloseScopeValuesWatch(plugin, id).catch(() => undefined);
  };

  void ResourceClient.WatchScopeValues(plugin, { connection }, dimension).then(
    (id) => {
      if (following) {
        held = id;
      } else {
        release(id);
      }
    },
    () => {
      stopListening();
    },
  );
  return () => {
    following = false;
    stopListening();
    if (held !== undefined) {
      release(held);
      held = undefined;
    }
  };
};
