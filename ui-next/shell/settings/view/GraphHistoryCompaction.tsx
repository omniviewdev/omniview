import { Button, Notice, Stack, Text } from '@omniviewdev/kit';
import { GraphHistoryClient } from '@omniviewdev/runtime/api';
import { useContext, useState } from 'react';
import { SettingsWindowShown } from '../context';
import { compactionWords, hostCompactionCost, useCompactionCost, type CompactionCostSource } from './compactionCost';

// The one thing about the recorded history that is done when a person asks: giving the room that deleted history left back to the disk. The host deletes old history by itself, a little at a time; compacting rewrites the
// files, holds recording off while it runs and needs free disk of up to twice the size of the history's file, so it is a button and nothing the host decides. The section says what it needs from the host's own figures
// (the size of the file and the free space of the disk), and warns when the disk has less free than that: compacting stops, and leaves the history as it was, when it runs out of room.

type Level = 'h3' | 'h4';
type Phase = 'idle' | 'running' | 'done' | 'failed';

export type GraphHistoryCompactionProps = {
  readonly level: Level;
  /** Compacts the history. Absent: the host's. */
  readonly compact?: (() => Promise<void>) | undefined;
  /** Reads what compacting asks of the disk. Absent: the host's. */
  readonly cost?: CompactionCostSource | undefined;
};

const hostCompact = async (): Promise<void> => GraphHistoryClient.Compact();

export function GraphHistoryCompaction({ level, compact = hostCompact, cost = hostCompactionCost }: GraphHistoryCompactionProps) {
  const shown = useContext(SettingsWindowShown);
  return shown ? <Section level={level} compact={compact} cost={cost} /> : null;
}

function Section({ level, compact, cost }: Required<GraphHistoryCompactionProps>) {
  const [phase, setPhase] = useState<Phase>('idle');
  const [compactions, setCompactions] = useState(0);
  const words = compactionWords(useCompactionCost(cost, compactions));

  const run = (): void => {
    setPhase('running');
    compact().then(
      () => {
        setPhase('done');
        setCompactions((n) => n + 1);
      },
      () => {
        setPhase('failed');
      },
    );
  };

  return (
    <Stack gap={8}>
      <Text as={level} variant="title">Free disk space</Text>
      <Text as="p" variant="caption" tone="muted">
        The host deletes history past the days it is kept, and past the size limit, a little at a time. The room that leaves is reused by what is recorded next. Compacting gives it back to the disk: recording
        pauses while it runs.
      </Text>
      <Text as="p">{words.needs}</Text>
      {words.warning === undefined ? null : <Notice tone="warning" live="status">{words.warning}</Notice>}
      <div>
        <Button onClick={run} busy={phase === 'running'} disabledReason={phase === 'running' ? 'The history is being compacted.' : undefined}>Compact history</Button>
      </div>
      {phase === 'done' ? <Text as="p" tone="muted">The history was compacted.</Text> : null}
      {phase === 'failed' ? <Notice tone="error" live="alert">The history could not be compacted. It is as it was.</Notice> : null}
    </Stack>
  );
}
