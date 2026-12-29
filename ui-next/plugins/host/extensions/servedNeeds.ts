import {
  HOST_OWNER,
  isPlacementOf,
  type Answered,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { addressOfKey } from '../../../../packages/omniviewdev-runtime/src/resource/v2/addressKey';
import type { ShownReading } from '../../../../packages/omniviewdev-runtime/src/resource/v2/shown';
import type { Asking, ExtensionAuthority } from './extensionAuthority';
import type { PreparedEdge } from '../../../shell/plugins-page/extensionTypes';
import { asksOf } from './extensionProjection';

// What placements and pages ask of catalogs, and what is answered. It is loaded with the followers (`ServesFollowers.tsx`) and not with the window: the authority holds only the data.

/** What the rows of a point ask at an outlet, a key for each answer needed, with the plugin whose offer asks. */
function neededBy(
  [, , , , snapshot]: Asking,
  point: string,
  at: Parameters<NonNullable<PreparedEdge['rules']>['neededBy']>[1],
): Array<readonly [contributor: string, need: string]> {
  return snapshot(point).list.flatMap((row) =>
    (row.peer.edge.rules?.neededBy(row.rule.when, at) ?? []).map(
      (need) => [row.binding.offer.slice(0, row.binding.offer.indexOf('/')), need] as const,
    ),
  );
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
  const turns = [...queues.keys()].sort().map((of) => queues.get(of)!);
  for (let at = 0; turns.some((queue) => at < queue.length); at++) {
    for (const queue of turns) {
      if (at < queue.length) {
        taken.add(queue[at]);
      }
    }
  }

  return [...taken];
}

/** The points of the host that are at a resource and are asked about before anything is placed at them: a tab's page and a menu. */
const AT_RESOURCE = ['host/resource-tab', 'host/resource-item'];

/** What the offers at the host's points of one wanted resource, `[plugin, connection, key]` as text, ask: each label once with the resource's reading, and its connection's catalog. */
function wantedBy(
  asking: Asking,
  resource: string,
): Array<readonly [contributor: string, need: string]> {
  const [plugin, connection, key] = JSON.parse(resource) as [string, string, string];
  const at = { owner: HOST_OWNER, connection, context: { plugin, connection, resourceKey: key } };
  return AT_RESOURCE.flatMap((point) => neededBy(asking, point, at));
}

/** The points of the host at a resource, whose offers may name a set of facts of its type. */
const WITH_FACTS = [
  'host/resource-tab',
  'host/resource-item',
  'host/resource-section',
  'host/resource-panel',
];

/** The facts that offers ask of a wanted resource, `[plugin, connection, key]` as text: those of the sets of its plugin that are of its type, sorted, a line each. */
export function factsAsked(authority: ExtensionAuthority, resource: string): string {
  const [, , , , snapshot] = authority.asking();
  const [plugin, , key] = JSON.parse(resource) as [string, string, string];
  const address = addressOfKey(key);
  const names = new Set<string>();
  for (const point of WITH_FACTS) {
    for (const { rule, peer } of snapshot(point).list) {
      if (rule.facts) {
        for (const name of asksOf(rule, plugin, address, peer.edge.rules!.typeMatches)) {
          names.add(name);
        }
      }
    }
  }

  return [...names].sort().join('\n');
}

/** Whether everything the offers at a wanted resource ask has an answer: a fact that the host was not asked for when it last answered has none. */
export function answered(authority: ExtensionAuthority, resource: string): boolean {
  const asking = authority.asking();
  const told = asking[8].get(resource);
  const facts = factsAsked(authority, resource);
  return (
    wantedBy(asking, resource).every(([, need]) => asking[3].has(need)) &&
    (facts === '' || facts.split('\n').every((name) => told?.has(name)))
  );
}

/** The facts that the host was asked for when it answered of a wanted resource: what its reading has none of is absent. */
export function setTold(
  authority: ExtensionAuthority,
  resource: string,
  names: readonly string[],
): void {
  const [, , , , , reanswer, , , told] = authority.asking();
  const before = told.get(resource);
  if (before?.size === names.length && names.every((name) => before.has(name))) {
    return;
  }

  told.set(resource, new Set(names));
  reanswer(() => false);
}

/**
 * The connections whose catalog a placement or a page asks something of, as one text that is the same while they are: a line for each, which `setServed` answers. A menu takes no newcomer once it is open, so a page that is on screen
 * asks what the menus of its owner's points do (`ExtensionAuthority.showPage`), and so does a live shell (`showShells`).
 */
export function servedNeeds(authority: ExtensionAuthority): string {
  const asking = authority.asking();
  const [leases, points, shown, , , , wants] = asking;
  const needs = [...leases.values()].flatMap((lease) =>
    neededBy(asking, lease.token.point, lease.outlet),
  );
  for (const resource of wants.keys()) {
    needs.push(['', resource], ...wantedBy(asking, resource));
  }

  for (const [owner, connection] of shown.filter((at) => at !== undefined)) {
    for (const [point, published] of points) {
      if (
        published.source.row.id === owner &&
        isPlacementOf('menu', published.point.info.declaration.placement)
      ) {
        needs.push(...neededBy(asking, point, { owner, connection, context: undefined }));
      }
    }
  }

  return shared(needs).join('\n');
}

/** Whether a needed answer is held. */
export function isServed(authority: ExtensionAuthority, key: string): boolean {
  return authority.asking()[3].has(key);
}

/** The reading held of a wanted resource, if any. */
export function readingHeld(
  authority: ExtensionAuthority,
  resource: string,
): ShownReading | null | undefined {
  return authority.asking()[7].get(resource);
}

/** What one needed answer is now: a connection's catalog, or yes or no of a label (`null`: not known); nothing when it is followed no longer, which takes what was held of it. */
export function setServed(
  authority: ExtensionAuthority,
  key: string,
  catalog: Answered | undefined,
): void {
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

  reanswer((lease) =>
    neededBy(asking, lease.token.point, lease.outlet).some(([, need]) => need === key),
  );
}

/** A read that a person asked for starts or is over, however it ended. */
export function setReadingAgain(
  authority: ExtensionAuthority,
  resource: string,
  underWay: boolean,
): void {
  const [, , , , , reanswer, , , , , again] = authority.asking();
  if (again.has(resource) === underWay) {
    return;
  }

  if (underWay) {
    again.add(resource);
  } else {
    again.delete(resource);
  }

  reanswer(() => false);
}

export function failuresOf(authority: ExtensionAuthority, resource: string): number {
  return authority.asking()[9].get(resource) ?? 0;
}

/** A read of a wanted resource that failed. The pages that wait for it go on as with nothing held; a row's menu says that it was not read, and asks again. What was read before is kept. */
export function setFailed(authority: ExtensionAuthority, resource: string): void {
  const before = failuresOf(authority, resource);
  if (!readingHeld(authority, resource)) {
    setReading(authority, resource, null);
  }

  const [, , , , , reanswer, , , , failed] = authority.asking();
  failed.set(resource, before + 1);
  // Said also where the reading stands as it was: a menu that waits for more of it hears that the read failed.
  reanswer(() => false);
}

/** What the host read of a wanted resource (`null`: it holds none of it); nothing when it is asked about no longer. */
export function setReading(
  authority: ExtensionAuthority,
  resource: string,
  reading: ShownReading | null | undefined,
): void {
  const [, , , , , reanswer, , readings, told, failed] = authority.asking();
  failed.delete(resource);
  if (reading === undefined) {
    readings.delete(resource);
    told.delete(resource);
  } else {
    readings.set(resource, reading);
  }

  reanswer(() => false);
}
