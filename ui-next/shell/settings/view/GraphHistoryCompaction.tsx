import { Badge, Button, Icon, Stack, Text, tip } from '@omniviewdev/kit';
import { GraphHistoryAdminClient, type GraphHistoryFollower } from '@omniviewdev/runtime/api';
import { useContext, useEffect, useState } from 'react';
import { SettingsWindowShown } from '../context';
import { NotLive } from '../../core/history/NotLive';
import { CompactionNumbers, figuresTip, useCompaction } from './compaction';
import { hostCompactionCost, type CompactionCostSource } from './compactionCost';
import { hostChanges } from './historySignal';
import { COMPACTION, SECTION } from './historyWords';
import styles from './GraphHistoryCompaction.module.css';

// The one thing about the recorded history that is done when a person asks: giving the room that deleted history left back to the disk. The host deletes old history by itself, a little at a time; compacting rewrites the files,
// holds recording off while it runs and needs free disk of up to twice the size of the history's file, so it is a button and nothing the host decides. The section is one row: what compacting needs and what the disk has free as two
// numbers (red when the disk has less), and the button. What the numbers are, and that recording pauses, is the tip of the button; when the disk has less free than compacting may need, a confirm dialog says so when the button is pressed.

type Level = 'h3' | 'h4';

export type GraphHistoryCompactionProps = {
  readonly level: Level;
  /** Compacts the history. Absent: the host's. */
  readonly compact?: (() => Promise<void>) | undefined;
  /** Reads what compacting asks of the disk. Absent: the host's. */
  readonly cost?: CompactionCostSource | undefined;
  /** What tells the section that what the host says of the history changed (its size after an expiry or a compaction), so that the figures are read again and never by the clock. Absent: the window's own. */
  readonly changes?: GraphHistoryFollower | undefined;
};

const hostCompact = async (): Promise<void> => GraphHistoryAdminClient.Compact();

export function GraphHistoryCompaction({ level, compact = hostCompact, cost = hostCompactionCost, changes = hostChanges }: GraphHistoryCompactionProps) {
  const shown = useContext(SettingsWindowShown);
  return shown ? <Section level={level} compact={compact} cost={cost} changes={changes} /> : null;
}

function Section({ level, compact, cost, changes }: Required<GraphHistoryCompactionProps>) {
  // What the numbers are read from changes when the host says that what Info says of the history changed (it expired history, it was compacted, the person chose another pace); they are read on open and then on that, and never by the clock.
  const [serial, setSerial] = useState(0);
  useEffect(
    () =>
      changes.onChange(undefined, ({ recording }) => {
        if (recording) {
          setSerial((n) => n + 1);
        }
      }),
    [changes],
  );
  const { figures, phase, press, dialog } = useCompaction(compact, cost, serial);
  const said = figuresTip(figures);
  const running = phase === 'running';
  const empty = figures.kind === 'empty';
  return (
    <Stack gap={8}>
      <div className={styles.lane}>
        <Text as={level} variant="title">{SECTION.disk}</Text>
        <NotLive changes={changes} />
      </div>
      <div className={styles.row} data-ov-part="compaction">
        <span className={styles.glyph} aria-hidden="true">
          <Icon name="hard-drive" />
        </span>
        <CompactionNumbers figures={figures} />
        <div className={styles.end}>
          {phase === 'done' ? <Badge icon="status-success" tone="success" label={COMPACTION.done} detail={COMPACTION.doneDetail} /> : null}
          {phase === 'failed' ? <Badge icon="status-warning" tone="warning" label={COMPACTION.failed} detail={COMPACTION.failedDetail} /> : null}
          <Button
            size="row"
            busy={running}
            disabledReason={running ? COMPACTION.runningDetail : empty ? COMPACTION.nothing : undefined}
            description={said}
            {...tip(said)}
            onClick={press}
          >
            {phase === 'failed' ? COMPACTION.retry : COMPACTION.button}
          </Button>
        </div>
      </div>
      {dialog}
    </Stack>
  );
}
