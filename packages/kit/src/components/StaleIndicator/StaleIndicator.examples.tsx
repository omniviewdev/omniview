import { StaleIndicator } from '@omniviewdev/kit';

/** The mark by itself, drawn at once (`graceMs={0}`): the warning glyph and nothing else, named and explained by its label, which the tooltip shows on hover and on keyboard focus. */
export const Default = () => (
  <StaleIndicator
    label="Items may be out of date. Showing the last results received. Refresh to update."
    graceMs={0}
  />
);
