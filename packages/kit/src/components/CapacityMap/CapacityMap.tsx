import {
  type KeyboardEvent,
  memo,
  type ReactElement,
  type ReactNode,
  useMemo,
  useRef,
} from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataColor } from '../../theme/dataColor';
import type { ChipTone } from '../Chip';
import { Count } from '../Count';
import { useMeasure, widthOf as roomOf } from '../DataTable/useMeasure';
import { useHoverCard } from '../HoverCard';
import { Icon, type IconName } from '../Icon';
import { Link, type LinkedRowLinkTarget, type LinkTarget } from '../Link';
import { RovingGroup } from '../RovingGroup';
import { tip } from '../TooltipHost';
import styles from './CapacityMap.module.css';
import { squarify } from './squarify';

export type CapacityMapState = {
  /** What it is, in words ("Joining", "Out of date"): a part of the unit's name and of its tip. */
  readonly label: string;
  /** The colour of the unit's edge. */
  readonly tone: ChipTone;
  /** A glyph in the corner of the tile. Give each state one: the colour of an edge alone is lost on people who do not see it. A strip, and a tile of one column, have no room for it; there an error has a thick edge. */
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
  /** How much of `size` is taken. Default: the sum of its parts. More than `size` is marked at the tile's end. What the parts do not account for is filled plain. With neither nobody knows, and the tile is hatched: it is never drawn as empty. */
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
  /** What the group is, to open: its name is then a link (needs a `LinkProvider`), and text where the host opens nothing for it. */
  readonly to?: LinkTarget | LinkedRowLinkTarget | undefined;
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
   * 4 TB and their gap are as wide as one of 8 TB, and the rows line up. A tile that is wider than the map
   * is cut, with its amounts written in it: choose a step by which the largest fits.
   */
  readonly step: number;
  /** `tiles` (default), 44 px high, draw the parts. `strip`, 18 px high and narrow, for some hundred units or a row for each group of a list. */
  readonly form?: 'tiles' | 'strip' | undefined;
  readonly selectedId?: string | undefined;
  /** Makes each unit a button. All of them are one Tab stop, and the arrows move between them. Omit for a map to look at. A new function draws every tile again: keep it the same. */
  readonly onSelect?: ((id: string) => void) | undefined;
  /**
   * What a card says of the unit of `id`: it opens where the pointer rests on a tile or the keyboard reaches one, in place of the plain tips, and is drawn only then. Only the window's `HoverCardHost` can show it; without one the tips stay.
   * Say it elsewhere too, where a unit is chosen: a touch screen has no card. Keep the function the same, as `onSelect`.
   */
  readonly cardOf?: ((id: string) => ReactNode) | undefined;
} & DataAttributes;

/** The width of a column and the gap, the inner height, and the least width a unit is seen at, in px. */
const FORMS = {
  tiles: { column: 24, gap: 4, height: 38, least: 12 },
  strip: { column: 6, gap: 2, height: 14, least: 8 },
} as const;
/** The least width that has room for the glyph beside what the tile holds, in px. */
const CORNER_FROM = 36;
/** The most parts that are drawn one by one. The rest, the smallest, are one part that says how many. */
const MOST_PARTS = 40;

const amount = (value: number) => (value > 0 && Number.isFinite(value) ? value : 0);
const round = (value: number) => `${String(Math.round(value * 100) / 100)}%`;

function widthOf(
  size: number,
  step: number,
  { column, gap, least }: (typeof FORMS)[keyof typeof FORMS],
): number {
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
  return [
    ...sorted.slice(0, MOST_PARTS - 1),
    {
      id: '',
      label: `${String(rest.length)} more`,
      value: rest.reduce((sum, part) => sum + amount(part.value), 0),
      hue: 'gray',
      faint: true,
    },
  ];
}

/** Where each part stands, in percent of the taken share of the tile: the biggest first, as square as they get. */
function Parts({
  unit,
  tips,
  parts,
  width,
  height,
}: {
  readonly unit: string;
  readonly tips: boolean;
  readonly parts: readonly CapacityMapPart[];
  readonly width: number;
  readonly height: number;
}) {
  const drawn = drawnOf(parts);
  const boxes = squarify(
    drawn.map(({ value }) => value),
    { x: 0, y: 0, w: width, h: height },
  );
  return drawn.map((part, index) => {
    const box = boxes[index];
    return box === undefined ? null : (
      <span
        key={part.id}
        {...dataAttributes(tips ? tip(`${unit} · ${part.label}`) : {})}
        className={styles.part}
        style={{
          '--_x': round((box.x / width) * 100),
          '--_y': round((box.y / height) * 100),
          '--_w': round((box.w / width) * 100),
          '--_h': round((box.h / height) * 100),
        }}
        data-ov-part="part"
        data-ov-hue={part.hue}
        data-ov-faint={part.faint === true ? '' : undefined}
        data-ov-marked={part.marked === true ? '' : undefined}
      />
    );
  });
}

