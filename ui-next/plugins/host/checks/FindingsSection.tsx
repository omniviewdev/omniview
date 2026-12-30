import {
  Button,
  DataTable,
  IconButton,
  Line,
  Notice,
  SectionCard,
  Text,
  type DataTableColumn,
} from '@omniviewdev/kit';
import { useContext, useLayoutEffect, useRef, useState, useSyncExternalStore } from 'react';
import { CoveredChecks } from '../../../page/coveredChecks';
import { useSectionCome } from '../../../page/lateSections';
import { ConditionCell } from '../../../shell/panel/problems/ConditionCell';
import type { Condition } from '../../../shell/panel/problems/types';
import { DETAILS_ICON, detailsLabel, RETRY_LABEL } from '../../../shell/panel/problems/words';
import { FindingDetail } from './FindingDetail';
import type { FindingsSlotProps } from './FindingsSlot';
import { SECTION_ID, TITLE } from './section';
import { createSubjectFindings } from './subject';
import { notCheckedWords, OPEN_PROBLEMS, unjudgedWords } from '../../../shell/checks/words';

// The findings of the object a detail page shows, each as the Problems tool draws it, with the way to its sheet. Where the object's type is not covered it says why, so that no findings is never read as nothing wrong;
// where a check could not judge, one quiet line says so; where every check judged and nothing is open it draws nothing. The sheet stays while its finding leaves the list, and where what it was opened from is gone when it
// closes, the focus goes to the page.

const keyOf = (row: Condition): string => row.key;

/** A finding whose sheet is open, and what of the page takes the focus when what the sheet was opened from is gone. */
type Opened = { readonly row: Condition; readonly page: HTMLElement | null };

/** The page's region where it scrolls, else the window's page: above the section, which may be gone by then. */
const pageOf = (from: Element): HTMLElement | null =>
  from
    .closest(`[data-detail-section="${SECTION_ID}"]`)
    ?.parentElement?.closest<HTMLElement>(
      '[data-ov-scroll-region][tabindex], [data-shell-focus]',
    ) ?? null;

/** A row's commands stand in the last column: what mends a finding goes there too. */
function columnsOf(
  details: (row: Condition, from: Element) => void,
): ReadonlyArray<DataTableColumn<Condition>> {
  return [
    {
      id: 'condition',
      header: 'Finding',
      fit: 'id',
      lead: 20,
      cell: (row) => <ConditionCell condition={row} />,
      text: (row) => row.label,
    },
    {
      id: 'commands',
      header: 'Actions',
      hideHeader: true,
      fit: 'fixed',
      width: 48,
      cell: (row) => (
        <IconButton
          icon={DETAILS_ICON}
          label={detailsLabel(row)}
          variant="ghost"
          size="row"
          onClick={(event) => {
            // A press does not focus a button in every engine, and the sheet gives the focus back to what had it.
            event.currentTarget.focus({ preventScroll: true });
            details(row, event.currentTarget);
          }}
        />
      ),
    },
  ];
}

export default function FindingsSection({ host, subject, open, showProblems }: FindingsSlotProps) {
  // The slot draws another section for another object.
  const [view] = useState(() => createSubjectFindings(host, subject));
  const [before] = useState(view.getSnapshot);
  const snapshot = useSyncExternalStore(view.subscribe, view.getSnapshot);
  const { rows: held, gap, unjudged, failed } = snapshot;
  // Also a read that failed is an answer.
  useSectionCome(snapshot !== before);
  // What a section of the page already says is not told again here. A plugin speaks for its own checks only: an id begins with the one who ships the check.
  const covered = useContext(CoveredChecks);
  const rows =
    covered.size === 0
      ? held
      : held.filter(({ check }) => !(covered.has(check) && check.startsWith(`${subject.plugin}/`)));
  const [opened, setOpened] = useState<Opened | null>(null);
  const [details] = useState(() => (row: Condition, from: Element): void => {
    setOpened({ row, page: pageOf(from) });
  });
  const [columns] = useState(() => columnsOf(details));

  const closedOver = useRef<HTMLElement | null>(null);
  useLayoutEffect(() => {
    const page = closedOver.current;
    if (opened === null && page !== null) {
      closedOver.current = null;
      // After the sheet gave the focus back to what had it, where that is still there.
      queueMicrotask(() => {
        if (document.activeElement === null || document.activeElement === document.body) {
          page.focus({ preventScroll: true });
        }
      });
    }
  }, [opened]);

  return (
    <>
      {rows.length === 0 && gap === undefined && unjudged === 0 && !failed ? null : (
        <SectionCard
          title={TITLE}
          count={rows.length === 0 ? undefined : rows.length}
          data-detail-section={SECTION_ID}
        >
          {failed ? (
            <Notice
              tone="error"
              live="alert"
              actions={
                <Button size="compact" onClick={view.retry}>
                  {RETRY_LABEL}
                </Button>
              }
            >
              Couldn&apos;t read the findings of this object
            </Notice>
          ) : null}
          {gap === undefined ? null : (
            <Notice tone="warning" live="status">
              {notCheckedWords(gap)}
            </Notice>
          )}
          {unjudged === 0 ? null : (
            <Line as="div" gap={8}>
              <Text tone="muted">{unjudgedWords(unjudged)}</Text>
              <Button size="compact" variant="ghost" onClick={showProblems}>
                {OPEN_PROBLEMS}
              </Button>
            </Line>
          )}
          {rows.length === 0 ? null : (
            <DataTable<Condition>
              label={TITLE}
              rows={rows}
              getRowKey={keyOf}
              columns={columns}
              lines={1}
              onRowActivate={(row, event) => {
                details(row, event.target as Element);
              }}
            />
          )}
        </SectionCard>
      )}
      {opened?.row.finding === undefined ? null : (
        <FindingDetail
          key={opened.row.key}
          host={host}
          row={opened.row}
          finding={opened.row.finding}
          open={open}
          close={() => {
            closedOver.current = opened.page;
            setOpened(null);
          }}
        />
      )}
    </>
  );
}
