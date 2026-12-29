import {
  HistoryList,
  instantFromDate,
  type HistoryCompare,
  type HistoryRow,
} from '@omniviewdev/kit';
import { useState, type ReactNode } from 'react';
import styles from './HistoryList.examples.module.css';

const noop = () => undefined;

/** The instant of a time in UTC, as the kit takes it: `instantFromDate` converts a `Date` (decimal microseconds since the epoch, as text). */
const at = (iso: string) => instantFromDate(new Date(iso));

// The data is neutral: the versions of one worker of a service, from its creation to the Monday after the weekend. Every example reads its times in UTC, so that it is
// the same on every machine; a real list is given the viewer's zone by leaving `timeZone` out.

/** The versions of one worker, newest first, with the stretches in which nothing was observed kept in their places. */
const VERSIONS: readonly HistoryRow[] = [
  {
    kind: 'change',
    id: 'v9',
    between: { from: at('2026-12-06T22:40:00Z'), to: at('2026-12-07T08:50:00Z') },
    change: 'updated',
    title: 'Restarted',
    chips: [{ text: 'Restarts 1 \u2192 2', tone: 'changed' }],
  },
  {
    kind: 'gap',
    id: 'g3',
    span: { from: at('2026-12-06T22:40:00Z'), to: at('2026-12-07T08:50:00Z') },
    reason: 'The app was closed.',
  },
  {
    kind: 'change',
    id: 'v8',
    at: at('2026-12-06T22:10:44Z'),
    change: 'updated',
    title: 'Labels changed',
    chips: [
      { text: '+ debug=true', tone: 'added' },
      { text: '\u2212 tier=backend', tone: 'removed' },
    ],
  },
  {
    kind: 'gap',
    id: 'g2',
    span: { from: at('2026-12-05T19:30:00Z'), to: at('2026-12-06T08:55:00Z') },
    reason: 'The app was closed.',
  },
  {
    kind: 'change',
    id: 'v7',
    at: at('2026-12-05T02:14:09Z'),
    change: 'updated',
    title: 'Restarted',
    chips: [
      { text: 'Restarts 0 \u2192 1', tone: 'changed' },
      { text: 'Status Running \u2192 Failed', tone: 'removed' },
    ],
  },
  {
    kind: 'gap',
    id: 'g1',
    span: { from: at('2026-12-04T16:22:00Z'), to: at('2026-12-04T16:49:00Z') },
    reason: 'The connection was lost.',
  },
  {
    kind: 'change',
    id: 'v6',
    at: at('2026-12-04T14:19:41Z'),
    change: 'updated',
    title: 'Running',
    chips: [
      { text: 'Status Pending \u2192 Running', tone: 'changed' },
      { text: 'Address set', tone: 'info' },
    ],
  },
  {
    kind: 'change',
    id: 'v5',
    at: at('2026-12-04T14:19:03Z'),
    change: 'updated',
    title: 'Scheduled',
    chips: [
      { text: 'Node ip-10-0-3-17', tone: 'changed' },
      { text: '+ runs on', tone: 'info' },
    ],
  },
  {
    kind: 'change',
    id: 'v4',
    at: at('2026-12-04T14:19:02Z'),
    change: 'created',
    title: 'Created',
    chips: [
      { text: '+ owned by checkout-api', tone: 'info' },
      { text: '+ uses 2', tone: 'info' },
    ],
  },
];

/** A pane of the window: the box the list fills. */
function Stage({ children }: { readonly children: ReactNode }) {
  return <div className={styles.stage}>{children}</div>;
}

/**
 * The versions of one thing, newest first, grouped by day. The three gaps are hatched dividers in their places, each with how long it lasted and nothing else (hover one for when, why, and that changes in it are unknown, not absent); the first
 * version was found after the app was closed, so it has a tilde in place of its time, a dashed sign, and the span it must have happened in in the tip. Enter chooses a row, Space marks it as end A and then B of a comparison.
 */
