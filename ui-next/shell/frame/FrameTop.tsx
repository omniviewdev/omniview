import { useRef, useState, useSyncExternalStore } from 'react';
import type { ChromeSeat } from '../chrome/types';
import { isSeveralKey, useChordRoute } from '../chords/router';
import type { TabId, TabsStore } from '../core/tabs';
import type { ShellLaneFace } from '../registration';
import { isFramelessWindow } from '../core/native';
import { kindOf, tabEnds } from '../core/title';
import { TabCutsContext, TabsProvider } from '../tabs/context';
import { useTabIds, useTabsSelector } from '../tabs/hooks';
import { NavButtons } from '../tabs/NavButtons';
import { TabStrip } from '../tabs/TabStrip';
import { maximiseByDragRegion } from '../WindowControls';
import { HeaderCell } from './HeaderCell';
import { partsOf, RowScope, type ScopeSeat } from './PageScope';
import { Places, type PlacesProps } from './Places';
import styles from './TabRow.module.css';
import type { PlacesSource } from './types';
import { useSlide } from './useSlide';
import { useStillCuts } from './useStillCuts';

/** The most characters of a name that is told apart in a tab: the narrowest has room for its first ones. */
const TITLE_MAX = 18;

type FrameTopProps = {
  readonly places: PlacesSource;
  readonly homeMenu: PlacesProps['homeMenu'];
  /** The tabs of the place on screen (`areaTabs`). */
  readonly row: TabsStore;
  readonly prefix: string;
  readonly panelId: string;
  readonly onNewTab: ((after?: TabId) => void) | undefined;
  /** What the page on screen is read in. */
  readonly scope: readonly ShellLaneFace[] | undefined;
  readonly scopeLabel: string;
  readonly scopeSeat: ScopeSeat;
  readonly chrome?: ChromeSeat | undefined;
};

/** The strip of the place on screen, whose tabs make room for each other. Another place's tabs are simply there. */
function Strip({
  places,
  row,
  ...strip
}: Pick<FrameTopProps, 'places' | 'row' | 'prefix' | 'panelId' | 'onNewTab'>) {
  const seat = useRef<HTMLDivElement>(null);
  // Followed: the compiler keeps what a plain call answered for as long as the places are the same object.
  const here = useSyncExternalStore(places.subscribe, places.here);
  const ids = useTabIds(row);
  const pinned = useTabsSelector(
    row,
    ({ order, tabs }) => order.filter((id) => tabs[id]?.flags.pinned).length,
  );
  // While the pointer is over the strip a tab keeps its width, so that after a close the next tab's close button is where the last one was. They take their width once it leaves.
  const [width, setWidth] = useState<number>();
  useSlide(seat, {
    items: '[data-shell-part="tab"], [data-slide]',
    nameOf: (item) => item.dataset.tabId ?? item.dataset.slide,
    arrangement: `${ids.join(' ')} ${String(pinned)} ${String(width)}`,
    group: here,
  });
  const names = JSON.parse(
    useTabsSelector(row, ({ order, tabs }) =>
      JSON.stringify(order.map((id) => kindOf(tabs[id]?.face.title ?? '')[0])),
    ),
  ) as readonly string[];
  const { cuts, hold, free } = useStillCuts(names, TITLE_MAX, tabEnds);
  return (
    <div
      ref={seat}
      className={styles.strip}
      style={{ '--_tab': width === undefined ? undefined : `${String(width)}px` }}
      onPointerEnter={() => {
        hold();
        setWidth(
          seat.current
            ?.querySelector('[data-shell-part="tab"]:not([data-pinned])')
            ?.getBoundingClientRect().width,
        );
      }}
      onPointerLeave={() => {
        free();
        setWidth(undefined);
      }}
    >
      <TabsProvider store={row}>
        <TabCutsContext value={cuts}>
          <TabStrip {...strip} places={places} />
        </TabCutsContext>
      </TabsProvider>
    </div>
  );
}

/** The two rows at the top of the window: where one can be, and what is open there. */
export function FrameTop({
  places,
  homeMenu,
  row,
  prefix,
  panelId,
  onNewTab,
  scope,
  scopeLabel,
  scopeSeat,
  chrome,
}: FrameTopProps) {
  const { connection, others } = partsOf(scope);
  const { several } = places;
  // The route has the one key alone (`isSeveralKey` of the router).
  useChordRoute('places', (event) => {
    if (isSeveralKey(event, window) && several?.label() !== undefined) {
      event.preventDefault();
      if (!event.repeat) {
        several.open();
      }
    }
  });
  const [frameless] = useState(isFramelessWindow);
  return (
    <div
      className={styles.top}
      // Both rows move the window.
      onDoubleClick={frameless ? maximiseByDragRegion : undefined}
    >
      <Places places={places} homeMenu={homeMenu} chrome={chrome} />
      <div className={styles.row} data-shell-region="tabRow" data-shell-part="tabRow">
        <HeaderCell places={places} face={connection} />
        <NavButtons />
        <Strip places={places} row={row} prefix={prefix} panelId={panelId} onNewTab={onNewTab} />
        <RowScope seat={scopeSeat} label={scopeLabel} faces={others} />
      </div>
    </div>
  );
}
