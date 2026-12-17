import { formatTime, formatUnit, Icon, Popover, ProgressBar, Status, Text } from '@omniviewdev/kit';
import { useEffect, useState, useSyncExternalStore } from 'react';
import { activity, type RecentActivity, type RunningActivity } from './activity';
import styles from './StatusBar.module.css';

const outcomes = {
  done: { role: 'healthy', label: 'Done' },
  failed: { role: 'error', label: 'Failed' },
  cancelled: { role: 'stopped', label: 'Cancelled' },
} as const;

function progress({ completed, total }: RunningActivity) {
  if (completed === undefined) {
    return '';
  }

  const count = formatUnit(completed, 'count');
  return total === undefined ? `${count} completed` : `${count} of ${formatUnit(total, 'count')}`;
}

function step(row: RunningActivity) {
  const amount = progress(row);
  return row.stage && amount ? `${row.stage} · ${amount}` : row.stage || amount;
}

// One clock for all visible work. The popover unmounts its contents on close; finishing the last task also stops the clock.
function Running({ rows }: { readonly rows: readonly RunningActivity[] }) {
  const [now, setNow] = useState(() => performance.now());
  useEffect(() => {
    const timer = window.setInterval(() => {
      setNow(performance.now());
    }, 1000);
    return () => {
      window.clearInterval(timer);
    };
  }, []);

  return (
    <ul className={styles.tasks} aria-label="Running">
      {rows.map(row => {
        const elapsed = Math.floor((now - row.started) / 1000);
        const stage = step(row);
        return (
          <li key={row.id} className={styles.task}>
            <div className={styles.taskHeading}>
              <Text selectable>{row.title}</Text>
              <Text variant="caption" tone="muted">{elapsed < 1 ? '<1 s' : formatUnit(elapsed, 'seconds')}</Text>
            </div>
            {stage && <Text variant="caption" tone="muted" selectable>{stage}</Text>}
            <ProgressBar
              label={row.title}
              value={row.completed === undefined || row.total === undefined ? 'indeterminate' : (row.completed / row.total) * 100}
              valueText={stage || undefined}
              indeterminateMotion="sweep"
            />
          </li>
        );
      })}
    </ul>
  );
}

function Recent({ rows }: { readonly rows: readonly RecentActivity[] }) {
  return (
    <>
      <Text as="h2" variant="title">Recent</Text>
      <ul className={styles.tasks} aria-label="Recent" aria-live="polite" aria-relevant="additions">
        {rows.map(row => {
          const { label, role } = outcomes[row.outcome];
          const stage = step(row);
          return (
            <li key={row.id} className={styles.task}>
              <div className={styles.taskHeading}>
                <Text selectable>{row.title}</Text>
                <Status role={role}>{label}</Status>
              </div>
              <Text variant="caption" tone="muted" selectable>
                {formatTime(row.startedAt)} · {formatUnit(row.elapsed / 1000, 'seconds')}{stage && ` · ${stage}`}
              </Text>
              {row.detail && <Text selectable>{row.detail}</Text>}
            </li>
          );
        })}
      </ul>
    </>
  );
}

/** The button stays available after work ends, so even an immediate failure leaves a diagnostic the person can open. */
export function ActivityIndicator() {
  const { count, running, recent } = useSyncExternalStore(activity.subscribe, activity.getSnapshot);
  const first = running[0];
  const last = recent[0];
  const busy = count > 0;
  if (!busy && !last) {
    return null;
  }

  const active = `${String(count)} running`;
  const failed = !busy && last.outcome === 'failed';
  let caption: string;
  let extra = '';
  let description: string | undefined;
  if (count === 1 && first) {
    const amount = progress(first);
    caption = first.title;
    extra = amount || first.stage;
    description = amount && first.stage ? `${first.stage}, ${active}` : active;
  } else if (busy) {
    caption = active;
    extra = first?.title ?? '';
    description = first && step(first);
  } else {
    caption = failed ? `Failed: ${last.title}` : 'Activity';
    description = failed ? formatTime(last.startedAt, 'time') : `${last.title}, ${outcomes[last.outcome].label}`;
  }

  // Include the visible words in the accessible name so a voice command can name the button as it appears.
  const label = busy || failed ? `Background activity: ${caption}${extra ? ` · ${extra}` : ''}` : 'Background activity';

  return (
    <div className={styles.activity}>
      <Popover
        label={label}
        description={description}
        align="end"
        busy={busy}
        data-shell-part="activity"
        face={
          <>
            <Icon name={busy ? 'loader-circle' : failed ? 'status-error' : 'activity'} />
            <span className={styles.activityCaption}>{caption}</span>
            {extra && <span className={styles.activityStep}> · {extra}</span>}
          </>
        }
      >
        {busy && <Text as="h2" variant="title">{active}</Text>}
        {running.length > 0 && <Running rows={running} />}
        {count > running.length && <Text as="p" variant="caption" tone="muted">{count - running.length} more running</Text>}
        {recent.length > 0 && <Recent rows={recent} />}
      </Popover>
    </div>
  );
}