const Card = ({
  id,
  of,
}: {
  readonly id: string;
  readonly of: (id: string) => ReactNode;
}): ReactElement => <>{of(id)}</>;

type TileProps = {
  readonly unit: CapacityMapUnit;
  readonly step: number;
  readonly form: keyof typeof FORMS;
  readonly selected: boolean;
  readonly cut: boolean;
  readonly onPress: ((id: string) => void) | undefined;
  readonly cardOf: CapacityMapProps['cardOf'];
};

// Of some hundred units a change reaches the ones that changed.
const Tile = memo(function Tile({ unit, step, form, selected, cut, onPress, cardOf }: TileProps) {
  const { id, label, size, parts, valueText, hue, state, dim } = unit;
  const held = parts?.reduce((sum, part) => sum + amount(part.value), 0);
  // Parts that add up to more than is said to be taken are believed: they are what is there.
  const used =
    unit.used === undefined || !Number.isFinite(unit.used) ? held : Math.max(unit.used, held ?? 0);
  const share =
    used === undefined || !(size > 0) ? undefined : Math.min(1, Math.max(0, used / size));
  // The parts have the room that is theirs, and what else is taken is the plain fill beside them.
  const ofParts = held === undefined || used === undefined || used <= 0 ? 0 : held / used;
  const width = widthOf(size, step, FORMS[form]);
  const words = [label, valueText, state?.label].filter(Boolean).join(', ');
  const card = useHoverCard(
    useMemo(
      () =>
        cardOf === undefined ? undefined : { label: words, content: <Card id={id} of={cardOf} /> },
      [cardOf, id, words],
    ),
  );
  const tips = Object.keys(card).length === 0;
  const Element = onPress === undefined ? 'li' : 'button';
  return (
    <Element
      {...dataAttributes(tips ? tip(words) : card)}
      type={onPress === undefined ? undefined : 'button'}
      className={styles.tile}
      style={{
        '--_width': `${String(width)}px`,
        '--_share': String(Math.round((share ?? 0) * 1000) / 1000),
      }}
      aria-label={words}
      aria-pressed={onPress === undefined ? undefined : selected}
      data-ov-part="unit"
      data-ov-hue={hue}
      data-ov-tone={state?.tone}
      data-ov-passing={state?.passing === true ? '' : undefined}
      data-ov-unknown={share === undefined ? '' : undefined}
      data-ov-over={used !== undefined && size > 0 && used > size ? '' : undefined}
      data-ov-cut={cut ? '' : undefined}
      data-ov-dim={dim === true ? '' : undefined}
      onClick={
        onPress === undefined
          ? undefined
          : () => {
              onPress(id);
            }
      }
    >
      <span
        className={styles.taken}
        data-ov-part="taken"
        data-ov-parts={form === 'tiles' && ofParts > 0 ? '' : undefined}
      >
        {form === 'tiles' &&
        parts !== undefined &&
        share !== undefined &&
        share > 0 &&
        ofParts > 0 ? (
          <>
            <span className={styles.parts} style={{ '--_of': round(ofParts * 100) }}>
              <Parts
                unit={label}
                tips={tips}
                parts={parts}
                width={width * share * ofParts}
                height={FORMS.tiles.height}
              />
            </span>
            {ofParts < 1 ? (
              <span
                className={styles.rest}
                style={{ '--_of': round(ofParts * 100) }}
                data-ov-part="rest"
              />
            ) : null}
          </>
        ) : null}
      </span>
      {cut ? (
        <span className={styles.amount} data-ov-part="amount">
          {valueText}
        </span>
      ) : null}
      {form === 'tiles' && state?.icon !== undefined && width >= CORNER_FROM ? (
        <span className={styles.corner} data-ov-part="corner">
          <Icon name={state.icon} size={12} />
        </span>
      ) : null}
    </Element>
  );
});

