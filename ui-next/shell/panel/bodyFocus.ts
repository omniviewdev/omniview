import type { PanelStore, SessionId } from '../core/panel';

// Where the keyboard goes when a session's body comes on screen (ch16 S116 and S116a; the mock's `focusPanel`).
//
// An ASK is what a press means, said once: "this body is on screen because I asked for it, so it takes the keys".
// Whoever asks can rarely focus at the moment of the press: the panel is not drawn yet (⌘J opens it), the emulator's
// chunk is still loading, a stream has not been made yet. So the ask is kept per store and session and served by
// whoever draws the body, on the first moment it can take the keys: `TerminalBody` when its screen is there and its
// process runs, `LogsBody` when its view is on screen, `focusAfterOpen` once the panel itself is drawn.
//
// What is NOT an ask: a session that came back by itself. The panel restored from the last run (A23), a terminal
// adopted from another window and a stream a reload left are shown, not asked for, so the keyboard stays where it
// was: an action the person did not take never moves their focus.
//
// An ask is spent when it is served, when its session goes, and when the panel is hidden: nothing waits with the
// keyboard for a body that may never come back. And the newest press wins: asking for another body retires this
// panel's earlier asks, so a body that is slow to load cannot take the keyboard back from the session the person
// chose after it.

const PANEL = '[data-shell-region="panel"]';
const ISLAND = '[data-shell-region="island"]';
const PANEL_BODY = '[data-shell-part="panelBody"]';
const PANE_BODY = `${PANEL_BODY}[data-session-id]`;

/** What the keys belong to while they are being typed or a surface is open in front: a panel that opens takes none of them. */
const IN_USE = ['input', 'textarea', 'select', '[contenteditable]', '[role="dialog"]', '[role="alertdialog"]', '[role="menu"]', '[role="listbox"]', '[role="combobox"]', '[popover]', '[role="searchbox"]'].join(', ');

/** A body that takes the keyboard through an API of its own instead of by focusing one of its elements: the emulator in `TerminalBody`, which has to be told, not clicked. */
const OWNS = '[data-shell-keyboard="own"]';

/**
 * Where the keyboard goes inside a body, in the order the bodies agree on: what the body marks with `data-shell-focus`,
 * the terminal emulator's input, the kit's log list, then the first control the body has. A body that takes the keys
 * through its own API (the emulator) is asked to by `takeBodyFocus` and calls it there.
 */
const KEYBOARD: readonly string[] = ['[data-shell-focus]', '.xterm-helper-textarea', '[data-ov-part="log-list"]', 'button, [tabindex="0"], textarea, input'];

/**
 * The asks that are waiting, one set per panel model — not per module: a window's asks must not outlive it or reach another window's panel.
 * The key is the model's own `getSnapshot`, not the store object: the Terminal tool hands the shell a store that guards the closes (`terminal/closeGuard.ts`), and that wrapper is a copy of the
 * model's object with one method replaced. The registry asks over the model it was made with and the shell serves over the guarded copy, so the copy of a function that reads the model is the one
 * thing both hold.
 */
const asks = new WeakMap<PanelStore['getSnapshot'], Set<SessionId>>();

/** The bodies watching this panel's asks, so a body that is already drawn and running learns of an ask that arrives after its own effect has run. */
const listeners = new WeakMap<PanelStore['getSnapshot'], Set<() => void>>();

/** How often this panel's asks changed: the value a body subscribes to (`subscribeBodyFocus`), which changes on every ask, take, drop and clear. */
const generations = new WeakMap<PanelStore['getSnapshot'], number>();

/** How often this panel's asks changed, for a body to read on each render. */
export function bodyFocusGeneration(store: PanelStore): number {
  return generations.get(store.getSnapshot) ?? 0;
}

/** The asks of the panel this store reads. */
const asksOf = (store: PanelStore): Set<SessionId> | undefined => asks.get(store.getSnapshot);

