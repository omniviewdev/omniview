import { useEffect, useLayoutEffect, useReducer, useRef, useState } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { useWidth } from '../../shared/useMeasure';
import type { DataColor } from '../../theme/dataColor';
import type { ChipTone } from '../Chip';
import { RovingGroup } from '../RovingGroup';
import { tip } from '../TooltipHost';
import { LAND_ROWS, NORTH, STEP, WEST } from './landDots';
import styles from './WorldMap.module.css';

export type WorldMapPin = {
  /** Names the pin among the others, stably. */
  readonly id: string;
  /** Degrees north. The map shows 80 to -58; a pin outside it is in the list and not on the map. */
  readonly latitude: number;
  /** Degrees east, -180 to 180. */
  readonly longitude: number;
  /** What the pin is, in words. */
  readonly label: string;
  /** Its amount in the caller's words and unit ("31%"). */
  readonly valueText?: string | undefined;
  /** The amount: its part of the largest one decides the pin's radius and which pins are labelled first. */
  readonly value?: number | undefined;
  /** Default: blue. A tone never says something alone: the words say it too. */
  readonly tone?: ChipTone | DataColor | undefined;
};

export type WorldMapProps = {
  /** Names the picture and its list ("Where requests enter"). */
  readonly label: string;
  readonly pins: readonly WorldMapPin[];
  /** How many pins may have a visible label, the largest first. Default: 6. */
  readonly maxLabels?: number | undefined;
} & DataAttributes;

/** The part of the globe on the map, in degrees: all the land, without the ice at the poles. */
const TOP = 80;
const BOTTOM = -58;
const TALL = TOP - BOTTOM;

/** The radius of the smallest and largest pin in px, and on a narrow map. */
const RADII = { floor: 4, cap: 10 };
const NARROW_RADII = { floor: 3, cap: 7 };
const NARROW = 480;

/** Between a pin and its label. */
const GAP = 4;
/** Half the line of a label. */
const HALF_LINE = 7;
/** From the middle of a line of 12 px down to its baseline. The engines differ in where `dominant-baseline` puts a `tspan`, so the baseline is placed. */
const BASELINE = 4;
/** A character's width where text cannot be measured (no layout): wide, so that a label never gets less room than it needs. */
const CHARACTER = 7;

type Box = {
  readonly left: number;
  readonly right: number;
  readonly top: number;
  readonly bottom: number;
};

const meet = (a: Box, b: Box) =>
  a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;

let land: string | undefined;

/** Every dot of the land as one path, in degrees from the top left corner: a zero length line that the round cap draws as a dot. */
function landPath(): string {
  if (land === undefined) {
    land = '';
    for (const [row, runs] of LAND_ROWS.entries()) {
      const y = (TOP - (NORTH - row * STEP)).toFixed(1);
      const counts = runs.split(' ').map((count) => Number.parseInt(count, 36));
      let column = 0;
      for (let index = 0; index < counts.length; index += 2) {
        column += counts[index]!;
        for (let left = counts[index + 1]!; left > 0; left -= 1, column += 1) {
          land += `M${(WEST + column * STEP + 180).toFixed(1)} ${y}h0`;
        }
      }
    }
  }

  return land;
}

const onMap = ({ latitude, longitude }: WorldMapPin) =>
  latitude <= TOP && latitude >= BOTTOM && longitude >= -180 && longitude <= 180;
const amount = ({ value }: WorldMapPin) =>
  value !== undefined && Number.isFinite(value) && value > 0 ? value : 0;
const wordsOf = ({ label, valueText }: WorldMapPin) =>
  valueText === undefined || valueText === '' ? label : `${label} ${valueText}`;

/** Where each pin and label stands on a map `width` px wide. The largest pins choose first; a label stands to the right of its pin, else to its left, else not at all. */
function place(
  pins: readonly WorldMapPin[],
  width: number,
  maxLabels: number,
  widthOf: (words: string) => number,
) {
  const height = (width * TALL) / 360;
  const { floor, cap } = width < NARROW ? NARROW_RADII : RADII;
  const largest = pins.reduce((most, pin) => Math.max(most, amount(pin)), 0);
  const placed = pins.filter(onMap).map((pin) => {
    const x = ((pin.longitude + 180) / 360) * width;
    const y = ((TOP - pin.latitude) / TALL) * height;
    const r = largest === 0 ? floor : Math.max(floor, cap * Math.sqrt(amount(pin) / largest));
    return { pin, x, y, r };
  });
  // Largest first: it chooses its label first, and is drawn under the smaller ones.
  const bySize = placed.toSorted((a, b) => amount(b.pin) - amount(a.pin));
  const taken: Box[] = placed.map(({ x, y, r }) => ({
    left: x - r,
    right: x + r,
    top: y - r,
    bottom: y + r,
  }));
  const labels = new Map<string, { readonly x: number; readonly anchor: 'start' | 'end' }>();
  for (const { pin, x, y, r } of bySize) {
    if (labels.size >= maxLabels) {
      break;
    }

    const long = widthOf(wordsOf(pin));
    for (const anchor of ['start', 'end'] as const) {
      const from = anchor === 'start' ? x + r + GAP : x - r - GAP - long;
      const box = { left: from, right: from + long, top: y - HALF_LINE, bottom: y + HALF_LINE };
      if (
        box.left >= 0 &&
        box.right <= width &&
        box.top >= 0 &&
        box.bottom <= height &&
        !taken.some((other) => meet(box, other))
      ) {
        taken.push(box);
        labels.set(pin.id, { x: anchor === 'start' ? box.left : box.right, anchor });
        break;
      }
    }
  }

  // A pin that is not on the map is still reached and read: at the edge nearest to it.
  const within = (at: number, end: number) => (at > 0 ? Math.min(at, end) : 0);
  const offMap = pins
    .filter((pin) => !onMap(pin))
    .map((pin) => ({
      pin,
      x: within(((pin.longitude + 180) / 360) * width, width),
      y: within(((TOP - pin.latitude) / TALL) * height, height),
      r: floor,
    }));

  return { placed, bySize, offMap, labels };
}

