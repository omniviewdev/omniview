import {
  createContext,
  useContext,
  useEffect,
  useRef,
  type MouseEvent,
  type PointerEvent as ReactPointerEvent,
  type ReactElement,
  type ReactNode,
} from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { MissingValue } from '../MissingValue';
import styles from './Link.module.css';

/** A page of the plugin the link is in, in the host's words: one of its pages, and that page's parameters. */
export type PageLinkTarget = {
  readonly page: string;
  readonly params?: Readonly<Record<string, string>> | undefined;
};

/**
 * The address of a resource as a link names it: what tells the resource apart inside its connection, and no authority. The host issues an authority for each start of a connection, so an authority that a link kept would be refused by the next one, and
 * nothing a link opens reads with one. The runtime's `ResourceAddress` satisfies it.
 */
export type LinkedAddress = {
  readonly provider: string;
  readonly type: string;
  readonly scope: ReadonlyArray<{ readonly dimension: string; readonly value: string }>;
  readonly id: string;
};

/**
 * A resource of any plugin, as a link names it: the host finds the page that shows it (the plugin's own mapping of an address to its page) and opens that. It is the shape of the SDK's `Subject`: the connection the resource is reached through, its reference, and
 * optionally one part of it. The runtime's `ResourceReference` satisfies `reference`.
 */
export type LinkedResource = {
  /** The plugin that serves the resource: its page is the one that opens. */
  readonly plugin: string;
  /** The connection the resource is in, which the opened page is read in. */
  readonly connection: string;
  /** Which resource. The incarnation says which object of the name it was when the link was made; no page reads it yet. */
  readonly reference: {
    readonly address: LinkedAddress;
    readonly incarnation?: string | undefined;
  };
  /** One part of the resource that has no address of its own (a column of a table, say). The page of the whole resource opens, and the part says what is meant by it: no page narrows to a part yet. */
  readonly part?: { readonly kind: string; readonly name: string } | undefined;
};

/** A resource of any plugin, for the host to find the page that shows it. */
export type ResourceLinkTarget = { readonly resource: LinkedResource };

/** A resource that the host named to the code that draws the link by a handle alone, with no address: a row of `linked` in a view contributed to another plugin's page. */
export type LinkedRowLinkTarget = { readonly linked: string };

/**
 * Where a link goes: one of the pages of the plugin the link is in (`page`, `params`), or a resource of any plugin (`resource`). The kit reads neither: it hands the one to the provider's page handler and the other to its `resources` handler.
 * A plugin's own mapping of a record to a page is a page target; a reference to a resource that may be in another plugin is a resource target.
 */
export type LinkTarget = PageLinkTarget | ResourceLinkTarget;

/** What the person did, as the facts of the event: the host maps them to where the destination opens. Structurally a `ModifierEvent` of the shell. */
export type LinkActivation = {
  readonly type: string;
  readonly button: number;
  readonly metaKey: boolean;
  readonly ctrlKey: boolean;
  readonly shiftKey: boolean;
  readonly altKey: boolean;
};

/** How a host opens a resource that a link names (`ResourceLinkTarget`). Each call finds the page that shows the resource from what the host has admitted, and reads nothing of the resource. */
export type ResourceLinkHandler = {
  /** The address of the page that shows the resource: the link's `href`. `undefined` when the host has no page that shows it: the link is then not drawn as one, and a part that says so (`ResourceRef`) marks it. */
  readonly hrefOf: (resource: LinkedResource) => string | undefined;
  /** The link was chosen: the modifiers say where the page opens, as they do for a page target. */
  readonly onOpen: (resource: LinkedResource, activation: LinkActivation) => void;
};

/** Where a row that the host named by a handle goes: its address, the link's `href`, and the opening. */
export type LinkedRowOpening = {
  readonly href: string;
  readonly open: (activation: LinkActivation) => void;
};

/** What became of an external link: opened, or the reason it was not. */
export type ExternalOpening =
  | { readonly ok: true }
  | { readonly ok: false; readonly reason: string };

