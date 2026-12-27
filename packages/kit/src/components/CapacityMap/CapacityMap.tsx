import { memo, type ReactElement, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataColor } from '../../theme/dataColor';
import type { ChipTone } from '../Chip';
import { Count } from '../Count';
import { Icon, type IconName } from '../Icon';
import { RovingGroup } from '../RovingGroup';
import { tip } from '../TooltipHost';
import styles from './CapacityMap.module.css';
import { squarify } from './squarify';

export type CapacityMapState = {
  /** What it is, in words ("Joining", "Out of date"): a part of the unit's name and of its tip. */
  readonly label: string;
  /** The colour of the unit's edge. */
  readonly tone: ChipTone;
  /** A glyph in the corner of the tile. A strip has no room for it. */
  readonly icon?: IconName | undefined;
  /** The unit is not settled, it comes or it goes: its edge is dashed and what it holds is paler. */
  readonly passing?: boolean | undefined;
};

/** One of the things that a unit holds. */
export type CapacityMapPart = {
  readonly id: string;
  /** What it is ("orders", "Backup of May"): its tip. */
  readonly label: string;
  /** What it takes, on the scale of the unit's `size`. */
  readonly value: number;
  /** Default: the hue of its unit. */
  readonly hue?: DataColor | undefined;
  /** It stands back: what every unit holds, or what is not meant now. */
  readonly faint?: boolean | undefined;
  /** An edge round the part: the ones that moved, that are found. */
  readonly marked?: boolean | undefined;
};

export type CapacityMapUnit = {
  /** Names the unit to `onSelect`. Unique in the map. */
  readonly id: string;
  /** What it is ("disk-07"). */
  readonly label: string;
  /** What it holds in all. The width of the tile: all tiles are of one height. */
  readonly size: number;
  /** How much of `size` is taken. Default: the sum of its parts. With neither nobody knows, and the tile is hatched: it is never drawn as empty. */
  readonly used?: number | undefined;
  /** What takes it. Without parts the taken share is one fill. A strip draws the fill alone. */
  readonly parts?: readonly CapacityMapPart[] | undefined;
  /** The amounts in the caller's words and unit ("3 of 4 TB"): a part of the unit's name and of its tip. */
  readonly valueText: string;
  /** The data hue of what is taken. Default: blue. */
  readonly hue?: DataColor | undefined;
  /** Only what is not as usual. A unit with no state has a plain edge. */
  readonly state?: CapacityMapState | undefined;
  /** It stands back while others are meant (a search, a filter). It can still be chosen. */
  readonly dim?: boolean | undefined;
};

export type CapacityMapGroup = {
  readonly id: string;
  readonly label: string;
  /** The data hue the group is drawn in elsewhere on the page: a swatch before its name. */
  readonly hue?: DataColor | undefined;
  /** A muted fragment after the count ("48 TB"). */
  readonly note?: string | undefined;
  /** What stands at the end of the group's line: a `Meter`, an amount. */
  readonly aside?: ReactNode;
  /** In the order they are drawn. An order that follows an amount moves the tiles under the reader when it changes. */
  readonly units: readonly CapacityMapUnit[];
};

export type CapacityMapProps = {
  /** What the map is of ("Disks by shelf"): its accessible name. */
  readonly label: string;
  readonly groups: readonly CapacityMapGroup[];
  /**
   * The size that is one column wide, on the units' scale: a constant of the domain (2 cores, 4 TB), so that a tile keeps its width whatever comes and goes. A tile is as many columns wide as it has steps, with the gaps between them: two of
   * 4 TB and their gap are as wide as one of 8 TB, and the rows line up.
   */
  readonly step: number;
  /** `tiles` (default), 44 px high, draw the parts. `strip`, 18 px high and narrow, for some hundred units or a row for each group of a list. */
  readonly form?: 'tiles' | 'strip' | undefined;
  readonly selectedId?: string | undefined;
  /** Makes each unit a button. All of them are one Tab stop, and the arrows move between them. Omit for a map to look at. A new function draws every tile again: keep it the same. */
  readonly onSelect?: ((id: string) => void) | undefined;
} & DataAttributes;

/** The width of a column and the gap, the inner height, and the least width a unit is seen at, in px. */
const FORMS = { tiles: { column: 24, gap: 4, height: 38, least: 12 }, strip: { column: 6, gap: 2, height: 14, least: 8 } } as const;
/** The most parts that are drawn one by one. The rest, the smallest, are one part that says how many. */
const MOST_PARTS = 40;

const amount = (value: number) => (value > 0 && Number.isFinite(value) ? value : 0);
const round = (value: number) => `${String(Math.round(value * 100) / 100)}%`;

function widthOf(size: number, step: number, { column, gap, least }: (typeof FORMS)[keyof typeof FORMS]): number {
  const columns = amount(size / step);
  return Math.max(least, Math.round(columns * column + (columns - 1) * gap));
}

/** The parts to draw. Of more than fit, the largest, and one that stands for the others. */
function drawnOf(parts: readonly CapacityMapPart[]): readonly CapacityMapPart[] {
  if (parts.length <= MOST_PARTS) {
    return parts;
  }

  const sorted = [...parts].sort((a, b) => amount(b.value) - amount(a.value));
  const rest = sorted.slice(MOST_PARTS - 1);
  return [...sorted.slice(0, MOST_PARTS - 1), { id: '', label: `${String(rest.length)} more`, value: rest.reduce((sum, part) => sum + amount(part.value), 0), hue: 'gray', faint: true }];
}

