import { MAIN_PANE, type SidebarPaneDefault } from './core/panel';
import type { ShellSidebar } from './registration';

// The panes of a sidebar with more than one tree, by the ids the shell, its keys and the host's commands know them by. The main tree is the first of them.

/** How a sidebar's panes start, from the top: what the window keeps of a pane is what differs from this. */
export const paneDefaults = (sidebar: ShellSidebar): readonly SidebarPaneDefault[] => {
  const all: readonly SidebarPaneDefault[] = [{ id: MAIN_PANE }, ...(sidebar.panes ?? [])];
  return sidebar.order === undefined
    ? all
    : sidebar.order.flatMap((id) => all.filter((pane) => pane.id === id));
};

/** The region a pane is for F6 and Escape (`useRegionKeys`): the main tree's is the sidebar's own. The id of a pane is any text, so no selector is made of it. */
export const paneRegion = (pane: string): string =>
  pane === MAIN_PANE ? 'sidebar' : `sidebar:${pane}`;

/** Puts the focus in the tree of a pane, or on what stands in its place. Answers whether the pane is there. */
export function focusPane(pane: string): boolean {
  const target = [
    ...document.querySelectorAll<HTMLElement>('[data-shell-region] [data-shell-focus]'),
  ].find(
    (one) =>
      one.closest<HTMLElement>('[data-shell-region]')?.dataset.shellRegion === paneRegion(pane),
  );
  target?.focus();
  return target !== undefined;
}
