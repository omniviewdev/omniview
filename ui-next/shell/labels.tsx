import { createContext, useContext } from 'react';

// How much of a tab's name its tab draws, as the person set it (Settings, Appearance: "Tab labels"): the host reads the setting and hands the shell the word (`ShellProps.tabLabels`); the shell holds it for the strip of pages and the strip
// of sessions, which both read it here. What each word says of a tab is the model's (`Identity.shortTitle`) and the host's context (`TabContext.resource`): the shell draws what the word asks and works nothing out.

/** `full`: the tab's title and, when twins need it, its qualifier. `short`: the name of the resource the tab is about, without its kind. `icon`: the tab's glyph alone. The name and the tooltip are always the full ones. */
export const TAB_LABELS = ['full', 'short', 'icon'] as const;

export type TabLabels = (typeof TAB_LABELS)[number];

export const DEFAULT_TAB_LABELS: TabLabels = 'full';

/** The setting's word as the shell takes it: one of the three, and `full` for anything else (a host older than the setting, a value a file edited by hand let in). */
export const tabLabelsOf = (value: unknown): TabLabels =>
  TAB_LABELS.find((words) => words === value) ?? DEFAULT_TAB_LABELS;

/** Gives the word to the strips below it: `<TabLabelsContext value={word}>`. */
export const TabLabelsContext = createContext<TabLabels>(DEFAULT_TAB_LABELS);

/** The word of the setting, for the tab being drawn. The strips read nothing else of it: a change renders the tabs and no other part of the window. */
export function useTabLabels(): TabLabels {
  return useContext(TabLabelsContext);
}
