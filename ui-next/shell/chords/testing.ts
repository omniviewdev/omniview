import { HOST_SCOPE, type HostSnapshot } from '../settings/model/types';
import { createHostDocument, type HostDocument, type HostDocumentClient } from '../settings/hostDocument';
import { decodeDocument, EMPTY_DOCUMENT, encodeDocument, type KeymapDocument } from '../core/keymap/document';
import type { Platform } from '../core/chords';
import { createKeymapBindings, KEYMAP_CODEC, type KeymapBindings } from './bindings';

// Test support only: nothing in the product imports this file. A host that keeps the `keymap` category in memory and takes a write the way `internal/settings/keymap.go` does: only the next revision.

export type MemoryHost = {
  readonly client: HostDocumentClient;
  /** What the host holds now. */
  readonly text: () => string;
  readonly document: () => KeymapDocument;
  /** How many writes the host took. */
  readonly commits: () => number;
  /** Another window's write: the next revision of the document `edit` makes of what the host holds, told to every listener. */
  readonly write: (edit: (latest: KeymapDocument) => KeymapDocument) => void;
  /** Holds every write until `release`, as a slow host does. */
  readonly hold: () => () => void;
};

export function memoryHost(initial: KeymapDocument = EMPTY_DOCUMENT): MemoryHost {
  let text = encodeDocument(initial);
  let commits = 0;
  let gate: Promise<void> | undefined;
  const listeners = new Set<() => void>();
  const snapshot = (): HostSnapshot => ({
    categories: { keymap: { id: 'keymap', label: 'Keyboard', description: '', icon: '', settings: { bindings: { id: 'bindings', label: '', description: '', type: 'text', value: text } } } },
  });
  const held = (): KeymapDocument => decodeDocument(text) ?? EMPTY_DOCUMENT;
  const tell = (): void => {
    for (const listener of [...listeners]) {
      listener();
    }
  };

  return {
    client: {
      snapshot: async () => snapshot(),
      commit: async (_scope, values) => {
        await gate;
        const next = decodeDocument(values['keymap.bindings']);
        if (next?.revision !== held().revision + 1) {
          throw new Error('refused');
        }

        text = encodeDocument(next);
        commits += 1;
        tell();
        return { snapshot: snapshot(), applied: true, uncertain: false, message: '' };
      },
      onChanged: (listener) => {
        const changed = (): void => {
          listener(HOST_SCOPE);
        };

        listeners.add(changed);
        return () => {
          listeners.delete(changed);
        };
      },
      onReconnect: undefined,
    },
    text: () => text,
    document: held,
    commits: () => commits,
    write: (edit) => {
      const next = edit(held());
      text = encodeDocument({ ...next, revision: held().revision + 1 });
      commits += 1;
      tell();
    },
    hold: () => {
      let release: () => void = () => undefined;
      gate = new Promise<void>((resolve) => {
        release = resolve;
      });
      return () => {
        gate = undefined;
        release();
      };
    },
  };
}

/** A window's store over a host in memory, read once: the first answer has arrived. */
export async function memoryBindings(options: { readonly host?: MemoryHost; readonly platform?: Platform; readonly nativeWindow?: boolean } = {}): Promise<{ readonly bindings: KeymapBindings; readonly host: MemoryHost; readonly document: HostDocument<KeymapDocument> }> {
  const host = options.host ?? memoryHost();
  const document = createHostDocument(host.client, KEYMAP_CODEC);
  const bindings = createKeymapBindings(document, { platform: options.platform ?? 'mac', nativeWindow: options.nativeWindow ?? true });
  await bindings.settled();
  return { bindings, host, document };
}
