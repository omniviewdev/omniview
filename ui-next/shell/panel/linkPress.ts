import type { LinkActivation } from '@omniviewdev/kit';

/** A plain press of a button that opens a page, told to a link as a click of it would be. */
export const PRESS: LinkActivation = {
  type: 'click',
  button: 0,
  metaKey: false,
  ctrlKey: false,
  shiftKey: false,
  altKey: false,
};
