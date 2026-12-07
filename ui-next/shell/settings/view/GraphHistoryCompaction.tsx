import { Button, Notice, Stack, Text } from '@omniviewdev/kit';
import { GraphHistoryClient } from '@omniviewdev/runtime/api';
import { useContext, useState } from 'react';
import { SettingsWindowShown } from '../context';

// The one thing about the recorded history that is done when a person asks: giving the room that deleted history left back to the disk. The host deletes old history by itself, a little at a time; compacting rewrites the
// files, holds recording off while it runs and needs free disk of up to twice the size of the history, so it is a button and nothing the host decides.

type Level = 'h3' | 'h4';
type Phase = 'idle' | 'running' | 'done' | 'failed';

export type GraphHistoryCompactionProps = {
  readonly level: Level;
  /** Compacts the history. Absent: the host's. */
  readonly compact?: (() => Promise<void>) | undefined;
};

const hostCompact = async (): Promise<void> => GraphHistoryClient.Compact();

export function GraphHistoryCompaction({ level, compact = hostCompact }: GraphHistoryCompactionProps) {
  const shown = useContext(SettingsWindowShown);
  const [phase, setPhase] = useState<Phase>('idle');
  if (!shown) {
    return null;
  }

  const run = (): void => {
    setPhase('running');
    compact().then(
      () => {
        setPhase('done');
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
        pauses while it runs, and it needs free disk of up to twice the size of the history.
      </Text>
      <div>
        <Button onClick={run} busy={phase === 'running'} disabledReason={phase === 'running' ? 'The history is being compacted.' : undefined}>Compact history</Button>
      </div>
      {phase === 'done' ? <Text as="p" tone="muted">The history was compacted.</Text> : null}
      {phase === 'failed' ? <Notice tone="error" live="alert">The history could not be compacted. It is as it was.</Notice> : null}
    </Stack>
  );
}
