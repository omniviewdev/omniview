// The editor of how a connection looks (`IdentityEditor.tsx`): which connection the window has it open for, and what it asks of the host. The host keeps the look and resolves it for every window; nothing here is kept.

import { addListener } from '../../../listen';
import type {
  IdentityEdits,
  ConnectionLooksApi,
  EditedConnection,
} from '../../../shell/connections/contracts';

export function createIdentityEdits(looks: ConnectionLooksApi): IdentityEdits {
  const listeners = new Set<() => void>();
  let edited: EditedConnection | null = null;
  const set = (next: EditedConnection | null): void => {
    edited = next;
    for (const listener of [...listeners]) {
      listener();
    }
  };
  return {
    looks,
    open: (plugin, key) => {
      if (edited?.plugin !== plugin || edited.key !== key) {
        set({ plugin, key });
      }
    },
    close: (plugin, key) => {
      if (edited?.plugin === plugin && edited.key === key) {
        set(null);
      }
    },
    subscribe: (listener) => addListener(listeners, listener),
    getSnapshot: () => edited,
  };
}
