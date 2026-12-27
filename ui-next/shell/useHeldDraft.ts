import { createContext, useContext, useInsertionEffect, useState } from 'react';
import { draftId, holdDraft, keyOf } from './core/drafts';

/** Told of each draft that is held under it, and answers what to call at its end: a page that holds one is kept when another is shown (Settings, `view/Body.tsx`). */
export const DraftScope = createContext<(() => () => void) | undefined>(undefined);

/** A `DraftScope` that knows whether something is held under it, and passes each draft on to the scope around it. `changed` is told where nothing may be drawn. */
export function countedDrafts(around: (() => () => void) | undefined, changed?: () => void) {
  let held = 0;
  return {
    holds: (): boolean => held > 0,
    scope: (): (() => void) => {
      held += 1;
      changed?.();
      const leave = around?.();
      return () => {
        held -= 1;
        changed?.();
        leave?.();
      };
    },
  };
}

/** The tab whose page is drawn under it (`tabs/PageHost.tsx`). */
export const DraftTab = createContext<string | undefined>(undefined);

/**
 * Holds what a dialog or a form has unsaved while there is a `title` for it (`core/drafts.ts`). `plugin`: the plugin whose end drops it, none for the host's own. An insertion effect: a page or a
 * window that is hidden (`Activity`) releases its other effects and keeps its draft, so only what really goes away lets go of it. Answers the id that the host is told the draft under.
 */
export function useHeldDraft(title: string | undefined, plugin?: string): string {
  const [id] = useState(draftId);
  const scope = useContext(DraftScope);
  const tab = useContext(DraftTab);
  useInsertionEffect(() => {
    if (title === undefined) {
      return undefined;
    }

    const release = holdDraft(id, title, plugin, tab);
    const leave = scope?.();
    return () => {
      release();
      leave?.();
    };
  }, [id, title, plugin, tab, scope]);
  return keyOf(id);
}
