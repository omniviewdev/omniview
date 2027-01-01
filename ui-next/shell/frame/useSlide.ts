import { tokenVar } from '@omniviewdev/kit';
import { useEffect, useLayoutEffect, useRef, type RefObject } from 'react';

const said = (element: Element, token: ReturnType<typeof tokenVar>): string =>
  getComputedStyle(element).getPropertyValue(token.slice(4, -1)).trim();

/** The kit's short time in milliseconds, whichever unit the engine says it in: none where motion is reduced. */
export function shortOf(element: Element): number {
  const time = said(element, tokenVar('--ov-duration-short'));
  const value = Number.parseFloat(time);
  return Number.isNaN(value) ? 0 : time.endsWith('ms') ? value : value * 1000;
}

/** The one motion of what stands in a row: the theme's time and curve. */
export const motionOf = (
  element: Element,
): { readonly duration: number; readonly easing: string } => ({
  duration: shortOf(element),
  easing: said(element, tokenVar('--ov-easing-standard')) || 'ease-out',
});

/** What an element is drawn by now: how far it is moved, and how much it is stretched. */
export function drawnBy(element: Element): { readonly by: number; readonly scale: number } {
  const { transform } = getComputedStyle(element);
  if (transform === 'none' || transform === '') {
    return { by: 0, scale: 1 };
  }

  const { m11, m41 } = new DOMMatrixReadOnly(transform);
  return { by: m41, scale: m11 };
}

/** Whatever a thing goes with on its way: itself, and what it stands in, up to the window. */
function* carriersOf(element: Element): Generator<Element> {
  for (
    let one: Element | null = element;
    one !== null && !one.matches('[data-shell-part="window"]');
    one = one.parentElement
  ) {
    yield one;
  }
}

/** Where a thing has its place in the row, whether it is on its way there or not. */
export function placeOf(element: Element): DOMRect {
  const { x, y, width, height } = element.getBoundingClientRect();
  let by = 0;
  for (const one of carriersOf(element)) {
    if (slides(one)) {
      by += drawnBy(one).by;
    }
  }

  return new DOMRect(x - by, y, width, height);
}

/** A thing that is taken in hand goes nowhere by itself. */
export function endSlide(element: Element): void {
  for (const one of carriersOf(element)) {
    for (const animation of typeof one.getAnimations === 'function' ? one.getAnimations() : []) {
      if (animation.id === 'slide') {
        animation.cancel();
      }
    }
  }
}

/** Whether a thing is on its way. */
export function slides(element: Element): boolean {
  return (
    typeof element.getAnimations === 'function' &&
    element.getAnimations().some(({ id }) => id === 'slide')
  );
}

/** How much of its end a thing does not show now. */
function hiddenOf(element: Element, rtl: boolean): number {
  const sides = /^inset\(([^)]*)\)/.exec(getComputedStyle(element).clipPath)?.[1].split(' ') ?? [];
  const end = rtl ? (sides[3] ?? sides[1]) : sides[1];
  return Math.max(0, Number.parseFloat(end ?? sides[0] ?? '') || 0);
}

/** The least that a row at rest slides for when its things get another width by themselves, in px. */
const LEAST = 2;
const HELD = '[data-dragging]';
/** How far around a thing its shadow, its ring and its feet reach. */
const AROUND = '-32px';

type Slide = {
  /** Finds what slides in the row, and names it: the same name is the same thing in its next place. One that stands in another goes with it. */
  readonly items: string;
  readonly nameOf: (item: HTMLElement) => string | undefined;
  /** What stands in the row, and what its widths follow: a change of it moves what stays. */
  readonly arrangement: string;
  /** Whose row it is: with another one everything is another, and nothing moves. */
  readonly group?: string | undefined;
};

/** Where a thing is laid out, from the edge that its row begins at, or the thing that it stands in. */
type Laid = { readonly start: number; readonly width: number };

