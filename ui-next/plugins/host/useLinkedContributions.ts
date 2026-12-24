import { parseAppError } from '@omniviewdev/runtime';
import { useGraphBinding, type Cancellable, type PluginGraphClient } from '@omniviewdev/runtime/api';
import type { DataPhase } from '@omniviewdev/runtime/ui/v2';
import type { GraphTarget } from '@omniviewdev/runtime/models';
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import { useResourceCatalog } from '../../../packages/omniviewdev-runtime/src/hooks/resource/useResourceCatalog';
import type { Catalog } from '../../../packages/omniviewdev-runtime/src/resource/v2/domain';
import type { ExtensionAuthority } from './extensionAuthority';
import type { LinkedAnswer, LinkedWant } from './extensionLinked';
import { linkedAnswerOf } from './extensionLinkedRows';
import type { NeighbourhoodBinding, RelationshipsPort } from './relationships/port';
import type { RelationshipsRequest } from './relationships/read';

// Who reads what a page's subject is linked to, for the contributors to the page. It follows the subject as the Relationships section does, by the one watch of its neighbourhood that the host keeps for every reader, and asks the host once for each contributor
// however many offers it has. It reads again besides when the catalog of the page's connection has another revision, over the query the window shares, and when a connection starts, stops or changes: what is lent, what was not known and whose rows there are
// follow from them. It holds no timer and no follower of its own.

export type LinkedSource = {
  /** The port whose binding of the subject's neighbourhood is the Relationships section's. It comes with the section's code, which the entry of the window holds none of. */
  readonly port: () => Promise<Pick<RelationshipsPort, 'binding'>>;
  /** The person's choice of whether the probable links are listed too. */
  readonly weakLinks: RelationshipsPort['weakLinks'];
  /** The host's read for one contributor (`PluginGraphService.Contribution`). */
  readonly read: (contributor: string, subject: GraphTarget, request: PluginGraphClient.ContributionRequest) => Cancellable<PluginGraphClient.ContributionAnswer>;
  readonly labelOf: (plugin: string, connection: string) => string;
  /** Calls `changed` each time a connection of any plugin starts, stops or changes, until what it answers is called. */
  readonly connections: (changed: () => void) => () => void;
};

type Read = { readonly of: unknown; readonly revision: string | undefined; readonly changes: number; readonly ask: string; readonly links: string; readonly call: Cancellable<PluginGraphClient.ContributionAnswer>; readonly handles: Map<string, string>; shown?: LinkedAnswer | undefined };

const revisionOf = (catalog: Catalog) => catalog.revision;

const NONE = '[]';
const idle = () => () => undefined;
const off = () => false;
const FAILED: LinkedAnswer = Object.freeze({ state: 'failed' });
const UNAVAILABLE: LinkedAnswer = Object.freeze({ state: 'unavailable' });

/** The phases of the page's watch in which it has no subject that it may read. */
const GONE: Partial<Record<DataPhase, true>> = { 'not-found': true, replaced: true, denied: true };

/** The host refuses the read to a window that follows no links, which is not an answer that there are none. */
const answerOfFailure = (error: unknown): LinkedAnswer => (parseAppError(error).code === 'FORBIDDEN' ? UNAVAILABLE : FAILED);

