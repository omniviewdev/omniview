import type { Route } from '../../core/tabs/types';

/** The page of the operations among the host's: every one of them, or with `id` the one. `name` is what its tab says. */
export const OPERATIONS_PAGE = 'operations';

const textOf = ({ params }: Route, key: string): string | undefined => {
  const value = params[key];
  return typeof value === 'string' && value !== '' ? value : undefined;
};

export const runOf = (route: Route): string | undefined => textOf(route, 'id');
export const runNameOf = (route: Route): string | undefined => textOf(route, 'name');
