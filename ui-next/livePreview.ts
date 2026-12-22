import { createContext, useContext } from 'react';

/**
 * Where a setting's value is shown while a person is still choosing it, before anything is saved. The window's appearance reader provides it; which settings it accepts is declared in one table there.
 * A row asks `supports` and previews only a setting that says yes. Nothing is persisted and no backend call is made: `release` tells the sink the gesture is over and whether the save took.
 */
export type LivePreview = {
  /** The setting previews live: its row sends it `preview`. */
  readonly supports: (setting: string) => boolean;
  /** The value now under the person's thumb. Many calls a frame are fine: the sink paints once a frame. A value equal to the saved one clears the preview (a cancelled gesture returns the saved value this way). */
  readonly preview: (setting: string, value: number) => void;
  /** The gesture ended in a save request. `saved` false (refused or failed): the saved value shows again at once. True: the preview stays until the new saved value arrives, so nothing flickers back. */
  readonly release: (setting: string, saved: boolean) => void;
};

export const LivePreviewContext = createContext<LivePreview | undefined>(undefined);

/** The window's live preview sink, or `undefined` where nothing paints a preview (a window without an appearance reader). */
export function useLivePreview(): LivePreview | undefined {
  return useContext(LivePreviewContext);
}
