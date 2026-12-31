import type { ListStanding } from '@omniviewdev/runtime/api';
import { createContext } from 'react';

/** What the host says of the list that a page draws (`useListStanding`): the page's own hook is not told. */
export const StandingContext = createContext<ListStanding | undefined>(undefined);

/** One read of a list that is not followed serves those who refresh it within this time (the host's `sourceRunRefreshInterval`), and a moment for the way. A list that is followed is asked for each press. */
const SHARED_MS = 5500;

/** Whether the rows were confirmed for a refresh that was asked at `asked`. A list that nobody dates says nothing against it. */
export const confirmedFor = (standing: ListStanding | undefined, asked: number): boolean =>
  standing?.confirmedAt === undefined ||
  standing.confirmedAt >= asked - (standing.readOnce === true ? SHARED_MS : 0);

/** How many values are named. */
const NAMED = 4;

/** What the person may not list, in words, or nothing. */
export function refusedWords(
  title: string,
  standing: ListStanding | undefined,
): string | undefined {
  const values = [...new Set((standing?.refused ?? []).flatMap((one) => one.values))].toSorted();
  const untold = Math.max(0, ...(standing?.refused ?? []).map((one) => one.more));
  if (values.length === 0) {
    // Too many are refused to tell which of them the page shows.
    return untold === 0 ? undefined : `You may not list ${title} in a part of what is chosen.`;
  }

  const more = untold + Math.max(0, values.length - NAMED);
  const named = values.slice(0, NAMED);
  if (more > 0) {
    named.push(`${String(more)} more`);
  }

  const last = named.pop() ?? '';
  return `You may not list ${title} in ${named.length === 0 ? last : `${named.join(', ')} and ${last}`}.`;
}
