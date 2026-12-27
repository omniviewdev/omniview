import { useId, useInsertionEffect } from 'react';
import { holdDraft } from './core/drafts';

/**
 * Holds what a dialog or a form has unsaved while there is a `title` for it (`core/drafts.ts`). An insertion effect: a page or a window that is hidden (`Activity`) releases its other effects
 * and keeps its draft, so only what really goes away lets go of it.
 */
export function useHeldDraft(title: string | undefined): void {
  const id = useId();
  useInsertionEffect(() => (title === undefined ? undefined : holdDraft(id, title)), [id, title]);
}
