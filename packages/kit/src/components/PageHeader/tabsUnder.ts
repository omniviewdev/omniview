import { useEffect, useLayoutEffect } from 'react';
import { watchSizes } from '../../shared/useMeasure';
import { leastWidth } from '../Tabs/folded';

/** On a line whose tabs stand under it. */
const UNDER = 'data-ov-tabs-under';

const px = (value: string): number => Number.parseFloat(value) || 0;
const widthOf = (element: Element): number => element.getBoundingClientRect().width;
const tabsOf = (line: Element) =>
  line.querySelector<HTMLElement>(':scope > [data-ov-part="view-frame-tabs"]');
const seatOf = (line: Element, name: string) =>
  line.querySelector<HTMLElement>(`:scope > [data-ov-line-seat="${name}"]`);

/** What stands in the line of `work` before it, and what its own place is: with their sizes the room changes that it can lie over. */
export function besideWork(work: Element): readonly Element[] {
  const line = lineAround(work);
  const place = work.parentElement;
  return [
    line,
    line?.querySelector('h1'),
    line === null ? null : tabsOf(line)?.firstElementChild,
    place,
  ].filter((element) => element != null);
}

/** How much room there is, in px, from the end of the place of `work` back to what it may not cover: the name, the tabs, and what stands before it among the commands. The facts it may. */
export function roomOver(work: Element | null): number {
  const line = work === null ? null : lineAround(work);
  const place = work?.parentElement;
  if (line === null || place == null) {
    return 0;
  }

  const before: Element[] = [];
  for (let one: Element | null = place; one !== null && one.parentElement !== line;) {
    for (
      let other = one.previousElementSibling;
      other !== null;
      other = other.previousElementSibling
    ) {
      // A mark that is not there now has its room, and nothing in it.
      if (other.childNodes.length > 0) {
        before.push(other);
      }
    }

    one = one.parentElement;
  }

  const stays = [
    line.querySelector('h1 > *'),
    line.hasAttribute(UNDER) ? undefined : tabsOf(line)?.firstElementChild,
    ...before,
  ].filter((element) => element != null);
  const from = Math.max(
    line.getBoundingClientRect().left,
    ...stays.map((element) => element.getBoundingClientRect().right),
  );
  return Math.max(
    0,
    Math.floor(place.getBoundingClientRect().right - from - px(getComputedStyle(line).columnGap)),
  );
}

/** The least that the name in a line gives way to: all of it, or as many letters as the stylesheet keeps. Undefined for one that is read and not drawn. */
function leastOfName(name: Element): number | undefined {
  if (getComputedStyle(name).position === 'absolute') {
    return undefined;
  }

  const whole = name.querySelector(':scope > * > *')?.scrollWidth ?? 0;
  return Math.min(whole, px(getComputedStyle(name, '::before').maxWidth) || whole);
}

/** The least of the tabs, whichever is selected, so that a press on one moves nothing: the widest, and the button of the others. */
function leastOfTabs(tabs: Element): number {
  const widths = [...tabs.querySelectorAll('[role="tab"]')].map(widthOf);
  const list = tabs.querySelector('[role="tablist"]');
  return leastWidth(
    widths,
    list === null ? 0 : px(getComputedStyle(list).columnGap),
    widths.indexOf(Math.max(...widths)),
  );
}

/**
 * Puts the tabs under the line where it has no room for the least of its parts: the way back, the state, the name, the folded tabs and the commands. None of what is read hangs on where the tabs are, so the answer cannot change itself.
 */
function placeTabs(line: HTMLElement): void {
  const tabs = tabsOf(line);
  const start = seatOf(line, 'start')?.firstElementChild;
  const end = seatOf(line, 'end');
  if (tabs === null || start == null || end === null) {
    line.removeAttribute(UNDER);
    return;
  }

  const parts = [
    ...[...start.children].map((part) =>
      part.tagName === 'H1' ? leastOfName(part) : widthOf(part),
    ),
    leastOfTabs(tabs),
    // The place of the facts is empty at its least, and has its gap.
    ...(seatOf(line, 'facts')?.getClientRects().length ? [0] : []),
    ...(end.getClientRects().length === 0 ? [] : [widthOf(end)]),
  ].filter((width) => width !== undefined);
  const style = getComputedStyle(line);
  const need =
    parts.reduce((sum, width) => sum + width, 0) + px(style.columnGap) * (parts.length - 1);
  const room = widthOf(line) - px(style.paddingInlineStart) - px(style.paddingInlineEnd);
  // Half a px is no overflow: the widths of text are rounded.
  line.toggleAttribute(UNDER, room > 0 && need > room + 0.5);
}

const lineAround = (seat: Element | undefined): HTMLElement | null =>
  seat?.closest<HTMLElement>('[data-ov-part="page-line"]') ?? null;

/** Puts the tabs of the line around `seat` where they have room, before every paint in which the caller is drawn: a header, whose parts are what they stand beside. */
export function useTabsPlaced(seat: Element | undefined): void {
  useLayoutEffect(() => {
    const line = lineAround(seat);
    if (line !== null) {
      placeTabs(line);
    }
  });
}

/** The same for the frame that has the tabs, and whenever the line or a part of it has another size. */
export function useTabsUnder(seat: Element | undefined): void {
  useTabsPlaced(seat);
  useEffect(() => {
    const line = lineAround(seat);
    if (line === null) {
      return undefined;
    }

    const parts = [seatOf(line, 'end'), tabsOf(line)?.firstElementChild, line.querySelector('h1')];
    return watchSizes([line, ...parts.filter((part) => part != null)], () => {
      placeTabs(line);
    });
  });
}
