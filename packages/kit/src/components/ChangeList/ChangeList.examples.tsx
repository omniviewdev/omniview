import {
  ChangeList,
  instantFromDate,
  VisualSourceProvider,
  type ChangeListRow,
  type TileVisual,
  type VisualSource,
} from '@omniviewdev/kit';
import { useState, type ReactNode } from 'react';
import styles from './ChangeList.examples.module.css';

const noop = () => undefined;

/** The instant of a time in UTC, as the kit takes it: `instantFromDate` converts a `Date` (decimal microseconds since the epoch, as text). */
const at = (iso: string) => instantFromDate(new Date(iso));

// The window's visual source, as the host holds it: the glyph and the colour of each kind of thing, by the key of its type. The rows name the keys; a row that
// has no visual in the source draws its fallback glyph. The data is neutral: the changes of a service and what it runs, on two days.
const VISUALS: Readonly<Record<string, TileVisual>> = {
  'type:deployment': { icon: 'layers', tone: 'purple' },
  'type:worker': { icon: 'box', tone: 'teal' },
  'type:secret': { icon: 'key-round', tone: 'neutral' },
  'type:service': { icon: 'network', tone: 'blue' },
};
const source: VisualSource = { get: (key) => VISUALS[key], subscribe: () => () => undefined };

/** A pane of the window: the box the list fills, with the window's visual source around it. */
function Stage({
  children,
  narrow = false,
}: {
  readonly children: ReactNode;
  readonly narrow?: boolean;
}) {
  return (
    <VisualSourceProvider source={source}>
      <div className={styles.stage} data-narrow={narrow ? '' : undefined}>
        {children}
      </div>
    </VisualSourceProvider>
  );
}

const CHANGES: readonly ChangeListRow[] = [
  {
    kind: 'change',
    id: 'c8',
    between: { from: at('2026-12-04T16:22:00Z'), to: at('2026-12-04T16:49:00Z') },
    change: 'updated',
    subject: { type: 'Worker', name: '\u2026-bz8lp' },
    chips: [{ text: 'Restarts 1 \u2192 2', tone: 'changed' }],
    visual: { type: 'type:worker', fallback: 'box' },
  },
  {
    kind: 'gap',
    id: 'g1',
    span: { from: at('2026-12-04T16:22:00Z'), to: at('2026-12-04T16:49:00Z') },
    reason: 'The connection was lost.',
  },
  {
    kind: 'change',
    id: 'c7',
    at: at('2026-12-04T14:24:33Z'),
    change: 'removed',
    subject: { type: 'Worker', name: '\u2026-2xk4q' },
    detail: 'Was running for 3 d 3 h',
    visual: { type: 'type:worker', fallback: 'box' },
  },
  {
    kind: 'change',
    id: 'c6',
    at: at('2026-12-04T14:18:02Z'),
    change: 'updated',
    subject: { type: 'Deployment', name: 'checkout-api' },
    chips: [
      { text: 'Image 2.14.0 \u2192 2.15.0', tone: 'changed' },
      { text: 'Labels 3', tone: 'changed' },
    ],
    visual: { type: 'type:deployment', fallback: 'layers' },
  },
  {
    kind: 'change',
    id: 'c5',
    at: at('2026-12-04T14:15:40Z'),
    change: 'created',
    subject: { type: 'Secret', name: 'checkout-api-db' },
    detail: 'Recorded by name only',
    visual: { type: 'type:secret', fallback: 'key-round' },
  },
  {
    kind: 'change',
    id: 'c4',
    at: at('2026-12-03T22:03:10Z'),
    change: 'relationship',
    subject: { type: 'Service', name: 'checkout' },
    chips: [{ text: '+ routes to checkout-api', tone: 'added' }],
    visual: { type: 'type:service', fallback: 'network' },
  },
  {
    kind: 'change',
    id: 'c3',
    at: at('2026-12-03T09:41:55Z'),
    change: 'updated',
    subject: { type: 'Deployment', name: 'checkout-api' },
    detail: 'Rollout finished',
    chips: [
      { text: 'Updated 2 \u2192 3', tone: 'changed' },
      { text: 'Replicas 4 \u2192 3', tone: 'changed' },
    ],
    visual: { type: 'type:deployment', fallback: 'layers' },
  },
  {
    kind: 'change',
    id: 'c2',
    at: at('2026-12-03T09:35:20Z'),
    change: 'created',
    subject: { type: 'Worker', name: '\u2026-m4v2r' },
    detail: 'Scheduled to ip-10-0-4-52',
    visual: { type: 'type:worker', fallback: 'box' },
  },
  {
    kind: 'change',
    id: 'c1',
    at: at('2026-12-03T09:30:04Z'),
    change: 'created',
    subject: { type: 'Worker', name: '\u2026-t6k9x' },
    detail: 'Scheduled to ip-10-0-5-8',
    visual: { type: 'type:worker', fallback: 'box' },
  },
];

