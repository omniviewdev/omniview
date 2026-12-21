import { createPluginViews, type SlotFailure } from './pluginViews';

/** The views of plugins as this window loads them: the real loader, one epoch for the life of the window. */
export const pluginViews = createPluginViews();

/** Where a view that failed is told: the window's telemetry, set once by the entry that boots it (`main.tsx`); nothing is told before. */
export function provideSlotFailureReporter(report: (failure: SlotFailure) => void): () => void {
  pluginViews.setReporter(report);
  return () => {
    pluginViews.setReporter(undefined);
  };
}
