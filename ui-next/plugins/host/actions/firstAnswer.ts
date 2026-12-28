import type { ActivityFeed, ActivityRecordLike } from '../../../shell/panel/activity';
import { reasonOf } from '../../../shell/panel/operations/model';

/** The window's records of runs, as far as a form that waits for its answer reads them. */
export type Runs = Pick<ActivityFeed, 'getSnapshot' | 'subscribe' | 'getError'> &
  Partial<Pick<ActivityFeed, 'showQuestion'>>;

/** How long a form waits for a run that streams, neither refused nor counting its work, before it closes. A single write answers or fails by itself, and its form waits for that: a person can close it. */
export const HOLD_MS = 4_000;

/** The first answer of a run: it was refused and why, it was taken up, or the window can no longer hear what became of it. */
export type FirstAnswer = { readonly refused: string } | 'taken' | 'lost';

/** What the run of `record` says to a form that waits, or nothing yet. */
function judged(record: ActivityRecordLike): FirstAnswer | undefined {
  const {
    task,
    presentation: { progress },
  } = record;
  switch (task?.state) {
    case 'failed':
    case 'denied':
      // Only the host's own word that the provider refused it, before anything was done, invites a second send: a failure of any other kind may have followed the write, and the run's own notice says it. A person who said no to the host's question, or let it pass, was refused nothing.
      return record.refused === true && record.declined !== true && record.unanswered !== true
        ? { refused: reasonOf(record) }
        : 'taken';
    case 'unknown':
    case 'succeeded':
    case 'cancelled':
    case 'paused':
      return 'taken';
    case 'starting':
    case 'running':
    case undefined:
      // A run that counts its work has been taken up: what goes wrong from here is the run's, and is said where runs are.
      return progress?.kind === 'units' && progress.total !== undefined && progress.total !== '0'
        ? 'taken'
        : undefined;
  }
}

/**
 * The first answer to a run that a form was sent for. A run that says neither within `hold`, where one is given, counts as taken, and so does the end of the wait (`signal`: the person closed the
 * form). Where the window can no longer hear its runs, it says so. The run itself is not touched.
 */
export async function firstAnswer(
  started: ActivityRecordLike,
  runs: Runs,
  signal: AbortSignal,
  hold?: number,
): Promise<FirstAnswer> {
  // What the admission itself says comes first: a fast server has answered by then, and nothing waits.
  const at = judged(started);
  if (at !== undefined || signal.aborted) {
    return at ?? 'taken';
  }

  const { promise, resolve } = Promise.withResolvers<FirstAnswer>();
  let stop: (() => void) | undefined;
  let over = false;
  const end = (answer: FirstAnswer) => {
    over = true;
    stop?.();
    clearTimeout(timer);
    signal.removeEventListener('abort', give);
    resolve(answer);
  };

  function give() {
    end('taken');
  }

  const look = () => {
    const said =
      judged(runs.getSnapshot().find((record) => record.id === started.id) ?? started) ??
      (runs.getError() === undefined ? undefined : 'lost');
    if (said !== undefined) {
      end(said);
    }
  };

  signal.addEventListener('abort', give, { once: true });
  const timer = hold === undefined ? undefined : setTimeout(give, hold);
  stop = runs.subscribe(look);
  if (over) {
    stop();
  } else {
    look();
  }

  return promise;
}
