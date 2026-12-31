import { Avatar, Button, IconButton, SectionCard, StatusMark, Text } from '@omniviewdev/kit';
import { useLayoutEffect, useRef, useState } from 'react';
import type { Need } from './needs';
import styles from './Home.module.css';

// The part of Home that says what waits for the person. A line that comes while it is there stands below the others. While the pointer is over the parts nothing moves: what comes waits behind a number in the heading, and what goes keeps its place and says what became of it.

/** The most lines that are drawn before the person asks for all. */
const MOST = 5;

/** A line where it stands. `gone`: it waits no longer, and why. */
export type Line = Need & { readonly gone?: string | undefined };
/** What a line says that the person put away, and one that is solved: neither is said otherwise later. */
export const DISMISSED = 'Dismissed';
const LAST: readonly unknown[] = [DISMISSED, 'Done'];
export type StandingNeeds = {
  /** Those that are drawn. */
  readonly lines: readonly Line[];
  /** How many wait, those that are not drawn among them. */
  readonly count: number;
  readonly hidden: number;
  readonly showAll: () => void;
};

function ended(line: Line, whyGone: (need: Need) => string): Line {
  const gone = LAST.includes(line.gone) ? line.gone : whyGone(line);
  return gone === line.gone ? line : { ...line, gone };
}

/** The lines in the order in which they came. `isPointed`: the pointer is where a line that leaves would move another one under it. */
export function useStandingNeeds(
  needs: readonly Need[],
  isPointed: boolean,
  whyGone: (need: Need) => string,
): StandingNeeds {
  const [stood, setStood] = useState<{ readonly lines: readonly Line[]; readonly room: number }>({
    lines: [],
    room: 0,
  });
  const there = new Map(needs.map((need) => [need.id, need]));
  const kept = stood.lines.flatMap((line): Line[] => {
    const now = there.get(line.id);
    return now !== undefined ? [now] : isPointed ? [ended(line, whyGone)] : [];
  });
  const known = new Set(kept.map(({ id }) => id));
  const lines = [...kept, ...needs.filter(({ id }) => !known.has(id))];
  const room = Math.min(
    isPointed && stood.lines.length > 0 ? stood.room : Math.max(stood.room, MOST),
    lines.length,
  );
  if (
    room !== stood.room ||
    lines.length !== stood.lines.length ||
    lines.some((line, at) => line !== stood.lines[at])
  ) {
    setStood({ lines, room });
  }

  return {
    lines: lines.slice(0, room),
    count: needs.length,
    hidden: lines.length - room,
    showAll: () => {
      setStood({ lines, room: lines.length });
    },
  };
}

export function NeedsYou({
  needs: { lines, count, hidden, showAll },
  onAct,
  onDismiss,
}: {
  readonly needs: StandingNeeds;
  readonly onAct: (need: Need) => void;
  /** Absent: nothing can be put away. */
  readonly onDismiss?: ((need: Need) => void) | undefined;
}) {
  const list = useRef<HTMLUListElement>(null);
  /** The line that has the focus, and where it stood. */
  const held = useRef<{ readonly id: string; readonly at: number }>(undefined);
  useLayoutEffect(() => {
    const had = held.current;
    if (had === undefined || document.activeElement !== document.body) {
      return;
    }

    // To the line and not to its button: the next Enter does nothing that nobody chose.
    const rows = [...(list.current?.querySelectorAll<HTMLElement>('[data-need]') ?? [])];
    const waiting = rows.filter(
      (row) => row.dataset.gone === undefined && row.dataset.need !== had.id,
    );
    held.current = undefined;
    (waiting.find((row) => rows.indexOf(row) >= had.at) ?? waiting.at(-1) ?? rows.at(0))?.focus();
  }, [lines]);
  return (
    <section
      aria-label="Needs you"
      data-home-part="needs"
      onFocus={({ target }) => {
        const id = target.closest<HTMLElement>('[data-need]')?.dataset.need;
        held.current =
          id === undefined ? undefined : { id, at: lines.findIndex((line) => line.id === id) };
      }}
      onBlur={({ target }) => {
        // One that left with its line is not one that the person moved.
        if (target.isConnected) {
          held.current = undefined;
        }
      }}
    >
      <SectionCard
        title="Needs you"
        count={count}
        actions={
          hidden === 0 ? undefined : (
            // Of the size that makes the heading no higher: the lines below it are under the pointer.
            <Button size="row" variant="ghost" onClick={showAll}>
              {`${String(hidden)} more`}
            </Button>
          )
        }
      >
        {/* WebKit does not say a list without its marks as one, unless it is told. */}
        <ul ref={list} role="list" className={styles.needs}>
          {lines.map((line) => (
            <li
              key={line.id}
              className={styles.need}
              data-need={line.id}
              data-gone={line.gone === undefined ? undefined : ''}
              tabIndex={-1}
            >
              {line.identity === undefined ? (
                <StatusMark role="attention" />
              ) : (
                <Avatar identity={line.identity} size={20} />
              )}
              <span className={styles.text}>
                <span
                  className={line.detail === undefined ? undefined : styles.line}
                  data-ov-clip=""
                >
                  <Text variant="title" tone={line.gone === undefined ? undefined : 'muted'}>
                    {line.text}
                  </Text>
                </span>{' '}
                {line.detail === undefined ? null : (
                  <span className={styles.line} data-ov-clip="">
                    <Text variant="caption" tone="muted">
                      {line.detail}
                    </Text>
                  </span>
                )}
              </span>
              {line.why === undefined || line.why === '' ? null : (
                <span className={styles.why} data-ov-clip="">
                  <Text variant="caption">{line.why}</Text>
                </span>
              )}
              {line.gone === undefined ? (
                <span className={styles.press}>
                  <Button
                    size="compact"
                    busy={line.busy}
                    description={line.text}
                    onClick={() => {
                      if (line.busy !== true) {
                        onAct(line);
                      }
                    }}
                  >
                    {line.verb}
                  </Button>
                  {line.away === undefined || onDismiss === undefined ? null : (
                    <IconButton
                      icon="close"
                      label={`Dismiss ${line.text}`}
                      size="row"
                      variant="ghost"
                      onClick={() => {
                        onDismiss(line);
                      }}
                    />
                  )}
                </span>
              ) : (
                <Text tone="muted">{line.gone}</Text>
              )}
            </li>
          ))}
        </ul>
      </SectionCard>
    </section>
  );
}
