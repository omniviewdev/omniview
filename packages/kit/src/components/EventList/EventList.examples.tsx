import { EventList, type EventListEntry } from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import styles from './EventList.examples.module.css';

const AT = Date.parse('2026-12-07T14:24:33Z');

const EVENTS: readonly EventListEntry[] = [
  {
    id: 'e4',
    at: AT,
    severity: 'error',
    reason: 'Failed',
    message: 'The image could not be fetched: the registry answered 401.',
    count: 4,
    subject: 'worker-2xk4q',
  },
  {
    id: 'e3',
    at: AT - 40_000,
    severity: 'warning',
    reason: 'BackOff',
    message: 'Waiting 40 s before the next start.',
    count: 12,
    subject: 'worker-2xk4q',
  },
  {
    id: 'e2',
    at: AT - 95_000,
    severity: 'info',
    reason: 'Started',
    message: 'The worker started.',
    subject: 'worker-bz8lp',
  },
  {
    id: 'e1',
    at: AT - 96_000,
    severity: 'info',
    reason: 'Scheduled',
    message: 'Placed on host-3.',
    subject: 'worker-bz8lp',
  },
  {
    id: 'e0',
    at: AT - 97_000,
    severity: 'info',
    reason: 'Created',
    message: '',
    subject: 'worker-bz8lp',
  },
];

/** A pane of the window: the box the list fills. */
function Stage({ children }: { readonly children: ReactNode }) {
  return <div className={styles.stage}>{children}</div>;
}

/** What happened to a few workers, newest first. */
export function Default() {
  return (
    <Stage>
      <EventList aria-label="Events" timeZone="UTC" events={EVENTS} onSelect={() => undefined} />
    </Stage>
  );
}

/** Nothing has happened. */
export function Empty() {
  return (
    <Stage>
      <EventList aria-label="Events" events={[]} />
    </Stage>
  );
}
