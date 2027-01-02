import { useEffect, useState } from 'react';
import { followCounts, type CountsOptions } from '../../log/lineCounts';
import type { LogFeed, LogFeedCounts } from '../../log/types';

/** The counts of a log over time while it is shown (an effect, which a view that is hidden gives up), and the last ones until there are others. Undefined while the feed has none, and when they are not wanted. */
export function useLineCounts({
  feed,
  model,
  hidden,
  on,
}: Pick<CountsOptions, 'feed' | 'model' | 'hidden'> & { readonly on: boolean }):
  | LogFeedCounts
  | undefined {
  const [last, setLast] = useState<{
    readonly of: LogFeed;
    readonly counts: LogFeedCounts | undefined;
  }>();
  const wanted = on && feed.countLines !== undefined;
  useEffect(
    () =>
      wanted
        ? followCounts({
            feed,
            model,
            hidden,
            onCounts: (counts) => {
              setLast({ of: feed, counts });
            },
          })
        : undefined,
    [feed, model, hidden, wanted],
  );
  return wanted && last?.of === feed ? last.counts : undefined;
}
