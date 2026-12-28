import { Count, Icon } from '@omniviewdev/kit';
import type { ComponentType } from 'react';
import { BarItems } from './BarItems';
import styles from './Chrome.module.css';
import { LANE_KEEP, PATH_FLOOR, TOP_SHOWN } from './overflow';
import type { ChromeFace, ChromeSeatProps } from './types';

// What differs between the status bar's items and the top row's: the look of an item, the name of the toolbar and of the bar's menu, what the part that yields keeps, and how many items stand before the rest are in More. Everything else is `BarItems`.

/** What a bar's items are drawn as. */
export type BarKind = {
  /** The placement of the catalogue the bar draws, as a boundary and a report say it. */
  readonly placement: string;
  /** The name of the bar's toolbar: what its items are for. */
  readonly toolbar: string;
  /** What the bar's own menu is called, for a person who opens it from the bar and not from an item. */
  readonly region: string;
  /** What the part of the bar that yields keeps while items take its width (`overflow.ts`). */
  readonly floor: number;
  /** The most items that stand in the bar before the rest are in More: no limit where it is absent. */
  readonly most?: number | undefined;
  /** The size of the glyph of the More control: an item's own is the one its face draws. */
  readonly glyph: 16 | 20;
  /** The trigger of an item that opens a popover is the square of a toolbar's icon command, and its face is one glyph. */
  readonly iconOnly: boolean;
  /** The classes of the group of items, of an item's box and of the control inside it (`Chrome.module.css`). */
  readonly group: string;
  readonly slot: string;
  readonly item: string;
  /** What an item draws of its face. */
  readonly Face: ComponentType<{ readonly face: ChromeFace }>;
};

/** The glyph, then the text: the 16 px glyph and the caption of an item of the status bar. */
function StatusFace({ face }: { readonly face: ChromeFace }) {
  return (
    <>
      {face.icon === undefined ? null : <Icon name={face.icon} />}
      {face.text === undefined || face.text === '' ? null : (
        <span className={styles.text} data-ov-prose="data">
          {face.text}
        </span>
      )}
    </>
  );
}

/** The 20 px glyph of an item of the top row, and its count as the kit's box on the glyph's corner: none for 0. The count is said in the item's description, so the badge is for the eye. */
function TopFace({ face }: { readonly face: ChromeFace }) {
  return (
    <>
      {face.icon === undefined ? null : <Icon name={face.icon} size={20} />}
      {face.count === undefined || face.count === 0 ? null : (
        <span className={styles.badge} aria-hidden="true">
          <Count value={face.count} />
        </span>
      )}
    </>
  );
}

const STATUS: BarKind = {
  placement: 'status-bar',
  toolbar: 'Status items',
  region: 'Status bar',
  floor: PATH_FLOOR,
  glyph: 16,
  iconOnly: false,
  group: styles.group,
  slot: styles.slot,
  item: styles.item,
  Face: StatusFace,
};
const TOP: BarKind = {
  placement: 'top-bar',
  toolbar: 'Top bar items',
  region: 'Top bar',
  floor: LANE_KEEP,
  most: TOP_SHOWN,
  glyph: 20,
  iconOnly: true,
  group: `${styles.group} ${styles.topGroup}`,
  slot: styles.topSlot,
  item: styles.topItem,
  Face: TopFace,
};

/** The component the host seats in the status bar. */
export function StatusItems(props: ChromeSeatProps) {
  return <BarItems kind={STATUS} {...props} />;
}

/** The component the host seats in the top row. */
export function TopItems(props: ChromeSeatProps) {
  return <BarItems kind={TOP} {...props} />;
}
