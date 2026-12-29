import { lazyPart } from '../pages/lazyPart';

/** Loads the part that draws an action's dialogs: asked where actions are offered, so that it is there when one is chosen. A load that failed is asked for anew at the next ask. */
export const loadDialogPart = lazyPart(async () => import('./ActionDialog'));

/** The runner's part of a question (`asking.ts`), asked for with the dialog that draws it. */
export const loadAsking = lazyPart(async () => import('./asking'));

/** The same, where nothing waits for it. */
export function preloadDialogPart(): void {
  void loadDialogPart().catch(() => undefined);
  void loadAsking().catch(() => undefined);
}
