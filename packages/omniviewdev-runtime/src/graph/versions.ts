import type {
  DiffCell,
  DiffEnd,
  DiffGroup,
  DiffRecord,
  DiffRecordsResult,
  DiffRow,
  DiffUnchangedItem,
  HistoryChangeKind,
  HistoryChip,
  HistoryRow,
  TimeSpan,
} from '@omniviewdev/kit';
import type { GraphKit } from './kit';
import type { ReadCoverageResult, ReadDetails, ReadVersion } from './read';
import { recordedOfVersion, versionAt, type RecordedVersion } from './recorded';

// What the History view draws, worked out from the versions of one resource that the host read: the rows of the list (a version, the removal that ended it, a stretch in which nothing was observed, the start of the history) and what one row
// says in full (what was recorded, and what differs from the version before). Pure: the same versions give the same rows. The words are the caller's (`VersionWords`), and so are the kit's functions that it calls, for the time of a version and for what differs
// between two records (`GraphKit`): this module says none of the words, and names the kit's types without importing the kit.
//
// A version's neighbour is the one that follows it in the list, which is the older one: the host gives versions newest first. A version says why it began from how that neighbour ended (`cause`), and what changed from the two. Where the neighbour has
// not been read yet (the list holds a page and more exist) the version is `unread`: it is not called the first one, and it is not compared with what is not there.

/** What the rows and the comparisons of versions say in words. A person's words are the host's and each plugin's own, never this package's. */
export type VersionWords = {
  /** The headline of a row of the list, from what began the version: what changed in it is the chips. */
  readonly firstRecorded: string;
  readonly returned: string;
  readonly recreated: string;
  readonly changed: string;
  readonly removed: string;
  readonly noLongerListed: string;
  /** The chips of a row: what changed in a fact of the details, and in a label. */
  readonly chip: {
    readonly added: (key: string) => string;
    readonly removed: (key: string) => string;
    readonly changed: (key: string, from: string, to: string) => string;
    readonly changedKey: (key: string) => string;
  };
  readonly chipLabel: {
    readonly added: (key: string) => string;
    readonly removed: (key: string) => string;
    readonly changedKey: (key: string) => string;
  };
  readonly chipLabels: (count: number) => string;
  readonly chipByName: (count: number) => string;
  readonly chipDetails: (count: number) => string;
  /** Why nothing was observed, as the name of a gap in the list says it for assistive technology. */
  readonly gapReason: string;
  readonly groupDetails: string;
  readonly groupLabels: string;
  /** The ends of the comparison of a version with the one before it, and of a removed resource's last version with its removal. */
  readonly earlierVersion: string;
  readonly thisVersion: string;
  readonly lastVersion: string;
  readonly removedEnd: string;
  /** What stands in the place of the value of a label that the history holds by its key alone. */
  readonly byNameOnly: string;
  /** The ends of the comparison of one resource at two times: the earlier, the later, and the later when it is now. */
  readonly compare: { readonly endA: string; readonly endB: string; readonly endNow: string };
};

/** Why a version began, from how the one before it ended. `first`: nothing was recorded before it. `returned`: the resource was removed or no longer listed, and came back. `recreated`: the same name came back as another object. `unread`: the one before it is on a page that was not read. */
export type VersionCause = 'first' | 'changed' | 'returned' | 'recreated' | 'unread';

/** A version of the list, with the one before it. */
export type VersionEntry = {
  readonly kind: 'version';
  readonly id: string;
  readonly version: ReadVersion;
  readonly previous: ReadVersion | undefined;
  readonly cause: VersionCause;
};

/** The end of a version that was the end of the resource: removed, or no longer listed. It stands in the list at the time it ended, as a row of its own. */
export type RemovalEntry = {
  readonly kind: 'removal';
  readonly id: string;
  readonly last: ReadVersion;
};

export type VersionRowEntry = VersionEntry | RemovalEntry;