/** Reads, for each contributor to the placements of `visit`, what its subject is linked to, and tells the authority. Nothing is read, and nothing watched, for a page that no contributor reads links of. */
export function useLinkedContributions(
  authority: ExtensionAuthority | undefined, visit: Record<string, unknown> | undefined, subject: RelationshipsRequest | undefined, source: LinkedSource | undefined,
): void {
  const subscribe = useCallback((notify: () => void) => authority?.subscribeSlots(notify) ?? (() => undefined), [authority]);
  // A string, so that a snapshot that says the same is the same one.
  const wanted = useSyncExternalStore(subscribe, () => (authority && visit && subject && source ? JSON.stringify(authority.linkedWants(visit)) : NONE));
  const weak = useSyncExternalStore(source?.weakLinks.subscribe ?? idle, source?.weakLinks.getSnapshot ?? off);
  const subjectKey = subject && JSON.stringify(subject);
  const held = useMemo(() => (subjectKey === undefined ? undefined : JSON.parse(subjectKey) as RelationshipsRequest), [subjectKey]);
  const needed = wanted !== NONE;
  const [made, setMade] = useState<{ readonly of: RelationshipsRequest; readonly binding: NeighbourhoodBinding }>();

  const latest = useRef(source);
  useLayoutEffect(() => {
    latest.current = source;
  });

  const { data: revision, isFetching } = useResourceCatalog({ pluginID: held?.plugin ?? '', route: { connection: held?.connection ?? '' }, enabled: needed && held !== undefined, refresh: 'whenStale', select: revisionOf });
  // The first read of the catalog is waited for, so that a page that opens asks once. A catalog that cannot be read keeps nothing waiting.
  const reading = revision === undefined && isFetching;
  const [changes, setChanges] = useState(0);
  useEffect(() => (needed ? latest.current!.connections(() => {
    setChanges(count => count + 1);
  }) : undefined), [needed]);

  useEffect(() => {
    if (!needed || !held || !authority || !visit) {
      return;
    }

    let active = true;
    let call: Cancellable<NeighbourhoodBinding> | undefined;
    latest.current!.port().then((port) => {
      if (!active) {
        return undefined;
      }

      call = port.binding(held, weak);
      return call;
    }).then((binding) => {
      if (active && binding) {
        setMade({ of: held, binding });
      }
    }, () => {
      if (active) {
        for (const { contributor, load } of authority.linkedWants(visit)) {
          authority.setLinked(visit, contributor, load, FAILED);
        }
      }
    });
    return () => {
      active = false;
      call?.cancel();
    };
  }, [authority, visit, held, weak, needed]);

  // A page with nothing to read watches nothing.
  const binding = needed && made && made.of === held ? made.binding : undefined;
  const { data, state } = useGraphBinding(binding);
  const gone = binding !== undefined && GONE[state.phase] === true;
  // The first answer of the watch is what the reads are made after, so that a page that opens asks once. A watch that gives none does not keep the contributors waiting.
  const answered = !gone && (data !== undefined || (binding !== undefined && state.phase !== 'idle' && state.phase !== 'loading'));
  const reads = useRef(new Map<string, Read>());

  useEffect(() => {
    const kept = reads.current;
    return () => {
      for (const { call } of kept.values()) {
        call.cancel();
      }

      kept.clear();
      // A subject that is gone, or that the page can no longer read, has no links: what was read of it is withdrawn.
      if (visit) {
        authority?.clearLinked(visit);
      }
    };
  }, [authority, visit, held]);

  // A subject that was deleted, replaced or refused is linked to nothing that was read of it: not an unknown, which would hold a condition.
  const withdraw = useCallback(() => {
    for (const { call } of reads.current.values()) {
      call.cancel();
    }

    reads.current.clear();
    if (visit) {
      authority?.clearLinked(visit);
    }
  }, [authority, visit]);

  // A load that is asked about no longer takes its read and its answer with it, whether or not anything has answered: all of them, once nothing is needed.
  useEffect(() => {
    const asked = new Set((JSON.parse(wanted) as LinkedWant[]).map(({ contributor, load }) => `${contributor}@${load}`));
    for (const [key, { call }] of reads.current) {
      if (!asked.has(key)) {
        call.cancel();
        reads.current.delete(key);
      }
    }

    if (visit) {
      authority?.clearLinked(visit, asked);
    }
  }, [authority, visit, wanted]);

  useEffect(() => {
    if (gone) {
      withdraw();
    }
  }, [gone, withdraw]);

  useEffect(() => {
    if (!authority || !visit || !binding || !answered || reading) {
      return;
    }

    // A read belongs to one load of its contributor, and a late reply of one that is gone is dropped.
    for (const { contributor, load, asks } of JSON.parse(wanted) as LinkedWant[]) {
      const key = `${contributor}@${load}`;
      const request = { asks, links: weak && asks.some(one => one.weak) ? 'all' as const : 'strong' as const };
      const ask = JSON.stringify(request);
      const before = reads.current.get(key);
      if (before && before.of === data && before.revision === revision && before.changes === changes && before.ask === ask) {
        continue;
      }

      before?.call.cancel();
      const { read, labelOf } = latest.current!;
      const call = read(contributor, binding.request.target, request);
      // What a read of other links showed says nothing of these.
      const current: Read = { of: data, revision, changes, ask, links: request.links, call, handles: before?.handles ?? new Map<string, string>(), shown: before?.links === request.links ? before.shown : undefined };
      reads.current.set(key, current);
      Promise.resolve(call).then((result) => {
        if (reads.current.get(key) === current) {
          // A contributor is told the name of a connection of its own plugin alone: that of the page's plugin, which lends it rows, it has not been told.
          current.shown = linkedAnswerOf(result, (plugin, connection) => (plugin === contributor ? labelOf(plugin, connection) : ''), current.handles, current.shown);
          authority.setLinked(visit, contributor, load, current.shown);
        }
      }, (error: unknown) => {
        if (reads.current.get(key) !== current) {
          return;
        }

        // A read that failed shows no rows: none of them comes back with a later answer that cannot say.
        current.shown = undefined;
        if (parseAppError(error).code === 'NOT_FOUND') {
          withdraw();
        } else {
          authority.setLinked(visit, contributor, load, answerOfFailure(error));
        }
      });
    }
  }, [authority, visit, binding, answered, data, reading, revision, changes, wanted, weak, withdraw]);
}
