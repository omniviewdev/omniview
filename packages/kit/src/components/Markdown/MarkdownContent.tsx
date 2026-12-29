import {
  useCallback,
  useEffect,
  useEffectEvent,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type FocusEvent,
  type ReactNode,
} from 'react';
import { MarkdownDocument, type Group, type Place, type Snapshot } from './engine/document';
import type { MarkdownProps } from './Markdown';
import styles from './Markdown.module.css';
import { outlineSource, type MarkdownOutline } from './outline';
import { createAddresses } from './view/addresses';
import { GroupView } from './view/Blocks';
import { takesFocus } from './view/focusable';
import { scrollTarget, viewTop } from './view/scroller';
import { SettingsContext, type Settings } from './view/settings';
import { useArrival, useReading, useWindow, type Controls } from './view/useWindow';

/** Frames after which a jump stops waiting for its target to be mounted and measured. */
const PATIENCE = 40;

/** Room for the groups that are not mounted. When it comes into view without a scroll, as when something above it goes away, the window is behind. */
function Spacer({
  height,
  onSeen,
}: {
  readonly height: number;
  readonly onSeen?: (() => void) | undefined;
}) {
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (
      box.current === null ||
      onSeen === undefined ||
      typeof IntersectionObserver === 'undefined'
    ) {
      return undefined;
    }

    const observer = new IntersectionObserver((entries) => {
      if (entries.some(({ isIntersecting }) => isIntersecting)) {
        onSeen();
      }
    });
    observer.observe(box.current);
    return () => {
      observer.disconnect();
    };
  }, [onSeen]);
  return (
    <div
      ref={box}
      className={styles.spacer}
      data-ov-part="spacer"
      aria-hidden="true"
      style={{ '--_height': `${height}px` }}
    />
  );
}

/** Opens what an element is closed in. */
function uncover(element: Element) {
  for (
    let details = element.parentElement?.closest<HTMLDetailsElement>('details:not([open])');
    details;
    details = details.parentElement?.closest<HTMLDetailsElement>('details:not([open])')
  ) {
    details.open = true;
  }
}

const groupOf = ({ groups }: Snapshot, block: number) =>
  Math.max(
    groups.findLastIndex(({ id }) => id <= block),
    0,
  );

type Jump = {
  readonly id: string;
  readonly group: number;
  readonly focus: boolean;
  readonly block: ScrollLogicalPosition;
};

/** Scrolls to an element that may not be mounted yet. The answer stops it. */
function jumpTo(root: HTMLElement, controls: Controls, windowed: boolean, jump: Jump): () => void {
  const page = root.ownerDocument;
  let focused = false;
  const reach = (): Element | null => {
    const element = page.getElementById(jump.id);
    if (element === null) {
      return null;
    }

    uncover(element);
    if (jump.focus && !focused) {
      focused = true;
      if (element instanceof HTMLElement && element.tabIndex < 0) {
        element.tabIndex = -1;
      }

      element.focus({ preventScroll: true });
    }

    element.scrollIntoView({ block: jump.block });
    return element;
  };

  const element = reach();
  const scroller = controls.scroller();
  if (scroller === null || (!windowed && element !== null)) {
    return () => undefined;
  }

  if (element === null && windowed) {
    scroller.scrollTop +=
      controls.startOf(jump.group) - (viewTop(scroller) - root.getBoundingClientRect().top);
  }

  // What is mounted on the way is measured, which moves the target: it is followed until it stands still.
  let frames = 0;
  let still = 0;
  let last = scroller.scrollTop;
  let frame = 0;
  const events = ['wheel', 'touchmove', 'pointerdown', 'keydown'] as const;
  const stop = () => {
    cancelAnimationFrame(frame);
    for (const event of events) {
      page.removeEventListener(event, stop, true);
    }
  };

  const step = () => {
    frames += 1;
    const found = reach();
    still = found !== null && scroller.scrollTop === last ? still + 1 : 0;
    last = scroller.scrollTop;
    if (still >= 3 || frames >= PATIENCE) {
      stop();
    } else {
      frame = requestAnimationFrame(step);
    }
  };

  // The person takes over.
  for (const event of events) {
    page.addEventListener(event, stop, { capture: true, passive: true });
  }

  frame = requestAnimationFrame(step);
  return stop;
}

/** The heading whose text stands at the top of the view: the last one that has passed it. */
function headingInView(
  root: HTMLElement,
  scroller: Element,
  outline: MarkdownOutline,
  prefix: string,
): string | undefined {
  const mounted = [...root.querySelectorAll(`[id^="${prefix}h-"]`)];
  const nameOf = (heading: Element | undefined) => heading?.id.slice(prefix.length + 2);
  // `auto` is no number. The pixel is for positions between two pixels.
  const padding = Number.parseFloat(getComputedStyle(scroller).scrollPaddingTop) || 0;
  const top = viewTop(scroller) + padding + 1;
  const isAtEnd =
    scroller.scrollTop > 0 &&
    scroller.scrollTop + scroller.clientHeight >= scroller.scrollHeight - 1;
  // The last sections can be too short to ever reach the top.
  const line = isAtEnd ? viewTop(scroller) + scroller.clientHeight : top;
  const passed = mounted.findLast((heading) => heading.getBoundingClientRect().top <= line);
  if (passed !== undefined) {
    return nameOf(passed);
  }

  const first = nameOf(mounted[0]);
  const headings = outline.headings();
  const next = headings.findIndex(({ id }) => id === first);
  return next > 0 ? headings[next - 1]?.id : undefined;
}

