import { Fragment, useMemo, type KeyboardEvent } from 'react';
import { HandleLabel, type HandleLabelTone } from './HandleLabel';
import { estimateLabelWidth, placeLabels } from './labels';
import { xOf } from './scale';
import { useStrip } from './stripContext';
import styles from './TimeAxis.module.css';
import type { TimeEnd } from './types';

/** One handle of the axis, with the words it says and how a screen reader reads it. */
export type AxisEnd = {
  readonly end: TimeEnd;
  readonly tone: HandleLabelTone;
  /** The letter of a handle in a comparison. */
  readonly marker: string | undefined;
  /** The handle's accessible name. */
  readonly name: string;
  /** Where the handle is drawn: the preview while there is one. */
  readonly shown: bigint;
  /** Where the caller has it. */
  readonly committed: bigint;
  /** The pill over the handle is drawn: while the handle is moved away from the time the caller has, and where nothing else says the time. At rest beside a readout that says it, it would say it twice. */
  readonly labelled: boolean;
  /** The text of the label over the handle. */
  readonly labelText: string;
  /** The text of the label over the place it was read at, while the handle is moved away from it. */
  readonly ghostText: string;
  /** A note on the label while the handle is being moved: how to read what it shows. */
  readonly note: string | undefined;
  readonly valueText: string;
  /** The slider value: how many steps from the start of the range. */
  readonly index: number;
  readonly lastIndex: number;
};

export type AxisHandlesProps = {
  readonly ends: readonly AxisEnd[];
  readonly describedBy: string;
  readonly onKeyDown: (end: TimeEnd, event: KeyboardEvent<HTMLElement>) => void;
};

type Slot = {
  readonly key: string;
  readonly center: number;
  readonly text: string;
  readonly marker: string | undefined;
  readonly tone: HandleLabelTone;
  readonly note: string | undefined;
};

/**
 * What stands over the strip for the axis: a line, a thumb and a label for each handle, and for a comparison the time between them. A
 * handle that is being moved is drawn at the preview with a dashed line, and the place it was read at stays as a plain line with its own
 * label. The thumb is the one focus target of its handle: a slider whose value is the step it is on and whose text is the time in words.
 */
export function AxisHandles({ ends, describedBy, onKeyDown }: AxisHandlesProps) {
  const { scale } = useStrip();
  const width = scale.width;
  const placed = useMemo(() => {
    const pixel = (at: bigint) => Math.min(Math.max(xOf(scale, at), 0), width);
    const slots: Slot[] = [];
    for (const handle of ends) {
      if (handle.labelled) {
        slots.push({
          key: handle.end,
          center: pixel(handle.shown),
          text: handle.labelText,
          marker: handle.marker,
          tone: handle.tone,
          note: handle.note,
        });
      }

      if (handle.shown !== handle.committed) {
        slots.push({
          key: `${handle.end}-read`,
          center: pixel(handle.committed),
          text: handle.ghostText,
          marker: handle.marker,
          tone: handle.tone,
          note: undefined,
        });
      }
    }

    const centers = placeLabels(
      slots.map((slot) => ({
        center: slot.center,
        width:
          estimateLabelWidth(slot.text) +
          (slot.marker === undefined ? 0 : 14) +
          (slot.note === undefined ? 0 : estimateLabelWidth(slot.note) - 8),
      })),
      width,
    );
    return {
      slots: slots.map((slot, index) => ({ ...slot, left: centers[index] ?? slot.center })),
      pixel,
    };
  }, [ends, scale, width]);

  const first = ends[0];
  const second = ends[1];
  const between =
    first === undefined || second === undefined
      ? undefined
      : {
          from: Math.min(placed.pixel(first.shown), placed.pixel(second.shown)),
          to: Math.max(placed.pixel(first.shown), placed.pixel(second.shown)),
        };
  return (
    <>
      {between === undefined ? null : (
        <div
          className={styles.between}
          style={{ '--_from': `${between.from}px`, '--_span': `${between.to - between.from}px` }}
        />
      )}
      {ends.map((handle) => {
        const previewing = handle.shown !== handle.committed;
        return (
          <Fragment key={handle.end}>
            {previewing ? (
              <div
                className={styles.ghost}
                data-ov-tone={handle.tone}
                style={{ '--_x': `${placed.pixel(handle.committed)}px` }}
              >
                <span className={styles.ghostLine} />
              </div>
            ) : null}
            <div
              className={styles.handle}
              data-ov-handle={handle.end}
              data-ov-tone={handle.tone}
              data-ov-previewing={previewing ? 'true' : undefined}
              style={{ '--_x': `${placed.pixel(handle.shown)}px` }}
            >
              <span className={styles.line} />
              <div
                role="slider"
                tabIndex={0}
                className={styles.thumb}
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
                {handle.marker === undefined ? (
                  <>
                    <span className={styles.grip} />
                    <span className={styles.grip} />
                  </>
                ) : (
                  <span aria-hidden="true">{handle.marker}</span>
                )}
              </div>
            </div>
          </Fragment>
        );
      })}
      <div data-ov-part="labels" aria-hidden="true">
        {placed.slots.map((slot) => (
          <span key={slot.key} className={styles.labelSlot} style={{ '--_x': `${slot.left}px` }}>
            <HandleLabel marker={slot.marker} tone={slot.tone} note={slot.note}>
              {slot.text}
            </HandleLabel>
          </span>
        ))}
      </div>
    </>
  );
}
