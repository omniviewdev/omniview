import { ConnectionLabel } from '../../ConnectionLabel';
import type { MouseEvent } from 'react';
import { Button, Icon, IconButton, tip, useAge, type IconName } from '@omniviewdev/kit';
import styles from './LeftOpenRow.module.css';
import type { LeftOpenEntry } from './types';

// One row of what was left open, the same in Activity and on Home. Its own module with no store and no binding: Home loads it when it has a row to draw.

const GLYPHS: Readonly<Record<LeftOpenEntry['state'], IconName>> = {
  open: 'pause',
  not_read: 'circle-help',
  not_known: 'circle-help',
};
const HOUR = 3_600_000;
const KINDS: Readonly<Record<LeftOpenEntry['who']['kind'], string>> = {
  person: 'You',
  agent: 'Agent',
  automation: 'Automation',
};

const two = (part: number) => String(part).padStart(2, '0');

/** As Activity says times: the time today, the day within a week, the date before it. */
function dayOf(at: Date, now: number): string {
  const today = new Date(now);
  if (at.toDateString() === today.toDateString()) {
    return `${two(at.getHours())}:${two(at.getMinutes())}`;
  }

  return now - at.getTime() < 7 * 24 * HOUR
    ? at.toLocaleDateString('en-US', { weekday: 'short' })
    : `${String(at.getFullYear())}-${two(at.getMonth() + 1)}-${two(at.getDate())}`;
}

/** The age of an open one, by the lists' one clock: it says when it next changes. */
const ageOf = (from: Date, now: number) => {
  const passed = Math.max(0, now - from.getTime());
  const unit = passed < HOUR ? 60_000 : passed < 48 * HOUR ? HOUR : 24 * HOUR;
  const name = unit === 60_000 ? 'min' : unit === HOUR ? 'h' : 'd';
  return {
    text: `${String(Math.floor(passed / unit))} ${name}`,
    changesAt: from.getTime() + (Math.floor(passed / unit) + 1) * unit,
  };
};

// The words of a day change at midnight.
const sinceOf = (from: Date, now: number) => ({
  text: `Not read since ${dayOf(from, now)}`,
  changesAt: new Date(now).setHours(24, 0, 0, 0),
});

export type LeftOpenRowProps = {
  readonly entry: LeftOpenEntry;
  /** Why the person may not run the opposite. */
  readonly offReason?: string | undefined;
  readonly onOpen?: ((entry: LeftOpenEntry, event: MouseEvent) => void) | undefined;
  /** Absent: there is nothing to run now, and no button. */
  readonly onRun?: ((entry: LeftOpenEntry) => void) | undefined;
  readonly onDismiss: (entry: LeftOpenEntry) => void;
};

export function LeftOpenRow({ entry, offReason, onOpen, onRun, onDismiss }: LeftOpenRowProps) {
  const { action, object, connection, who, reverse, target, state } = entry;
  const age = useAge(state === 'open' ? entry.at : undefined, ageOf);
  const unread = useAge(state === 'not_read' ? entry.since : undefined, sinceOf);
  const by = who.label ?? KINDS[who.kind];
  const scope = object.scope.map(({ value }) => value).join(' / ');
  return (
    <div className={styles.row} {...tip(by)}>
      <Icon name={GLYPHS[state]} />
      <span className={styles.cut}>{action.label}</span>
      {/* Who did it is said at the object, which the keys always reach. */}
      {onOpen === undefined || target === undefined ? (
        <span
          className={styles.cut}
          tabIndex={0}
          data-ov-tip-target=""
          {...tip(by)}
          aria-description={by}
        >
          {object.name}
        </span>
      ) : (
        <button
          type="button"
          className={styles.name}
          {...tip(by)}
          aria-description={by}
          onClick={(event) => {
            onOpen(entry, event);
          }}
        >
          {object.name}
        </button>
      )}
      <span className={styles.muted}>
        {connection.name === '' ? null : (
          <ConnectionLabel
            connection={{ plugin: entry.plugin, key: connection.id, name: connection.name }}
          />
        )}
        {connection.name === '' || scope === '' ? scope : ` / ${scope}`}
      </span>
      <span className={styles.muted}>
        {state === 'not_known' ? 'Not known' : state === 'not_read' ? unread : age}
      </span>
      <span className={styles.run}>
        {target === undefined || onRun === undefined ? null : (
          <Button
            size="compact"
            variant="ghost"
            description={object.name}
            disabledReason={offReason}
            onClick={() => {
              onRun(entry);
            }}
          >
            {reverse.label}
          </Button>
        )}
      </span>
      <IconButton
        size="row"
        data-dismiss={entry.id}
        icon="close"
        label={`Dismiss ${action.label} ${object.name}`}
        onClick={() => {
          onDismiss(entry);
        }}
      />
    </div>
  );
}
