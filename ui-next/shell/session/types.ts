import type { PersistedPanel } from '../core/panel';
import type { PersistedTabs } from '../core/tabs';

// What a window saves of itself, and the place it saves it in. The tab model and the panel model each have a document of their own (versioned, migratable, repaired rather than discarded); this
// one wraps the two with the choice no model owns (whether the Terminal tool exposes its output to a screen reader), and has a version of its own.

/** The version of the wrapper. A change to the tab model's or the panel model's part is migrated in that part, not here. Version 2 added the Terminal tool's screen reader choice, version 3 dropped the rail's. */
export const SESSION_VERSION = 3;

export type PersistedSession = {
  readonly version: typeof SESSION_VERSION;
  /** The tab model's document: the tabs in strip order and the one on screen. */
  readonly tabs: PersistedTabs;
  /** The panel model's document: whether it is open, its height, its tool, the tool's session, and the identity of each session. */
  readonly panel: PersistedPanel;
  /** Whether the Terminal tool exposes its output to a screen reader (the emulator's screen reader mode), as the person chose it. Off until they do. */
  readonly terminalScreenReader: boolean;
  /** The sets of connections that tabs name by an id (`plugins/host/together/sets.ts`, which reads them). Absent: none. A build that does not know them saves the session without them, and then none of those tabs comes back. */
  readonly sets?: readonly unknown[] | undefined;
};

/** A yes or no the window holds that no model owns, in the shape `useSyncExternalStore` takes (the models' stores have it too): the host sets it and the session listens to it. */
export type FlagSource = {
  readonly getSnapshot: () => boolean;
  readonly subscribe: (listener: () => void) => () => void;
};

/**
 * A place to keep the session as text: one for each window. `read` answers `undefined` when nothing was saved, and rejects when the place cannot be read (what it holds is then not known).
 * `write` replaces the session. `keep` puts text aside under a name that no later `write` replaces: what a session that cannot be used becomes, so it is never deleted.
 */
export type SessionStorage = {
  readonly read: () => Promise<string | undefined>;
  readonly write: (text: string) => Promise<void>;
  readonly keep: (name: string, text: string) => Promise<void>;
};
