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
