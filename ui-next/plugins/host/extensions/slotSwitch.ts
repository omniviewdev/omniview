// The slot overlay's switch (EX5b): whether the window numbers the places where plugins may extend it and says who fills each. One switch for the window, off at start and kept nowhere: it is not a setting, it is how a developer looks at the window for a while. The layer that draws
// it (`SlotOverlay.tsx`) is mounted only while this is on, so a window with it off does nothing for it but hold this object. Framework-free. Its chord is `host.extensions.slots` in the keymap (`internal/keymap/schemes/omniview.json`).

export type SlotSwitch = {
  /** Whether the overlay is on. */
  readonly on: boolean;
  /** Turns it on or off and answers what it is now. */
  readonly toggle: () => boolean;
  readonly set: (on: boolean) => void;
  /** For `useSyncExternalStore`. */
  readonly getSnapshot: () => boolean;
  readonly subscribe: (listener: () => void) => () => void;
};

export function createSlotSwitch(): SlotSwitch {
  let on = false;
  const listeners = new Set<() => void>();
  const set = (next: boolean): void => {
    if (next !== on) {
      on = next;
      for (const listener of [...listeners]) {
        listener();
      }
    }
  };

  return {
    get on() {
      return on;
    },
    toggle: () => {
      set(!on);
      return on;
    },
    set,
    getSnapshot: () => on,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
}

/** The commands' titles: the one command says what it will do now. */
export const SHOW_SLOTS = 'Show extension slots';
export const HIDE_SLOTS = 'Hide extension slots';

/** What the window says to a person who cannot see the numbers when the overlay changes. */
export const slotsAnnouncement = (on: boolean): string =>
  on
    ? 'Extension slots shown. The list of them is at the end of the window.'
    : 'Extension slots hidden.';
