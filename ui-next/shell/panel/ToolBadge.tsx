import { Text } from '@omniviewdev/kit';
import { capped } from '../core/notices/summary';
import type { ToolBadge as Badge } from './badge';
import styles from './ToolBadge.module.css';

/** The words a tab is named by when it carries a badge: the visible label stays whole at its start (WCAG 2.5.3), and a count is the number's own words after it, with the whole number also where the tab draws `99+` (`Problems 100 problems, worst: error`), and a dot is a clause (`Operations, 1 unread failure`). */
export function tabName(label: string, badge: Badge | undefined): string {
  if (badge === undefined) {
    return label;
  }

  return badge.kind === 'count' ? `${label} ${badge.label}` : `${label}, ${badge.label}`;
}

/** Whether the badge says with a quiet dot that not all of it is known. */
export const isQuiet = (badge: Badge): boolean =>
  badge.kind === 'count' ? badge.quiet === true : badge.tone === 'quiet';

type ToolBadgeMarkProps = {
  readonly badge: Badge | undefined;
  /** The tool's badge can be a count: the room of one is there also while there is none. */
  readonly counts: boolean;
};

/** What a tool tab draws for its badge: a count after the label, in a room as wide as the widest it says (`99+`), or a dot on its corner, or both. The tab's name carries the words, and the whole number (`tabName`), so neither is read twice. */
export function ToolBadgeMark({ badge, counts }: ToolBadgeMarkProps) {
  const count = badge?.kind === 'count' ? badge : undefined;
  const dot = badge?.kind === 'dot' ? badge.tone : count?.quiet === true ? 'quiet' : undefined;
  return (
    <>
      {counts || count !== undefined ? (
        <span className={styles.room} data-shell-part="toolCount" aria-hidden="true">
          {count === undefined ? null : (
            <span
              className={styles.count}
              data-shell-part="toolBadge"
              data-kind="count"
              data-tone={count.tone}
            >
              <Text>{` ${capped(count.count)}`}</Text>
            </span>
          )}
        </span>
      ) : null}
      {dot === undefined ? null : (
        <span
          className={styles.dot}
          data-shell-part="toolBadge"
          data-kind="dot"
          data-tone={dot}
          aria-hidden="true"
        />
      )}
    </>
  );
}