/** The rows of the list in the order they are drawn, newest first, and what each version and removal row stands for. */
export type VersionRows = {
  readonly rows: readonly HistoryRow[];
  readonly entries: ReadonlyMap<string, VersionRowEntry>;
};

/** The most rows of a group the page compares in full: the rest are counted, and the group says how many it left out. */
const GROUP_ROWS = 50;

const versionId = (version: ReadVersion): string => `v:${version.from}`;
const removalId = (version: ReadVersion): string => `r:${version.to}`;

/** The resource went: the source said it was removed, or an exhaustive listing no longer named it. */
const isGone = (version: ReadVersion): boolean =>
  version.to !== '' && (version.endReason === 'removed' || version.endReason === 'absent');

function causeOf(previous: ReadVersion | undefined, complete: boolean): VersionCause {
  if (previous === undefined) {
    return complete ? 'first' : 'unread';
  }

  if (previous.endReason === 'removed' || previous.endReason === 'absent') {
    return 'returned';
  }

  return previous.endReason === 'recreated' ? 'recreated' : 'changed';
}

const recordOf = (attributes: unknown): DiffRecord =>
  typeof attributes === 'object' && attributes !== null && !Array.isArray(attributes)
    ? (attributes as DiffRecord)
    : {};

// ---- What differs ----

/** What differs between two versions: their details (the facts the history records of a resource) and their labels. A side that is `undefined` is one that records nothing: the resource was not there. */
type Groups = { readonly details: DiffRecordsResult; readonly labels: DiffRecordsResult };

/** What a version differs in from the one before it, as said in the words and by the diff function it was made with: the groups hold the words of a label that is held by name only. */
const compared = new WeakMap<
  ReadVersion,
  {
    readonly previous: ReadVersion | undefined;
    readonly words: VersionWords;
    readonly diff: GraphKit['diffRecords'];
    readonly groups: Groups;
  }
>();

const noRows = (): DiffRecordsResult => ({
  rows: [],
  unchanged: { count: 0, items: [] },
  counts: { added: 0, removed: 0, changed: 0 },
});

const rank = { changed: 0, added: 1, removed: 2 } as const;

/**
 * The labels of two versions, compared as the kit compares records, with the labels whose values the history does not hold told apart: a label held by its key alone is never drawn as equal, as empty or as removed. A key held by name only in both
 * versions is one fact that did not change, and says so; a key held by name only in one of them is a change whose other side is a value or nothing, and the side that is held by name says it is not recorded.
 */
function labelsOf(
  before: ReadVersion | undefined,
  after: ReadVersion | undefined,
  words: VersionWords,
  kit: Pick<GraphKit, 'diffRecords'>,
): DiffRecordsResult {
  const hiddenBefore = new Set(before?.withheldLabels ?? []);
  const hiddenAfter = new Set(after?.withheldLabels ?? []);
  const kept = (version: ReadVersion | undefined): DiffRecord => {
    const record: Record<string, string> = {};
    for (const [key, value] of Object.entries(version?.labels ?? {})) {
      if (value !== undefined && !hiddenBefore.has(key) && !hiddenAfter.has(key)) {
        record[key] = value;
      }
    }

    return record;
  };
  const base = kit.diffRecords(kept(before), kept(after), { code: true, limit: GROUP_ROWS });
  if (hiddenBefore.size === 0 && hiddenAfter.size === 0) {
    return base;
  }

  const unknown: DiffCell = { kind: 'unknown', reason: words.byNameOnly, glyph: 'lock' };
  const value = (text: string): DiffCell => ({ kind: 'value', value: text });
  const extra: DiffRow[] = [];
  const same: DiffUnchangedItem[] = [];
  const counts: { added: number; removed: number; changed: number } = { ...base.counts };
  for (const key of [...new Set([...hiddenBefore, ...hiddenAfter])].sort()) {
    const beforeHidden = hiddenBefore.has(key);
    const afterHidden = hiddenAfter.has(key);
    const was = before?.labels[key];
    const now = after?.labels[key];
    if (beforeHidden && afterHidden) {
      same.push({ key, code: true, value: unknown });
    } else if (beforeHidden) {
      extra.push(
        now === undefined
          ? { id: key, key, status: 'removed', before: unknown, code: true }
          : { id: key, key, status: 'changed', before: unknown, after: value(now), code: true },
      );
      counts[now === undefined ? 'removed' : 'changed'] += 1;
    } else {
      extra.push(
        was === undefined
          ? { id: key, key, status: 'added', after: unknown, code: true }
          : { id: key, key, status: 'changed', before: value(was), after: unknown, code: true },
      );
      counts[was === undefined ? 'added' : 'changed'] += 1;
    }
  }

  return {
    rows: [...base.rows, ...extra].sort((a, b) => rank[a.status] - rank[b.status]),
    unchanged: {
      count: base.unchanged.count + same.length,
      items: [...(base.unchanged.items ?? []), ...same],
    },
    counts,
    ...(base.omitted === undefined ? {} : { omitted: base.omitted }),
  };
}

