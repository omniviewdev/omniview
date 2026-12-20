import type { MouseEvent } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { IconName } from '../Icon';
import { Count } from '../Count';
import { isLocalSource } from '../KindTile/KindTile';
import { PluginIcon, type PluginIconProps } from '../PluginIcon';
import { tip } from '../TooltipHost';
import styles from './RailItem.module.css';

export type RailItemProps = {
  /** What the item is: its accessible name, and its tip, which opens at once. Required: an icon alone names nothing. */
  readonly label: string;
  /** The glyph, drawn 24 px square in the middle of the item while it has no image, and when its image cannot be loaded. */
  readonly icon: IconName;
  /** The brand the item is the product of (`PluginIcon`'s `brand`): its mark is drawn in place of the glyph while there is no image, on a plate, so that it keeps its contrast on the rail's fill, under the pointer and on the accent fill of the open place. */
  readonly brand?: string | undefined;
  /** The item's own image, a path on the window's origin (a plugin's icon), drawn in the same 24 px box. Absent: the glyph. */
  readonly image?: string | undefined;
  /** What has happened to what the item stands for, as a badge on its mark: the mark is never replaced by it. Absent: nothing to say. */
  readonly status?: PluginIconProps['status'];
  /**
   * How many things behind the item need a person to act, as a number in the corner of its mark, and in its name: `label` says it in words (`3 need your action`), read after the item's own (`Credentials, 3 need your action`) and in its tip. The number is drawn up to 9 and
   * as `9+` above it, and the name and the tip keep the whole one. Absent, or a count of 0: nothing to say, and nothing drawn. It is for what only a person can end, never for work under way.
   */
  readonly badge?: { readonly count: number; readonly label: string } | undefined;
  /** The item whose place is shown: `aria-current`, and the accent fill whether or not the focus is in the rail. */
  readonly current?: boolean | undefined;
  /** What is wrong with what the item stands for, in a sentence of its own: the tip says it under the name, so it is found by hover, by focus and by a screen reader. */
  readonly problem?: string | undefined;
  /** An item that opens a menu declares it through `menuTrigger`; this says so to assistive technology. */
  readonly 'aria-haspopup'?: 'menu' | undefined;
  readonly onClick?: ((event: MouseEvent<HTMLButtonElement>) => void) | undefined;
} & DataAttributes;

/**
 * One place of a rail, the narrow column of tools beside a sidebar: a native button as wide as the rail and 40 px high, with a 24 px mark in the middle of it (the item's own image, else its glyph) and no text. The whole
 * cell is the target and the paint: the neutral fill under the pointer, and the accent fill, with the active glyph, for the item whose place is shown, whatever has the focus. A tip
 * names it, and opens at once, as a tool of a stripe does. It is a member of a `RovingGroup` as any button is, and the item of `useSortable` when given `sortableItem(id)`.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Navigation
 * @icon house
 */
export function RailItem({ label, icon, brand, image, status, badge, current, problem, 'aria-haspopup': hasPopup, onClick, ...rest }: RailItemProps) {
  const imageMask = current === true && isLocalSource(image) ? `url("${image}")` : undefined;
  const counted = badge !== undefined && badge.count > 0 ? badge : undefined;
  const name = counted === undefined ? label : `${label}, ${counted.label}`;
  return (
    <button
      {...dataAttributes({ ...rest, ...tip(problem === undefined ? name : `${name}\n${problem}`, { delay: 0 }) })}
      type="button"
      className={styles.root}
      style={{ '--_rail-image': imageMask }}
      aria-label={name}
      aria-current={current === true ? 'true' : undefined}
      aria-haspopup={hasPopup}
      onClick={onClick}
    >
      <PluginIcon src={image} fallback={icon} brand={brand} plate size={24} glyph={24} tone="inherit" status={status} />
      {counted === undefined ? null : (
        <span className={styles.count} data-ov-part="rail-count" aria-hidden="true">
          <Count value={Math.min(counted.count, 9)} atLeast={counted.count > 9} />
        </span>
      )}
    </button>
  );
}
