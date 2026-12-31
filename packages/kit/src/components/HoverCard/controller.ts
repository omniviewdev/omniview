import { closeAfterBlur } from '../../shared/closeAfterBlur';
import {
  CARD_ANCHOR_ATTRIBUTE,
  CARD_ARROW_ATTRIBUTE,
  CARD_ATTRIBUTE,
  CARD_BINDING_ATTRIBUTE,
  CARD_ENTER_ATTRIBUTE,
} from './card';
import { place } from './placement';
import { addListener, tellAll } from '../../shared/listen';

/**
 * The delegated hover card: ONE set of listeners on the document and the window serves every trigger in the application, however many are
 * mounted, and ONE popover element shows the card of whichever trigger is current. There are no per-trigger listeners. A trigger has
 * `data-ov-card` for a host-resolved key or `data-ov-card-binding` for a declarative preview. This is the mock's session card
 * (shell-panel.js, "Session cards"; design 16 SCD1), kept in what it does and rewritten as plain functions over one small state:
 *
 *   open     500 ms after the pointer reaches a trigger, and 500 ms after keyboard `:focus-visible`; at once when another card is already
 *            showing (the card of the next trigger replaces it: no second wait); the Down arrow on a trigger that asks for it (`data-ov-card-arrow`)
 *            opens the card at once and enters it (Enter and Space too, on a trigger that has no command of its own and says so with `data-ov-card-enter`). A detached, hidden or inert trigger cannot open a card, nor can it open over a dialog
 *            or when there is no card for its key
 *   persist  while the trigger is `:focus-visible` or focus is inside the card, or either is hovered; leaving both closes the card after a 120 ms
 *            grace, so that crossing the 8 px gap to the card, or from one trigger to the next, does not flicker (the stylesheet bridges the gap)
 *   close    Escape; a press outside the card; a click on a link or button in it (not on one that only opens or closes a part of the card in place, which says so with `aria-expanded`: a disclosure has not done the card's work); a scroll of anything that holds the trigger; a resize; the window
 *            losing focus; the trigger leaving the page, going hidden or inert, or changing its key; a dialog opening; the host having no card for the key now
 *   Escape   closes the card and prevents the key only for an open resolver-backed card. A declarative preview leaves the trigger's
 *            key handling alone. The same hover or focus does not bring it back; leaving the trigger with both pointer and focus does
 *            (WCAG 1.4.13: dismissible)
 *   never    takes the focus when it opens: only the Down arrow, which asks for it, moves the focus in. Tab, Shift+Tab and the arrows then walk its
 *            controls and wrap; Escape closes the card and returns the focus to the trigger (WCAG 1.4.13: hoverable, persistent)
 *
 * React draws the content: the controller keeps the state (which key is open, against which anchor) as a tiny external store, and the host calls
 * `settle()` after each commit, so that the popover is shown, measured and placed only once its content is in.
 *
 * A part that stands for many items with one element (a graph's nodes and lines, which cannot each be a trigger) drives that one trigger with `track`: it says which item the
 * person is on, and the item that is rested on is the only one whose content is asked for (`HoverCards.track`).
 */

/** The design's hover delay: the card opens 500 ms after the pointer reaches a trigger (design 12, 15). */
export const OPEN_DELAY_MS = 500;
/** The grace after the pointer leaves the trigger and the card, so that crossing the gap between them does not close it. */
export const GRACE_MS = 120;

const TRIGGER = `[${CARD_ATTRIBUTE}], [${CARD_BINDING_ATTRIBUTE}]`;
const ANCHOR = `[${CARD_ANCHOR_ATTRIBUTE}]`;
/** On what is given the focus of something that went away, while it is given: its card stays closed until the focus or the pointer comes again. */
const INHERITS = 'data-ov-inherits-focus';

/** What the keyboard walks inside a card (a native `disabled` button cannot take focus: the kit's own never use it). */
const CONTROLS = 'a[href], button:not([disabled])';
const WATCHED = [
  CARD_ATTRIBUTE,
  CARD_BINDING_ATTRIBUTE,
  CARD_ANCHOR_ATTRIBUTE,
  'hidden',
  'inert',
  'open',
];

/** A host is attached once per document: a second one would be a second popup, which is what this exists to prevent. */
const attached = new WeakSet<Document>();

