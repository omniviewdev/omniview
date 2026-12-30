import type { TabRoute } from '../core/tabs';
import { readSession } from './document';

/**
 * The routes of the tabs a saved session holds: what a window knows of another one's tabs (`backend/window`, `ListStates`). What cannot be read holds none: another window of this build saved it, a moment ago.
 */
export function savedRoutes(text: string | undefined): readonly TabRoute[] {
  const session = readSession(text);
  const tabs =
    session.kind === 'saved'
      ? (session.tabs as { readonly tabs?: unknown } | undefined)?.tabs
      : undefined;
  return Array.isArray(tabs)
    ? tabs.flatMap((tab: { readonly route?: TabRoute } | null) =>
        typeof tab?.route?.plugin === 'string' &&
        (tab.route.kind === 'extension-view' || typeof tab.route.params === 'object')
          ? [tab.route]
          : [],
      )
    : [];
}
