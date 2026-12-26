import type { ActivityFeed, ActivityRecordLike } from '../../../shell/panel/activity';
import { reasonOf } from '../../../shell/panel/operations/model';

/** The window's records of runs, as far as a form that waits for its answer reads them. */
export type Runs = Pick<ActivityFeed, 'getSnapshot' | 'subscribe'>;

/** How long a form waits for a run that is under way, neither refused nor counting its work, before it closes. */
export const HOLD_MS = 4_000;

/** What the run of `record` says to a form that waits: it was refused and why, it was taken, or nothing yet. */
function judged(record: ActivityRecordLike): { readonly refused: string } | 'taken' | undefined {
  const { task, presentation: { progress } } = record;
  switch (task?.state) {
    case 'failed':
    case 'denied':
      // A person who said no to the host's question, or let it pass, was refused nothing.
      return record.declined === true || record.unanswered === true ? 'taken' : { refused: reasonOf(record) };
    case 'succeeded':
    case 'cancelled':
    case 'unknown':
    case 'paused':
      return 'taken';
    case 'starting':
    case 'running':
    case undefined:
      // A run that counts its work has been taken up: what goes wrong from here is the run's, and is said where runs are.
      return progress?.kind === 'units' && progress.total !== undefined && progress.total !== '0' ? 'taken' : undefined;
  }
}

/**
 * The first answer to a run that a form was sent for: the words of a refusal, or nothing for one that was taken. A run that says neither within `HOLD_MS` counts as taken, and so does the end of the
 * wait (`signal`: the person closed the form). The run itself is not touched.
 */
export async function firstAnswer(started: ActivityRecordLike, runs: Runs, signal: AbortSignal): Promise<string | undefined> {
  // What the admission itself says comes first: a fast server has answered by then, and nothing waits.
  const at = judged(started);
  if (at !== undefined || signal.aborted) {
    return at === undefined || at === 'taken' ? undefined : at.refused;
  }

  const { promise, resolve } = Promise.withResolvers<string | undefined>();
  let stop: (() => void) | undefined;
  let over = false;
  const end = (words?: string) => {
    over = true;
    stop?.();
    clearTimeout(timer);
    signal.removeEventListener('abort', give);
    resolve(words);
  };

  function give() {
    end();
  }

  const look = () => {
    const said = judged(runs.getSnapshot().find((record) => record.id === started.id) ?? started);
    if (said !== undefined) {
      end(said === 'taken' ? undefined : said.refused);
    }
  };

  signal.addEventListener('abort', give, { once: true });
  const timer = setTimeout(give, HOLD_MS);
  stop = runs.subscribe(look);
  if (over) {
    stop();
  } else {
    look();
  }

  return promise;
}
