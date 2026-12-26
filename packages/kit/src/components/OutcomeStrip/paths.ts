import type { ChipTone } from '../Chip';

export type OutcomeItem = {
  /** The state of the sample. */
  readonly tone: ChipTone;
  /** What the sample is, with its state and figure in words ("Run 41: passed, 3 min"): its tip. Colour never says it alone. */
  readonly label: string;
  /** The height of the bar, from 0 to the strip's `max`. Absent or not a number: it was not recorded, a hollow bar. */
  readonly value?: number | undefined;
  /** A ring above the bar. Say what it means in `label`. */
  readonly ring?: true | undefined;
};

/** A slot is 4 px of bar and 1 px of air; the ring has the top 4 px, a gap of 1, and the bars 11. */
export const PITCH = 5;
export const HEIGHT = 16;
const FOOT = HEIGHT;
const TALL = 11;
const TOP = FOOT - TALL;

export type StripPaths = {
  /** One path for each tone that is used: bars, the baseline of a zero, and the hollow bar of a value not recorded (even-odd). */
  readonly tones: ReadonlyArray<readonly [ChipTone, string]>;
  /** The rings (even-odd). */
  readonly rings: string;
  /** The slots with no sample: a dot in the middle, unlike a zero on the baseline. */
  readonly empty: string;
};

/** The paths of a strip of `slots`, the newest sample in the last one. Older samples than there are slots are not drawn. */
export function stripPaths(items: readonly OutcomeItem[], slots: number, max: number): StripPaths {
  const shown = slots > 0 ? items.slice(-slots) : [];
  const lead = slots - shown.length;
  const tones = new Map<ChipTone, string>();
  let rings = '';
  let empty = '';
  for (let slot = 0; slot < lead; slot += 1) {
    empty += `M${String(slot * PITCH + 1)} ${String(TOP + 4)}h2v2h-2z`;
  }

  shown.forEach((item, index) => {
    const x = (lead + index) * PITCH;
    const value = item.value;
    let path: string;
    if (value === undefined || Number.isNaN(value)) {
      path = `M${String(x)} ${String(TOP)}h4v${String(TALL)}h-4zM${String(x + 1)} ${String(TOP + 1)}h2v${String(TALL - 2)}h-2z`;
    } else {
      // A zero is a line of 1 px on the baseline; the smallest amount above it is 3 px, so the two are told apart.
      const full = Number.isFinite(max) && max > 0 ? max : 1;
      const share = Math.min(1, Math.max(0, value / full));
      const height = share === 0 ? 1 : Math.max(3, Math.round(share * TALL));
      path = `M${String(x)} ${String(FOOT)}h4v${String(-height)}h-4z`;
    }

    tones.set(item.tone, (tones.get(item.tone) ?? '') + path);
    if (item.ring) {
      rings += `M${String(x)} 2a2 2 0 1 0 4 0a2 2 0 1 0 -4 0zM${String(x + 1)} 2a1 1 0 1 0 2 0a1 1 0 1 0 -2 0z`;
    }
  });

  return { tones: [...tones], rings, empty };
}
