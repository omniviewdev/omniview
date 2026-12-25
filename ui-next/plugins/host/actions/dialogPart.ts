import type * as Part from './ActionDialog';

/** Loads the part that draws an action's dialogs: asked where actions are offered, so that it is there when one is chosen. A load that failed is forgotten and tried again at the next ask. */
let part: Promise<typeof Part> | undefined;

export async function loadDialogPart(): Promise<typeof Part> {
  part ??= import('./ActionDialog').catch((error: unknown) => {
    part = undefined;
    throw error;
  });
  return part;
}

/** The same, where nothing waits for it. */
export function preloadDialogPart(): void {
  void loadDialogPart().catch(() => undefined);
}
