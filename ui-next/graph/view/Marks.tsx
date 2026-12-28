import { Badge, type BadgeProps } from '@omniviewdev/kit';
import styles from './Page.module.css';

// A row of marks: each a glyph or a count with a name for its tip, and no word of its own. The page says what it used to say in a sentence this way (docs/ui-next/AGENTS.md: a state is shown, and a tip is its name). `focusable` is for a mark that stands alone; a mark inside a row whose own name and tip say the same is not a Tab stop.

export function Marks({
  marks,
  focusable = true,
}: {
  readonly marks: readonly BadgeProps[];
  readonly focusable?: boolean;
}) {
  if (marks.length === 0) {
    return null;
  }

  return (
    <span className={styles.marks} data-graph-part="marks">
      {marks.map((mark) => (
        <Badge key={`${mark.icon ?? ''}:${mark.label}`} focusable={focusable} {...mark} />
      ))}
    </span>
  );
}
