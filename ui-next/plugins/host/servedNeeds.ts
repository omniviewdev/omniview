import { isPlacementOf, type Answered } from '@omniviewdev/runtime/internal/extensions-v2';
import type { Asking, ExtensionAuthority } from './extensionAuthority';
import type { PreparedEdge } from './extensionContract';

// What placements and pages ask of catalogs, and what is answered. It is loaded with the followers (`ServesFollowers.tsx`) and not with the window: the authority holds only the data.

/** What the rows of a point ask at an outlet, a key for each answer needed, with the plugin whose offer asks. */
function neededBy([, , , , snapshot]: Asking, point: string, at: Parameters<NonNullable<PreparedEdge['rules']>['neededBy']>[1]): Array<readonly [contributor: string, need: string]> {
  return snapshot(point).list.flatMap(row => (row.peer.edge.rules?.neededBy(row.rule.when, at) ?? []).map(need => [row.binding.offer.slice(0, row.binding.offer.indexOf('/')), need] as const));
}

/**
 * Every need once. For each resource the contributors take turns, each in the order of its own: a resource is asked so many label tests and no more, and no plugin's offers take the places of another's.
 */
function shared(needs: ReadonlyArray<readonly [contributor: string, need: string]>): string[] {
  const queues = new Map<string, string[]>();
  for (const [contributor, need] of needs) {
    // The resource a label need is of: the plugin, the connection and the key.
    const of = JSON.stringify([contributor, ...(JSON.parse(need) as unknown[]).slice(0, 3)]);
    const queue = queues.get(of) ?? [];
    queue.push(need);
    queues.set(of, queue);
  }

  const taken = new Set<string>();
  const turns = [...queues.keys()].sort().map(of => queues.get(of)!);
  for (let at = 0; turns.some(queue => at < queue.length); at++) {
    for (const queue of turns) {
      if (at < queue.length) {
        taken.add(queue[at]);
      }
    }
  }

  return [...taken];
}

/**
 * The connections whose catalog a placement or a page asks something of, as one text that is the same while they are: a line for each, which `setServed` answers. A menu takes no newcomer once it is open, so a page that is on screen
 * asks what the menus of its owner's points do (`ExtensionAuthority.showPage`), and so does a live shell (`showShells`).
 */
export function servedNeeds(authority: ExtensionAuthority): string {
  const asking = authority.asking();
  const [leases, points, shown] = asking;
  const needs = [...leases.values()].flatMap(lease => neededBy(asking, lease.token.point, lease.outlet));
  for (const [owner, connection] of shown.filter(at => at !== undefined)) {
    for (const [point, published] of points) {
      if (published.source.row.id === owner && isPlacementOf('menu', published.point.info.declaration.placement)) {
        needs.push(...neededBy(asking, point, { owner, connection, context: undefined }));
      }
    }
  }

  return shared(needs).join('\n');
}

/** What one needed answer is now: a connection's catalog, or yes or no of a label (`null`: not known); nothing when it is followed no longer, which takes what was held of it. */
export function setServed(authority: ExtensionAuthority, key: string, catalog: Answered | undefined): void {
  const asking = authority.asking();
  const [, , , served, , reanswer] = asking;
  const before = served.get(key);
  if (before?.catalog === catalog) {
    return;
  }

  if (catalog !== undefined) {
    served.set(key, { catalog, held: before?.held ?? new WeakMap() });
  } else {
    served.delete(key);
  }

  reanswer(lease => neededBy(asking, lease.token.point, lease.outlet).some(([, need]) => need === key));
}
