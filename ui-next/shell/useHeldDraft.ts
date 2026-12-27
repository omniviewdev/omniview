import { createContext, useContext, useId, useInsertionEffect } from 'react';
import { holdDraft } from './core/drafts';

/** Told of each draft that is held under it, and answers what to call at its end: a page that holds one is kept when another is shown (Settings, `view/Body.tsx`). */
export const DraftScope = createContext<(() => () => void) | undefined>(undefined);

/**
 * Holds what a dialog or a form has unsaved while there is a `title` for it (`core/drafts.ts`). An insertion effect: a page or a window that is hidden (`Activity`) releases its other effects
 * and keeps its draft, so only what really goes away lets go of it.
 */
export function useHeldDraft(title: string | undefined): void {
  const id = useId();
  const scope = useContext(DraftScope);
  useInsertionEffect(() => {
    if (title === undefined) {
      return undefined;
    }

    const release = holdDraft(id, title);
    const leave = scope?.();
    return () => {
      release();
      leave?.();
    };
  }, [id, title, scope]);
}
