import type { DataTableHandle } from '@omniviewdev/kit';
import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type RefObject,
  type SyntheticEvent,
} from 'react';
import { keepRow, keptRow } from './kept';
import type { PageMemory } from './memory';

export type RowReturn = {
  /** For the table: how the row is brought into view and gets the focus. */
  readonly handle: RefObject<DataTableHandle | null>;
  /** The row that has the focus, or that was pressed. */
  readonly onRow: (key: string | undefined) => void;
  /** Writes the row down: for a press or a key on it that may take the page away. */
  readonly leave: (event: SyntheticEvent<HTMLElement>) => void;
};

/** What a person does before they want the focus where they put it. */
const INPUT = ['pointerdown', 'keydown', 'wheel'] as const;
const LEAVES: ReadonlySet<string> = new Set(['Enter', 'F10', 'ContextMenu']);

/**
 * A list that is come back to has the focus on the row that was left from, and not in its search. The host puts the focus into a page as it shows it, maybe before there are rows; so the row takes it over, as long as the person has done nothing.
 */
export function useRowReturn({
  root,
  memory,
  opened,
  settled,
}: {
  readonly root: RefObject<HTMLElement | null>;
  readonly memory: PageMemory | undefined;
  /** What the host held when the page was drawn. */
  readonly opened: unknown;
  /** The list has all of its rows: one that is not there will not come. */
  readonly settled: boolean;
}): RowReturn {
  const handle = useRef<DataTableHandle>(null);
  const at = useRef<string | undefined>(undefined);
  const [wanted] = useState(() => keptRow(opened));
  const pending = useRef(wanted);
  /** The row has the focus for the page that came back. */
  const isTaken = useRef(false);
  const take = useRef<() => void>(() => undefined);
  useLayoutEffect(() => {
    take.current = () => {
      const page = root.current;
      const key = pending.current;
      if (key === undefined || page === null) {
        return;
      }

      // A page that waits behind the one on screen cannot take the focus yet.
      if (page.closest('[inert]') !== null) {
        return;
      }

      const active = page.ownerDocument.activeElement;
      const unclaimed =
        active === null ||
        (active.contains(page) && active !== page) ||
        (page.contains(active) && active.matches('[data-ov-search]'));
      if (!unclaimed) {
        pending.current = undefined;
      } else if (handle.current?.reveal(key, { focus: true }) === true) {
        pending.current = undefined;
        isTaken.current = true;
      } else if (settled) {
        pending.current = undefined;
      }
    };
    take.current();
  });

  useEffect(() => {
    const page = root.current;
    if (wanted === undefined || page === null) {
      return undefined;
    }

    const stop = new AbortController();
    const { signal } = stop;
    // A page that waits is as tall as the one it waits behind, which can be far taller than the window: the row is in view there, and has to be brought there again once the page has its own height.
    const sizes = new ResizeObserver(() => {
      if (isTaken.current) {
        handle.current?.reveal(wanted);
      }
    });
    sizes.observe(page);
    signal.addEventListener('abort', () => {
      sizes.disconnect();
    });
    // Who gives the focus looks whether it arrived, and is let finish.
    const later = () => {
      queueMicrotask(() => {
        take.current();
      });
    };
    page.addEventListener('focusin', later, { signal });
    for (const type of INPUT) {
      page.ownerDocument.addEventListener(
        type,
        () => {
          pending.current = undefined;
          stop.abort();
        },
        { capture: true, passive: true, signal },
      );
    }

    return () => {
      stop.abort();
    };
  }, [root, wanted]);

  return {
    handle,
    onRow: (key) => {
      at.current = key;
    },
    leave: ({ nativeEvent: event }) => {
      const key = at.current;
      if (
        key === undefined ||
        memory === undefined ||
        !(event.target instanceof Element) ||
        event.target.closest('tbody tr') === null ||
        (event instanceof KeyboardEvent && !LEAVES.has(event.key))
      ) {
        return;
      }

      const held = memory.read();
      if (keptRow(held) !== key) {
        memory.write(keepRow(held, key));
      }
    },
  };
}