function useOutline(
  outline: MarkdownOutline | undefined,
  snapshot: Snapshot,
  root: { readonly current: HTMLElement | null },
  controls: Controls,
  prefix: string,
  scrollTo: (id: string) => void,
) {
  const go = useEffectEvent(scrollTo);
  useLayoutEffect(
    () =>
      outlineSource(outline)?.attach((id) => {
        go(id);
      }),
    [outline],
  );
  useLayoutEffect(() => {
    outlineSource(outline)?.publish(snapshot.headings);
  }, [outline, snapshot.headings]);
  useEffect(() => {
    const source = outlineSource(outline);
    const scroller = controls.scroller();
    if (outline === undefined || source === undefined || scroller === null) {
      return undefined;
    }

    let frame = 0;
    const look = () => {
      frame = 0;
      if (root.current !== null) {
        source.follow(headingInView(root.current, scroller, outline, prefix));
      }
    };

    const scrolled = () => {
      frame ||= requestAnimationFrame(look);
    };

    const target = scrollTarget(scroller);
    scrolled();
    target.addEventListener('scroll', scrolled, { passive: true });
    return () => {
      cancelAnimationFrame(frame);
      target.removeEventListener('scroll', scrolled);
    };
  }, [outline, controls, root, prefix, snapshot.headings]);
}

type ContentProps = Omit<MarkdownProps, 'label'>;

export default function MarkdownContent({
  source,
  streaming = false,
  onOpenLink,
  baseUrl,
  resolveLink,
  resolveImage,
  renderers,
  fences,
  outline,
}: ContentProps) {
  const prefix = `ov-md-${useId()}-`;
  const root = useRef<HTMLDivElement>(null);
  const [document] = useState(() => new MarkdownDocument());
  const [opened] = useState(() => new Map<string, boolean>());
  const snapshot = useReading(document, source, streaming);
  const { groups } = snapshot;
  const addresses = useMemo(
    () => createAddresses({ baseUrl, resolveLink, resolveImage }),
    [baseUrl, resolveLink, resolveImage],
  );
  const groupTakesFocus = useCallback(
    (group: Group) => takesFocus(group, document, addresses),
    [document, addresses],
  );
  const { mounted, isFull } = useArrival(root, snapshot);
  const { controls, enabled, items, totalSize, measure } = useWindow(
    root,
    snapshot,
    isFull,
    groupTakesFocus,
    document.definitions,
  );
  const jump = useRef<() => void>(undefined);
  const latest = useRef({ snapshot, enabled, onOpenLink });
  useLayoutEffect(() => {
    latest.current = { snapshot, enabled, onOpenLink };
  });
  useLayoutEffect(() => {
    document.publish();
  }, [document, snapshot]);
  useEffect(
    () => () => {
      jump.current?.();
    },
    [],
  );

  const [go] = useState(() => (place: Place, focus: boolean, block: ScrollLogicalPosition) => {
    if (root.current !== null) {
      jump.current?.();
      jump.current = jumpTo(root.current, controls, latest.current.enabled, {
        id: prefix + place.key,
        group: groupOf(latest.current.snapshot, place.block),
        focus,
        block,
      });
    }
  });
  const [follow] = useState(() => (place: Place) => {
    // A note stands among others; a heading begins what is read next.
    go(place, true, /^(?:note|ref)-/.test(place.key) ? 'nearest' : 'start');
  });
  const [callOpenLink] = useState(() => (url: string) => {
    latest.current.onOpenLink?.(url);
  });
  useOutline(outline, snapshot, root, controls, prefix, (id) => {
    const place = document.placeOf(id);
    if (place !== undefined) {
      go(place, false, 'start');
    }
  });

  const openLink = onOpenLink === undefined ? undefined : callOpenLink;
  const settings: Settings = {
    document,
    prefix,
    openLink,
    addresses,
    renderers,
    fences,
    follow,
    opened,
  };
  const hold = (event: FocusEvent) => {
    const group = event.target.closest<HTMLElement>('[data-index]');
    controls.hold(Number(group?.dataset.index ?? -1));
  };

  const shown: ReactNode[] = [];
  if (enabled) {
    let end = 0;
    for (const { index, start, end: next, key } of items) {
      const group = groups[index];
      if (group !== undefined) {
        if (start > end) {
          shown.push(
            <Spacer key={`before ${String(key)}`} height={start - end} onSeen={controls.look} />,
          );
        }

        shown.push(<GroupView key={group.id} group={group} index={index} measure={measure} />);
        end = next;
      }
    }

    if (totalSize > end) {
      shown.push(<Spacer key="after" height={totalSize - end} onSeen={controls.look} />);
    }
  } else {
    let rest = 0;
    for (const [index, group] of groups.entries()) {
      if (index < mounted) {
        shown.push(<GroupView key={group.id} group={group} index={index} measure={undefined} />);
      } else {
        rest += group.height;
      }
    }

    if (rest > 0) {
      shown.push(<Spacer key="after" height={rest} />);
    }
  }

  return (
    <SettingsContext value={settings}>
      <div
        ref={root}
        className={styles.document}
        data-ov-windowed={enabled ? '' : undefined}
        style={{ '--_height': enabled ? `${totalSize}px` : undefined }}
        onFocus={hold}
        onBlur={() => {
          controls.hold(-1);
        }}
      >
        {shown}
      </div>
    </SettingsContext>
  );
}
