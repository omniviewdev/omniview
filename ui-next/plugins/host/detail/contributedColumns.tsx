import {
  MiddleEllipsis,
  MissingValue,
  PendingValue,
  Text,
  type DataTableColumn,
  type DataTableLayout,
} from '@omniviewdev/kit';
import { HOST_OWNER, type ExtensionOffer } from '@omniviewdev/runtime/internal/extensions-v2';
import type { ListPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { Fragment, useSyncExternalStore, type RefObject } from 'react';
import { columnLabels } from '../../../../packages/omniviewdev-runtime/src/resource/v2/column-labels';
import { FIRST_READ_MS } from '../../../page/columnLayout/store';
import { OFFERED_COLUMN, type LinkedColumns } from '../../../page/linkedColumns';
import { cleanText } from '../../../shell/core/fields/text';
import type { ExtensionAuthority, ExtensionBinding } from '../extensions/extensionAuthority';
import {
  LinkedReads,
  linkedRows,
  signal,
  subjectOf,
  OldValue,
  useLinked,
  LinkedName,
  type LinkedRows,
  type LinkedSubject,
} from './rowReads';
import { contributorMark, contributorName } from '../notices/notices';
import type { ContributedList } from './useContributedColumns';

// The columns that plugins add to a list of a type (`host/list-column`): which there are, what their cells show, and the reads behind them. It comes with the first list where a person ticked one, or opened the Columns command.
//
// A value is the host's: a label of the row's own resource (`ColumnLabels`, asked for the whole list, again only for rows that changed), or the names of what the row is linked to (the host's `linked` graph read, for the rows that are drawn, as
// `rowReads.tsx` reads the person's linked columns). No code of a contributor runs for a column, and its backend is told nothing.
//
// A column does not join or leave a list that is on screen unless the person does it there: which offer a ticked column is, or that there is none, is decided when the list first has rows, and holds for as long as the list is up.

const POINT = 'host/list-column';
const WIDTHS = { narrow: 88, normal: 144, wide: 200 } as const;
/** The most rows and labels of one call (`column_labels.go`). */
const CALL_ROWS = 1000;
const CALL_LABELS = 8;
/** The most rows whose values are kept, and of those the places left for rows that are on screen in a longer list. */
const KEPT_ROWS = 20_000;
const DRAWN_ROWS = 1000;
/** A first answer that takes longer is "not known"; it is taken if it comes later. */
const LATE_MS = 5000;

type CellOffer = Extract<ExtensionOffer, { readonly kind: 'cell' }>;
type Offer = {
  readonly id: string;
  readonly binding: ExtensionBinding;
  readonly header: string;
  readonly declared: CellOffer;
  readonly tests: ReadonlyArray<{ readonly label: string; readonly equals?: string }>;
};

/** A row as its page vouches for it. `revision` says that the object changed; a source that gives none says it with another row object. */
type Named = {
  readonly key: string;
  readonly incarnation: string;
  readonly revision: string | undefined;
  readonly connection: string;
};
/** What is known of one label of a row. */
type Told = { readonly state: string; readonly value?: string; readonly why?: string };
/** A label of a row as it is kept: when it was read, and whether a later read of it failed. */
type Kept = Told & { readAt: number; stale: boolean };
type Held = {
  row: unknown;
  readonly incarnation: string;
  revision: string | undefined;
  /** By label, the call that asked for it last: an answer of an earlier one is dropped. */
  readonly asked: Map<string, number>;
  readonly values: Map<string, Kept>;
};

export type ContributedColumns<TRow> = Omit<LinkedColumns<TRow>, 'columns'> & {
  /**
   * The list's columns, asked while it is drawn. `recordOf` is the page's as of that drawing: the table reads the keys of new rows to order them before anything that follows the drawing has run, and a page may vouch for the rows it has now alone.
   */
  readonly columns: (
    layout: DataTableLayout | undefined,
    recordOf?: ListPageViewV1<TRow>['record'],
  ) => ReturnType<LinkedColumns<TRow>['columns']>;
  /** Whether a list sorted by one of these columns holds its rows: its values are on their way, and not yet for longer than the layout is waited for. */
  readonly holds: (rows: readonly TRow[] | undefined) => boolean;
};

export type ColumnsFollower = {
  /** The rows of the list, or the person's linked columns, are others now. */
  readonly update: () => void;
  readonly stop: () => void;
};

const offerId = (binding: ExtensionBinding, declared: CellOffer): string =>
  `${OFFERED_COLUMN}${binding.offer}@${declared.value.label === undefined ? 'linked' : 'label'}`;
const contributorOf = (binding: ExtensionBinding): string =>
  binding.offer.slice(0, binding.offer.indexOf('/'));

/** What a cell shows: its state, when it was read if a later read failed, and its words. One text, so that a cell is drawn again only when it differs. */
const shownAs = (
  state: 'pending' | 'value' | 'none' | 'unknown' | 'refused' | 'linked',
  words = '',
  staleSince = 0,
): string => `${state}\n${String(staleSince)}\n${words}`;
const partsOf = (shown: string): readonly [state: string, staleSince: number, words: string] => {
  const [state, since, ...words] = shown.split('\n');
  return [state, Number(since), words.join('\n')];
};

function Missing({
  header,
  state,
  why,
}: {
  readonly header: string;
  readonly state: 'none' | 'unknown' | 'refused';
  readonly why: string;
}) {
  const reason = state === 'none' ? why : why || 'Not known';
  return (
    <MissingValue
      state={state}
      name={state === 'none' ? `No ${header}` : header}
      reason={reason}
      data-ov-tip={reason || `No ${header}`}
    />
  );
}

/** The names of what a row is linked to: the first, and how many more. */
function LinkedNames({
  rows,
  subject,
  type,
  header,
}: {
  readonly rows: LinkedRows;
  readonly subject: LinkedSubject;
  readonly type: string;
  readonly header: string;
}) {
  const answer = useLinked(rows, subject, type);
  if (answer === undefined) {
    return <PendingValue />;
  }

  if ('missing' in answer) {
    return (
      <Missing
        header={header}
        state={answer.missing === 'Not permitted.' ? 'refused' : 'unknown'}
        why={answer.missing}
      />
    );
  }

  if (answer.n === 0 && answer.stale && !answer.indexing && !answer.atLeast) {
    return <OldValue text="—" said={`No ${header}`} readAt={answer.readAt} />;
  }

  if (answer.first === 'withheld') {
    return <Missing header={header} state="refused" why="Not shared." />;
  }

  if (answer.n === 0 || answer.first === undefined) {
    if (answer.indexing) {
      return <Missing header={header} state="unknown" why={answer.indexing} />;
    }

    return answer.atLeast || answer.n !== 0 ? (
      <Missing header={header} state="unknown" why="Not known." />
    ) : (
      <Missing header={header} state="none" why="" />
    );
  }

  const more = answer.n - 1;
  const others = `${more > 0 ? ` +${String(more)}` : ''}${answer.atLeast || answer.indexing ? '+' : ''}`;
  // What was read before changes overtook the next read is shown as old, as a label is.
  return answer.stale ? (
    <OldValue text={`${answer.first.name}${others}`} readAt={answer.readAt} />
  ) : (
    <LinkedName first={answer.first} after={others} />
  );
}

type Store<TRow> = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly shown: (row: TRow, offer: Offer) => string;
};

