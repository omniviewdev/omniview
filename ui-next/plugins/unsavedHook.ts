import type * as Runtime from '@omniviewdev/runtime/ui/v2';
import { useInsertionEffect } from 'react';
import { draftLost } from '../shell/core/drafts';
import { useHeldDraft } from '../shell/useHeldDraft';

/**
 * `useUnsaved` of the curated entry for one load of a plugin, a page's (`loader/importBundle.ts`) or a contributor's (`host/extensionRuntime.ts`): what it holds is that plugin's, whatever calls it and wherever in the window. `load` ends with the load.
 * A load of a plugin in development ends at each save of its source, and no one is asked: where it then holds typed text, the window says that it was lost.
 */
export function unsavedHook(plugin: string, load: AbortSignal, development: boolean): typeof Runtime.useUnsaved {
  let holding = 0;
  if (development) {
    // The load ends before the window draws without its views, so what they hold is still held.
    load.addEventListener('abort', () => {
      if (holding > 0) {
        draftLost(plugin);
      }
    }, { once: true });
  }

  return function useUnsaved(title, unsaved) {
    // A title that is no text would fail the window's whole word to the host.
    const held = unsaved ? (typeof title === 'string' ? title : '') : undefined;
    useHeldDraft(held, plugin);
    const holds = held !== undefined;
    useInsertionEffect(() => {
      if (!holds) {
        return undefined;
      }

      holding++;
      return () => {
        holding--;
      };
    }, [holds]);
  };
}
