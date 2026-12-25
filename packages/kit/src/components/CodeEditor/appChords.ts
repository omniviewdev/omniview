// The chords the application keeps in every editor. The application says them (`setEditorAppChords`), and the editors' engine then holds nothing on them: a press is the application's, as where no editor has the keys. This module has no
// engine in it, so that saying them loads none.

let held: readonly string[] = [];
const listeners = new Set<() => void>();

/**
 * Says which chords are the application's in every editor of the window, in the notation of `chordGlyphs` (`Mod+K`, `Control+Shift+]`): an editor's own command on one of them, and every two-stroke command that begins with it, is taken off.
 * Each call replaces the last.
 */
export function setEditorAppChords(chords: readonly string[]): void {
  held = chords;
  for (const listener of listeners) {
    listener();
  }
}

/** Runs `listener` with the chords now and at each change. */
export function followEditorAppChords(listener: (chords: readonly string[]) => void): () => void {
  const changed = () => {
    listener(held);
  };

  listeners.add(changed);
  changed();
  return () => {
    listeners.delete(changed);
  };
}
