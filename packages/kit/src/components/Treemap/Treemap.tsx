import { useMemo, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataColor } from '../../theme/dataColor';
import styles from './Treemap.module.css';

export type TreemapTile = {
  /** Unique across all groups, including when the tile moves. */
  readonly id: string;
  readonly label: string;
  /** Fraction of the group's height. Zero still has a list entry. */
  readonly area: number;
  /** The reported amount with its unit, independent of the drawing. */
  readonly value: string;
  /** The reported share of the whole, not of this column. */
  readonly share: string;
  readonly state?: string;
  readonly members?: readonly string[];
  readonly disabled?: boolean;
  readonly hue?: DataColor;
};

export type TreemapGroup = {
  readonly label: string;
  /** Fraction of the plot width. */
  readonly area: number;
  readonly tiles: readonly TreemapTile[];
};

export type TreemapProps = {
  readonly label: string;
  /** Prepared in display order. Widths and each column's heights independently sum to one. */
  readonly groups: readonly TreemapGroup[];
  readonly selectedId?: string | null;
  /** Omit for a read-only list. */
  readonly onSelect?: (id: string) => void;
  /** Replaces the whole drawing above 128 groups, tiles and member names combined. */
  readonly overflow?: ReactNode;
} & DataAttributes;

const fraction = (n: number) => n >= 0 && n <= 1;
const whole = (n: number) => Math.abs(n - 1) < 1e-9;

// Flat siblings preserve a tile's focus when the next answer moves it between columns.
function project(groups: readonly TreemapGroup[]) {
  let remaining = 128 - groups.length;
  if (remaining < 0) {
    return 'overflow';
  }

  const seen = new Set<string>();
  const rows = [];
  let x = 0;
  for (const group of groups) {
    if (!fraction(group.area)) {
      return 'invalid';
    }

    let y = 0;
    for (const tile of group.tiles) {
      remaining -= 1 + (tile.members?.length ?? 0);
      if (remaining < 0) {
        return 'overflow';
      }

      if (!fraction(tile.area) || !tile.id || seen.has(tile.id)) {
        return 'invalid';
      }

      seen.add(tile.id);
      const content = (
        <>
          {tile.area > 0 && group.area > 0 && (
            <span
              aria-hidden="true"
              className={styles.tile}
              style={{ '--_x': x, '--_y': y, '--_w': group.area, '--_h': tile.area }}
            >
              <span>{tile.label}</span>
              <span>{tile.share}</span>
            </span>
          )}
          <span className={styles.name}>
            <span className={styles.group}>{group.label} / </span>
            {tile.label}
          </span>
          <span>{tile.value}</span>
          <span>{tile.share}</span>
          {tile.state && <span className={styles.state}>{tile.state}</span>}
          {tile.members?.length ? (
            <span className={styles.members}>{tile.members.join(', ')}</span>
          ) : null}
        </>
      );
      rows.push({ tile, content });
      y += tile.area;
    }

    if (!whole(y)) {
      return 'invalid';
    }

    x += group.area;
  }

  return groups.length === 0 || whole(x) ? rows : 'invalid';
}

/**
 * Compare prepared parts of a whole. A rectangle and its corresponding list entry share one target.
 * @category Charts & metrics
 * @icon layout-grid
 */
export function Treemap({ label, groups, selectedId, onSelect, overflow, ...rest }: TreemapProps) {
  const rows = useMemo(() => project(groups), [groups]);
  if (rows === 'overflow') {
    return <>{overflow ?? 'Too many entries to display individually.'}</>;
  }

  if (rows === 'invalid') {
    return <span>Invalid treemap data.</span>;
  }

  if (!rows.length) {
    return null;
  }

  return (
    <ul
      {...dataAttributes(rest)}
      role="list"
      aria-label={label}
      className={styles.root}
      onClick={
        onSelect &&
        ((event) => {
          const button = event.target instanceof Element ? event.target.closest('button') : null;
          if (button && button.getAttribute('aria-disabled') !== 'true' && button.value) {
            onSelect(button.value);
          }
        })
      }
    >
      {rows.map(({ tile, content }) => (
        <li key={tile.id} data-ov-hue={tile.hue ?? 'blue'}>
          {onSelect ? (
            <button
              type="button"
              tabIndex={0}
              className={styles.row}
              aria-disabled={tile.disabled}
              aria-current={!tile.disabled && selectedId === tile.id}
              value={tile.id}
            >
              {content}
            </button>
          ) : (
            <div className={styles.row}>{content}</div>
          )}
        </li>
      ))}
    </ul>
  );
}
