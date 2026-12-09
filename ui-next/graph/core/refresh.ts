import { parseInstant, type AxisChange } from '@omniviewdev/kit';
import type { GraphHistoryChanges, GraphHistoryNeighbourhood, GraphHistoryVersion } from '@omniviewdev/runtime/models';
import { addressKeyOf } from '../route';

// What a read made again does with what the page already holds: whether the answer says anything the last one did not, and how the changes that came after the last answer join the changes the axis holds. Pure.

const signatures = new WeakMap<GraphHistoryNeighbourhood, string>();

/** What an answer says of the graph, which is everything but the instant it is complete up to: that moves with every read, and says nothing of the resources. */
const signatureOf = (read: GraphHistoryNeighbourhood): string => {
  let held = signatures.get(read);
  if (held === undefined) {
    held = JSON.stringify([read.nodes, read.edges, read.coverage, read.truncation]);
    signatures.set(read, held);
  }

  return held;
};

/** Whether two answers say the same of the graph. A read made again that says the same changes nothing that is drawn, and the page keeps the answer it holds. */
export const sameNeighbourhood = (a: GraphHistoryNeighbourhood, b: GraphHistoryNeighbourhood): boolean => a === b || signatureOf(a) === signatureOf(b);

const memberships = new WeakMap<GraphHistoryNeighbourhood, string>();

/**
 * Which resources an answer holds, and nothing else of them: what the changes of a range are scoped to, since the host reads them for the resources the neighbourhood holds at the start of the range and at its end. Never empty, so that "no answer yet" can be told from
 * an answer of nothing.
 */
export const membersOf = (read: GraphHistoryNeighbourhood): string => {
  let held = memberships.get(read);
  if (held === undefined) {
    held = `#${read.nodes.map((node) => addressKeyOf(node.resource.reference.address)).sort().join('\u0000')}`;
    memberships.set(read, held);
  }

  return held;
};

/** The changes of the pages of a read, things and links together, as the axis keeps them: when each happened (or was found, after a gap), and where its gap starts. */
export const entriesOf = (pages: readonly GraphHistoryChanges[]): AxisChange[] => pages.flatMap((page) => [...page.nodes, ...page.edges].map((change): AxisChange => ({ at: change.at, atGap: change.atGap })));

/** What a read of the changes after the ones held answered, and how it joins them. */
export type Tail = { readonly entries: readonly AxisChange[]; readonly settled: string; readonly scanCut: boolean };

/**
 * The changes held with the ones that came after them. The read of the tail asked for what happened after the instant the held changes were complete up to (`settled`, exclusive), so every change held after that instant is the tail's to say again: it
 * replaces them, and a change is never held twice. Nothing is made of a tail that cannot be joined to what is held, and the caller reads the whole range again: one the host cut (`cut`: it holds more than a page), one the host dated no instant for (the
 * held changes can no longer be said complete up to anything), one that is complete up to an instant before the held changes are (the host began again), and one that holds a change it found after a gap, whose own time is not known.
 */
export function joinTail(held: readonly AxisChange[], heldSettled: string, tail: readonly GraphHistoryChanges[], cut: boolean): Tail | undefined {
  const from = parseInstant(heldSettled);
  const [first] = tail;
  const settled = first === undefined ? undefined : parseInstant(first.settled ?? '');
  if (cut || from === undefined || first === undefined || settled === undefined || settled < from) {
    return undefined;
  }

  const fresh = entriesOf(tail);
  if (fresh.some((change) => change.atGap !== '')) {
    return undefined;
  }

  const kept = held.filter((change) => {
    const at = parseInstant(change.at);
    return at !== undefined && at <= from;
  });
  return { entries: [...kept, ...fresh], settled: first.settled ?? '', scanCut: tail.some((page) => page.truncation.causes.includes('scan')) };
}

/** What of a version says whether it is the one a read gave before: when it began and ended, why, and when the history noticed each after a gap. The rest of a version does not change once it ended. */
const stampOf = (version: GraphHistoryVersion): string => `${version.from}|${version.to}|${version.endReason}|${version.fromGap}|${version.toGap}`;

/**
 * The versions of a list (newest first) with the first page of it read again. The page says the newest versions as they are now, so it replaces the ones held that it reaches, and the versions held that are older than it stay: a person who read further keeps what they
 * read. `whole`: the list is that page and no more. The list held itself is answered when the page says nothing new of it, so that what is drawn of the list is not made again.
 */
export function joinVersions(held: readonly GraphHistoryVersion[], page: readonly GraphHistoryVersion[], whole: boolean): readonly GraphHistoryVersion[] {
  const oldest = page.at(-1);
  const reach = oldest === undefined ? undefined : parseInstant(oldest.from);
  const older = whole || reach === undefined ? [] : held.filter((version) => (parseInstant(version.from) ?? 0n) < reach);
  const joined = [...page, ...older];
  const same =
    joined.length === held.length &&
    joined.every((version, index) => {
      const was = held[index];
      return was !== undefined && stampOf(was) === stampOf(version);
    });
  return same ? held : joined;
}