function OfferedCell<TRow>({
  store,
  row,
  offer,
  links,
  recordOf,
}: {
  readonly store: Store<TRow>;
  readonly row: TRow;
  readonly offer: Offer;
  readonly links: LinkedRows | undefined;
  readonly recordOf: NonNullable<ListPageViewV1<TRow>['record']>;
}) {
  const [state, staleSince, words] = partsOf(
    useSyncExternalStore(store.subscribe, () => store.shown(row, offer)),
  );
  const { header } = offer;
  switch (state) {
    case 'pending':
      return <PendingValue />;
    case 'none':
      return <Missing header={header} state="none" why="" />;
    case 'unknown':
      return <Missing header={header} state="unknown" why={words} />;
    case 'refused':
      return <Missing header={header} state="refused" why="Not shared." />;
    case 'linked': {
      const subject = subjectOf(recordOf, row);
      const { linked } = offer.declared.value;
      return subject === undefined || links === undefined || linked === undefined ? (
        <Missing header={header} state="unknown" why="Links are not read here." />
      ) : (
        <LinkedNames rows={links} subject={subject} type={linked.kind} header={header} />
      );
    }

    default: {
      // A label with an empty value is a value, and a cell is never blank.
      if (staleSince !== 0) {
        return <OldValue text={words === '' ? '(empty)' : words} readAt={staleSince} />;
      }

      return words === '' ? (
        <Text tone="muted">(empty)</Text>
      ) : (
        <MiddleEllipsis>{words}</MiddleEllipsis>
      );
    }
  }
}

