import { useEffect, useLayoutEffect, useRef, useState, type RefObject, type UIEvent } from 'react';
import { keepScroll, keptScroll, type Scroll } from './kept';
import type { PageMemory } from './memory';

/** How long a page that grows is followed to the position it was left at. */
const GROW_MS = 10_000;

/** How long after the last scroll event the position is written down: the scrolling has stopped. */
export const SCROLL_SETTLE_MS = 150;

export type ScrollMemory = {
  /** On the element that holds the page, to hear every scroll inside it (a scroll event does not bubble). */
  readonly onScrollCapture: (event: UIEvent<HTMLElement>) => void;
  /** Writes the position now, if the table was scrolled and it is not written yet: for a press or a key that may take the page away before the scrolling is known to have stopped. */
  readonly flush: () => void;
};

type ScrollMemoryOptions = {
  /** The element that holds the page: the table's region is looked for inside it. The page puts the ref on it. */
  readonly root: RefObject<HTMLElement | null>;
  readonly memory: PageMemory | undefined;
  /** What the host held when the page was drawn: where the table was left. */
  readonly opened: unknown;
  /** The name of the table's scroll region: the list's title. */
  readonly label: string;
  /** The list has everything it will show: a position it cannot reach now it never will, and is put back as far as it goes. */
  readonly settled: boolean;
  /** Structured lists have no table while they show no rows (loading, a refusal): `suspended`. Rows that stay on screen, a stale reply's last rows included, are a table like any other: `readable`. Legacy lists keep their existing restore behavior. */
  readonly availability: 'readable' | 'suspended' | undefined;
  /** The page grows after it is settled (a card that is read last): a position it cannot reach yet is reached as its content grows, until the person does something, or for `GROW_MS`. */
  readonly grows?: boolean | undefined;
};

/** What a person does before a page scrolls, or before they open something in it. */
const INPUT = ['wheel', 'touchstart', 'pointerdown', 'keydown'] as const;

/**
 * Scrolls `region` on to `wanted` as its content grows, until it is there, the person does something, or `GROW_MS` are over. What scrolls it meanwhile is the page's own: content that was drawn anew clamps the offset on the way. An offset that goes back
 * while the content is as high as at the last step is the person's, also where no event of theirs was heard. `put` is told after each step, and `done` when the following ends. Answers what ends it.
 */
function followGrowth(
  region: HTMLElement,
  wanted: number,
  put: () => void,
  done: () => void,
): () => void {
  let at = region.scrollTop;
  let height = region.scrollHeight;
  const stop = () => {
    observer.disconnect();
    region.removeEventListener('scroll', scrolled);
    clearTimeout(timer);
    for (const type of INPUT) {
      removeEventListener(type, stop, true);
    }

    done();
  };

  const scrolled = () => {
    if (region.scrollHeight === height && region.scrollTop < at) {
      stop();
    }
  };

  const observer = new ResizeObserver(() => {
    const top = Math.min(wanted, region.scrollHeight - region.clientHeight);
    if (top > region.scrollTop) {
      region.scrollTop = top;
      put();
    }

    at = region.scrollTop;
    height = region.scrollHeight;
    if (at >= wanted) {
      stop();
    }
  });
  const timer = setTimeout(stop, GROW_MS);
  region.addEventListener('scroll', scrolled, { passive: true });
  for (const type of INPUT) {
    addEventListener(type, stop, { capture: true, passive: true });
  }

  for (const child of region.children) {
    observer.observe(child);
  }

  return stop;
}

const regionOf = (root: Element | null, label: string): HTMLElement | null =>
  root === null
    ? null
    : ([...root.querySelectorAll<HTMLElement>('[role="region"]')].find(
        (element) => element.getAttribute('aria-label') === label,
      ) ?? null);

/**
 * Where the list's table is scrolled, kept for the host to give back (H7: Back, Forward, a reload, a page the keep-alive cap let go). The kit's table takes no offset and says none, so this reads the one thing
 * it has: its named scroll region (`role="region"`, named by the list's title), as the page host does for every scroller.
 *
 * WRITING: the position is written once the scrolling has stopped (`SCROLL_SETTLE_MS`), or at once when the person presses on the page or a key, because that may be what takes the page away. It is never written
 * on mount, never for a scroll of anything but the table, and never when the page goes: by then the tab has moved on, and a write would be the next page's.
 *
 * READING: as the page opens, the table is put back where the host says it was left, as soon as the table can reach that place: while the list loads or its rows are still coming there is nothing to scroll, so it
 * waits, and it puts the table back as far as it goes once the list is complete. A table that is already scrolled, because the person did it, is theirs and is left alone.
 */
