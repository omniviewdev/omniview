import { useEffect, useState } from 'react';
import { VIEW_NODE_PREFIX } from '../pages/sidebarMount';
import type { Box } from './slotBadges';

// The places on screen that the slot overlay numbers (EX5b): the elements a page marked as a place and where they are. A site where a plugin may extend the window carries `data-extension-slot="<owner>/<point>"` on an element it already has (more than one point, a space between;
// a bare plugin ID for a menu whose point the page chooses when the menu opens), set whether or not the overlay is on. The sidebar's group is found by its node ID, which says its point. Nothing here runs unless the overlay is on: the hook is the layer's, and the layer is mounted only then.

export type Marker = {
  readonly element: Element;
  readonly points: readonly string[];
  /** The part of the element that is on screen: what its ancestors that clip leave of it, in the window. */
  readonly home: Box;
  /** The part of the pane the element is in (the sidebar, the page, the panel) that is on screen. */
  readonly pane: Box;
};

const SLOT = 'data-extension-slot';
/** A group of the sidebar: `~view/<owner>/<point>`. Its leaves have longer IDs. */
const GROUP = new RegExp(`^${VIEW_NODE_PREFIX}([^/]+/[^/]+)$`);
export const PLACES = `[${SLOT}], [role="treeitem"][data-id^="${VIEW_NODE_PREFIX}"]`;
const PANE = '[data-shell-region]';
/** Where a place can come and go: the window's three panes. What the layer watches for changes is only these. */
const ROOTS =
  '[data-shell-region="sidebar"], [data-shell-region="island"], [data-shell-region="panel"]';

const pointsOf = (element: Element): readonly string[] => {
  const marked = element.getAttribute(SLOT);
  return marked === null
    ? (GROUP.exec(element.getAttribute('data-id') ?? '')?.slice(1) ?? [])
    : marked.split(' ').filter((point) => point !== '');
};

const boxOf = (rect: DOMRect): Box => ({
  x: Math.round(rect.left),
  y: Math.round(rect.top),
  width: Math.round(rect.width),
  height: Math.round(rect.height),
});

function meet(a: Box, b: Box): Box | undefined {
  const [x, y] = [Math.max(a.x, b.x), Math.max(a.y, b.y)];
  const [right, bottom] = [
    Math.min(a.x + a.width, b.x + b.width),
    Math.min(a.y + a.height, b.y + b.height),
  ];
  return right > x && bottom > y ? { x, y, width: right - x, height: bottom - y } : undefined;
}

/** What is on screen that a page marked as a place: the elements that are drawn (not in a hidden page), clipped by the ancestors that clip, and in the window. */
export function readMarkers(): readonly Marker[] {
  const window: Box = { x: 0, y: 0, width: globalThis.innerWidth, height: globalThis.innerHeight };
  const clips = new Map<Element, Box | null>();
  const clipOf = (element: Element): Box | null => {
    let clip = clips.get(element);
    if (clip === undefined) {
      const style = getComputedStyle(element);
      clip =
        style.overflowX === 'visible' && style.overflowY === 'visible'
          ? null
          : boxOf(element.getBoundingClientRect());
      clips.set(element, clip);
    }

    return clip;
  };

  const found: Marker[] = [];
  for (const element of document.querySelectorAll(PLACES)) {
    if (element.getClientRects().length === 0) {
      continue;
    }

    let home: Box | undefined = boxOf(element.getBoundingClientRect());
    for (
      let parent = element.parentElement;
      parent !== null && home !== undefined;
      parent = parent.parentElement
    ) {
      const clip = clipOf(parent);
      home = clip === null ? home : meet(home, clip);
    }

    home = home && meet(home, window);
    const points = pointsOf(element);
    if (home !== undefined && points.length > 0) {
      const region = element.closest(PANE);
      found.push({
        element,
        points,
        home,
        pane:
          (region === null ? undefined : meet(boxOf(region.getBoundingClientRect()), window)) ??
          window,
      });
    }
  }

  return found;
}

const sameBox = (a: Box, b: Box): boolean =>
  a.x === b.x && a.y === b.y && a.width === b.width && a.height === b.height;

const sameMarkers = (a: readonly Marker[], b: readonly Marker[]): boolean =>
  a.length === b.length &&
  a.every((marker, i) => {
    const other = b[i];
    return (
      marker.element === other?.element &&
      sameBox(marker.home, other.home) &&
      sameBox(marker.pane, other.pane) &&
      marker.points.join(' ') === other.points.join(' ')
    );
  });

const touches = (node: Node): boolean =>
  node instanceof Element && (node.matches(PLACES) || node.querySelector(PLACES) !== null);

/** The attributes by which an element is shown or hidden, a place's own or an ordinary ancestor's (a page's tab, a section that collapses). */
const SHOWN = ['hidden', 'style', 'class'];

/** Whether a change of the page can move a place: one that comes or goes, a mark that changes, a place, a page or a pane that is hidden or shown, and an element that holds a place and is hidden or shown. A table's rows and a terminal's lines come and go all the time and are none of these. */
function moves(record: MutationRecord): boolean {
  if (record.type === 'childList') {
    return [...record.addedNodes, ...record.removedNodes].some(touches);
  }

  const { target, attributeName } = record;
  return (
    attributeName === SLOT ||
    attributeName === 'data-id' ||
    (target instanceof Element &&
      (target.matches(`${PLACES}, [data-page-slot], ${PANE}`) ||
        (attributeName !== null &&
          SHOWN.includes(attributeName) &&
          target.querySelector(PLACES) !== null)))
  );
}

/**
 * The marked places on screen, kept true while the window changes: they come and go and are hidden (the page's three panes are watched, for the changes above and for nothing else), move and change size (a resize of the window, a scroll anywhere, an observer of each place), and one
 * measure a frame is enough for all of them. It listens to nothing while the overlay is off: this is only called by the layer, which is mounted only while it is on.
 */
export function useMarkers(): readonly Marker[] {
  const [markers, setMarkers] = useState<readonly Marker[]>([]);
  useEffect(() => {
    let frame = 0;
    const observed = new Set<Element>();
    const resizes = new ResizeObserver(() => {
      schedule();
    });
    const measure = (): void => {
      frame = 0;
      const next = readMarkers();
      const present = new Set(next.map((marker) => marker.element));
      for (const element of observed) {
        if (!present.has(element)) {
          resizes.unobserve(element);
          observed.delete(element);
        }
      }

      for (const element of present) {
        if (!observed.has(element)) {
          resizes.observe(element);
          observed.add(element);
        }
      }

      setMarkers((before) => (sameMarkers(before, next) ? before : next));
    };

    function schedule(): void {
      if (frame === 0) {
        frame = requestAnimationFrame(measure);
      }
    }

    const mutations = new MutationObserver((records) => {
      if (records.some(moves)) {
        schedule();
      }
    });
    const roots = [...document.querySelectorAll(ROOTS)];
    for (const root of roots.length > 0 ? roots : [document.body]) {
      mutations.observe(root, {
        subtree: true,
        childList: true,
        attributes: true,
        attributeFilter: [SLOT, 'data-id', ...SHOWN],
      });
    }

    window.addEventListener('resize', schedule);
    document.addEventListener('scroll', schedule, true);
    measure();
    return () => {
      cancelAnimationFrame(frame);
      mutations.disconnect();
      resizes.disconnect();
      window.removeEventListener('resize', schedule);
      document.removeEventListener('scroll', schedule, true);
    };
  }, []);
  return markers;
}
