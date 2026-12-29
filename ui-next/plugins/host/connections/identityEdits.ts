// The editor of how a connection looks (`IdentityEditor.tsx`): which connection the window has it open for, and what it asks of the host. The host keeps the look and resolves it for every window; nothing here is kept.

/** What a person chose for a connection, as the host keeps it: letters, a glyph or an image, one of them at most, and a colour. What is absent was not chosen. `mask`: the image is a glyph of the person's own. */
export type ConnectionLook = {
  readonly letters?: string | undefined;
  readonly icon?: string | undefined;
  readonly asset?: string | undefined;
  readonly mask?: boolean | undefined;
  readonly tone?: LookTone | undefined;
};

export type LookTone = 'blue' | 'purple' | 'teal' | 'pink' | 'neutral' | 'orange' | 'green' | 'red';

/** How something is drawn, as the kit's `Avatar` takes it. */
export type LookStyle = {
  readonly letters?: string | undefined;
  readonly icon?: string | undefined;
  readonly src?: string | undefined;
  readonly mode?: 'mask' | 'image' | undefined;
  readonly tone?: LookTone | undefined;
};

export type ConnectionLookState = {
  /** The name a person gave the connection; empty or absent: none. */
  readonly name?: string | undefined;
  readonly look: ConnectionLook;
  /** The address of the image of `look`. */
  readonly src?: string | undefined;
  /** How the connection is drawn with nothing chosen, under the name that was asked about. */
  readonly default: LookStyle;
  /** Another for every other `look`: a change says which one it replaces. */
  readonly revision: string;
};

/** What a person changed. A member that is absent was not changed, and stays as it is now, whoever changed it. */
export type IdentityChange = {
  /** Empty: the connection has its own name back. */
  readonly name?: string | undefined;
  /** The name that `name` replaces, empty for the connection's own. */
  readonly was?: string | undefined;
  readonly look?: ConnectionLook | undefined;
  /** That of the look that `look` replaces. */
  readonly revision: string;
};

/** The host's calls about looks. They are the host's own and are given to no plugin. */
export type ConnectionLooksApi = {
  /** `name` is the name the default is asked for; empty asks for the one the connection's source gave it. */
  readonly read: (plugin: string, key: string, name: string) => Promise<ConnectionLookState>;
  /** Saves all of a change, or nothing of it. Answers `null` once it is saved, and the name and the look as they are now where another window changed it meanwhile: nothing is saved then. */
  readonly save: (
    plugin: string,
    key: string,
    change: IdentityChange,
  ) => Promise<ConnectionLookState | null>;
  /** Takes a colour that a plugin kept for a connection, where the person chose none (`ConnectionsHostV1.offerTone`). */
  readonly offerTone: (plugin: string, key: string, tone: LookTone) => Promise<unknown>;
  /** Stores an image (base64) and answers its id and address. The host decodes and draws it anew. */
  readonly put: (
    name: string,
    base64: string,
  ) => Promise<{ readonly id: string; readonly src: string }>;
};

/** The connection the editor is open for. */
export type EditedConnection = { readonly plugin: string; readonly key: string };

export type IdentityEdits = {
  readonly looks: ConnectionLooksApi;
  readonly open: (plugin: string, key: string) => void;
  /** Closes the editor of this connection; one that is open for another stays. */
  readonly close: (plugin: string, key: string) => void;
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => EditedConnection | null;
};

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
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    getSnapshot: () => edited,
  };
}