export const Versions = () => {
  const [selected, setSelected] = useState<string | undefined>('v6');
  const [compare, setCompare] = useState<HistoryCompare>([undefined, undefined]);
  return (
    <Stage>
      <HistoryList
        state="ready"
        aria-label="Versions of checkout-api-bz8lp"
        timeZone="UTC"
        rows={VERSIONS}
        selectedId={selected}
        onSelect={setSelected}
        compare={compare}
        onCompareChange={setCompare}
        onGapActivate={noop}
        note="Whole life"
      />
    </Stage>
  );
};

/** Two versions marked for a comparison: A is the first mark, B the second, and a third mark moves A. A mark pressed again is taken off, and Escape clears both. */
export const CompareMarks = () => {
  const [compare, setCompare] = useState<HistoryCompare>(['v6', 'v9']);
  return (
    <Stage>
      <HistoryList
        state="ready"
        aria-label="Versions of checkout-api-bz8lp"
        timeZone="UTC"
        rows={VERSIONS}
        compare={compare}
        onCompareChange={setCompare}
      />
    </Stage>
  );
};

/** A change found after a gap has no time: a tilde, a dashed sign, and the span it must have happened in in the tip of the tilde and in the name of the row. It sits at the gap, never at a time. */
export const FoundAfterGap = () => (
  <Stage>
    <HistoryList
      state="ready"
      aria-label="Versions of checkout-api-bz8lp"
      timeZone="UTC"
      rows={VERSIONS.slice(0, 4)}
      onSelect={noop}
    />
  </Stage>
);

const CHANGED_ONLY: readonly HistoryRow[] = [
  {
    kind: 'change',
    id: 'k3',
    at: at('2026-12-04T14:19:41Z'),
    change: 'updated',
    title: 'Changed',
    showTitle: false,
    chips: [
      { text: 'Status Pending \u2192 Running', tone: 'changed' },
      { text: 'Label tier added', tone: 'added' },
    ],
  },
  {
    kind: 'change',
    id: 'k2',
    at: at('2026-12-04T14:19:03Z'),
    change: 'updated',
    title: 'Changed',
    showTitle: false,
    chips: [{ text: 'Restarts 0 \u2192 1', tone: 'changed' }],
  },
  {
    kind: 'change',
    id: 'k1',
    at: at('2026-12-04T14:19:02Z'),
    change: 'first-seen',
    title: 'First recorded',
    chips: [{ text: 'Labels 2', tone: 'info' }],
  },
];

/**
 * A version whose rail sign (`≠`) and chips already say what its headline says (`Changed`) sets `showTitle: false`: the chips are the row's content and the headline is left out of the sight, while it stays the accessible name of the row and in its copy. A row that is an
 * event (first recorded, removed) keeps its words.
 */
export const ChipsAsContent = () => (
  <Stage>
    <HistoryList
      state="ready"
      aria-label="Versions of checkout-api-bz8lp"
      timeZone="UTC"
      rows={CHANGED_ONLY}
      onSelect={noop}
    />
  </Stage>
);

const REMOVED: readonly HistoryRow[] = [
  {
    kind: 'change',
    id: 'r3',
    at: at('2026-12-04T14:24:33Z'),
    change: 'removed',
    title: 'Removed',
    chips: [{ text: 'Lived 3 d 3 h', tone: 'info' }],
  },
  {
    kind: 'change',
    id: 'r2',
    at: at('2026-12-04T14:24:03Z'),
    change: 'updated',
    title: 'Terminating',
    chips: [{ text: 'Status Running \u2192 Terminating', tone: 'changed' }],
  },
  {
    kind: 'change',
    id: 'r1',
    at: at('2026-12-01T10:31:02Z'),
    change: 'created',
    title: 'Created',
    chips: [{ text: '+ owned by checkout-api', tone: 'info' }],
  },
];

/** The history of a thing that was removed: the newest row is "Removed". No row offers to open the thing, because it cannot be opened. */
export const Removed = () => (
  <Stage>
    <HistoryList
      state="ready"
      aria-label="Versions of checkout-api-2xk4q"
      timeZone="UTC"
      rows={REMOVED}
      selectedId="r3"
      onSelect={noop}
    />
  </Stage>
);

