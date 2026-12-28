import { useEffect, useRef } from 'react';
import type { Operation } from '../panel/operations/types';

/** A failure is read when a person could see it for this long. */
const READ_AFTER_MS = 1000;

/** What has rows that a person has not seen, and is told which ones were in sight. */
export type Seeable = {
  readonly getSnapshot: () => {
    readonly rows: ReadonlyArray<Pick<Operation, 'id' | 'attempt' | 'batch'>>;
    readonly messages?: ReadonlyArray<Pick<Operation, 'id' | 'attempt' | 'batch'>>;
    readonly unread: { readonly ids: readonly string[] };
  };
  readonly markRead: (ids: readonly string[]) => unknown;
};

/** The runs in sight: the rows of a list that its region shows under its header, and what says of itself that it shows one. */
function inSight(root: HTMLElement): ReadonlySet<string> {
  const seen = new Set<string>();
  if (document.visibilityState === 'hidden') {
    return seen;
  }

  for (const shown of root.querySelectorAll<HTMLElement>('[data-run-shown]')) {
    seen.add(shown.dataset.runShown ?? '');
  }

  const region = root.matches('[data-run-list]')
    ? root
    : root.querySelector('[data-ov-scroll-region]');
  // Beside a run in a narrow view the list is there and is not drawn.
  if (region?.closest('[data-narrow]') === null) {
    const { top: start, bottom } = region.getBoundingClientRect();
    const top = region.querySelector('thead th')?.getBoundingClientRect().bottom ?? start;
    for (const row of region.querySelectorAll<HTMLElement>('[data-run]')) {
      const box = row.getBoundingClientRect();
      const middle = (box.top + box.bottom) / 2;
      if (middle <= bottom && (middle >= top || region.scrollTop === 0)) {
        seen.add(row.dataset.run ?? '');
      }
    }
  }

  return seen;
}

/** What draws runs in this window now. */
const drawing = new Set<HTMLElement>();

/** Whether a run is on screen in this window: its page, its detail or its row. */
export const isInSight = (id: string): boolean =>
  [...drawing].some((root) => root.getClientRects().length > 0 && inSight(root).has(id));

/**
 * Marks read what was in sight for a second, in the window in front: each failure has its own, which ends when it leaves the screen. It is asked for once while it stays there; a mark that failed leaves it unread for the next time it is shown. A member of a
 * batch is read with its batch, whose row counts it. A glance is no place where a run is open: `isInSight` does not count it.
 */
export function useSeen(operations: Seeable, element: HTMLElement | null, isGlance = false): void {
  const look = useRef<() => void>(undefined);
  useEffect(() => {
    if (element === null) {
      return undefined;
    }

    if (!isGlance) {
      drawing.add(element);
    }

    /** When each unread id came in sight; `Infinity` once it was asked for. */
    const since = new Map<string, number>();
    let timer: ReturnType<typeof setTimeout> | undefined;
    const run = () => {
      clearTimeout(timer);
      timer = undefined;
      const { rows, messages = [], unread } = operations.getSnapshot();
      if (unread.ids.length === 0) {
        since.clear();
        return;
      }

      const shown = document.hasFocus() ? inSight(element) : new Set<string>();
      const wanted = new Set(unread.ids);
      const visible = new Set<string>();
      for (const row of [...rows, ...messages]) {
        const id = row.attempt?.id ?? row.id;
        if (
          wanted.has(id) &&
          (shown.has(row.id) || (row.batch?.kind === 'child' && shown.has(row.batch.parentId)))
        ) {
          visible.add(id);
        }
      }

      for (const id of since.keys()) {
        if (!visible.has(id)) {
          since.delete(id);
        }
      }

      const now = performance.now();
      const due: string[] = [];
      let next = Infinity;
      for (const id of visible) {
        const from = since.get(id) ?? now;
        if (now - from >= READ_AFTER_MS) {
          due.push(id);
          since.set(id, Infinity);
        } else {
          since.set(id, from);
          next = Math.min(next, from + READ_AFTER_MS - now);
        }
      }

      if (next !== Infinity) {
        timer = setTimeout(run, Math.max(1, Math.ceil(next)));
      }

      if (due.length > 0) {
        void operations.markRead(due);
      }
    };

    look.current = run;
    const sizes = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(run);
    sizes?.observe(element);

    // The table draws and drops rows by itself, as it is measured and scrolled.
    const drawn = new MutationObserver(run);
    drawn.observe(element, { childList: true, subtree: true });
    element.addEventListener('scroll', run, { capture: true, passive: true });
    document.addEventListener('visibilitychange', run);
    window.addEventListener('focus', run);
    window.addEventListener('blur', run);
    return () => {
      drawing.delete(element);
      clearTimeout(timer);
      look.current = undefined;
      sizes?.disconnect();
      drawn.disconnect();
      element.removeEventListener('scroll', run, { capture: true });
      document.removeEventListener('visibilitychange', run);
      window.removeEventListener('focus', run);
      window.removeEventListener('blur', run);
    };
  }, [operations, element, isGlance]);
  // What is in sight may be another after any draw.
  useEffect(() => {
    look.current?.();
  });
}
