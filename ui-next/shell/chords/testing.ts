import { useLayoutEffect } from 'react';
import type { Platform } from '../core/chords';
import {
  decodeDocument,
  EMPTY_DOCUMENT,
  type ActionEntry,
  type KeymapDocument,
} from '../core/keymap/document';
import {
  createHostDocument,
  type HostDocument,
  type HostDocumentClient,
} from '../settings/hostDocument';
import type { HostCommit, HostSnapshot } from '../settings/model/types';
import {
  createKeymapBindings,
  installKeymap,
  KEYMAP_DOCUMENT,
  type KeymapBindings,
} from './bindings';

// Test support only: nothing in the product imports this file. A host that keeps the `keymap` category in memory and decides a commit as `internal/settings/keymap.go` does: a JSON object of version 2 with the active scheme and the schemes a person made, whose
// revision is the stored one plus one. A refusal reaches the window as a rejected commit with no code, as it does there, and a commit is told to every window's `onChanged` with the category it wrote to, as the host's `settings/changed` is.

export type MemoryHost = {
  /** One window's client of the host. */
  readonly client: HostDocumentClient;
  /** What the host holds now, as the text of the setting. */
  readonly text: () => string;
  /** The same, as the window reads it. */
  readonly document: () => KeymapDocument;
  /** How many commits the host took. */
  readonly commits: () => number;
  /** How many times a window asked the host for its snapshot. */
  readonly reads: () => number;
  /** Another window's write: the document `edit` makes of what the host holds, as the next revision, told to every listener. */
  readonly write: (edit: (latest: KeymapDocument) => KeymapDocument) => void;
  /** A commit that wrote to other categories than the keymap's: every window is told, as the host tells them. */
  readonly elsewhere: (categories: readonly string[]) => void;
  /** Holds every write until `release`, as a slow host does. */
  readonly hold: () => () => void;
};

/** What the host answers to a refused commit: the words of the real one, which carry no code. */
const REFUSED = 'Settings could not be saved. Check the values and try again.';

const textOf = (revision: number, document: KeymapDocument): string =>
  JSON.stringify({ version: 2, revision, active: document.active, schemes: document.schemes });

/** Command bindings as entries of the scheme `custom`. */
export type CustomEntry =
  | { readonly kind: 'command'; readonly command: string; readonly chord: string | null }
  | ActionEntry;

/** A document with one user scheme, `custom`, based on the root scheme and active: for a test that needs a person's own choices. */
export const customDocument = (...entries: readonly CustomEntry[]): KeymapDocument => ({
  version: 2,
  active: 'custom',
  schemes: [
    {
      id: 'custom',
      title: 'Custom',
      parent: 'omniview',
      bindings: entries.flatMap((entry) =>
        entry.kind === 'command'
          ? [{ command: entry.command, chords: entry.chord === null ? [] : [entry.chord] }]
          : [],
      ),
      actions: entries.filter((entry): entry is ActionEntry => entry.kind === 'action'),
    },
  ],
});

export function memoryHost(initial: KeymapDocument = EMPTY_DOCUMENT): MemoryHost {
  let revision = 0;
  let text = textOf(revision, initial);
  let commits = 0;
  let reads = 0;
  let gate: Promise<void> | undefined;
  const listeners = new Set<(categories: readonly string[]) => void>();
  const snapshot = (): HostSnapshot => ({
    categories: {
      keymap: {
        id: 'keymap',
        label: 'Keyboard',
        description: '',
        icon: '',
        settings: {
          bindings: { id: 'bindings', label: '', description: '', type: 'text', value: text },
        },
      },
    },
  });
  const held = (): KeymapDocument => decodeDocument(JSON.parse(text)) ?? EMPTY_DOCUMENT;
  const tell = (categories: readonly string[]): void => {
    queueMicrotask(() => {
      for (const listener of [...listeners]) {
        listener(categories);
      }
    });
  };

  return {
    client: {
      snapshot: async () => {
        reads += 1;
        return snapshot();
      },
      commit: async (values): Promise<HostCommit> => {
        await gate;
        const proposed = values['keymap.bindings'];
        const parsed: unknown = typeof proposed === 'string' ? JSON.parse(proposed) : undefined;
        if (
          typeof parsed !== 'object' ||
          parsed === null ||
          !('revision' in parsed) ||
          parsed.revision !== revision + 1 ||
          !('version' in parsed) ||
          parsed.version !== 2 ||
          !('active' in parsed) ||
          typeof parsed.active !== 'string' ||
          !('schemes' in parsed) ||
          !Array.isArray(parsed.schemes)
        ) {
          throw new Error(REFUSED);
        }

        revision += 1;
        text = proposed as string;
        commits += 1;
        tell(['keymap']);
        return { snapshot: snapshot(), applied: true, uncertain: false, message: '' };
      },
      onChanged: (listener) => {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
      onReconnect: () => () => undefined,
    },
    text: () => text,
    document: held,
    commits: () => commits,
    reads: () => reads,
    write: (edit) => {
      revision += 1;
      text = textOf(revision, edit(held()));
      commits += 1;
      tell(['keymap']);
    },
    elsewhere: tell,
    hold: () => {
      const closed = Promise.withResolvers<void>();
      gate = closed.promise;
      return () => {
        gate = undefined;
        closed.resolve();
      };
    },
  };
}

/** What `PluginHost` does where a window starts: the store is the window's keymap for as long as the component that calls this is mounted. */
export function useWindowKeymap(bindings: KeymapBindings): void {
  useLayoutEffect(() => installKeymap(window, bindings), [bindings]);
}

/** A window's store over a host in memory, read once: the host's first answer has arrived. */
export async function memoryBindings(
  options: {
    readonly host?: MemoryHost;
    readonly platform?: Platform;
    readonly nativeWindow?: boolean;
  } = {},
): Promise<{
  readonly bindings: KeymapBindings;
  readonly host: MemoryHost;
  readonly document: HostDocument;
}> {
  const host = options.host ?? memoryHost();
  const document = createHostDocument(host.client, KEYMAP_DOCUMENT);
  const bindings = createKeymapBindings(document, {
    platform: options.platform ?? 'mac',
    nativeWindow: options.nativeWindow ?? true,
  });
  await document.read();
  return { bindings, host, document };
}
