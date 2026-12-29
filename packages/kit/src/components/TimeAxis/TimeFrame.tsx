import { useCallback, useId, useMemo, useState, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Badge } from '../Badge';
import { Icon } from '../Icon';
import { IconButton } from '../IconButton';
import type { BusyRow, ListRow, ReadoutMark } from './describe';
import styles from './TimeAxis.module.css';
import type { TimeSize } from './types';
import { WORDS } from './words';

/** Under this many pixels the row of controls gives up its buttons for a select and a key button. */
export const NARROW_BELOW = 480;

/** The ref callback that keeps the width of its element: attach it with `ref`. */
export type WidthObserver = (node: HTMLDivElement | null) => (() => void) | undefined;

/** The width of an element, kept as it is resized. The first width is read as the element is attached, so the first paint has it. */
export function useElementWidth(): readonly [WidthObserver, number] {
  const [width, setWidth] = useState(0);
  const observe = useCallback<WidthObserver>((node) => {
    if (node === null) {
      return undefined;
    }

    setWidth(node.getBoundingClientRect().width);
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const observer = new ResizeObserver((entries) => {
      const next = entries[0]?.contentRect.width;
      if (next !== undefined) {
        setWidth(next);
      }
    });
    observer.observe(node);
    return () => {
      observer.disconnect();
    };
  }, []);
  return [observe, width] as const;
}

export type FrameIds = { readonly description: string; readonly list: string };

/** The ids the frame wires together: the summary a handle is described by, and the list the key's button opens. */
export function useFrameIds(): FrameIds {
  const base = useId();
  return useMemo(() => ({ description: `${base}-description`, list: `${base}-list` }), [base]);
}

export type FrameState = 'ready' | 'loading' | 'unknown' | 'disabled' | 'unavailable';

/** The readout: what is chosen, then what is known about it. `busy` replaces the second part with the word that a read is under way. */
export type ReadoutView = {
  readonly title: string;
  readonly detail: string;
  readonly busy: boolean;
  /** Following now: the readout leads with the live dot, which pulses; `liveDetail` is what follows its name in the tip (`Following now \u00b7 Updated Dec 4, 14:20:07`): the moment what is shown is as of. */
  readonly live?: boolean | undefined;
  readonly liveDetail?: string | undefined;
  /** What else is known about the time, as marks after it: a time that was observed has none. */
  readonly marks?: readonly ReadoutMark[] | undefined;
};

export type FrameProps = {
  readonly part: 'time-axis' | 'time-range';
  readonly label: string;
  readonly size: TimeSize;
  readonly narrow: boolean;
  readonly state: FrameState;
  readonly rootRef: WidthObserver;
  readonly ids: FrameIds;
  readonly collapsed: boolean;
  readonly onCollapsedChange: ((collapsed: boolean) => void) | undefined;
  /** Before the readout: the step buttons. */
  readonly start: ReactNode;
  readonly readout: ReadoutView;
  /** After the readout: the controls of the row. */
  readonly end: ReactNode;
  /** What the key button opens, for a row too short for it all. `undefined`: no key button. */
  readonly details: ReactNode;
  /** The strip and its handles. */
  readonly strip: ReactNode;
  /** The list, when it was asked for. */
  readonly list: ReactNode;
  /** The summary a handle is described by. */
  readonly description: string;
  /** What a live region says after a commit. */
  readonly announcement: string;
  readonly rest: DataAttributes;
};

/**
 * The frame the time axis and the window share: the group that names the control, the controls row (steps, readout, the row's own
 * controls, the options button, the show-and-hide button), the strip, the list on request, and the two texts for assistive technology
 * (the summary a handle is described by, and the polite live region that speaks after a commit). The strip carries no key: what its
 * hatches and bars mean is the tip of each and the page's one details popover.
 */