function groupsOf(
  before: ReadVersion | undefined,
  after: ReadVersion | undefined,
  words: VersionWords,
  kit: Pick<GraphKit, 'diffRecords'>,
): Groups {
  return {
    details: kit.diffRecords(recordOf(before?.attributes), recordOf(after?.attributes), {
      limit: GROUP_ROWS,
    }),
    labels: labelsOf(before, after, words, kit),
  };
}

/** What differs between a version and the one before it, remembered for the version: a list that grows by a page does not compare again what it compared. */
function comparedWith(
  version: ReadVersion,
  previous: ReadVersion | undefined,
  words: VersionWords,
  kit: Pick<GraphKit, 'diffRecords'>,
): Groups {
  const held = compared.get(version);
  if (
    held !== undefined &&
    held.previous === previous &&
    held.words === words &&
    held.diff === kit.diffRecords
  ) {
    return held.groups;
  }

  const groups =
    previous === undefined
      ? { details: noRows(), labels: noRows() }
      : groupsOf(previous, version, words, kit);
  compared.set(version, { previous, words, diff: kit.diffRecords, groups });
  return groups;
}

// ---- The rows ----

const scalarText = (value: DiffRow['before']): string | undefined => {
  if (value?.kind !== 'value') {
    return undefined;
  }

  const { value: held } = value;
  return typeof held === 'string' || typeof held === 'number' || typeof held === 'boolean'
    ? String(held)
    : undefined;
};

const LONGEST_CHIP_VALUE = 18;
const brief = (text: string): string =>
  text.length > LONGEST_CHIP_VALUE ? `${text.slice(0, LONGEST_CHIP_VALUE - 1)}…` : text;

const toneOf = (status: DiffRow['status']): HistoryChip['tone'] => status;

/** What a fact that changed says in a chip: `Replicas 3 → 4` for two short values, and its name and the change otherwise. */
function chipOf(row: DiffRow, label: boolean, words: VersionWords): HistoryChip {
  const named = label ? words.chipLabel : words.chip;
  if (row.status === 'added') {
    return { text: named.added(row.key), tone: toneOf(row.status) };
  }

  if (row.status === 'removed') {
    return { text: named.removed(row.key), tone: toneOf(row.status) };
  }

  const from = scalarText(row.before);
  const to = scalarText(row.after);
  return {
    text:
      from !== undefined && to !== undefined && !label
        ? words.chip.changed(row.key, brief(from), brief(to))
        : named.changedKey(row.key),
    tone: toneOf(row.status),
  };
}

const CHIP_FACTS = 3;

