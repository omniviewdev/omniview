import type * as Runtime from '@omniviewdev/runtime/ui/v2';
import { useInsertionEffect } from 'react';
import { draftLost, takeAgreed } from '../shell/core/drafts';
import { useHeldDraft } from '../shell/useHeldDraft';

/**
 * `useUnsaved` of the curated entry for one load of a plugin, a page's (`loader/importBundle.ts`) or a contributor's (`host/extensions/extensionRuntime.ts`): what it holds is that plugin's, whatever calls it and wherever in the window. `load` ends with the load.
 * A load of a plugin in development ends at each save of its source, and no one is asked: where it then holds typed text, the window says that it was lost.
 */
export function unsavedHook(
  plugin: string,
  load: AbortSignal,
  development: boolean,
  name?: string,
): typeof Runtime.useUnsaved {
  // The drafts that this load holds, by their ids.
  const holding = new Set<string>();
  if (development) {
    // The load ends before the window draws without its views, so what they hold is still held. What a person agreed to lose is not told again.
    load.addEventListener(
      'abort',
      () => {
        // Every yes that there is for these is taken, not only the first that is missing looked for.
        if ([...holding].filter((id) => !takeAgreed(id)).length > 0) {
          draftLost(plugin, name);
        }
      },
      { once: true },
    );
  }

  return function useUnsaved(title, unsaved) {
    // A title that is no text would fail the window's whole word to the host.
    const held = unsaved ? (typeof title === 'string' ? title : '') : undefined;
    const id = useHeldDraft(held, plugin);
    const holds = held !== undefined;
    useInsertionEffect(() => {
      if (!holds) {
        return undefined;
      }

      holding.add(id);
      return () => {
        holding.delete(id);
      };
    }, [holds, id]);
  };
}
