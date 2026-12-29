import {
  DiffView,
  diffRecords,
  instantFromDate,
  type DiffEnd,
  type DiffGroup,
  type DiffRecord,
  type DiffRow,
} from '@omniviewdev/kit';
import { useState, type ReactNode } from 'react';
import styles from './DiffView.examples.module.css';

const noop = () => undefined;

/** The instant of a time in UTC, as the kit takes it: `instantFromDate` converts a `Date` (decimal microseconds since the epoch, as text). */
const at = (iso: string) => instantFromDate(new Date(iso));

const present = (label: string, iso: string): DiffEnd => ({ label, at: at(iso), state: 'present' });
const A = present('Version A', '2026-12-04T14:19:41Z');
const B = present('Version B', '2026-12-07T08:50:20Z');

/** A box of the window: the box the comparison fills. */
function Stage({
  children,
  wide = false,
}: {
  readonly children: ReactNode;
  readonly wide?: boolean;
}) {
  return (
    <div className={styles.stage} data-wide={wide ? '' : undefined}>
      {children}
    </div>
  );
}

// The data is neutral: two versions of one worker of a service. The caller compares the records with `diffRecords` and adds what it knows that the records do not say
// (a note for a change that happened while nothing was observed, a value that is not recorded).
const DETAILS_A = {
  Status: 'Running',
  Restarts: 1,
  Address: '10.0.3.51',
  Image: 'checkout-api:2.14.0',
};
const DETAILS_B = {
  Status: 'Running',
  Restarts: 2,
  Address: '10.0.3.51',
  Image: 'checkout-api:2.14.0',
};
const LABELS_A = { tier: 'backend', app: 'checkout', release: 'stable', team: 'payments' };
const LABELS_B = { debug: 'on', app: 'checkout', release: 'stable', team: 'payments' };

const NOTE =
  'Changed 1 \u2192 2 while the app was not observing (Dec 6, 22:40 to Dec 7, 08:50). When is unknown.';

function groups(note: boolean): DiffGroup[] {
  const details = diffRecords(DETAILS_A, DETAILS_B);
  const rows: DiffRow[] = details.rows.map((row) =>
    note && row.key === 'Restarts' ? { ...row, note: NOTE } : row,
  );
  return [
    { id: 'details', title: 'Recorded details', ...details, rows },
    { id: 'labels', title: 'Labels', ...diffRecords(LABELS_A, LABELS_B, { code: true }) },
  ];
}

/** Stacked, at the inspector's width: each row is a sign, a key, a word, then the value; the old value is above the new, both tinted, and the unchanged facts are counted and named. */
export const Stacked = () => (
  <Stage>
    <DiffView
      state="ready"
      aria-label="Compare versions of checkout-api"
      timeZone="UTC"
      before={A}
      after={B}
      groups={groups(false)}
      arrangement="stacked"
    />
  </Stage>
);

/** Inline, at a detail tab's width: a changed value reads on one line, `before → after`. `auto` (the default) does this by itself while the part is 480 px wide or more. */
export const Inline = () => (
  <Stage wide>
    <DiffView
      state="ready"
      aria-label="Compare versions of checkout-api"
      timeZone="UTC"
      before={A}
      after={B}
      groups={groups(false)}
      arrangement="inline"
    />
  </Stage>
);

/** A change that happened while nothing was observed carries a `~` after its key, and the span and that when is unknown are its tip. A version found after a gap has a `~` and the end of the stretch it lies in for a time: neither is given a time it does not have. */
export const AcrossGap = () => (
  <Stage wide>
    <DiffView
      state="ready"
      aria-label="Compare versions of checkout-api"
      timeZone="UTC"
      before={{
        label: 'Version A',
        between: { from: at('2026-12-06T08:55:00Z'), to: at('2026-12-06T09:10:00Z') },
        state: 'present',
      }}
      after={B}
      groups={groups(true).slice(0, 1)}
      arrangement="inline"
    />
  </Stage>
);

/** The same recorded state: a real answer, shown only when both versions were read in full, as a glyph and two words. The count of the unchanged facts lists them when it is pressed. */
export const NoDifferences = () => {
  const same = { id: 'details', title: 'Recorded details', ...diffRecords(DETAILS_A, DETAILS_A) };
  return (
    <Stage>
      <DiffView
        state="ready"
        aria-label="Compare versions of checkout-api"
        timeZone="UTC"
        before={present('Version A', '2026-12-05T02:14:09Z')}
        after={present('Version B', '2026-12-06T08:55:00Z')}
        groups={[same]}
      />
    </Stage>
  );
};

/** One end is a time that was not observed, and nothing differs in what was recorded: the part does not say "no differences", it draws the eye that is shut. Changes in the gap are unknown, not absent. */
export const NotObservedEnd = () => {
  const same = { id: 'details', title: 'Recorded details', ...diffRecords(DETAILS_A, DETAILS_A) };
  return (
    <Stage>
      <DiffView
        state="ready"
        aria-label="Compare versions of checkout-api"
        timeZone="UTC"
        before={present('Version A', '2026-12-05T02:14:09Z')}
        after={{ label: 'Version B', at: at('2026-12-06T08:55:00Z'), state: 'not-observed' }}
        groups={[same]}
      />
    </Stage>
  );
};