export type LinkHandler = {
  /** The address a target stands for: the link's `href` (a real anchor: the platform shows it, "Copy Link" copies it). */
  readonly hrefOf: (target: PageLinkTarget) => string;
  /** The link was chosen: a click (the modifiers say how), a middle click, Enter on the focused link. */
  readonly onOpen: (target: PageLinkTarget, activation: LinkActivation) => void;
  /** How a resource is opened. Absent: a link to a resource is drawn as plain text, because this host has no page to take it to. */
  readonly resources?: ResourceLinkHandler | undefined;
  /**
   * Where the row of a handle goes, why it opens nothing (in words a person is told), or `undefined` for a handle the host did not give: the link is then its text. Absent: a link to a row is drawn as its text, because this host
   * handed out no rows.
   */
  readonly linked?: ((handle: string) => LinkedRowOpening | string | undefined) | undefined;
  /** Opens an address outside the app ([ExternalLink]), or says why not. It asks for a person's press and checks the address. Absent: an external link is its text and its address, and opens nothing. */
  readonly external?: ((address: string) => Promise<ExternalOpening>) | undefined;
  /**
   * Whether a press of a link to a row is a person's: a row opens for no other, so that code which can reach the anchor cannot press it. Absent: the platform's own word (`Event.isTrusted`). A test, which can make no trusted
   * event, gives its own.
   */
  readonly trusts?: ((event: Event) => boolean) | undefined;
  /**
   * Pointer intent starts when a mouse or pen moves over the link without a button held. Entry alone (such as a row scrolling under a stationary pointer) does not start it. Leaving, pressing, or opening the context menu ends pointer intent.
   * Focus starts a separate intent that ends on blur. Unmounting the link or hiding its tab ends both, with `off` sent for the same target and to the same handler as `on`. The host decides how long each intent must last before acting.
   */
  readonly onIntent?:
    | ((target: PageLinkTarget, phase: 'on' | 'off', how: 'pointer' | 'focus') => void)
    | undefined;
};

const LinkContext = createContext<LinkHandler | null>(null);

// Share a position across providers so the first move into a link can be recognized even when
// the browser reports zero deltas and pointerenter has the same coordinates as pointermove.
const lastPointer = { users: 0, id: null as number | null, x: 0, y: 0 };

function rememberPointer({ pointerId, pointerType, clientX, clientY }: PointerEvent): void {
  if (pointerType !== 'touch') {
    lastPointer.id = pointerId;
    lastPointer.x = clientX;
    lastPointer.y = clientY;
  }
}

function stopObservingPointer(): void {
  lastPointer.users -= 1;
  if (lastPointer.users === 0) {
    document.removeEventListener('pointermove', rememberPointer, true);
    lastPointer.id = null;
  }
}

function observePointer(): () => void {
  if (lastPointer.users === 0) {
    document.addEventListener('pointermove', rememberPointer, { capture: true, passive: true });
  }

  lastPointer.users += 1;
  return stopObservingPointer;
}

export type LinkProviderProps = { readonly handler: LinkHandler; readonly children: ReactNode };

/** Says what a link's address is and what choosing it does. The kit knows no router and no shell: the host (or a test, or an example) is the handler. */
export function LinkProvider({ handler, children }: LinkProviderProps): ReactElement {
  const hasIntent = handler.onIntent !== undefined;
  useEffect(() => (hasIntent ? observePointer() : undefined), [hasIntent]);
  return <LinkContext.Provider value={handler}>{children}</LinkContext.Provider>;
}

/** The handler of the nearest `LinkProvider`, or null. Kit-internal (not exported from the package): a part that draws links in the window's one popup, which is outside the provider's tree, hands the handler on. */
export function useLinkHandler(): LinkHandler | null {
  return useContext(LinkContext);
}

