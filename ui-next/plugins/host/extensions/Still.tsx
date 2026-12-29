import {
  useCallback,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from 'react';
import type { ExtensionAuthority } from './extensionAuthority';
import styles from './Still.module.css';

// Nothing flickers while a plugin is updated. What a place of its drew stands there as a picture, which does nothing, from the moment the build that drew it is taken from the window until the next one has drawn the place, or the plugin is known to have nothing there.
// What is mounted in the place goes and comes under the picture as it always does. A plugin that crashed is not pictured: its place says that it is starting again.

/** How long a plugin that is back may take to draw its place before the place is shown as it is. */
const DRAWN_WITHIN_MS = 2_000;

type Picture = {
  readonly of: string;
  readonly plugin: string;
  readonly nodes: readonly Element[];
  readonly scrolled: ReadonlyArray<readonly [element: Element, left: number, top: number]>;
};

/** A place is drawn once something stands in it and nothing of that says it is still on its way. A view that says it is unavailable is drawn, and is no picture to keep. */
const drawn = (place: Element) =>
  place.childElementCount > 0 && place.querySelector('[aria-busy="true"]') === null;

/** What a copy must not say or do again: a secret that was revealed is covered, and nothing in it loads or plays. */
function quieted(copy: Element): void {
  for (const value of copy.querySelectorAll('[data-ov-sensitive] [data-ov-part="value"]')) {
    value.textContent = '••••••••';
  }

  for (const field of copy.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>(
    '[data-ov-part="secret"] :is(input, textarea), input[type="password"]',
  )) {
    field.value = '';
    field.removeAttribute('value');
    field.textContent = '';
  }

  for (const embedded of copy.querySelectorAll('iframe, video, audio, embed, object, source')) {
    for (const name of ['src', 'srcdoc', 'data', 'autoplay']) {
      embedded.removeAttribute(name);
    }
  }
}

/** What stands in `place` now, as elements of nobody's: what is scrolled stays scrolled, and a canvas keeps what is on it. */
function pictured(of: string, plugin: string, place: Element): Picture {
  const scrolled: Array<readonly [Element, number, number]> = [];
  const nodes = [...place.children].map((child) => {
    const made = child.cloneNode(true) as Element;
    const from = [child, ...child.querySelectorAll('*')];
    const to = [made, ...made.querySelectorAll('*')];
    from.forEach((element, at) => {
      if (element.scrollLeft !== 0 || element.scrollTop !== 0) {
        scrolled.push([to[at], element.scrollLeft, element.scrollTop]);
      }

      if (element instanceof HTMLCanvasElement && element.width > 0 && element.height > 0) {
        (to[at] as HTMLCanvasElement).getContext('2d')?.drawImage(element, 0, 0);
      }

      // A copy of a choice says what the markup chose, and not what the person did.
      if (element instanceof HTMLSelectElement) {
        (to[at] as HTMLSelectElement).selectedIndex = element.selectedIndex;
      }

      // What names an element of the live page stays its alone: an id, and the name that keeps one radio of a group checked. A drawing names its own parts by ids.
      if (!(element instanceof SVGElement)) {
        to[at].removeAttribute('id');
        to[at].removeAttribute('name');
      }
    });
    quieted(made);
    return made;
  });
  // What is around the place too: whatever measures the window between the build that goes and its picture finds the page short, and its scroll is cut.
  for (let at = place.parentElement; at; at = at.parentElement) {
    if (at.scrollLeft !== 0 || at.scrollTop !== 0) {
      scrolled.push([at, at.scrollLeft, at.scrollTop]);
    }
  }

  return { of, plugin, nodes, scrolled };
}

/** Puts a picture in its place, scrolled as what it is of was. */
function shown(place: Element, { nodes, scrolled }: Picture): void {
  place.replaceChildren(...nodes);
  for (const [element, left, top] of scrolled) {
    element.scrollLeft = left;
    element.scrollTop = top;
  }

  // What the copy holds has come in already.
  nodes.forEach(cameIn);
}

/** What is drawn anew of what was seen before does not come in again: its animations are at their end, and not taken away, which would undo what they left. One without an end goes on, and so does one that scrolling drives, which an end would pin. */
export function cameIn(node: Element): void {
  for (const animation of node.getAnimations({ subtree: true })) {
    const byTime = !animation.timeline || animation.timeline === node.ownerDocument.timeline;
    if (byTime && animation.effect?.getComputedTiming().endTime !== Infinity) {
      animation.finish();
    }
  }
}

/** The place of a plugin's content on a page: `plugin` is whose it is now, nothing where it is nobody's. `shows` names what is in a place that one thing after another passes through: the picture of one is not shown for the next. */
export function Still({
  authority,
  plugin,
  shows = plugin,
  children,
}: {
  readonly authority: ExtensionAuthority | undefined;
  readonly plugin: string | undefined;
  readonly shows?: string | undefined;
  readonly children: ReactNode;
}) {
  const live = useRef<HTMLDivElement>(null);
  const [picture, setPicture] = useState<Picture>();
  const resting = picture !== undefined && picture.of === shows;
  const taken = useRef(false);
  // After every draw: a picture that was taken and dropped before it was drawn leaves the place free to be taken again.
  useLayoutEffect(() => {
    taken.current = resting;
  });
  // Filled as its element is made, which is before anything under it is heard of: a view that moves the focus then finds the page as high as it was, and no scroll is cut.
  const fill = useCallback(
    (element: HTMLDivElement | null) => {
      if (element && picture) {
        shown(element, picture);
      }
    },
    [picture],
  );
  // Told before anything of the build is taken away, while it is all still drawn.
  useLayoutEffect(
    () =>
      plugin === undefined
        ? undefined
        : authority?.subscribeLeaving((id) => {
            if (
              id === plugin &&
              !taken.current &&
              live.current &&
              drawn(live.current) &&
              live.current.querySelector('[data-unavailable]') === null
            ) {
              const next = pictured(shows ?? id, id, live.current);
              taken.current = true;
              setPicture(next);
            }
          }),
    [authority, plugin, shows],
  );
  const subscribe = useCallback(
    (notify: () => void) => authority?.subscribeCatalogue(notify) ?? (() => undefined),
    [authority],
  );
  // Nothing where the plugin is one the host starts again after it stopped by itself: that is said after it went.
  const standing = useSyncExternalStore(subscribe, () =>
    resting && authority && !authority.restarting(picture.plugin)
      ? authority.standing(picture.plugin)
      : undefined,
  );
  // Off, not started, crashed or gone: there is nothing to wait for. Nor is a picture kept for a place that has passed to another.
  if (picture && standing !== 'starting' && standing !== 'ready') {
    setPicture(undefined);
  }

  useLayoutEffect(() => {
    const place = live.current;
    if (standing !== 'ready' || !place) {
      return undefined;
    }

    const look = () => {
      if (drawn(place)) {
        setPicture(undefined);
      }
    };

    const observer = new MutationObserver(look);
    observer.observe(place, {
      subtree: true,
      childList: true,
      attributes: true,
      attributeFilter: ['aria-busy'],
    });
    // Not in this turn: a view that mounts says it has none until it has asked for itself.
    queueMicrotask(look);
    // One that drops the place in its new build, or never stops saying that it is busy, is shown as it is.
    const limit = setTimeout(setPicture, DRAWN_WITHIN_MS, undefined);
    return () => {
      observer.disconnect();
      clearTimeout(limit);
    };
  }, [picture, standing]);
  return (
    <div className={resting ? styles.resting : styles.through}>
      {/* Before what is live: an element before another is made and heard of first. */}
      {resting ? (
        <div ref={fill} className={styles.picture} data-still="" inert aria-hidden="true" />
      ) : null}
      <div key="live" ref={live} className={resting ? styles.under : styles.through}>
        {children}
      </div>
    </div>
  );
}
