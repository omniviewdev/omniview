import { Fragment } from 'react';
import { dataAttributes } from '../../shared/dataAttributes';
import { Icon } from '../Icon';
import { tip } from '../TooltipHost';
import styles from './lane.module.css';
import type { TimelineCadence, TimelineMark, TimelineRow, TimelineSpan } from './Timeline';

// The drawing of one lane: ticks at a cadence, spans with their tails, and marks, each placed by its share of the lane. A `Timeline` row
// and a `LaneCell` draw with it, so that a wait, a window and a mark look the same in both.

export type Scale = (value: number) => number;

export const round = (value: number) => Math.round(value * 1000) / 1000;

export type Cadence = { readonly from: number; readonly size: number; readonly gaps: number };

/** The box that repeats a tick: where it starts, how long it is, and how many gaps between its ticks. Nothing when no tick fits. */
export function cadenceOf(cadence: TimelineCadence, { start, end, scale }: { readonly start: number; readonly end: number; readonly scale: Scale }): Cadence | undefined {
  const { every } = cadence;
  if (!(end > start) || !(every > 0) || !Number.isFinite(every) || !Number.isFinite(cadence.from)) {
    return undefined;
  }

  const until = cadence.until === undefined || Number.isNaN(cadence.until) ? end : Math.min(cadence.until, end);
  const first = cadence.from < start ? cadence.from + Math.ceil((start - cadence.from) / every) * every : cadence.from;
  if (first > until) {
    return undefined;
  }

  const count = Math.floor((until - first) / every + 1e-9) + 1;
  const gaps = count - 1;
  return { from: scale(first), size: (gaps * every * 100) / (end - start), gaps };
}

/** How near two places on the axis are one place, in percent of its length: a hundredth, which is far under a pixel of any lane, and takes arithmetic's 0.30000000000000004 for 0.3. */
const SAME_PLACE = 0.01;

/** What caps a window: a glyph (12 px) or a diamond (7 px, turned). */
type Cap = 'glyph' | 'diamond';

export type Ends = { readonly caps: ReadonlyArray<Cap | undefined>; readonly edges: readonly boolean[] };

/**
 * What stands at the end of each window (`bracket`) of a row: the window's cap, the larger of the marks at its end, and for each mark whether it is at the end of a window. A place is compared on the axis, after the cut
 * to the domain, so that a window and a mark that the domain cuts to its end are at one place; a window's end is its later side whichever is given first.
 */
export function endsOf({ marks, spans }: Pick<TimelineRow, 'marks' | 'spans'>, scale: Scale): Ends | undefined {
  if (!marks?.length || !spans?.some((span) => span.shape === 'bracket')) {
    return undefined;
  }

  const at = marks.map((mark) => scale(mark.at));
  const edges = marks.map(() => false);
  const caps = spans.map((span) => {
    if (span.shape !== 'bracket') {
      return undefined;
    }

    const end = scale(Math.max(span.from, span.to));
    let cap: Cap | undefined;
    marks.forEach((mark, index) => {
      if (Math.abs((at[index] ?? 0) - end) < SAME_PLACE) {
        edges[index] = true;
        cap = mark.icon === undefined ? (cap ?? 'diamond') : 'glyph';
      }
    });
    return cap;
  });
  return { caps, edges };
}

type Reach = { readonly before?: number | undefined; readonly after?: number | undefined };
type Placed = { readonly index: number; readonly from: number; readonly to: number };

/** How far each item may be pressed to either side of its middle, in percent of the axis: half the way to the next one, so that two that stand close share what is between them. One that lies inside another is on top of it and needs no share. */
function reachesOf(items: ReadonlyArray<{ readonly id?: string | undefined; readonly from: number; readonly to: number }>): ReadonlyMap<number, Reach> {
  const middle = (item: Placed) => (item.from + item.to) / 2;
  const inside = (a: Placed, b: Placed) => a.to - a.from !== b.to - b.from && ((a.from <= b.from && a.to >= b.to) || (b.from <= a.from && b.to >= a.to));
  const sorted = items.flatMap((item, index): Placed[] => (item.id === undefined ? [] : [{ index, from: item.from, to: item.to }])).sort((a, b) => middle(a) - middle(b));
  const next = (at: number, step: 1 | -1) => {
    const item = sorted[at]!;
    for (let other = at + step; other >= 0 && other < sorted.length; other += step) {
      if (!inside(item, sorted[other]!)) {
        return round(Math.abs(middle(sorted[other]!) - middle(item)) / 2);
      }
    }

    return undefined;
  };

  return new Map(sorted.map((item, at) => [item.index, { before: next(at, -1), after: next(at, 1) }]));
}

