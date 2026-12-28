import type { AxisChange } from '@omniviewdev/kit';
import type { GraphKit } from './kit';
import type { ReadChanges, ReadNeighbourhood, ReadVersion } from './read';

// What a read made again does with what a page already holds: whether the answer says anything the last one did not, how the changes that came after the last answer join the changes the axis holds, and what instant an answer is complete up to. Pure. The kit's function that reads an instant is the caller's (`GraphKit`): this module imports nothing of the kit but types.

type Fields = Readonly<Record<string, unknown>>;

/** Compare decoded JSON without building a second copy of the answer. Fact maps have no order, even inside a fact. Array order matters: edges index the node list. */
function sameValue(a: unknown, b: unknown): boolean {
  if (a === b) {
    return true;
  }

  if (Array.isArray(a)) {
    if (!Array.isArray(b) || a.length !== b.length) {
      return false;
    }

    for (let index = 0; index < a.length; index++) {
      if (!sameValue(a[index], b[index])) {
        return false;
      }
    }

    return true;
  }

  if (
    a === null ||
    typeof a !== 'object' ||
    b === null ||
    typeof b !== 'object' ||
    Array.isArray(b)
  ) {
    return false;
  }

  // Only JSON objects remain. An optional field left undefined by a generated class is absent on the wire.
  const left = a as Fields;
  const right = b as Fields;
  let fields = 0;
  for (const key in left) {
    if (Object.hasOwn(left, key) && left[key] !== undefined) {
      if (!Object.hasOwn(right, key) || !sameValue(left[key], right[key])) {
        return false;
      }

      fields++;
    }
  }

  for (const key in right) {
    if (Object.hasOwn(right, key) && right[key] !== undefined) {
      fields--;
    }
  }

  return fields === 0;
}

/** Whether two answers say the same of the graph. The instant an answer is complete up to moves with every read and says nothing of the resources. */
export const sameNeighbourhood = (a: ReadNeighbourhood, b: ReadNeighbourhood): boolean =>
  a === b ||
  (sameValue(a.nodes, b.nodes) &&
    sameValue(a.edges, b.edges) &&
    sameValue(a.coverage, b.coverage) &&
    sameValue(a.truncation, b.truncation));

const memberships = new WeakMap<ReadNeighbourhood, string>();

/**
 * Which resources an answer holds, and nothing else of them: what the changes of a range are scoped to, since the host reads them for the resources the neighbourhood holds at the start of the range and at its end. Never empty, so that "no answer yet" can be told from
 * an answer of nothing. A stub stands for no resource, so it is not one of them.
 */
export const membersOf = (read: ReadNeighbourhood): string => {
  let held = memberships.get(read);
  if (held === undefined) {
    const keys: string[] = [];
    for (const { resource } of read.nodes) {
      if (resource.reference !== undefined && resource.reference !== null) {
        keys.push(resource.addressKey);
      }
    }

    held = `#${keys.sort().join('\u0000')}`;
    memberships.set(read, held);
  }

  return held;
};

/**
 * The instant an answer is complete up to, in milliseconds since 1970, or nothing when the host names none. It is not the clock: how far behind the clock it is says how long the history holds changes. A page that follows the live state is as of it, and it moves
 * when the page reads and never by itself.
 */
export function settledMillis(
  read: Pick<ReadNeighbourhood, 'settled'>,
  kit: Pick<GraphKit, 'parseInstant'>,
): number | undefined {
  const micros = read.settled === undefined ? undefined : kit.parseInstant(read.settled);
  return micros === undefined ? undefined : Number(micros / 1000n);
}

/** The changes of the pages of a read, things and links together, as the axis keeps them: when each happened (or was found, after a gap), and where its gap starts. */
export const axisChangesOf = (pages: readonly ReadChanges[]): AxisChange[] =>
  pages.flatMap((page) =>
    [...page.nodes, ...page.edges].map((change): AxisChange => ({
      at: change.at,
      atGap: change.atGap,
    })),
  );

/** What a read of the changes after the ones held answered, and how it joins them. */
export type ChangesTail = {
  readonly entries: readonly AxisChange[];
  readonly settled: string;
  readonly scanCut: boolean;
};

/**
 * The changes held with the ones that came after them. The read of the tail asked for what happened after the instant the held changes were complete up to (`settled`, exclusive), so every change held after that instant is the tail's to say again: it
 * replaces them, and a change is never held twice. Nothing is made of a tail that cannot be joined to what is held, and the caller reads the whole range again: one the host cut (`cut`: it holds more than a page), one the host dated no instant for (the
 * held changes can no longer be said complete up to anything), one that is complete up to an instant before the held changes are (the host began again), and one that holds a change it found after a gap, whose own time is not known.
 */
export function joinTail(
  held: readonly AxisChange[],
  heldSettled: string,
  tail: readonly ReadChanges[],
  cut: boolean,
  kit: Pick<GraphKit, 'parseInstant'>,
): ChangesTail | undefined {
  const from = kit.parseInstant(heldSettled);
  const [first] = tail;
  const settled = first === undefined ? undefined : kit.parseInstant(first.settled ?? '');
  if (cut || from === undefined || first === undefined || settled === undefined || settled < from) {
    return undefined;
  }

  const fresh = axisChangesOf(tail);
  if (fresh.some((change) => change.atGap !== '')) {
    return undefined;
  }

  const kept = held.filter((change) => {
    const at = kit.parseInstant(change.at);
    return at !== undefined && at <= from;
  });
  return {
    entries: [...kept, ...fresh],
    settled: first.settled ?? '',
    scanCut: tail.some((page) => page.truncation.causes.includes('scan')),
  };
}

/** What of a version says whether it is the one a read gave before: when it began and ended, why, and when the history noticed each after a gap. The rest of a version does not change once it ended. */
const stampOf = (version: ReadVersion): string =>
  `${version.from}|${version.to}|${version.endReason}|${version.fromGap}|${version.toGap}`;

/**
 * The versions of a list (newest first) with the first page of it read again. The page says the newest versions as they are now, so it replaces the ones held that it reaches, and the versions held that are older than it stay: a person who read further keeps what they
 * read. `whole`: the list is that page and no more. The list held itself is answered when the page says nothing new of it, so that what is drawn of the list is not made again.
 */
export function joinVersions<Version extends ReadVersion>(
  held: readonly Version[],
  page: readonly Version[],
  whole: boolean,
  kit: Pick<GraphKit, 'parseInstant'>,
): readonly Version[] {
  const oldest = page.at(-1);
  const reach = oldest === undefined ? undefined : kit.parseInstant(oldest.from);
  const older =
    whole || reach === undefined
      ? []
      : held.filter((version) => (kit.parseInstant(version.from) ?? 0n) < reach);
  const joined = [...page, ...older];
  const same =
    joined.length === held.length &&
    joined.every((version, index) => {
      const was = held[index];
      return was !== undefined && stampOf(was) === stampOf(version);
    });
  return same ? held : joined;
}
