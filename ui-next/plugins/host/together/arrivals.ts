import type { HostRecord } from '@omniviewdev/runtime/ui/v2';
import type { UnionPart } from '../../../../packages/omniviewdev-runtime/src/viewdata/unionView';

type Records = ReadonlyMap<string, HostRecord>;

/** Where the person is. */
export type Presence = {
  /** The pointer or the focus is in the rows. */
  readonly engaged: boolean;
  /** They have been there, or scrolled, since the list opened. */
  readonly touched: boolean;
  /** The list is being scrolled: where it stands is not known to the page to the pixel, so its rows do not change under it. */
  readonly moving?: boolean | undefined;
};

export type Arrived = {
  /** What is shown of each connection that has rows. */
  readonly shown: ReadonlyMap<string, Records>;
  readonly held: ReadonlyArray<{ readonly connection: string; readonly rows: number }>;
  /** Of `shown`, those whose rest is still on its way, with how many are shown. */
  readonly early: ReadonlyMap<string, number>;
  /** Goes up each time that a connection has other rows: a list that is scrolled then keeps what stands at its top. */
  readonly came: number;
};

/**
 * Which rows of the list are shown as they come. While nothing was touched the first ones are shown as soon as they are here, though each later step moves them. The rest of a connection comes in once and whole; while the pointer or the focus is in the rows it waits
 * until the person asks. From then on its rows change as in any list. Rows that their connection takes back go at once.
 */
export function createArrivals(): {
  readonly take: (parts: readonly UnionPart[], presence: Presence) => Arrived;
  /** The person asks for the rows that wait. */
  readonly release: () => void;
} {
  const whole = new Set<string>();
  const first = new Map<string, Records>();
  // A wait that has begun ends when the person asks: the button that ends it does not go from under the pointer.
  const waits = new Set<string>();
  let asked = false;
  let came = 0;
  let last: ReadonlyMap<string, Records> = new Map();
  return {
    release: () => {
      asked = true;
    },
    take: (parts, { engaged, touched }) => {
      const here = new Set(parts.map(({ member }) => member.connection));
      for (const connection of [...whole, ...first.keys()]) {
        if (!here.has(connection)) {
          whole.delete(connection);
          first.delete(connection);
        }
      }

      const listed =
        first.size > 0 ||
        parts.some(
          ({ member, arrived, records }) =>
            arrived && records.size > 0 && whole.has(member.connection),
        );
      const shown = new Map<string, Records>();
      const held: Array<{ readonly connection: string; readonly rows: number }> = [];
      for (const { member, records, arrived, first: some } of parts) {
        const { connection } = member;
        if (arrived) {
          if (!whole.has(connection)) {
            const before = first.get(connection);
            if ((engaged || waits.has(connection)) && listed && !asked && records.size > 0) {
              held.push({ connection, rows: Math.max(records.size - (before?.size ?? 0), 0) });
              if (before !== undefined) {
                shown.set(connection, before);
              }

              continue;
            }

            whole.add(connection);
            first.delete(connection);
          }

          shown.set(connection, records);
          continue;
        }

        whole.delete(connection);
        if (some === undefined) {
          first.delete(connection);
        } else if (!engaged && !touched) {
          // The map goes on growing: this is what is shown of it.
          first.set(connection, new Map(some));
        }

        const early = first.get(connection);
        if (early !== undefined) {
          shown.set(connection, early);
        }
      }

      asked = false;
      waits.clear();
      for (const { connection } of held) {
        waits.add(connection);
      }

      if ([...shown].some(([connection, records]) => last.get(connection) !== records)) {
        came += 1;
      }

      last = shown;
      return {
        shown,
        held,
        early: new Map([...first].map(([connection, { size }]) => [connection, size])),
        came,
      };
    },
  };
}
