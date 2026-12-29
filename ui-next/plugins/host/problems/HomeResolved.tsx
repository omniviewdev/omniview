import { Button, ListRows, SectionCard, Status, tip } from '@omniviewdev/kit';
import { useSyncExternalStore } from 'react';
import type { HomeProblems } from '../../../shell/panel/problems/hostProblems';
import { ROLE_OF } from '../../../shell/panel/problems/words';
import styles from './HomeResolved.module.css';
import { resolvedOf } from './resolved';

// Home's section of what resolved, loaded when something did. It says beside it that not all was seen; times a connection was not read, alone, are said in Problems and not here.

/** The most rows of what resolved that Home lists, and the most connections its tip names; the rest are in Problems. */
const ROWS = 5;

export default function HomeResolved({
  problems: { host: problems, open, showProblems },
}: {
  readonly problems: HomeProblems;
}) {
  const list = resolvedOf(problems);
  const showAll = (): void => {
    list.showAll();
    showProblems();
  };

  const { rows, total, gaps, since, unseen } = useSyncExternalStore(
    list.subscribe,
    list.getSnapshot,
  );
  if (total === 0) {
    return null;
  }

  const named = gaps.slice(0, ROWS).map((gap) => `${gap.connection}: ${gap.unseen}`);
  if (gaps.length > ROWS) {
    named.push(`and ${String(gaps.length - ROWS)} more`);
  }

  return (
    <section aria-label="Resolved">
      <SectionCard
        title="Resolved"
        count={total}
        meta={`since ${since}`}
        actions={
          <>
            {unseen === '' ? null : (
              <Button size="compact" variant="ghost" {...tip(named.join(', '))} onClick={showAll}>
                {unseen}
              </Button>
            )}
            <Button size="compact" variant="ghost" onClick={showAll}>
              Show all
            </Button>
          </>
        }
      >
        <ListRows
          label="Resolved problems"
          rows={rows.slice(0, ROWS).map((row) => ({
            id: row.key,
            title: (
              <span className={styles.gone}>
                <Status role={ROLE_OF[row.severity]}>{row.label}</Status>
              </span>
            ),
            // How often is last in the line that is cut, so that the time is not.
            detail: [
              row.target ?? row.source.name,
              row.under === undefined ? undefined : `${String(row.under)} under it`,
              row.connection,
              row.times,
            ]
              .filter((word, at, all) => word !== undefined && all.indexOf(word) === at)
              .join(' \u00b7 '),
            meta: (
              <>
                <span className={styles.heard}>Resolved </span>
                {row.resolved}
              </>
            ),
            onActivate: () => {
              if (row.subject === undefined) {
                showAll();
              } else {
                open(row.subject, undefined);
              }
            },
          }))}
        />
      </SectionCard>
    </section>
  );
}
