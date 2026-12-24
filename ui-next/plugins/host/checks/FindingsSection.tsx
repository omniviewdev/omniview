import { Button, DataTable, IconButton, Notice, SectionCard, type DataTableColumn } from '@omniviewdev/kit';
import { useState, useSyncExternalStore } from 'react';
import { ConditionCell } from '../../../shell/panel/problems/ConditionCell';
import type { Condition } from '../../../shell/panel/problems/types';
import { DETAILS_ICON, detailsLabel, RETRY_LABEL } from '../../../shell/panel/problems/words';
import { FindingDetail } from './FindingDetail';
import type { FindingsSlotProps } from './FindingsSlot';
import { SECTION_ID, TITLE } from './section';
import { createSubjectFindings } from './subject';
import { notCheckedWords } from './words';

// The findings of the object a detail page shows, each as the Problems tool draws it, with the way to its sheet. Where the object's type is not covered it says why, so that no findings is never read as nothing wrong;
// where it is covered and nothing is open it draws nothing. The sheet stays while its finding leaves the list.

const keyOf = (row: Condition): string => row.key;

/** A row's commands stand in the last column: what mends a finding goes there too. */
function columnsOf(details: (row: Condition) => void): ReadonlyArray<DataTableColumn<Condition>> {
  return [
    { id: 'condition', header: 'Finding', fit: 'id', lead: 20, cell: (row) => <ConditionCell condition={row} />, text: (row) => row.label },
    {
      id: 'commands',
      header: 'Actions',
      hideHeader: true,
      fit: 'fixed',
      width: 48,
      cell: (row) => (
        <IconButton icon={DETAILS_ICON} label={detailsLabel(row)} variant="ghost" size="row" onClick={(event) => {
          // A press does not focus a button in every engine, and the sheet gives the focus back to what had it.
          event.currentTarget.focus({ preventScroll: true });
          details(row);
        }} />
      ),
    },
  ];
}

export default function FindingsSection({ host, subject, open }: FindingsSlotProps) {
  // The slot draws another section for another object.
  const [view] = useState(() => createSubjectFindings(host, subject));
  const { rows, gap, failed } = useSyncExternalStore(view.subscribe, view.getSnapshot);
  const [opened, setOpened] = useState<Condition | null>(null);
  const [columns] = useState(() => columnsOf(setOpened));

  return (
    <>
      {rows.length === 0 && gap === undefined && !failed ? null : (
        <SectionCard title={TITLE} count={rows.length === 0 ? undefined : rows.length} data-detail-section={SECTION_ID}>
          {failed ? <Notice tone="error" live="alert" actions={<Button size="compact" onClick={view.retry}>{RETRY_LABEL}</Button>}>Couldn&apos;t read the findings of this object</Notice> : null}
          {gap === undefined ? null : <Notice tone="warning" live="status">{notCheckedWords(gap)}</Notice>}
          {rows.length === 0 ? null : <DataTable<Condition> label={TITLE} rows={rows} getRowKey={keyOf} columns={columns} lines={1} onRowActivate={setOpened} />}
        </SectionCard>
      )}
      {opened?.finding === undefined ? null : (
        <FindingDetail key={opened.key} host={host} row={opened} finding={opened.finding} open={open} close={() => {
          setOpened(null);
        }} />
      )}
    </>
  );
}
