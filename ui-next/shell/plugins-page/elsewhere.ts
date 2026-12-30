import { WindowClient } from '@omniviewdev/runtime/api';
import { Window } from '@omniviewdev/runtime/runtime';
import { savedRoutes } from '../session/savedRoutes';
import { resolveWindowName, SESSION_SLOT } from '../session/window';

/** The routes of the tabs of the other windows, from the sessions they saved. */
export async function elsewhere() {
  const [own, states] = await Promise.all([
    resolveWindowName({ name: async () => Window.Name(), list: async () => WindowClient.List() }),
    WindowClient.ListStates(),
  ]);
  return Object.entries(states).flatMap(([name, slots]) =>
    name === own ? [] : savedRoutes(slots?.[SESSION_SLOT]),
  );
}
