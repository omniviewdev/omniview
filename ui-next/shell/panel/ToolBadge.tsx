import { Text } from '@omniviewdev/kit';
import type { ToolBadge as Badge } from './badge';
import styles from './ToolBadge.module.css';

/** The words a tab is named by when it carries a badge: the visible text stays whole inside the name (WCAG 2.5.3), so a count is the number's own words after it (`Problems 7 problems, worst: error`) and a dot is a clause (`Operations, 1 unread failure`). */
export function tabName(label: string, badge: Badge | undefined): string {
  if (badge === undefined) {
    return label;
  }

  return badge.kind === 'count' ? `${label} ${badge.label}` : `${label}, ${badge.label}`;
}

/** Whether the badge says with a quiet dot that not all of it is known. */
export const isQuiet = (badge: Badge): boolean =>
  badge.kind === 'count' ? badge.quiet === true : badge.tone === 'quiet';

/** What a tool tab draws for its badge: a count after the label, a dot on its corner, or a count with a quiet dot after it. The tab's name carries the words (`tabName`), so neither is read twice. */
export function ToolBadgeMark({ badge }: { readonly badge: Badge }) {
  if (badge.kind === 'count') {
    return (
      <>
        <span
          className={styles.count}
          data-shell-part="toolBadge"
          data-kind="count"
          data-tone={badge.tone}
          aria-hidden="true"
        >
          <Text>{` ${String(badge.count)}`}</Text>
        </span>
        {badge.quiet === true ? (
          <span
            className={styles.dot}
            data-shell-part="toolBadge"
            data-kind="dot"
            data-tone="quiet"
            aria-hidden="true"
          />
        ) : null}
      </>
    );
  }

  return (
    <span
      className={styles.dot}
      data-shell-part="toolBadge"
      data-kind="dot"
      data-tone={badge.tone}
      aria-hidden="true"
    />
  );
}