/** A value that is not recorded is a glyph named by its reason, and a tip. It is never drawn as equal, as empty or as removed: here a secret's value is kept by name only (a lock), and a node by a kind that does not record it (an eye that is shut). */
export const NotRecorded = () => {
  const rows: DiffRow[] = [
    {
      id: 'value',
      key: 'Value',
      status: 'changed',
      before: { kind: 'unknown', reason: 'Recorded by name only', glyph: 'lock' },
      after: { kind: 'unknown', reason: 'Recorded by name only', glyph: 'lock' },
    },
    {
      id: 'node',
      key: 'Node',
      status: 'changed',
      before: { kind: 'value', value: 'ip-10-0-3-17' },
      after: { kind: 'unknown', reason: 'Not recorded for this kind' },
    },
    {
      id: 'keys',
      key: 'Keys',
      status: 'changed',
      before: { kind: 'value', value: 2 },
      after: { kind: 'value', value: 3 },
    },
  ];
  return (
    <Stage>
      <DiffView
        state="ready"
        aria-label="Compare versions of checkout-api-db"
        timeZone="UTC"
        before={A}
        after={B}
        groups={[{ id: 'details', title: 'Recorded details', rows, unchanged: { count: 0 } }]}
      />
    </Stage>
  );
};

/** The thing was removed at this end: every row against it is removed, and the header says so in words. */
export const RemovedEnd = () => (
  <Stage>
    <DiffView
      state="ready"
      aria-label="Compare versions of checkout-api-2xk4q"
      timeZone="UTC"
      before={present('Last version', '2026-12-04T14:19:41Z')}
      after={{ label: 'Removed', at: at('2026-12-04T14:24:33Z'), state: 'removed' }}
      groups={[
        {
          id: 'details',
          title: 'Recorded details',
          ...diffRecords({ Status: 'Running', Node: 'ip-10-0-3-17' }, undefined),
        },
      ]}
    />
  </Stage>
);

/** Past 50 rows a group says how many it left out and offers the rest; the heading still counts them all. Groups collapse with Enter or Space on their headings. */
export const Large = () => {
  const [limit, setLimit] = useState(2);
  const labels = (count: number, prefix: string) =>
    Object.fromEntries(
      Array.from({ length: count }, (_, index) => [
        `${prefix}-${String(index)}`,
        `v${String(index)}`,
      ]),
    );
  const before = { ...labels(160, 'keep'), ...labels(12, 'gone') };
  const after = { ...labels(160, 'keep'), ...labels(40, 'new') };
  return (
    <Stage>
      <DiffView
        state="ready"
        aria-label="Compare versions of checkout-api"
        timeZone="UTC"
        before={A}
        after={B}
        groups={[
          { id: 'labels', title: 'Labels', ...diffRecords(before, after, { code: true, limit }) },
        ]}
        onShowOmitted={() => {
          setLimit(100);
        }}
      />
    </Stage>
  );
};

/**
 * Values may be strings, numbers, booleans, lists and objects. An object that changed is compared key by key and a list item by item, and what differs inside is drawn
 * as rows inside the row: `args` lost `--b` and gained `--c`, `containers` has one item edited in place (its image and its ports), `env` changed one key and added another.
 * `1` and `"1"` are different values, and the part writes the text in quotes so that they never look alike.
 */
export const NestedValues = () => {
  const before: DiffRecord = {
    containers: [
      { name: 'app', image: 'checkout-api:2.14.0', ports: [80] },
      { name: 'sidecar', image: 'proxy:1.2' },
    ],
    env: { MODE: 'live', REGION: 'north-1' },
    args: ['--serve', '--verbose'],
    count: 1,
    enabled: false,
  };
  const after: DiffRecord = {
    containers: [
      { name: 'app', image: 'checkout-api:2.15.0', ports: [80, 443] },
      { name: 'sidecar', image: 'proxy:1.2' },
    ],
    env: { MODE: 'canary', REGION: 'north-1', TRACE: 'on' },
    args: ['--serve', '--quiet'],
    count: '1',
    enabled: false,
    limits: { cpu: 2, memory: [512, 'Mi'] },
  };
  return (
    <Stage wide>
      <DiffView
        state="ready"
        aria-label="Compare versions of checkout-api"
        timeZone="UTC"
        before={A}
        after={B}
        groups={[{ id: 'spec', title: 'Spec', ...diffRecords(before, after) }]}
        arrangement="inline"
      />
    </Stage>
  );
};

/** The unchanged facts are counted: the count (`= 3`) is a button that lists them as muted rows with their values, here kept by the caller, and puts them away again. */
export const ShowUnchanged = () => {
  const [show, setShow] = useState(true);
  return (
    <Stage>
      <DiffView
        state="ready"
        aria-label="Compare versions of checkout-api"
        timeZone="UTC"
        before={A}
        after={B}
        groups={groups(false)}
        showUnchanged={show}
        onShowUnchangedChange={setShow}
      />
    </Stage>
  );
};

/** Both versions are being read: the ends stay, because they are already known, and static bars keep the shape. */
export const Loading = () => (
  <Stage>
    <DiffView state="loading" timeZone="UTC" before={A} after={B} />
  </Stage>
);

/** One of the two versions could not be read: the part fails as a whole, never half a comparison. It is a glyph, a title and the way to try again; a caller that has a sentence for it may pass `message`. */
export const Failed = () => (
  <Stage>
    <DiffView state="failed" onRetry={noop} />
  </Stage>
);
