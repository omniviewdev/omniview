import { lazyPart } from '../lazyPart';

/** Loads the part that draws an action's dialogs: asked where actions are offered, so that it is there when one is chosen. A load that failed is asked for anew at the next ask. */
export const loadDialogPart = lazyPart(async () => import('./ActionDialog'));

/** The same, where nothing waits for it. */
export function preloadDialogPart(): void {
  void loadDialogPart().catch(() => undefined);
}
