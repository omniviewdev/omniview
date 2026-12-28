import { Fragment, useMemo, type KeyboardEvent } from 'react';
import { HandleLabel } from './HandleLabel';
import { estimateLabelWidth, placeLabels } from './labels';
import { xOf } from './scale';
import { useStrip } from './stripContext';
import styles from './TimeAxis.module.css';

export type WindowEndName = 'from' | 'to';

/** One grip of the window, with how a screen reader reads it. */
export type WindowEnd = {
  readonly end: WindowEndName;
  readonly name: string;
  readonly shown: bigint;
  readonly valueText: string;
  readonly index: number;
  readonly lastIndex: number;
};

export type WindowHandlesProps = {
  readonly ends: readonly WindowEnd[];
  /** The text over the window: both ends and how long it is. */
  readonly labelText: string;
  readonly note: string | undefined;
  /** The window is being moved and not read yet: the lines of its grips are dashed. */
  readonly previewing: boolean;
  readonly describedBy: string;
  readonly onKeyDown: (end: WindowEndName, event: KeyboardEvent<HTMLElement>) => void;
};

/**
 * What stands over the strip for the window: the time outside it dimmed, the time inside tinted, a line and a grip at each end, and one label
 * over the window that says both ends and its length. Each grip is a slider (a window has two Tab stops), and a press between the grips takes
 * the whole window.
 */
export function WindowHandles({
  ends,
  labelText,
  note,
  previewing,
  describedBy,
  onKeyDown,
}: WindowHandlesProps) {
  const { scale } = useStrip();
  const width = scale.width;
  const pixel = (at: bigint) => Math.min(Math.max(xOf(scale, at), 0), width);
  const start = ends.find((end) => end.end === 'from');
  const finish = ends.find((end) => end.end === 'to');
  const left = start === undefined ? 0 : pixel(start.shown);
  const right = finish === undefined ? width : pixel(finish.shown);
  const center = useMemo(
    () =>
      placeLabels(
        [
          {
            center: (left + right) / 2,
            width:
              estimateLabelWidth(labelText) +
              (note === undefined ? 0 : estimateLabelWidth(note) - 8),
          },
        ],
        width,
      )[0] ?? (left + right) / 2,
    [left, right, labelText, note, width],
  );
  return (
    <>
      <div className={styles.outside} style={{ '--_span': `${left}px` }} />
      <div
        className={styles.outside}
        style={{ '--_from': `${right}px`, '--_span': `${Math.max(width - right, 0)}px` }}
      />
      <div
        className={styles.brush}
        data-ov-part="window"
        style={{ '--_from': `${left}px`, '--_span': `${Math.max(right - left, 0)}px` }}
      />
      {ends.map((handle) => (
        <Fragment key={handle.end}>
          <div
            className={styles.handle}
            data-ov-handle={handle.end}
            data-ov-previewing={previewing ? 'true' : undefined}
            style={{ '--_x': `${pixel(handle.shown)}px` }}
          >
            <span className={styles.line} />
            <div
              role="slider"
              tabIndex={0}
              className={styles.windowGrip}
              data-ov-end={handle.end}
              aria-label={handle.name}
              aria-orientation="horizontal"
              aria-valuemin={0}
              aria-valuemax={handle.lastIndex}
              aria-valuenow={handle.index}
              aria-valuetext={handle.valueText}
              aria-describedby={describedBy}
              onKeyDown={(event) => {
                onKeyDown(handle.end, event);
              }}
            >
              <span className={styles.grip} />
              <span className={styles.grip} />
            </div>
          </div>
        </Fragment>
      ))}
      <div data-ov-part="labels" aria-hidden="true">
        <span className={styles.labelSlot} style={{ '--_x': `${center}px` }}>
          <HandleLabel note={note}>{labelText}</HandleLabel>
        </span>
      </div>
    </>
  );
}
