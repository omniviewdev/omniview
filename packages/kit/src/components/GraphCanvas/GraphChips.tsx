import { memo } from 'react';
import { dataAttributes } from '../../shared/dataAttributes';
import { Chip } from '../Chip';
import { tip } from '../TooltipHost';
import styles from './GraphChips.module.css';
import type { GraphChip } from './types';
import { chipLabel, moreChipsLabel } from './words';

const LIMIT = 3;
const CHARACTERS = 14;
const graphemes = new Intl.Segmenter(undefined, { granularity: 'grapheme' });

/** The ellipsis counts toward the limit. Stop at the last visible cluster, even for a very long value. */
function cardText(text: string): string {
  if (text.length <= CHARACTERS) {
    return text;
  }

  let seen = 0;
  for (const { index, segment } of graphemes.segment(text)) {
    seen += 1;
    if (seen === CHARACTERS) {
      return index + segment.length === text.length ? text : `${text.slice(0, index)}…`;
    }
  }

  return text;
}

// The line is worked out from the characters, as the layout of the drawing is: nothing here measures the DOM, so the same chips are drawn the same in every browser, font and test. What a character takes is the kit's face
// (Int UI Inter, 12 px, tabular figures) as Chromium and WebKit drew it, rounded up for the class it is in, so that a text is never taken for shorter than it is. A chip that the estimate lets through and that is still a
// little too wide gives way at its end (`GraphChips.module.css`); every chip before it stays whole.
const NARROW = /[ !',.:;|ijlI/()[\]{}frt"\\·]/u;
const WIDE = /[@%MWmw…]/u;
/** A chip's edge (1 unit) and padding (2) on both sides. */
const CHIP_EDGE = 6;
/** A glyph of 12 units and the gap that follows it. */
const CHIP_GLYPH = 16;
/** Between the chips, and before the count. */
const GAP = 2;
/** What a character of the count ("+3", semibold) takes. */
const COUNT_ADVANCE = 8.5;

function advance(character: string): number {
  if (character >= '0' && character <= '9') {
    return 8;
  }

  if (NARROW.test(character)) {
    return 4.5;
  }

  if (WIDE.test(character)) {
    return 11.5;
  }

  if (character >= 'A' && character <= 'Z') {
    return 8.5;
  }

  // The face holds Latin up to U+017F: a character beyond it comes from another face, and is taken for a full-width one.
  return character.charCodeAt(0) > 0x17f ? 12.5 : 7;
}

/** A chip as the line would draw it: the text it is cut to and the room that takes. */
type Candidate = { readonly chip: GraphChip; readonly text: string; readonly width: number };

function candidateOf(chip: GraphChip): Candidate {
  const text = cardText(chip.text);
  let width = CHIP_EDGE + (chip.icon === undefined ? 0 : CHIP_GLYPH);
  for (const character of text) {
    width += advance(character);
  }

  return { chip, text, width: Math.ceil(width) };
}

/**
 * How many of the candidates the line has room for, with the count of the `rest` (every chip the card holds, whether a candidate or not) after them. They are taken in their order and never skipped for a later one that is
 * shorter; the first is always drawn, whole whatever the room, since a card with facts says at least one of them.
 */
function roomFor(candidates: readonly Candidate[], total: number, room: number): number {
  for (let count = candidates.length; count > 1; count -= 1) {
    const rest = total - count;
    const used = candidates
      .slice(0, count)
      .reduce((sum, { width }) => sum + width, (count - 1) * GAP);
    if (used + (rest > 0 ? GAP + (String(rest).length + 1) * COUNT_ADVANCE : 0) <= room) {
      return count;
    }
  }

  return 1;
}

/** These are static labels. The graph owns the one focus stop and reads all facts, not just those that fit. */
function Row({ chips, room }: { readonly chips: readonly GraphChip[]; readonly room: number }) {
  const candidates = chips.slice(0, LIMIT).map(candidateOf);
  const shown = roomFor(candidates, chips.length, room);
  const more = chips.length - shown;
  return (
    <span className={styles.row} data-ov-part="chips" aria-hidden="true">
      <span className={styles.values}>
        {candidates.slice(0, shown).map(({ chip, text }) => (
          <Chip
            key={chip.id}
            size="small"
            icon={chip.icon}
            tone={chip.tone ?? 'neutral'}
            tip={chipLabel(chip)}
            data-ov-part="chip"
            data-ov-chip={chip.id}
          >
            {text}
          </Chip>
        ))}
      </span>
      {more > 0 ? (
        <span
          className={styles.more}
          data-ov-part="chips-more"
          {...dataAttributes(tip(moreChipsLabel(more)))}
        >{`+${String(more)}`}</span>
      ) : null}
    </span>
  );
}

/**
 * The third line of a card: the chips it has `room` for, in order and whole (each cut at fourteen characters, the whole text in its tip), and "+N" for the others. `room` is the width of the line, in the units of the drawing.
 */
export const GraphChips = memo(Row);
