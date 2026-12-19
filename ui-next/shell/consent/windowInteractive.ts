import { useSyncExternalStore } from 'react';

// Whether the main window's first page has drawn something meaningful (`startupSettled` in main.tsx): the consent sheet counts its 10 s from then.

export type InteractiveGate = {
  readonly settle: () => void;
  readonly subscribe: (listener: () => void) => () => void;
  readonly get: () => boolean;
};

export function createInteractiveGate(): InteractiveGate {
  let settled = false;
  const listeners = new Set<() => void>();
  return {
    settle: () => {
      if (!settled) {
        settled = true;
        for (const listener of listeners) {
          listener();
        }
      }
    },
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    get: () => settled,
  };
}

/** The main window's gate. */
export const windowInteractive = createInteractiveGate();

export function useInteractive(gate: InteractiveGate = windowInteractive): boolean {
  return useSyncExternalStore(gate.subscribe, gate.get);
}
