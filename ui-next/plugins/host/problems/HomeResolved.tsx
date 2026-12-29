import { Button, ListRows, SectionCard, Status, tip } from '@omniviewdev/kit';
import { useLayoutEffect, useSyncExternalStore } from 'react';
import { PlacementBoundary } from '../../../page/PlacementBoundary';
import type { HomeProblems } from '../../../shell/panel/problems/hostProblems';
import { ROLE_OF } from '../../../shell/panel/problems/words';
import styles from './HomeResolved.module.css';
import type { ResolvedSnapshot } from '../../../shell/panel/problems/types';
import { resolvedOf } from './resolved';

// Home's section of what resolved, loaded when something did. It says beside it that not all was seen; times a connection was not read, alone, are said in Problems and not here.

/** The most rows of what resolved that Home lists, and the most connections its tip names; the rest are in Problems. */
const ROWS = 5;

type HomeResolvedProps = {
  readonly problems: HomeProblems;
  /** Told whether the section is on the page: it is not until its list was read. */
  readonly onShown?: ((shown: boolean) => void) | undefined;
};

/** The section, which is not there while its list cannot be drawn: the next list is tried again. */
export default function HomeResolved(props: HomeResolvedProps) {
  const list = resolvedOf(props.problems.host);
  const found = useSyncExternalStore(list.subscribe, list.getSnapshot);
  return (
    <PlacementBoundary placement="Home's resolved" fallback={() => null} resetKey={found}>
      <ResolvedCard {...props} found={found} />
    </PlacementBoundary>
  );
}

function ResolvedCard({
  problems: { host: problems, open, showProblems },
  onShown,
  found: { rows, total, gaps, since, unseen },
}: HomeResolvedProps & { readonly found: ResolvedSnapshot }) {
  const list = resolvedOf(problems);
  const showAll = (): void => {
    list.showAll();
    showProblems();
  };

  const isShown = total > 0;
  useLayoutEffect(() => {
    onShown?.(isShown);
    return () => {
      onShown?.(false);
    };
  }, [onShown, isShown]);
  if (!isShown) {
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
