import { Badge, Button, ProgressBar, tip } from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import type { ClearView } from './clearView';
import { CLEAR } from './historyWords';
import styles from './ClearLine.module.css';

// The line under a connection's row that says what became of the clearing of its history: a mark with its one word, the count of what was deleted with the bar of a clearing under way, one time, and at most two buttons. It says no sentence:
// what each mark means is its tip and its description, and the page's guide. A clearing that stopped has the pause and a retry, and a stop once it has failed several times; one that a person stopped, or that is done, and whose bytes may still be in the files has the compaction beside it.

export type ClearLineProps = {
  readonly view: ClearView;
  /** The name of the connection, which tells the buttons of one row from another's for assistive technology. */
  readonly connection: string;
  /** Why no button can be pressed now, or nothing. */
  readonly blocked: string | undefined;
  /** The retry is in flight. */
  readonly working: boolean;
  readonly onRetry: () => void;
  /** Opens the dialog that stops the clearing. Used when the view says a person may stop it. */
  readonly onStop: () => void;
  /** The compaction of a history that was cleared and may still hold what was deleted in its files, or nothing. */
  readonly compaction: ReactNode;
};

export function ClearLine({
  view,
  connection,
  blocked,
  working,
  onRetry,
  onStop,
  compaction,
}: ClearLineProps) {
  const { mark } = view;
  return (
    <div className={styles.line} data-ov-part="clear-line" data-ov-state={view.state}>
      <span className={styles.state}>
        <Badge
          icon={mark.icon}
          tone={mark.tone}
          spin={mark.spin}
          label={mark.label}
          detail={mark.detail}
        />
        {/* The word says what the mark's name says, so a screen reader is given it once. */}
        <span className={styles.word} data-ov-part="state-word" aria-hidden="true">
          {mark.word}
        </span>
      </span>
      <span className={styles.facts}>
        {view.deleted === undefined ? null : (
          <span className={styles.count} data-ov-part="deleted">
            <b>{view.deleted.toLocaleString('en-US')}</b> {CLEAR.deleted}
          </span>
        )}
        {view.bar === undefined ? null : (
          <span className={styles.bar}>
            <ProgressBar
              label={CLEAR.progress}
              value="indeterminate"
              paused={view.bar === 'paused'}
            />
          </span>
        )}
        {view.time === undefined ? null : (
          <span className={styles.time} data-ov-part="time" {...tip(view.time.tip)}>
            {view.time.text}
          </span>
        )}
      </span>
      <span className={styles.actions}>
        {view.failure === undefined ? null : (
          <Button
            size="row"
            busy={working}
            description={CLEAR.describe(CLEAR.retry, connection)}
            disabledReason={blocked}
            onClick={onRetry}
          >
            {CLEAR.retry}
          </Button>
        )}
        {view.stoppable ? (
          <Button
            size="row"
            description={CLEAR.describeStop(connection)}
            disabledReason={blocked}
            onClick={onStop}
          >
            {CLEAR.stop}
          </Button>
        ) : null}
        {compaction}
      </span>
    </div>
  );
}
