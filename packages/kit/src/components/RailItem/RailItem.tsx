import type { MouseEvent } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { IdentityRef } from '../../shared/identityRef';
import { fallbackOf, type VisualRef } from '../../shared/visualRef';
import { Avatar } from '../Avatar';
import type { IconName } from '../Icon';
import type { MenuFlyoutTriggerAttributes } from '../Menu';
import { Count } from '../Count';
import { PluginIcon, type PluginIconProps } from '../PluginIcon';
import { ResourceGlyph } from '../ResourceGlyph';
import { statusRoleOf } from '../Status/refinement';
import { StatusGlyph, statusPaintClass } from '../Status/StatusGlyph';
import { tip } from '../TooltipHost';
import styles from './RailItem.module.css';

export type RailItemProps = {
  /** What the item is: its accessible name, and its tip, which opens at once. Required: an icon alone names nothing. */
  readonly label: string;
  /** The glyph, drawn 24 px square in the middle of the item while it has no image, and when its image cannot be loaded. */
  readonly icon: IconName;
  /**
   * The visual of the thing the item stands for (a place of a navigation, not a plugin), drawn through the window's visual store at 20 px, as the same thing is drawn in a tree or a menu; `icon` is
   * its fallback. Takes the place of `image` and `brand`.
   */
  readonly visual?: VisualRef | undefined;
  /** The connection the item stands for: its tile, 24 px, takes the place of `visual`, `image` and `brand`. */
  readonly identity?: IdentityRef | undefined;
  /** The connection of `identity` is connected: a dot in the tile's corner, and the word in the item's name. */
  readonly connected?: boolean | undefined;
  /** When there is no image, draw the theme's brand artwork in the full 28 px box instead of the glyph. */
  readonly brand?: string | undefined;
  /** The item's own image, a path on the window's origin (a plugin's icon), drawn in the same 28 px box. */
  readonly image?: string | undefined;
  /** What has happened to what the item stands for, as a badge on its mark: the mark is never replaced by it. Absent: nothing to say. */
  readonly status?: PluginIconProps['status'];
  /**
   * How many things behind the item need a person to act, as a number in the corner of its mark, and in its name: `label` says it in words (`3 need your action`), read after the item's own (`Credentials, 3 need your action`) and in its tip. The number is drawn up to 9 and
   * as `9+` above it, and the name and the tip keep the whole one. Absent, or a count of 0: nothing to say, and nothing drawn. It is for what only a person can end, never for work under way.
   */
  readonly badge?: { readonly count: number; readonly label: string } | undefined;
  /** The item whose place is shown: `aria-current` and a persistent accent bar at the leading edge. */
  readonly current?: boolean | undefined;
  /** What is wrong with what the item stands for, in a sentence of its own: the tip says it under the name, so it is found by hover, by focus and by a screen reader. */
  readonly problem?: string | undefined;
  /** An item that opens a menu declares it through `menuTrigger`; this says so to assistive technology. */
  readonly 'aria-haspopup'?: 'menu' | undefined;
  readonly onClick?: ((event: MouseEvent<HTMLButtonElement>) => void) | undefined;
} & Partial<
  Pick<MenuFlyoutTriggerAttributes, 'onPointerOver' | 'onPointerMove' | 'onPointerLeave'>
> &
  DataAttributes;

/**
 * One place of a rail: a 40 px high button with centred 28 px artwork or a 24 px fallback glyph. The whole
 * cell is the target. An accent bar marks the open place without changing the artwork's colours. A tip
 * names it, and opens at once, as a tool of a stripe does. It is a member of a `RovingGroup` as any button is, and the item of `useSortable` when given `sortableItem(id)`.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Navigation
 * @icon house
 */
export function RailItem({
  label,
  icon,
  visual,
  identity,
  connected,
  brand,
  image,
  status,
  badge,
  current,
  problem,
  'aria-haspopup': hasPopup,
  onClick,
  onPointerOver,
  onPointerMove,
  onPointerLeave,
  ...rest
}: RailItemProps) {
  const counted = badge !== undefined && badge.count > 0 ? badge : undefined;
  const role = statusRoleOf(status);
  const said = connected === true ? `${label}, Connected` : label;
  const name = counted === undefined ? said : `${said}, ${counted.label}`;
  return (
    <button
      {...dataAttributes({
        ...rest,
        ...tip(problem === undefined ? name : `${name}\n${problem}`, { delay: 0 }),
      })}
      type="button"
      tabIndex={0}
      className={styles.root}
      aria-label={name}
      aria-current={current === true ? 'true' : undefined}
      data-ov-chosen={current === true ? 'quiet' : undefined}
      aria-haspopup={hasPopup}
      onClick={onClick}
      onPointerOver={onPointerOver}
      onPointerMove={onPointerMove}
      onPointerLeave={onPointerLeave}
    >
      {identity !== undefined ? (
        <Avatar identity={identity} connected={connected} size={24} />
      ) : visual === undefined ? (
        <PluginIcon
          src={image}
          fallback={icon}
          brand={brand}
          size={28}
          glyph={24}
          tone="inherit"
          status={status}
        />
      ) : (
        <>
          <ResourceGlyph
            visual={visual.visual}
            type={visual.type}
            fallback={visual.fallback === undefined ? icon : fallbackOf(visual)}
            marked={visual.marked}
            size={20}
          />
          {role === undefined ? null : (
            <span
              className={statusPaintClass(styles.status, role)}
              data-ov-role={role}
              aria-hidden="true"
            >
              <StatusGlyph role={role} size={12} />
            </span>
          )}
        </>
      )}
      {counted === undefined ? null : (
        <span className={styles.count} data-ov-part="rail-count" aria-hidden="true">
          <Count value={Math.min(counted.count, 9)} atLeast={counted.count > 9} />
        </span>
      )}
    </button>
  );
}
