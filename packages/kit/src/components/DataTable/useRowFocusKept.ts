import { useLayoutEffect, useRef, type RefObject } from 'react';
import { controlsOf } from './useRowArrows';

// A focused row that goes takes the focus with it, to the page's body, and a person on the keys starts again at the top of the page. It goes to the row that took its place: the same control of it, or of the last row where none did.
// A row that only scrolled out of the window is still among the rows, and is left alone.

type Held = { readonly id: string; readonly index: number; readonly control: number };

export function useRowFocusKept(
  regionRef: RefObject<HTMLElement | null>,
  rows: ReadonlyArray<{ readonly id: string }>,
): void {
  const latest = useRef(rows);
  const held = useRef<Held | undefined>(undefined);
  useLayoutEffect(() => {
    const region = regionRef.current!;
    const note = (event: Event) => {
      const target = event.target as Element;
      const row = region.contains(target) ? target.closest('tbody tr[data-ov-index]') : null;
      const index = Number(row?.getAttribute('data-ov-index'));
      const id = latest.current[index]?.id;
      held.current =
        row === null || id === undefined
          ? undefined
          : { id, index, control: controlsOf(row).indexOf(target as HTMLElement) };
    };

    // What takes the focus, or is pressed, anywhere else is where the person is now.
    const doc = region.ownerDocument;
    doc.addEventListener('focusin', note, true);
    doc.addEventListener('pointerdown', note, true);
    return () => {
      doc.removeEventListener('focusin', note, true);
      doc.removeEventListener('pointerdown', note, true);
    };
  }, [regionRef]);
  useLayoutEffect(() => {
    latest.current = rows;
    const was = held.current;
    const region = regionRef.current!;
    const { activeElement, body } = region.ownerDocument;
    if (was === undefined || activeElement !== body || rows.some((row) => row.id === was.id)) {
      return;
    }

    held.current = undefined;
    const drawn = [...region.querySelectorAll('tbody tr[data-ov-index]')];
    const next =
      drawn.find((row) => Number(row.getAttribute('data-ov-index')) >= was.index) ?? drawn.at(-1);
    controlsOf(next ?? null)[Math.max(0, was.control)]?.focus({ preventScroll: true });
  }, [rows, regionRef]);
}