export type LinkProps = {
  /** Where it goes. A row that the host named by a handle opens from a person's press alone. */
  readonly to: LinkTarget | LinkedRowLinkTarget;
  readonly children: ReactNode;
  /** The text is an identifier or a selector: the code face. */
  readonly mono?: boolean | undefined;
  /** The accessible name, when the content does not say all of it (a chip whose kind is a word for a screen reader and whose tip says more): a tip that is the same words is then not read a second time as the description. */
  readonly label?: string | undefined;
} & DataAttributes;

function activationOf(event: MouseEvent<HTMLAnchorElement>): LinkActivation {
  return {
    type: event.type,
    button: event.button,
    metaKey: event.metaKey,
    ctrlKey: event.ctrlKey,
    shiftKey: event.shiftKey,
    altKey: event.altKey,
  };
}

type IntentHow = 'pointer' | 'focus';
/** What a link told its handler it is about to open, and to which handler: the `off` that ends it names the same. */
type Told = { readonly handler: LinkHandler; readonly to: PageLinkTarget };
type ToldBy = Record<IntentHow, Told | null> & { pointerId: number | null; x: number; y: number };

/** Says `off` for the intent that began in the way `how` (if one did and has not ended), to the handler it began with. */
function endIntent(told: ToldBy, how: IntentHow): void {
  const held = told[how];
  told[how] = null;
  if (how === 'pointer') {
    told.pointerId = null;
  }

  held?.handler.onIntent?.(held.to, 'off', how);
}

/** What choosing a link does, once the host has said where it goes: its address, and the opening. */
type Opening = { readonly href: string; readonly open: (activation: LinkActivation) => void };

/**
 * Where the host takes a target. A page target always goes somewhere. `undefined` for a resource that it has no page for (or no way to open: a host without `resources`), and for a row under a host that handed none out; a row that
 * the host opens nothing for has the reason.
 */
export function openingOf(
  handler: LinkHandler,
  to: LinkTarget | LinkedRowLinkTarget,
): Opening | string | undefined {
  if ('linked' in to) {
    return handler.linked?.(to.linked);
  }

  if ('page' in to) {
    return {
      href: handler.hrefOf(to),
      open: (activation) => {
        handler.onOpen(to, activation);
      },
    };
  }

  const { resources } = handler;
  const href = resources?.hrefOf(to.resource);
  if (resources === undefined || href === undefined) {
    return undefined;
  }

  return {
    href,
    open: (activation) => {
      resources.onOpen(to.resource, activation);
    },
  };
}

/**
 * Whether choosing `to` opens anything: a page target does, and a resource target does when the host has a page that shows the resource. Kit-internal (not exported from the package): a part that says a resource has no page (`ResourceRef`) asks it, so
 * the mark and the link agree.
 */
export function useOpens(to: LinkTarget | undefined): boolean {
  const handler = useContext(LinkContext);
  return to !== undefined && handler !== null && openingOf(handler, to) !== undefined;
}

/** Whether the host says why `to` opens nothing: the link is then its text and a mark. Kit-internal: a part whose whole is the link puts the mark beside its title. */
export function useShut(to: LinkTarget | LinkedRowLinkTarget | undefined): boolean {
  const handler = useContext(LinkContext);
  return to !== undefined && handler !== null && typeof openingOf(handler, to) === 'string';
}

/**
 * A link to a destination in the host: a native anchor, so the platform shows its address and offers "Copy Link", and Enter on it is a
 * click. A left click (modified or not) and a middle click are the host's to open: the link reports what the person did through the
 * provider's `onOpen` and stops the platform's own navigation, once per activation. A right click is left to the platform's menu. A click that
 * something else already took is not the link's. It needs a `LinkProvider` above it. A link to a resource that the host has no page for is its text and no anchor. Props are closed: no `className`, no `style`, no
 * `title`; `data-*` passes through.
 * @category Navigation
 * @icon external-link
 */
