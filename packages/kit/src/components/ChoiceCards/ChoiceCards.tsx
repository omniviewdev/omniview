import { useId, useState, type KeyboardEvent, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { isBrandMarkId } from '../BrandMark/marks';
import { Icon } from '../Icon';
import { KindTile, type KindTileProps } from '../KindTile';
import { PluginIcon } from '../PluginIcon';
import { tip } from '../TooltipHost';
import styles from './ChoiceCards.module.css';

/** What stands in a card's tile: a registered glyph in a hue, or the identity's own image (a path on the window's own origin) with the glyph that stands in for an image that cannot be drawn. */
export type ChoiceCardVisual = Pick<KindTileProps, 'icon' | 'tone'> & {
  /** A path on the window's own origin (the address the host serves a plugin's icon at), never a remote or data URL. Anything else, and an image that fails to load: the glyph. */
  readonly image?: string | undefined;
  /** The id of the brand the card is the product of (`BRAND_MARK_IDS`): its mark is drawn in place of the glyph when there is no image. */
  readonly brand?: string | undefined;
};

/** One card of the gallery. */
export type ChoiceCardOption = {
  /** What the group of cards holds when this card is chosen. It is also the card's key, so it is unique among all the cards. */
  readonly value: string;
  /** What the card is called: plain text (a card holds no markup). It is the card's accessible name. */
  readonly title: string;
  /** One line under the title, muted: what the choice is. A longer text is cut at the second line and is the tip while it is cut. */
  readonly description?: string | undefined;
  /** The card's tile: its glyph on a tint of its hue, or its own image. */
  readonly visual?: ChoiceCardVisual | undefined;
  /** A mark the caller draws (a brand mark), in the tile's 24 px place and in place of `visual`. Decoration: the title names the card. */
  readonly lead?: ReactNode;
  /** Why the card cannot be chosen. It stays in its group and the arrows reach it; it is `aria-disabled` and never chosen, and the reason is what its second line says, in place of the description, and its tooltip. An empty reason is no reason. */
  readonly disabledReason?: string | undefined;
};

/** A titled run of cards: a heading with a mark and a muted word beside it, then the cards. A group with no card draws nothing. */
export type ChoiceCardGroup = {
  /** Keys the group; stable and unique among the groups. */
  readonly id: string;
  /** The group's heading. Absent: the cards alone, where `label` or a field around them says what they are. */
  readonly title?: string | undefined;
  /** One muted word after the title ("6"). */
  readonly meta?: string | undefined;
  readonly visual?: Pick<KindTileProps, 'icon' | 'tone'> | undefined;
  readonly options: readonly ChoiceCardOption[];
};

/** What the gallery is given: the groups of cards, the one chosen and what to do when the choice changes or is gone on with. */
export type ChoiceCardsProps = {
  /** The accessible name of the group of cards: what is being chosen ("Kind of credential"). */
  readonly label: string;
  readonly groups: readonly ChoiceCardGroup[];
  /** The value of the card that is chosen, or an empty text for none. The caller owns it. */
  readonly value: string;
  /** Called with the value of the card the user chooses, by the pointer, by Space or Enter, or by moving to it with the arrows. Choosing the card that is already chosen does not call it. */
  readonly onValueChange: (value: string) => void;
  /** Called with the value of the card the user goes on with: Enter on it, or a double click. The card is chosen first, in the same press. */
  readonly onActivate?: ((value: string) => void) | undefined;
  /** `gallery`: cards with their tiles, for a choice that is the whole of a step. `form`: a field among others, cards of 160 px at the least with a plain glyph, the chosen one filled. Default `gallery`. */
  readonly layout?: 'gallery' | 'form' | undefined;
  /** The level of the groups' headings: 3 below a dialog's title, 4 below another section. The look is the same. Default 3. */
  readonly level?: 3 | 4 | undefined;
} & DataAttributes;

const HEADINGS = { 3: 'h3', 4: 'h4' } as const;

/**
 * A choice of one thing among many, drawn as cards in titled groups: each card is a tile, a title and one line, and the cards of a group fill its rows (columns of 220 px at the least that share the width). It is a
 * radiogroup of native buttons with the radio role, so it is ONE Tab stop (the chosen card, else the first that can be chosen), and it keeps a radiogroup's keys across all its groups: the arrows (and Home and End) move
 * the focus to the next or previous card, in the order of the page, and wrap, and moving to a card chooses it; Space (or a click) chooses; Enter chooses and goes on (`onActivate`, as a double click does). The chosen card
 * has a 2 px ring (in a form a fill) and a check mark, so the choice is never a colour alone. A card that cannot be chosen stays in its group, reachable by the arrows, `aria-disabled`, with its reason in place of its description; choosing it
 * does nothing. A card is named by its title and described by its line.
 *
 * It is for a gallery that is the whole of a step (a kind to make, a template to start from): the list of cards is the caller's, so a search is the caller's too (give the groups that match, and say so when none does).
 * With `layout="form"` it is a field: a few choices that each need a word of what they do (a routing policy), read at once and not opened. For a short choice among options that are only words use `SegmentedControl` or `Select`; for many options, or in a narrow lane, use `RichSelect`. Props are closed: no `className`, no `style`;
 * `data-*` passes through.
 * @category Pickers
 * @icon blocks
 */
export function ChoiceCards({
  label,
  groups,
  value,
  onValueChange,
  onActivate,
  layout = 'gallery',
  level = 3,
  ...rest
}: ChoiceCardsProps) {
  const base = useId();
  // The card the focus last was on is the Tab stop while the focus stays in the group; once it leaves, the chosen card is the stop again.
  const [focused, setFocused] = useState<string | null>(null);

  const shown = groups.filter((group) => group.options.length > 0);
  const cards = shown.flatMap((group) => group.options);
  // The reason a card cannot be chosen: an empty text is no reason.
  const reasons = cards.map((card) =>
    card.disabledReason === undefined || card.disabledReason.trim() === ''
      ? undefined
      : card.disabledReason,
  );
  const focusedAt = focused === null ? -1 : cards.findIndex((card) => card.value === focused);
  const chosenAt = cards.findIndex(
    (card, index) => card.value === value && reasons[index] === undefined,
  );
  // The Tab stop: the card the focus last was on, else the chosen one, else the first that can be chosen, else the first.
  const stop =
    focusedAt >= 0
      ? focusedAt
      : chosenAt >= 0
        ? chosenAt
        : Math.max(
            0,
            reasons.findIndex((reason) => reason === undefined),
          );
  if (cards.length === 0) {
    return null;
  }

  const choose = (at: number): void => {
    const card = cards[at];
    if (card !== undefined && reasons[at] === undefined && card.value !== value) {
      onValueChange(card.value);
    }
  };

  const activate = (at: number): void => {
    const card = cards[at];
    if (card !== undefined && reasons[at] === undefined) {
      choose(at);
      onActivate?.(card.value);
    }
  };

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>): void => {
    // A key that something else took, a composition, and a chord are not the group's.
    if (
      event.defaultPrevented ||
      event.nativeEvent.isComposing ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey ||
      event.shiftKey
    ) {
      return;
    }

    const { key } = event;
    if (
      key !== 'Enter' &&
      key !== 'ArrowLeft' &&
      key !== 'ArrowRight' &&
      key !== 'ArrowUp' &&
      key !== 'ArrowDown' &&
      key !== 'Home' &&
      key !== 'End'
    ) {
      return;
    }

    const radios = [...event.currentTarget.querySelectorAll<HTMLElement>('[role="radio"]')];
    const at = radios.indexOf(event.target as HTMLElement);
    if (at < 0) {
      return;
    }

    event.preventDefault();
    if (key === 'Enter') {
      activate(at);
      return;
    }

    const last = radios.length - 1;
    const to =
      key === 'Home'
        ? 0
        : key === 'End'
          ? last
          : key === 'ArrowLeft' || key === 'ArrowUp'
            ? (at + last) % radios.length
            : (at + 1) % radios.length;
    radios[to]?.focus();
    choose(to);
  };

  const Heading = HEADINGS[level];
  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      role="radiogroup"
      aria-label={label}
      data-ov-part="choice-cards"
      data-ov-layout={layout}
      onKeyDown={onKeyDown}
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget)) {
          setFocused(null);
        }
      }}
    >
      {shown.map((group, index) => {
        // The place of the group's first card among all the cards, in the order of the page.
        const first = shown
          .slice(0, index)
          .reduce((count, earlier) => count + earlier.options.length, 0);
        // A heading is named by its place and not by the caller's key for the group: a key may hold a space, which `aria-labelledby` reads as two names.
        const headingId = `${base}-g-${index}`;
        const titled = group.title !== undefined && group.title !== '';
        return (
          <div
            key={group.id}
            className={styles.group}
            role={titled ? 'group' : undefined}
            aria-labelledby={titled ? headingId : undefined}
            data-ov-part="group"
          >
            {titled ? (
              <div className={styles.head}>
                <Heading id={headingId} className={styles.heading}>
                  {group.visual === undefined ? null : (
                    <KindTile icon={group.visual.icon} tone={group.visual.tone} size={16} />
                  )}
                  {group.title}
                </Heading>
                {group.meta === undefined || group.meta === '' ? null : (
                  <span className={styles.meta}>{group.meta}</span>
                )}
              </div>
            ) : null}
            <div className={styles.grid}>
              {group.options.map((option, position) => {
                const at = first + position;
                const reason = reasons[at];
                const checked = option.value === value && reason === undefined;
                const line = reason ?? option.description;
                const hasLine = line !== undefined && line !== '';
                const titleId = `${base}-c-${at}-title`;
                const lineId = `${base}-c-${at}-line`;
                // The text of a card that cannot be chosen is no clipping trigger: the pointer on it must reach the card's own tip, which is its reason, whether the text is cut or not.
                const clip = reason === undefined ? '' : undefined;
                return (
                  <button
                    key={option.value}
                    {...dataAttributes(tip(reason))}
                    type="button"
                    role="radio"
                    className={styles.card}
                    aria-checked={checked}
                    aria-labelledby={titleId}
                    aria-describedby={hasLine ? lineId : undefined}
                    aria-disabled={reason === undefined ? undefined : 'true'}
                    tabIndex={at === stop ? 0 : -1}
                    data-ov-part="card"
                    onFocus={() => {
                      setFocused(option.value);
                    }}
                    onClick={() => {
                      choose(at);
                    }}
                    onDoubleClick={() => {
                      activate(at);
                    }}
                  >
                    <span className={styles.lead} data-ov-part="lead">
                      {option.lead ??
                        (option.visual === undefined ? null : layout === 'form' &&
                          option.visual.image === undefined &&
                          !isBrandMarkId(option.visual.brand) ? (
                          <Icon name={option.visual.icon} />
                        ) : (
                          <PluginIcon
                            src={option.visual.image}
                            fallback={option.visual.icon}
                            brand={option.visual.brand}
                            tone={reason === undefined ? option.visual.tone : 'neutral'}
                            size={layout === 'form' ? 16 : 24}
                            tint
                          />
                        ))}
                    </span>
                    <span id={titleId} className={styles.title} data-ov-clip={clip}>
                      {option.title}
                    </span>
                    {hasLine ? (
                      <span
                        id={lineId}
                        className={styles.line}
                        data-ov-part="line"
                        data-ov-clip={clip}
                      >
                        {line}
                      </span>
                    ) : null}
                    {checked ? <Icon name="check" size={16} data-ov-part="check" /> : null}
                  </button>
                );
              })}
            </div>
          </div>
        );
      })}
    </div>
  );
}