/**
 * Makes the contributed columns of one list, and tells them and the person's linked columns to `publish`: once the window has read what plugins offer, and again when which there are, or the order their values give, may have changed. `latest` is the
 * list as it was last drawn; its connection and its type are the same for as long as the returned follower is followed.
 */
export function followContributed<TRow>(
  authority: ExtensionAuthority,
  latest: RefObject<ContributedList<TRow>>,
  publish: (columns: ContributedColumns<TRow>) => void,
): ColumnsFollower {
  const {
    window,
    pluginID,
    readIn,
    resourceType = '',
    columnLayout,
    memory,
    drawn,
  } = latest.current;
  const connection = readIn ?? '';
  // A page may give a new function on every render: the latest is read.
  let vouched = latest.current.recordOf;
  const recordOf = (row: TRow) => vouched?.(row);
  const type = resourceType.slice(resourceType.indexOf('/') + 1);
  const names = new WeakMap<WeakKey, Named>();
  /** Rows whose record another object's row stands for. */
  const others = new WeakSet();
  const answers = new Map<string, Held>();
  const told = signal();
  const links = window === undefined ? undefined : linkedRows();
  const refreshes = signal();
  /** Which offer each ticked column is for as long as the list is up; `null`: none. */
  const decided = new Map<string, Offer | null>();
  const built = new Map<
    string,
    {
      readonly binding: ExtensionBinding;
      readonly version: number;
      readonly column: DataTableColumn<TRow> & { readonly group: string };
    }
  >();
  /** How often the values of each label changed: a column is another one then, so that a list sorted by it is put in order again. */
  const versions = new Map<string, number>();
  const changed = new Set<string>();
  let rows: readonly TRow[] = [];
  let seen: readonly TRow[] | undefined;
  let vouches = false;
  /** Labels whose read failed, or of rows the host did not hold yet: they are asked again when the rows next change. */
  const again: Array<readonly [Held, string]> = [];
  const chosen = columnLayout?.store.snapshot(columnLayout.scope).layout;
  let ticked: readonly string[] =
    chosen?.order?.filter(
      (id) => id.startsWith(OFFERED_COLUMN) && chosen.hidden?.includes(id) !== true,
    ) ?? [];
  let linked = latest.current.linked;
  // A list that opens sorted by a ticked column waits for its values, for as long as the layout is waited for (`FIRST_READ_MS`) from its first rows.
  const sorted = (
    memory?.read() as { readonly sort?: { readonly column?: unknown } } | null | undefined
  )?.sort?.column;
  let sortsOne = typeof sorted === 'string' && ticked.includes(sorted);
  let waited = false;
  let wait: ReturnType<typeof setTimeout> | undefined;
  let calls = 0;
  let running = false;
  let scheduled = false;
  let ready = false;
  let live = true;

  const holder = {};
  const token = authority.setPlacement(holder, {
    owner: HOST_OWNER,
    point: POINT,
    placement: 'list-column',
    visible: true,
    ready: true,
    visit: holder,
    subject: pluginID,
    connection,
    context: Object.freeze({ plugin: pluginID, connection, resourceType }),
  });

  function named(row: TRow): Named | undefined {
    if (typeof row !== 'object' || row === null) {
      return undefined;
    }

    let name = names.get(row);
    if (name === undefined) {
      try {
        const evidence = recordOf(row);
        const reference = evidence?.record.reference;
        if (
          evidence === undefined ||
          reference === undefined ||
          typeof evidence.addressKey !== 'string' ||
          evidence.addressKey === ''
        ) {
          return undefined;
        }

        name = {
          key: evidence.addressKey,
          incarnation: reference.incarnation ?? '',
          revision: evidence.record.sourceRevision ?? undefined,
          connection: evidence.route.connection,
        };
        names.set(row, name);
      } catch {
        // A faulty page adapter vouches for nothing.
        return undefined;
      }
    }

    return name;
  }

  const offerOf = (binding: ExtensionBinding): Offer | undefined => {
    const declared = binding.declaration;
    if (declared.kind !== 'cell') {
      return undefined;
    }

    // A list is at no one resource, so a test of a label is asked of each of its rows.
    const tests =
      authority
        .asking()[4](POINT)
        .rows.get(binding.offer)
        ?.rule.when?.flatMap((test) => (test.label === undefined ? [] : [test])) ?? [];
    return {
      id: offerId(binding, declared),
      binding,
      declared,
      header: cleanText(declared.label, 48),
      tests,
    };
  };

  /** What applies to this list now, in the host's order and within its limits. */
  const eligible = (): ReadonlyMap<string, Offer> =>
    new Map(
      (token === undefined
        ? []
        : authority.eligible(
            token,
            undefined,
            ticked.map((id) => id.slice(OFFERED_COLUMN.length, id.lastIndexOf('@'))),
          )
      ).flatMap((binding) => {
        const offer = offerOf(binding);
        return offer === undefined ? [] : [[offer.id, offer] as const];
      }),
    );

  const inHostOrder = (offers: Offer[]) => {
    const order = authority.point(POINT).map((binding) => binding.offer);
    return offers.sort((a, b) => order.indexOf(a.binding.offer) - order.indexOf(b.binding.offer));
  };

  /** An offer whose connection has yet to say what it serves: its column's place is held. */
  function awaited(id: string): Offer | undefined {
    for (const binding of authority.point(POINT)) {
      if (binding.declaration.kind === 'cell' && offerId(binding, binding.declaration) === id) {
        const why = token === undefined ? undefined : authority.unshown(token, binding.offer);
        return why === undefined || why === 'away' || why === 'unserved'
          ? undefined
          : offerOf(binding);
      }
    }

    return undefined;
  }

  function decide(id: string, now: ReadonlyMap<string, Offer>): Offer | undefined {
    const before = decided.get(id);
    if (before !== undefined) {
      return before ?? undefined;
    }

    const offer = now.get(id) ?? awaited(id);
    // Until the list has rows, and the window has read what plugins offer, the answer may still change with nothing on screen moving under the person. So may that of an offer whose connection has yet to say what it serves, for as long as the list waits for it.
    if (rows.length > 0 && authority.read() && (waited || offer === undefined || now.has(id))) {
      decided.set(id, offer ?? null);
    }

    return offer;
  }

  /** The offers whose values are read: the ticked ones that have a column. */
  function shownOffers(): Offer[] {
    const now = eligible();
    return ticked.flatMap((id) => decide(id, now) ?? []);
  }

  const wanted = (): string[] => [
    ...new Set(
      shownOffers().flatMap(({ declared, tests }) => [
        ...tests.map((test) => test.label),
        ...(declared.value.label === undefined ? [] : [declared.value.label]),
      ]),
    ),
  ];

  function shown(row: TRow, offer: Offer): string {
    const name = named(row);
    if (name === undefined || name.connection !== connection) {
      return shownAs('unknown', 'This row was not read in this connection.');
    }

    if (others.has(row as WeakKey)) {
      return shownAs('unknown', 'The object was replaced.');
    }

    const held = answers.get(name.key);
    const values = held?.incarnation === name.incarnation ? held.values : undefined;
    for (const test of offer.tests) {
      const said = values?.get(test.label);
      if (said === undefined) {
        return shownAs('pending');
      }

      if (said.state === 'refused' || said.state === 'unknown') {
        return shownAs(said.state, said.why);
      }

      if (
        said.state === 'none' ||
        (test.equals !== undefined && (said.value ?? '') !== test.equals)
      ) {
        return shownAs('none');
      }
    }

    const { label } = offer.declared.value;
    if (label === undefined) {
      return shownAs('linked');
    }

    const said = values?.get(label);
    if (said === undefined) {
      return shownAs('pending');
    }

    switch (said.state) {
      case 'value':
        return shownAs('value', cleanText(said.value ?? '', 256), said.stale ? said.readAt : 0);
      case 'none':
        return shownAs('none');
      case 'refused':
        return shownAs('refused');
      default:
        return shownAs('unknown', said.why);
    }
  }

  /** A list longer than what is kept has no order by these columns: their values are of some rows only. */
  const long = () => rows.length > KEPT_ROWS;

  function* targets(): Iterable<TRow> {
    if (!long()) {
      yield* rows;
      return;
    }

    yield* drawn.rows();
    for (let at = 0; at < KEPT_ROWS - DRAWN_ROWS; at++) {
      yield rows[at];
    }
  }

  const store: Store<TRow> = { subscribe: told.subscribe, shown };

  /** Lets go of what is kept of rows that are neither read for the whole list nor on screen. */
  function trim() {
    const kept = new Set<string | undefined>();
    for (const row of targets()) {
      kept.add(named(row)?.key);
    }

    for (const key of answers.keys()) {
      if (!kept.has(key)) {
        answers.delete(key);
      }
    }
  }

  function note(held: Held, label: string, next: Told, readAt: number) {
    const before = held.values.get(label);
    if (before?.state !== next.state || before.value !== next.value || before.why !== next.why) {
      changed.add(label);
    }

    held.values.set(label, { ...next, readAt, stale: false });
  }

  async function ask(batch: ReadonlyArray<readonly [TRow, Named]>, labels: string[]) {
    const call = ++calls;
    const keys = batch.map(([row, name]) => {
      let held = answers.get(name.key);
      if (held === undefined || held.incarnation !== name.incarnation) {
        held = {
          row,
          incarnation: name.incarnation,
          revision: name.revision,
          asked: new Map(),
          values: new Map(),
        };
        answers.set(name.key, held);
      } else if (held.row !== row) {
        // What is known stays while the changed row is read again.
        if (name.revision === undefined || held.revision !== name.revision) {
          held.asked.clear();
        }

        held.row = row;
        held.revision = name.revision;
      }

      for (const label of labels) {
        held.asked.set(label, call);
      }

      return name.key;
    });

    /** Each label of each row of the batch that no later call has asked for again. */
    const each = (
      hear: (held: Held, name: Named, label: string, at: number, index: number) => void,
    ) => {
      batch.forEach(([, name], at) => {
        const held = answers.get(name.key);
        labels.forEach((label, index) => {
          if (held?.asked.get(label) === call) {
            hear(held, name, label, at, index);
          }
        });
      });
    };

    const missing = (why: string, failed: boolean) => {
      each((held, _name, label) => {
        const before = held.values.get(label);
        if (before?.state === 'value' || before?.state === 'none') {
          before.stale = true;
        } else {
          note(held, label, { state: 'unknown', why }, 0);
        }

        // While the call is still out, its answer is waited for and the label is not asked anew.
        if (failed) {
          again.push([held, label]);
        }
      });
      told.tell();
    };

    const late = Promise.withResolvers<void>();
    const timer = setTimeout(() => {
      missing('No answer yet.', false);
      late.resolve();
    }, LATE_MS);
    await Promise.race([
      columnLabels(pluginID, connection, type, labels, keys).then(
        (answered) => {
          if (!live) {
            return;
          }

          each((held, name, label, at, index) => {
            const row = answered[at];
            if (row === null || row === undefined) {
              note(held, label, { state: 'unknown', why: 'The host does not hold this row.' }, 0);
              again.push([held, label]);
            } else if (
              name.incarnation !== '' &&
              row.incarnation &&
              row.incarnation !== name.incarnation
            ) {
              note(held, label, { state: 'unknown', why: 'The object was replaced.' }, 0);
            } else {
              note(held, label, row.labels[index], Date.now());
            }
          });
          told.tell();
          if (!running) {
            finish();
          }
        },
        () => {
          if (live) {
            missing('Could not be read.', true);
          }
        },
      ),
      late.promise,
    ]);
    clearTimeout(timer);
  }

  /** The next rows that have something to be asked: new ones, changed ones, and all when a label is ticked. */
  function nextBatch(labels: readonly string[]): Array<readonly [TRow, Named]> {
    const batch: Array<readonly [TRow, Named]> = [];
    const taken = new Map<string, string>();
    for (const row of targets()) {
      const name = named(row);
      if (name === undefined || name.connection !== connection) {
        continue;
      }

      const first = taken.get(name.key);
      if (first !== undefined) {
        // Another object under one record is not the one that is read.
        if (first !== name.incarnation && !others.has(row as WeakKey)) {
          others.add(row as WeakKey);
          // Its cell waits for no read: it is told now.
          told.tell();
        }

        continue;
      }

      // The first row of a record stands for it: another row of it, with another revision, would have it asked for ever.
      taken.set(name.key, name.incarnation);
      others.delete(row as WeakKey);
      const held = answers.get(name.key);
      const current =
        held !== undefined &&
        held.incarnation === name.incarnation &&
        (name.revision === undefined ? held.row === row : held.revision === name.revision);
      if (!current || labels.some((label) => !held.asked.has(label))) {
        batch.push([row, name]);
        if (batch.length === CALL_ROWS) {
          break;
        }
      }
    }

    return batch;
  }

  /** A list waits for the layout's time from its first rows with a ticked column: for the order, and for a connection to say what it serves. */
  function startWait() {
    if (rows.length > 0 && ticked.length > 0 && wait === undefined) {
      wait = setTimeout(() => {
        waited = true;
        tell();
      }, FIRST_READ_MS);
    }
  }

  /** What the ticked columns are called is kept with the layout, for when their plugin is gone. */
  function remember() {
    // Of what is offered now alone: a column that stays on screen after its plugin went keeps the name it had.
    const now = eligible();
    columnLayout?.store.name(
      columnLayout.scope,
      new Map(
        shownOffers()
          .filter(({ id }) => now.has(id))
          .map(({ id, header, binding }) => [
            id,
            `${header}, from ${cleanText(contributorName(latest.current.entries, authority, contributorOf(binding)), 80)}`,
          ]),
      ),
    );
  }

  /** One call at a time, for as long as rows wait to be asked. */
  async function run() {
    scheduled = false;
    if (live && ticked.length > 0) {
      startWait();
      remember();
    }

    if (running || !live || rows.length === 0 || ticked.length === 0) {
      return;
    }

    running = true;
    for (;;) {
      const labels = wanted();
      const batch = labels.length === 0 ? [] : nextBatch(labels);
      if (!live || batch.length === 0) {
        break;
      }

      for (let from = 0; from < labels.length && live; from += CALL_LABELS) {
        await ask(batch, labels.slice(from, from + CALL_LABELS));
      }

      if (answers.size > KEPT_ROWS) {
        trim();
      }
    }

    running = false;
    finish();
  }

  function schedule() {
    if (!scheduled) {
      scheduled = true;
      queueMicrotask(() => {
        void run();
      });
    }
  }

  /** The values are in: the columns whose values changed are other columns now, once for all the calls. */
  function finish() {
    const first = !ready;
    ready = true;
    // A list with no order by these columns has nothing to sort again: its cells hear of values on their own.
    const moved = changed.size > 0 && !long();
    for (const label of moved ? changed : []) {
      versions.set(label, (versions.get(label) ?? 0) + 1);
    }

    changed.clear();
    if (live && (first || moved)) {
      tell();
    }
  }

  function column(offer: Offer): DataTableColumn<TRow> & { readonly group: string } {
    const { id, header, declared, binding } = offer;
    const { label } = declared.value;
    const version = label === undefined ? 0 : (versions.get(label) ?? 0);
    const sorts = label !== undefined && !long();
    const before = built.get(id);
    if (
      before?.binding === binding &&
      before.version === version &&
      (before.column.sortKey !== undefined) === sorts
    ) {
      return before.column;
    }

    const contributor = contributorOf(binding);
    const name = contributorName(latest.current.entries, authority, contributor);
    const next = {
      id,
      header,
      group: cleanText(name, 80),
      mark: contributorMark(latest.current.entries, authority, contributor),
      note: `from ${cleanText(name, 80)}`,
      defaultHidden: true as const,
      fit: 'fixed' as const,
      width: WIDTHS[declared.width ?? 'normal'],
      align: declared.align,
      cell: (row: TRow) => (
        <OfferedCell store={store} row={row} offer={offer} links={links} recordOf={recordOf} />
      ),
      ...(sorts
        ? {
            sortKey: (row: TRow) => {
              const [state, , words] = partsOf(shown(row, offer));
              return state === 'value' ? words : undefined;
            },
            sortKind: 'text' as const,
          }
        : {}),
    };
    built.set(id, { binding, version, column: next });
    return next;
  }

  function columns(layout: DataTableLayout | undefined, asDrawn?: ListPageViewV1<TRow>['record']) {
    vouched = asDrawn ?? vouched;
    const hidden = new Set(layout?.hidden);
    const listed = layout?.order?.filter((id) => id.startsWith(OFFERED_COLUMN)) ?? [];
    ticked = listed.filter((id) => !hidden.has(id));
    // A column the person unticked is decided anew when they tick it again.
    for (const id of decided.keys()) {
      if (!ticked.includes(id)) {
        decided.delete(id);
        built.delete(id);
      }
    }

    const now = eligible();
    const made = listed.flatMap((id) => {
      const offer = hidden.has(id) ? now.get(id) : decide(id, now);
      return offer === undefined ? [] : [column(offer)];
    });
    // The links of the drawn rows are read for the columns that are made of them.
    links?.want(
      shownOffers().flatMap(({ declared }) =>
        declared.value.linked === undefined ? [] : [declared.value.linked.kind],
      ),
    );
    schedule();
    return made;
  }

  const follower =
    window === undefined || links === undefined ? null : (
      <LinkedReads
        rows={links}
        drawn={drawn}
        recordOf={recordOf}
        refreshes={refreshes}
        pluginID={pluginID}
        window={window}
      />
    );
  let published = false;

  /** Whether the connection has yet to say what it serves for a ticked column. */
  const unsaid = () => {
    const now = eligible();
    return ticked.some((id) => !decided.has(id) && !now.has(id) && awaited(id) !== undefined);
  };

  let holding = false;
  const holds = (shownRows: readonly TRow[] | undefined) => {
    holding =
      !waited &&
      shownRows !== undefined &&
      shownRows.length > 0 &&
      ((sortsOne && !ready) || unsaid());
    return holding;
  };

  function tell() {
    // Until the window has read what plugins offer, a column that is not there may be on its way.
    if (!authority.read()) {
      return;
    }

    published = true;
    const mine = linked;
    publish({
      follower: (
        <>
          <Fragment key="linked">{mine?.follower}</Fragment>
          {follower}
        </>
      ),
      holds,
      columns: (layout, now) => [...(mine?.columns(layout) ?? []), ...columns(layout, now)],
      // In the host's order, so that a tick moves no row of the chooser.
      offered: () => [
        ...(mine?.offered() ?? []),
        ...inHostOrder([...eligible().values()]).map((offer) => {
          const { id, header, group, mark } = column(offer);
          return { id, header, group, mark, defaultHidden: true as const };
        }),
      ],
      refreshing: (readRows) => {
        const read = mine?.refreshing(readRows) ?? readRows;
        return async () => {
          for (const held of answers.values()) {
            held.asked.clear();
          }

          refreshes.tell();
          schedule();
          await read();
        };
      },
    });
  }

  function setRows(next: readonly TRow[]) {
    rows = next;
    sortsOne &&= !long();
    for (const [held, label] of again.splice(0)) {
      held.asked.delete(label);
    }

    if (rows.length > 0 && ticked.length > 0) {
      const now = eligible();
      for (const id of ticked) {
        decide(id, now);
      }
    }

    startWait();

    // What is kept of rows that have gone is let go once it is as much as what is there.
    if (answers.size > Math.min(2 * rows.length + CALL_ROWS, KEPT_ROWS)) {
      trim();
    }

    schedule();
  }

  // A list longer than what is kept reads the rows that come on screen.
  const stopDrawn = drawn.subscribe(() => {
    if (long()) {
      schedule();
    }
  });
  const stopPoint = authority.subscribePoint(POINT, tell);
  // What the window reads may offer nothing here, and then the point says nothing of it.
  const stopSlots = authority.subscribeSlots(() => {
    if (!published || holding) {
      tell();
    }
  });
  function update() {
    const { linked: mine, rows: next, recordOf: given } = latest.current;
    vouched = given;
    if (linked !== mine) {
      linked = mine;
      tell();
    }

    // A page may give its `record` later than its rows, and a new function on every render: only that it came is followed.
    if (seen !== next || vouches !== (given !== undefined)) {
      seen = next;
      vouches = given !== undefined;
      setRows(next ?? []);
    }
  }

  tell();
  update();
  return {
    update,
    stop() {
      live = false;
      clearTimeout(wait);
      stopDrawn();
      stopPoint();
      stopSlots();
      if (token !== undefined) {
        authority.endPlacement(token);
      }
    },
  };
}
