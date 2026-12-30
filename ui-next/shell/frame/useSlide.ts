import { tokenVar } from '@omniviewdev/kit';
import { useLayoutEffect, useRef, type RefObject } from 'react';

const running = new WeakMap<Element, Animation>();

/** The kit's short time in milliseconds, whichever unit the engine says it in: none where motion is reduced. */
export function shortOf(element: HTMLElement): number {
  const said = getComputedStyle(element)
    .getPropertyValue(tokenVar('--ov-duration-short').slice(4, -1))
    .trim();
  const value = Number.parseFloat(said);
  return Number.isNaN(value) ? 0 : said.endsWith('ms') ? value : value * 1000;
}

const shiftOf = (element: HTMLElement): number =>
  new DOMMatrixReadOnly(getComputedStyle(element).transform).m41;

type Slide = {
  /** Finds what slides in the row, and names it: the same name is the same thing in its next place. */
  readonly items: string;
  readonly nameOf: (item: HTMLElement) => string | undefined;
  /** What stands in the row: a change of it moves what stays. */
  readonly arrangement: string;
  /** Whose row it is: with another one everything is another, and nothing moves. */
  readonly group?: string | undefined;
};

/**
 * What stands in a row slides to its new place when its arrangement changes, one that is new comes in, and all of it jumps when only the window changes. The time is the kit's own, which is none where motion is reduced. It moves what is drawn and nothing waits for it.
 */
export function useSlide(
  row: RefObject<HTMLElement | null>,
  { items: selector, nameOf, arrangement, group = '' }: Slide,
): void {
  const before = useRef<{
    readonly of: string;
    readonly group: string;
    readonly at: ReadonlyMap<string, number>;
  }>(null);
  useLayoutEffect(() => {
    const last = before.current;
    if (last?.of === arrangement && last.group === group) {
      return;
    }

    const items = [...(row.current?.querySelectorAll<HTMLElement>(selector) ?? [])];
    const at = new Map(items.map((item) => [nameOf(item) ?? '', item.offsetLeft]));
    before.current = { of: arrangement, group, at };
    const duration =
      last === null || last.group !== group || items.length === 0 ? 0 : shortOf(items[0]);
    if (last === null || duration === 0) {
      return;
    }

    for (const item of items) {
      const name = nameOf(item) ?? '';
      const from = last.at.get(name);
      const to = at.get(name) ?? 0;
      if (from === to) {
        continue;
      }

      // One that is on its way goes on from where it is drawn.
      const under = running.get(item);
      const by = under?.playState === 'running' ? shiftOf(item) : 0;
      under?.cancel();
      running.set(
        item,
        item.animate(
          from === undefined
            ? [
                { opacity: 0, transform: 'scaleX(0.6)', transformOrigin: 'left' },
                { transform: 'none', transformOrigin: 'left' },
              ]
            : [{ transform: `translateX(${String(from + by - to)}px)` }, { transform: 'none' }],
          { duration, easing: 'ease-out' },
        ),
      );
    }
  });
}
