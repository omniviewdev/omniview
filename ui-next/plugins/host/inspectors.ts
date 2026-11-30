import type { AdmittedRecord } from './inspectRecord';

// The quick view each tab's custom page shows (LH4c, `CustomPageContextV1.inspector`): at most one for a tab, held for the page instance that showed it. The window reads the one of the tab on screen and draws it in the shell's right region (`QuickView`, `PluginHost`); nothing here
// knows what a record says. Framework-free, like `published.ts`: React reads it through `useSyncExternalStore`. A record holds the page's own callbacks, so it is never compared by content: a record shown again is a new one, and a held reference that is not the one on screen is a callback a
// page left behind.

/** A quick view on screen: its record, what ends it as the person does, and whether it is still the one on screen. */
export type QuickViewHeld = {
  readonly record: AdmittedRecord;
  /** The person closed it (Close, Escape inside it, a window too narrow to draw it): it is dropped first, and then the page's `onClose` is called. A quick view that is no longer the one on screen does nothing. */
  readonly close: () => void;
  /** Whether this is still the quick view on screen: what the page's own callbacks (the primary command, `onClose`) are held to. */
  readonly live: () => boolean;
};

export class Inspectors {
  readonly #held = new Map<string, QuickViewHeld & { readonly owner: symbol }>();
  readonly #listeners = new Set<() => void>();

  /** The quick view of the tab, if it has one. The same object until it is replaced or dropped. */
  get = (tab: string): QuickViewHeld | undefined => this.#held.get(tab);

  subscribe = (listener: () => void): (() => void) => {
    this.#listeners.add(listener);
    return () => {
      this.#listeners.delete(listener);
    };
  };

  /** Holds `record` for the tab, in place of the one it had. `owner` is the page instance that shows it: only that page can drop it. */
  show(tab: string, owner: symbol, record: AdmittedRecord): void {
    const held: QuickViewHeld & { readonly owner: symbol } = {
      owner,
      record,
      live: () => this.#held.get(tab) === held,
      close: () => {
        if (held.live()) {
          this.drop(tab, owner);
          record.onClose?.();
        }
      },
    };
    this.#held.set(tab, held);
    this.#tell();
  }

  /** Takes the tab's quick view away, if `owner` is the page that showed it: no call of `onClose`. */
  drop(tab: string, owner: symbol): void {
    if (this.#held.get(tab)?.owner === owner) {
      this.#held.delete(tab);
      this.#tell();
    }
  }

  #tell(): void {
    for (const listener of [...this.#listeners]) {
      listener();
    }
  }
}
