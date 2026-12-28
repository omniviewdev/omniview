import { EmptyBody } from '@omniviewdev/kit';
import { useMemo, useState, useSyncExternalStore } from 'react';
import type { HostPageProps } from '../../../plugins/host/hostPages';
import { OPERATIONS_WORDS } from '../../panel/operations/tool';
import { OperationsBody } from '../../panel/operations/OperationsBody';
import type { DrawFinding, Operation, Operations } from '../../panel/operations/types';
import type { FindingRef } from '../../panel/problems/types';
import type { OpenSubject } from '../../panel/subject';
import { usePageLocation } from '../../tabs/drawn';
import { runOfBatch } from '../run/model';
import { RunView } from '../run/RunView';
import { hasEnded, StopQuestion } from '../run/StopQuestion';
import { useRun } from '../run/useRun';
import { useRunCommands } from '../run/useRunCommands';
import { useSeen } from '../useSeen';
import styles from './OperationsPage.module.css';
import { runOf } from './route';

function RunPage({
  id,
  operations,
  open,
  finding,
}: {
  readonly id: string;
  readonly operations: Operations;
  readonly open: OpenSubject;
  readonly finding: DrawFinding;
}) {
  const [opened, setOpened] = useState<FindingRef | null>(null);
  const { rows, messages } = useSyncExternalStore(operations.subscribe, operations.getSnapshot);
  const [stopping, setStopping] = useState<Operation>();
  const commands = useRunCommands(operations, open, setStopping, setOpened);
  const row = [...rows, ...messages].find((one) => one.id === id);
  const [page, setPage] = useState<HTMLDivElement | null>(null);
  useSeen(operations, page);
  const told = useRun(operations, row);
  const run = useMemo(
    () => told ?? (row === undefined ? undefined : runOfBatch(row, rows)),
    [told, row, rows],
  );
  if (row === undefined) {
    return <EmptyBody title={`No such ${OPERATIONS_WORDS.one}`} />;
  }

  return (
    <div ref={setPage} className={styles.page}>
      <RunView row={row} run={run} commands={commands} />
      {stopping === undefined ? null : (
        <StopQuestion
          row={stopping}
          ended={hasEnded(stopping, rows)}
          operations={operations}
          onClose={() => {
            setStopping(undefined);
          }}
        />
      )}
      {opened === null
        ? null
        : finding(opened, () => {
            setOpened(null);
          })}
    </div>
  );
}

export default function OperationsPage({ tabs, tabId, runs }: HostPageProps) {
  const route = usePageLocation(tabs, tabId)?.route;
  const id = route === undefined || route.kind !== undefined ? undefined : runOf(route);
  if (runs === undefined) {
    return null;
  }

  return id === undefined ? (
    <OperationsBody
      operations={runs.model}
      open={runs.open}
      finding={runs.finding}
      leftOpen={runs.leftOpen}
    />
  ) : (
    <RunPage key={id} id={id} operations={runs.model} open={runs.open} finding={runs.finding} />
  );
}
