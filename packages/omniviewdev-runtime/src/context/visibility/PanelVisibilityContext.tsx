import React from 'react';

/**
 * Whether the panels drawn inside are shown. A panel is shown unless a host surface that keeps it mounted while it is out of sight (a tab that stays in the page, a section that is folded, a panel scrolled
 * out of view) says otherwise. A hook that reads a binding tells the host whether its panel is shown (`ViewDataService.Visible`): the host stops telling a panel that stayed hidden for 5 s, frees what
 * its view held, and gives back its place in the window; a panel that is shown again is told the current data. A surface that unmounts what it hides, or that React's `Activity` hides (which releases the
 * effects of its children, so that the binding's reader leaves), needs no provider: a reader that has left counts as hidden already.
 *
 * It is the host's: `PanelVisibility` is exported through `@omniviewdev/runtime/api` and not through `ui/v2`, so that the signal comes from the surface that knows where a panel is and never from a plugin's own code.
 */
const PanelVisibilityContext = React.createContext(true);

/** Whether the panel that this component is drawn in is shown. A component outside every `PanelVisibility` is shown. */
export function usePanelVisible(): boolean {
  return React.useContext(PanelVisibilityContext);
}

/**
 * Says whether the panels drawn inside are shown. A panel is shown only when every surface around it says so: a surface that says it is shown inside one that says it is hidden is hidden still.
 */
export function PanelVisibility({ visible, children }: { readonly visible: boolean; readonly children?: React.ReactNode }): React.ReactElement {
  const outer = usePanelVisible();
  return <PanelVisibilityContext.Provider value={outer && visible}>{children}</PanelVisibilityContext.Provider>;
}
