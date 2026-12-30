import type { SidebarLayout, SidebarPaneDefault, SidebarPaneLayout } from './types';

// The panes of a sidebar, as functions of what the window keeps of them (`SidebarLayout.panes`): only what differs from a pane's default is kept, under its plugin and its id.

/** The id of the sidebar's main tree among its panes. */
export const MAIN_PANE = 'main';

/** Where the window keeps a pane, and what it knows it by. */
export const paneKey = (owner: string, pane: string): string => `${owner}/${pane}`;

/** Each pane as it is drawn: as the person left it, else its default. */
export function sidebarPanes(
  layout: SidebarLayout,
  owner: string,
  defaults: readonly SidebarPaneDefault[],
): ReadonlyArray<SidebarPaneLayout & { readonly id: string }> {
  return defaults.map(({ id, collapsed }) => ({
    id,
    collapsed: collapsed === true,
    ...layout.panes?.[paneKey(owner, id)],
  }));
}
