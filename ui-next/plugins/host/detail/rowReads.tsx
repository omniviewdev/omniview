import {
  Link,
  type LinkedResource,
  MiddleEllipsis,
  MissingValue,
  PendingValue,
  ResourceGlyph,
  Stack,
  type DataTableColumn,
  Text,
} from '@omniviewdev/kit';
import { GraphQueryClient, useGraphBinding } from '@omniviewdev/runtime/api';
import type { ListPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';
import {
  typeVisualKey,
  type AccessRoute,
  type DataState,
  type GraphLinked,
  type GraphNode,
  type ResourceReference,
} from '@omniviewdev/runtime/ui/v2';
import { useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import { createKindsPort } from '../../../graph/kinds';
import type { DrawnRows } from '../../../page/drawnRows';
import { cleanText } from '../../../shell/core/fields/text';
import { LINKED_COLUMN, type LinkedColumns } from '../../../page/linkedColumns';
import type { WindowGraph } from '../relationships/graphHost';
import { addListener } from '../../../listen';

// The reads of what drawn rows are linked to, and the person's linked columns that show it (contributed columns of links read through here too). The table says which rows are drawn (`page/drawnRows.ts`); for each column those rows are read together, at most fifty of them, by one view of the host's
// (the `linked` graph binding). The host reads the view again when the links, or what it knows of them, changed, so a cell is never left at what was last read of it. One read of a column is in flight at a time, and the next one asks
// for the rows that are drawn by then. The list's Refresh reads again.

/** A row as its page vouches for it: what a read of its links is made with. */
export type LinkedSubject = { readonly route: AccessRoute; readonly reference: ResourceReference };

/** A value read before what would have replaced it was read: muted, cut like any value, and said in the tip before when it was read. `said`: what the tip says where the drawn text is a mark. */
export function OldValue({
  text,
  said = text,
  readAt,
}: {
  readonly text: string;
  readonly said?: string;
  readonly readAt: number;
}) {
  const tip = `${said} · Read ${new Date(readAt).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}`;
  return (
    <Text as="p" tone="muted">
      <MiddleEllipsis data-ov-tip={tip}>{text}</MiddleEllipsis>
    </Text>
  );
}

/** How long after a read that changes overtook it is made again, and the longest it waits as that goes on. */
const REREAD_MS = 2000;
const REREAD_MOST_MS = 30_000;

/** The first resource a row is linked to: its name, the mark of its type and how it is reached. */
export type Linked = {
  readonly name: string;
  readonly type: string;
  readonly target: LinkedResource;
};

type Count = {
  readonly n: number;
  readonly atLeast: boolean;
  readonly first: Linked | 'withheld' | undefined;
  /** Why the index of keys may not know them all, and nothing where it does. */
  readonly indexing: string | undefined;
  readonly readAt: number;
  readonly stale?: true;
};
/** What a cell says of its row: a count, that the history has no such row, or why nothing is known. */
type Answer = Count | { readonly missing: string };
type Shown = { readonly key: string; readonly subject: LinkedSubject };
/** A row's answers are kept by the object it stands for. */
const keyOf = ({ route, reference }: LinkedSubject): string =>
  JSON.stringify([route, reference.address, reference.incarnation]);
type Batch = {
  readonly id: string;
  readonly type: string;
  readonly route: AccessRoute;
  readonly rows: readonly Shown[];
};

const BATCH = 50;
/** The most characters of the roots that one view names: a binding of a view is bounded. */
const BATCH_TEXT = 12_000;
/** The rows whose answers are kept: more than a person scrolls through before the rows have changed. */
const HELD = 2000;

const ABSENT: Answer = { missing: 'Not in the history.' };

/** What a state of the view says of a row that it has no answer for, and whether that takes away a count that was read: nothing where the view is being read, or answered. */
function missingBy({
  phase,
  error,
}: DataState): { readonly missing: string; readonly final: boolean } | undefined {
  if (phase === 'loading' || phase === 'ready' || phase === 'idle') {
    return undefined;
  }

  if (phase === 'denied') {
    return { missing: 'Not permitted.', final: true };
  }

  if (error?.reason === 'not_connected' || error?.reason === 'not_recorded') {
    return {
      missing: error.reason === 'not_connected' ? 'Not connected.' : 'Not recorded.',
      final: true,
    };
  }

  return { missing: error?.message ?? 'The read failed.', final: false };
}

/** Nothing of a resource that the person may not read: the host is told its plugin and its type, and there is nothing to name or to open. */
function linkedOf(node: GraphNode | undefined): Linked | 'withheld' | undefined {
  if (node?.stub !== undefined) {
    return 'withheld';
  }

  const reference = node?.resource.reference;
  if (node === undefined || reference === undefined) {
    return undefined;
  }

  const { address, incarnation } = reference;
  return {
    name: cleanText(address.id, 256),
    type: typeVisualKey(address.provider, address.type),
    target: {
      plugin: node.resource.pluginID,
      connection: node.resource.route.connection,
      reference: { address, incarnation },
    },
  };
}

/**
 * Why links of a type may be missing, by the states that the index names of it. A type that is polled is known as of its last listing; the others named are not all known: some are being listed, or
 * what was listed last failed or left some out, which can stay so.
 */
function indexingOf(answered: GraphLinked, type: string): string | undefined {
  const waited = (answered.coverage.indexing ?? []).filter(
    (one) => one.type === type && one.state !== 'indexed',
  );
  if (waited.length === 0) {
    return undefined;
  }

  return waited.every((one) => one.state === 'failed')
    ? 'Not all could be read.'
    : 'Still listing.';
}

function countOf(answered: GraphLinked, index: number, type: string): Answer {
  const root = answered.roots[index];
  if (root === undefined || !root.found) {
    return ABSENT;
  }

  return {
    n: root.count.n,
    readAt: Date.now(),
    atLeast: root.count.atLeast,
    first: linkedOf(root.nodes[0]),
    indexing: indexingOf(answered, type),
  };
}

export function signal() {
  const listeners = new Set<() => void>();
  return {
    subscribe: (listener: () => void) => addListener(listeners, listener),
    tell: () => {
      listeners.forEach((listener) => {
        listener();
      });
    },
  };
}

/** The reads of the links of drawn rows: which types are wanted as columns, which rows are drawn, and what is known of each. */
export function linkedRows() {
  let drawn = new Map<string, LinkedSubject>();
  let types: readonly string[] = [];
  const answers = new Map<string, Answer>();
  const membership = signal();
  const answered = signal();
  let version = 0;
  let told = false;

  // Said while a list is drawn too: the reads are told after it, once.
  function changed() {
    if (!told) {
      told = true;
      queueMicrotask(() => {
        told = false;
        version += 1;
        membership.tell();
      });
    }
  }

  return {
    membership: membership.subscribe,
    version: () => version,
    answered: answered.subscribe,
    get: (type: string, key: string) => answers.get(`${type}\n${key}`),
    /** The types that are columns of the list now. */
    want(next: readonly string[]) {
      const wanted = [...new Set(next)];
      if (wanted.join('\n') !== types.join('\n')) {
        types = wanted;
        changed();
      }
    },
    wants: () => types.length > 0,
    /** The rows that are drawn now. */
    draw(subjects: readonly LinkedSubject[]) {
      const next = new Map(subjects.map((subject) => [keyOf(subject), subject]));
      if (next.size !== drawn.size || [...next.keys()].some((key) => !drawn.has(key))) {
        drawn = next;
        changed();
      }
    },
    /** The reads that the rows drawn now make. */
    batches(): readonly Batch[] {
      const batches: Batch[] = [];
      for (const type of types) {
        const routes = new Map<string, { readonly chunks: Shown[][]; size: number }>();
        for (const [key, subject] of drawn) {
          const route = JSON.stringify(subject.route);
          const own = routes.get(route) ?? { chunks: [], size: 0 };
          routes.set(route, own);
          const text = JSON.stringify(subject.reference).length;
          let last = own.chunks.at(-1);
          if (last === undefined || last.length === BATCH || own.size + text > BATCH_TEXT) {
            last = [];
            own.chunks.push(last);
            own.size = 0;
          }

          last.push({ key, subject });
          own.size += text;
        }

        for (const [route, { chunks }] of routes) {
          chunks.forEach((chunk, index) => {
            batches.push({
              id: `${type}\n${route}\n${String(index)}`,
              type,
              route: chunk[0].subject.route,
              rows: chunk,
            });
          });
        }
      }

      return batches;
    },
    /** What the view of a batch says now. */
    hear(type: string, rows: readonly Shown[], data: GraphLinked | undefined, state: DataState) {
      const missing = missingBy(state);
      rows.forEach(({ key }, index) => {
        const id = `${type}\n${key}`;
        const before = answers.get(id);
        let next: Answer | undefined;
        if (data !== undefined && state.phase === 'ready') {
          next = countOf(data, index, type);
        } else if (
          missing !== undefined &&
          (missing.final || before === undefined || 'missing' in before)
        ) {
          // Lost access, a connection that is gone and one that is not recorded take the count away; another failure says nothing of a count that was read.
          next = { missing: missing.missing };
        } else if (missing !== undefined && before !== undefined && 'n' in before) {
          next = { ...before, stale: true };
        }

        if (next !== undefined) {
          answers.delete(id);
          answers.set(id, next);
        }
      });
      while (answers.size > HELD) {
        answers.delete(answers.keys().next().value!);
      }

      answered.tell();
    },
  };
}

export type LinkedRows = ReturnType<typeof linkedRows>;
type Rows = LinkedRows;
type Refreshes = ReturnType<typeof signal>;

type ReadProps = {
  readonly rows: Rows;
  readonly refreshes: Refreshes;
  readonly pluginID: string;
  readonly weak: boolean;
  readonly batch: Batch;
};

function LinkedRead({ rows, refreshes, pluginID, weak, batch }: ReadProps) {
  const wanted = { id: batch.rows.map(({ key }) => key).join('\n'), rows: batch.rows };
  const [asked, setAsked] = useState(wanted);
  const { data, state, refresh } = useGraphBinding({
    source: 'graph',
    read: 'linked',
    request: {
      target: { pluginID, route: batch.route },
      roots: asked.rows.map(({ subject }) => subject.reference),
      types: [batch.type],
      perRoot: 1,
      links: weak ? 'all' : 'strong',
    },
  });
  // One read in flight: the rows that are drawn now are asked for when the last ask is answered.
  if (asked.id !== wanted.id && state.phase !== 'loading') {
    setAsked(wanted);
  }

  useEffect(() => {
    rows.hear(batch.type, asked.rows, data, state);
  }, [rows, batch.type, asked, data, state]);
  // A read that the graph threw away because resources changed under it is made again, calmly: in a busy connection something always changes, and nothing else would ask.
  const overtaken = state.phase !== 'ready' && state.error?.reason === 'population_changed';
  useEffect(() => {
    if (!overtaken) {
      return undefined;
    }

    let wait = REREAD_MS;
    let timer: ReturnType<typeof setTimeout>;
    const later = () => {
      timer = setTimeout(() => {
        // A window that nobody sees asks nothing. A refresh that fails says so in the read's state.
        if (!document.hidden) {
          wait = Math.min(2 * wait, REREAD_MOST_MS);
          refresh().catch(() => undefined);
        }

        later();
      }, wait);
    };

    later();
    return () => {
      clearTimeout(timer);
    };
  }, [overtaken, refresh]);
  useEffect(
    () =>
      refreshes.subscribe(() => {
        void refresh();
      }),
    [refreshes, refresh],
  );
  return null;
}

type ReadsProps<TRow> = {
  readonly rows: Rows;
  readonly drawn: DrawnRows<TRow>;
  readonly recordOf: (row: TRow) => ReturnType<NonNullable<ListPageViewV1<TRow>['record']>>;
  readonly refreshes: Refreshes;
  readonly pluginID: string;
  readonly window: WindowGraph;
};

export function LinkedReads<TRow>({
  rows,
  drawn,
  recordOf,
  refreshes,
  pluginID,
  window,
}: ReadsProps<TRow>) {
  // The compiler passed this over while the hook-dependency suppression below was one it reads; it still must.
  'use no memo';
  const version = useSyncExternalStore(rows.membership, rows.version);
  const wants = useSyncExternalStore(rows.membership, rows.wants);
  const { weakLinks } = window.relationships;
  const weak = useSyncExternalStore(weakLinks.subscribe, weakLinks.getSnapshot);
  // A list with no linked column follows no row.
  useEffect(() => {
    if (!wants) {
      return undefined;
    }

    const read = () => {
      rows.draw(drawn.rows().flatMap((row) => subjectOf(recordOf, row) ?? []));
    };

    const stop = drawn.subscribe(read);
    read();
    return stop;
  }, [wants, rows, drawn, recordOf]);
  // The batches are those of the rows drawn now, which `version` counts the changes of.
  // oxlint-disable-next-line react/exhaustive-deps
  const batches = useMemo(() => rows.batches(), [rows, version]);
  return batches.map((batch) => (
    <LinkedRead
      key={batch.id}
      rows={rows}
      refreshes={refreshes}
      pluginID={pluginID}
      weak={weak}
      batch={batch}
    />
  ));
}

/** What is known of the links of a row to a type: nothing until it is answered. The row is read where it is drawn (`LinkedReads`). */
export function useLinked(rows: Rows, subject: LinkedSubject, type: string) {
  const key = keyOf(subject);
  return useSyncExternalStore(rows.answered, () => rows.get(type, key));
}

function LinkedCell({
  rows,
  subject,
  type,
  header,
}: {
  readonly rows: Rows;
  readonly subject: LinkedSubject;
  readonly type: string;
  readonly header: string;
}) {
  const answer = useLinked(rows, subject, type);

  if (answer === undefined) {
    return <PendingValue />;
  }

  // What was read before changes overtook the next read is shown as old.
  const oldSince = 'stale' in answer && answer.stale ? answer.readAt : undefined;
  if (!('missing' in answer) && answer.n === 0 && !answer.indexing && !answer.atLeast) {
    // Zero is told only where the read says that there is none: a lower bound of nothing is no count.
    return oldSince === undefined ? '0' : <OldValue text="0" readAt={oldSince} />;
  }

  if ('missing' in answer || answer.n === 0) {
    const why = 'missing' in answer ? answer.missing : (answer.indexing ?? 'Not known.');
    return (
      <MissingValue
        state={why === 'Not permitted.' ? 'refused' : 'unknown'}
        name={header}
        reason={why}
        data-ov-tip={why}
      />
    );
  }

  const count = `${String(answer.n)}${answer.atLeast || answer.indexing ? '+' : ''}`;
  // What may not be named is counted and no more.
  const first = answer.first === 'withheld' ? undefined : answer.first;
  if (oldSince !== undefined) {
    return (
      <OldValue text={first === undefined ? count : `${count} · ${first.name}`} readAt={oldSince} />
    );
  }

  return first === undefined ? (
    <MiddleEllipsis data-ov-tip={count}>{count}</MiddleEllipsis>
  ) : (
    <LinkedName first={first} before={`${count} · `} />
  );
}

/** The first a row is linked to: the mark of its type and its name, which opens it where a page shows it, with what is said of the others before or after. */
export function LinkedName({
  first,
  before = '',
  after = '',
}: {
  readonly first: Linked;
  readonly before?: string;
  readonly after?: string;
}) {
  return (
    // What Copy reads of the cell (`rowCells`): one line, as it is drawn, where its parts would come apart.
    <Stack direction="row" gap={4} align="center" data-ov-words={`${before}${first.name}${after}`}>
      {before !== '' && <span>{before}</span>}
      <ResourceGlyph type={first.type} fallback="box" size={16} label={first.name} />
      <Stack>
        <Link to={{ resource: first.target }}>
          <MiddleEllipsis tail={6}>{first.name}</MiddleEllipsis>
        </Link>
      </Stack>
      {after !== '' && <Text tone="muted">{after}</Text>}
    </Stack>
  );
}

export function subjectOf<TRow>(
  recordOf: ListPageViewV1<TRow>['record'],
  row: TRow,
): LinkedSubject | undefined {
  try {
    const evidence = recordOf?.(row);
    return evidence === undefined
      ? undefined
      : { route: evidence.route, reference: evidence.record.reference };
  } catch {
    // A faulty page adapter vouches for nothing.
    return undefined;
  }
}

/** A type that can be a column, with the connection of its plugin that is asked what it calls it. */
type Offered = { readonly type: string; readonly pluginID: string; readonly connection: string };

/**
 * Makes the linked columns of a list of which `first` is a row, and tells them to `publish`: at once, and again when what they offer, or what it is called, has changed. The returned function ends it.
 */
export function followLinked<TRow>(
  window: WindowGraph,
  pluginID: string,
  latest: { readonly current: ListPageViewV1<TRow>['record'] },
  first: TRow,
  drawn: DrawnRows<TRow>,
  publish: (columns: LinkedColumns<TRow>) => void,
): () => void {
  // A page may give a new function on every render: a cell reads the latest.
  const recordOf = (row: TRow) => latest.current?.(row);
  const rows = linkedRows();
  const refreshes = signal();
  const listed = subjectOf(recordOf, first);
  const catalogOf = createKindsPort({ catalog: window.relationships.catalog });
  const names = new Map<string, ReadonlyMap<string, string>>();
  const naming = new Set<string>();
  let offered: readonly Offered[] = [];
  let asking = false;
  let live = true;

  const catalogKey = (one: Offered) => JSON.stringify([one.pluginID, one.connection]);
  const headerOf = (type: string) => {
    const one = offered.find((each) => each.type === type);
    return `Linked: ${(one === undefined ? undefined : names.get(catalogKey(one))?.get(type)) ?? type}`;
  };

  // What the types are called, asked of each plugin once: a failure is asked again with the next offer.
  function nameOf(one: Offered) {
    const key = catalogKey(one);
    if (names.has(key) || naming.has(key)) {
      return;
    }

    naming.add(key);
    void catalogOf(one.pluginID, one.connection).then(
      (kinds) => {
        names.set(key, kinds.names);
        naming.delete(key);
        if (live) {
          tell();
        }
      },
      () => {
        naming.delete(key);
      },
    );
  }

  function ask() {
    if (listed === undefined || asking) {
      return;
    }

    asking = true;
    void GraphQueryClient.Catalog({
      target: { pluginID, route: listed.route },
      type: listed.reference.address.type,
    }).then(
      ({ linkedTypes }) => {
        asking = false;
        const weak = window.getSnapshot().weakLinks;
        const types = new Map(
          (linkedTypes?.types ?? [])
            .filter((one) => weak || !one.weak)
            .map((one) => [
              one.type,
              { type: one.type, pluginID: one.pluginID, connection: one.connection },
            ]),
        );
        const next = [...types.values()];
        // Told only when it differs: what is offered is asked for while it is drawn.
        if (live && JSON.stringify(next) !== JSON.stringify(offered)) {
          offered = next;
          tell();
        }

        offered.forEach(nameOf);
      },
      () => {
        asking = false;
      },
    );
  }

  function column(type: string): DataTableColumn<TRow> & { readonly group: string } {
    const header = headerOf(type);
    return {
      id: `${LINKED_COLUMN}${type}`,
      header,
      group: 'Linked',
      defaultHidden: true,
      fit: 'fixed',
      width: 200,
      cell: (row) => {
        const subject = subjectOf(recordOf, row);
        return subject === undefined ? null : (
          <LinkedCell rows={rows} subject={subject} type={type} header={header} />
        );
      },
    };
  }

  const follower = (
    <LinkedReads
      rows={rows}
      drawn={drawn}
      recordOf={recordOf}
      refreshes={refreshes}
      pluginID={pluginID}
      window={window}
    />
  );

  function tell() {
    publish({
      follower,
      columns: (layout) => {
        const types =
          layout?.order
            ?.filter((id) => id.startsWith(LINKED_COLUMN) && layout.hidden?.includes(id) !== true)
            .map((id) => id.slice(LINKED_COLUMN.length)) ?? [];
        rows.want(types);
        return (
          layout?.order
            ?.filter((id) => id.startsWith(LINKED_COLUMN))
            .map((id) => column(id.slice(LINKED_COLUMN.length))) ?? []
        );
      },
      offered: () => {
        // What can link to the type may have changed since it was asked: a connection that opened, a catalog that was read.
        ask();
        return offered.map(({ type }) => ({
          id: `${LINKED_COLUMN}${type}`,
          header: headerOf(type),
          group: 'Linked',
        }));
      },
      refreshing: (readRows) => async () => {
        refreshes.tell();
        ask();
        await readRows();
      },
    });
  }

  tell();
  ask();
  return () => {
    live = false;
  };
}
