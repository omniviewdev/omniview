import { Badge, Text, tip } from '@omniviewdev/kit';
import { useState, type ReactNode } from 'react';
import {
  compactionFigures,
  useCompactionCost,
  type CompactionCostSource,
  type CompactionFigures,
} from './compactionCost';
import { COMPACTION } from './historyWords';
import styles from './compaction.module.css';
import { Question } from '../../Question';

// Compacting the history, as the page draws it: two numbers (what compacting needs and what the disk has free) beside a button, red when the disk has less than compacting may need, and no sentence. The press is one call; when the disk has
// less free than compacting may need, a confirm dialog says so first, because the call then may stop for want of room (and leaves the history as it was). The words of the numbers are a tip on the button and on the numbers.

export type CompactionPhase = 'idle' | 'running' | 'done' | 'failed';

export type Compaction = {
  readonly figures: CompactionFigures;
  readonly phase: CompactionPhase;
  /** What a person's press does: compacts at once, or asks first when the disk has less free than compacting may need. */
  readonly press: () => void;
  /** The confirm dialog while one is asked, else nothing. */
  readonly dialog: ReactNode;
};

/** The words of the numbers, a tip and a description: what they are, and what is not known or not enough. Absent while the host has not answered. */
export function figuresTip(figures: CompactionFigures): string | undefined {
  switch (figures.kind) {
    case 'loading':
      return undefined;
    case 'unread':
      return COMPACTION.unreadFile;
    case 'empty':
      return COMPACTION.noFileDetail;
    case 'ready':
      return [
        COMPACTION.numbers(figures.file, figures.needed),
        figures.free === undefined ? COMPACTION.unknownFree : undefined,
        figures.short && figures.free !== undefined
          ? COMPACTION.short(figures.free, figures.needed)
          : undefined,
      ]
        .filter((line) => line !== undefined)
        .join('\n');
  }
}

/**
 * The compaction of one place on the page: its figures, its phase and the press. `compact` is the host's call, `cost` reads what it asks of the disk, and `serial` says when to read it again (a window bumps it when the list it shows
 * was asked again); `onCompacted` is told when the history was compacted, so that a list that shows what was removed asks again.
 */
export function useCompaction(
  compact: () => Promise<void>,
  cost: CompactionCostSource,
  serial: number,
  onCompacted?: () => void,
): Compaction {
  const [phase, setPhase] = useState<CompactionPhase>('idle');
  const [compactions, setCompactions] = useState(0);
  const [asking, setAsking] = useState(false);
  const figures = compactionFigures(useCompactionCost(cost, serial + compactions));

  const run = (): void => {
    setAsking(false);
    setPhase('running');
    compact().then(
      () => {
        setPhase('done');
        setCompactions((n) => n + 1);
        onCompacted?.();
      },
      () => {
        setPhase('failed');
      },
    );
  };

  const press = (): void => {
    if (phase === 'running') {
      return;
    }

    if (figures.kind === 'ready' && figures.short && figures.free !== undefined) {
      setAsking(true);
    } else {
      run();
    }
  };

  const dialog =
    asking && figures.kind === 'ready' && figures.free !== undefined ? (
      <Question
        of="history file"
        title={COMPACTION.confirm.title}
        icon="hard-drive"
        message={COMPACTION.short(figures.free, figures.needed)}
        details={
          <Text as="p" tone="muted">
            {COMPACTION.confirm.stops}
          </Text>
        }
        confirmLabel={COMPACTION.confirm.confirm}
        onConfirm={run}
        onCancel={() => {
          setAsking(false);
        }}
      />
    ) : null;

  return { figures, phase, press, dialog };
}

/** What compacting needs and what the disk has free, as two numbers: `needs 28 GB · 212 GB free`. The free number is red, with a mark, when the disk has less than compacting may need, and is a question mark when the host could not read it. */
export function CompactionNumbers({ figures }: { readonly figures: CompactionFigures }) {
  if (figures.kind === 'loading') {
    return null;
  }

  const said = figuresTip(figures);
  if (figures.kind === 'empty') {
    return (
      <span className={styles.numbers} data-ov-part="cost" data-ov-state="empty" {...tip(said)}>
        {COMPACTION.noFile}
      </span>
    );
  }

  const unread = figures.kind === 'unread';
  const needed = unread ? '?' : figures.needed;
  const free = unread || figures.free === undefined ? '?' : figures.free;
  const short =
    !unread && figures.short && figures.free !== undefined
      ? { free: figures.free, needed: figures.needed }
      : undefined;
  return (
    <span
      className={styles.numbers}
      data-ov-part="cost"
      data-ov-state={short === undefined ? (free === '?' ? 'unknown' : 'enough') : 'short'}
      {...tip(said)}
    >
      <span>
        {COMPACTION.needs} <b>{needed}</b>
      </span>
      <span aria-hidden="true">·</span>
      <span className={styles.free}>
        {short === undefined ? null : (
          <Badge
            icon="triangle-alert"
            tone="error"
            label={COMPACTION.notEnough}
            detail={COMPACTION.short(short.free, short.needed)}
            focusable={false}
          />
        )}
        <b>{free}</b> {COMPACTION.free}
      </span>
    </span>
  );
}
