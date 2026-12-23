import { MissingValue, type DataTableColumn } from '@omniviewdev/kit';
import { GraphQueryClient } from '@omniviewdev/runtime/api';
import type { ListPageViewV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { AccessRoute, GraphLinked, ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { useEffect, useSyncExternalStore } from 'react';
import { LINKED_COLUMN, type LinkedColumns } from '../../page/linkedColumns';
import type { WindowGraph } from './graphHost';

// The cells of the linked columns of a list, and the reads behind them. The rows that are drawn together are read together: one `Linked` call for at most fifty of them, again for a row only when what was read of it changed.

/** A row as its page vouches for it: what a read of its links is made with. */
type LinkedSubject = {
  readonly route: AccessRoute; readonly reference: ResourceReference;
  /** Which state of the row this is: the source's revision of it, else its record. */
  readonly revision: unknown;
};

type LinkedSource = { readonly pluginID: string; readonly weak: () => boolean };

const BATCH = 50;
/** The nodes a read of several types counts each type from: with one type the answer's own count is exact. */
const PER_ROOT = 100;
/** The rows whose answers are kept: more than a person scrolls through before the rows have changed. */
const HELD = 2000;

type Count = { readonly n: number; readonly atLeast: boolean; readonly first: string | undefined; readonly indexing: boolean };
type Answer = 'failed' | 'absent' | ReadonlyMap<string, Count>;
type Wanted = { readonly key: string; readonly subject: LinkedSubject; readonly types: readonly string[] };

function answerOf(answered: GraphLinked, index: number, types: readonly string[]): Answer {
  const root = answered.roots[index];
  if (root === undefined || !root.found) {
    return 'absent';
  }

  // A type that is polled is known as of its last listing; the others named are not known.
  const unknown = new Set(answered.coverage.indexing?.filter((one) => one.state !== 'indexed').map((one) => one.type));
  return new Map(types.map((type) => {
    const nodes = root.nodes.filter((node) => node.resource.reference.address.type === type);
    const only = types.length === 1;
    return [type, {
      n: only ? root.count.n : nodes.length,
      atLeast: root.count.atLeast || (!only && root.count.n > root.nodes.length),
      first: nodes[0]?.resource.reference.address.id,
      indexing: unknown.has(type),
    }];
  }));
}

function linkedRows(source: LinkedSource) {
  const held = new Map<string, { readonly revision: unknown; readonly answer: Answer | undefined }>();
  const listeners = new Set<() => void>();
  let wanted: Wanted[] = [];

  async function read(batch: readonly Wanted[]) {
    // A batch is of one route and one set of types, which any of its rows says.
    const [{ subject, types }] = batch as readonly [Wanted];
    let answered: GraphLinked | undefined;
    try {
      answered = await GraphQueryClient.Linked({
        target: { pluginID: source.pluginID, route: subject.route }, roots: batch.map((one) => one.subject.reference), types, perRoot: PER_ROOT, links: source.weak() ? 'all' : 'strong',
      });
    } catch {
      answered = undefined;
    }

    batch.forEach((one, index) => {
      // A row that changed while this was read is in a later read.
      if (held.get(one.key)?.revision === one.subject.revision) {
        held.set(one.key, { revision: one.subject.revision, answer: answered === undefined ? 'failed' : answerOf(answered, index, one.types) });
      }
    });
    listeners.forEach((listener) => {
      listener();
    });
  }

  function flush() {
    const groups = new Map<string, Wanted[]>();
    for (const one of wanted) {
      const group = JSON.stringify([one.subject.route, one.types]);
      const members = groups.get(group);
      if (members === undefined) {
        groups.set(group, [one]);
      } else {
        members.push(one);
      }
    }

    wanted = [];
    for (const members of groups.values()) {
      for (let at = 0; at < members.length; at += BATCH) {
        void read(members.slice(at, at + BATCH));
      }
    }
  }

  return {
    subscribe(listener: () => void) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    get: (key: string) => held.get(key)?.answer,
    want(one: Wanted) {
      const before = held.get(one.key);
      if (before?.revision === one.subject.revision) {
        return;
      }

      // The answer of the row as it was stands until the row as it is has been read.
      held.set(one.key, { revision: one.subject.revision, answer: before?.answer });
      if (held.size > HELD) {
        held.delete(held.keys().next().value!);
      }

      if (wanted.length === 0) {
        queueMicrotask(flush);
      }

      wanted.push(one);
    },
  };
}

/** The types that can be columns of a list of `type`: those something can join to it, the probable ones only with probable links on. `partial` says that not every type is known yet. */
async function offeredTypes(source: LinkedSource, route: AccessRoute, type: string): Promise<{ readonly types: readonly string[]; readonly partial: boolean }> {
  const { linkedTypes } = await GraphQueryClient.Catalog({ target: { pluginID: source.pluginID, route }, type });
  const weak = source.weak();
  return { types: [...new Set(linkedTypes?.types.filter((one) => weak || !one.weak).map((one) => one.type))], partial: linkedTypes?.state === 'notKnownYet' };
}

type LinkedCellProps = { readonly rows: ReturnType<typeof linkedRows>; readonly subject: LinkedSubject; readonly type: string; readonly types: readonly string[]; readonly header: string };

function LinkedCell({ rows, subject, type, types, header }: LinkedCellProps) {
  const key = JSON.stringify([subject.route, subject.reference.address, subject.reference.incarnation, types]);
  const answer = useSyncExternalStore(rows.subscribe, () => rows.get(key));
  useEffect(() => {
    rows.want({ key, subject, types });
  }, [rows, key, subject, types]);

  if (answer === undefined) {
    return '…';
  }

  if (answer === 'failed' || answer === 'absent') {
    return <MissingValue name={header} reason={answer === 'failed' ? 'The read failed.' : 'Not in the history.'} />;
  }

  const count = answer.get(type);
  if (count === undefined || count.n === 0) {
    // Zero is told only where the read says that there is none: a lower bound of nothing is no count.
    if (count?.indexing === true) {
      return 'Indexing…';
    }

    return count?.atLeast === true ? <MissingValue name={header} reason="Not known." /> : '0';
  }

  const shown = `${String(count.n)}${count.atLeast || count.indexing ? '+' : ''}`;
  return count.first === undefined ? shown : `${shown} · ${count.first}`;
}

function subjectOf<TRow>(recordOf: ListPageViewV1<TRow>['record'], row: TRow): LinkedSubject | undefined {
  try {
    const evidence = recordOf?.(row);
    return evidence?.record.reference.incarnation
      ? { route: evidence.route, reference: evidence.record.reference, revision: evidence.record.sourceRevision ?? evidence.record }
      : undefined;
  } catch {
    // A faulty page adapter vouches for nothing.
    return undefined;
  }
}

/**
 * Makes the linked columns of a list of which `first` is a row, and tells them to `publish`: at once, and again when what they offer is known or has changed. The returned function ends it.
 */
export function followLinked<TRow>(
  window: WindowGraph, pluginID: string, recordOf: NonNullable<ListPageViewV1<TRow>['record']>, first: TRow, publish: (columns: LinkedColumns<TRow>) => void,
): () => void {
  const source: LinkedSource = { pluginID, weak: () => window.getSnapshot().weakLinks };
  const rows = linkedRows(source);
  const listed = subjectOf(recordOf, first);
  let live = true;
  let offered: readonly string[] = [];
  // Whether the last answer was short of some types: it is asked for again once it has been offered.
  let partial = false;

  function column(type: string, types: readonly string[]): DataTableColumn<TRow> {
    const header = `Linked: ${type}`;
    return {
      id: `${LINKED_COLUMN}${type}`, header, fit: 'fixed', width: 200,
      cell: (row) => {
        const subject = subjectOf(recordOf, row);
        return subject === undefined ? null : <LinkedCell rows={rows} subject={subject} type={type} types={types} header={header} />;
      },
    };
  }

  function ask() {
    if (listed === undefined) {
      return;
    }

    void offeredTypes(source, listed.route, listed.reference.address.type).then((answer) => {
      if (live) {
        offered = answer.types;
        partial = answer.partial;
        tell();
      }
    }, () => undefined);
  }

  function tell() {
    publish({
      columns: (layout) => {
        const named = layout?.order?.filter((id) => id.startsWith(LINKED_COLUMN)) ?? [];
        const drawn = named.filter((id) => layout?.hidden?.includes(id) !== true).map((id) => id.slice(LINKED_COLUMN.length));
        return named.map((id) => column(id.slice(LINKED_COLUMN.length), drawn));
      },
      offered: () => {
        if (partial) {
          partial = false;
          ask();
        }

        return offered.map((type) => ({ id: `${LINKED_COLUMN}${type}`, header: `Linked: ${type}`, group: 'Linked' }));
      },
    });
  }

  tell();
  ask();
  return () => {
    live = false;
  };
}
