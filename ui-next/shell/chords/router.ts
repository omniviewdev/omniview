import { useEffectEvent, useLayoutEffect } from 'react';
import {
  chordFromEvent,
  ignoresChord,
  isHostChord,
  platformOf,
  type Platform,
} from '../core/chords';
import { isPageSearchKey, type Keymap } from '../core/keymap/keymap';
import { isNativeWindow } from '../core/native';
import { keymapOf } from './bindings';

// Keep the DOM phase as well as the priority. Terminal clear must beat the palette,
// a panel session owns Close before the tab strip, and widgets get the last word
// before the shell's bubbling commands. Registration order has no meaning.
//
// A route does not match a chord itself: it asks the window's keymap (`../core/keymap/keymap.ts`, `Keymap.route`) for the commands of its contexts and runs what it is told. There is no other
// dispatcher and no other listener: one `keydown` listener for each phase, here. To make a host command bindable, give it a palette id (`plugins/host/palette/palette.ts`); add a row to
// `internal/keymap/schemes/omniview.json` only if it has a default chord, and a route here only if it needs a phase of its own.
const PHASE = {
  'terminal-clear': 'window-capture',
  settings: 'window-capture',
  palette: 'window-capture',
  slots: 'window-capture',
  zoom: 'window-capture',
  panel: 'document-capture',
  regions: 'document-bubble',
  tabs: 'document-bubble',
  places: 'document-bubble',
  'settings-window': 'document-bubble',
  'slots-escape': 'window-bubble',
  actions: 'window-bubble',
} as const;
type Route = keyof typeof PHASE;
type Phase = (typeof PHASE)[Route];
const ORDER = Object.keys(PHASE) as Route[];

export type ChordContext = {
  readonly platform: Platform;
  readonly nativeWindow: boolean;
  readonly target: Element | null;
  /** The window's keymap now: the defaults and what the person chose. */
  readonly keymap: Keymap;
};
type Handler = (event: KeyboardEvent, context: ChordContext) => void;
type Registration = { readonly handle: Handler; readonly open: (() => boolean) | undefined };
type Register = (name: Route, handle: Handler, open?: () => boolean) => () => void;
type Modal = 'settings' | 'palette' | 'other';

const RECORDER = '[data-shell-chord-capture]';
const MODAL_LAYER = 'dialog[open], [aria-modal="true"]';
const SETTINGS_LAYER = '[data-settings-part="sheet"]';
const PALETTE_LAYER = '[data-palette-part="scrim"]';
const INACTIVE_LAYER = '[hidden], [inert]';
/** What keeps every key of what is in it: it uses them itself, or is open above the page. */
const KEEPER = [
  'textarea',
  '[contenteditable]:not([contenteditable="false"])',
  '[role="menu"]',
  '[role="listbox"]',
  '[popover]',
  '[data-ov-editor-input]',
  '[data-ov-editor-diff]',
  '.monaco-editor',
  '.cm-editor',
  '[hidden]',
  '[inert]',
].join(', ');
/** A terminal takes its keys in a text area: an `input` beside its screen is its find field, a field as any other. */
const TERMINAL = '.xterm, [data-shell-part="terminalBody"], [data-shell-part="terminalScreen"]';
const WIDGET = `input, select, [role="textbox"], [role="searchbox"], [role="combobox"], ${TERMINAL}, ${KEEPER}`;

/** A code editor: the application's own chords are its even here (`Keymap.takesFromEditor`). */
const EDITOR = '[data-ov-editor-input], [data-ov-editor-diff], .monaco-editor, .cm-editor';

/** Where every key that is no host chord is typed. */
const TYPED = `${EDITOR}, .xterm, [data-shell-part="terminalBody"], [data-shell-part="terminalScreen"]`;

