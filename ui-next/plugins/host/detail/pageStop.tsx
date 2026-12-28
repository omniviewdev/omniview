import type { StopRunResultV1, StopRunTargetV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { createContext, useMemo, useRef, useSyncExternalStore } from 'react';
import { hasEnded, StopQuestion } from '../../../shell/activity/run/StopQuestion';
import type { ActivityFeed, ActivityRecordLike } from '../../../shell/panel/activity';
import type { Operation, Operations } from '../../../shell/panel/operations/types';
import { sameReference } from '../actions/availability';
import { sameTypeTarget } from '../actions/project/operations';

// A page's `stopRun`: it stops a run of the page's own plugin on one object as Stop in Activity does, whatever its connection is in, since a stop needs the plugin and not what the connection reaches. The records are the host's, and so are
// the question and the rights (`StopRun`): a page can ask for nothing here that a person cannot do in Activity, and it says yes to nothing.

const LIVE = new Set(['starting', 'running', 'paused']);
const isLive = ({ task }: ActivityRecordLike): boolean =>
  task !== undefined && LIVE.has(task.state);

/** What the host knows of the stop of a run. That it has stopped is the plugin's to say, in the run itself. */
function standOf(record: ActivityRecordLike): StopRunResultV1 | undefined {
  if (!isLive(record)) {
    return record.unfollowed === true ? 'unfollowed' : 'ended';
  }

  if (record.task?.cancellation !== 'requested' && record.task?.cancellation !== 'acknowledged') {
    return undefined;
  }

  return record.task.cancelEffect === 'detach'
    ? 'unfollowed'
    : record.stopPending === true
      ? 'asked'
      : 'reached';
}

/** Where the page is read, which the host says and the page does not. */
type Place = { readonly plugin: string; readonly connection: string };

/** Whether the record is a run on what the target names. A run on a type is found by its id and never by the type alone, which many runs can share. */
function isOf(
  record: ActivityRecordLike,
  { plugin, connection }: Place,
  target: StopRunTargetV1,
): boolean {
  const { source, typeTarget } = record;
  if (
    record.kind !== 'task' ||
    record.batchChild === true ||
    record.action?.effect === 'read' ||
    source.pluginID !== plugin ||
    source.connectionID !== connection
  ) {
    return false;
  }

  if (target.reference === undefined) {
    return (
      source.resource === undefined &&
      typeTarget !== undefined &&
      record.id === target.activityId &&
      sameTypeTarget(typeTarget, target.typeTarget)
    );
  }

  return (
    source.resource !== undefined && sameReference(source.resource.reference, target.reference)
  );
}

type Asked = {
  readonly record: string;
  readonly row: Operation;
  readonly answer: Promise<StopRunResultV1>;
  readonly settle: (result: StopRunResultV1) => void;
};

export type PageStops = {
  readonly ask: (place: Place, target: StopRunTargetV1) => Promise<StopRunResultV1>;
  /** The run that a page wants to stop, while the person has not answered. */
  readonly getSnapshot: () => Asked | undefined;
  readonly subscribe: (listener: () => void) => () => void;
  readonly close: () => void;
};

/** The page stops of a window. Null: the window has none. */
export const PageStopsContext = createContext<PageStops | null>(null);

export function createPageStops(
  feed: Pick<ActivityFeed, 'getSnapshot'>,
  operations: Pick<Operations, 'attach' | 'getSnapshot'>,
  lastPress: () => number,
): PageStops {
  // The last press that asked. There was none before the first press of the window.
  let used = 0;
  let open: Asked | undefined;
  const listeners = new Set<() => void>();
  const show = (next: Asked | undefined): void => {
    open = next;
    for (const listener of [...listeners]) {
      listener();
    }
  };

  async function ask(place: Place, target: StopRunTargetV1): Promise<StopRunResultV1> {
    const { activityId } = target;
    if (target.reference === undefined && !activityId) {
      return 'failed';
    }

    const runs = feed
      .getSnapshot()
      .filter(
        (record) =>
          isOf(record, place, target) &&
          (activityId === undefined ? isLive(record) : record.id === activityId),
      );
    if (runs.length > 1) {
      return 'several';
    }

    const record = runs.at(0);
    if (record === undefined) {
      return 'none';
    }

    const stands = standOf(record);
    if (stands !== undefined) {
      return stands;
    }

    if (record.task?.cancellation !== 'available') {
      return 'none';
    }

    if (open !== undefined) {
      return open.record === record.id ? open.answer : 'failed';
    }

    const press = lastPress();
    if (press === used) {
      return 'failed';
    }

    const detach = operations.attach();
    const row = operations
      .getSnapshot()
      .rows.find((each) => (each.attempt?.id ?? each.id) === record.id);
    if (row === undefined) {
      detach();
      return 'none';
    }

    let settle: (result: StopRunResultV1) => void = () => undefined;
    const answer = new Promise<StopRunResultV1>((resolve) => {
      settle = resolve;
    }).finally(detach);
    used = press;
    show({ record: record.id, row, answer, settle });
    return answer;
  }

  return {
    // What a page names is not typed for the host: a target that names nothing stops nothing.
    ask: async (place, target) => ask(place, target).catch(() => 'failed'),
    getSnapshot: () => open,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    close: () => {
      // The answer is a press of the person's too, and not one for the page to ask again.
      used = lastPress();
      show(undefined);
    },
  };
}

/** The window's own question for the stop that a page asked for. */
export function PageStopQuestion({
  stops,
  operations,
}: {
  readonly stops: PageStops;
  readonly operations: Operations;
}) {
  const asked = useSyncExternalStore(stops.subscribe, stops.getSnapshot);
  return asked === undefined ? null : (
    <Question key={asked.record} asked={asked} stops={stops} operations={operations} />
  );
}

function Question({
  asked,
  stops,
  operations,
}: {
  readonly asked: Asked;
  readonly stops: PageStops;
  readonly operations: Operations;
}) {
  const { rows } = useSyncExternalStore(operations.subscribe, operations.getSnapshot);
  const ended = hasEnded(asked.row, rows);
  const said = useRef(false);
  const answer = useMemo<Pick<Operations, 'askStop' | 'cancel'>>(
    () => ({
      // A stop that ends only the watching has no question in Activity, where the person presses Stop. Here a page asks for it, so it has one.
      askStop: async (id, attempt) =>
        (await operations.askStop(id, attempt)) && asked.row.leavesWork !== true,
      cancel: async (id, attempt) => {
        said.current = true;
        const outcome = await operations.cancel(id, attempt);
        asked.settle(
          outcome === 'failed'
            ? 'failed'
            : outcome === 'declined'
              ? 'cancelled'
              : (standOf(outcome) ?? 'failed'),
        );
        return outcome;
      },
    }),
    [asked, operations],
  );
  return (
    <StopQuestion
      row={asked.row}
      ended={ended}
      operations={answer}
      onClose={() => {
        stops.close();
        // The question closes first and then stops the run.
        queueMicrotask(() => {
          if (!said.current) {
            asked.settle(ended ? 'ended' : 'cancelled');
          }
        });
      }}
    />
  );
}