type LaneDrawingProps = {
  /** A span with `text` shows it inside itself when it fits (the lane of a cell; a timeline has none). */
  readonly spans: ReadonlyArray<TimelineSpan & { readonly text?: string | undefined }> | undefined;
  readonly marks: readonly TimelineMark[] | undefined;
  readonly cadence?: Cadence | undefined;
  readonly cadenceLabel?: string | undefined;
  readonly ends: Ends | undefined;
  readonly scale: Scale;
  /** How far a playback step moves the open bars that end at `cursor`; 0 while nothing moves. */
  readonly distance?: number | undefined;
  readonly cursor?: number | undefined;
  /** Spans and marks with an id are buttons (a timeline row with `onSelect`); `selectedItem` is the pressed one. */
  readonly items?: boolean | undefined;
  readonly selectedItem?: string | undefined;
};

export function LaneDrawing({ spans, marks, cadence, cadenceLabel, ends, scale, distance = 0, cursor, items = false, selectedItem }: LaneDrawingProps) {
  const own = (id: string | undefined) => items && id !== undefined;
  const placed = spans?.map((span) => ({ id: span.id, from: scale(Math.min(span.from, span.to)), to: scale(Math.max(span.from, span.to)) })) ?? [];
  const spanReach = items ? reachesOf(placed) : undefined;
  const markReach = items ? reachesOf(marks?.map((mark) => ({ id: mark.id, from: scale(mark.at), to: scale(mark.at) })) ?? []) : undefined;
  // The shorter one lies on top, whichever is given first.
  const long = items ? placed.map((_, index) => index).sort((a, b) => (placed[b]!.to - placed[b]!.from) - (placed[a]!.to - placed[a]!.from)) : [];
  const layerOf = (index: number) => (items ? long.indexOf(index) + 1 : undefined);

  return (
    <>
      {cadence === undefined ? null : (
        <span
          {...dataAttributes(tip(cadenceLabel))}
          className={styles.cadence}
          data-ov-part="cadence"
          data-ov-single={cadence.gaps === 0 ? 'true' : undefined}
          style={{ '--_from': round(cadence.from), '--_size': round(cadence.size), '--_gaps': cadence.gaps }}
        />
      )}
      {spans?.map((span, index) => {
        const { from: start, to: end } = placed[index]!;
        const travel = distance > 0 && span.open && (span.shape ?? 'bar') === 'bar' && Math.max(span.from, span.to) === cursor;
        const chosen = own(span.id), Span = chosen ? 'button' : 'span';
        return (
          <Fragment key={span.id === undefined ? index : `id:${span.id}`}>
            <Span
              type={chosen ? 'button' : undefined}
              tabIndex={chosen ? -1 : undefined}
              aria-label={chosen ? span.label : undefined}
              aria-pressed={chosen ? span.id === selectedItem : undefined}
              data-ov-item={chosen ? span.id : undefined}
              {...dataAttributes(tip(span.label))}
              className={styles.span}
              data-ov-part="span"
              data-ov-shape={span.shape ?? 'bar'}
              data-ov-tone={span.tone}
              data-ov-open={span.open === true ? 'true' : undefined}
              data-ov-capped={ends?.caps[index]}
              data-ov-travel={travel ? 'bar' : undefined}
              data-ov-text={span.text === undefined ? undefined : ''}
              style={{
                '--_from': round(start),
                '--_size': round(end - start + (travel ? distance : 0)),
                '--_ratio': travel ? (end - start) / (end - start + distance) : undefined,
                '--_layer': layerOf(index),
                '--_before': spanReach?.get(index)?.before,
                '--_after': spanReach?.get(index)?.after,
              }}
            >
              {span.text === undefined ? null : (
              // The words wrap under the box when they are wider than it: a span holds all of them or none.
                <span className={styles.words} data-ov-part="span-text">
                  <span>{span.text}</span>
                </span>
              )}
            </Span>
            {span.open === true && end < 100 ? (
              <span
                className={styles.tail} data-ov-part="tail" data-ov-tone={span.tone}
                data-ov-travel={travel ? 'tail' : undefined}
                style={{ '--_from': round(end), '--_size': round(100 - end), '--_ratio': travel ? (100 - end - distance) / (100 - end) : undefined, '--_layer': layerOf(index) }}
              />
            ) : null}
          </Fragment>
        );
      })}
      {marks?.map((mark, index) => {
        const chosen = own(mark.id), Mark = chosen ? 'button' : 'span';
        return (
          <Mark
            key={mark.id === undefined ? index : `id:${mark.id}`}
            type={chosen ? 'button' : undefined}
            tabIndex={chosen ? -1 : undefined}
            aria-label={chosen ? mark.label : undefined}
            aria-pressed={chosen ? mark.id === selectedItem : undefined}
            data-ov-item={chosen ? mark.id : undefined}
            {...dataAttributes(tip(mark.label))}
            className={styles.mark}
            data-ov-part="mark"
            data-ov-tone={mark.tone}
            data-ov-edge={ends?.edges[index] ? 'end' : undefined}
            style={{ '--_at': round(scale(mark.at)), '--_layer': items ? placed.length + 1 : undefined, '--_before': markReach?.get(index)?.before, '--_after': markReach?.get(index)?.after }}
          >
            {mark.icon === undefined ? null : <Icon name={mark.icon} size={12} />}
          </Mark>
        );
      })}
    </>
  );
}
