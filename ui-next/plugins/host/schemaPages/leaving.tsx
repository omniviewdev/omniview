import { CellView, compactAge, useAge } from '@omniviewdev/kit';
import { leavingCell, leavingWords, STUCK_LEAVING_MS } from './cells';

// What of a leaving object changes with time alone: nothing is read for it, so what draws it wakes through the page's one age clock.

type AgeFormatter = Parameters<typeof useAge>[1];

/** Changes once: at the instant an object that was asked to go has taken long. */
const turnsLong: AgeFormatter = (asked, now) => {
  const turns = asked.getTime() + STUCK_LEAVING_MS;
  return now >= turns
    ? { text: 'long', changesAt: Number.POSITIVE_INFINITY }
    : { text: 'short', changesAt: turns };
};

export const useLeavingLong = (since: number | undefined): boolean =>
  useAge(since, turnsLong) === 'long';

/** For how long, to follow the word; nothing while this computer's clock is still before the time, as a cluster's clock may be ahead of it. */
export const forHowLong: AgeFormatter = (asked, now) => {
  if (asked.getTime() > now) {
    return { text: '', changesAt: asked.getTime() };
  }

  const age = compactAge(asked, now);
  return { text: ` for ${age.text}`, changesAt: age.changesAt };
};

/** The status of a record that is leaving, as a list draws it: it turns into a warning where it stands. */
export function LeavingStatus({ since }: { readonly since: number }) {
  const long = useLeavingLong(since);
  return <CellView cell={{ ...leavingCell(long), tip: leavingWords(since) }} />;
}
