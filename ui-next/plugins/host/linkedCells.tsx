import { MiddleEllipsis, MissingValue, type DataTableColumn, Text } from '@omniviewdev/kit';
import { GraphQueryClient, useGraphBinding } from '@omniviewdev/runtime/api';
import type { ListPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { AccessRoute, DataState, GraphLinked, ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import { createKindsPort } from '../../graph/kinds';
import { LINKED_COLUMN, type LinkedColumns } from '../../page/linkedColumns';
import type { WindowGraph } from './graphHost';

// The cells of the linked columns of a list, and the reads behind them. A cell says which row it shows while it is drawn; for each column the rows that are drawn are read together, at most fifty of them, by one view of the host's
// (the `linked` graph binding). The host reads the view again when the links, or what it knows of them, changed, so a cell is never left at what was last read of it. One read of a column is in flight at a time, and the next one asks
// for the rows that are drawn by then. The list's Refresh reads again.

/** A row as its page vouches for it: what a read of its links is made with. */
export type LinkedSubject = { readonly route: AccessRoute; readonly reference: ResourceReference };

/** A value read before what would have replaced it was read: muted, cut like any value, and said in the tip before when it was read. `said`: what the tip says where the drawn text is a mark. */
export function OldValue({ text, said = text, readAt }: { readonly text: string; readonly said?: string; readonly readAt: number }) {
  const tip = `${said} · Read ${new Date(readAt).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}`;
  return <Text as="p" tone="muted"><MiddleEllipsis data-ov-tip={tip}>{text}</MiddleEllipsis></Text>;
}

/** How long after a read that changes overtook it is made again, and the longest it waits as that goes on. */
const REREAD_MS = 2000;
const REREAD_MOST_MS = 30_000;

type Count = { readonly n: number; readonly atLeast: boolean; readonly first: string | undefined; readonly indexing: boolean; readonly readAt: number; readonly stale?: true };
/** What a cell says of its row: a count, that the history has no such row, or why nothing is known. */
type Answer = Count | { readonly missing: string };
type Shown = { readonly key: string; readonly subject: LinkedSubject };
type Batch = { readonly id: string; readonly type: string; readonly route: AccessRoute; readonly rows: readonly Shown[] };

const BATCH = 50;
/** The most characters of the roots that one view names: a binding of a view is bounded. */
const BATCH_TEXT = 12_000;
/** The rows whose answers are kept: more than a person scrolls through before the rows have changed. */
const HELD = 2000;

const ABSENT: Answer = { missing: 'Not in the history.' };

/** What a state of the view says of a row that it has no answer for, and whether that takes away a count that was read: nothing where the view is being read, or answered. */
function missingBy({ phase, error }: DataState): { readonly missing: string; readonly final: boolean } | undefined {
  if (phase === 'loading' || phase === 'ready' || phase === 'idle') {
    return undefined;
  }

  if (phase === 'denied') {
    return { missing: 'Not permitted.', final: true };
  }

  if (error?.reason === 'not_connected' || error?.reason === 'not_recorded') {
    return { missing: error.reason === 'not_connected' ? 'Not connected.' : 'Not recorded.', final: true };
  }

  return { missing: error?.message ?? 'The read failed.', final: false };
}

function countOf(answered: GraphLinked, index: number, type: string): Answer {
  const root = answered.roots[index];
  if (root === undefined || !root.found) {
    return ABSENT;
  }

  return {
    n: root.count.n, readAt: Date.now(), atLeast: root.count.atLeast, first: root.nodes[0]?.resource.reference.address.id,
    // A type that is polled is known as of its last listing; the others named are not known yet.
    indexing: answered.coverage.indexing?.some((one) => one.type === type && one.state !== 'indexed') === true,
  };
}

export function signal() {
  const listeners = new Set<() => void>();
  return {
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    tell: () => {
      listeners.forEach((listener) => {
        listener();
      });
    },
  };
}

/** The rows that are drawn, by column, and what is known of each. */
export function linkedRows() {
  const drawn = new Map<string, Map<string, { readonly subject: LinkedSubject; cells: number }>>();
  const answers = new Map<string, Answer>();
  const membership = signal();
  const answered = signal();
  let version = 0;
  let told = false;

  // The cells of one commit come and go one by one: the reads are told of them once.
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
    show(type: string, key: string, subject: LinkedSubject) {
      let rows = drawn.get(type);
      if (rows === undefined) {
        rows = new Map();
        drawn.set(type, rows);
      }

      const row = rows.get(key);
      if (row === undefined) {
        rows.set(key, { subject, cells: 1 });
        changed();
      } else {
        row.cells += 1;
      }

      return () => {
        const held = rows.get(key);
        if (held !== undefined) {
          held.cells -= 1;
          if (held.cells === 0) {
            rows.delete(key);
            changed();
          }
        }
      };
    },
    /** The reads that the rows drawn now make. */
    batches(): readonly Batch[] {
      const batches: Batch[] = [];
      for (const [type, rows] of drawn) {
        const routes = new Map<string, { readonly chunks: Shown[][]; size: number }>();
        for (const [key, { subject }] of rows) {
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
            batches.push({ id: `${type}\n${route}\n${String(index)}`, type, route: chunk[0].subject.route, rows: chunk });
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
        } else if (missing !== undefined && (missing.final || before === undefined || 'missing' in before)) {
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

type ReadProps = { readonly rows: Rows; readonly refreshes: Refreshes; readonly pluginID: string; readonly weak: boolean; readonly batch: Batch };

function LinkedRead({ rows, refreshes, pluginID, weak, batch }: ReadProps) {
  const wanted = { id: batch.rows.map(({ key }) => key).join('\n'), rows: batch.rows };
  const [asked, setAsked] = useState(wanted);
  const { data, state, refresh } = useGraphBinding({
    source: 'graph', read: 'linked',
    request: {
      target: { pluginID, route: batch.route }, roots: asked.rows.map(({ subject }) => subject.reference), types: [batch.type], perRoot: 1,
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
  useEffect(() => refreshes.subscribe(() => {
    void refresh();
  }), [refreshes, refresh]);
  return null;
}

export function LinkedReads({ rows, refreshes, pluginID, window }: { readonly rows: Rows; readonly refreshes: Refreshes; readonly pluginID: string; readonly window: WindowGraph }) {
  const version = useSyncExternalStore(rows.membership, rows.version);
  const { weakLinks } = window.relationships;
  const weak = useSyncExternalStore(weakLinks.subscribe, weakLinks.getSnapshot);
  // The batches are those of the rows drawn now, which `version` counts the changes of.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const batches = useMemo(() => rows.batches(), [rows, version]);
  return batches.map((batch) => <LinkedRead key={batch.id} rows={rows} refreshes={refreshes} pluginID={pluginID} weak={weak} batch={batch} />);
}

/** What is known of the links of a drawn row to a type: the row is read with the others that are drawn for as long as the caller is mounted. Nothing until it is answered. */
export function useLinked(rows: Rows, subject: LinkedSubject, type: string) {
  const { address, incarnation } = subject.reference;
  const key = JSON.stringify([subject.route, address, incarnation]);
  // The key says all of the subject.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => rows.show(type, key, subject), [rows, type, key]);
  return useSyncExternalStore(rows.answered, () => rows.get(type, key));
}

function LinkedCell({ rows, subject, type, header }: { readonly rows: Rows; readonly subject: LinkedSubject; readonly type: string; readonly header: string }) {
  const answer = useLinked(rows, subject, type);

  if (answer === undefined) {
    return '…';
  }

  // What was read before changes overtook the next read is shown as old.
  const oldSince = 'stale' in answer && answer.stale ? answer.readAt : undefined;

  if (!('missing' in answer) && answer.n === 0) {
    // Zero is told only where the read says that there is none: a lower bound of nothing is no count.
    if (answer.indexing) {
      return 'Indexing…';
    }

    if (!answer.atLeast) {
      return oldSince === undefined ? '0' : <OldValue text="0" readAt={oldSince} />;
    }
  }

  if ('missing' in answer || answer.n === 0) {
    const why = 'missing' in answer ? answer.missing : 'Not known.';
    return <MissingValue name={header} reason={why} data-ov-tip={why} />;
  }

  const count = `${String(answer.n)}${answer.atLeast || answer.indexing ? '+' : ''}`;
  const text = answer.first === undefined ? count : `${count} · ${answer.first}`;
  return oldSince === undefined ? <MiddleEllipsis data-ov-tip={text}>{text}</MiddleEllipsis> : <OldValue text={text} readAt={oldSince} />;
}

export function subjectOf<TRow>(recordOf: ListPageViewV1<TRow>['record'], row: TRow): LinkedSubject | undefined {
  try {
    const evidence = recordOf?.(row);
    return evidence === undefined ? undefined : { route: evidence.route, reference: evidence.record.reference };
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
  window: WindowGraph, pluginID: string, latest: { readonly current: ListPageViewV1<TRow>['record'] }, first: TRow, publish: (columns: LinkedColumns<TRow>) => void,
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
    void catalogOf(one.pluginID, one.connection).then((kinds) => {
      names.set(key, kinds.names);
      naming.delete(key);
      if (live) {
        tell();
      }
    }, () => {
      naming.delete(key);
    });
  }

  function ask() {
    if (listed === undefined || asking) {
      return;
    }

    asking = true;
    void GraphQueryClient.Catalog({ target: { pluginID, route: listed.route }, type: listed.reference.address.type }).then(({ linkedTypes }) => {
      asking = false;
      const weak = window.getSnapshot().weakLinks;
      const types = new Map((linkedTypes?.types ?? []).filter((one) => weak || !one.weak).map((one) => [one.type, { type: one.type, pluginID: one.pluginID, connection: one.connection }]));
      const next = [...types.values()];
      // Told only when it differs: what is offered is asked for while it is drawn.
      if (live && JSON.stringify(next) !== JSON.stringify(offered)) {
        offered = next;
        tell();
      }

      offered.forEach(nameOf);
    }, () => {
      asking = false;
    });
  }

  function column(type: string): DataTableColumn<TRow> & { readonly group: string } {
    const header = headerOf(type);
    return {
      id: `${LINKED_COLUMN}${type}`, header, group: 'Linked', defaultHidden: true, fit: 'fixed', width: 200,
      cell: (row) => {
        const subject = subjectOf(recordOf, row);
        return subject === undefined ? null : <LinkedCell rows={rows} subject={subject} type={type} header={header} />;
      },
    };
  }

  const follower = <LinkedReads rows={rows} refreshes={refreshes} pluginID={pluginID} window={window} />;

  function tell() {
    publish({
      follower,
      columns: (layout) => layout?.order?.filter((id) => id.startsWith(LINKED_COLUMN)).map((id) => column(id.slice(LINKED_COLUMN.length))) ?? [],
      offered: () => {
        // What can link to the type may have changed since it was asked: a connection that opened, a catalog that was read.
        ask();
        return offered.map(({ type }) => ({ id: `${LINKED_COLUMN}${type}`, header: headerOf(type), group: 'Linked' }));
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