export function useScrollMemory({
  root,
  memory,
  opened,
  label,
  settled,
  availability,
  grows,
}: ScrollMemoryOptions): ScrollMemory {
  const [wanted] = useState(() => keptScroll(opened));
  // Where the table is to be put back: nothing once it is there, once the person scrolled it, or once the list is complete and it was put back as far as it goes.
  const pending = useRef<Scroll | undefined>(wanted);
  const lastPosition = useRef(wanted);
  const restored = useRef<(Scroll & { readonly region: HTMLElement }) | undefined>(undefined);
  // The position the table was last seen at and has not been written, and the timer that writes it.
  const latest = useRef<Scroll | undefined>(undefined);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  // The position last written: a position equal to it is not written again (the table may be drawn again, and the page writes nothing it already holds).
  const written = useRef<Scroll | undefined>(wanted);
  const following = useRef<() => void>(undefined);

  // After every render until it has put the table back: the rows, and so the room to scroll, arrive with a render of the page.
  useLayoutEffect(() => {
    if (availability === 'suspended') {
      pending.current = lastPosition.current;
      restored.current = undefined;
      return;
    }

    const target = pending.current;
    const region = target === undefined ? null : regionOf(root.current, label);
    if (target === undefined || region === null) {
      return;
    }

    const restore = () => {
      if (pending.current !== target) {
        return true;
      }

      if (region.scrollTop !== 0 || region.scrollLeft !== 0) {
        pending.current = undefined;
        return true;
      }

      const top = Math.max(0, region.scrollHeight - region.clientHeight);
      const left = Math.max(0, region.scrollWidth - region.clientWidth);
      if (target.top > top || target.left > left) {
        if (!settled) {
          return false;
        }

        // A complete source can mount a nonempty virtual table one commit before its first rows.
        // Its current scroll range is not yet the farthest the user can reach.
        if (availability === 'readable') {
          const table = region.querySelector('table');
          if (
            table !== null &&
            Number(table.getAttribute('aria-rowcount')) > 1 &&
            !table.tBodies[0]?.rows.length
          ) {
            return false;
          }
        }
      }

      region.scrollTop = Math.min(target.top, top);
      region.scrollLeft = Math.min(target.left, left);
      // The scroll the browser delivers for this is the page's own, not to be written.
      const put = () => {
        if (region.scrollTop !== 0 || region.scrollLeft !== 0) {
          restored.current = { region, top: region.scrollTop, left: region.scrollLeft };
        }
      };

      put();
      pending.current = undefined;
      if (grows && target.top > top) {
        following.current = followGrowth(region, target.top, put, () => {
          following.current = undefined;
        });
      }

      return true;
    };

    if (!restore() && settled) {
      const body = region.querySelector('tbody');
      if (body !== null) {
        const mounted = new MutationObserver(() => {
          if (restore()) {
            mounted.disconnect();
          }
        });
        mounted.observe(body, { childList: true });
        return () => {
          mounted.disconnect();
        };
      }
    }
  });

  useEffect(
    () => () => {
      clearTimeout(timer.current);
      following.current?.();
    },
    [],
  );

  const flush = () => {
    clearTimeout(timer.current);
    timer.current = undefined;
    const position = latest.current;
    latest.current = undefined;
    if (
      position !== undefined &&
      memory !== undefined &&
      (written.current?.top !== position.top || written.current?.left !== position.left)
    ) {
      written.current = position;
      memory.write(keepScroll(memory.read(), position));
    }
  };

  const onScrollCapture = (event: UIEvent<HTMLElement>) => {
    const { target } = event;
    if (
      !(target instanceof HTMLElement) ||
      target.getAttribute('role') !== 'region' ||
      target.getAttribute('aria-label') !== label
    ) {
      return;
    }

    const { scrollTop, scrollLeft } = target;
    const echo = restored.current;
    if (echo?.region === target) {
      restored.current = undefined;
      // The browser delivers restoration's scroll later; only ignore its unchanged offsets.
      if (echo.top === scrollTop && echo.left === scrollLeft) {
        return;
      }
    }

    // Not there yet, and the person has done nothing: where the page is on its way is not to be written.
    if (following.current !== undefined) {
      return;
    }

    const position = { top: Math.round(scrollTop), left: Math.round(scrollLeft) };
    if (pending.current !== undefined) {
      // Not put back yet, so the table is at its start, which is not where the page was left and is not to be written over it. Anywhere else is the person's, and theirs wins.
      if (position.top === 0 && position.left === 0) {
        return;
      }

      pending.current = undefined;
    }

    lastPosition.current = position;
    latest.current = position;
    clearTimeout(timer.current);
    timer.current = setTimeout(flush, SCROLL_SETTLE_MS);
  };

  return { onScrollCapture, flush };
}