function chipsOf(
  version: ReadVersion,
  groups: Groups,
  cause: VersionCause,
  words: VersionWords,
): readonly HistoryChip[] {
  if (cause === 'first' || cause === 'returned' || cause === 'recreated') {
    // A version that begins something is described by what it holds. A count is of what the history holds, and is left out when it is none.
    const labels = Object.keys(version.labels).length;
    const named = version.withheldLabels.length;
    const details = Object.keys(recordOf(version.attributes)).length;
    return [
      ...(labels === 0 ? [] : [{ text: words.chipLabels(labels), tone: 'info' as const }]),
      ...(named === 0 ? [] : [{ text: words.chipByName(named), tone: 'info' as const }]),
      ...(details === 0 ? [] : [{ text: words.chipDetails(details), tone: 'info' as const }]),
    ];
  }

  return [
    ...groups.details.rows.slice(0, CHIP_FACTS).map((row) => chipOf(row, false, words)),
    ...groups.labels.rows.slice(0, CHIP_FACTS).map((row) => chipOf(row, true, words)),
  ];
}

/** The headline of a row, from what began the version: the chips say what changed in it. */
function titleOf(cause: VersionCause, words: VersionWords): string {
  switch (cause) {
    case 'first':
      return words.firstRecorded;
    case 'returned':
      return words.returned;
    case 'recreated':
      return words.recreated;
    case 'changed':
    case 'unread':
      return words.changed;
  }
}

const changeOf = (cause: VersionCause): HistoryChangeKind =>
  cause === 'first'
    ? 'first-seen'
    : cause === 'returned' || cause === 'recreated'
      ? 'created'
      : 'updated';

/** A time the host noticed, as the list says it: the moment, or, when it noticed it only after a gap, the stretch the change lies in. */
const timeOf = (
  at: string,
  gap: string,
): { readonly at: string } | { readonly between: TimeSpan } =>
  gap === '' ? { at } : { between: { from: gap, to: at } };

function versionRow(
  entry: VersionEntry,
  words: VersionWords,
  kit: Pick<GraphKit, 'diffRecords'>,
): HistoryRow {
  const { version, previous, cause } = entry;
  const groups = comparedWith(version, previous, words, kit);
  const chips = chipsOf(version, groups, cause, words);
  // A changed version's `≠` and its chips say what its title ("Changed") would; the title stays the row's name. An event (first recorded, returned, recreated) keeps its words.
  const titled = chips.length === 0 || (cause !== 'changed' && cause !== 'unread');
  return {
    kind: 'change',
    id: entry.id,
    change: changeOf(cause),
    ...timeOf(version.from, version.fromGap),
    title: titleOf(cause, words),
    ...(titled ? {} : { showTitle: false }),
    ...(chips.length === 0 ? {} : { chips }),
  };
}

const removalTitle = (last: ReadVersion, words: VersionWords): string =>
  last.endReason === 'absent' ? words.noLongerListed : words.removed;

function removalRow(entry: RemovalEntry, words: VersionWords): HistoryRow {
  const { last } = entry;
  return {
    kind: 'change',
    id: entry.id,
    change: 'removed',
    ...timeOf(last.to, last.toGap),
    title: removalTitle(last, words),
  };
}

type Item = { readonly at: bigint; readonly order: 0 | 1 | 2; readonly row: HistoryRow };

/**
 * The list of versions of one resource, newest first. A version stands at the time the host noticed it, and the removal that ended it at the time it ended; a stretch in which nothing was observed (`gaps`) stands at its end, below the version the host
 * noticed when it ended. A stretch that ended before the oldest version that was read began, or began after the newest was removed, is left out: it says nothing of a resource that was not there (the stretch a version was found after is not, since the version began some time in it).
 * `complete`: the list holds every version, so the oldest is the first one recorded and the start of the history closes the list. Without `gaps` (they were not read) none is drawn, and the caller says so.
 */
