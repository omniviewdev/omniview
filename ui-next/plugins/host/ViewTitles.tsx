import { useEffect, useLayoutEffect, useState, type ReactNode } from 'react';
import { ViewTitleContext, type TitleCallers } from '../viewTitleHook';

/**
 * Who in a view says what its tab shows (`useViewTitle`), and what the tab is told of it. A part that goes while its view stays takes its words along, and `null` of one never takes the place of another's words. A view that goes as a whole (an update, Back, a tab
 * that rests) leaves its title standing. `drawn` is for the view's Body being on screen: where nothing in it calls, what an earlier one said is over.
 */
function titleBoard(): TitleCallers & { readonly drawn: () => void; readonly tells: (say: (title: unknown) => void) => void; readonly stands: (here: boolean) => void } {
  const callers = new Map<symbol, unknown>();
  let say: ((title: unknown) => void) | undefined;
  let here = true;
  let waiting = false;
  const tell = (): void => {
    waiting = false;
    if (!here) {
      return;
    }

    const said = [...callers.values()];
    const words = said.findLast((title) => title !== null && title !== undefined);
    // One that says `undefined` has yet to read what it names: the tab keeps what it says.
    if (words !== undefined || !said.includes(undefined)) {
      say?.(words ?? null);
    }
  };
  // After the effects of one commit: the parts that go and come in it have all said so, and a view that goes as a whole has gone.

  const later = (): void => {
    if (!waiting) {
      waiting = true;
      setTimeout(tell);
    }
  };

  return {
    set: (caller, title) => {
      callers.delete(caller);
      callers.set(caller, title);
      later();
    },
    leave: (caller) => {
      callers.delete(caller);
      later();
    },
    drawn: later,
    tells: (next) => {
      say = next;
    },
    stands: (next) => {
      here = next;
    },
  };
}

export function ViewTitles({ say, children }: { readonly say: (title: unknown) => void; readonly children: (drawn: () => void) => ReactNode }) {
  const [board] = useState(titleBoard);
  useLayoutEffect(() => {
    board.tells(say);
  }, [board, say]);
  useEffect(() => {
    board.stands(true);
    return () => {
      board.stands(false);
    };
  }, [board]);
  return <ViewTitleContext.Provider value={board}>{children(board.drawn)}</ViewTitleContext.Provider>;
}
