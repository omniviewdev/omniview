/**
 * What the token pages say that Kit's source does not. The manifest has a comment above most groups of colour roles, which the
 * Tokens page prints; these are the groups it has none for. The build fails for a group with no description in either place,
 * and for a spacing step with no note.
 */
export const tokenGroupNotes: Readonly<Record<string, string>> = {
  icon: 'The ink of a glyph: at rest, disabled and active.',
  border:
    'Hairlines and outlines: between planes, around popups and controls, on disabled controls and on raised edges.',
  selection: 'The fill of a selected row: while its view has the focus and while it does not.',
  tab: 'The fill and border of a tab, selected and not.',
  segment:
    'A segmented control: its fill and border, and the fill of the segment that has the focus.',
  syntax:
    'The colours of code: keywords, strings, numbers, comments, functions and the rest, in the editor and in code blocks.',
  identity:
    'The fills of an identity tile, one for each visual tone and all of one luminance, and the ink on them. A theme does not set them.',
  elevation: 'The ink of every shadow.',
};

/** What each step of the spacing scale is for: the manifest says it in a paragraph that does not parse. */
export const spacingNotes: Readonly<Record<number, string>> = {
  2: 'A hairline adjustment inside a component.',
  4: 'The gap between an icon and its text.',
  6: 'The gap between a label and its control.',
  8: 'The gap between related items.',
  12: 'The inset of a pane, and the gap between rows.',
  16: 'The gap between independent controls.',
  20: 'The gap between unrelated groups.',
  24: 'The largest step.',
};
