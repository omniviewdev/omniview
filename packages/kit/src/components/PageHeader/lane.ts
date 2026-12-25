/**
 * How the command lane sits with the title (design 12 PH2, shell-page-kit.css): a lane of three controls or fewer stays on the title row
 * until the page is 520 px wide (`short`); a longer lane drops under the identity line below 800 px of page width (`default`), unless
 * lane and title fit one row of the narrowest window the product is used in, a 1030 px window and its 707 px page (`beside`): then it
 * stays until 700 px.
 */
export type LaneMode = 'short' | 'beside' | 'default';

type LaneInput = {
  /** The labels of the labelled commands: the primary, the secondaries that are drawn, the danger one. */
  readonly labels: readonly string[];
  /** How many of those commands draw a chevron after their label, because they open a menu of targets. */
  readonly chevrons: number;
  /** How many icon-only controls follow them: the utility and the overflow trigger. */
  readonly icons: number;
  /** The characters of the title, its secondary run and the space before it included. */
  readonly titleLength: number;
  readonly hasTile: boolean;
  /** A layout switch stands first in the lane. */
  readonly layout?: boolean | undefined;
};

/** The widest row, in px, that lane, title and tile share when the lane stays beside the title (the mock measured it on a 1030 px window). */
const BESIDE_LIMIT = 700;

/** A layout switch of two layouts, each a glyph and a word, with the words drawn. */
const LAYOUT_WIDTH = 176;

/** What a chevron adds to its command: the 12 px glyph and the 4 px between it and the label (the mock draws no such command; this is the kit's own). */
const CHEVRON_WIDTH = 16;

/**
 * The mock's own measure, kept as it is (shell-page-kit.js): a labelled command is 43 px and 7.5 px a character, an icon command 28 px,
 * the controls 8 px apart, the title 10 px a character after a 32 px tile and its gap, and 12 px of air. A chevron adds its own width.
 */
export function laneMode({ labels, chevrons, icons, titleLength, hasTile, layout }: LaneInput): LaneMode {
  const controls = labels.length + icons + (layout === true ? 2 : 0);
  if (controls <= 3) {
    return 'short';
  }

  const lane = labels.reduce((sum, label) => sum + 43 + 7.5 * label.length, 0) + CHEVRON_WIDTH * chevrons + 28 * icons + (layout === true ? LAYOUT_WIDTH : 0) + 8 * Math.max(0, controls - 1);
  return lane + 10 * titleLength + (hasTile ? 32 : 0) + 12 <= BESIDE_LIMIT ? 'beside' : 'default';
}