export function TimeFrame({
  part,
  label,
  size,
  narrow,
  state,
  rootRef,
  ids,
  collapsed,
  onCollapsedChange,
  start,
  readout,
  end,
  details,
  strip,
  list,
  description,
  announcement,
  rest,
}: FrameProps) {
  const [open, setOpen] = useState(false);
  return (
    <div
      {...dataAttributes(rest)}
      ref={rootRef}
      role="group"
      aria-label={label}
      aria-describedby={ids.description}
      aria-busy={readout.busy || state === 'loading' ? 'true' : undefined}
      className={styles.root}
      data-ov-part={part}
      data-ov-size={size}
      data-ov-state={state}
      data-ov-narrow={narrow ? 'true' : undefined}
      data-ov-collapsed={collapsed ? 'true' : undefined}
    >
      <div className={styles.controls} data-ov-part="controls">
        {collapsed ? null : start}
        <span className={styles.readout} data-ov-part="readout">
          {readout.live === true ? (
            <Badge
              icon="dot"
              pulse
              tone="success"
              label={
                readout.liveDetail === undefined
                  ? WORDS.followingNow
                  : `${WORDS.followingNow} \u00b7 ${readout.liveDetail}`
              }
            />
          ) : null}
          <span className={styles.title}>{readout.title}</span>
          <span className={styles.detail}>
            {readout.busy ? (
              <span className={styles.reading}>
                <Icon name="loader" size={12} />
                {WORDS.reading}
              </span>
            ) : (
              readout.detail
            )}
          </span>
          {(readout.marks ?? []).map((mark) => (
            <Badge
              key={mark.label}
              icon={mark.icon}
              count={mark.count}
              tone={mark.tone}
              label={mark.label}
              description={mark.detail}
            />
          ))}
        </span>
        <span className={styles.end}>
          {collapsed ? null : end}
          {collapsed || details === undefined ? null : (
            <IconButton
              icon="sliders-horizontal"
              label={WORDS.timeOptions}
              variant="ghost"
              pressed={open}
              onClick={() => {
                setOpen(!open);
              }}
            />
          )}
          {onCollapsedChange === undefined ? null : (
            <IconButton
              icon={collapsed ? 'chevron-up' : 'chevron-down'}
              label={collapsed ? WORDS.showStrip : WORDS.hideStrip}
              variant="ghost"
              onClick={() => {
                onCollapsedChange(!collapsed);
              }}
            />
          )}
        </span>
      </div>
      {collapsed ? null : (
        <>
          {open && details !== undefined ? (
            <div className={styles.details} data-ov-part="details">
              {details}
            </div>
          ) : null}
          {strip}
          {list}
        </>
      )}
      <div id={ids.description} className={styles.hidden}>
        {description}
      </div>
      <div role="status" className={styles.hidden}>
        {announcement}
      </div>
    </div>
  );
}

/** The coverage and the busiest times as two tables: the same facts the strip draws, for a person who asked for them as a list. */
export function ListRegion({
  id,
  coverage,
  busiest,
}: {
  readonly id: string;
  readonly coverage: readonly ListRow[];
  readonly busiest: readonly BusyRow[];
}) {
  return (
    <div
      id={id}
      className={styles.list}
      role="region"
      aria-label={WORDS.listOfFacts}
      data-ov-part="list"
    >
      {coverage.length === 0 ? null : (
        <table className={styles.table}>
          <caption>{WORDS.coverageTable}</caption>
          <thead>
            <tr>
              <th scope="col">{WORDS.columnRange}</th>
              <th scope="col">{WORDS.columnState}</th>
              <th scope="col">{WORDS.columnLength}</th>
              <th scope="col">{WORDS.columnNote}</th>
            </tr>
          </thead>
          <tbody>
            {coverage.map((row, index) => (
              <tr key={index}>
                <td>{row.range}</td>
                <td>{row.state}</td>
                <td>{row.duration}</td>
                <td>{row.note}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {busiest.length === 0 ? null : (
        <table className={styles.table}>
          <caption>{WORDS.busiestTable}</caption>
          <thead>
            <tr>
              <th scope="col">{WORDS.columnRange}</th>
              <th scope="col">{WORDS.columnChanges}</th>
            </tr>
          </thead>
          <tbody>
            {busiest.map((row, index) => (
              <tr key={index}>
                <td>{row.range}</td>
                <td>{row.count}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
