import { useEffectEvent, useLayoutEffect, useMemo, useRef } from 'react';

/** One interval of a recording. Share the clock with every view of the same cursor. */
export type PlaybackStep = {
  /** Time for a whole step at the current speed. */
  readonly durationMs: number;
  readonly playing: boolean;
  /** Fraction elapsed, from 0 to 1. Read from an effect or event handler, not during render. */
  readonly progress: () => number;
};

export type PlaybackStepOptions = {
  /** Change for each observation, seek or reset. Selection is not a step. */
  readonly id: string | number;
  /** Positive finite milliseconds. Change the duration to change speed without losing position. */
  readonly durationMs: number;
  /** Pause to hold this fraction. Stop at the final observation. */
  readonly playing: boolean;
  /** Advance the caller’s cursor. Called once per completed step, never for intermediate frames. */
  readonly onAdvance: () => void;
};

/**
 * Schedule one recorded observation, not a poll of a live data source. Keep this hook above the views so
 * opening a panel partway through a step joins the same clock. Supply `playback={{ clock, to: next.at }}`
 * to Timeline, keeping `now` and every status at the last committed observation. A delayed callback advances
 * one observation, never skips ahead. The caller changes `id` to begin the next interval.
 */
export function usePlaybackStep({
  id,
  durationMs,
  playing,
  onAdvance,
}: PlaybackStepOptions): PlaybackStep {
  const advance = useEffectEvent(onAdvance);
  const anchor = useRef({ id, fraction: 0, start: 0, ticking: false, delivered: false });
  const running = playing && durationMs > 0 && Number.isFinite(durationMs);
  const clock = useMemo(
    () => ({
      durationMs,
      playing: running,
      progress() {
        const point = anchor.current;
        if (point.id !== id) {
          return 0;
        }

        return point.ticking
          ? Math.min(1, point.fraction + (performance.now() - point.start) / durationMs)
          : point.fraction;
      },
    }),
    [id, durationMs, running],
  );

  useLayoutEffect(() => {
    const point = anchor.current;
    if (point.id !== id) {
      point.id = id;
      point.fraction = 0;
      point.delivered = false;
    }

    if (!clock.playing || point.delivered) {
      return;
    }

    point.start = performance.now();
    point.ticking = true;
    const timer = window.setTimeout(
      () => {
        point.fraction = 1;
        point.delivered = true;
        advance();
      },
      Math.ceil((1 - point.fraction) * clock.durationMs),
    );
    return () => {
      window.clearTimeout(timer);
      point.fraction = clock.progress();
      point.ticking = false;
    };
  }, [clock, id]);

  return clock;
}
