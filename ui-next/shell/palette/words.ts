import type { Chip, Note } from '../core/palette';

// The words of the palette: what the input is called and what an empty list says. A chord is written by `chordGlyphs` (`../core/keymap/glyphs.ts`), the one helper for it.

/** What the input is called: `Search`, and where it searches while it is narrowed to a plugin and the places under it (S69). */
export function inputLabel(chips: ReadonlyArray<Pick<Chip, 'label'>>): string {
  return chips.length === 0 ? 'Search' : `Search in ${chips.map((chip) => chip.label).join(' › ')}`;
}

/** What an empty list says above its suggestions: the query that matched nothing in the mock's quotes, or that there is nothing yet. */
export function noteText(note: Note | undefined): string {
  if (note === undefined) {
    return '';
  }

  return note.type === 'no-results' ? `No results for “${note.query}”` : 'Nothing to show yet';
}
