import type { ChipTone, IconName, IdentityRef } from '@omniviewdev/kit';
import type {
  GraphHistoryOlderDetails as OlderDetails,
  GraphHistoryOlderDetailsState,
  GraphHistoryRemovalFailure,
} from '@omniviewdev/runtime/models';
import { OLDER } from './historyWords';

// What a row of the older details draws, as plain data over what the host says of a connection's types in one state: the mark and what it says, the names, the counts and the time, and which buttons the state offers. No React: a test
// reads it. The row says no sentence; the mark's detail, the earlier history's and the shared history's are the words that stand in tips and descriptions.

/** The order a connection's rows are drawn in: what needs a person first, then what is under way, then what is done. */
export const ORDER: readonly GraphHistoryOlderDetailsState[] = [
  'awaiting',
  'removing',
  'removed',
  'kept',
];

export type Mark = {
  readonly icon: IconName;
  readonly tone: ChipTone;
  /** The glyph turns: a removal is under way. */
  readonly spin: boolean;
  /** Its accessible name and the first line of its tip: at most three words. */
  readonly label: string;
  /** The one word beside it on the row: what the glyph says, for a person who does not know the glyph yet. */
  readonly word: string;
  /** The words of the state, a tip and a description. */
  readonly detail: string;
};

export type RowView = {
  readonly state: GraphHistoryOlderDetailsState;
  readonly mark: Mark;
  /** The names of the types, in the host's order. */
  readonly names: readonly string[];
  /** Some type may have details in the history and the host cannot tell: the history was written before it kept a record of how it recorded each type. */
  readonly unknown: boolean;
  /** The older details of some types are in the history the connection used before. */
  readonly earlier: boolean;
  /** The other connections whose history this is. */
  readonly shared: readonly IdentityRef[];
  /** How many versions lost their details, so far or in all; zero is a number too, but a row that has not begun says none. */
  readonly removed: number | undefined;
  /** The one time the row shows, and what it is. */
  readonly time: { readonly text: string; readonly tip: string } | undefined;
  /** A bar is drawn: a removal that is under way, waiting or paused. Its length is never made up: the host does not know how many versions are left. */
  readonly bar: 'running' | 'paused' | undefined;
  /** The failure that paused a removal. */
  readonly failure: GraphHistoryRemovalFailure | undefined;
  /** The details were removed but the history's files may still hold them. */
  readonly onDisk: boolean;
};

/** Instants are microseconds since the epoch, as decimal text; one that is not (or is empty) says nothing. */
export function whenText(instant: string): string {
  if (!/^\d+$/.test(instant)) {
    return '';
  }

  const date = new Date(Number(BigInt(instant) / 1000n));
  return Number.isNaN(date.getTime())
    ? ''
    : new Intl.DateTimeFormat('en-US', { dateStyle: 'medium', timeStyle: 'short' }).format(date);
}

const later = (a: string, b: string): string =>
  a.length === b.length ? (a < b ? b : a) : a.length < b.length ? b : a;

const removedIn = (types: readonly OlderDetails[]): number =>
  types.reduce((sum, { removed }) => sum + removed, 0);

/** The latest of an instant that the types of a row hold, as text. */
const latest = (types: readonly OlderDetails[], pick: (type: OlderDetails) => string): string =>
  whenText(types.map(pick).reduce(later, ''));

const timeOf = (text: string, tip: string): RowView['time'] =>
  text === '' ? undefined : { text, tip };

function markOf(
  state: GraphHistoryOlderDetailsState,
  types: readonly OlderDetails[],
  removed: number,
): Mark {
  switch (state) {
    case 'awaiting':
      return {
        icon: 'status-warning',
        tone: 'warning',
        spin: false,
        label: OLDER.state.awaiting,
        word: OLDER.word.awaiting,
        detail: OLDER.awaiting(latest(types, ({ stopped }) => stopped)),
      };
    case 'removing': {
      const failure = types.map((type) => type.failure).find((reason) => reason !== undefined);
      if (failure !== undefined) {
        // A removal that could not go on is not a choice for the person: it has its own glyph, the pause, so that it is never read as the row that waits for one.
        return {
          icon: 'pause',
          tone: 'warning',
          spin: false,
          label: OLDER.state.paused,
          word: OLDER.word.paused,
          detail: OLDER.paused(failure),
        };
      }

      const begun = removed > 0 || types.some(({ before }) => before !== '');
      return begun
        ? {
            icon: 'loader-circle',
            tone: 'info',
            spin: true,
            label: OLDER.state.removing,
            word: OLDER.word.removing,
            detail: OLDER.removing,
          }
        : {
            icon: 'clock',
            tone: 'muted',
            spin: false,
            label: OLDER.state.waiting,
            word: OLDER.word.waiting,
            detail: OLDER.waiting,
          };
    }

    case 'removed': {
      const compacted = types.every((type) => type.compacted);
      return {
        icon: compacted ? 'status-success' : 'circle-half',
        tone: 'success',
        spin: false,
        label: OLDER.state.removed,
        word: OLDER.word.removed,
        detail: OLDER.done(
          latest(types, ({ finished }) => finished),
          OLDER.versions(removed),
          compacted,
        ),
      };
    }

    case 'kept':
      return {
        icon: 'archive',
        tone: 'info',
        spin: false,
        label: OLDER.state.kept,
        word: OLDER.word.kept,
        detail: OLDER.kept(
          latest(types, ({ decided }) => decided),
          removed === 0 ? undefined : OLDER.keptPartial(OLDER.versions(removed), removed),
        ),
      };
  }
}

/** The row for the types of one connection that are in one state; `shared` names the other connections whose history it is. */
export function rowOf(
  state: GraphHistoryOlderDetailsState,
  types: readonly OlderDetails[],
  shared: readonly IdentityRef[],
): RowView {
  const removed = removedIn(types);
  const mark = markOf(state, types, removed);
  const failure =
    state === 'removing'
      ? types.map((type) => type.failure).find((reason) => reason !== undefined)
      : undefined;
  return {
    state,
    mark,
    names: types.map(({ name }) => name),
    unknown: state === 'awaiting' && types.some(({ recorded }) => recorded === undefined),
    earlier: types.some(({ previous }) => previous),
    shared,
    removed: state === 'removed' || removed > 0 ? removed : undefined,
    time:
      state === 'awaiting'
        ? timeOf(
            latest(types, ({ stopped }) => stopped),
            OLDER.time.awaiting,
          )
        : state === 'kept'
          ? timeOf(
              latest(types, ({ decided }) => decided),
              OLDER.time.kept,
            )
          : state === 'removed'
            ? timeOf(
                latest(types, ({ finished }) => finished),
                OLDER.time.removed,
              )
            : undefined,
    bar:
      state !== 'removing'
        ? undefined
        : failure !== undefined || mark.icon === 'clock'
          ? 'paused'
          : 'running',
    failure,
    onDisk: state === 'removed' && !types.every((type) => type.compacted),
  };
}
