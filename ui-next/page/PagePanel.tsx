import { ErrorBody } from '@omniviewdev/kit';
import { useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import type { Panel } from './panel';
import { PlacementBoundary } from './PlacementBoundary';
import styles from './PagePanel.module.css';

/**
 * A page and what stands beside it, at its end (`DetailView.panel`, `ListPageViewV1.panel`). The page's own elements are the same with a panel and without one, so that nothing of it is mounted again, or loses its scroll, when
 * the panel comes, changes or goes. `aside` stays in reach while the panel lies over the page.
 */
export function Beside({
  name,
  panel,
  aside,
  children,
}: {
  readonly name: string;
  readonly panel: Panel | undefined;
  readonly aside?: ReactNode;
  readonly children: ReactNode;
}) {
  const [covered, setCovered] = useState(false);
  // Over the page the panel is as a dialog: the page is out of reach until the panel is closed, which a press on the page asks for. One that cannot be closed blocks nothing.
  const blocked = covered && panel?.close !== undefined;
  return (
    <div className={styles.beside} data-page-panelled={panel === undefined ? undefined : ''}>
      <div className={styles.body} inert={blocked}>
        {children}
      </div>
      {blocked && panel !== undefined ? (
        <div
          className={styles.scrim}
          aria-hidden="true"
          // The focus stays in the panel, which may ask before it closes.
          onPointerDown={(event) => {
            event.preventDefault();
          }}
          data-page-scrim=""
          onClick={panel.close}
        />
      ) : null}
      {panel === undefined ? null : <Dock name={name} panel={panel} onOver={setCovered} />}
      {aside}
    </div>
  );
}

/** What a person can press without leaving the panel: the page under it, and the dialogs it opens. */
const OVER_PANEL = '[data-page-scrim], dialog, [popover]';

/** What a page holds beside itself, at its end: its own landmark, in a boundary of its own. The focus that was in it goes back to where it was when the panel came, and never to nowhere. */
function Dock({
  name,
  panel,
  onOver,
}: {
  /** What the boundary says failed, in the log. */
  readonly name: string;
  readonly panel: Panel;
  /** Whether the panel lies over the page, which is then out of reach. */
  readonly onOver: (over: boolean) => void;
}) {
  const dock = useRef<HTMLElement>(null);
  // Whether the focus is in the panel, as the last change of it said: a control that its content takes away says nothing.
  const held = useRef(false);
  useLayoutEffect(() => {
    const element = dock.current;
    if (element === null) {
      return undefined;
    }

    const keep = () => {
      if (held.current && document.activeElement === document.body) {
        element.focus({ preventScroll: true });
      }
    };

    // What the panel holds changes by its own state too: a button that goes, or turns off, takes the focus with it.
    const changes = new MutationObserver(keep);
    changes.observe(element, { childList: true, subtree: true, attributeFilter: ['disabled'] });
    return () => {
      changes.disconnect();
    };
  }, []);
  // First of the two: it holds where the focus was, before the page is put out of reach.
  useLayoutEffect(() => {
    const element = dock.current;
    const opener = document.activeElement;
    // The last place in the page that had the focus, and the one before it: a menu of the panel's stands outside it, and goes.
    let places: ReadonlyArray<Element | null> = [opener];
    // The row that is opened next, beside the open panel, is where the focus belongs after it.
    const moved = ({ target }: FocusEvent) => {
      if (
        target instanceof Element &&
        element?.contains(target) === false &&
        target.closest(OVER_PANEL) === null
      ) {
        places = [...places.filter((place) => place?.isConnected === true), target].slice(-2);
      }
    };

    // A field of the panel that asks for the focus takes it after this.
    if (element?.contains(opener) === false) {
      element.focus({ preventScroll: true });
    }

    document.addEventListener('focusin', moved);
    return () => {
      document.removeEventListener('focusin', moved);
      const back = places.findLast((place) => place?.isConnected === true);
      if (
        (held.current || element?.contains(document.activeElement) === true) &&
        back instanceof HTMLElement &&
        back !== document.body
      ) {
        // The panel is still in the document here: the focus moves after it left.
        queueMicrotask(() => {
          if (back.isConnected) {
            back.focus({ preventScroll: true });
          }
        });
      }
    };
  }, []);
  useLayoutEffect(() => {
    const element = dock.current;
    const around = element?.parentElement;
    if (element === null || around === null || around === undefined) {
      return undefined;
    }

    const measure = () => {
      const over = getComputedStyle(element).position === 'absolute';
      if (
        over &&
        !element.contains(document.activeElement) &&
        around.contains(document.activeElement)
      ) {
        // The page is about to be out of reach.
        element.focus({ preventScroll: true });
      }

      onOver(over);
    };

    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(around);
    // A press on the page beside it leaves the panel, also where the page has nothing that takes the focus.
    const left = (event: PointerEvent) => {
      if (
        event.target instanceof Element &&
        !element.contains(event.target) &&
        event.target.closest(OVER_PANEL) === null
      ) {
        held.current = false;
      }
    };

    document.addEventListener('pointerdown', left, true);
    return () => {
      observer.disconnect();
      document.removeEventListener('pointerdown', left, true);
      onOver(false);
    };
  }, [onOver]);
  return (
    <aside
      ref={dock}
      className={styles.panel}
      aria-label={panel.label}
      tabIndex={-1}
      data-page-panel=""
      onFocus={() => {
        held.current = true;
      }}
      onBlur={(event) => {
        // The focus goes to nowhere where its control is taken away, which is not a person who left.
        if (event.relatedTarget?.closest(OVER_PANEL) === null) {
          held.current = event.currentTarget.contains(event.relatedTarget);
        }
      }}
      onKeyDown={(event) => {
        // A dialog, a list and an input method that are open in the panel take their own Escape.
        const inner =
          event.target instanceof Element ? event.target.closest('dialog, [popover]') : null;
        if (
          event.key === 'Escape' &&
          event.nativeEvent.keyCode !== 229 &&
          (inner === null || !event.currentTarget.contains(inner)) &&
          !event.defaultPrevented &&
          !event.nativeEvent.isComposing &&
          panel.close !== undefined
        ) {
          event.preventDefault();
          event.stopPropagation();
          panel.close();
        }
      }}
    >
      <PlacementBoundary
        placement={name}
        resetKey={panel.content}
        fallback={() => (
          <ErrorBody
            title="The panel could not be drawn"
            message="The page and what it shows are not changed."
            {...(panel.close === undefined
              ? {}
              : { action: { label: 'Close', onSelect: panel.close } })}
          />
        )}
      >
        {panel.content}
      </PlacementBoundary>
    </aside>
  );
}