/** ⌥⌘A of a Mac, the key of the list in which several places are ticked: of the new frame alone, so it is in no keymap, and what a person bound to it comes first. */
export const isSeveralKey = (event: KeyboardEvent, scope: Window): boolean =>
  event.code === 'KeyA' &&
  event.metaKey &&
  event.altKey &&
  !event.ctrlKey &&
  !event.shiftKey &&
  platformOf(scope.navigator) === 'mac';

/** The event originates inside this widget, possibly below a shadow boundary. */
export function withinChordTarget(target: Element | null, selector: string): boolean {
  for (let element = target; element !== null;) {
    if (element.closest(selector) !== null) {
      return true;
    }

    const root = element.getRootNode();
    element = root instanceof ShadowRoot ? root.host : null;
  }

  return false;
}

/** What has the keyboard, inside an open shadow root too. */
export function focusOf(doc: Document): Element | null {
  let focus = doc.activeElement;
  for (;;) {
    const inner = focus?.shadowRoot?.activeElement;
    if (inner === undefined || inner === null) {
      return focus;
    }

    focus = inner;
  }
}

function modalOf(
  doc: Document,
  routes: ReadonlyMap<Route, Registration>,
  path: readonly EventTarget[],
): Modal | undefined {
  // Document selectors do not enter shadow roots. The composed path includes
  // shadow dialogs even when their focused control is slotted light DOM.
  if (path.some((node) => node instanceof ShadowRoot)) {
    for (const node of path) {
      if (
        node instanceof Element &&
        node.matches(MODAL_LAYER) &&
        node.getRootNode() instanceof ShadowRoot &&
        !withinChordTarget(node, INACTIVE_LAYER)
      ) {
        return 'other';
      }
    }
  }

  let modal: Modal | undefined =
    routes.get('settings')?.open?.() === true
      ? 'settings'
      : routes.get('palette')?.open?.() === true
        ? 'palette'
        : undefined;
  for (const layer of doc.querySelectorAll(MODAL_LAYER)) {
    if (layer.closest(INACTIVE_LAYER) !== null) {
      continue;
    }

    if (layer.matches(SETTINGS_LAYER)) {
      modal = 'settings';
    } else if (layer.matches(PALETTE_LAYER)) {
      modal ??= 'palette';
    } else {
      return 'other';
    }
  }

  return modal;
}