/** How a card came: the pointer rested on its trigger, the trigger took keyboard focus, or the Down arrow asked for it (and enters the card). */
export type CardEntry = 'pointer' | 'focus' | 'arrow';

const RANK: Readonly<Record<CardEntry, number>> = { pointer: 0, focus: 1, arrow: 2 };

type TriggerAttribute = typeof CARD_ATTRIBUTE | typeof CARD_BINDING_ATTRIBUTE;
type CardTrigger = {
  readonly attribute: TriggerAttribute;
  readonly key: string;
  readonly trigger: Element;
};

/** A single focus stop can move among many logical items. Resolve only the one the person rests on. */
type Rest<Preview> = {
  readonly entry: 'pointer' | 'focus';
  readonly resolve: () => Preview | undefined;
  /**
   * Where the focus goes back to when the card ends with the focus inside it: the part's own focus stop. The trigger of a part is an empty element that cannot take it, and the focus would fall to the page.
   * Without it the focus goes back to the trigger, or to the control inside it that held it.
   */
  readonly focusBack?: HTMLElement | undefined;
};
type Waiting<Preview> = CardTrigger & {
  readonly resolve?: Rest<Preview>['resolve'];
  readonly focusBack?: HTMLElement | undefined;
};
/** What a part with its own items says about one trigger element: an item to rest on, or what became of the item it rested on. */
type Request<Preview> = Rest<Preview> | 'leave' | 'cancel' | 'restart';

/** The card that is open, or `null`. A new snapshot signals a change to its trigger, entry or bound content. */
export type CardState<Preview = never> =
  | (CardTrigger & {
      /** The element the card is placed against: the nearest ancestor-or-self of the trigger with `data-ov-card-anchor`, else the trigger. */
      readonly anchor: Element;
      readonly entry: CardEntry;
      /** Committed content for a declarative preview. Resolver-backed cards draw from the host's render prop. */
      readonly preview: Preview | undefined;
      /** For the card of a part's own item: where the focus goes back to when the card ends with it inside (`HoverCards.track`). */
      readonly focusBack?: HTMLElement | undefined;
    })
  | null;

export type HoverCards<Preview = never> = {
  readonly subscribe: (listener: () => void) => () => void;
  /** The card that is open now. Stable between changes. */
  readonly getSnapshot: () => CardState<Preview>;
  /** How to find out whether a resolver-backed key has a card now. */
  readonly setAvailability: (has: (key: string) => boolean) => void;
  /** Updates only the open or waiting preview for this binding. */
  readonly bindingChanged: (key: string, preview: Preview | undefined) => void;
  /**
   * Drives one trigger element that stands for many items of a part (a graph's nodes and lines): the part sets the element's `data-ov-card` to the key of the
   * item it is on and then says what happened to it. A rest waits the whole delay even when another item's card is open (items are dense: only the one the
   * person rests on is resolved), then asks `resolve` for the content, once; a rest on the item that already waits or shows continues it. `leave` is the pointer
   * going, with the grace, and says that the item was left; `cancel` closes at once; `restart` waits the delay again for the item that waits or shows (nothing is brought back after Escape: not by a rest of
   * the same item reached the same way, such as the focus that the card gave back to the part, but by the item having been left or another having been rested on).
   */
  readonly track: (trigger: Element, request: Request<Preview>) => void;
  /**
   * Installs the listeners on the document of `host` (a connected element with the `popover` attribute) and says where the live region is.
   * Returns the function that removes them and closes the card.
   * @throws when the document already has a host, or the engine has no Popover API.
   */
  readonly attach: (host: HTMLElement, region: HTMLElement) => () => void;
  /**
   * The content of the card in the snapshot is in the DOM: show the popover, measure it and place it; enter the card when the Down arrow asked;
   * say `announce` when keyboard focus opened a card that has controls, and, for the card of a part's own item, `name` (what card it is) once: the focus is on the part, which says the item and not that a card opened.
   * Safe to call after every commit: it only does what is still to do.
   */
  readonly settle: (announce: string | undefined, name: string) => void;
  /** Closes the card, if one is open. */
  readonly close: () => void;
};

/** `matches()` that answers false for a selector the engine does not know (`:focus-visible` in an old one). */
function matches(element: Element, selector: string): boolean {
  try {
    return element.matches(selector);
  } catch {
    return false;
  }
}

