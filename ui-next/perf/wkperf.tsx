import { Call } from '@wailsio/runtime';
import { useLayoutEffect, type ReactNode } from 'react';
import { wailsHost } from './host';
import type { WkPerfStatus } from './status';
import { createWkPerfStore, type WkPerfHost } from './store';
import { WkPerfIndicator } from './WkPerfIndicator';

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
 * The window's profiling item, for the entry to put beside the window's other host items (`ChromeItemsProvider`): in the profiling build, the component that says the item of the status bar that shows what the host's recorder is doing and opens its detail;
 * `undefined` in every other build, which drops the item with this branch as it drops the hook. `host` is the window's own runtime; a test gives another.
 */
export function wkperfBarItem(host: WkPerfHost = wailsHost): ReactNode {
  if (!OMNIVIEW_WKPERF_BUILD) {
    return undefined;
  }

  const probe = (window as ProbedWindow).__omniviewWKPerf;
  return (
    <WkPerfIndicator
      store={createWkPerfStore(probe?.status, host, (stage) => {
        probe?.mark(stage);
      })}
    />
  );
}

/** Marks the commit of the first render: a layout effect runs when React has committed the tree it is in. */
export function WkPerfCommit({ recorder }: { recorder: WkPerfRecorder }) {
  useLayoutEffect(() => {
    recorder.mark('js.react.layout.commit');
  }, [recorder]);
  return null;
}