type Widths = ReadonlyMap<string, number>;

const NO_WIDTHS: Widths = new Map();

/** The length of each label as drawn, by its words; `known` itself when nothing differs, and where nothing is laid out. */
function measured(picture: SVGSVGElement | null, known: Widths): Widths {
  const next = new Map<string, number>();
  let changed = false;
  for (const text of picture?.querySelectorAll('text') ?? []) {
    const long = text.getComputedTextLength?.() ?? 0;
    if (long > 0) {
      const words = text.textContent ?? '';
      next.set(words, long);
      changed ||= known.get(words) !== long;
    }
  }

  return changed ? next : known;
}

/**
 * Places on a map of the world (the mock's `E.map`): land as a quiet grid of dots, a filled circle for each pin, its radius by the square root of its value, and a label on
 * the largest pins where one fits without meeting another label or pin. As wide as its container, at one aspect; labels stay 12 px at every width. Each pin's tip says
 * what it is. The pins are a group named by `label`, one Tab stop with the arrows between them, the largest first; each is read, and on keyboard focus shown, as its words. Props are closed: no `className`, no `style`;
 * `data-*` passes through.
 * @category Charts & metrics
 * @icon globe
 */
export function WorldMap({ label, pins, maxLabels = 6, ...rest }: WorldMapProps) {
  const root = useRef<HTMLDivElement>(null);
  const texts = useRef<SVGSVGElement>(null);
  // Sized in the labels' own font size: a change of the text size renders the part again, which measures the labels anew.
  const probe = useRef<HTMLSpanElement>(null);
  const size = useWidth(probe, 0);
  const width = useWidth(root, 640);
  const [widths, setWidths] = useState(NO_WIDTHS);
  const [fonts, fontsLoaded] = useReducer((count: number) => count + 1, 0);

  useEffect(() => {
    document.fonts?.addEventListener('loadingdone', fontsLoaded);
    return () => {
      document.fonts?.removeEventListener('loadingdone', fontsLoaded);
    };
  }, []);

  // The labels are all in the picture, shown or not, so that their lengths are read from the font that draws them.
  useLayoutEffect(() => {
    setWidths((known) => measured(texts.current, known));
  }, [pins, size, fonts]);

  const { placed, bySize, offMap, labels } = place(
    pins,
    width,
    maxLabels,
    (words) => widths.get(words) ?? words.length * CHARACTER,
  );

  return (
    <div {...dataAttributes(rest)} ref={root} className={styles.root} data-ov-part="world-map">
      <span ref={probe} className={styles.probe} aria-hidden="true" />
      {/* Places are measured from the left, so it is drawn left to right in every language. */}
      <div
        className={styles.picture}
        dir="ltr"
        role={pins.length === 0 ? 'img' : undefined}
        aria-label={pins.length === 0 ? label : undefined}
        data-ov-part="world-map-picture"
      >
        <svg className={styles.layer} viewBox={`0 0 360 ${String(TALL)}`} aria-hidden="true">
          <path className={styles.land} d={landPath()} data-ov-part="land" />
        </svg>
        <svg ref={texts} className={styles.layer} aria-hidden="true">
          {bySize.map(({ pin, x, y, r }) => (
            <circle
              key={pin.id}
              className={styles.pin}
              cx={x}
              cy={y}
              r={r}
              data-ov-part="pin"
              data-ov-pin={pin.id}
              data-ov-tone={pin.tone ?? 'blue'}
            />
          ))}
          {placed.map(({ pin, y }) => {
            const at = labels.get(pin.id);
            return (
              <text
                key={pin.id}
                className={styles.label}
                x={at?.x ?? 0}
                y={y + BASELINE}
                textAnchor={at?.anchor ?? 'start'}
                visibility={at === undefined ? 'hidden' : undefined}
                data-ov-part="pin-label"
                data-ov-pin={pin.id}
              >
                {pin.label}
                {pin.valueText === undefined || pin.valueText === '' ? null : (
                  <tspan className={styles.value}> {pin.valueText}</tspan>
                )}
              </text>
            );
          })}
        </svg>
        {pins.length === 0 ? null : (
          // Over each pin its words, for the pointer's tip, the keyboard and assistive technology alike: one Tab stop, the largest first.
          <RovingGroup label={label}>
            {[...bySize, ...offMap].map(({ pin, x, y, r }) => (
              <span
                key={pin.id}
                {...dataAttributes(tip(wordsOf(pin)))}
                className={styles.spot}
                style={{ '--_x': `${x}px`, '--_y': `${y}px`, '--_size': `${2 * r}px` }}
                role="img"
                aria-label={wordsOf(pin)}
                data-roving-item=""
                data-ov-tip-target=""
                data-ov-part="pin-spot"
                data-ov-pin={pin.id}
              />
            ))}
          </RovingGroup>
        )}
      </div>
    </div>
  );
}
