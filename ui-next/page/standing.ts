import type { ListStanding } from '@omniviewdev/runtime/api';
import { createContext } from 'react';

/** What the host says of the list that a page draws (`useListStanding`): the page's own hook is not told. */
export const StandingContext = createContext<ListStanding | undefined>(undefined);

/** One read of a source serves those who refresh it within this time (the host's `sourceRunRefreshInterval`), and a moment for the way. */
const SHARED_MS = 5500;

/** Whether the rows were confirmed for a refresh that was asked at `asked`. A list that nobody dates says nothing against it. */
export const confirmedFor = (standing: ListStanding | undefined, asked: number): boolean =>
  standing?.confirmedAt === undefined || standing.confirmedAt >= asked - SHARED_MS;

/** What the person may not list, in words, or nothing. */
export function refusedWords(
  title: string,
  standing: ListStanding | undefined,
): string | undefined {
  const values = [...new Set((standing?.refused ?? []).flatMap((one) => one.values))].toSorted();
  if (values.length === 0) {
    return undefined;
  }

  const more = Math.max(0, ...(standing?.refused ?? []).map((one) => one.more));
  const named = more === 0 ? values : [...values, `${String(more)} more`];
  const last = named.pop() ?? '';
  return `You may not list ${title} in ${named.length === 0 ? last : `${named.join(', ')} and ${last}`}.`;
}