export function Link({ to, children, mono, label, ...rest }: LinkProps): ReactElement {
  const handler = useContext(LinkContext);
  const told = useRef<ToldBy>({ pointer: null, focus: null, pointerId: null, x: 0, y: 0 });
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

  const opening = openingOf(handler, to);
  if (opening === undefined) {
    return <>{children}</>;
  }

  if (typeof opening === 'string') {
    // A mark that names why, and never a sentence on the page. It stands outside of what a short line cuts, or a long name would take it away.
    return (
      <span className={styles.shut}>
        <span className={styles.words} data-ov-clip="">
          {children}
        </span>{' '}
        <MissingValue
          name="Link"
          reason={opening}
          data-ov-tip={opening}
          {...dataAttributes(rest)}
        />
      </span>
    );
  }

  // A link to a row opens for a person's press alone; a press that is none still leaves the page where it is.
  const open = (event: MouseEvent<HTMLAnchorElement>) => {
    event.preventDefault();
    if (!('linked' in to) || (handler.trusts?.(event.nativeEvent) ?? event.nativeEvent.isTrusted)) {
      opening.open(activationOf(event));
    }
  };

  const onClick = (event: MouseEvent<HTMLAnchorElement>) => {
    if (event.defaultPrevented || event.button !== 0) {
      return;
    }

    open(event);
  };

  // The middle button fires auxclick, not click: it opens in the background, and the platform's own new tab is not wanted.
  const onAuxClick = (event: MouseEvent<HTMLAnchorElement>) => {
    if (event.defaultPrevented || event.button !== 1) {
      return;
    }

    open(event);
  };

  // No autoscroll cursor on a middle press.
  const onMouseDown = (event: MouseEvent<HTMLAnchorElement>) => {
    if (event.button === 1) {
      event.preventDefault();
    }
  };

  // Pointer intent is the host's to act on (a warm-up of the page a link opens): a page target has it, and a resource target does not, since the page that shows it is the host's to find only when it is chosen.
  const { onIntent } = handler;
  const intended = 'page' in to ? to : undefined;
  const begin = (how: IntentHow) => {
    if (onIntent !== undefined && intended !== undefined && told.current[how] === null) {
      told.current[how] = { handler, to: intended };
      onIntent(intended, 'on', how);
    }
  };

  const onPointerEnter = ({
    pointerId,
    pointerType,
    clientX,
    clientY,
  }: ReactPointerEvent<HTMLAnchorElement>) => {
    if (pointerType === 'touch') {
      return;
    }

    const previous = told.current;
    previous.pointerId = pointerId;
    previous.x = lastPointer.id === pointerId ? lastPointer.x : clientX;
    previous.y = lastPointer.id === pointerId ? lastPointer.y : clientY;
  };

  const onPointerMove = ({
    pointerId,
    pointerType,
    buttons,
    clientX,
    clientY,
    nativeEvent,
  }: ReactPointerEvent<HTMLAnchorElement>) => {
    const previous = told.current;
    if (pointerType === 'touch' || previous.pointer !== null) {
      return;
    }

    // Zero native deltas can mean either a stationary pointer or real motion the engine didn't report.
    // Client coordinates don't change when the page scrolls under the pointer.
    const moved =
      nativeEvent.movementX ||
      nativeEvent.movementY ||
      (previous.pointerId === pointerId && (clientX !== previous.x || clientY !== previous.y));
    previous.pointerId = pointerId;
    previous.x = clientX;
    previous.y = clientY;

    if (buttons === 0 && moved) {
      begin('pointer');
    }
  };

  const endPointerIntent = () => {
    endIntent(told.current, 'pointer');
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
      tabIndex={0}
      className={styles.root}
      href={opening.href}
      data-ov-part="link"
      aria-label={label}
      data-ov-mono={mono === true ? 'true' : undefined}
      onClick={onClick}
      onAuxClick={onAuxClick}
      onMouseDown={onMouseDown}
      onPointerEnter={onIntent === undefined || intended === undefined ? undefined : onPointerEnter}
      onPointerMove={onIntent === undefined || intended === undefined ? undefined : onPointerMove}
      onPointerLeave={endPointerIntent}
      onPointerDown={endPointerIntent}
      onContextMenu={endPointerIntent}
      onFocus={onFocus}
      onBlur={onBlur}
    >
      {children}
    </a>
  );
}
