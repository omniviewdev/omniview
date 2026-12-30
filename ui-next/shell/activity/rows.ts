import type { WindowActivity } from '../activity';
import { byNeed, type Folds, type Needs } from '../core/notices';
import type { Operation, OperationsSnapshot } from '../panel/operations/types';
import { rankOf } from './order';
import { piled } from './piles';
import { isOpenFailure, isQuietRead, listed, nameOf, tally, windowWorkOf } from './model';

/** The kinds of run a person can ask for. */
export type Kind =
  | 'all'
  | 'asks'
  | 'running'
  | 'failed'
  | 'unknown'
  | 'ended'
  | 'messages'
  | 'background';
export type Filters = {
  readonly kind: Kind;
  readonly plugin: string;
  readonly target: string;
  readonly words: string;
};
export const NO_FILTERS: Filters = { kind: 'all', plugin: '', target: '', words: '' };

/** The heading of a part of the list. */
export type Section = {
  readonly section: 'asks' | 'running' | 'look' | 'today' | 'earlier';
  readonly title: string;
  readonly count: number;
};
export type Row = Operation | Section;
export const isSection = (row: Row): row is Section => 'section' in row;
export const keyOf = (row: Row): string => (isSection(row) ? `section:${row.section}` : row.id);

const NOBODY: ReadonlySet<string> = new Set();
const NONE: Folds = new Map();

const TITLES: Readonly<Record<Section['section'], string>> = {
  asks: 'Needs an answer',
  running: 'Running',
  look: 'Needs a look',
  today: 'Today',
  earlier: 'Earlier',
};

/** A heading that says the same is the same row. */
const headings = new Map<Section['section'], Section>();
export function headingOf(section: Section['section'], count: number): Section {
  const before = headings.get(section);
  if (before?.count === count) {
    return before;
  }

  const made: Section = { section, title: TITLES[section], count };
  headings.set(section, made);
  return made;
}

/** Work of the window itself, which nobody asked for. */
const isWindowWork = (row: Operation): boolean => windowWorkOf(row) !== undefined;

const isKind = (row: Operation, kind: Kind): boolean => {
  // It is with the person's own only while it needs a look.
  if (kind !== 'background' && isWindowWork(row) && !isOpenFailure(row)) {
    return false;
  }

  // A message is no run that failed or ended.
  if (row.told !== undefined) {
    return kind === 'all' || kind === 'messages';
  }

  switch (kind) {
    case 'messages':
      return false;
    case 'background':
      return isWindowWork(row) || isQuietRead(row);
    case 'all':
      return true;
    case 'asks':
      return row.active && row.asks === true;
    case 'running':
      return row.active && row.asks !== true;
    case 'failed':
    case 'unknown':
      return row.state === kind;
    case 'ended':
      return !row.active;
  }
};

const words = new WeakMap<Operation, string>();
function wordsOf(row: Operation): string {
  let text = words.get(row);
  if (text === undefined) {
    text = [
      nameOf(row),
      row.source.name,
      row.target,
      row.scope,
      row.actorLabel,
      row.message,
      row.raw,
    ]
      .filter((part) => part !== undefined)
      .join(' ')
      .toLowerCase();
    words.set(row, text);
  }

  return text;
}

/** Every run and every message, in the order of the list. A member of a batch is in the batch. */
export const runsOf = (
  snapshot: Pick<OperationsSnapshot, 'rows' | 'messages' | 'unavailable'>,
  work: WindowActivity,
): readonly Operation[] => listed(tally(snapshot, work), snapshot.messages);

/** The words of each batch's members, which a search finds the batch by. */
function memberWords(rows: readonly Operation[]): ReadonlyMap<string, string> {
  const found = new Map<string, string>();
  for (const row of rows) {
    if (row.batch?.kind === 'child') {
      found.set(row.batch.parentId, `${found.get(row.batch.parentId) ?? ''} ${wordsOf(row)}`);
    }
  }

  return found;
}

