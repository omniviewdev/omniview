// The page's half of the two-finger swipe that goes back and forward. The web view tells a page how far a wheel turned and not when fingers touch the trackpad, leave it, or what is only momentum, so the app's window
// watches the gesture (`backend/window/swipe_darwin.m`) and says each step here. The page decides at the first one what the gesture is, for all of it: a scroll where something under the pointer can still go that way, else a swipe.

/** The step of a gesture, as the app's window sends it: where the pointer is in the page (0 to 1 each way), and how far the content was pushed to the right since the fingers touched, in pixels. */
export const SWIPE_EVENT = 'omniview:swipe';
type Step = {
  readonly phase: 'begin' | 'move' | 'end' | 'cancel';
  readonly x: number;
  readonly y: number;
  readonly dx: number;
};

export type SwipeDirection = 'back' | 'forward';
/** What is drawn of a swipe: how far it is, 1 when letting go goes there. */
export type SwipeShown = { readonly direction: SwipeDirection; readonly progress: number };

/** How far the fingers go, in pixels, before letting go goes there. */
export const SWIPE_DISTANCE = 120;
/** A scroll this long before the window's first word belongs to the same gesture: the web view scrolls while that word is on its way. */
const JUST_NOW = 200;

const OPEN = 'dialog[open], [aria-modal="true"], [role="menu"]';
const AWAY = '[hidden], [inert]';

/** Whether something is open over the window that keeps it from the person: a dialog, the palette or a menu. */
export const isCovered = (doc: Document): boolean =>
  [...doc.querySelectorAll(OPEN)].some((layer) => layer.closest(AWAY) === null);

/** Whether `element`, or something that holds it, can still scroll its content to the right (`back`) or to the left. */
function scrolls(element: Element | null, direction: SwipeDirection): boolean {
  let at = element;
  while (at !== null) {
    const room = at.scrollWidth - at.clientWidth;
    if (room > 1) {
      const { overflowX, direction: runs } = getComputedStyle(at);
      if (overflowX === 'auto' || overflowX === 'scroll') {
        const left = runs === 'rtl' ? at.scrollLeft + room : at.scrollLeft;
        if (direction === 'back' ? left >= 1 : left <= room - 1) {
          return true;
        }
      }
    }

    const root = at.getRootNode();
    at = at.parentElement ?? (root instanceof ShadowRoot ? root.host : null);
  }

  return false;
}

type SwipeHost = {
  /** What is on screen: a swipe that ends somewhere else than it began goes nowhere. */
  readonly place: () => unknown;
  readonly can: (direction: SwipeDirection) => boolean;
  readonly go: (direction: SwipeDirection) => void;
  readonly show: (shown: SwipeShown | undefined) => void;
};

/** Listens for swipes of the window until the answer is called. */
export function attachSwipe(scope: Window, { place, can, go, show }: SwipeHost): () => void {
  const doc = scope.document;
  let swipe:
    | { readonly direction: SwipeDirection; readonly place: unknown; readonly since: number }
    | undefined;
  const lefts = new WeakMap<EventTarget, number>();
  let scrolled = -Infinity;
  let wheel: WheelEvent | undefined;
  let wheeled = -Infinity;

  const onScroll = ({ target }: Event) => {
    if (target instanceof Element) {
      if (target.scrollLeft !== (lefts.get(target) ?? 0)) {
        scrolled = performance.now();
      }

      lefts.set(target, target.scrollLeft);
    }
  };

  // Read later: a part that moves its content itself says so on the event, after this.
  const onWheel = (event: WheelEvent) => {
    wheel = event;
    wheeled = performance.now();
  };

  const drop = () => {
    if (swipe !== undefined) {
      swipe = undefined;
      show(undefined);
    }
  };

  const onStep = (event: Event) => {
    const { phase, x, y, dx } = (event as CustomEvent<Step>).detail;
    if (phase === 'begin') {
      drop();
      const direction = dx > 0 ? 'back' : 'forward';
      const since = performance.now() - JUST_NOW;
      const under = doc.elementFromPoint(x * scope.innerWidth, y * scope.innerHeight);
      if (can(direction) && !scrolls(under, direction)) {
        swipe = { direction, place: place(), since };
      }
    }

    if (swipe === undefined) {
      return;
    }

    const taken =
      scrolled >= swipe.since || (wheeled >= swipe.since && wheel?.defaultPrevented === true);
    if (phase === 'cancel' || taken || swipe.place !== place() || isCovered(doc)) {
      drop();
      return;
    }

    const { direction } = swipe;
    const far = (direction === 'back' ? dx : -dx) / SWIPE_DISTANCE;
    if (phase === 'end') {
      drop();
      if (far >= 1) {
        go(direction);
      }
    } else {
      show({ direction, progress: Math.min(1, Math.max(0, far)) });
    }
  };

  scope.addEventListener(SWIPE_EVENT, onStep);
  scope.addEventListener('scroll', onScroll, { capture: true, passive: true });
  scope.addEventListener('wheel', onWheel, { capture: true, passive: true });
  return () => {
    scope.removeEventListener(SWIPE_EVENT, onStep);
    scope.removeEventListener('scroll', onScroll, { capture: true });
    scope.removeEventListener('wheel', onWheel, { capture: true });
    drop();
  };
}