const FIRST_SEEN: readonly HistoryRow[] = [
  {
    kind: 'change',
    id: 'f2',
    at: at('2026-11-24T09:12:40Z'),
    change: 'updated',
    title: 'Scaled',
    chips: [{ text: 'Replicas 3 \u2192 4', tone: 'changed' }],
  },
  {
    kind: 'change',
    id: 'f1',
    at: at('2026-11-23T11:40:05Z'),
    change: 'first-seen',
    title: 'First seen',
    chips: [{ text: 'When history started', tone: 'muted' }],
  },
  {
    kind: 'start',
    id: 'start',
    at: at('2026-11-23T11:40:05Z'),
    text: 'Older history was removed to keep 14 days.',
  },
];

/**
 * The start of the history is a row of its own, at the oldest end, and says that nothing before it was recorded. The first thing recorded says "first seen", never
 * "created": it may be older than the history.
 */
export const HistoryStarts = () => (
  <Stage>
    <HistoryList
      state="ready"
      aria-label="Versions of checkout-api"
      timeZone="UTC"
      rows={FIRST_SEEN}
      onSelect={noop}
    />
  </Stage>
);

/** The first read: static bars in the shape of the rows, after 250 ms. The footer says it is reading, and nothing is announced until the rows arrive. */
export const Loading = () => (
  <Stage>
    <HistoryList state="loading" aria-label="Versions of checkout-api-bz8lp" />
  </Stage>
);

/** Nothing was observed, and the caller says why. Not the same as the next example: not seeing a change does not mean nothing happened. */
export const EmptyNotObserved = () => (
  <Stage>
    <HistoryList
      state="empty"
      why="not-observed"
      aria-label="Versions of checkout-api-bz8lp"
      title="Nothing was observed in this window"
      text="The app was closed. That doesn’t mean nothing changed."
      action={{ label: 'Go to Nov 27, 18:02', onSelect: noop }}
    />
  </Stage>
);

/** Everything was observed and nothing changed. A real answer: the caller may give it only when the whole window was seen and nothing was left out. */
export const EmptyObserved = () => (
  <Stage>
    <HistoryList
      state="empty"
      why="observed"
      aria-label="Versions of checkout-api-bz8lp"
      title="No changes in this window"
      text="Every moment of it was observed, and none showed a change."
      action={{ label: 'Widen the window', onSelect: noop }}
    />
  </Stage>
);

/** The window starts before the history does. */
export const EmptyBeforeStart = () => (
  <Stage>
    <HistoryList
      state="empty"
      why="before-start"
      aria-label="Versions of checkout-api-bz8lp"
      title="No history for this time"
      text="Move the time forward to Nov 23, 11:40 or later."
      action={{ label: 'Go to start of history', onSelect: noop }}
    />
  </Stage>
);

/** A surface that carries no prose gives a title and an action and no sentence: the glyph says which empty it is, and the words of the sentence are the caller's tip. */
export const EmptyWithoutText = () => (
  <Stage>
    <HistoryList
      state="empty"
      why="not-observed"
      aria-label="Versions of checkout-api-bz8lp"
      title="Not observed"
      action={{ label: 'Go to start', onSelect: noop }}
    />
  </Stage>
);

/** A read failed: one notice in the list's place, with its title, what went wrong when the caller says it, and a way to try again. Never an empty list, and the rows it replaces are gone. */
export const Failed = () => {
  const [failed, setFailed] = useState(true);
  return (
    <Stage>
      {failed ? (
        <HistoryList
          state="failed"
          aria-label="Versions of checkout-api-bz8lp"
          message="The read took longer than 5 s and was stopped."
          onRetry={() => {
            setFailed(false);
          }}
        />
      ) : (
        <HistoryList
          state="ready"
          aria-label="Versions of checkout-api-bz8lp"
          timeZone="UTC"
          rows={VERSIONS.slice(5)}
          onSelect={noop}
        />
      )}
    </Stage>
  );
};

