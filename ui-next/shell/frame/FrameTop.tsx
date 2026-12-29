import { useRef, useState } from 'react';
import type { ChromeSeat } from '../chrome/types';
import type { TabId, TabsStore } from '../core/tabs';
import type { ShellLaneFace } from '../registration';
import { ScopeLane } from '../ScopeLane';
import { TabsProvider } from '../tabs/context';
import { useTabIds } from '../tabs/hooks';
import { NavButtons } from '../tabs/NavButtons';
import { TabStrip } from '../tabs/TabStrip';
import { HeaderCell } from './HeaderCell';
import { Places, type PlacesProps } from './Places';
import styles from './TabRow.module.css';
import type { PlacesSource } from './types';
import { useSlide } from './useSlide';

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
  readonly chrome?: ChromeSeat | undefined;
};

/** The strip of the place on screen, whose tabs make room for each other. Another place's tabs are simply there. */
function Strip({
  places,
  row,
  ...strip
}: Pick<FrameTopProps, 'places' | 'row' | 'prefix' | 'panelId' | 'onNewTab'>) {
  const seat = useRef<HTMLDivElement>(null);
  const ids = useTabIds(row);
  useSlide(seat, {
    items: '[data-shell-part="tab"]',
    nameOf: (item) => item.dataset.tabId,
    arrangement: ids.join(' '),
    group: places.here(),
  });
  // While the pointer is over the strip a tab keeps its width, so that after a close the next tab's close button is where the last one was.
  const [width, setWidth] = useState<number>();
  return (
    <div
      ref={seat}
      className={styles.strip}
      style={{ '--_tab': width === undefined ? undefined : `${String(width)}px` }}
      onPointerEnter={() => {
        setWidth(
          seat.current
            ?.querySelector('[data-shell-part="tab"]:not([data-pinned])')
            ?.getBoundingClientRect().width,
        );
      }}
      onPointerLeave={() => {
        setWidth(undefined);
      }}
    >
      <TabsProvider store={row}>
        <TabStrip {...strip} />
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
  chrome,
}: FrameTopProps) {
  // The face of the connection is the one whose choice is no dimension's.
  const connection = scope?.find(
    (face) =>
      face.role === 'connection' || (face.picker !== undefined && face.dimension === undefined),
  );
  return (
    <div className={styles.top}>
      <Places places={places} homeMenu={homeMenu} chrome={chrome} />
      <div className={styles.row} data-shell-region="tabRow" data-shell-part="tabRow">
        <HeaderCell places={places} face={connection} />
        <NavButtons />
        <Strip places={places} row={row} prefix={prefix} panelId={panelId} onNewTab={onNewTab} />
        <ScopeLane label={scopeLabel} faces={scope?.filter((face) => face !== connection)} />
      </div>
    </div>
  );
}