/**
 * What stands in a row slides to its new place when its arrangement changes: one motion for all of it, whatever came, went or moved. What leaves is gone at once and the others close its room; what is new opens its own. Each goes on from where it is drawn now, so
 * a second change finds nothing out of place. Nothing is laid out again on the way: the row has its new form at once, and what is drawn follows it.
 *
 * What gets another width says what is what in it by `data-slide-part`: `ground` is what is drawn under it and stretches, `end` goes with its end, and `body` is seen as far as it reaches already.
 */
export function useSlide(
  row: RefObject<HTMLElement | null>,
  { items: selector, nameOf, arrangement, group = '' }: Slide,
): void {
  const resized = useRef(Number.NEGATIVE_INFINITY);
  const before = useRef<{
    readonly of: string;
    readonly group: string;
    readonly window: number;
    at: ReadonlyMap<string, Laid>;
  }>(null);
  const measure = useRef<() => ReadonlyMap<string, Laid>>(() => new Map());
  const slide = useRef<(relaid?: boolean) => void>(() => undefined);
  useLayoutEffect(() => {
    const itemsOf = (): HTMLElement[] => [
      ...(row.current?.querySelectorAll<HTMLElement>(selector) ?? []),
    ];
    measure.current = () => {
      const { current } = row;
      const rtl = current !== null && getComputedStyle(current).direction === 'rtl';
      const from = (box: DOMRect): number => (rtl ? -box.right : box.left);
      return new Map(
        itemsOf().map((item) => {
          const box = item.getBoundingClientRect();
          const around = item.parentElement?.closest<HTMLElement>(selector);
          const origin =
            around === null || around === undefined ? 0 : from(around.getBoundingClientRect());
          const shift = drawnBy(item).by * (rtl ? -1 : 1);
          return [nameOf(item) ?? '', { start: from(box) - shift - origin, width: box.width }];
        }),
      );
    };

    slide.current = (relaid = false) => {
      const last = before.current;
      if (!relaid && last?.of === arrangement && last.group === group) {
        return;
      }

      const items = itemsOf();
      const at = measure.current();
      // What is on its way goes on where nothing has another place than before. At rest a shift of a pixel, as letters make that come in their own face, is no way to go.
      const least = items.some(slides) ? 0.5 : LEAST;
      const stays =
        last?.window === window.innerWidth &&
        at.size === last.at.size &&
        [...at].every(([name, { start, width }]) => {
          const was = last.at.get(name);
          return (
            was !== undefined &&
            Math.abs(was.start - start) < least &&
            Math.abs(was.width - width) < least
          );
        });
      before.current = { of: arrangement, group, window: window.innerWidth, at };
      if (stays) {
        return;
      }

      if (last === null || items.length === 0 || typeof items[0].animate !== 'function') {
        return;
      }

      const rtl = getComputedStyle(items[0]).direction === 'rtl';
      const { duration, easing } = motionOf(items[0]);
      // What follows from another width of the window, a frame or two later, is there at once like the rest of it.
      if (last.window !== window.innerWidth) {
        resized.current = performance.now();
      }

      const still =
        last.group !== group || duration === 0 || performance.now() - resized.current < duration;
      // All of it is read before any of it is moved.
      const moves = items.map((item) => {
        const name = nameOf(item) ?? '';
        const parts = (of: string): HTMLElement[] => [
          ...[...item.querySelectorAll<HTMLElement>(`[data-slide-part='${of}']`)].filter(
            (part) => part.closest(selector) === item,
          ),
          ...(item.dataset.slidePart === of ? [item] : []),
        ];
        const [ground, end, body] = ['ground', 'end', 'body'].map(parts);
        const was = last.at.get(name);
        const now = at.get(name) ?? { start: 0, width: 0 };
        const shift = drawnBy(item).by * (rtl ? -1 : 1);
        // As wide as it is drawn: by where its end is, for a ground may have come with this very change.
        const drawn = (width: number): number =>
          end.length > 0
            ? width + drawnBy(end[0]).by * (rtl ? -1 : 1)
            : ground.length > 0
              ? width * drawnBy(ground[0]).scale
              : body.length > 0
                ? width - hiddenOf(body[0], rtl)
                : width;
        return {
          item,
          ground,
          end,
          body,
          now,
          was: was && { start: was.start + shift, width: drawn(was.width) },
          // One that comes with the whole of what it stands in is seen as far as that is.
          joins: items.some(
            (other) =>
              other !== item &&
              other.parentElement === item.parentElement &&
              last.at.has(nameOf(other) ?? ''),
          ),
          gap: Number.parseFloat(getComputedStyle(item.parentElement ?? item).columnGap) || 0,
        };
      });
      for (const { item, ground, end, body, now, was, joins, gap } of moves) {
        for (const one of new Set([item, ...ground, ...end, ...body])) {
          for (const animation of one.getAnimations()) {
            if (animation.id === 'slide') {
              animation.cancel();
            }
          }
        }

        // What is in hand, and what that stands in, goes with the pointer alone.
        if (still || item.matches(HELD) || item.querySelector(HELD) !== null) {
          continue;
        }

        const play = (of: readonly HTMLElement[], frames: Keyframe[]): void => {
          for (const one of of) {
            one.animate(frames, { duration, easing, id: 'slide', composite: 'replace' });
          }
        };
        const px = (by: number): string => `translateX(${String(rtl ? -by : by)}px)`;
        const seen = (short: number, over = AROUND): string =>
          rtl
            ? `inset(${AROUND} ${over} ${AROUND} ${String(short)}px)`
            : `inset(${AROUND} ${String(short)}px ${AROUND} ${over})`;
        if (was === undefined) {
          // It opens as its room does.
          if (joins) {
            play([item], [{ clipPath: seen(now.width) }, { clipPath: seen(-gap) }]);
          }

          continue;
        }

        const by = was.start - now.start;
        if (Math.abs(by) >= 0.5) {
          play([item], [{ transform: px(by) }, { transform: 'none' }]);
        }

        const short = now.width - was.width;
        if (Math.abs(short) >= 0.5 && now.width > 0) {
          const transformOrigin = rtl ? 'right' : 'left';
          play(ground, [
            { transform: `scaleX(${String(was.width / now.width)})`, transformOrigin },
            { transform: 'scaleX(1)', transformOrigin },
          ]);
          play(end, [{ transform: px(-short) }, { transform: 'none' }]);
          if (short > 0) {
            play(body, [{ clipPath: seen(short) }, { clipPath: seen(0) }]);
          } else if (
            // What still slides in from beyond its new end is seen, where all of it has room.
            items.every((other) => {
              const inner =
                other !== item && item.contains(other) ? at.get(nameOf(other) ?? '') : undefined;
              return (
                inner === undefined || inner.start + inner.width <= now.start + now.width + 0.5
              );
            })
          ) {
            play(body, [{ overflow: 'visible' }, { overflow: 'visible' }]);
          }
        }
      }
    };
    const had = before.current;
    slide.current();
    // What stands beside the row may take or give room for this change in the same draw, once this commit is through: the row slides to where that leaves it.
    if (had !== before.current && had !== null) {
      queueMicrotask(() => {
        slide.current(true);
      });
    }
  });

  // What stands beside the row, or in it, can take room or give it back by itself, a frame after the change that it answers: the row slides then too, from where it is drawn. A scroll moves all of it at once, and a later change starts from there.
  useEffect(() => {
    const { current } = row;
    if (current === null || typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const note = (): void => {
      if (before.current !== null) {
        before.current.at = measure.current();
      }
    };
    const observer = new ResizeObserver(() => {
      slide.current(true);
    });
    observer.observe(current);
    for (const item of current.querySelectorAll(selector)) {
      observer.observe(item);
    }

    current.addEventListener('scroll', note, { capture: true, passive: true });
    return () => {
      observer.disconnect();
      current.removeEventListener('scroll', note, { capture: true });
    };
  }, [row, selector, arrangement]);
}