/**
 * The list holds part of what exists: the footer says how many are shown and how many exist at least, and Load more asks for the next rows (so does End at the last
 * row). Here they are read at once; a real list shows Load more as busy while they are on their way.
 */
export const Truncated = () => {
  const [count, setCount] = useState(5);
  const shown = VERSIONS.slice(0, count);
  return (
    <Stage>
      <HistoryList
        state="ready"
        aria-label="Versions of checkout-api-bz8lp"
        timeZone="UTC"
        rows={shown}
        onSelect={noop}
        truncated={
          count >= VERSIONS.length
            ? undefined
            : {
                atLeast: 40,
                onLoadMore: () => {
                  setCount((previous) => previous + 3);
                },
                advice: { label: 'Narrow the window', onSelect: noop },
              }
        }
      />
    </Stage>
  );
};

const DETAILED: readonly HistoryRow[] = [
  {
    kind: 'change',
    id: 'd2',
    at: at('2026-12-04T14:26:11Z'),
    change: 'updated',
    title: 'Rollout finished',
    detail: 'All 4 replicas are running version 2.15.0.',
    chips: [{ text: 'Updated 2 \u2192 3', tone: 'changed' }],
    visual: { fallback: 'layers' },
  },
  {
    kind: 'change',
    id: 'd1',
    at: at('2026-12-04T14:18:02Z'),
    change: 'updated',
    title: 'Spec changed',
    detail: 'The image and two labels changed.',
    chips: [
      { text: 'Image', tone: 'changed' },
      { text: 'Labels', tone: 'changed' },
      { text: 'Relationships', tone: 'info' },
    ],
    visual: { fallback: 'layers' },
  },
];

/** Comfortable rows put the headline, the detail and the chips on lines of their own and draw the glyph of what the row is. The default for versions is dense. */
export const Comfortable = () => (
  <Stage>
    <HistoryList
      state="ready"
      aria-label="Versions of checkout-api"
      timeZone="UTC"
      density="comfortable"
      rows={DETAILED}
      selectedId="d1"
      onSelect={noop}
    />
  </Stage>
);

/** Times are read in the zone the caller gives: the same instants as the first example, in Chicago. The day a row is grouped under follows the zone. */
export const InAnotherZone = () => (
  <Stage>
    <HistoryList
      state="ready"
      aria-label="Versions of checkout-api-bz8lp"
      timeZone="America/Chicago"
      rows={VERSIONS}
      onSelect={noop}
    />
  </Stage>
);

/** Four thousand versions: only the rows in view are mounted, and the day header of the first row in view stays at the top while its day scrolls. */
export const Thousands = () => {
  const [rows] = useState(() => {
    const made: HistoryRow[] = [];
    const start = Date.parse('2026-12-07T11:00:00Z');
    for (let index = 0; index < 4000; index += 1) {
      const kind = index % 7;
      const time = instantFromDate(new Date(start - index * 1_700_000));
      if (index > 0 && index % 400 === 0) {
        made.push({
          kind: 'gap',
          id: `gap-${String(index)}`,
          span: { from: instantFromDate(new Date(start - index * 1_700_000 - 900_000)), to: time },
          reason: 'The connection was lost.',
        });
      }

      made.push({
        kind: 'change',
        id: `v${String(index)}`,
        at: time,
        change: kind === 0 ? 'created' : 'updated',
        title: kind === 0 ? 'Created' : kind % 2 === 0 ? 'Scaled' : 'Labels changed',
        chips: [{ text: `Version ${String(4000 - index)}`, tone: 'info' }],
      });
    }

    return made;
  });
  return (
    <Stage>
      <HistoryList
        state="ready"
        aria-label="Versions of checkout-api"
        timeZone="UTC"
        rows={rows}
        onSelect={noop}
        note="Whole life"
      />
    </Stage>
  );
};
