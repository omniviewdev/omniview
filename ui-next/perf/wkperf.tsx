import { Call } from '@wailsio/runtime';
import { useLayoutEffect, type ReactNode } from 'react';
import { WkPerfIndicator, type WkPerfStatus } from './WkPerfIndicator';

// The window's side of the opt-in profiling probe (docs/development-wkperf.md). The host's boot script installs `window.__omniviewWKPerf` into the page, before
// any module runs, only when a profiler launched the host (the OMNIVIEW_WKPERF_* variables); with none it does not exist and everything here does nothing.
// Host only: no plugin calls it, and no shared module exports it.
// `OMNIVIEW_WKPERF_BUILD` is a build-time constant (vite.config.ts): true only in the profiling build (`task build:wkperf`). Every other build drops the hook with its runtime import.
declare const OMNIVIEW_WKPERF_BUILD: boolean;

type WkPerfRecorder = {
  attach: (call: typeof Call.ByName) => void;
  mark: (stage: string, detail?: Record<string, number>) => void;
  /** Where the host records and listens, as the boot script wrote it. */
  readonly status: WkPerfStatus;
};

/** The page the host's boot script installs the probe into. */
type ProbedWindow = Window & { __omniviewWKPerf?: WkPerfRecorder };

/** Hands the probe the window's own Wails runtime, so it measures the calls the application makes, not a second copy's. */
export function attachWkPerf(): WkPerfRecorder | undefined {
  if (!OMNIVIEW_WKPERF_BUILD) {
    return undefined;
  }

  const recorder = (window as ProbedWindow).__omniviewWKPerf;
  recorder?.attach(Call.ByName);
  return recorder;
}

/**
 * The window's profiling indicator, for the slot of host items in the status bar (`PluginHostScreen`): in the profiling build, a status that says whether the host records, and where; `undefined` in every other
 * build, which drops the indicator with this branch as it drops the hook.
 */
export function wkperfStatusItem(): ReactNode {
  if (!OMNIVIEW_WKPERF_BUILD) {
    return undefined;
  }

  return <WkPerfIndicator status={(window as ProbedWindow).__omniviewWKPerf?.status} />;
}

/** Marks the commit of the first render: a layout effect runs when React has committed the tree it is in. */
export function WkPerfCommit({ recorder }: { recorder: WkPerfRecorder }) {
  useLayoutEffect(() => {
    recorder.mark('js.react.layout.commit');
  }, [recorder]);
  return null;
}
