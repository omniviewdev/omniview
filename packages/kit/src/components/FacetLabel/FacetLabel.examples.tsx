import { FacetLabel, Stack } from '@omniviewdev/kit';

/** A plain identity does not reserve a glyph slot. */
export const Plain = () => <FacetLabel>Owner</FacetLabel>;

/** A category and a status can share a row without inventing a second status color or glyph. */
export const CategoryAndState = () => (
  <Stack direction="row" gap={8}>
    <FacetLabel visual={{ icon: 'layers', tone: 'blue' }}>Category</FacetLabel>
    <FacetLabel visual={{ role: 'progress', queued: true }}>Queued</FacetLabel>
    <FacetLabel visual={{ role: 'error' }}>Failed</FacetLabel>
  </Stack>
);
