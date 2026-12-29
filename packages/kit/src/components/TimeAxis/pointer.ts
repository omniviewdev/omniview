import { useEffect, useRef, type PointerEvent } from 'react';

/** What a drag does as the pointer moves: told where it is, in pixels from the left of the strip, and how wide the strip is. */
export type Drag = (x: number, width: number) => void;

export type Press = {
  /** Pixels from the left of the strip, and from its top. */
  readonly x: number;
  readonly y: number;
  readonly width: number;
  /** The element the press landed on. */
  readonly target: Element | null;
  /** The element the drag is over: the box that holds the strip. */
  readonly element: HTMLElement;
};

export type PointerPlan = {
  readonly disabled: boolean;
  /** What a primary press does: the drag to run, or `undefined` to leave the press alone. */
  readonly begin: (press: Press) => Drag | undefined;
  /** The pointer was released at the end of a drag. */
  readonly end: () => void;
  /** The browser took the pointer away: the drag is over and nothing is read. */
  readonly cancel: () => void;
};

export type PointerHandlers = {
  readonly onPointerDown: (event: PointerEvent<HTMLElement>) => void;
  readonly onPointerMove: (event: PointerEvent<HTMLElement>) => void;
  readonly onPointerUp: (event: PointerEvent<HTMLElement>) => void;
  readonly onPointerCancel: (event: PointerEvent<HTMLElement>) => void;
  readonly onLostPointerCapture: (event: PointerEvent<HTMLElement>) => void;
};

type Active = { readonly id: number; readonly element: HTMLElement; readonly drag: Drag };

/**
 * One drag at a time over an element: the press picks what to do, the moves are told where the pointer is, and the release or the loss of
 * the pointer ends it. The element keeps the pointer (pointer capture) so a drag goes on outside it. Only the primary button starts a
 * drag, and a second pointer is ignored while one is down. `abort` ends the drag from outside (Escape) without a release.
 */
export function usePointerDrag(plan: PointerPlan): {
  readonly handlers: PointerHandlers;
  readonly abort: () => void;
} {
  const active = useRef<Active | undefined>(undefined);
  const latest = useRef(plan);
  useEffect(() => {
    latest.current = plan;
  });

  const point = (event: PointerEvent<HTMLElement>, element: HTMLElement) => {
    const rect = element.getBoundingClientRect();
    return { x: event.clientX - rect.left, y: event.clientY - rect.top, width: rect.width };
  };

  const letGo = (current: Active) => {
    if (
      typeof current.element.hasPointerCapture === 'function' &&
      current.element.hasPointerCapture(current.id)
    ) {
      current.element.releasePointerCapture(current.id);
    }
  };

  const onPointerDown = (event: PointerEvent<HTMLElement>) => {
    const { disabled, begin } = latest.current;
    if (disabled || event.button !== 0 || active.current !== undefined) {
      return;
    }

    const element = event.currentTarget;
    const press: Press = {
      ...point(event, element),
      target: event.target instanceof Element ? event.target : null,
      element,
    };
    const drag = begin(press);
    if (drag === undefined) {
      return;
    }

    // A drag selects no text, and it is not left to the browser's own gestures.
    event.preventDefault();
    active.current = { id: event.pointerId, element, drag };
    if (typeof element.setPointerCapture === 'function') {
      element.setPointerCapture(event.pointerId);
    }

    drag(press.x, press.width);
  };

  const onPointerMove = (event: PointerEvent<HTMLElement>) => {
    const current = active.current;
    if (current?.id === event.pointerId) {
      const { x, width } = point(event, current.element);
      current.drag(x, width);
    }
  };

  const onPointerUp = (event: PointerEvent<HTMLElement>) => {
    const current = active.current;
    if (current?.id === event.pointerId) {
      active.current = undefined;
      letGo(current);
      latest.current.end();
    }
  };

  const onPointerCancel = (event: PointerEvent<HTMLElement>) => {
    const current = active.current;
    if (current?.id === event.pointerId) {
      active.current = undefined;
      letGo(current);
      latest.current.cancel();
    }
  };

  const abort = () => {
    const current = active.current;
    if (current !== undefined) {
      active.current = undefined;
      letGo(current);
    }
  };

  return {
    handlers: {
      onPointerDown,
      onPointerMove,
      onPointerUp,
      onPointerCancel,
      onLostPointerCapture: onPointerCancel,
    },
    abort,
  };
}