/** Watches the panel's asks. A body that is drawn, ready and running has no effect left to run when a later press asks for it, so it re-reads its own ask here (`pendingBodyFocus`) and takes the keys when one lands. */
export function subscribeBodyFocus(store: PanelStore, onChange: () => void): () => void {
  let watching = listeners.get(store.getSnapshot);
  if (watching === undefined) {
    watching = new Set();
    listeners.set(store.getSnapshot, watching);
  }

  watching.add(onChange);
  return () => {
    watching?.delete(onChange);
  };
}

/** Tells the bodies of this panel that its asks changed, and counts the change: a body reads the count, because a take that spends an ask changes no other state, so a level would look unchanged to the next ask. */
function notifyBodyFocus(store: PanelStore): void {
  const key = store.getSnapshot;
  generations.set(key, (generations.get(key) ?? 0) + 1);
  for (const one of listeners.get(key) ?? []) {
    one();
  }
}

/**
 * Whether the keyboard is somewhere the panel may take it: nowhere in particular (a click on the page), inside the panel itself (its tabs, its `+`, a body), or on the page but not in use —
 * a field being typed in, a surface open in front (a dialog, a menu, a picker) or the inspector's are the person's, and an action elsewhere must not cut them short.
 */
export function focusIsFree(): boolean {
  const active = document.activeElement;
  if (active === null || active === document.body || active.closest(PANEL) !== null) {
    return true;
  }

  return active.closest(ISLAND) !== null && !active.matches(IN_USE) && !active.closest(IN_USE);
}

/** The element of a body that takes the keys, or null when the body has nothing that can. */
export function keyboardOfBody(body: HTMLElement): HTMLElement | null {
  for (const selector of KEYBOARD) {
    const found = body.querySelector<HTMLElement>(selector);
    if (found !== null) {
      return found;
    }
  }

  return null;
}

/** The slot a session's body is drawn in, or null while it is not drawn. */
const bodySlot = (session: SessionId): HTMLElement | null => [...document.querySelectorAll<HTMLElement>(PANE_BODY)].find((one) => one.getAttribute('data-session-id') === session) ?? null;

/** Whether the keyboard is inside a session's body: a body that took the keys through an API of its own (the emulator) holds them, and the panel's stop must not take them back. The panel's own controls (its tabs, its `+`, its toggle) are not a body, and holding them is not an answer. */
export function keysInBody(): boolean {
  return document.activeElement instanceof Element && document.activeElement.closest(PANEL_BODY) !== null;
}

/** Puts the keyboard on the element of a drawn body that takes them. False when it has none, or the browser will not give them (a hidden slot takes no focus). */
function keysInto(body: HTMLElement): boolean {
  const target = keyboardOfBody(body);
  target?.focus();
  return target !== null && document.activeElement === target;
}

/** Puts the keyboard in a body that is drawn, by its own rule. False when it is not drawn or has nothing that takes the keys. */
export function focusBody(session: SessionId): boolean {
  const slot = bodySlot(session);
  return slot !== null && keysInto(slot);
}

/** Whether an ask is waiting: for one session, or for any session of this panel when none is named. */
export function pendingBodyFocus(store: PanelStore, session?: SessionId): boolean {
  const waiting = asksOf(store);
  if (waiting === undefined || waiting.size === 0) {
    return false;
  }

  return session === undefined || waiting.has(session);
}

/**
 * Whether a body may take the keys now: an ask is waiting for it and the focus is somewhere the panel may take.
 * This spends the ask, so it answers once: a body that is drawn again (a count that changed, a body that comes back)
 * does not take the keyboard from where the person put it.
 */
export function takeBodyFocus(store: PanelStore, session: SessionId): boolean {
  const waiting = asksOf(store);
  if (waiting === undefined || !waiting.has(session) || !focusIsFree()) {
    return false;
  }

  waiting.delete(session);
  notifyBodyFocus(store);
  return true;
}

