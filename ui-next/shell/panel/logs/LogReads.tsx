import { Button, menuTrigger, tip, useMenu, type MenuItem } from '@omniviewdev/kit';
import { useId, useSyncExternalStore, type ReactElement } from 'react';
import type { LogSupportedOptions } from './feed';
import type { LogFeedStatusStore, LogReadOutcome, LogReopened } from './LogStreams';
import {
  readNote,
  readsReason,
  reopenFailure,
  SINCE_CHOICES,
  SINCE_DEFAULT,
  sinceFace,
  type LogReadChange,
  type LogSinceId,
} from './reads';
import { isOver } from './sources';
import styles from './LogReads.module.css';

// Since and Previous in the filter row of a Logs session (LOGS-MS 4.5): the controls of how the log is read, drawn only for what the feed says its resource supports and in the plugin's own words for it, and the call that reads
// the log again when the reader changes one. The host has no word of its own for Previous, and Since is a time to start from; neither is a kind of source.

/** The menu's id for the choice of no range: the feed's own tail. */
const LATEST = 'latest';

type ControlsProps = {
  readonly options: LogSupportedOptions;
  /** The range in force: undefined for the feed's own tail. */
  readonly since: LogSinceId | undefined;
  readonly previous: boolean;
  /** Why neither control can be used now; undefined when they can. */
  readonly reason: string | undefined;
  /** The reader chose a range, or the feed's own tail (`null`). */
  readonly onSince: (choice: LogSinceId | null) => void;
  readonly onPrevious: (on: boolean) => void;
};

type ToggleProps = {
  readonly label: string;
  readonly pressed: boolean;
  readonly reason: string | undefined;
  readonly onPress: (on: boolean) => void;
};

/**
 * The toggle of the previous reading: a chip that is pressed or not, named with the plugin's word for it and saying its state in `aria-pressed`. A control that cannot be used stays a Tab stop with `aria-disabled`, says why in its
 * description and in its tip, and does nothing when it is pressed (the kit's reasoned disable, which its toggle chip has not).
 */
function Toggle({ label, pressed, reason, onPress }: ToggleProps) {
  const reasonId = useId();
  return (
    <button
      type="button"
      tabIndex={0}
      className={styles.chip}
      aria-pressed={pressed}
      aria-disabled={reason === undefined ? undefined : 'true'}
      aria-describedby={reason === undefined ? undefined : reasonId}
      data-log-previous=""
      {...tip(reason)}
      onClick={() => {
        if (reason === undefined) {
          onPress(!pressed);
        }
      }}
    >
      <span className={styles.label}>{label}</span>
      {reason === undefined ? null : (
        <span id={reasonId} hidden>
          {reason}
        </span>
      )}
    </button>
  );
}

/** The controls of the options the feed says it supports: Since, a menu of the ranges with the choice in force on its face, and Previous. Each stands only where the feed says its resource supports it. */
function LogReadControls({ options, since, previous, reason, onSince, onPrevious }: ControlsProps) {
  const menu = useMenu(
    (): readonly MenuItem[] => [
      {
        kind: 'radio',
        id: 'since',
        value: since ?? LATEST,
        options: [
          { id: LATEST, label: SINCE_DEFAULT.label },
          ...SINCE_CHOICES.map(({ id, label }) => ({ id, label })),
        ],
        onChange: (value) => {
          onSince(SINCE_CHOICES.find((choice) => choice.id === value)?.id ?? null);
        },
      },
    ],
    since,
  );
  return (
    <>
      {options.since === undefined ? null : (
        <Button
          size="compact"
          chevron
          disabledReason={reason}
          data-log-since=""
          data-ov-menu-label={options.since.label}
          {...tip(reason)}
          {...menuTrigger(menu)}
        >
          {sinceFace(options.since.label, since)}
        </Button>
      )}
      {options.previous === undefined ? null : (
        <Toggle
          label={options.previous.label}
          pressed={previous}
          reason={reason}
          onPress={onPrevious}
        />
      )}
    </>
  );
}

/** What the body gives the hook. */
export type LogReadsInput = {
  /** The status of the feed as the registry hears it: what the resource supports, and whether the session is over. */
  readonly status: LogFeedStatusStore;
  /** What the session is read with now. */
  readonly since: LogSinceId | undefined;
  readonly previous: boolean;
  /** Reads the session again with other options (the registry's `reopen`). Absent: the controls are not offered. */
  readonly reopen: ((change: LogReadChange) => LogReopened) | undefined;
  /** A change of the sources is on its way to the feed: a reading made now would be of a selection it has not taken yet. */
  readonly changing: boolean;
  /** Drops what the strip said of a change of the sources that the feed refused: the news of a reading comes after it. */
  readonly dismiss: () => void;
  /** What the strip says of the reading that was asked for: that the log was read again, or why it was not. */
  readonly onNote: (note: string) => void;
};

/**
 * The controls of how the session is read, for the log's filter row (the view's `readOptions`): Since for a feed that supports a time to start from and Previous for one that supports the previous reading, each in the words the
 * plugin gave. None for a feed that supports neither, for a session that is over (it is read again from its resource, as a new session) and for a body that cannot read the session again. Pressing one reads the log again in the same session
 * and says it in the strip, or says why it could not; the controls cannot be used while the feed that was opened for them has not started (the log being read again: the old lines stay and the controls say what was asked for, until the new feed has started, or
 * failed to and they return to what they were), or a change of the sources is on its way. A range that is already in force is read again when it is pressed, counted back from the press; the feed's own tail, and the previous reading as it is, are no press.
 * What the new feed supports is the status's to say: a feed that was just opened has not heard from its plugin, and the status holds what the one before it said (`LogStreams.statusOf`), so the controls do not go.
 */
export function useLogReads({
  status,
  since,
  previous,
  reopen,
  changing,
  dismiss,
  onNote,
}: LogReadsInput): ReactElement | undefined {
  const snapshot = useSyncExternalStore(status.subscribe, status.getSnapshot);
  const { options } = snapshot;
  if (
    reopen === undefined ||
    isOver(snapshot) ||
    options === undefined ||
    (options.since === undefined && options.previous === undefined)
  ) {
    return undefined;
  }

  const ask = (change: LogReadChange): void => {
    dismiss();
    const answer = reopen(change);
    const told = (outcome: LogReadOutcome): void => {
      onNote(
        outcome.status === 'reopened'
          ? readNote(
              {
                since: change.since === undefined ? since : (change.since ?? undefined),
                previous: change.previous ?? previous,
              },
              options.previous?.label ?? '',
            )
          : reopenFailure(outcome.message),
      );
    };

    // A new feed that is still starting answers later: what the reader asked for is told when it has started, or why it could not be.
    if (answer.status === 'reading') {
      void answer.outcome.then(told);
    } else {
      told(answer);
    }
  };

  // While the new feed starts the controls say what was asked for, off; when it fails they say what they said before.
  const shown = snapshot.reading ?? { since, previous };

  return (
    <LogReadControls
      options={options}
      since={shown.since}
      previous={shown.previous}
      reason={readsReason({
        connecting: snapshot.state === 'starting' || snapshot.reading !== undefined,
        changing,
      })}
      onSince={(choice) => {
        // A range that is pressed again reads again (the time is counted from now); the feed's own tail has no time to count, so pressing it when it is in force is no press.
        if (choice !== null || since !== undefined) {
          ask({ since: choice });
        }
      }}
      onPrevious={(on) => {
        if (on !== previous) {
          ask({ previous: on });
        }
      }}
    />
  );
}