/**
 * The changes of many things in a window, newest first, grouped by day. A kind glyph from the window's visual source, the kind in bold and the name; a gap in its
 * place (a hatched divider with how long it lasted; hover it for when, why, and that changes in it are unknown, not absent); a change found after the gap, with a tilde in place of its time. Up and Down move one row, and the gap takes the
 * focus so that it is read; Enter on it asks to move the time to the start of the gap.
 */
export const Changes = () => {
  const [selected, setSelected] = useState<string | undefined>('c6');
  return (
    <Stage>
      <ChangeList
        state="ready"
        aria-label="Changes between Dec 3, 00:00 and Dec 5, 00:00"
        timeZone="UTC"
        rows={CHANGES}
        selectedId={selected}
        onSelect={setSelected}
        onGapActivate={noop}
        note="Window: Dec 3 to Dec 4"
      />
    </Stage>
  );
};

/** Part of the window was not observed: the gap is kept in its place, and the change found after it has a tilde in place of its time, and the span in its tip. */
export const PartlyObserved = () => (
  <Stage>
    <ChangeList
      state="ready"
      aria-label="Changes between Dec 4, 00:00 and Dec 5, 00:00"
      timeZone="UTC"
      rows={CHANGES.slice(0, 4)}
      onSelect={noop}
      onGapActivate={noop}
    />
  </Stage>
);

/** Under 360 px the glyph and the second line drop out, and the headline and the chips share a line. The words stay, so no state is carried by position alone. */
export const Compact = () => (
  <Stage narrow>
    <ChangeList
      state="ready"
      aria-label="Changes between Dec 4, 00:00 and Dec 5, 00:00"
      timeZone="UTC"
      density="dense"
      rows={CHANGES.slice(0, 5)}
      onSelect={noop}
      onGapActivate={noop}
    />
  </Stage>
);

const FIRST: readonly ChangeListRow[] = [
  {
    kind: 'change',
    id: 'f2',
    at: at('2026-11-23T14:02:11Z'),
    change: 'updated',
    subject: { type: 'Deployment', name: 'checkout-api' },
    chips: [{ text: 'Image', tone: 'changed' }],
    visual: { type: 'type:deployment', fallback: 'layers' },
  },
  {
    kind: 'change',
    id: 'f1',
    at: at('2026-11-23T11:40:05Z'),
    change: 'first-seen',
    subject: { type: 'Deployment', name: 'checkout-api' },
    detail: 'First seen when history started',
    visual: { type: 'type:deployment', fallback: 'layers' },
  },
  {
    kind: 'start',
    id: 'start',
    at: at('2026-11-23T11:40:05Z'),
    text: 'Older history was removed to keep 14 days.',
  },
];

/** The window starts before the history does: the start of the history is a row at the oldest end, and the first thing recorded says "first seen", not "created". */
export const HistoryStarts = () => (
  <Stage>
    <ChangeList
      state="ready"
      aria-label="Changes between Nov 21, 00:00 and Nov 24, 00:00"
      timeZone="UTC"
      rows={FIRST}
      onSelect={noop}
    />
  </Stage>
);

/** The first read: static bars in the shape of the rows, after 250 ms. The footer says it is reading, and nothing is announced until the rows arrive. */
export const Loading = () => (
  <Stage>
    <ChangeList state="loading" aria-label="Changes between Dec 4, 00:00 and Dec 5, 00:00" />
  </Stage>
);

/** Nothing was observed in the window, and the caller says why. Not the same as the next example: not seeing a change does not mean nothing happened. */
export const EmptyNotObserved = () => (
  <Stage>
    <ChangeList
      state="empty"
      why="not-observed"
      aria-label="Changes between Nov 27, 19:00 and Nov 29, 19:00"
      title="Nothing was observed in this window"
      text="The app was closed. That doesn’t mean nothing changed."
      action={{ label: 'Go to Nov 27, 18:02', onSelect: noop }}
    />
  </Stage>
);

