import type { GraphNeighbourhood } from '@omniviewdev/runtime/models';
import type { DataState } from '@omniviewdev/runtime/ui/v2';
import { useEffect, useRef } from 'react';
import { causeName } from '../../../graph/words';
import { activity, type ActivityHandle } from '../../../shell/activity';
import type { RelationshipsState } from './read';
import { OUTSIDE } from './words';

/** `object` names what is read, with its connection. Observe the existing bindings. Never acquire graph demand for the sake of the indicator. */
export function useRelationshipActivity(
  object: string,
  result: RelationshipsState,
  bound: boolean,
  state: DataState,
  data: GraphNeighbourhood | undefined,
) {
  const read = useRef<ActivityHandle | undefined>(undefined);
  const paused = state.freshness === 'paused';
  const stage = !bound
    ? 'Resolving resource authority'
    : state.phase === 'ready'
      ? 'Reading kind names'
      : 'Reading graph neighbourhood';
  const pending = result.kind === 'loading' || (result.kind === 'failed' && result.busy);
  const failure =
    result.kind === 'failed'
      ? [result.problem.code, result.problem.reason].filter(Boolean).join(' · ')
      : undefined;
  // Nothing is being read for the section: the object is gone from its address, or the host will read it when it has a listing.
  const stopped = result.kind === 'missing' || result.kind === 'waiting';
  const outside = result.kind === 'outside';
  const readKey =
    bound && /\/[0-9a-f]{64}$/.test(state.source.key) ? state.source.key.slice(-12) : undefined;
  useEffect(() => {
    if (paused || stopped) {
      read.current?.finish('cancelled');
      read.current = undefined;
    } else if (outside) {
      read.current?.finish('done', OUTSIDE);
      read.current = undefined;
    } else if (pending) {
      read.current ??= activity.start('Reading relationships', object, { reads: true });
      read.current.update(stage);
    } else if (failure !== undefined) {
      const task = read.current ?? activity.start('Reading relationships', object, { reads: true });
      task.finish(
        'failed',
        [bound ? 'Graph neighbourhood' : 'Authority', failure || 'Unknown error', readKey]
          .filter(Boolean)
          .join(' · '),
      );
      read.current = undefined;
    } else if (read.current && data) {
      // Depth is the requested one-hop boundary, not missing data within that hop.
      const limits = data.truncation.causes.filter((cause) => cause !== 'depth').map(causeName);
      const coverage = limits.length ? limits.join(', ') : `${state.coverage} coverage`;
      read.current.finish(
        'done',
        `${data.nodes.length} nodes · ${data.edges.length} edges · ${coverage}`,
      );
      read.current = undefined;
    }
  }, [
    object,
    paused,
    stopped,
    outside,
    pending,
    stage,
    failure,
    bound,
    data,
    state.coverage,
    readKey,
  ]);

  useEffect(
    () => () => {
      read.current?.finish('cancelled');
      read.current = undefined;
    },
    [],
  );
}
