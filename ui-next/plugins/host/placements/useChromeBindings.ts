import { PLACEMENTS_BY_KIND } from '@omniviewdev/runtime/internal/extensions-v1';
import { useEffect, useLayoutEffect, useRef, useState, type RefObject } from 'react';
import type { ColumnLayouts } from '../../../page/columnLayout';
import type { NoticesStore } from '../../../shell';
import type { ChromeBindings } from '../../../shell/chrome/types';
import type { TabsStore } from '../../../shell/core/tabs';
import type { PluginSource } from '../contributions';
import type { ExtensionAuthority } from '../extensionAuthority';
import { tell } from '../extensionDiagnostics';
import type { ExtensionMenuNavigation } from '../extensionMenuNavigation';
import type { HostItemStore } from './hostItems';
import { hasItems, pointOf } from './points';

// The window's bars, as the host gives them to the shell: the gate. What draws the items of the bars (the item controller, the components of the status bar and the top row and their list of Customize layout, and their styles) is a chunk of its own (`chrome.ts`), and
// this is the only thing of it that the window's entry carries. The chunk is read once the window has painted and only when a bar has something to arrange: an offer admitted at the point of one of them or an item the host itself says. A window whose bars have none
// reads nothing, holds no frame and no timer after the paint, and draws its bars exactly as it did. The controller has a longer wait of its own before it reads a module of a contributor.

/** The bars the gate watches: every placement of the catalogue that takes items, so that one the catalogue adds needs nothing here. */
const BARS = PLACEMENTS_BY_KIND.item;

/** What the window's bars are made from. A window that has no authority, no layout store or no host items has no bars of this kind. */
export type ChromeSources = {
  readonly authority: ExtensionAuthority | null;
  readonly layouts: Pick<ColumnLayouts, 'chrome'> | undefined;
  readonly hostItems: HostItemStore | undefined;
  readonly tabs: Pick<TabsStore, 'getSnapshot' | 'subscribeTo' | 'selectors'>;
  /** Where a command tells the person what came of it. */
  readonly notices: NoticesStore;
  /** What a contributor is called is what the window's plugins say of it, as they are when it is asked. */
  readonly plugins: PluginSource;
  /** The window's navigation as it is now: it changes with the page on screen, and the bars are not made again for it. */
  readonly navigation: ExtensionMenuNavigation | null;
};

/** After the window's first paint: the frame that follows the next one is requested from the next, and runs once the first has been drawn. The answer cancels it. */
function afterFrames(then: () => void): () => void {
  let frame = requestAnimationFrame(() => {
    frame = requestAnimationFrame(then);
  });
  return () => {
    cancelAnimationFrame(frame);
  };
}

/**
 * Once the window has painted, follows the points of the bars and the host's items until there is something to arrange; then reads the code that draws the bars, starts it and hands its bindings to `seat`. Answers what ends it: it lets go of what it follows, stops what it
 * started and takes the bindings back. What else the window has (its tabs, its notices, its plugins and the navigation of the moment) is read from `latest` when the code arrives and when a command or a press asks; `moved` hears when the navigation is another. Plain code, so that
 * what the window carries of it is only what it says.
 *
 * A read that fails is said once, on the console (there is no bar to carry a mark, and no contributor to record it under: the way the item controller says what nothing records), and leaves the bars as they were. The gate then follows again, and the next change of what it
 * follows asks for the code again, as a failed item runs again when its input changes: nothing asks at once, because that would ask for ever, and nothing waits on a timer.
 */
function watchBars(authority: ExtensionAuthority, layouts: NonNullable<ChromeSources['layouts']>, hostItems: HostItemStore, latest: RefObject<ChromeSources>, moved: Set<() => void>, seat: (bindings: ChromeBindings | undefined) => void): () => void {
  let live = true;
  let stop: (() => void) | undefined;
  const following: Array<() => void> = [];
  const release = () => {
    for (const end of following.splice(0)) {
      end();
    }
  };

  /** What could give a bar something to arrange: the host's items and the point of each bar. */
  const follow = () => {
    following.push(hostItems.subscribe(check), ...BARS.map((bar) => authority.subscribePoint(pointOf(bar), check)));
  };

  const check = () => {
    if (BARS.some((bar) => hasItems(authority, hostItems, bar))) {
      // Asked for once: from here the controller follows the points, and this follows nothing.
      release();
      void import('./chrome').then(
        (chunk) => {
          if (live) {
            const started = chunk.startChrome({
              authority, layouts, hostItems, now: () => latest.current,
              navigated: (changed) => {
                moved.add(changed);
                return () => {
                  moved.delete(changed);
                };
              },
            });
            stop = started.stop;
            seat(started.bindings);
          }
        },
        (error: unknown) => {
          // A window that went has nobody to say it to, and follows nothing.
          if (live) {
            console.error('[placements] the code that draws the bars could not be read', error);
            follow();
          }
        },
      );
    }
  };

  following.push(
    afterFrames(() => {
      follow();
      check();
    }),
  );
  return () => {
    live = false;
    release();
    stop?.();
    seat(undefined);
  };
}

/**
 * The bindings of the window's bars: nothing until the window has painted and a bar has something to arrange, then the bars the item controller keeps, for as long as the window lives. The controller starts working when it is made, so it is made when the code
 * arrives and not in a render, and it is let go of with the window.
 */
export function useChromeBindings(sources: ChromeSources): ChromeBindings | undefined {
  const { authority, layouts, hostItems } = sources;
  const [bindings, setBindings] = useState<ChromeBindings | undefined>(undefined);
  const latest = useRef(sources);
  const [moved] = useState(() => new Set<() => void>());
  useLayoutEffect(() => {
    const another = latest.current.navigation !== sources.navigation;
    latest.current = sources;
    if (another) {
      tell(moved);
    }
  });
  useEffect(() => (authority === null || layouts === undefined || hostItems === undefined ? undefined : watchBars(authority, layouts, hostItems, latest, moved, setBindings)), [authority, layouts, hostItems, moved]);
  return bindings;
}