/** Everything was observed and nothing changed. A real answer: the caller may give it only when the whole window was seen and nothing was left out. */
export const EmptyObserved = () => (
  <Stage>
    <ChangeList
      state="empty"
      why="observed"
      aria-label="Changes between Dec 5, 04:00 and Dec 5, 10:00"
      title="No changes in this window"
      text="Every moment of it was observed, and none showed a change."
      action={{ label: 'Widen the window', onSelect: noop }}
    />
  </Stage>
);

/** The window starts before the history does. */
export const EmptyBeforeStart = () => (
  <Stage>
    <ChangeList
      state="empty"
      why="before-start"
      aria-label="Changes between Nov 20, 00:00 and Nov 21, 00:00"
      title="No history for this time"
      text="Move the time forward to Nov 23, 11:40 or later."
      action={{ label: 'Go to start of history', onSelect: noop }}
    />
  </Stage>
);

/** A read failed: one notice in the list's place, with what went wrong and a way to try again. Never an empty list, and the rows it replaces are gone. */
export const Failed = () => {
  const [failed, setFailed] = useState(true);
  return (
    <Stage>
      {failed ? (
        <ChangeList
          state="failed"
          aria-label="Changes between Dec 4, 00:00 and Dec 5, 00:00"
          message="The read took longer than 5 s and was stopped."
          onRetry={() => {
            setFailed(false);
          }}
        />
      ) : (
        <ChangeList
          state="ready"
          aria-label="Changes between Dec 4, 00:00 and Dec 5, 00:00"
          timeZone="UTC"
          rows={CHANGES.slice(0, 5)}
          onSelect={noop}
        />
      )}
    </Stage>
  );
};

/**
 * The list holds part of what exists: the footer says how many changes are shown and how many exist at least, in a warning colour, and offers more rows and the
 * caller's own advice. Here the next rows are read at once; a real list shows Load more as busy while they are on its way.
 */
export const Truncated = () => {
  const [count, setCount] = useState(5);
  return (
    <Stage>
      <ChangeList
        state="ready"
        aria-label="Changes between Dec 3, 00:00 and Dec 5, 00:00"
        timeZone="UTC"
        rows={CHANGES.slice(0, count)}
        onSelect={noop}
        truncated={{
          atLeast: 1204,
          onLoadMore: () => {
            setCount((previous) => Math.min(previous + 2, CHANGES.length));
          },
          advice: { label: 'Narrow the window', onSelect: noop },
        }}
      />
    </Stage>
  );
};

/**
 * Five thousand changes in a window of a few weeks: only the rows in view are mounted (a row may wrap to three lines, and a gap's words wrap at the width of the
 * pane, so each is measured as it mounts), and the day header of the first row in view stays at the top while its day scrolls. Press End to reach the last row at once.
 */
export const Thousands = () => {
  const [rows] = useState(() => {
    const kinds = [
      { type: 'Deployment', visual: 'type:deployment', glyph: 'layers' },
      { type: 'Worker', visual: 'type:worker', glyph: 'box' },
      { type: 'Secret', visual: 'type:secret', glyph: 'key-round' },
      { type: 'Service', visual: 'type:service', glyph: 'network' },
    ] as const;
    const made: ChangeListRow[] = [];
    const start = Date.parse('2026-12-07T11:00:00Z');
    for (let index = 0; index < 5000; index += 1) {
      const kind = kinds[index % kinds.length] ?? kinds[0];
      const time = start - index * 330_000;
      if (index > 0 && index % 500 === 0) {
        made.push({
          kind: 'gap',
          id: `gap-${String(index)}`,
          span: {
            from: instantFromDate(new Date(time - 1_800_000)),
            to: instantFromDate(new Date(time)),
          },
          reason: 'The connection was lost.',
        });
      }

      made.push({
        kind: 'change',
        id: `c${String(index)}`,
        at: instantFromDate(new Date(time)),
        change: index % 11 === 0 ? 'created' : index % 13 === 0 ? 'removed' : 'updated',
        subject: { type: kind.type, name: `${kind.type.toLowerCase()}-${String(5000 - index)}` },
        chips:
          index % 3 === 0
            ? [{ text: `Revision ${String(5000 - index)}`, tone: 'changed' }]
            : undefined,
        visual: { type: kind.visual, fallback: kind.glyph },
      });
    }

    return made;
  });
  return (
    <Stage>
      <ChangeList
        state="ready"
        aria-label="Changes between Nov 11, 00:00 and Dec 8, 00:00"
        timeZone="UTC"
        rows={rows}
        onSelect={noop}
        onGapActivate={noop}
        note="Window: 4 weeks"
      />
    </Stage>
  );
};
