import { useContext, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { useScrolls } from '../../shared/useScrolls';
import type { MarkdownOutline } from '../Markdown';
import { Outline } from '../Outline';
import { PanelStop } from '../Tabs/panelStop';
import styles from './DocumentLayout.module.css';

export type DocumentLayoutProps = {
  /** Names the region that the document scrolls in, which is a Tab stop. The facts beside it are named `Facts, <label>` while they are one. */
  readonly label: string;
  /** From `useMarkdownOutline`, and given to the `Markdown` among the children. */
  readonly outline: MarkdownOutline;
  /**
   * The facts of the side, as `SectionCard`s one under the other. `isRoomy`: the outline keeps 14 rows beside them while all are open. Where it does not, start those that a person needs less closed. It is decided once, before the first paint, so that
   * nothing moves while a person reads; when the side goes above the text and comes back, the facts are drawn anew.
   */
  readonly facts?: ((isRoomy: boolean) => ReactNode) | undefined;
  /** The document: what stands above the text, and the `Markdown`. */
  readonly children: ReactNode;
} & DataAttributes;

/** The least width of a pane with a side: 480 px of text beside the least side. */
const LEAST_WIDE = 720;
/** The height of 14 rows of the outline and of its heading. */
const OUTLINE_ROOM = 14 * 22 + 22;

type Pane = {
  /** Whether it is as wide as a side needs. */
  readonly isWide: boolean;
  /** Whether it has had a size: one in a tab that is hidden has none, and says nothing. */
  readonly isShown: boolean;
};

function usePane(): readonly [(element: HTMLElement | null) => void, Pane, HTMLElement | null] {
  const [element, setElement] = useState<HTMLElement | null>(null);
  const [isWide, setWide] = useState(true);
  const [isShown, setShown] = useState(false);
  useLayoutEffect(() => {
    if (element === null) {
      return undefined;
    }

    const measure = () => {
      if (element.clientWidth > 0) {
        setWide(element.clientWidth >= LEAST_WIDE);
        setShown(true);
      }
    };

    measure();
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => {
      observer.disconnect();
    };
  }, [element]);
  return [setElement, { isWide, isShown }, element];
}

/**
 * What Tab reaches in the app's engine and leaves the keys to the facts: the engine passes over a link, a button, a checkbox or a radio that says nothing of its place, and a box that scrolls by itself keeps the keys for itself.
 */
const TAB_STOPS =
  ':is([tabindex], input:not([type="checkbox"], [type="radio"], [type="hidden"]), select, textarea):not([tabindex="-1"], :disabled, [data-ov-scroll-region])';

/** The facts beside the text, which scroll by themselves. While they do and hold nothing that takes the focus, they are a Tab stop. */
function SideFacts({ label, children }: { readonly label: string; readonly children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  const content = useRef<HTMLDivElement>(null);
  const isStop = useScrolls(box, content, { children, focusable: TAB_STOPS });
  return (
    <div
      ref={box}
      className={styles.beside}
      role={isStop ? 'region' : undefined}
      aria-label={isStop ? `Facts, ${label}` : undefined}
      data-ov-scroll-region=""
      // Never without a place: WebKit drops the focus of a box that stops taking it, and the keys with it.
      tabIndex={isStop ? 0 : -1}
    >
      <div ref={content}>{children}</div>
    </div>
  );
}

/**
 * A document that fills its pane: the text takes the width, and beside it stands a side with facts and the outline of the text. The side is as high as the pane and does not scroll with the text. In a pane under 720 px the facts stand above the
 * text and scroll with it, and there is no outline. It needs a parent with a height.
 * @category Layout
 * @icon panel-right-open
 */
export function DocumentLayout({ label, outline, facts, children, ...rest }: DocumentLayoutProps) {
  const [root, { isWide, isShown }, element] = usePane();
  const takeStop = useContext(PanelStop);
  // Only where it is all of the panel. Beside other things it is not what the page scrolls, and WebKit has no key then that scrolls the page from inside of it.
  useLayoutEffect(() => {
    const panel = element?.parentElement;
    if (takeStop === undefined || panel?.dataset.ovPart !== 'tab-panel') {
      return undefined;
    }

    let giveBack: (() => void) | undefined;
    const look = () => {
      if (panel.childNodes.length !== 1) {
        giveBack?.();
        giveBack = undefined;
      } else {
        giveBack ??= takeStop();
      }
    };

    look();
    const observer = new MutationObserver(look);
    observer.observe(panel, { childList: true });
    return () => {
      observer.disconnect();
      giveBack?.();
    };
  }, [element, takeStop]);
  const side = useRef<HTMLDivElement>(null);
  const top = useRef<HTMLDivElement>(null);
  const [isRoomy, decide] = useState<boolean>();
  useLayoutEffect(() => {
    if (isRoomy === undefined && isShown && isWide && side.current && top.current) {
      decide(side.current.clientHeight - top.current.scrollHeight >= OUTLINE_ROOM);
    }
  }, [isRoomy, isShown, isWide]);
  // Another key, so that cards that began open begin again.
  const cards = facts && (
    <div ref={top} key={`${isWide} ${isRoomy !== false}`} className={styles.facts}>
      {facts(isWide && isRoomy !== false)}
    </div>
  );
  return (
    <div
      {...dataAttributes(rest)}
      ref={root}
      className={styles.root}
      data-ov-wide={isWide ? '' : undefined}
    >
      <div
        className={styles.text}
        role="region"
        aria-label={label}
        tabIndex={0}
        data-ov-scroll-region=""
        data-ov-scrolls="body"
      >
        {isWide ? null : cards}
        {children}
      </div>
      {isWide ? (
        <div ref={side} className={styles.side}>
          {cards ? <SideFacts label={label}>{cards}</SideFacts> : null}
          <Outline outline={outline} />
        </div>
      ) : null}
    </div>
  );
}
