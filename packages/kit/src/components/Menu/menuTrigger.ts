import type { PointerEvent } from 'react';

/**
 * How a trigger opens its menu. `dropdown`: a click, Enter, Space or the vertical arrows open it below the trigger. `context`: a right click, the Menu key or Shift F10 open it at the pointer or
 * the trigger. `flyout`: a menu button that opens beside its trigger, in a column of triggers (a collapsed navigation): a click, Enter, Space or the arrow that points away from the column open it
 * with the focus on its first item; resting the pointer on the trigger opens it after a short delay without moving the focus, and it closes when the pointer has left the trigger and the menu
 * for a moment. The vertical arrows stay the column's. The pointer is followed by the handlers `menuTrigger` returns for this mode: the element they are spread on must pass them through.
 */
export type MenuTriggerMode = 'dropdown' | 'context' | 'flyout';

export type MenuTriggerAttributes = {
  readonly 'data-ov-menu': string;
  readonly 'data-ov-menu-key'?: string;
  readonly 'data-ov-menu-mode': MenuTriggerMode;
  readonly 'aria-haspopup'?: 'menu';
};

/** What a `flyout` trigger carries besides its attributes: the handlers that follow the pointer. */
export type MenuFlyoutTriggerAttributes = MenuTriggerAttributes & {
  readonly onPointerOver: (event: PointerEvent<HTMLElement>) => void;
  readonly onPointerMove: (event: PointerEvent<HTMLElement>) => void;
  readonly onPointerLeave: (event: PointerEvent<HTMLElement>) => void;
};

/** The pointer is over `target` (or left a flyout trigger: `null`), at this point. */
export type MenuHover = (target: EventTarget | null, x: number, y: number) => void;

/** The mounted `MenuHost` of each document: how a flyout trigger's handlers reach it without a context or a document listener. */
export const menuHosts = new WeakMap<Document, MenuHover>();

function pointerAt(event: PointerEvent<HTMLElement>) {
  if (event.pointerType !== 'touch') {
    menuHosts.get(event.currentTarget.ownerDocument)?.(event.target, event.clientX, event.clientY);
  }
}

function pointerLeft(event: PointerEvent<HTMLElement>) {
  if (event.pointerType !== 'touch') {
    menuHosts.get(event.currentTarget.ownerDocument)?.(null, event.clientX, event.clientY);
  }
}

const FLYOUT_HANDLERS = {
  onPointerOver: pointerAt,
  onPointerMove: pointerAt,
  onPointerLeave: pointerLeft,
};

/**
 * Mark a control for the document's `MenuHost`. The context key identifies a record, not a row element: use its stable ID even in a virtual list.
 * A context trigger needs to be focusable for keyboard use; the helper never sets `tabIndex`. Use `data-ov-menu-label` for a separate popup name.
 * Pointer opens on the menu itself unless `data-ov-menu-pointer-focus="first"` is set on the trigger.
 */
export function menuTrigger(
  id: string,
  contextKey: string | undefined,
  mode: 'flyout',
): MenuFlyoutTriggerAttributes;
export function menuTrigger(
  id: string,
  contextKey?: string,
  mode?: Exclude<MenuTriggerMode, 'flyout'>,
): MenuTriggerAttributes;
export function menuTrigger(
  id: string,
  contextKey?: string,
  mode: MenuTriggerMode = 'dropdown',
): MenuTriggerAttributes {
  return {
    'data-ov-menu': id,
    ...(contextKey === undefined ? {} : { 'data-ov-menu-key': contextKey }),
    'data-ov-menu-mode': mode,
    ...(mode === 'context' ? {} : { 'aria-haspopup': 'menu' }),
    ...(mode === 'flyout' ? FLYOUT_HANDLERS : {}),
  };
}