export function versionRowsOf(input: {
  readonly versions: readonly ReadVersion[];
  readonly complete: boolean;
  readonly gaps: readonly TimeSpan[] | undefined;
  readonly historyStart: string;
  readonly words: VersionWords;
  readonly kit: Pick<GraphKit, 'parseInstant' | 'diffRecords'>;
}): VersionRows {
  const { versions, complete, gaps, historyStart, words, kit } = input;
  const entries = new Map<string, VersionRowEntry>();
  const items: Item[] = [];
  versions.forEach((version, index) => {
    const entry: VersionEntry = {
      kind: 'version',
      id: versionId(version),
      version,
      previous: versions[index + 1],
      cause: causeOf(versions[index + 1], complete),
    };
    entries.set(entry.id, entry);
    items.push({
      at: kit.parseInstant(version.from) ?? 0n,
      order: 0,
      row: versionRow(entry, words, kit),
    });
    if (isGone(version)) {
      const removal: RemovalEntry = { kind: 'removal', id: removalId(version), last: version };
      entries.set(removal.id, removal);
      items.push({
        at: kit.parseInstant(version.to) ?? 0n,
        order: 2,
        row: removalRow(removal, words),
      });
    }
  });

  const oldest = versions[versions.length - 1];
  const floor =
    oldest === undefined
      ? undefined
      : kit.parseInstant(oldest.fromGap === '' ? oldest.from : oldest.fromGap);
  const newest = versions[0];
  const ceiling = newest !== undefined && isGone(newest) ? kit.parseInstant(newest.to) : undefined;
  for (const span of gaps ?? []) {
    const start = kit.parseInstant(span.from);
    const end = kit.parseInstant(span.to);
    if (
      end !== undefined &&
      floor !== undefined &&
      end > floor &&
      (ceiling === undefined || (start !== undefined && start < ceiling))
    ) {
      items.push({
        at: end,
        order: 1,
        row: { kind: 'gap', id: `g:${span.from}:${span.to}`, span, reason: words.gapReason },
      });
    }
  }

  items.sort((a, b) => (a.at === b.at ? a.order - b.order : a.at > b.at ? -1 : 1));
  const rows = items.map((item) => item.row);
  return {
    rows:
      complete && historyStart !== ''
        ? [...rows, { kind: 'start', id: 'start', at: historyStart }]
        : rows,
    entries,
  };
}

/** The row the details are of when the person has not chosen one: the version that was current at the instant the page shows (the current one for now), else the newest row. */
export function defaultVersionRow(
  rows: VersionRows,
  versions: readonly ReadVersion[],
  at: string | undefined,
  kit: Pick<GraphKit, 'parseInstant'>,
): string | undefined {
  const current = versionAt(versions, at, kit);
  if (current !== undefined) {
    return versionId(current);
  }

  return rows.rows.find((row) => row.kind === 'change')?.id;
}

// ---- One row in full ----

/** What a version is compared with. `first`: nothing was recorded before it. `unread`: the version before it is on a page that was not read yet. `sensitive`: the kind records no label and no detail, so there is nothing to compare. */
export type VersionCompare =
  | { readonly kind: 'first' }
  | { readonly kind: 'unread' }
  | { readonly kind: 'sensitive' }
  | {
      readonly kind: 'diff';
      readonly before: DiffEnd;
      readonly after: DiffEnd;
      readonly groups: readonly DiffGroup[];
    };

/** What one row says in full: its headline as the list says it, what was recorded in the version (none for a removal), and what differs from the one before it. */
export type VersionDetail = {
  readonly entry: VersionRowEntry;
  readonly title: string;
  readonly recorded: RecordedVersion | undefined;
  readonly compare: VersionCompare;
};

function groupOf(id: string, title: string, result: DiffRecordsResult): DiffGroup {
  return {
    id,
    title,
    rows: result.rows,
    unchanged: result.unchanged,
    counts: result.counts,
    ...(result.omitted === undefined ? {} : { omitted: result.omitted }),
  };
}

