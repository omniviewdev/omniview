// The version of Omniview this computer last ran, and what was told of its updates: what is new is told against it, also where an update came from Homebrew or an installer and no dialog was seen.
// The host keeps it, in a slot of the main window beside its session: the storage of the web view can be emptied, or never reach the disk, and state that is copied takes the slot along. Every window reads and writes that slot.

import { addListener } from '../../listen';

export type Seen = {
  readonly version: string;
  /** The version before the last update. Absent: there was none. */
  readonly from?: string;
  /** The update that brought `version` was not told yet: the window was closed before it could be. */
  readonly untold?: true;
  /** The versions that a way back came from. Its steps are not said yet: a patch of an older line can ask for something that the newer line did not. */
  readonly back?: readonly string[];
  /** The newest version that was told: after a way back, the way forward again is no news. */
  readonly newest?: string;
  /** The steps that updates brought, by the names of their changes. Kept as they were told: a later version alone does not say what somebody passed on the way to it. */
  readonly toDo?: readonly string[];
  /** Those that the person ticked. A name is one change for good. */
  readonly done: readonly string[];
};

/** The host's place for the record. */
export type SeenSlot = {
  readonly read: () => Promise<string | undefined>;
  readonly write: (text: string) => Promise<void>;
};

const names = (value: unknown): readonly string[] =>
  Array.isArray(value) ? value.filter((id) => typeof id === 'string') : [];

function parse(kept: string | undefined): Seen | undefined {
  try {
    const value: unknown = JSON.parse(kept ?? 'null');
    if (typeof value !== 'object' || value === null || !('version' in value)) {
      return undefined;
    }

    const { version, from, untold, back, newest, toDo, done } = value as Partial<
      Record<keyof Seen, unknown>
    >;
    return typeof version !== 'string'
      ? undefined
      : {
          version,
          ...(typeof from === 'string' ? { from } : {}),
          ...(untold === true ? { untold } : {}),
          ...(Array.isArray(back) ? { back: names(back) } : {}),
          ...(typeof newest === 'string' ? { newest } : {}),
          ...(Array.isArray(toDo) ? { toDo: names(toDo) } : {}),
          done: names(done),
        };
  } catch {
    return undefined;
  }
}

let slot: SeenSlot | undefined;
let isRead = false;
let last: { readonly text: string; readonly seen: Seen | undefined } | undefined;
const listeners = new Set<() => void>();

/** Where this window finds the record. Without it, what is written holds until the window closes. */
export function keepSeenIn(next: SeenSlot | undefined): void {
  if (next !== slot) {
    slot = next;
    isRead = false;
    last = undefined;
  }
}

/** The record as this window last saw it, the same object while nothing changes. */
export const readSeen = (): Seen | undefined => last?.seen;

/** Whether this window has seen what the host holds. */
export const hasReadSeen = (): boolean => slot === undefined || isRead;

function show(text: string, seen: Seen | undefined): void {
  if (last?.text === text) {
    return;
  }

  last = { text, seen };
  for (const listener of listeners) {
    listener();
  }
}

/** Reads what the host holds now. Rejects where it cannot be asked: what was told is then not known. */
export async function loadSeen(): Promise<Seen | undefined> {
  if (slot !== undefined) {
    const text = await slot.read();
    isRead = true;
    show(text ?? '', parse(text));
  }

  return last?.seen;
}

/** Answers whether the host keeps it. */
export async function writeSeen(seen: Seen): Promise<boolean> {
  const text = JSON.stringify(seen);
  isRead = true;
  show(text, seen);
  try {
    await slot?.write(text);
    return true;
  } catch (error) {
    console.warn('[whats-new] the host did not keep what was told', error);
    return false;
  }
}

let turn: Promise<unknown> = Promise.resolve();

/** A change by the person, shown at once. It is made to what the host holds by then: another window can have written since this one read. */
export async function changeSeen(apply: (seen: Seen) => Seen): Promise<void> {
  if (last?.seen !== undefined) {
    const next = apply(last.seen);
    show(JSON.stringify(next), next);
  }

  turn = turn.then(async () => {
    try {
      const kept = slot === undefined ? undefined : parse(await slot.read());
      const seen = kept === undefined ? undefined : apply(kept);
      if (seen !== undefined) {
        await writeSeen(seen);
      }
    } catch (error) {
      console.warn('[whats-new] the change could not be kept', error);
    }
  });
  await turn;
}

/** Hears a change that this window made or read. */
export function subscribeSeen(listener: () => void): () => void {
  return addListener(listeners, listener);
}
