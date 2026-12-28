import { closeAfterBlur } from '@omniviewdev/kit';
import { useEffect, useLayoutEffect, useRef, useState, type FocusEvent } from 'react';

/** How many frames a row that was scrolled to may take to be drawn. */
const FRAMES = 20;

/** Puts the focus on a run; where the list has it no more on its first one, else on the search. A run that is only scrolled away leaves it on the list. */
function focusRun(
  view: HTMLElement | null,
  id: string | undefined,
  listed: ReadonlySet<string>,
): void {
  const own =
    id === undefined ? null : view?.querySelector<HTMLElement>(`[data-run="${CSS.escape(id)}"]`);
  const to =
    own ??
    view?.querySelector<HTMLElement>(
      id !== undefined && listed.has(id) ? '[data-ov-scroll-region]' : '[data-run]',
    ) ??
    view?.querySelector<HTMLElement>('input[type="search"], input');
  to?.focus({ preventScroll: own === null });
}

/** A question over the view: React tells the view of its events, and the focus in it is not the person's place in the view, which waits for them. */
const inQuestion = (target: EventTarget | null): boolean =>
  target instanceof Element && target.closest('dialog') !== null;

/** The run of the row that a control is in. */
const runAt = (target: Element): string | undefined =>
  target.closest('tr')?.querySelector<HTMLElement>('[data-run]')?.dataset.run;

export type ListFocus = {
  /** A person is in the list: with the pointer, or with the focus from the keys. A press of the pointer leaves the focus there too, which holds nothing once the pointer has gone. */
  readonly busy: boolean;
  /** The keys hold it: they need a way to say that the list may change. */
  readonly byKeys: boolean;
  /** The run the keys are on, or `null` for another part of the list. Absent while the pointer is in the list, or nobody. */
  readonly on: string | null | undefined;
  readonly focusRun: (id: string | undefined) => void;
  /** To the first or the last run, which may have to be scrolled to and drawn first. */
  readonly focusEnd: (id: string, end: 'first' | 'last') => void;
  readonly view: {
    readonly onFocus: (event: FocusEvent<HTMLElement>) => void;
    readonly onBlur: (event: FocusEvent<HTMLElement>) => void;
  };
  readonly list: {
    readonly onPointerMove: () => void;
    readonly onPointerLeave: () => void;
    readonly onFocus: (event: FocusEvent<HTMLElement>) => void;
    readonly onBlur: (event: FocusEvent<HTMLElement>) => void;
  };
};

/** Where a person is in the list of runs. `listed` are the runs it has: when what had the focus goes, the focus goes to one of them. */
export function useListFocus(view: HTMLElement | null, listed: ReadonlySet<string>): ListFocus {
  const [pointed, setPointed] = useState(false);
  const [keyed, setKeyed] = useState(false);
  const [on, setOn] = useState<string | null>(null);
  const byPointer = useRef(false);
  /** The control of the view that has the focus and its run, if it is one of a run; `null` once the person has moved the focus. */
  const had = useRef<{ readonly element: HTMLElement; readonly run: string | undefined } | null>(
    null,
  );
  useEffect(() => {
    const press = ({ target }: PointerEvent) => {
      if (inQuestion(target)) {
        return;
      }

      byPointer.current = true;
      had.current = null;
      // The way to put the list right is pressed before the list changes.
      if (!(target instanceof Element) || target.closest('[data-fresh]') === null) {
        setKeyed(false);
      }
    };

    const key = (event: globalThis.KeyboardEvent) => {
      byPointer.current = false;
      if (event.key === 'Tab' && !inQuestion(event.target)) {
        had.current = null;
      }
    };

    // A window of its own that comes to the front, as a question is, takes the pointer without a word.
    const leave = () => {
      setPointed(false);
    };

    window.addEventListener('blur', leave);
    window.addEventListener('pointerdown', press, true);
    window.addEventListener('keydown', key, true);
    return () => {
      window.removeEventListener('blur', leave);
      window.removeEventListener('pointerdown', press, true);
      window.removeEventListener('keydown', key, true);
    };
  }, []);
  useLayoutEffect(() => {
    if (had.current === null || document.activeElement !== document.body) {
      return;
    }

    // A row that was moved loses the focus and is still there; one that was removed has no element to give it to.
    const { element, run } = had.current;
    if (element.isConnected) {
      element.focus({ preventScroll: true });
    }

    if (document.activeElement === document.body) {
      focusRun(view, run, listed);
    }
  });

  return {
    busy: pointed || keyed,
    byKeys: keyed,
    on: keyed && !pointed ? on : undefined,
    focusRun: (id) => {
      focusRun(view, id, listed);
    },
    focusEnd: (id, end) => {
      const region = view?.querySelector('[data-ov-scroll-region]');
      if (region === null || region === undefined) {
        return;
      }

      region.scrollTop = end === 'first' ? 0 : region.scrollHeight;
      let left = FRAMES;
      const find = () => {
        const row = view?.querySelector<HTMLElement>(`[data-run="${CSS.escape(id)}"]`);
        if (row !== null && row !== undefined) {
          row.focus();
        } else if (left > 0) {
          left -= 1;
          requestAnimationFrame(find);
        }
      };

      find();
    },
    view: {
      onFocus: ({ target }) => {
        if (inQuestion(target)) {
          return;
        }

        had.current = {
          element: target,
          run: runAt(target) ?? target.closest<HTMLElement>('[data-run-shown]')?.dataset.runShown,
        };
      },
      onBlur: ({ relatedTarget }) => {
        // Nothing takes the focus when what had it is removed: then it is still the view's to give. What takes it says so itself, and a draw may come between the two.
        if (relatedTarget instanceof Node && !inQuestion(relatedTarget)) {
          had.current = null;
        }
      },
    },
    list: {
      // Not only as it enters: the pointer may be there when the window comes back.
      onPointerMove: () => {
        setPointed(true);
      },
      onPointerLeave: () => {
        setPointed(false);
      },
      onFocus: ({ target }) => {
        setKeyed(!byPointer.current);
        setOn(runAt(target) ?? null);
      },
      onBlur: ({ currentTarget, relatedTarget }) => {
        // The way to put the list right is outside it: on it, the list still waits.
        if (!(
          relatedTarget instanceof Element &&
          (currentTarget.contains(relatedTarget) || relatedTarget.closest('[data-fresh]') !== null)
        )) {
          const letGo = () => {
            setKeyed(false);
          };

          // A row that has left the list is drawn only while the keys are on the list.
          if (relatedTarget === null) {
            closeAfterBlur({
              holdsFocus: () => currentTarget.contains(document.activeElement),
              isOpen: () => currentTarget.isConnected,
              close: letGo,
            });
          } else {
            letGo();
          }
        }
      },
    },
  };
}
