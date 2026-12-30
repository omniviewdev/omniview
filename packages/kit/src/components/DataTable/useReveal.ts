// Brings a row into view from outside the table (`DataTableHandle.reveal`).
import { useImperativeHandle, useLayoutEffect, useRef, type Ref, type RefObject } from 'react';
import type { DataTableHandle } from './types';
import type { NestKeys } from './useNestView';
import { bringIntoView, controlsOf, rowAt } from './useRowArrows';

/** Whether the box of `element` is inside the view of everything that clips it, to the pixel. */
function isInView(element: Element, region: Element): boolean {
  const view = element.ownerDocument.defaultView!;
  const { top, bottom } = element.getBoundingClientRect();
  if (region.clientHeight === 0 || top < -1 || bottom > view.innerHeight + 1) {
    return false;
  }

  for (let box: Element | null = region; box !== null; box = box.parentElement) {
    // The document's own box scrolls with the page: the window is its view.
    if (
      box !== box.ownerDocument.documentElement &&
      box !== box.ownerDocument.body &&
      view.getComputedStyle(box).overflowY !== 'visible'
    ) {
      const clip = box.getBoundingClientRect();
      if (top < clip.top - 1 || bottom > clip.bottom + 1) {
        return false;
      }
    }
  }

  return true;
}

export function useReveal(
  handle: Ref<DataTableHandle> | undefined,
  regionRef: RefObject<HTMLElement | null>,
  probeRef: RefObject<HTMLElement | null>,
  rows: ReadonlyArray<{ readonly id: string }>,
  rowHeight: number,
  nest: RefObject<NestKeys | undefined>,
): void {
  // The row of a flat table that takes the focus once the window has followed the scroll. A nested table keeps this itself.
  const wanted = useRef<string | undefined>(undefined);
  const settle = (index: number) => {
    const row = rowAt(regionRef.current!, index);
    if (row !== null) {
      wanted.current = undefined;
      controlsOf(row)[0]?.focus({ preventScroll: true });
    }
  };

  useLayoutEffect(() => {
    if (wanted.current === undefined) {
      return;
    }

    const index = rows.findIndex((row) => row.id === wanted.current);
    if (index < 0) {
      wanted.current = undefined;
    } else {
      settle(index);
    }
  });

  /** Scrolls the table to the place of a row, and what holds the table; answers whether the place is in view. */
  const show = (index: number): boolean => {
    const region = regionRef.current!;
    const left = region.scrollLeft;
    bringIntoView(region, index, rowHeight);
    // The row may not be mounted: the probe, which is as tall as one, stands in its place for the while.
    const probe = probeRef.current!;
    const head = region.querySelector('thead')?.getBoundingClientRect().height ?? 0;
    probe.style.insetBlockStart = `${head + index * rowHeight}px`;
    probe.style.insetInlineStart = `${Math.abs(left)}px`;
    probe.style.scrollMarginBlockStart = `${head}px`;
    probe.scrollIntoView?.({ block: 'nearest', inline: 'nearest', behavior: 'instant' });
    // The table only moves up and down for a row: what a browser does to keep the probe clear of the pinned columns is taken back.
    region.scrollLeft = left;
    const seen = isInView(probe, region);
    probe.style.insetBlockStart = '';
    probe.style.insetInlineStart = '';
    probe.style.scrollMarginBlockStart = '';
    return seen;
  };

  useImperativeHandle(handle, () => ({
    reveal: (id, { focus = false } = {}) => {
      const index = rows.findIndex((row) => row.id === id);
      if (index < 0 || !show(index)) {
        return false;
      }

      if (focus) {
        if (nest.current === undefined) {
          wanted.current = id;
          settle(index);
        } else {
          nest.current.focusRow(index);
        }
      }

      return true;
    },
  }));
}