/** Lets go of a waiting ask: its session is gone, or the panel that would have shown it is hidden. */
export function dropBodyFocus(store: PanelStore, session: SessionId): void {
  if (asksOf(store)?.delete(session) === true) {
    notifyBodyFocus(store);
  }
}

/** Lets go of every ask of a panel: it is hidden, and a body that is not drawn takes no keys later. */
export function clearBodyFocus(store: PanelStore): void {
  const waiting = asksOf(store);
  if (waiting !== undefined && waiting.size > 0) {
    waiting.clear();
    notifyBodyFocus(store);
  }
}

/**
 * Notes that a session's body is wanted for the keyboard: what a press that opened the session, chose its tab or brought its tool on screen does. The keys are taken now when the body is drawn and
 * nothing else holds them; when it is not drawn yet the ask waits, and the body takes the keys on the commit that draws it (its own effect calls `takeBodyFocus`), or the moment one lands if the body
 * is already drawn and running (`subscribeBodyFocus`). The newest press wins: a new ask retires the panel's earlier ones, so a body that is still loading cannot take the keyboard back from the
 * session chosen after it. An ask is let go when its session closes or the panel hides, so nothing waits on a body that never comes.
 */
export function askBodyFocus(store: PanelStore, session: SessionId): void {
  const waiting = asksOf(store);
  if (waiting === undefined) {
    asks.set(store.getSnapshot, new Set([session]));
  } else {
    waiting.clear();
    waiting.add(session);
  }

  notifyBodyFocus(store);

  // Nothing more is waited for here: the body takes the keys on the commit that draws it (its own effect calls `takeBodyFocus`), which is where a body that is not drawn yet becomes drawn.
  serveBodyFocus(store, session);
}

/**
 * Serves a waiting ask for a body that is drawn: the focus goes in and the ask is spent. False when nothing waits,
 * the focus belongs elsewhere, or the body is not there (yet): the ask stays, and whoever draws the body serves it.
 */
export function serveBodyFocus(store: PanelStore, session: SessionId): boolean {
  // A body that takes the keys through its own API (the emulator) is the only one that can serve its ask: putting them on one of its buttons would spend the ask on the wrong thing.
  const slot = bodySlot(session);
  const served = slot !== null && slot.querySelector(OWNS) === null ? slot : null;
  if (served === null || !pendingBodyFocus(store, session) || !focusIsFree()) {
    return false;
  }

  if (!keysInto(served)) {
    return false;
  }

  dropBodyFocus(store, session);
  return true;
}

/** The session on screen of the tool on screen, or null when the panel shows no session (no tool, or a tool whose body is drawn by the host). */
const shownSessionOf = (store: PanelStore): SessionId | null => {
  const state = store.getSnapshot();
  const shown = store.selectors.shown(state);
  return shown === null ? null : store.selectors.activeSession(state, shown.tool);
};

/**
 * What opening the panel, or bringing a tool on screen, does with the keyboard: the body of the session on screen takes it (that is what opening them is for), and the panel's own `stop` — its tool on
 * screen — takes it when no body does, so the window is never left without one. Each is tried now, then once React has drawn the region and the body (a microtask), then once more on the next frame:
 * a body drawn by that commit serves its own ask (`takeBodyFocus`) and is found here by `keysInBody`. An ask a body could not take yet (an emulator still loading) stays waiting after all this, and the
 * body takes the keyboard the moment it can.
 */
export function askShownBodyFocus(store: PanelStore, stop?: () => boolean): void {
  /** One try of the whole panel: the body's keys first, then the stop's. True when the keyboard is somewhere in the panel now, false while the region is not drawn. */
  const tryOnce = (): boolean => {
    const session = shownSessionOf(store);
    if (session !== null) {
      askBodyFocus(store, session);
      if (serveBodyFocus(store, session)) {
        return true;
      }
    }

    return keysInBody() || (stop?.() ?? true);
  };

  if (tryOnce()) {
    return;
  }

  queueMicrotask(() => {
    if (!tryOnce()) {
      requestAnimationFrame(() => {
        tryOnce();
      });
    }
  });
}
