import type { SidebarLayout, SidebarPaneDefault, SidebarPaneLayout } from './types';

// The panes of a sidebar, as functions of what the window keeps of them (`SidebarLayout.panes`): only what differs from a pane's default is kept, under its plugin and its id. The kit's `PaneStack` owns pixels; this owns
// shares and what is closed.

/** The id of the sidebar's main tree among its panes, and its share, which the others are given against. */
export const MAIN_PANE = 'main';
export const MAIN_WEIGHT = 100;
/** The share of a pane that names none. */
export const PANE_WEIGHT = 80;

/** Where the window keeps a pane, and what it knows it by. */
export const paneKey = (owner: string, pane: string): string => `${owner}/${pane}`;

/** Each pane as it is drawn: as the person left it, else its default. One that nobody sized has no `weight`. */
export function sidebarPanes(
  layout: SidebarLayout,
  owner: string,
  defaults: readonly SidebarPaneDefault[],
): ReadonlyArray<SidebarPaneLayout & { readonly id: string; readonly defaultWeight: number }> {
  return defaults.map(({ id, weight, collapsed }) => ({
    id,
    collapsed: collapsed === true,
    ...layout.panes?.[paneKey(owner, id)],
    defaultWeight: weight,
  }));
}

/** No pane sized, with what is closed left closed. */
export const resetPanes = (
  layout: SidebarLayout,
  owner: string,
  defaults: readonly SidebarPaneDefault[],
): Readonly<Record<string, SidebarPaneLayout>> =>
  Object.fromEntries(
    sidebarPanes(layout, owner, defaults).map(({ id, collapsed }) => [id, { collapsed }]),
  );