/** Where each part stands, in percent of the taken share of the tile: the biggest first, as square as they get. */
function Parts({ parts, width, height }: { readonly parts: readonly CapacityMapPart[]; readonly width: number; readonly height: number }) {
  const drawn = drawnOf(parts);
  const boxes = squarify(drawn.map(({ value }) => value), { x: 0, y: 0, w: width, h: height });
  return drawn.map((part, index) => {
    const box = boxes[index];
    return box === undefined ? null : (
      <span
        key={part.id}
        {...dataAttributes(tip(part.label))}
        className={styles.part}
        style={{ '--_x': round((box.x / width) * 100), '--_y': round((box.y / height) * 100), '--_w': round((box.w / width) * 100), '--_h': round((box.h / height) * 100) }}
        data-ov-part="part"
        data-ov-hue={part.hue}
        data-ov-faint={part.faint === true ? '' : undefined}
        data-ov-marked={part.marked === true ? '' : undefined}
      />
    );
  });
}

type TileProps = { readonly unit: CapacityMapUnit; readonly step: number; readonly form: keyof typeof FORMS; readonly selected: boolean; readonly onPress: ((id: string) => void) | undefined };

// Of some hundred units a change reaches the ones that changed.
const Tile = memo(function Tile({ unit, step, form, selected, onPress }: TileProps) {
  const { id, label, size, parts, valueText, hue, state, dim } = unit;
  const used = unit.used ?? parts?.reduce((sum, part) => sum + amount(part.value), 0);
  const share = used === undefined || !Number.isFinite(used) || !(size > 0) ? undefined : Math.min(1, Math.max(0, used / size));
  const width = widthOf(size, step, FORMS[form]);
  const words = [label, valueText, state?.label].filter(Boolean).join(', ');
  const Element = onPress === undefined ? 'li' : 'button';
  return (
    <Element
      {...dataAttributes(tip(words))}
      type={onPress === undefined ? undefined : 'button'}
      className={styles.tile}
      style={{ '--_width': `${String(width)}px`, '--_share': String(Math.round((share ?? 0) * 1000) / 1000) }}
      aria-label={words}
      aria-pressed={onPress === undefined ? undefined : selected}
      data-ov-part="unit"
      data-ov-hue={hue}
      data-ov-tone={state?.tone}
      data-ov-passing={state?.passing === true ? '' : undefined}
      data-ov-unknown={share === undefined ? '' : undefined}
      data-ov-dim={dim === true ? '' : undefined}
      onClick={onPress === undefined ? undefined : () => {
        onPress(id);
      }}
    >
      <span className={styles.taken} data-ov-part="taken" data-ov-parts={form === 'tiles' && parts !== undefined ? '' : undefined}>
        {form === 'tiles' && parts !== undefined && share !== undefined && share > 0 ? <Parts parts={parts} width={width * share} height={FORMS.tiles.height} /> : null}
      </span>
      {form === 'tiles' && state?.icon !== undefined ? <span className={styles.corner} data-ov-part="corner"><Icon name={state.icon} size={12} /></span> : null}
    </Element>
  );
});

/**
 * Things that hold something, each a tile as wide as what it holds and filled by what takes it: disks and their volumes, hosts and what runs on them. What is free stays empty; a unit whose use is not known is hatched. Tiles stand in the
 * order given, in groups that wrap, on a scale that does not follow the data, so a tile keeps its width and its neighbours while others come and go. A state is the tile's edge and a glyph in its corner, and is said in its name.
 * With `onSelect` the tiles are buttons and one Tab stop; without it the map is a list for each group. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon layout-grid
 */
export function CapacityMap({ label, groups, step, form = 'tiles', selectedId, onSelect, ...rest }: CapacityMapProps): ReactElement {
  const body = groups.map((group) => {
    const tiles = group.units.map((unit) => <Tile key={unit.id} unit={unit} step={step} form={form} selected={unit.id === selectedId} onPress={onSelect} />);
    return (
      <div key={group.id} role="group" className={styles.group} aria-label={group.label} data-ov-part="group">
        <span className={styles.head}>
          {group.hue === undefined ? null : <span className={styles.swatch} data-ov-hue={group.hue} aria-hidden="true" />}
          <span className={styles.label} data-ov-clip="">{group.label}</span>
          <Count value={group.units.length} />
          {group.note === undefined ? null : <span className={styles.note}>{group.note}</span>}
          {group.aside === undefined ? null : <span className={styles.aside}>{group.aside}</span>}
        </span>
        {onSelect === undefined ? <ul role="list" className={styles.tiles}>{tiles}</ul> : <span className={styles.tiles}>{tiles}</span>}
      </div>
    );
  });
  return (
    <div {...dataAttributes(rest)} className={styles.root} data-ov-part="capacity-map" data-ov-form={form} role={onSelect === undefined ? 'group' : undefined} aria-label={onSelect === undefined ? label : undefined}>
      {onSelect === undefined ? body : <RovingGroup label={label} wrap gap={12}>{body}</RovingGroup>}
    </div>
  );
}
