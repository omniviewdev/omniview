import { useLayoutEffect, useState, useSyncExternalStore } from 'react';

// How a row of the panel gives way for lack of room. The things in it must not shrink below what they need (`flex-shrink: 0`, or a `min-width`): what shrinks is never seen to be short of room.

/** A document without a layout engine says nothing of a padding. */
const pixels = (said: string): number => Number.parseFloat(said) || 0;

type Read = {
  /** What the things in the row take, from the first edge to the last, with its padding. What does not fit stands past the row's end, and is counted. */
  readonly taken: number;
  /** The width of each of them. */
  readonly sizes: string;
};

function readOf(row: HTMLElement): Read {
  let start = Number.POSITIVE_INFINITY;
  let end = Number.NEGATIVE_INFINITY;
  const sizes: number[] = [];
  for (const child of row.children) {
    const box = child.getBoundingClientRect();
    sizes.push(Math.round(box.width));
    if (box.width > 0 && getComputedStyle(child).position !== 'absolute') {
      start = Math.min(start, box.left);
      end = Math.max(end, box.right);
    }
  }

  const { paddingInlineStart, paddingInlineEnd } = getComputedStyle(row);
  return {
    taken: end < start ? 0 : end - start + pixels(paddingInlineStart) + pixels(paddingInlineEnd),
    sizes: sizes.join(' '),
  };
}

const shown = (one: Element): boolean => one.getClientRects().length > 0;

/** The control of the row that a person had goes where it is gone: to the one that has its name now, else to the last of the row, which is the menu that has what gave way. */
function heirOf(row: HTMLElement, name: string | null): HTMLElement | undefined {
  const controls = [...row.querySelectorAll<HTMLElement>('button')].filter(shown);
  const same =
    name === null ? undefined : controls.find((one) => one.getAttribute('aria-label') === name);
  return same ?? controls.at(-1);
}

type Options = {
  /** The row, once it is drawn. */
  readonly row: () => HTMLElement | null;
  /** The last step. */
  readonly last: number;
};

class Steps {
  step = 0;
  private told: (() => void) | undefined;
  /** What the row was seen to need at each step it did not fit at. A step that is not in here has not been seen to be too wide. */
  private needs: Array<number | undefined> = [];
  /** The row as it was read last. */
  private width = 0;
  private drawn = 0;
  private sizes = '';
  private had: HTMLElement | undefined;
  private element: HTMLElement | undefined;
  private observer: ResizeObserver | undefined;
  private readonly watched = new Set<Element>();
  private last = 0;
  /** The frame after the one in which the observer had a step taken. */
  private rest = 0;

  readonly get = (): number => this.step;

  readonly subscribe = (listener: () => void): (() => void) => {
    this.told = listener;
    return () => {
      this.told = undefined;
    };
  };

  /** The row was drawn. */
  readonly look = (element: HTMLElement | null, last: number): void => {
    this.last = last;
    if (element !== (this.element ?? null)) {
      this.leave();
      this.element = element ?? undefined;
      element?.addEventListener('focusin', this.focused);
      element?.addEventListener('focusout', this.blurred);
    }

    if (element === null) {
      return;
    }

    this.watch(element);
    // The report of the observer comes after the page is laid out and before it is painted, so a read there asks the page for nothing. A step that was taken is read at once, for the next one.
    if (this.observer === undefined || this.drawn !== this.step) {
      this.read();
    }

    this.keepKeyboard(element);
  };

  readonly leave = (): void => {
    this.element?.removeEventListener('focusin', this.focused);
    this.element?.removeEventListener('focusout', this.blurred);
    cancelAnimationFrame(this.rest);
    this.rest = 0;
    this.observer?.disconnect();
    this.observer = undefined;
    this.watched.clear();
    this.element = undefined;
    this.had = undefined;
  };

  private readonly focused = ({ target }: FocusEvent): void => {
    this.had = target instanceof HTMLElement ? target : undefined;
  };

  private readonly blurred = ({ target }: FocusEvent): void => {
    // A press elsewhere or a Tab out is the person's own move. A control that is taken out of the row says so too, before it is gone.
    queueMicrotask(() => {
      if (target === this.had && this.had !== undefined && shown(this.had)) {
        this.had = undefined;
      }
    });
  };

  /** The row and each thing in it: a word that comes late or a larger text changes the size of one of them, and not that of the row. */
  private watch(element: HTMLElement): void {
    if (typeof ResizeObserver === 'undefined' || this.rest !== 0) {
      return;
    }

    this.observer ??= new ResizeObserver(() => {
      this.read();
      if (this.drawn !== this.step) {
        // The step changes the things in the row, which are as deep in the page as what was just reported: an engine has no report of them left in this frame, and says so as an error. They are watched again from the next one.
        this.observer?.disconnect();
        this.watched.clear();
        this.rest = requestAnimationFrame(() => {
          this.rest = 0;
          this.watch(element);
        });
      }
    });
    const now = new Set<Element>([element, ...element.children]);
    for (const one of this.watched) {
      if (!now.has(one)) {
        this.observer.unobserve(one);
        this.watched.delete(one);
      }
    }

    for (const one of now) {
      if (!this.watched.has(one)) {
        this.watched.add(one);
        this.observer.observe(one);
      }
    }
  }

  private read(): void {
    const { element } = this;
    // The search that was opened has the row to itself: the row is read again when it closes.
    if (element === undefined || element.clientWidth === 0 || 'ovSeeking' in element.dataset) {
      return;
    }

    const width = element.clientWidth;
    const { taken, sizes } = readOf(element);
    // Another size in a row that is as wide as it was, at the step it was at: what it says is not what was measured.
    if (width === this.width && this.drawn === this.step && sizes !== this.sizes) {
      this.needs = [];
    }

    this.width = width;
    this.drawn = this.step;
    this.sizes = sizes;
    if (taken > width + 0.5) {
      this.needs[this.step] = taken;
    }

    let next = 0;
    while (next < this.last && (this.needs[next] ?? 0) > width + 0.5) {
      next += 1;
    }

    if (next !== this.step) {
      this.step = next;
      this.told?.();
    }
  }

  private keepKeyboard(element: HTMLElement): void {
    const { had } = this;
    const { activeElement } = document;
    if (
      had !== undefined &&
      !(had.isConnected && shown(had)) &&
      (activeElement === null || activeElement === document.body || activeElement === had)
    ) {
      heirOf(element, had.getAttribute('aria-label'))?.focus();
    }
  }
}

/**
 * How far a row gives way: 0 where all of it fits, up to `last`. The caller draws less at each step, in the order in which its things may go, and the row stands at the first step that fits, measured on the row itself and not on the window: a pane is narrow in a
 * wide window. A new step is drawn before the frame that needs it is painted, and a width that was measured before costs no second measure. The keyboard on a control that gives way goes to the one that has its name, else to the last of the row.
 */
export function useGiveWay({ row, last }: Options): number {
  const [steps] = useState(() => new Steps());
  const step = useSyncExternalStore(steps.subscribe, steps.get, steps.get);
  useLayoutEffect(() => {
    steps.look(row(), last);
  });
  useLayoutEffect(() => steps.leave, [steps]);
  return Math.min(step, last);
}
