import { useMemo } from 'react';
import { resolveZone } from '../TimeAxis/zone';
import { addListener } from '../../shared/listen';

/**
 * The time under the pointer, or set by keys, on the axis of a table column. It is held outside React: read it with `value`, be told of
 * it with `subscribe` and draw it yourself, so that a pointer that moves renders nothing.
 */
export type AxisCursor = {
  /** The start and the end of the axis, in epoch milliseconds. */
  readonly domain: readonly [number, number];
  /** The zone the axis speaks. */
  readonly timeZone: string;
  /** The time, in epoch milliseconds; `undefined` when there is none. */
  value(): number | undefined;
  /** Puts the cursor at a time, cut to the domain, or takes it away. */
  set(value: number | undefined): void;
  /** Told of every change. Returns how to stop. */
  subscribe(listener: (value: number | undefined) => void): () => void;
};

export function createAxisCursor(start: number, end: number, timeZone: string): AxisCursor {
  const listeners = new Set<(value: number | undefined) => void>();
  let held: number | undefined;
  return {
    domain: [start, end],
    timeZone,
    value: () => held,
    set(value) {
      const next =
        value === undefined || Number.isNaN(value)
          ? undefined
          : Math.min(end, Math.max(start, value));
      if (next !== held) {
        held = next;
        for (const listener of listeners) {
          listener(next);
        }
      }
    },
    subscribe(listener) {
      return addListener(listeners, listener);
    },
  };
}

/**
 * The cursor of a time column: give it to the column's `AxisHead` and its `domain` to the column's `LaneCell`s. It is a new one when the
 * domain or the zone changes, so columns built from it follow.
 */
export function useAxisCursor(domain: readonly [number, number], timeZone?: string): AxisCursor {
  const [start, end] = domain;
  const zone = resolveZone('local', timeZone);
  return useMemo(() => createAxisCursor(start, end, zone), [start, end, zone]);
}
