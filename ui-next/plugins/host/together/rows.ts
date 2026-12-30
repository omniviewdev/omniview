import type { IdentityRef } from '@omniviewdev/kit';
import type { HostRecord } from '@omniviewdev/runtime/ui/v2';
import { compareText } from '../../../shell/core/values';

/** The connection of a row, as every cell of it reads it. */
export type RowOwner = {
  readonly connection: string;
  readonly name: string;
  readonly identity: IdentityRef;
  /** The word of its environment, where that must not be missed (`saidOf`): production, or one that may not hold. */
  readonly environment?: string | undefined;
  /** It does not answer now: its rows are from before. */
  readonly stale: boolean;
  /** Of when they are then (`as of 2:09 AM`). */
  readonly asOf?: string | undefined;
};

export type TogetherRow<TRow> = {
  /** The connection and the host's key of the record in it: the same after a re-read, and another for the same object of a copy of its system. What the plugin's `row` says of a key is not asked. */
  readonly key: string;
  readonly record: HostRecord;
  readonly row: TRow;
  readonly name: string;
  readonly owner: RowOwner;
};

type Held<TRow> = {
  readonly records: ReadonlyMap<string, HostRecord>;
  readonly owner: RowOwner;
  readonly rows: ReadonlyArray<TogetherRow<TRow>>;
  readonly byKey: ReadonlyMap<string, TogetherRow<TRow>>;
};

export type RowsInput = {
  readonly records: ReadonlyMap<string, HostRecord>;
  readonly owner: RowOwner;
};

const sameOwner = (a: RowOwner, b: RowOwner): boolean =>
  a.name === b.name &&
  a.stale === b.stale &&
  a.asOf === b.asOf &&
  a.environment === b.environment &&
  a.identity.visual === b.identity.visual;

/**
 * The rows of the list, made by the plugin's own `row`, once for each record. Those of a connection stand together in the order of their names, which a tie of any sort keeps: the host gives none. A connection of which nothing changed costs nothing.
 */
export function createRows<TRow>({
  row: make,
  nameOf,
}: {
  readonly row: (record: HostRecord) => TRow;
  readonly nameOf: (row: TRow, record: HostRecord) => string;
}): {
  readonly of: (parts: readonly RowsInput[]) => {
    readonly rows: ReadonlyArray<TogetherRow<TRow>>;
    /** The connections whose rows could not be made, with why: they have none. */
    readonly broken: ReadonlyMap<string, string>;
  };
} {
  const held = new Map<string, Held<TRow>>();
  const failed = new Map<string, { readonly records: unknown; readonly why: string }>();
  let last: {
    readonly parts: ReadonlyArray<Held<TRow>>;
    readonly rows: ReadonlyArray<TogetherRow<TRow>>;
  } = { parts: [], rows: [] };

  const madeOf = ({ records, owner }: RowsInput, was: Held<TRow> | undefined): Held<TRow> => {
    const kept = was !== undefined && sameOwner(was.owner, owner) ? was.owner : owner;
    const byKey = new Map<string, TogetherRow<TRow>>();
    let added = false;
    for (const [key, record] of records) {
      const before = was?.byKey.get(key);
      added ||= before === undefined;
      if (before?.record === record) {
        byKey.set(key, before.owner === kept ? before : { ...before, owner: kept });
      } else {
        const row = make(record);
        const name = nameOf(row, record);
        added ||= name !== before?.name;
        byKey.set(key, { key: `${kept.connection}\n${key}`, record, row, name, owner: kept });
      }
    }

    // What was in order stays so: the new ones alone are looked for a place.
    const rows = (was?.rows ?? []).flatMap(({ record }) => byKey.get(record.key) ?? []);
    if (added) {
      for (const [key, row] of byKey) {
        if (was?.byKey.has(key) !== true) {
          rows.push(row);
        }
      }

      rows.sort(
        (a, b) =>
          compareText(a.name, b.name) || compareText(a.record.addressKey, b.record.addressKey),
      );
    }

    return { records, owner: kept, rows, byKey };
  };

  return {
    of: (parts) => {
      const broken = new Map<string, string>();
      const now: Array<Held<TRow>> = [];
      const here = new Set(parts.map(({ owner }) => owner.connection));
      for (const connection of [...held.keys(), ...failed.keys()]) {
        if (!here.has(connection)) {
          held.delete(connection);
          failed.delete(connection);
        }
      }

      for (const part of parts) {
        const { connection } = part.owner;
        const was = held.get(connection);
        const fault = failed.get(connection);
        if (fault?.records === part.records) {
          broken.set(connection, fault.why);
          continue;
        }

        if (was?.records === part.records && sameOwner(was.owner, part.owner)) {
          now.push(was);
          continue;
        }

        try {
          const made = madeOf(part, was);
          held.set(connection, made);
          failed.delete(connection);
          now.push(made);
        } catch (error) {
          const why = error instanceof Error ? error.message : String(error);
          console.error(`[list] the rows of a connection could not be made: ${why}`, error);
          held.delete(connection);
          failed.set(connection, { records: part.records, why });
          broken.set(connection, why);
        }
      }

      if (now.length !== last.parts.length || now.some((one, at) => one !== last.parts[at])) {
        last = { parts: now, rows: now.flatMap(({ rows }) => rows) };
      }

      return { rows: last.rows, broken };
    },
  };
}
