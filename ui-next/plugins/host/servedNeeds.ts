import { isPlacementOf, type Answered } from '@omniviewdev/runtime/internal/extensions-v2';
import type { Asking, ExtensionAuthority } from './extensionAuthority';
import type { PreparedEdge } from './extensionContract';

// What placements and pages ask of catalogs, and what is answered. It is loaded with the followers (`ServesFollowers.tsx`) and not with the window: the authority holds only the data.

/** What the rows of a point ask at an outlet, a key for each answer needed. */
function neededBy([, , , , snapshot]: Asking, point: string, at: Parameters<NonNullable<PreparedEdge['rules']>['neededBy']>[1]): string[] {
  return snapshot(point).list.flatMap(row => row.peer.edge.rules?.neededBy(row.rule.when, at) ?? []);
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

  return [...new Set(needs)].join('\n');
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

  reanswer(lease => neededBy(asking, lease.token.point, lease.outlet).includes(key));
}
