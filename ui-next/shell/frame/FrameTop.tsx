import type { ChromeSeat } from '../chrome/types';
import type { TabId, TabsStore } from '../core/tabs';
import type { ShellLaneFace } from '../registration';
import { ScopeLane } from '../ScopeLane';
import { TabsProvider } from '../tabs/context';
import { NavButtons } from '../tabs/NavButtons';
import { TabStrip } from '../tabs/TabStrip';
import { HeaderCell } from './HeaderCell';
import { Places, type PlacesProps } from './Places';
import styles from './TabRow.module.css';
import type { PlacesSource } from './types';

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
        <div className={styles.strip}>
          <TabsProvider store={row}>
            <TabStrip prefix={prefix} panelId={panelId} onNewTab={onNewTab} />
          </TabsProvider>
        </div>
        <ScopeLane label={scopeLabel} faces={scope?.filter((face) => face !== connection)} />
      </div>
    </div>
  );
}
