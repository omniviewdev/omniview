import {
  useLayoutEffect,
  useRef,
  useState,
  type MouseEvent,
  type PointerEvent,
  type RefObject,
} from 'react';

/** How long a toast has stood in its place before a press on it counts. */
const STILL = 500;
const TOAST = '[data-notices-part="toast"]';
const NONE: ReadonlySet<string> = new Set();

const toastOf = (node: EventTarget | null): Element | null =>
  node instanceof Element ? node.closest(TOAST) : null;

export type Still = {
  /** What came while the pointer was in the stack: it stands above the others until the pointer leaves, so that none moves under it. */
  readonly late: ReadonlySet<string>;
  readonly onPointerOut: (event: PointerEvent<HTMLElement>) => void;
  readonly onPointerDown: (event: PointerEvent<HTMLElement>) => void;
  readonly onClick: (event: MouseEvent<HTMLElement>) => void;
};

/** Keeps a press for the toast it was meant for: one that has just come, or moved, to where another stood takes none. */
export function useStill(layer: RefObject<HTMLElement | null>, keys: readonly string[]): Still {
  const [late, setLate] = useState(NONE);
  const known = useRef<readonly string[]>([]);
  const places = useRef(new WeakMap<Element, { readonly top: number; readonly since: number }>());
  /** Since when the stack is empty; `undefined` while something stands in it. */
  const empty = useRef<number | undefined>(-Infinity);
  const pressed = useRef<{ readonly toast: Element; readonly isStill: boolean } | null>(null);

  const measure = (): void => {
    const now = performance.now();
    const toasts = layer.current?.querySelectorAll(TOAST) ?? [];
    // Nobody aims at a toast where none stood: the first ones take a press at once.
    const isFirst = empty.current !== undefined && now - empty.current >= STILL;
    for (const toast of toasts) {
      const top = Math.round(toast.getBoundingClientRect().top);
      const before = places.current.get(toast);
      if (before?.top !== top) {
        places.current.set(toast, {
          top,
          since: before === undefined && isFirst ? -Infinity : now,
        });
      }
    }

    empty.current = toasts.length > 0 ? undefined : (empty.current ?? now);
  };

  const drawn = JSON.stringify(keys);
  useLayoutEffect(() => {
    const now = JSON.parse(drawn) as string[];
    const came = now.filter((key) => !known.current.includes(key));
    known.current = now;
    if (came.length > 0 && came.length < now.length && layer.current?.matches(':hover') === true) {
      setLate((before) => new Set([...before, ...came]));
    }
  }, [drawn, layer]);

  // Whatever drew the stack may have moved it.
  useLayoutEffect(measure);

  return {
    late,
    onPointerOut: (event) => {
      if (late.size > 0 && toastOf(event.relatedTarget) === null) {
        setLate(NONE);
      }
    },
    onPointerDown: (event) => {
      measure();
      const toast = toastOf(event.target);
      const place = toast === null ? undefined : places.current.get(toast);
      pressed.current =
        toast === null || place === undefined
          ? null
          : { toast, isStill: performance.now() - place.since >= STILL };
    },
    onClick: (event) => {
      const press = pressed.current;
      pressed.current = null;
      // A press of the keys has no count, and is on what has the focus.
      if (
        event.detail > 0 &&
        press !== null &&
        (!press.isStill || press.toast !== toastOf(event.target))
      ) {
        event.preventDefault();
        event.stopPropagation();
      }
    },
  };
}
