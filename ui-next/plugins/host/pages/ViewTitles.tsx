import { useLayoutEffect, useState, type ReactNode } from 'react';
import { ViewTitleContext, type TitleCallers } from '../../viewTitleHook';

/**
 * Who in a view says what its tab shows (`useViewTitle`), and what the tab is told of it. A part that goes while its view stays takes its words along, and `null` of one never takes the place of another's words. A view that goes as a whole (an update, Back, a tab
 * that rests) or that nobody sees (its effects are released, so its parts seem to go) leaves its title standing. `drawn` is for the view's Body being on screen: where nothing in it calls, what an earlier one said is over. `ended` is for the end of what drew
 * it (a build or an input replaced in place): nothing is said until the next is drawn, or `failed` says none will be. Of callers with words the one whose words are newest speaks; one that comes back with the words it had keeps its turn.
 */
export type ViewTitleHandle = {
  readonly drawn: () => void;
  readonly ended: () => void;
  readonly failed: () => void;
};

function titleBoard(): TitleCallers &
  ViewTitleHandle & {
    readonly tells: (say: (title: unknown) => void) => void;
    readonly stands: (here: boolean) => void;
    readonly waits: (away: boolean) => void;
  } {
  const callers = new Map<symbol, unknown>();
  // When each caller said what it says, kept while it is away: effects come back child first after a rest, which is no new word.
  const turns = new Map<symbol, { readonly words: string | undefined; readonly at: number }>();
  let turn = 0;
  let between = false;
  let say: ((title: unknown) => void) | undefined;
  let here = true;
  let onItsWay = false;
  let waiting = false;
  const tell = (): void => {
    waiting = false;
    if (!here || onItsWay || between || document.hidden) {
      return;
    }

    const said = [...callers]
      .sort(([a], [b]) => turns.get(a)!.at - turns.get(b)!.at)
      .map(([, title]) => title);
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

  const drawn = (): void => {
    between = false;
    later();
  };

  return {
    set: (caller, title) => {
      const words = JSON.stringify(title);
      if (!turns.has(caller) || turns.get(caller)!.words !== words) {
        turns.set(caller, { words, at: ++turn });
      }

      callers.set(caller, title);
      later();
    },
    leave: (caller) => {
      callers.delete(caller);
      later();
    },
    drawn,
    ended: () => {
      between = true;
    },
    failed: drawn,
    tells: (next) => {
      say = next;
    },
    stands: (next) => {
      here = next;
    },
    waits: (away) => {
      onItsWay = away;
    },
  };
}

export function ViewTitles({
  say,
  away = false,
  children,
}: {
  readonly say: (title: unknown) => void;
  /** The view is on its way: what stood in it is not there to be heard. */ readonly away?: boolean;
  readonly children: (view: ViewTitleHandle) => ReactNode;
}) {
  const [board] = useState(titleBoard);
  useLayoutEffect(() => {
    board.tells(say);
  }, [board, say]);
  useLayoutEffect(() => {
    board.waits(away);
  }, [board, away]);
  useLayoutEffect(() => {
    board.stands(true);
    return () => {
      board.stands(false);
    };
  }, [board]);
  return <ViewTitleContext.Provider value={board}>{children(board)}</ViewTitleContext.Provider>;
}
