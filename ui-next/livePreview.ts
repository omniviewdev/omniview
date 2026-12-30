import { createContext, useContext } from 'react';

/**
 * How a save ended: the host took it (`saved`), it did not (`failed`), or the row cannot tell (`unknown`: the session went before the answer, or a newer value replaced the save).
 */
export type SaveOutcome = 'saved' | 'failed' | 'unknown';

/**
 * Where a setting's value is shown while a person is still choosing it, before anything is saved. The window's appearance reader provides it; which settings it accepts is declared in one table there.
 * A row asks `supports` and previews only a setting that says yes. Nothing is persisted: the preview is painted in every window of the app. A gesture ends with exactly one of `end` or `commit`.
 */
export type LivePreview = {
  /** The setting previews live: its row sends it `preview`. */
  readonly supports: (setting: string) => boolean;
  /** The value now under the person's thumb. Many calls a frame are fine: each window paints once a frame. It stays over the saved value until the gesture ends. */
  readonly preview: (setting: string, value: number) => void;
  /** The gesture ended with nothing to save: the saved value shows again. */
  readonly end: (setting: string) => void;
  /** The gesture ended in a save. The preview stays, and the token names this gesture to `release`; `undefined` when nothing was previewed. */
  readonly commit: (setting: string) => number | undefined;
  /** The save of one gesture ended. Ignored once a later gesture of the setting has begun. `failed`: the saved value shows again at once. Otherwise the preview stays until the host is read, so nothing flickers back. */
  readonly release: (gesture: number, outcome: SaveOutcome) => void;
};

/** What a window says of its preview of one setting to the app's other windows: its hold as it now is, `null` when there is none. */
export type PreviewMessage = {
  readonly from: string;
  /** Rises with every message of a window: a message that arrives after a later one is dropped. */
  readonly seq: number;
  readonly setting: string;
  readonly hold: { readonly value: number; readonly state: 'open' | 'sent' | 'saved' } | null;
};

/** The way between the app's windows. What is heard may include the window's own messages. */
export type PreviewChannel = {
  readonly send: (message: PreviewMessage) => void;
  readonly listen: (listener: (message: unknown) => void) => () => void;
};

export const LivePreviewContext = createContext<LivePreview | undefined>(undefined);

/** The window's live preview sink, or `undefined` where nothing paints a preview (a window without an appearance reader). */
export function useLivePreview(): LivePreview | undefined {
  return useContext(LivePreviewContext);
}