/** Up and Down, from a tile or a link in the line of a group: the nearest tile of the row above or below, in whichever group that row is. Left, Right, Home and End are the group's own. */
function toRow(event: KeyboardEvent<HTMLElement>) {
  const from = event.target;
  // A chord is not the map's.
  if (
    (event.key !== 'ArrowUp' && event.key !== 'ArrowDown') ||
    event.altKey ||
    event.ctrlKey ||
    event.metaKey ||
    event.shiftKey ||
    !(from instanceof HTMLElement) ||
    (from.dataset.ovPart !== 'unit' && from.dataset.ovPart !== 'link')
  ) {
    return;
  }

  event.preventDefault();
  const down = event.key === 'ArrowDown';
  const at = from.getBoundingClientRect(),
    middle = at.left + at.width / 2;
  let best:
    | { readonly tile: HTMLElement; readonly rows: number; readonly aside: number }
    | undefined;
  for (const tile of event.currentTarget.querySelectorAll<HTMLElement>('[data-ov-part="unit"]')) {
    const box = tile.getBoundingClientRect();
    const rows = down ? box.top - at.top : at.top - box.top;
    const aside = Math.abs(box.left + box.width / 2 - middle);
    if (
      rows >= 1 &&
      (best === undefined || rows < best.rows - 1 || (rows < best.rows + 1 && aside < best.aside))
    ) {
      best = { tile, rows, aside };
    }
  }

  best?.tile.focus();
}

/**
 * Things that hold something, each a tile as wide as what it holds and filled by what takes it: disks and their volumes, hosts and what runs on them. What is free stays empty; a unit whose use is not known is hatched. Tiles stand in the
 * order given, in groups that wrap, on a scale that does not follow the data, so a tile keeps its width and its neighbours while others come and go. A state is the tile's edge and a glyph in its corner, and is said in its name.
 * With `onSelect` the tiles are buttons and one Tab stop with the names that are links, with the arrows between them; without it the map is a list for each group, whose names, where they are links, are one Tab stop with Up and Down between them. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon layout-grid
 */
export function CapacityMap({
  label,
  groups,
  step,
  form = 'tiles',
  selectedId,
  onSelect,
  cardOf,
  ...rest
}: CapacityMapProps): ReactElement {
  const root = useRef<HTMLDivElement>(null);
  const room = useMeasure(root, roomOf, Number.POSITIVE_INFINITY);
  const body = groups.map((group) => {
    const tiles = group.units.map((unit) => (
      <Tile
        key={unit.id}
        unit={unit}
        step={step}
        form={form}
        selected={unit.id === selectedId}
        cut={widthOf(unit.size, step, FORMS[form]) > room}
        onPress={onSelect}
        cardOf={cardOf}
      />
    ));
    return (
      <div
        key={group.id}
        role="group"
        className={styles.group}
        aria-label={group.label}
        data-ov-part="group"
      >
        <span className={styles.head}>
          {group.hue === undefined ? null : (
            <span className={styles.swatch} data-ov-hue={group.hue} aria-hidden="true" />
          )}
          <span className={styles.label} data-ov-clip="">
            {group.to === undefined ? (
              group.label
            ) : (
              <Link to={group.to} data-ov-clip="">
                {group.label}
              </Link>
            )}
          </span>
          <Count value={group.units.length} />
          {group.note === undefined ? null : <span className={styles.note}>{group.note}</span>}
          {group.aside === undefined ? null : <span className={styles.aside}>{group.aside}</span>}
        </span>
        {onSelect === undefined ? (
          <ul role="list" className={styles.tiles}>
            {tiles}
          </ul>
        ) : (
          <span className={styles.tiles}>{tiles}</span>
        )}
      </div>
    );
  });
  // Many names are not many Tab stops, whether the tiles are chosen from or not.
  const roves = onSelect !== undefined || groups.some((group) => group.to !== undefined);
  return (
    <div
      ref={root}
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-part="capacity-map"
      data-ov-form={form}
      role={roves ? undefined : 'group'}
      aria-label={roves ? undefined : label}
      onKeyDown={onSelect === undefined ? undefined : toRow}
    >
      {!roves ? (
        body
      ) : onSelect === undefined ? (
        <RovingGroup label={label} kind="column" gap={12}>
          {body}
        </RovingGroup>
      ) : (
        <RovingGroup label={label} wrap gap={12}>
          {body}
        </RovingGroup>
      )}
    </div>
  );
}