function createRouter(scope: Window): Register {
  const routes = new Map<Route, Registration>();
  const watchers = new Map<Phase, () => void>();
  const doc = scope.document;

  const watch = (phase: Phase): (() => void) => {
    const ordered = ORDER.filter((route) => PHASE[route] === phase);
    const capture = phase.endsWith('capture');
    const source: Window | Document = phase.startsWith('window') ? scope : doc;
    const keydown = (event: KeyboardEvent): void => {
      if (ignoresChord(event)) {
        return;
      }

      // A key that nothing in the window is bound to, with the modifiers it is pressed with, is no route's: it costs one lookup, with no path to read and no document to query.
      const keymap = keymapOf(scope);
      const bound = keymap.binds(event);
      const several = !bound && routes.has('places') && isSeveralKey(event, scope);
      if (!bound && !several && !isPageSearchKey(event)) {
        return;
      }

      const path = event.composedPath();
      const origin = path[0];
      const target = origin instanceof Element ? origin : focusOf(doc);
      if (withinChordTarget(target, RECORDER)) {
        return;
      }

      const inWidget = withinChordTarget(target, WIDGET);
      if (phase === 'window-bubble') {
        if (event.key === 'Escape') {
          if (!routes.has('slots-escape')) {
            return;
          }
        } else if (!routes.has('actions') || event.repeat || target !== focusOf(doc) || inWidget) {
          // A widget that moved the focus during this press must not invoke an
          // action on the newly focused target.
          return;
        }
      }

      const modal = modalOf(doc, routes, path);
      if (modal !== undefined && phase !== 'window-capture') {
        return;
      }

      const platform = platformOf(scope.navigator);
      const nativeWindow = isNativeWindow(scope);
      const context = { target, platform, nativeWindow, keymap };
      // A terminal, an editor and a text field take every key but the host's own (the header of `../core/keymap/keymap.ts`): in every phase, a route leaves them what a person bound that is not a host chord (^D is
      // the terminal's, and J or Alt+N is typed, whatever Next Tab was given). The terminal's own clear is the one route that is for them.
      // A code editor keeps less: the application's own chords are taken from it (the person's too), as the editor's engine is told to hold nothing on them.
      // A field of one line on the page keeps all but Back and Forward (`Keymap.takesFromField`).
      const widgetKeys =
        inWidget &&
        !(several && !withinChordTarget(target, TYPED)) &&
        !isHostChord(chordFromEvent(event, platform) ?? '') &&
        !(withinChordTarget(target, EDITOR) && keymap.takesFromEditor(event)) &&
        !(
          target?.matches('input') === true &&
          keymap.takesFromField(event) &&
          !withinChordTarget(target, KEEPER)
        );
      for (const name of ordered) {
        // Settings opens in search. Its remapped window shortcut must still work there,
        // without claiming printable keys, editor shortcuts or a field's handled Escape.
        const windowShortcut =
          name === 'settings-window' &&
          (event.ctrlKey || event.metaKey) &&
          target?.matches('[data-settings-part="search"]');
        // The text size is the window's, not the page's: it is zoomed behind a dialog too.
        if (
          (modal !== undefined && name !== modal && name !== 'zoom') ||
          (name === 'actions' && event.key === 'Escape') ||
          (widgetKeys && name !== 'terminal-clear' && !windowShortcut)
        ) {
          continue;
        }

        routes.get(name)?.handle(event, context);
        if (event.defaultPrevented) {
          return;
        }
      }

      // Settings and Search claim the browser default for their old tab/panel chords. The native New Terminal accelerator and dialog-local keys stay free, and so does every key a text
      // entry takes: the field of an open palette or of Settings types a chord with no modifier that a person bound, as every other field does (`widgetKeys` is the one rule).
      if (
        !widgetKeys &&
        (modal === 'settings' || modal === 'palette') &&
        (keymap.blocks(event) ||
          (modal === 'settings' && keymap.route('palette', event) !== undefined))
      ) {
        event.preventDefault();
      }
    };

    source.addEventListener('keydown', keydown as EventListener, capture);
    return () => {
      source.removeEventListener('keydown', keydown as EventListener, capture);
    };
  };

  return (name: Route, handle: Handler, open?: () => boolean): (() => void) => {
    const entry = { handle, open };
    const phase = PHASE[name];
    routes.set(name, entry);
    if (!watchers.has(phase)) {
      watchers.set(phase, watch(phase));
    }

    return () => {
      if (routes.get(name) !== entry) {
        return;
      }

      routes.delete(name);
      if (ORDER.some((route) => PHASE[route] === phase && routes.has(route))) {
        return;
      }

      watchers.get(phase)?.();
      watchers.delete(phase);
    };
  };
}

const routers = new WeakMap<Window, Register>();

/** Register one host route in this window; the last route in each phase releases its listener. */
export function registerChordRoute(
  scope: Window,
  name: Route,
  handle: Handler,
  open?: () => boolean,
): () => void {
  let router = routers.get(scope);
  if (router === undefined) {
    router = createRouter(scope);
    routers.set(scope, router);
  }

  return router(name, handle, open);
}

export function useChordRoute(
  name: Route,
  handle: Handler,
  { open, enabled = true }: { readonly open?: () => boolean; readonly enabled?: boolean } = {},
): void {
  const dispatch = useEffectEvent(handle);
  const isOpen = useEffectEvent(() => open?.() === true);
  useLayoutEffect(() => {
    if (!enabled) {
      return undefined;
    }

    return registerChordRoute(
      window,
      name,
      (event, context) => {
        dispatch(event, context);
      },
      () => isOpen(),
    );
  }, [name, enabled]);
}
