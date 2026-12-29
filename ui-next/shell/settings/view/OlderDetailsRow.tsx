import { Badge, Button, Chip, ProgressBar, tip } from '@omniviewdev/kit';
import type { CompactionPhase } from './compaction';
import { COMPACTION, OLDER } from './historyWords';
import type { RowView } from './olderDetailsView';
import styles from './OlderDetailsRow.module.css';

// One row of the older details: the types of one connection that are in one state. A state mark with its one word, the types as chips (each with the shield of a sensitive kind), the marks of what is not known, of an earlier history and
// of a history that other connections share, the count of what was removed with the bar of a removal under way, one time, and at most two buttons. It says no sentence: what each mark means is its tip and its description, and the page's guide.
// Only a row that waits for a person's choice is tinted: a removal that stopped is a state of the host's, with a mark of its own, and asks nothing of the person but a retry.

export type RowActions = {
  readonly remove?: (() => void) | undefined;
  readonly keep?: (() => void) | undefined;
  readonly stop?: (() => void) | undefined;
  readonly retry?: (() => void) | undefined;
  readonly compact?: (() => void) | undefined;
};

export type OlderDetailsRowProps = {
  readonly view: RowView;
  /** The name of the connection, which tells the buttons of one row from another's for assistive technology. */
  readonly connection: string;
  readonly actions: RowActions;
  /** Why no button can be pressed now, or nothing. */
  readonly blocked: string | undefined;
  /** The button whose request is in flight. */
  readonly working: 'retry' | 'compact' | undefined;
  /** What the last compaction did, for a removed row that offers one. */
  readonly compaction: CompactionPhase;
};

export function OlderDetailsRow({
  view,
  connection,
  actions,
  blocked,
  working,
  compaction,
}: OlderDetailsRowProps) {
  const names = view.names.join(', ');
  const describe = (verb: string): string => OLDER.describe(verb, names, connection);
  const { mark } = view;
  return (
    <li
      className={styles.row}
      data-ov-part="older-row"
      data-ov-state={view.state}
      data-ov-tone={view.state === 'awaiting' ? 'warning' : undefined}
    >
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
      <span className={styles.types} role="group" aria-label={names}>
        {view.names.map((name) => (
          <Chip
            key={name}
            icon="shield"
            tone="neutral"
            tip={`${OLDER.sensitiveLabel}\n${OLDER.sensitive}`}
            data-ov-prose="data"
          >
            {name}
          </Chip>
        ))}
      </span>
      {view.unknown ? (
        <Badge icon="circle-dashed" label={OLDER.unknownLabel} detail={OLDER.unknown} />
      ) : null}
      {view.earlier ? (
        <Chip icon="archive" tone="muted" tip={OLDER.earlierDetail}>
          {OLDER.earlier}
        </Chip>
      ) : null}
      {view.shared.length === 0 ? null : (
        <span className={styles.shared} role="group" aria-label={OLDER.sameHistory}>
          <Badge icon="database" label={OLDER.sameHistory} detail={OLDER.sameHistoryDetail} />
          {view.shared.map((one) => (
            <Chip
              key={one.visual}
              identity={one}
              tone="muted"
              tip={OLDER.sameHistoryDetail}
              data-ov-prose="data"
            >
              {one.name}
            </Chip>
          ))}
        </span>
      )}
      <span className={styles.facts}>
        {view.removed === undefined ? null : (
          <span className={styles.count} data-ov-part="removed">
            <b>{view.removed.toLocaleString('en-US')}</b> {OLDER.removed}
          </span>
        )}
        {view.bar === undefined ? null : (
          <span className={styles.bar}>
            <ProgressBar
              label={OLDER.progress}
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
        {view.state === 'awaiting' ? (
          <>
            <Button
              size="row"
              variant="primary"
              description={describe(OLDER.remove)}
              disabledReason={blocked}
              onClick={actions.remove}
            >
              {OLDER.remove}
            </Button>
            <Button
              size="row"
              description={describe(OLDER.keep)}
              disabledReason={blocked}
              onClick={actions.keep}
            >
              {OLDER.keep}
            </Button>
          </>
        ) : null}
        {view.state === 'removing' ? (
          <>
            {view.failure === undefined ? null : (
              <Button
                size="row"
                busy={working === 'retry'}
                description={describe(OLDER.retry)}
                disabledReason={blocked}
                onClick={actions.retry}
              >
                {OLDER.retry}
              </Button>
            )}
            <Button
              size="row"
              description={describe(OLDER.stop)}
              disabledReason={blocked}
              onClick={actions.stop}
            >
              {OLDER.stop}
            </Button>
          </>
        ) : null}
        {view.state === 'kept' ? (
          <Button
            size="row"
            description={describe(OLDER.remove)}
            disabledReason={blocked}
            onClick={actions.remove}
          >
            {OLDER.remove}
          </Button>
        ) : null}
        {view.state === 'removed' && view.onDisk ? (
          <>
            {compaction === 'failed' ? (
              <Badge
                icon="status-warning"
                tone="warning"
                label={COMPACTION.failed}
                detail={COMPACTION.failedDetail}
              />
            ) : null}
            <Button
              size="row"
              busy={working === 'compact'}
              description={describe(COMPACTION.button)}
              disabledReason={blocked}
              onClick={actions.compact}
            >
              {compaction === 'failed' ? COMPACTION.retry : COMPACTION.button}
            </Button>
          </>
        ) : null}
      </span>
    </li>
  );
}
