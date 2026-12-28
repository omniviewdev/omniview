import { Icon, Text } from '@omniviewdev/kit';
import type { Conflict } from './keymapModel';
import styles from './KeymapPage.module.css';

const SHOWN = 3;

/**
 * What the tree cannot say on a row: some shortcuts answer the same key. It names up to three of the rows, and the rest as a link that shows only the conflicts.
 */
export function ConflictBanner({
  conflicts,
  nameOf,
  onReveal,
  onShowAll,
}: {
  readonly conflicts: readonly Conflict[];
  readonly nameOf: (id: string) => string;
  readonly onReveal: (id: string) => void;
  readonly onShowAll: () => void;
}) {
  if (conflicts.length === 0) {
    return null;
  }

  const ids = [...new Set(conflicts.flatMap((conflict) => conflict.rows))];
  const more = ids.length - SHOWN;
  return (
    <div className={styles.banner} role="status" data-keymap-part="conflicts">
      <span className={styles.bannerGlyph}>
        <Icon name="triangle-alert" />
      </span>
      <span className={styles.bannerText}>
        <Text>
          {ids.slice(0, SHOWN).map((id, index) => (
            <span key={id}>
              {index === 0 ? '' : ', '}
              <button
                type="button"
                tabIndex={0}
                className={styles.link}
                onClick={() => {
                  onReveal(id);
                }}
              >
                {nameOf(id)}
              </button>
            </span>
          ))}
          {more > 0 ? (
            <>
              {' and '}
              <button
                type="button"
                tabIndex={0}
                className={styles.link}
                onClick={onShowAll}
              >{`${String(more)} more`}</button>
            </>
          ) : null}
          {ids.length === 1 ? ' shares a shortcut.' : ' share shortcuts.'}
        </Text>
        <Text tone="muted"> Remove the shortcut from one of them, or give it another.</Text>
      </span>
    </div>
  );
}
