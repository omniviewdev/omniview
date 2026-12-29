import { tokenVar } from '@omniviewdev/kit';
import { useLayoutEffect, useRef, type RefObject } from 'react';

const running = new WeakMap<Element, Animation>();

/** The kit's short time in milliseconds, whichever unit the engine says it in: none where motion is reduced. */
function shortOf(element: HTMLElement): number {
  const said = getComputedStyle(element)
    .getPropertyValue(tokenVar('--ov-duration-short').slice(4, -1))
    .trim();
  const value = Number.parseFloat(said);
  return Number.isNaN(value) ? 0 : said.endsWith('ms') ? value : value * 1000;
}

const shiftOf = (element: HTMLElement): number =>
  new DOMMatrixReadOnly(getComputedStyle(element).transform).m41;

/**
 * What stands in the row slides to its new place when `arrangement` changes, and jumps there when only the window does. An item is a direct child of the row, by the id it carries in `data-slide`; one that is new is simply there. The time is the kit's own, which is none where motion is reduced.
 */
export function useSlide(row: RefObject<HTMLElement | null>, arrangement: string): void {
  const before = useRef<{ readonly of: string; readonly at: ReadonlyMap<string, number> }>(null);
  useLayoutEffect(() => {
    const items = [...(row.current?.querySelectorAll<HTMLElement>('[data-slide]') ?? [])];
    const last = before.current;
    if (last?.of === arrangement) {
      return;
    }

    const at = new Map(items.map((item) => [item.dataset.slide ?? '', item.offsetLeft]));
    const duration = items.length === 0 ? 0 : shortOf(items[0]);
    before.current = { of: arrangement, at };
    if (last === null || duration === 0) {
      return;
    }

    for (const item of items) {
      const id = item.dataset.slide ?? '';
      const from = last.at.get(id);
      const to = at.get(id) ?? 0;
      if (from !== undefined && from !== to) {
        // One that is on its way goes on from where it is drawn.
        const under = running.get(item);
        const by = under?.playState === 'running' ? shiftOf(item) : 0;
        under?.cancel();
        running.set(
          item,
          item.animate(
            [{ transform: `translateX(${String(from + by - to)}px)` }, { transform: 'none' }],
            { duration, easing: 'ease-out' },
          ),
        );
      }
    }
  });
}
