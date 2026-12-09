import { createContext, useContext, useEffect, useRef, type MouseEvent, type PointerEvent, type ReactElement, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import styles from './Link.module.css';

/** Where a link goes, in the host's words: one of the pages of the plugin the link is in, and that page's parameters. The kit never reads either: it hands them to the provider. */
export type LinkTarget = { readonly page: string; readonly params?: Readonly<Record<string, string>> | undefined };

/** What the person did, as the facts of the event: the host maps them to where the destination opens. Structurally a `ModifierEvent` of the shell. */
export type LinkActivation = {
  readonly type: string;
  readonly button: number;
  readonly metaKey: boolean;
  readonly ctrlKey: boolean;
  readonly shiftKey: boolean;
  readonly altKey: boolean;
};

export type LinkHandler = {
  /** The address a target stands for: the link's `href` (a real anchor: the platform shows it, "Copy Link" copies it). */
  readonly hrefOf: (target: LinkTarget) => string;
  /** The link was chosen: a click (the modifiers say how), a middle click, Enter on the focused link. */
  readonly onOpen: (target: LinkTarget, activation: LinkActivation) => void;
  /**
   * The person is about to open the target (`on`: the pointer rests on the link, or the keyboard focuses it, and `how` says which of the two) or no longer is (`off`: the pointer leaves, focus leaves, or the link goes away with either still on it: a link that is
   * unmounted, or hidden with its tab, gets no leave and no blur, so it says `off` itself, for what it said `on` for and to the handler it said it to). A touch is not an intent: it never reports. The link keeps no timer for it, and no state
   * but that memory: how long an intent must last before the host acts is the host's to say.
   */
  readonly onIntent?: ((target: LinkTarget, phase: 'on' | 'off', how: 'pointer' | 'focus') => void) | undefined;
};

const LinkContext = createContext<LinkHandler | null>(null);

export type LinkProviderProps = {
  readonly handler: LinkHandler;
  readonly children: ReactNode;
};

/** Says what a link's address is and what choosing it does. The kit knows no router and no shell: the host (or a test, or an example) is the handler. */
export function LinkProvider({ handler, children }: LinkProviderProps): ReactElement {
  return <LinkContext.Provider value={handler}>{children}</LinkContext.Provider>;
}

/** The handler of the nearest `LinkProvider`, or null. Kit-internal (not exported from the package): a part that draws links in the window's one popup, which is outside the provider's tree, hands the handler on. */
export function useLinkHandler(): LinkHandler | null {
  return useContext(LinkContext);
}

export type LinkProps = {
  readonly to: LinkTarget;
  readonly children: ReactNode;
  /** The text is an identifier or a selector: the code face. */
  readonly mono?: boolean | undefined;
  /** The accessible name, when the content does not say all of it (a chip whose kind is a word for a screen reader and whose tip says more): a tip that is the same words is then not read a second time as the description. */
  readonly label?: string | undefined;
} & DataAttributes;

function activationOf(event: MouseEvent<HTMLAnchorElement>): LinkActivation {
  return { type: event.type, button: event.button, metaKey: event.metaKey, ctrlKey: event.ctrlKey, shiftKey: event.shiftKey, altKey: event.altKey };
}

type IntentHow = 'pointer' | 'focus';
/** What a link told its handler it is about to open, and to which handler: the `off` that ends it names the same. */
type Told = { readonly handler: LinkHandler; readonly to: LinkTarget };
type ToldBy = Record<IntentHow, Told | null>;

/** Says `off` for the intent that began in the way `how` (if one did and has not ended), to the handler it began with. */
function endIntent(told: ToldBy, how: IntentHow): void {
  const held = told[how];
  told[how] = null;
  held?.handler.onIntent?.(held.to, 'off', how);
}

/**
 * A link to a destination in the host: a native anchor, so the platform shows its address and offers "Copy Link", and Enter on it is a
 * click. A left click (modified or not) and a middle click are the host's to open: the link reports what the person did through the
 * provider's `onOpen` and stops the platform's own navigation, once per activation. A right click is left to the platform's menu. A click that
 * something else already took is not the link's. It needs a `LinkProvider` above it. Props are closed: no `className`, no `style`, no
 * `title`; `data-*` passes through.
 */
export function Link({ to, children, mono, label, ...rest }: LinkProps): ReactElement {
  const handler = useContext(LinkContext);
  const told = useRef<ToldBy>({ pointer: null, focus: null });
  // The link goes away with the pointer or the focus on it: it is unmounted, or hidden with its tab (`Activity` cleans the effects up and keeps the element). No leave and no blur comes, so what it has not ended ends now.
  useEffect(() => {
    const kept = told.current;
    return () => {
      endIntent(kept, 'pointer');
      endIntent(kept, 'focus');
    };
  }, []);

  if (handler === null) {
    throw new TypeError('Link needs a LinkProvider');
  }

  const onClick = (event: MouseEvent<HTMLAnchorElement>) => {
    if (event.defaultPrevented || event.button !== 0) {
      return;
    }

    event.preventDefault();
    handler.onOpen(to, activationOf(event));
  };

  // The middle button fires auxclick, not click: it opens in the background, and the platform's own new tab is not wanted.
  const onAuxClick = (event: MouseEvent<HTMLAnchorElement>) => {
    if (event.defaultPrevented || event.button !== 1) {
      return;
    }

    event.preventDefault();
    handler.onOpen(to, activationOf(event));
  };

  // No autoscroll cursor on a middle press.
  const onMouseDown = (event: MouseEvent<HTMLAnchorElement>) => {
    if (event.button === 1) {
      event.preventDefault();
    }
  };

  // What the person is about to open, for a host that prepares it (the kit keeps no timer: how long an intent lasts before the host acts is the host's). A touch has no hover to rest on.
  const { onIntent } = handler;
  const begin = (how: IntentHow) => {
    if (onIntent !== undefined) {
      told.current[how] = { handler, to };
      onIntent(to, 'on', how);
    }
  };

  const onPointerEnter = (event: PointerEvent<HTMLAnchorElement>) => {
    if (event.pointerType !== 'touch') {
      begin('pointer');
    }
  };

  const onPointerLeave = (event: PointerEvent<HTMLAnchorElement>) => {
    if (event.pointerType !== 'touch') {
      endIntent(told.current, 'pointer');
    }
  };

  const onFocus = () => {
    begin('focus');
  };

  const onBlur = () => {
    endIntent(told.current, 'focus');
  };

  return (
    <a
      {...dataAttributes(rest)}
      className={styles.root}
      href={handler.hrefOf(to)}
      data-ov-part="link"
      aria-label={label}
      data-ov-mono={mono === true ? 'true' : undefined}
      onClick={onClick}
      onAuxClick={onAuxClick}
      onMouseDown={onMouseDown}
      onPointerEnter={onPointerEnter}
      onPointerLeave={onPointerLeave}
      onFocus={onFocus}
      onBlur={onBlur}
    >
      {children}
    </a>
  );
}
