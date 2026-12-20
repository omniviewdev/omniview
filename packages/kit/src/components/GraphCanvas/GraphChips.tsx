import { memo, type ReactElement } from 'react';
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

/** These are static labels. The graph owns the one focus stop and reads all facts, not just those that fit. */
function Row({ chips }: { readonly chips: readonly GraphChip[] }) {
  const shown = Math.min(LIMIT, chips.length);
  const values: ReactElement[] = [];
  for (let i = 0; i < shown; i += 1) {
    const chip = chips.at(i)!;
    values.push(
      <Chip key={chip.id} size="small" icon={chip.icon} tone={chip.tone} tip={chipLabel(chip)} data-ov-part="chip" data-ov-chip={chip.id}>
        {cardText(chip.text)}
      </Chip>,
    );
  }

  const more = chips.length - shown;
  return (
    <span className={styles.row} data-ov-part="chips" aria-hidden="true">
      <span className={styles.values}>{values}</span>
      {more > 0 ? (
        <span className={styles.more} data-ov-part="chips-more" {...dataAttributes(tip(moreChipsLabel(more)))}>{`+${String(more)}`}</span>
      ) : null}
    </span>
  );
}

export const GraphChips = memo(Row);
