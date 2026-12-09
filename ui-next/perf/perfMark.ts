import { createElement, Profiler, type ProfilerOnRenderCallback, type ReactNode } from 'react';

// A named mark on the profiler's timeline, for the host's own stages (docs/ui-next/status/FLK.md: the page hold, the settle, the prefetch, the wiring). `OMNIVIEW_WKPERF_BUILD` is a build-time constant
// (vite.config.ts): true only in the profiling build (`task build:wkperf`). In every other build the condition is a constant `false`, the body is dead code and the bundle holds no probe name; where a call survives it is a call of an empty function.
// Host only: no plugin calls it, and no shared module exports it.
declare const OMNIVIEW_WKPERF_BUILD: boolean;

/** The page the host's boot script installs the probe into (ui-next/perf/wkperf.tsx), seen from the side that only marks. */
type MarkedWindow = Window & { __omniviewWKPerf?: { mark?: (stage: string, detail?: Record<string, number>) => void } };

/** Marks `stage` on the profiler's timeline, with numeric `detail`. Does nothing outside the profiling build and in a window no profiler launched. */
export function perfMark(stage: string, detail?: Record<string, number>): void {
  if (!OMNIVIEW_WKPERF_BUILD) {
    return;
  }

  (window as MarkedWindow).__omniviewWKPerf?.mark?.(stage, detail);
}

const noSpan = () => undefined;

/**
 * Marks `<stage>.start` now and returns what marks `<stage>.end`, with its own `detail` and the milliseconds since the start (`ms`). Outside the profiling build it marks nothing and reads no clock: the
 * function it returns does nothing.
 */
export function perfSpan(stage: string): (detail?: Record<string, number>) => void {
  if (!OMNIVIEW_WKPERF_BUILD) {
    return noSpan;
  }

  const started = performance.now();
  perfMark(`${stage}.start`);
  return (detail) => {
    perfMark(`${stage}.end`, { ...detail, ms: performance.now() - started });
  };
}

const markCommit: ProfilerOnRenderCallback = (_id, _phase, actualDuration) => {
  perfMark('react.commit', { actualMs: actualDuration });
};

/**
 * The window's React commits as `react.commit` marks, each with the time the render took (`actualMs`): React's Profiler around the whole window. It wraps nothing outside the profiling build, where `children` are
 * returned as they are. (React reports a Profiler's commits only in a development or profiling build of React: a production build of the profiling host reports none.)
 */
export function ProfiledWindow({ children }: { readonly children: ReactNode }): ReactNode {
  return OMNIVIEW_WKPERF_BUILD ? createElement(Profiler, { id: 'window', onRender: markCommit }, children) : children;
}
