import { Icon } from '@omniviewdev/kit';
import { useEffect, useState } from 'react';
import { attachSwipe, isCovered, type SwipeShown } from '../swipe';
import { useTabs } from './context';
import styles from './HistoryGestures.module.css';
import { canStep, stepHistory } from './pageFocus';

/** What a page is told of the two side buttons of a mouse, by the number of the button. */
const SIDE: Readonly<Record<number, 'back' | 'forward' | undefined>> = { 3: 'back', 4: 'forward' };

/**
 * Back and Forward by the hand alone: a swipe of two fingers (`../swipe.ts`), with an arrow at the edge that follows them, and the side buttons of a mouse, once for each press, when the button is let go. They run what the
 * arrows of the top row run, for the tab on screen, and do nothing while something is open above the page (`isCovered`).
 */
export function HistoryGestures() {
  const store = useTabs();
  const [swipe, setSwipe] = useState<SwipeShown>();
  useEffect(() => {
    const can = (direction: 'back' | 'forward') => canStep(store, direction);
    const go = (direction: 'back' | 'forward') => {
      stepHistory(store, direction);
    };

    const detach = attachSwipe(window, {
      place: () => {
        const { active, tabs } = store.getSnapshot();
        return active === null ? null : tabs[active]?.location;
      },
      // While the page that the tab goes to is on its way, the one that is left is still on screen (`PageHost`): the pointer is over what no swipe is about.
      can: (direction) =>
        document.querySelector('[data-page-layer="held"]') === null && can(direction),
      go,
      show: setSwipe,
    });
    // A press belongs to what was open when it began: one that closes a menu goes nowhere.
    let pressed: number | undefined;
    const press = (event: PointerEvent) => {
      if (SIDE[event.button] !== undefined) {
        pressed = isCovered(document) ? undefined : event.button;
      }
    };

    // The rest of the page hears nothing of these buttons: a link opens a background tab for any button that is not the first, and a web view may walk the page's own history.
    const take = (event: MouseEvent) => {
      const direction = SIDE[event.button];
      if (direction === undefined) {
        return;
      }

      event.preventDefault();
      event.stopImmediatePropagation();
      if (event.type === 'mouseup' && pressed === event.button) {
        pressed = undefined;
        go(direction);
      }
    };

    const taken = ['mousedown', 'mouseup', 'auxclick'] as const;
    window.addEventListener('pointerdown', press, true);
    for (const type of taken) {
      window.addEventListener(type, take, true);
    }

    return () => {
      detach();
      window.removeEventListener('pointerdown', press, true);
      for (const type of taken) {
        window.removeEventListener(type, take, true);
      }
    };
  }, [store]);
  if (swipe === undefined) {
    return null;
  }

  const back = swipe.direction === 'back';
  // From out of sight to 12 px in.
  const shift = swipe.progress * 52 - 40;
  return (
    <div
      className={styles.arrow}
      data-ov-area="floating"
      data-shell-part="swipe"
      data-swipe={swipe.direction}
      data-ready={swipe.progress === 1 ? '' : undefined}
      style={{ '--_far': swipe.progress, '--_shift': `${String(back ? shift : -shift)}px` }}
      aria-hidden="true"
    >
      <Icon name={back ? 'arrow-left' : 'arrow-right'} size={20} />
    </div>
  );
}
