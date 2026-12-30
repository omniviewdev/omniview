import { Icon, tip } from '@omniviewdev/kit';
import { useId } from 'react';
import styles from './ChoiceCard.module.css';
import { GivesStrip, type Gives } from './GivesStrip';
import { SourceMark } from './SourceMark';

export type ChoiceCardProps = {
  /** The product ("Prometheus"). It names the card. */
  readonly title: string;
  /** Whose claim the product is: the plugin's own name, beside the title. */
  readonly note?: string | undefined;
  /** What it is, in two lines at most. */
  readonly description?: string | undefined;
  /** The icon's name, as `SourceMark` takes it. */
  readonly icon: string;
  readonly gives?: readonly Gives[] | undefined;
  /** Given, the card is one of a choice (put the cards in a `RovingGroup`): it says whether it is the one. Absent, it is a button that starts something. */
  readonly chosen?: boolean | undefined;
  /** Why it cannot be chosen: it stands in place of the description, and the card does nothing. */
  readonly disabledReason?: string | undefined;
  readonly onSelect: () => void;
};

/** One type of source as a card: its mark, what it is called and by whom, what it is and what it gives. */
export function ChoiceCard({
  title,
  note,
  description,
  icon,
  gives,
  chosen,
  disabledReason,
  onSelect,
}: ChoiceCardProps) {
  const id = useId();
  const reason =
    disabledReason === undefined || disabledReason.trim() === '' ? undefined : disabledReason;
  const line = reason ?? description;
  const hasNote = note !== undefined && note !== '';
  const hasLine = line !== undefined && line !== '';
  const hasGives = gives !== undefined && gives.length > 0;
  const described = [hasNote && `${id}-note`, hasLine && `${id}-line`, hasGives && `${id}-gives`]
    .filter(Boolean)
    .join(' ');
  // A card that cannot be chosen keeps its own tip, its reason, over the tips of the text that is cut.
  const clip = reason === undefined ? '' : undefined;
  return (
    <button
      {...(reason === undefined ? {} : tip(reason))}
      type="button"
      tabIndex={0}
      className={styles.root}
      aria-labelledby={`${id}-title`}
      aria-describedby={described === '' ? undefined : described}
      aria-pressed={chosen}
      aria-disabled={reason === undefined ? undefined : true}
      onClick={reason === undefined ? onSelect : undefined}
    >
      <SourceMark icon={icon} />
      <span className={styles.text}>
        <span id={`${id}-title`} className={styles.title} data-ov-clip={clip}>
          {title}
        </span>
        {/* A line of its own: the product's name is a claim, and no length of it may push away whose claim it is. */}
        {hasNote ? (
          <span id={`${id}-note`} className={styles.note} data-ov-clip={clip}>
            {note}
          </span>
        ) : null}
        {hasLine ? (
          <span id={`${id}-line`} className={styles.line} data-ov-clip={clip}>
            {line}
          </span>
        ) : null}
        {hasGives ? <GivesStrip id={`${id}-gives`} gives={gives} /> : null}
      </span>
      {chosen === true ? <Icon name="check" data-ov-part="check" /> : null}
    </button>
  );
}
