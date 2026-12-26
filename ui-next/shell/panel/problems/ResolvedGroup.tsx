import { DataTable, Disclosure, Text, type DataTableColumn } from '@omniviewdev/kit';
import { useSyncExternalStore, type ReactElement, type MouseEvent } from 'react';
import styles from './Problems.module.css';
import type { Resolved, ResolvedCondition } from './types';
import { RESOLVED_LABEL } from './words';

type ResolvedGroupProps = {
  readonly resolved: Resolved;
  /** The columns of the open rows, which these rows are drawn with, and what a press on one does: the same. */
  readonly columns: ReadonlyArray<DataTableColumn<ResolvedCondition>>;
  /** Those while a row says which connection it is of. */
  readonly namedColumns: ReadonlyArray<DataTableColumn<ResolvedCondition>>;
  readonly onRowActivate: (row: ResolvedCondition, event: MouseEvent<HTMLElement>) => void;
};

const keyOf = (row: ResolvedCondition): string => row.key;

/** What resolved, under the open problems: closed at first; then the times each connection was not read, one line each. Nothing while there is neither. */
export function ResolvedGroup({ resolved, columns, namedColumns, onRowActivate }: ResolvedGroupProps): ReactElement | null {
  const { rows, total, gaps, open, since } = useSyncExternalStore(resolved.subscribe, resolved.getSnapshot);
  if (total === 0 && gaps.length === 0) {
    return null;
  }

  return (
    <div className={styles.resolved} data-shell-part="problemsResolved">
      <Disclosure title={RESOLVED_LABEL} count={total} meta={`since ${since}`} open={open} onOpenChange={resolved.setOpen}>
        {rows.length === 0 ? null : <DataTable<ResolvedCondition> label={RESOLVED_LABEL} rows={rows} getRowKey={keyOf} columns={rows.some((row) => row.connection !== undefined) ? namedColumns : columns} lines={1} rowsAreImmutable onRowActivate={onRowActivate} />}
        {gaps.map((gap) => (
          <Disclosure key={gap.key} level={4} title={gap.connection} meta={gap.summary}>
            {gap.spans.map((one) => (
              <Text key={one} as="p" variant="caption" tone="muted">
                {one}
              </Text>
            ))}
          </Disclosure>
        ))}
      </Disclosure>
    </div>
  );
}
