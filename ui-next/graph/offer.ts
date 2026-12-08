import type { GraphHistoryInfo, GraphHistoryInfoRequest } from '@omniviewdev/runtime/models';
import { NOT_IN_THIS_BUILD } from './words';

// graph-history: remove at publication
// Whether this build of the host has a graph history at all, asked once as the window starts, so that a build without one does not offer the Graph page: it is not in the palette, a route that names it is refused, and a saved tab of it is
// not brought back (`HostPageDefinition.unavailable`). The history says so for the history as a whole, in the answer to `Info` for no connection: `available: false` with the reason `notInBuild`. Any other answer, a failure and a host that
// does not answer in time leave the page offered, because the page says what it finds (an unavailable history, a failed read) in its own states; only that answer takes the page away. When history is part of every build this file, the
// `notInBuild` reason in the runtime types and the host, and every other declaration marked with this comment are deleted, and the page is always offered.

/** The longest the window's start waits for the answer. A host that has not answered in that time is taken to have the history, and an answer that comes later still takes the page away. */
export const OFFER_WITHIN_MS = 1_500;

export type HistoryOffer = {
  /** Why the page is not offered, in a sentence, or `undefined` when it is (and before the answer is in). */
  readonly unavailable: () => string | undefined;
  /** Asks the host once, and settles when it has answered or the wait is over. It never rejects. */
  readonly settle: () => Promise<void>;
};

/** What the offer asks of the host: the runtime's `GraphHistoryClient.Info`. */
export type InfoRead = (request: GraphHistoryInfoRequest) => PromiseLike<GraphHistoryInfo>;

export function createHistoryOffer(info: InfoRead, within: number = OFFER_WITHIN_MS): HistoryOffer {
  let reason: string | undefined;
  let asked: Promise<void> | undefined;

  const ask = async (): Promise<void> => {
    try {
      const answer = await info({ pluginID: '' });
      if (!answer.available && answer.reason === 'notInBuild') {
        reason = NOT_IN_THIS_BUILD;
      }
    } catch {
      // A host that cannot say leaves the page offered: the page says what it finds when it is opened.
    }
  };

  return {
    unavailable: () => reason,
    settle: async () => {
      asked ??= ask();
      let timer: ReturnType<typeof setTimeout> | undefined;
      const over = new Promise<void>((done) => {
        timer = setTimeout(done, within);
      });
      await Promise.race([asked, over]);
      clearTimeout(timer);
    },
  };
}