const groupsFor = (groups: Groups, words: VersionWords): readonly DiffGroup[] => [
  groupOf('details', words.groupDetails, groups.details),
  groupOf('labels', words.groupLabels, groups.labels),
];

/** One end of a comparison. A version found after a gap has no time of its own: it is drawn as the stretch it lies in (`gap` is the start of the gap it was found after, or empty), and the end's tip says so. */
const endOf = (label: string, at: string, gap: string, state: DiffEnd['state']): DiffEnd =>
  gap === '' ? { label, at, state } : { label, between: { from: gap, to: at }, state };

/** What one row says in full. `details`: what the history records of the labels and facts of the kind, which decides whether there is anything to compare. */
export function versionDetailOf(
  entry: VersionRowEntry,
  details: ReadDetails | undefined,
  words: VersionWords,
  kit: Pick<GraphKit, 'diffRecords'>,
): VersionDetail {
  if (entry.kind === 'removal') {
    const compare: VersionCompare =
      details === 'sensitive'
        ? { kind: 'sensitive' }
        : {
            kind: 'diff',
            before: endOf(words.lastVersion, entry.last.from, entry.last.fromGap, 'present'),
            after: endOf(words.removedEnd, entry.last.to, entry.last.toGap, 'removed'),
            groups: groupsFor(groupsOf(entry.last, undefined, words, kit), words),
          };
    return { entry, title: removalTitle(entry.last, words), recorded: undefined, compare };
  }

  const { version, previous, cause } = entry;
  const title = titleOf(cause, words);
  const recorded = recordedOfVersion(version);
  if (details === 'sensitive') {
    return { entry, title, recorded, compare: { kind: 'sensitive' } };
  }

  if (previous === undefined) {
    return { entry, title, recorded, compare: { kind: cause === 'first' ? 'first' : 'unread' } };
  }

  return {
    entry,
    title,
    recorded,
    compare: {
      kind: 'diff',
      before: endOf(words.earlierVersion, previous.from, previous.fromGap, 'present'),
      after: endOf(words.thisVersion, version.from, version.fromGap, 'present'),
      groups: groupsFor(comparedWith(version, previous, words, kit), words),
    },
  };
}

/** The stretches in which the populations of a coverage read were not observed, as spans. */
export const gapSpansOf = (result: ReadCoverageResult): readonly TimeSpan[] =>
  result.populations.flatMap((population) =>
    population.gaps.map((gap) => ({ from: gap.from, to: gap.to })),
  );

/** What the versions of one resource at two times say of what changed between them. `ends.b` is `live` while the later time is now. */
export function versionsCompare(
  before: ReadVersion,
  after: ReadVersion,
  ends: { readonly a: string; readonly b: string },
  details: ReadDetails | undefined,
  words: VersionWords,
  kit: Pick<GraphKit, 'diffRecords'>,
): VersionCompare {
  if (details === 'sensitive') {
    return { kind: 'sensitive' };
  }

  return {
    kind: 'diff',
    before: { label: words.compare.endA, at: ends.a, state: 'present' },
    after:
      ends.b === 'live'
        ? { label: words.compare.endNow, state: 'present' }
        : { label: words.compare.endB, at: ends.b, state: 'present' },
    groups: groupsFor(groupsOf(before, after, words, kit), words),
  };
}

/** The same groups with a sentence under each fact that differs: a change that happened while nothing was observed is not dated, and the note says between which two moments it happened. */
export const notedGroups = (groups: readonly DiffGroup[], note: string): readonly DiffGroup[] =>
  groups.map((group) => ({ ...group, rows: group.rows.map((row) => ({ ...row, note })) }));

/** The instant the graph is shown as of for a row: when a version began, and for a removal the last instant before it ended, when the resource still was there. */
export function instantOfVersionRow(
  entry: VersionRowEntry,
  kit: Pick<GraphKit, 'justBefore'>,
): string | undefined {
  return entry.kind === 'version' ? entry.version.from : kit.justBefore(entry.last.to);
}
