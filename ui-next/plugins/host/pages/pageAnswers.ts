import { useInsertionEffect, useState } from 'react';
import { addListener, tellAll } from '../../../listen';
import type { TabId } from '../../../shell/core/tabs';

const listeners = new Set<(tab: TabId) => void>();

/** The host answered a run that the page of `tab` sent. */
export function pageAnswered(tab: TabId): void {
  tellAll(listeners, tab);
}

/** Draws the page again once a run of it is answered. A page behind another tab follows no store (`Activity` releases what it subscribed), so without this what the answer changed is unknown until it is shown. An insertion effect stays. */
export function useDrawnAfterAnswer(tab: TabId): void {
  const [, setAnswers] = useState(0);
  useInsertionEffect(
    () =>
      addListener(listeners, (answered: TabId) => {
        if (answered === tab) {
          setAnswers((count) => count + 1);
        }
      }),
    [tab],
  );
}
