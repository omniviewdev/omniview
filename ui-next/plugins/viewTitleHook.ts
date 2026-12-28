import type * as Runtime from '@omniviewdev/runtime/ui/v2';
import { createContext, useContext, useLayoutEffect, useState } from 'react';

/** Who says a title in a view, each by a name of its own (`host/pages/ViewTitles.tsx`). */
export type TitleCallers = {
  readonly set: (caller: symbol, title: unknown) => void;
  readonly leave: (caller: symbol) => void;
};

/** Told what the view drawn under it says its tab shows: the host's, for a view that is a tab of its own, and nothing anywhere else. */
export const ViewTitleContext = createContext<TitleCallers | undefined>(undefined);

/** What a title says, as one text that is the same while the words are: only what a title is made of is read, so whatever else a plugin hands over goes nowhere. `undefined`: it says nothing. */
function wordsOf(title: Runtime.ViewTitle | null | undefined): string | undefined {
  try {
    if (title === null) {
      return 'null';
    }

    if (title === undefined) {
      return undefined;
    }

    if ('words' in title) {
      return JSON.stringify({ words: title.words });
    }

    const {
      plugin,
      connection,
      reference: {
        address: { provider, type, id, scope },
      },
    } = title.resource;
    return JSON.stringify({
      resource: { plugin, connection, reference: { address: { provider, type, id, scope } } },
    });
  } catch {
    return undefined;
  }
}

/** `useViewTitle` of the curated entry for a contributor (`host/extensions/extensionRuntime.ts`): the words go to the tab its view is drawn in, whatever calls it. */
export const useViewTitle: typeof Runtime.useViewTitle = (title) => {
  const say = useContext(ViewTitleContext);
  const words = wordsOf(title);
  const [caller] = useState(() => Symbol('view title'));
  useLayoutEffect(() => {
    say?.set(caller, words === undefined ? undefined : JSON.parse(words));
  }, [say, words, caller]);
  useLayoutEffect(
    () => () => {
      say?.leave(caller);
    },
    [say, caller],
  );
};
