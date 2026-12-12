import type { StatusRefinement } from '@omniviewdev/kit';

/** The fixture plugin distinguishes a repeated startup failure from other errors. */
export const REPEATED_STARTUP_FAILURE: StatusRefinement = {
  owner: 'fixture-a-ok',
  id: 'status-crashloop',
  refines: 'status-error',
  defaults: { dark: '#E08FA4', light: '#9C325F' },
};
