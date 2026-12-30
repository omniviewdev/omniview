import { useGraphBinding } from '@omniviewdev/runtime/api';
import { useEffect, useState } from 'react';
import type { GraphNeighbourhood } from '@omniviewdev/runtime/models';
import { relationshipsOf, type KindNames } from '../relationships/model';
import type { ActionItemV1 } from './types';

/** The targets of a delete whose users are read, at most: with more than these the count is a least one. */
const READ_TARGETS = 10;
/** How long the line says that it is looking before it says that it does not know. */
const LOOKING_MS = 5000;

/** Who uses what a delete is of, as far as it was read: nothing yet, or each user once by what names it to a person, and whether there may be more. */
export type Users =
  | { readonly looking: true }
  | { readonly looking: false; readonly names: readonly string[]; readonly more: boolean };

/** `current`: the answer is the one the binding stands by now, and is kept so. One that failed or went stale after it answered is what was read, and no whole count. */
type Answer = {
  readonly data: GraphNeighbourhood | undefined;
  readonly pending: boolean;
  readonly current: boolean;
};
type User = { readonly kind: string; readonly name: string; readonly where: string };

/**
 * One read of the graph for each target, the one that the Relationships section of its page binds: an answer the window holds is there at once, and any other comes when the hub has read it. The hooks are as many on every render: a place with no
 * target binds nothing.
 */
function useNeighbourhoods(items: readonly ActionItemV1[]): readonly Answer[] {
  return Array.from({ length: READ_TARGETS }, (_, at) => {
    const target = items[at]?.ref.target;
    // oxlint-disable-next-line react/rules-of-hooks
    const { data, state } = useGraphBinding(
      target?.reference === undefined
        ? undefined
        : {
            source: 'graph',
            read: 'neighbourhood',
            request: {
              target: {
                pluginID: target.pluginID,
                route: target.route,
                reference: target.reference,
              },
              up: 1,
              down: 1,
              links: 'strong',
            },
          },
    );
    const current = state.phase === 'ready' && state.freshness === 'live';
    return {
      data,
      pending:
        target !== undefined &&
        data === undefined &&
        (state.phase === 'idle' || state.phase === 'loading'),
      current,
    };
  });
}

/** Two of one kind and name say where they are. */
function said(users: readonly User[]): string[] {
  const labels = users.map(({ kind, name }) => `${kind} ${name}`.trim());
  const times = new Map<string, number>();
  for (const label of labels) {
    times.set(label, (times.get(label) ?? 0) + 1);
  }

  return labels
    .map((label, at) =>
      (times.get(label) ?? 0) > 1 && users[at].where !== ''
        ? `${label} (${users[at].where})`
        : label,
    )
    .sort();
}

export function useUsers(items: readonly ActionItemV1[], kinds: KindNames): Users {
  const answers = useNeighbourhoods(items);
  const [late, setLate] = useState(false);
  useEffect(() => {
    const wait = setTimeout(() => {
      setLate(true);
    }, LOOKING_MS);
    return () => {
      clearTimeout(wait);
    };
  }, []);
  if (!late && answers.some(({ pending }) => pending)) {
    return { looking: true };
  }

  const users = new Map<string, User>();
  let more = items.length > READ_TARGETS;
  for (const { data, current } of answers.slice(0, items.length)) {
    more ||= !current;
    if (data === undefined) {
      continue;
    }

    const { groups, cut, notRead, notReadAtLeast, partial, skipped, indexing, stubs } =
      relationshipsOf(data, kinds);
    // A polled type that was listed lately is known as of then: that is no gap.
    more ||=
      cut.length > 0 ||
      notRead.length > 0 ||
      notReadAtLeast ||
      partial ||
      skipped.length > 0 ||
      indexing.some(({ state, stale }) => state !== 'as-of' || stale) ||
      stubs.length > 0;
    for (const row of groups.find((group) => group.type === 'uses' && group.reading === 'in')
      ?.rows ?? []) {
      const {
        resource: { pluginID, route, reference },
      } = data.nodes[row.nodeIndex];
      if (reference !== undefined) {
        const { type, scope, id } = reference.address;
        const where = (scope ?? []).map(({ value }) => value).join('/');
        // A kind that no catalog of the window names is its token, which says nothing to a person.
        users.set(JSON.stringify([pluginID, route.connection, type, where, id]), {
          kind: row.kind === type ? '' : row.kind,
          name: row.name,
          where,
        });
      }
    }
  }

  return { looking: false, names: said([...users.values()]), more };
}