/** The runs that the plugin, the connection and the words leave; the kinds are counted over these. `rows` has the members of the batches too. */
export function narrowed(
  runs: readonly Operation[],
  rows: readonly Operation[],
  { plugin, target, words: said }: Filters,
): readonly Operation[] {
  const wanted = said
    .trim()
    .toLowerCase()
    .split(/\s+/u)
    .filter((word) => word !== '');
  const members = wanted.length === 0 ? undefined : memberWords(rows);
  return plugin === '' && target === '' && wanted.length === 0
    ? runs
    : runs.filter(
        (row) =>
          (plugin === '' || row.source.id === plugin) &&
          (target === '' || row.target === target) &&
          wanted.every(
            (word) => wordsOf(row).includes(word) || members?.get(row.id)?.includes(word) === true,
          ),
      );
}

export const countKind = (runs: readonly Operation[], kind: Kind): number =>
  runs.reduce((sum, row) => sum + Number(isKind(row, kind)), 0);

/** Nobody had looked at any of what needs a look when the list was opened, and to be read there moves no row. */
const needsOf = (row: Operation): Needs => ({
  asks: row.asks === true,
  unread: true,
  rank: rankOf(row),
  time: row.endedAt ?? row.startedAt,
});

/** The list in its parts. `midnight` is the start of today, and `fresh` the runs that nobody had looked at: those that ended badly stand above what ended later, a person's own first. `folds` says which messages take one line, and `open` which of those lines are open. */
export function rowsOf(
  runs: readonly Operation[],
  kind: Kind,
  midnight: number,
  fresh: ReadonlySet<string> = NOBODY,
  folds: Folds = NONE,
  open: ReadonlySet<string> = NOBODY,
): readonly Row[] {
  const parts: Record<Section['section'], Operation[]> = {
    asks: [],
    running: [],
    look: [],
    today: [],
    earlier: [],
  };
  for (const row of runs) {
    if (isKind(row, kind)) {
      parts[
        row.active
          ? row.asks === true
            ? 'asks'
            : 'running'
          : fresh.has(row.id) && isOpenFailure(row)
            ? 'look'
            : (row.endedAt ?? row.startedAt) >= midnight
              ? 'today'
              : 'earlier'
      ].push(row);
    }
  }

  return (['asks', 'running', 'look', 'today', 'earlier'] as const).flatMap(
    (section): readonly Row[] => {
      const own =
        section === 'look' || section === 'asks'
          ? parts[section].sort((a, b) => byNeed(needsOf(a), needsOf(b)))
          : parts[section];
      return own.length === 0
        ? []
        : [headingOf(section, own.length), ...piled(own, folds, section, open)];
    },
  );
}

/** What a filter offers: the names the runs have, in order. */
export const pluginsOf = (
  runs: readonly Operation[],
): ReadonlyArray<{ readonly value: string; readonly label: string }> =>
  [...new Map(runs.map(({ source }) => [source.id, source.name === '' ? 'Omniview' : source.name]))]
    .map(([value, label]) => ({ value, label }))
    .sort((a, b) => a.label.localeCompare(b.label));

/** What the filter of connections offers: the names the runs have, in order, each with the connection it is the name of. */
export function targetsOf(
  runs: readonly Operation[],
): ReadonlyArray<{ readonly name: string; readonly connection: Operation['connection'] }> {
  const found = new Map<string, Operation['connection']>();
  for (const { target, connection } of runs) {
    if (target === undefined) {
      continue;
    }

    // One name that two connections have is an entry for both, and is told as neither.
    const known = found.get(target);
    const one =
      !found.has(target) ||
      (known?.plugin === connection?.plugin && known?.connection === connection?.connection);
    found.set(target, one ? connection : undefined);
  }

  return [...found]
    .map(([name, connection]) => ({ name, connection }))
    .sort((a, b) => a.name.localeCompare(b.name));
}