const attributeOf = (trigger: Element): TriggerAttribute =>
  trigger.hasAttribute(CARD_BINDING_ATTRIBUTE) ? CARD_BINDING_ATTRIBUTE : CARD_ATTRIBUTE;

function readTrigger(trigger: Element): CardTrigger | null {
  const attribute = attributeOf(trigger);
  const key = trigger.getAttribute(attribute);
  return key === null || key.trim() === '' ? null : { attribute, key, trigger };
}

export function createHoverCards<Preview = never>(
  getPreview: (key: string) => Preview | undefined = () => undefined,
): HoverCards<Preview> {
  let state: CardState<Preview> = null;
  let has: (key: string) => boolean = () => false;
  let bound:
    | (Pick<HoverCards<Preview>, 'settle' | 'close' | 'bindingChanged' | 'track'> & {
        readonly checkPending: () => void;
      })
    | null = null;
  const listeners = new Set<() => void>();

  const notify = () => {
    tellAll(listeners);
  };

  const attach: HoverCards['attach'] = (host, region) => {
    const doc = host.ownerDocument;
    const win = doc.defaultView;
    if (win === null) {
      throw new Error('HoverCardHost needs a window: its document has none.');
    }

    const windowElement = win.HTMLElement;

    if (attached.has(doc)) {
      throw new Error(
        'Mount one HoverCardHost per window: another is already attached to this document.',
      );
    }

    if (typeof host.showPopover !== 'function') {
      throw new Error('HoverCardHost needs the Popover API, which this engine does not have.');
    }

    attached.add(doc);

    const elementOf = (event: Event): Element | null =>
      event.target instanceof win.Element ? event.target : null;
    const nodeOf = (target: EventTarget | null): Node | null =>
      target instanceof win.Node ? target : null;

    /** The trigger whose pointer or focus is waiting for the delay. */
    let pending: Waiting<Preview> | null = null;
    let pendingEntry: CardEntry = 'pointer';
    let timer: ReturnType<typeof setTimeout> | undefined;
    let grace: ReturnType<typeof setTimeout> | undefined;
    let release: ReturnType<typeof setTimeout> | undefined;
    /** The trigger whose card was dismissed (Escape, a press): it stays quiet until pointer and focus have left it. */
    let dismissed: Element | null = null;
    /**
     * For a trigger that stands for the items of a part: which item was dismissed on it, and how it was reached. The part reports every rest it starts, so the rest of that same item reached the same way
     * (the ring that the card gave the focus back to) is the rest the person closed and no new one.
     */
    let dismissedRest: { readonly key: string; readonly entry: CardEntry } | undefined;
    /** The popover is in the top layer. */
    let shown = false;
    /** The Down arrow's request to enter the card has been served; the announcement has been said. Both are once per card. */
    let entered = false;
    let announced = false;
    let observer: MutationObserver | undefined;
    let watching = false;
    let resize: ResizeObserver | undefined;
    /**
     * The control that holds the focus in a trigger while the focus is outside the card: where the focus goes back to when the card took it and ends. A trigger that wraps its link or button cannot
     * take the focus itself, so it is that control and not the trigger.
     */
    let returnTo: HTMLElement | null = null;

    const controls = (): HTMLElement[] => Array.from(host.querySelectorAll<HTMLElement>(CONTROLS));

    /** Whether the keyboard holds a trigger: it, or a control inside it (a trigger may wrap its link or button), is the focused element and matches :focus-visible. */
    const keyboardHolds = (trigger: Element): boolean => {
      const active = doc.activeElement;
      return active !== null && trigger.contains(active) && matches(active, ':focus-visible');
    };

    /**
     * Moves the focus onto a control of the card without moving the page, then scrolls the card's body only as far as the control needs to be
     * seen: a card that is clamped to the room there is scrolls its body (the host's one child), and `preventScroll` leaves a control below or
     * above its scrollport clipped. The one way focus moves inside the card, so that the Down arrow and the walking keys cannot differ.
     */
    const focusOn = (control: HTMLElement) => {
      control.focus({ preventScroll: true });
      const body = host.firstElementChild;
      if (
        host.getAttribute('data-ov-clamped') !== 'true' ||
        !(body instanceof windowElement) ||
        !body.contains(control)
      ) {
        return;
      }

      const view = body.getBoundingClientRect();
      const box = control.getBoundingClientRect();
      if (box.top < view.top) {
        body.scrollTop -= view.top - box.top;
      } else if (box.bottom > view.bottom) {
        body.scrollTop += box.bottom - view.bottom;
      }
    };

    const focusControl = (index: number): boolean => {
      const list = controls();
      const control = list[Math.min(Math.max(index, 0), list.length - 1)];
      if (control !== undefined) {
        focusOn(control);
      }

      return list.length > 0;
    };

    /** A trigger a card may open for now: on the page, neither hidden nor inert, and with no dialog open over the page. */
    const allowed = (trigger: Element): boolean =>
      trigger.ownerDocument === doc &&
      trigger.isConnected &&
      trigger.closest('[hidden], [inert]') === null &&
      doc.querySelector('dialog[open]') === null;

    const currentTrigger = ({ trigger, attribute, key }: CardTrigger): boolean =>
      allowed(trigger) &&
      attributeOf(trigger) === attribute &&
      trigger.getAttribute(attribute) === key;

    const stopWatching = () => {
      if (!watching) {
        return;
      }

      watching = false;
      observer?.disconnect();
      doc.removeEventListener('pointerdown', onPointerDown, true);
    };

    /** Forgets the card that waits for its delay. The page is watched only while a card is open or waits, so nothing waits: it is not watched. */
    const cancel = () => {
      clearTimeout(timer);
      timer = undefined;
      pending = null;
      if (state === null) {
        stopWatching();
      }
    };

    const clearGrace = () => {
      clearTimeout(grace);
      grace = undefined;
    };

    /** Something changed that an open or waiting card depends on: end it, and say nothing. */
    const check = () => {
      if (pending !== null && !currentTrigger(pending)) {
        cancel();
      }

      if (state !== null && !currentTrigger(state)) {
        end();
      }
    };

    const watch = () => {
      if (watching) {
        return;
      }

      watching = true;
      doc.addEventListener('pointerdown', onPointerDown, true);
      observer ??= new win.MutationObserver(check);
      observer.observe(doc.documentElement, {
        childList: true,
        subtree: true,
        attributes: true,
        attributeFilter: WATCHED,
      });
    };

    /**
     * Ends the card that is open or waiting. `dismiss` keeps it from coming back for the same hover or focus. Focus that is in the card at that moment goes back to the trigger, or to the
     * control inside it that held the focus when the trigger wraps its link or button; focus that the card's own action moved elsewhere stays where it is.
     */
    function end(dismiss = false) {
      const owner = state?.trigger ?? null;
      const waiting = pending?.trigger ?? null;
      const focusBack = state?.focusBack;
      const inside = host.contains(doc.activeElement);
      if (dismiss && (owner ?? waiting) !== null) {
        dismissed = owner ?? waiting;
        const item = state ?? pending;
        dismissedRest =
          item === null
            ? undefined
            : { key: item.key, entry: state === null ? pendingEntry : state.entry };
      }

      clearGrace();
      clearTimeout(release);
      release = undefined;
      cancel();

      const had = state !== null;
      state = null;
      entered = false;
      announced = false;
      region.textContent = '';
      if (shown) {
        shown = false;
        if (host.isConnected) {
          host.hidePopover();
        }
      }

      host.style.left = '';
      host.style.top = '';
      host.style.maxHeight = '';
      host.removeAttribute('data-placement');
      host.removeAttribute('data-ov-clamped');
      resize?.disconnect();
      stopWatching();
      if (inside && owner instanceof windowElement && owner.isConnected) {
        // A part's own trigger cannot take the focus: the part says where it goes. A trigger that wraps its link or button cannot either: the control inside it that held the focus before the card took it does.
        const wrapped =
          returnTo !== null && returnTo.isConnected && owner.contains(returnTo) ? returnTo : owner;
        (focusBack?.isConnected === true ? focusBack : wrapped).focus({ preventScroll: true });
        // The focus handler may queue the card again for this trigger: ending a card is not a request for another one.
        cancel();
      }

      if (had) {
        notify();
      }
    }

    /** Below the anchor, else above it; the host measures itself first, so its content is already in. */
    function position(anchor: Element) {
      host.style.maxHeight = '';
      host.style.left = '0px';
      host.style.top = '0px';
      const where = place(
        anchor.getBoundingClientRect(),
        { width: host.offsetWidth, height: host.offsetHeight },
        { width: doc.documentElement.clientWidth, height: doc.documentElement.clientHeight },
      );
      host.style.left = `${where.left}px`;
      host.style.top = `${where.top}px`;
      host.setAttribute('data-placement', where.side);
      if (where.maxHeight === undefined) {
        host.removeAttribute('data-ov-clamped');
      } else {
        host.style.maxHeight = `${where.maxHeight}px`;
        host.setAttribute('data-ov-clamped', 'true');
      }
    }

    const settle: HoverCards['settle'] = (announce, name) => {
      const card = state;
      if (card === null) {
        return;
      }

      if (!shown) {
        if (host.isConnected) {
          host.showPopover();
        }

        shown = true;
        // The content of a card changes by itself (what it subscribes to): when its size does, it is placed again.
        if (typeof win.ResizeObserver === 'function') {
          resize ??= new win.ResizeObserver(() => {
            if (state !== null && shown) {
              position(state.anchor);
            }
          });
          resize.observe(host);
        }
      }

      position(card.anchor);
      if (card.entry === 'arrow' && !entered) {
        entered = true;
        focusControl(0);
      }

      if (card.entry === 'focus' && !announced) {
        const actions = controls().length > 0 ? announce : undefined;
        // The card of a part's own item is news to the person whose keyboard rests on the item: nothing else said that a card opened.
        const own = card.attribute === CARD_ATTRIBUTE && card.preview !== undefined;
        const said = (own ? [name, actions] : [actions])
          .filter((part) => part !== undefined && part.trim() !== '')
          .join('. ');
        if (said !== '') {
          announced = true;
          region.textContent = said;
        }
      }
    };

    /** Opens the card now, or says that it cannot be: it changed, was revoked, is not allowed or was dismissed. */
    function open(candidate: Waiting<Preview>, entry: CardEntry): boolean {
      cancel();
      const { trigger: owner, key, attribute } = candidate;
      if (!currentTrigger(candidate) || (owner === dismissed && entry !== 'arrow')) {
        return false;
      }

      const preview =
        attribute === CARD_BINDING_ATTRIBUTE ? getPreview(key) : candidate.resolve?.();
      const local = attribute === CARD_BINDING_ATTRIBUTE || candidate.resolve !== undefined;
      if (local ? preview === undefined : !has(key)) {
        return false;
      }

      // The Down arrow is a request: it brings back a card that was dismissed.
      if (owner === dismissed) {
        dismissed = null;
      }

      clearGrace();
      const card = state;
      if (card?.trigger === owner && card.key === key && card.attribute === attribute) {
        // The card is already showing: a keyboard arrival after a pointer one is how it is announced, and the arrow is how it is entered.
        if (RANK[entry] > RANK[card.entry]) {
          state = { ...card, entry };
          notify();
        }

        return true;
      }

      // Ending the old card cancels what handing its focus back to the trigger queued (it cancels itself): the card opened now is the only one.
      end();
      state = {
        trigger: owner,
        key,
        attribute,
        anchor: owner.closest(ANCHOR) ?? owner,
        entry,
        preview,
        focusBack: candidate.focusBack,
      };
      watch();
      notify();
      return true;
    }

    function delay(candidate: Waiting<Preview>, entry: 'pointer' | 'focus') {
      cancel();
      pending = candidate;
      pendingEntry = entry;
      timer = setTimeout(() => {
        if (pending === candidate) {
          open(candidate, pendingEntry);
        }
      }, OPEN_DELAY_MS);
      watch();
    }

    /** The last rest asked of a virtual trigger, so that `restart` can ask for it again. */
    let latest: {
      readonly candidate: Waiting<Preview>;
      readonly entry: 'pointer' | 'focus';
    } | null = null;

    /** A card that is already showing is replaced at once by the card of the next trigger (no second wait); otherwise the standard delay. */
    function schedule(owner: Element, entry: 'pointer' | 'focus') {
      const showing = state;
      if (owner === showing?.trigger || owner === pending?.trigger) {
        clearGrace();
        if (entry === 'focus') {
          if (owner === showing?.trigger) {
            open(showing, 'focus');
          } else {
            pendingEntry = 'focus';
          }
        }

        return;
      }

      if (owner === dismissed) {
        return;
      }

      const candidate = readTrigger(owner);
      if (candidate === null) {
        return;
      }

      if (showing !== null) {
        open(candidate, entry);
        return;
      }

      if (allowed(owner)) {
        delay(candidate, entry);
      }
    }

    /** Leaving the trigger and the card closes the card after a short grace; a card that the keyboard holds, or the pointer is on, stays. */
    function leave() {
      // The wait of a trigger that the keyboard holds goes on (no other focus event will start it again); the wait of a pointer that merely leaves is given up.
      if (pending !== null && state === null && !keyboardHolds(pending.trigger)) {
        cancel();
      }

      if (state === null) {
        return;
      }

      clearGrace();
      grace = setTimeout(() => {
        grace = undefined;
        const trigger = state?.trigger;
        if (trigger === undefined) {
          return;
        }

        // A trigger that wraps its link or button is held by the focus of that descendant: only the focused element matches :focus-visible.
        const held = keyboardHolds(trigger) || host.contains(doc.activeElement);
        const over = matches(trigger, ':hover') || matches(host, ':hover');
        if (!held && !over) {
          end();
        }
      }, GRACE_MS);
    }

    const onPointerOver = (event: PointerEvent) => {
      const target = elementOf(event);
      if (event.pointerType === 'touch' || target === null) {
        return;
      }

      if (host.contains(target)) {
        clearGrace();
        return;
      }

      const owner = target.closest(TRIGGER);
      if (owner !== null) {
        schedule(owner, 'pointer');
      }
    };

    const onPointerOut = (event: PointerEvent) => {
      const target = elementOf(event);
      if (target === null) {
        return;
      }

      const next = nodeOf(event.relatedTarget);
      const owner = target.closest(TRIGGER);
      // A dismissed trigger stays so while the keyboard still holds it, itself or a control inside it.
      if (
        owner !== null &&
        dismissed === owner &&
        !(next !== null && owner.contains(next)) &&
        !keyboardHolds(owner)
      ) {
        dismissed = null;
      }

      const leavesTrigger =
        owner !== null && !(next !== null && (owner.contains(next) || host.contains(next)));
      const leavesCard =
        host.contains(target) &&
        !(next !== null && (host.contains(next) || state?.trigger.contains(next) === true));
      if (leavesTrigger || leavesCard) {
        leave();
      }
    };

    const onFocusIn = (event: FocusEvent) => {
      const target = elementOf(event);
      if (target === null) {
        return;
      }

      const owner = target.closest(TRIGGER);
      // The control that holds the focus in a trigger is where the focus goes back to when the card has taken it: focus in the card leaves that as it was, focus anywhere else forgets it.
      if (!host.contains(target)) {
        returnTo = owner !== null && target instanceof windowElement ? target : null;
      }

      // The neighbour of what was closed has the focus because it is next, and nobody asked what it is.
      if (owner !== null && target.hasAttribute(INHERITS)) {
        end();
        dismissed = owner;
        return;
      }

      if (owner !== null && matches(target, ':focus-visible')) {
        schedule(owner, 'focus');
        return;
      }

      // Focus went to something that is neither the card nor its trigger: the card has nothing to do with it.
      const showing = state?.trigger ?? null;
      if (showing !== null && !host.contains(target) && !showing.contains(target)) {
        end();
      }
    };

    const onFocusOut = (event: FocusEvent) => {
      const target = elementOf(event);
      const next = nodeOf(event.relatedTarget);
      // Focus that leaves for anything but the card leaves the trigger's control behind (the control the focus arrives in, if it is in a trigger, is remembered by its own focusin).
      // A control of the card that is blurred to nothing leaves it too: the focus may come straight back, and the card needs it when it ends.
      if (next === null ? !host.contains(target) : !host.contains(next)) {
        returnTo = null;
      }

      const out = target?.closest(TRIGGER) ?? null;
      const stays = out !== null && next !== null && out.contains(next);
      if (out !== null && !stays && !matches(out, ':hover')) {
        if (out === dismissed) {
          dismissed = null;
        }

        if (out === pending?.trigger && state === null) {
          cancel();
        }
      }

      const showing = state?.trigger ?? null;
      if (showing === null || (next !== null && (showing.contains(next) || host.contains(next)))) {
        return;
      }

      const hovered = () => matches(showing, ':hover') || matches(host, ':hover');
      if (hovered()) {
        return;
      }

      if (next !== null) {
        end();
        return;
      }

      closeAfterBlur({
        holdsFocus: () => showing.contains(doc.activeElement) || host.contains(doc.activeElement),
        isOpen: () => state?.trigger === showing && !hovered(),
        close: end,
      });
    };

    /** A press anywhere but the card ends it; a press on the trigger ends it for the episode too: the user acts, the card steps aside. */
    const onPointerDown = (event: PointerEvent) => {
      const active = state?.trigger ?? pending?.trigger ?? null;
      const target = elementOf(event);
      if (active === null || (target !== null && host.contains(target))) {
        return;
      }

      end(target !== null && active.contains(target));
    };

    /**
     * A control of the card was used: the card has done its work. It closes once the click has been handled. A control that only opens or closes a part of the card in place (`aria-expanded`: a disclosure, a menu button) has not:
     * the card stays, with the focus where the click put it.
     */
    const onClick = (event: MouseEvent) => {
      const target = elementOf(event);
      if (state === null || target === null || !host.contains(target)) {
        return;
      }

      const control = target.closest(CONTROLS);
      if (control !== null && !control.hasAttribute('aria-expanded')) {
        clearTimeout(release);
        release = setTimeout(() => {
          release = undefined;
          end();
        }, 0);
      }
    };

    const onKeyDown = (event: KeyboardEvent) => {
      const target = elementOf(event);
      // Safari reports the Escape that ends an input-method composition as keyCode 229 with isComposing already false.
      if (target === null || event.isComposing || event.keyCode === 229) {
        return;
      }

      if (event.key === 'Escape' && (state !== null || pending !== null)) {
        // Declarative previews dismiss without taking Escape away from their trigger's commands.
        if (state?.attribute === CARD_ATTRIBUTE) {
          event.preventDefault();
          event.stopPropagation();
        }

        end(true);
        return;
      }

      const bare = !event.shiftKey && !event.altKey && !event.ctrlKey && !event.metaKey;
      if (!host.contains(target)) {
        // The Down arrow on a trigger that asks for it (`data-ov-card-arrow`) is the way into the card from the keyboard. A preview a component bound with `useHoverCard` is entered the same way when its trigger asks; one that does not ask
        // leaves its trigger's keys alone. Enter and Space are the trigger's own commands (a tab selects with them) unless it says, with `data-ov-card-enter`, that it has none and stands only for its card.
        const enters =
          event.key === 'ArrowDown' ||
          ((event.key === 'Enter' || event.key === ' ') &&
            target.hasAttribute(CARD_ENTER_ATTRIBUTE));
        if (enters && bare && target.getAttribute(CARD_ARROW_ATTRIBUTE) === 'down') {
          const candidate = readTrigger(target);
          if (candidate === null) {
            return;
          }

          if (
            state?.trigger === target &&
            state.attribute === candidate.attribute &&
            state.key === candidate.key &&
            shown
          ) {
            event.preventDefault();
            event.stopPropagation();
            entered = true;
            focusControl(0);
          } else if (open(candidate, 'arrow')) {
            event.preventDefault();
            event.stopPropagation();
          }
        }

        return;
      }

      const list = controls();
      if (list.length === 0) {
        return;
      }

      const last = list.length - 1;
      const control = target.closest<HTMLElement>(CONTROLS);
      const at = control === null ? -1 : list.indexOf(control);
      let to: number | null = null;
      if (event.key === 'Tab' && !event.altKey && !event.ctrlKey && !event.metaKey) {
        to = at < 0 ? (event.shiftKey ? last : 0) : at + (event.shiftKey ? -1 : 1);
      } else if (bare && event.key === 'ArrowDown') {
        to = at + 1;
      } else if (bare && event.key === 'ArrowUp') {
        to = at < 0 ? last : at - 1;
      } else if (bare && event.key === 'Home') {
        to = 0;
      } else if (bare && event.key === 'End') {
        to = last;
      }

      if (to !== null) {
        event.preventDefault();
        event.stopPropagation();
        const target = list[(to + list.length) % list.length];
        if (target !== undefined) {
          focusOn(target);
        }
      }
    };

    const onScroll = (event: Event) => {
      const target = elementOf(event);
      const moves = (owner: Element | null) =>
        owner !== null && (event.target === doc || target?.contains(owner) === true);
      if (moves(state?.trigger ?? null)) {
        end();
      } else if (moves(pending?.trigger ?? null)) {
        cancel();
      }
    };

    const onWindowChange = () => {
      end();
    };

    doc.addEventListener('pointerover', onPointerOver);
    doc.addEventListener('pointerout', onPointerOut);
    doc.addEventListener('focusin', onFocusIn);
    doc.addEventListener('focusout', onFocusOut);
    doc.addEventListener('click', onClick, true);
    doc.addEventListener('scroll', onScroll, true);
    win.addEventListener('keydown', onKeyDown, true);
    win.addEventListener('resize', onWindowChange);
    win.addEventListener('blur', onWindowChange);
    bound = {
      settle,
      close: end,
      track: (owner, request) => {
        const alive = pending?.trigger === owner || state?.trigger === owner;
        if (request === 'leave') {
          // The item was left: what was dismissed on it is over, and the next rest of it is a new one.
          if (dismissed === owner) {
            dismissed = null;
          }

          if (alive) {
            leave();
          }

          return;
        }

        if (request === 'cancel') {
          if (alive) {
            end();
          }

          return;
        }

        if (request === 'restart') {
          const again = latest;
          if (alive && again?.candidate.trigger === owner && allowed(owner)) {
            end();
            delay(again.candidate, again.entry);
          }

          return;
        }

        const candidate = readTrigger(owner);
        if (candidate?.attribute !== CARD_ATTRIBUTE || !allowed(owner)) {
          return;
        }

        // The part reports the start of a rest, not every movement inside the item: the item that waits or shows goes on (the pointer came back from its card).
        const showing = state;
        if (showing?.trigger === owner && showing.key === candidate.key) {
          clearGrace();
          if (RANK[request.entry] > RANK[showing.entry]) {
            state = { ...showing, entry: request.entry };
            notify();
          }

          return;
        }

        if (pending?.trigger === owner && pending.key === candidate.key) {
          if (request.entry === 'focus') {
            pendingEntry = 'focus';
          }

          return;
        }

        if (dismissed === owner) {
          // The rest of the item that was dismissed, reached the same way, is the one the person closed: the focus that the card gave back to the part's ring does not ask for the card again.
          if (dismissedRest?.key === candidate.key && dismissedRest.entry === request.entry) {
            return;
          }

          dismissed = null;
        }

        if (state !== null) {
          end();
        }

        latest = {
          candidate: { ...candidate, resolve: request.resolve, focusBack: request.focusBack },
          entry: request.entry,
        };
        delay(latest.candidate, request.entry);
      },
      checkPending: () => {
        if (
          pending?.attribute === CARD_ATTRIBUTE &&
          pending.resolve === undefined &&
          !has(pending.key)
        ) {
          cancel();
        }
      },
      bindingChanged: (key, preview) => {
        if (
          preview === undefined &&
          pending?.attribute === CARD_BINDING_ATTRIBUTE &&
          pending.key === key
        ) {
          cancel();
        }

        if (state?.attribute === CARD_BINDING_ATTRIBUTE && state.key === key) {
          if (preview !== undefined) {
            state = { ...state, preview };
            notify();
          } else {
            end();
          }
        }
      },
    };

    return () => {
      end();
      resize?.disconnect();
      doc.removeEventListener('pointerover', onPointerOver);
      doc.removeEventListener('pointerout', onPointerOut);
      doc.removeEventListener('focusin', onFocusIn);
      doc.removeEventListener('focusout', onFocusOut);
      doc.removeEventListener('click', onClick, true);
      doc.removeEventListener('scroll', onScroll, true);
      win.removeEventListener('keydown', onKeyDown, true);
      win.removeEventListener('resize', onWindowChange);
      win.removeEventListener('blur', onWindowChange);
      bound = null;
      attached.delete(doc);
    };
  };

  return {
    subscribe: (listener) => addListener(listeners, listener),
    getSnapshot: () => state,
    setAvailability: (next) => {
      has = next;
      bound?.checkPending();
    },
    bindingChanged: (key, preview) => {
      bound?.bindingChanged(key, preview);
    },
    track: (trigger, request) => {
      bound?.track(trigger, request);
    },
    attach,
    settle: (announce, name) => {
      bound?.settle(announce, name);
    },
    close: () => {
      bound?.close();
    },
  };
}
