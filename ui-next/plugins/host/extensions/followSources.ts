import type { WindowCommand } from '../../../shell/palette/host';

/** What the window gives the top row's Data sources button to follow how many sources need the person. The code and the signals calls are a chunk of their own. */
export const followSources: NonNullable<WindowCommand['needs']> = (tell) => {
  let stop: (() => void) | undefined;
  let stopped = false;
  void import('../../../shell/data-sources-page/needsYou').then(
    ({ followNeeds }) => {
      if (!stopped) {
        stop = followNeeds(tell);
      }
    },
    (error: unknown) => {
      console.warn('[data-sources] the sources cannot be followed', error);
    },
  );
  return () => {
    stopped = true;
    stop?.();
  };
};
