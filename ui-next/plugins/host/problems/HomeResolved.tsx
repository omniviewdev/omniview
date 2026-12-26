import { Button, ListRows, SectionCard, Status, tip } from '@omniviewdev/kit';
import { useSyncExternalStore } from 'react';
import type { HomeProblems } from '../homePage';
import { ROLE_OF } from '../../../shell/panel/problems/words';
import styles from './HomeResolved.module.css';
import { resolvedOf } from './resolved';

// Home's section of what resolved, loaded when there is something to say. With times a connection was not read it says so, and with those alone it says only them: it never says that all is well.

/** The most rows of what resolved that Home lists; the rest are in Problems. */
const ROWS = 5;

export default function HomeResolved({ problems: { host: problems, open, showProblems } }: { readonly problems: HomeProblems }) {
  const list = resolvedOf(problems);
  const showAll = (): void => {
    list.showAll();
    showProblems();
  };

  const { rows, total, gaps, since, unseen } = useSyncExternalStore(list.subscribe, list.getSnapshot);
  if (total === 0 && gaps.length === 0) {
    return null;
  }

  return (
    <section aria-label="Resolved">
      <SectionCard
        title="Resolved"
        count={total === 0 ? undefined : total}
        meta={`since ${since}`}
        actions={(
          <>
            {unseen === '' ? null : <Button size="compact" variant="ghost" {...tip(gaps.map((gap) => `${gap.connection}: ${gap.unseen}`).join(', '))} onClick={showAll}>{unseen}</Button>}
            {total === 0 ? null : <Button size="compact" variant="ghost" onClick={showAll}>Show all</Button>}
          </>
        )}
      >
        <ListRows
          label="Resolved problems"
          rows={rows.length > 0
            ? rows.slice(0, ROWS).map((row) => ({
              id: row.key,
              title: <span className={styles.gone}><Status role={ROLE_OF[row.severity]}>{row.label}</Status></span>,
              // How often is last in the line that is cut, so that the time is not.
              detail: [row.target ?? row.source.name, row.connection, row.times].filter((word, at, all) => word !== undefined && all.indexOf(word) === at).join(' \u00b7 '),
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
            }))
            : gaps.map((gap) => ({ id: gap.key, title: gap.connection, detail: gap.summary }))}
        />
      </SectionCard>
    </section>
  );
}
