import { createContext, use, type ReactNode } from 'react';
import type { IdentityRef } from '../../shared/identityRef';
import { Avatar } from '../Avatar';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Count } from '../Count';
import { Icon, type IconName } from '../Icon';
import { MiddleEllipsis } from '../MiddleEllipsis';
import { tip as tipAttributes } from '../TooltipHost';
import styles from './Chip.module.css';

/**
 * The state a chip carries, by the roles of the design: its border, fill and text take the role. A tone is never the only cue: the text names the state. `neutral` is no state: a quiet edge on the inline fill, and the text
 * colour of the context (so a chip inside a link is the link's colour, and one in a muted line is muted).
 */
export type ChipTone = 'success' | 'warning' | 'error' | 'info' | 'muted' | 'neutral';

type ChipContent = {
  /** The chip's text. It names the chip: the name of a toggle, and what a Remove button removes. */
  readonly children: string;
  /** A number after the text, in the count box of the kit: a key and its value (`Failed 3`). Zero is a value. */
  readonly count?: number | undefined;
  readonly tone?: ChipTone | undefined;
} & DataAttributes;

/** What only a static chip can look like: a size, a glyph, a cut in the middle, and, with the code face and a tip, what a button chip may show too. A chip with a Remove button has none of them. */
type StaticLooks = {
  /** `small`: exactly one line of 12/16 text high (16 px), with the border inside the line, so a cell of a 24 px table row holds it and the row does not grow. Default: 18 px. */
  readonly size?: 'small' | undefined;
  /** A 12 px glyph from the registry before the text, in the icon role. */
  readonly icon?: IconName | undefined;
  /** The connection the chip names: its tile, in place of `icon`. */
  readonly identity?: IdentityRef | undefined;
  /** The text is an identifier or a path: the code face. */
  readonly mono?: boolean | undefined;
  /** Where a text that is longer than the room gives way: at its end (default), or in the middle, so its end stays whole (a generated name keeps the part that tells siblings apart). */
  readonly cut?: 'end' | 'middle' | undefined;
  /** With `cut="middle"`: how many trailing characters stay whole (`MiddleEllipsis`). Without it a third of the text stays, from 6 to 12 characters. */
  readonly tail?: number | undefined;
  /** What the chip is, in words: the tooltip of the chip and of its text. A tip repeats what the chip says and never carries a fact alone. */
  readonly tip?: string | undefined;
};

type NoLooks = {
  readonly size?: undefined;
  readonly icon?: undefined;
  readonly identity?: undefined;
  readonly mono?: undefined;
  readonly cut?: undefined;
  readonly tail?: undefined;
  readonly tip?: undefined;
};

/** What a chip that is a button may look like: its text in the code face (a token that stands for a clause of a statement), and a tip of its own that says what pressing it does. Nothing else of a static chip. */
type ActionLooks = Omit<NoLooks, 'mono' | 'tip'> & {
  /** The text is a token of code, not a word: the code face. */
  readonly mono?: boolean | undefined;
  /** What pressing the chip does, in a name: the tooltip of the chip. The text of the chip is what it is. */
  readonly tip?: string | undefined;
};

type StaticChip = ChipContent &
  StaticLooks & {
    readonly onClick?: undefined;
    readonly pressed?: undefined;
    readonly onRemove?: undefined;
  };
type ToggleChip = ChipContent &
  ActionLooks & {
    /** Makes the chip a native button (28 px). */
    readonly onClick: () => void;
    /** Makes it a toggle: `aria-pressed`, and the pressed fill over its tone. Without it the button is a plain action. */
    readonly pressed?: boolean | undefined;
    readonly onRemove?: undefined;
  };
type RemovableChip = ChipContent &
  NoLooks & {
    /**
     * Adds a 24 px Remove button inside the chip, named `Remove <text>`. The chip is not itself a button, so nothing interactive nests in a non-button. The chip is gone when the caller drops it, and
     * the focus goes with it: a caller whose Remove may hold the focus hands it on (the row of applied filters of a `DataView` does), or the document gets it.
     */
    readonly onRemove: () => void;
    readonly onClick?: undefined;
    readonly pressed?: undefined;
  };

/** A static chip, a toggle (a button, optionally pressed) or a removable chip: one mode at a time. */
export type ChipProps = StaticChip | ToggleChip | RemovableChip;

/** A mark before a static chip's text in place of `icon`, 12 px: an image, which no glyph name says. Kit-internal (not exported from the package). */
export const ChipLead = createContext<ReactNode>(undefined);

/**
 * A small label with an optional count and a tone: static text 18 px high (16 px with `size="small"`), a toggle button 28 px high, or a chip with a Remove
 * button. A static chip may carry a glyph before its text, show its text in the code face, and give way in the middle of its text instead of at its end. Props are closed: no `className`, no `style`; `data-*` passes through. It never
 * wraps, and its text gives way to the line with an ellipsis (the full text is the caller's to tip).
 * @category Chips & badges
 * @icon tag
 */
export function Chip({
  children,
  count,
  tone,
  size,
  icon,
  identity,
  mono,
  cut,
  tail,
  tip,
  onClick,
  pressed,
  onRemove,
  ...rest
}: ChipProps) {
  const lead = use(ChipLead);
  // A key and its value: a space separates the words from the box, in the text and not in the words, so that the chip reads "Failed 3" to assistive technology and the words keep their own box to be cut.
  const value =
    count === undefined ? null : (
      <>
        {' '}
        <Count value={count} />
      </>
    );

  if (onClick !== undefined) {
    return (
      <button
        {...dataAttributes(rest)}
        {...dataAttributes(tipAttributes(tip))}
        type="button"
        tabIndex={0}
        className={styles.root}
        data-ov-shape="action"
        data-ov-tone={tone}
        data-ov-mono={mono === true ? 'true' : undefined}
        aria-pressed={pressed}
        onClick={() => {
          onClick();
        }}
      >
        <span className={styles.label}>{children}</span>
        {value}
      </button>
    );
  }

  if (onRemove !== undefined) {
    return (
      <span
        {...dataAttributes(rest)}
        className={styles.root}
        data-ov-shape="removable"
        data-ov-tone={tone}
      >
        <span className={styles.label}>{children}</span>
        {value}
        <button
          type="button"
          tabIndex={0}
          className={styles.remove}
          aria-label={`Remove ${count === undefined ? children : `${children} ${count}`}`}
          onClick={() => {
            onRemove();
          }}
        >
          <Icon name="close" size={12} />
        </button>
      </span>
    );
  }

  const tipped = tipAttributes(tip);
  // The words are a flex item of their own, the box an ellipsis works on: cut in the middle, or at their end and shown whole while cut unless the chip has a tip of its own.
  return (
    <span
      {...dataAttributes(rest)}
      {...dataAttributes(tipped)}
      className={styles.root}
      data-ov-shape="static"
      data-ov-tone={tone}
      data-ov-size={size}
      data-ov-mono={mono === true ? 'true' : undefined}
    >
      {identity !== undefined ? (
        <Avatar identity={identity} size={size === 'small' ? 14 : 16} />
      ) : (
        (lead ?? (icon === undefined ? null : <Icon name={icon} size={12} />))
      )}
      {cut === 'middle' ? (
        <MiddleEllipsis {...dataAttributes(tipped)} tail={tail}>
          {children}
        </MiddleEllipsis>
      ) : (
        <span
          {...dataAttributes(tip === undefined ? { 'data-ov-clip': '' } : tipped)}
          className={styles.label}
        >
          {children}
        </span>
      )}
      {value}
    </span>
  );
}
