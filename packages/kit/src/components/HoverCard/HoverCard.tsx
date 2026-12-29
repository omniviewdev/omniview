import {
  createContext,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactElement,
  type ReactNode,
} from 'react';
import { CARD_BINDING_ATTRIBUTE, type HoverCardAttributes } from './card';
import { createHoverCards, type HoverCards } from './controller';
import styles from './HoverCard.module.css';

/** What the card of one key says and holds. */
export type HoverCardContent = {
  /**
   * The accessible name of the card: it becomes the `aria-label` of its `dialog`. The card of a part's own item (a graph's node or line), which the keyboard's ring opens, is said once by it, politely, since the focus
   * stays on the part and nothing else says that a card opened. What a card holds is never read out as it changes.
   */
  readonly label: string;
  /**
   * What the card holds. React draws it inside the host's own element, so the providers above the host apply to it (a link needs its provider),
   * and it may subscribe to the application's stores. Nothing in it is `aria-hidden`.
   */
  readonly content: ReactNode;
  /**
   * One sentence, said once and politely when keyboard focus opens the card and the card has a link or a button in it: how to reach them
   * ("Press Down Arrow to reach its actions."). It is not said for a pointer, and not when the Down arrow already took the focus in.
   */
  readonly announce?: string | undefined;
};

export type HoverCardHostProps = {
  /**
   * The content of the card of `key` (the `data-ov-card` of the trigger), or `undefined` when there is none now: a card that is open closes,
   * and one that is waiting for its delay never opens. It is a plain function of the key and of what the host is rendered with, called while
   * the host renders and to ask whether a card exists: it must not call hooks. What in the card changes by itself is a component in `content`
   * that subscribes to its own store, never `render` being called again.
   */
  readonly render?: ((key: string) => HoverCardContent | undefined) | undefined;
  /** The window's tree. A trigger that uses `useHoverCard` must be a descendant of this host. */
  readonly children?: ReactNode;
};

const HoverCardBindings = createContext<{
  readonly bind: (key: string, content: HoverCardContent | undefined) => void;
  readonly cards: HoverCards<HoverCardContent>;
} | null>(null);

/**
 * For kit parts that stand for many items with one element and keep their own focus (a graph's nodes and lines): the host's `track`, or `undefined` without a host above.
 * It is the part's side of the host, not part of the public surface. See `HoverCards.track` for what a part may ask.
 */
export function useHoverCardTarget() {
  return useContext(HoverCardBindings)?.cards.track;
}

/**
 * Binds a read-only preview to the enclosing window's `HoverCardHost`. Spread the result onto a focusable trigger. The preview opens on
 * hover or keyboard focus, leaves the trigger's commands alone and closes when content becomes `undefined` or the trigger unmounts.
 * Keep essential information available without hovering, e.g. in the trigger's accessible description or a disclosure.
 */
export function useHoverCard(content: HoverCardContent | undefined): HoverCardAttributes {
  const bind = useContext(HoverCardBindings)?.bind;
  const key = useId();
  // Updating content must not run the unmount cleanup: an open preview stays open.
  useLayoutEffect(() => () => bind?.(key, undefined), [bind, key]);
  useLayoutEffect(() => {
    bind?.(key, content);
  }, [bind, key, content]);

  return bind === undefined || content === undefined ? {} : { [CARD_BINDING_ATTRIBUTE]: key };
}

/**
 * The one hover card of the window: wrap the application's tree once, under the theme and any providers its cards need. It renders one
 * popover element (`role="dialog"`, in the top layer) and listens on the document for every trigger. Use `useHoverCard` for a read-only
 * preview or `{...hoverCard('key')}` with a `render` resolver. `{...hoverCardAnchor()}` marks the ancestor the card is placed against.
 *
 * A card opens when the pointer rests on a trigger (500 ms) or keyboard focus reaches it, stays while the pointer or the focus is on the
 * trigger or the card, and never takes the focus on its own: the Down arrow on a trigger made with `{ arrow: 'down' }` moves it in, Escape
 * closes the card and returns it. The tooltip host is plain text and cannot hold a link or a button; this is its interactive sibling.
 *
 * A second host in one window throws, as a second tooltip host does: the whole point is one popup.
 * @category Overlays
 * @icon pin
 */
export function HoverCardHost({ render, children }: HoverCardHostProps): ReactElement {
  const popover = useRef<HTMLDivElement>(null);
  const region = useRef<HTMLDivElement>(null);
  const [context] = useState(() => {
    const bindings = new Map<string, HoverCardContent>();
    const cards = createHoverCards((key) => bindings.get(key));
    const bind = (key: string, content: HoverCardContent | undefined) => {
      if (bindings.get(key) === content) {
        return;
      }

      if (content === undefined) {
        bindings.delete(key);
      } else {
        bindings.set(key, content);
      }

      cards.bindingChanged(key, content);
    };

    return { cards, bind };
  });
  const { cards } = context;
  const card = useSyncExternalStore(cards.subscribe, cards.getSnapshot, getNone);
  const content = card === null ? undefined : (card.preview ?? render?.(card.key));

  useLayoutEffect(() => {
    cards.setAvailability((key) => render?.(key) !== undefined);
  }, [cards, render]);

  useEffect(() => {
    const element = popover.current;
    const live = region.current;
    return element === null || live === null ? undefined : cards.attach(element, live);
  }, [cards]);

  // After every commit that holds a card: nothing to show closes it; else the popover is shown, measured and placed with its content in.
  useLayoutEffect(() => {
    if (card === null) {
      return;
    }

    if (content === undefined) {
      cards.close();
    } else {
      cards.settle(content.announce, content.label);
    }
  });

  return (
    <HoverCardBindings value={context}>
      {children}
      <div
        ref={popover}
        role="dialog"
        popover="manual"
        hidden={content === undefined}
        aria-label={content?.label}
        className={styles.root}
        data-ov-area="floating"
        data-ov-part="hover-card"
      >
        {card === null || content === undefined ? null : (
          <div key={`${card.attribute}:${card.key}`} className={styles.body}>
            {content.content}
          </div>
        )}
      </div>
      <div ref={region} aria-live="polite" aria-atomic="true" className={styles.status} />
    </HoverCardBindings>
  );
}

/** The server snapshot: no card is open before anything has happened. */
function getNone(): null {
  return null;
}
