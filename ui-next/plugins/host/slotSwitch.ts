import type { KeyLike, Platform } from '../../shell/core/chords';

// The slot overlay's switch (EX5b): whether the window numbers the places where plugins may extend it and says who fills each. One switch for the window, off at start and kept nowhere: it is not a setting, it is how a developer looks at the window for a while. The layer that draws
// it (`SlotOverlay.tsx`) is mounted only while this is on, so a window with it off does nothing for it but hold this object. Framework-free: the chord is a function from a key event to what it asks, as the shell's other chords are (`shell/core/chords.ts`).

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
export const slotsAnnouncement = (on: boolean): string => (on ? 'Extension slots shown. The list of them is at the end of the window.' : 'Extension slots hidden.');

/**
 * The overlay's chord: Command Shift E on a Mac and Control Shift E elsewhere (`extension-runtime-v1.md`, "Extensions page, slot overlay and Plugins card": `Mod+Shift+E`). A key something else already took, an input method that is composing, Option or Alt with it (another chord; Control and Alt together is AltGr on a Windows layout, a
 * character) and the other modifier are not the chord. The physical key decides, as it does for every chord of the shell: a layout moves a letter and the key stays where it is.
 */
export function slotsChordOf(event: KeyLike, platform: Platform): boolean {
  if (event.defaultPrevented === true || event.isComposing === true || event.keyCode === 229 || event.code !== 'KeyE' || !event.shiftKey || event.altKey) {
    return false;
  }

  return platform === 'mac' ? event.metaKey && !event.ctrlKey : event.ctrlKey && !event.metaKey;
}

/** The chord as the palette shows it. */
export const slotsChordText = (platform: Platform): string => (platform === 'mac' ? '⌘⇧E' : 'Ctrl+Shift+E');
