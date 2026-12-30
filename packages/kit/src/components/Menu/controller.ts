import { fadeOut } from '../../shared/fadeOut';
import { closeAfterBlur } from '../../shared/closeAfterBlur';
import { whenWindowLeft } from '../../shared/usedElsewhere';
import { menuHosts, type MenuTriggerMode } from './menuTrigger';
import {
  type MenuSubmenu,
  buildMenu,
  type MenuDefinition,
  type MenuItem,
  type MenuModel,
  type MenuRegistry,
  type MenuRow,
  type MenuSource,
} from './items';
import { addListener } from '../../shared/listen';

const MENU = 'data-ov-menu';
const MODE = 'data-ov-menu-mode';
const KEY = 'data-ov-menu-key';
const ITEM = '[data-ov-menu-item]';
const POPUP = '[data-ov-menu-popup]';
const OVERLAY = 'dialog[open], [popover]';
const NATIVE_EDIT = 'input, textarea, select, [contenteditable]';
const ROW = 'tr, li, [role="row"], [role="option"], [role="listitem"]';
const HOVER_DELAY = 250;
/** How long a flyout the pointer opened stays after the pointer left its trigger and its menu: the time to cross the gap between them. */
const FLYOUT_CLOSE_DELAY = 300;
const NATIVE_BUTTON_INPUTS: Readonly<Record<string, true>> = {
  button: true,
  submit: true,
  reset: true,
  image: true,
};
const TYPE_TIMEOUT = 700;
const SCOPE_TOKENS = ['data-ov-theme', 'data-ov-density'] as const;

/** Where a box is: its four edges. */
type Edges = Pick<DOMRectReadOnly, 'left' | 'top' | 'right' | 'bottom'>;

type Trigger = {
  readonly element: HTMLElement;
  readonly id: string;
  readonly mode: MenuTriggerMode;
  readonly key: string | null;
  /** Opened by code (`openAt`): the element carries no trigger attributes of its own. */
  readonly asked?: true | undefined;
};

type Focus = 'first' | 'last' | 'panel' | 'none';

type Position =
  | { readonly kind: 'trigger'; readonly element: HTMLElement }
  | { readonly kind: 'point'; readonly x: number; readonly y: number }
  | {
      readonly kind: 'branch';
      readonly row: HTMLButtonElement;
      readonly panel: HTMLDivElement;
      readonly parentIndex: number;
    };

export type MenuLevel = {
  readonly id: string;
  readonly epoch: number;
  readonly depth: number;
  readonly position: Position;
  readonly focus: Focus;
  readonly model: MenuModel;
  readonly label: string;
};

export type MenuView = {
  readonly mount: HTMLElement;
  readonly ownerId: string;
  readonly rtl: boolean;
  readonly mode: MenuTriggerMode;
  readonly levels: readonly MenuLevel[];
};

export type MenuController = {
  readonly attach: (portal: HTMLDivElement) => () => void;
  readonly subscribe: (listener: () => void) => () => void;
  readonly snapshot: () => MenuView | null;
  readonly setMenus: (menus: MenuRegistry | undefined) => void;
  readonly register: (id: string, definition: MenuDefinition) => () => void;
  /** Opens the menu `id` at `element` for `key`, as a press on a trigger does: for a button whose press acts, and needs a menu only when it cannot. A second call for the same element closes it. */
  readonly openAt: (element: HTMLElement, id: string, key?: string) => void;
  readonly invalidate: (id: string) => void;
  readonly attachPanel: (level: MenuLevel, element: HTMLDivElement) => () => void;
  /** Where the root level's trigger is while the menu is laid out against it: the box the panel measured, or, for a menu that opens at a point, the one the controller reads. A scroll that leaves it there does not dismiss the menu. */
  readonly anchor: (level: MenuLevel, edges: Edges | undefined) => void;
  readonly panelReady: (level: MenuLevel, upward: boolean) => void;
  readonly panelBlur: (level: MenuLevel) => void;
  readonly keyDown: (level: MenuLevel, event: KeyboardEvent) => boolean;
  readonly pointerMove: (level: MenuLevel, row: MenuRow | undefined, x: number, y: number) => void;
  /** `into` is what the pointer left for. */
  readonly pointerLeave: (level: MenuLevel, into?: EventTarget | null) => void;
  readonly select: (level: MenuLevel, row: MenuRow, byKey: boolean) => void;
};

type Session = {
  readonly trigger: Trigger;
  readonly invoker: HTMLElement;
  readonly region: HTMLElement | null;
  readonly overlay: HTMLElement | null;
  view: MenuView;
  contextKeyTime: number | undefined;
  disconnect: () => void;
  pendingSource: MenuSource | undefined;
  anchored: Edges | undefined;
  focusBeforeUpdate?: HTMLElement;
  rowBeforeUpdate?: number | undefined;
  dismiss?: (selected?: MenuRow) => void;
  /** A flyout the pointer opened and nothing else has claimed: it closes when the pointer leaves its trigger and its menu. A click on the trigger or a key keeps it. */
  hovered?: boolean;
  /** What had the focus when the menu opened, or null for none: where a flyout the pointer opened gives the focus back, for the pointer put it on a row. */
  readonly origin: HTMLElement | null;
};

type Panel = {
  readonly level: MenuLevel;
  readonly element: HTMLDivElement;
  readonly buttons: NodeListOf<HTMLButtonElement>;
  prefix: string;
  typedAt: number;
};

/** What takes no menu: a control that is disabled. One that only says so (`aria-disabled`) still has the menu of the thing that it stands for: a right click asks nothing of the control. */
const shutFor = (mode: MenuTriggerMode): string =>
  mode === 'context' ? ':disabled' : ':disabled, [aria-disabled="true"]';

function triggerAt(target: EventTarget | null, mode: MenuTriggerMode): Trigger | null {
  if (!(target instanceof Element) || target.closest(POPUP) !== null) {
    return null;
  }

  const element = target.closest(`[${MENU}][${MODE}="${mode}"]`);
  if (!(element instanceof HTMLElement) || element.matches(shutFor(mode))) {
    return null;
  }

  const id = element.getAttribute(MENU);
  return id !== null ? { element, id, mode, key: element.getAttribute(KEY) } : null;
}

function isLive({ element, id, mode, key, asked }: Trigger): boolean {
  return (
    element.isConnected &&
    (asked === true ||
      (element.getAttribute(MENU) === id &&
        element.getAttribute(MODE) === mode &&
        element.getAttribute(KEY) === key)) &&
    !element.matches(shutFor(mode)) &&
    element.closest('[hidden], [inert], dialog:not([open])') === null
  );
}

function hasLiveTrigger({ trigger, overlay }: Session): boolean {
  return isLive(trigger) && trigger.element.closest(OVERLAY) === overlay;
}

function sameTrigger(left: Trigger, right: Trigger): boolean {
  return (
    left.element === right.element &&
    left.id === right.id &&
    left.mode === right.mode &&
    left.key === right.key
  );
}

function keepsNativeContext(target: EventTarget | null, trigger: HTMLElement): boolean {
  if (!(target instanceof Element)) {
    return false;
  }

  const editor = target.closest(NATIVE_EDIT);
  return (
    editor !== null && editor !== trigger && editor.getAttribute('contenteditable') !== 'false'
  );
}

function labelOf({ element, mode }: Trigger): string {
  const doc = element.ownerDocument;
  const references = element.getAttribute('aria-labelledby');
  const label = references
    ?.trim()
    .split(/\s+/)
    .map((id) => doc.getElementById(id)?.textContent ?? '')
    .join(' ')
    .trim();
  const name = [
    element.getAttribute('data-ov-menu-label'),
    label,
    element.getAttribute('aria-label'),
    mode === 'context' ? null : element.textContent,
  ]
    .find((candidate) => !!candidate?.trim())
    ?.trim();
  return name ?? (mode === 'context' ? 'Context menu' : 'Menu');
}

function tryFocus(element: HTMLElement | null): boolean {
  if (element?.isConnected !== true) {
    return false;
  }

  element.focus({ preventScroll: true });
  return element.ownerDocument.activeElement === element;
}

/** Recover just the open branch's path. IDs are unique among siblings, not across groups in navigation order. */
function rowPath(nodes: MenuModel['nodes'], index: number): string[] | undefined {
  for (const node of nodes) {
    if (node.kind === 'row' && node.row.index === index) {
      return [node.row.entry.id];
    }

    if (node.kind === 'group') {
      const path = rowPath(node.children, index);
      if (path !== undefined) {
        path.push(node.id);
        return path;
      }
    }
  }

  return undefined;
}

function matchingRow(previous: MenuModel, next: MenuModel, index: number): MenuRow | undefined {
  if (previous === next) {
    return next.rows[index];
  }

  const path = rowPath(previous.nodes, index);
  if (path === undefined) {
    return undefined;
  }

  let siblings = next.nodes;
  for (let depth = path.length - 1; depth > 0; depth--) {
    const group = siblings.find((node) => node.kind === 'group' && node.id === path[depth]);
    if (group?.kind !== 'group') {
      return undefined;
    }

    siblings = group.children;
  }

  const node = siblings.find(
    (sibling) => sibling.kind === 'row' && sibling.row.entry.id === path[0],
  );
  return node?.kind === 'row' ? node.row : undefined;
}

export function createMenuController(rootId: string): MenuController {
  const listeners = new Set<() => void>();
  const local = new Map<string, MenuDefinition>();
  const panels = new WeakMap<MenuLevel, Panel>();
  let portal: HTMLDivElement | undefined;
  let menus: MenuRegistry | undefined;
  let session: Session | undefined;
  let epoch = 0;
  let hover: { readonly level: MenuLevel; readonly row: MenuRow; x: number; y: number } | undefined;
  let hoverTimer: ReturnType<typeof setTimeout> | undefined;
  // Where the pointer last was in the menus, `undefined` once it left them, and the row whose highlight it gave, until a key moves the highlight. Rows can change or move under a resting pointer
  // with no event at all, so the two are compared where it matters: at the press that would run the row (`heldElsewhere`).
  let lastAt: { readonly x: number; readonly y: number } | undefined;
  let pointed: HTMLButtonElement | undefined;
  // The pointer over a column of flyout triggers: what is scheduled (opening a trigger's menu, `null` closing the one the pointer opened), where the pointer last was on the open flyout's trigger,
  // the trigger it is over, and the trigger whose menu closed under it (it does not open again until the pointer leaves it).
  let flyoutTimer: ReturnType<typeof setTimeout> | undefined;
  let flyoutPending: Trigger | null | undefined;
  let flyoutFrom: { x: number; y: number } | undefined;
  let flyoutOver: HTMLElement | undefined;
  let flyoutRest: HTMLElement | undefined;

  const publish = () => {
    for (const listener of listeners) {
      listener();
    }
  };

  const definitionFor = (id: string) =>
    local.get(id) ?? (menus !== undefined && Object.hasOwn(menus, id) ? menus[id] : undefined);

  function clearHover() {
    clearTimeout(hoverTimer);
    hoverTimer = undefined;
    hover = undefined;
  }

  function clearFlyout() {
    clearTimeout(flyoutTimer);
    flyoutTimer = undefined;
    flyoutPending = undefined;
  }

  /** A click or a key on a flyout the pointer opened makes it the person's: the pointer no longer closes it. */
  function claim(open: Session) {
    open.hovered = false;
    clearFlyout();
  }

  function inMenu(open: Session, target: Node): boolean {
    return open.view.levels.some((level) => panels.get(level)?.element.contains(target) === true);
  }

  /** Focus can be given back only while the menu owns it. An invalid trigger can only return focus to its original region. */
  function restoreFocus(open: Session) {
    const { element } = open.trigger;
    const doc = element.ownerDocument;
    const active = doc.activeElement;
    const inPanel = active !== null && inMenu(open, active);
    if (inPanel || active === null || active === doc.body || active === doc.documentElement) {
      const invoker = open.invoker;
      if (
        hasLiveTrigger(open) &&
        ((element.contains(invoker) && tryFocus(invoker)) || tryFocus(element))
      ) {
        return;
      }

      const region = open.region;
      const restored = region?.closest(OVERLAY) === open.overlay && tryFocus(region);
      if (!restored && inPanel && active instanceof HTMLElement) {
        active.blur();
      }
    }
  }

  function finish(restore: boolean): Session | undefined {
    const open = session;
    if (open === undefined) {
      return undefined;
    }

    session = undefined;
    open.disconnect();
    lastAt = undefined;
    pointed = undefined;
    clearHover();
    clearFlyout();
    flyoutRest = flyoutOver;

    const { element, mode } = open.trigger;
    if (mode !== 'context') {
      element.removeAttribute('aria-expanded');
      element.removeAttribute('aria-controls');
    }

    // Read before the menu goes: removing it moves the focus to the body.
    const active = element.ownerDocument.activeElement;
    const borrowed = !restore && open.hovered === true && active !== null && inMenu(open, active);
    // One that the pointer opened by resting goes as it came, at once.
    if (open.hovered !== true) {
      for (const level of open.view.levels) {
        const panel = panels.get(level);
        if (panel !== undefined) {
          fadeOut(panel.element);
        }
      }
    }

    open.view.mount.remove();
    if (borrowed) {
      tryFocus(open.origin);
    } else if (restore) {
      restoreFocus(open);
    }

    return open;
  }

  function close(restore = true, selected?: MenuRow) {
    const open = finish(restore);
    if (open !== undefined) {
      publish();
      if (open.dismiss === undefined) {
        selected?.select?.();
      } else {
        open.dismiss(selected);
      }
    }
  }

  function live(level: MenuLevel): Session | undefined {
    const open = session;
    if (open?.view.levels[level.depth] !== level) {
      return undefined;
    }

    if (
      hasLiveTrigger(open) &&
      open.view.mount.isConnected &&
      definitionFor(open.trigger.id) !== undefined
    ) {
      return open;
    }

    close();
    return undefined;
  }

  function observe(open: Session): () => void {
    const { element } = open.trigger;
    const doc = element.ownerDocument;
    const win = doc.defaultView;
    const observer = new MutationObserver(() => {
      if (session !== open) {
        return;
      }

      if (!hasLiveTrigger(open) || !open.view.mount.isConnected) {
        close();
        return;
      }

      // WebKit can drop focus onto the body without a blur when a focused node is removed.
      const active = doc.activeElement;
      const deepest = open.view.levels.at(-1);
      if ((active === null || active === doc.body) && deepest !== undefined) {
        panels.get(deepest)?.element.focus({ preventScroll: true });
      }
    });
    // The browser's :disabled check handles ancestor fieldsets, including the first legend's exception.
    observer.observe(doc, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ['hidden', 'inert', 'disabled', 'open'],
    });
    observer.observe(element, {
      attributes: true,
      attributeFilter: [MENU, MODE, KEY, 'disabled', 'aria-disabled', 'hidden', 'inert'],
    });

    const press = (event: PointerEvent) => {
      const target = event.target;
      if (target instanceof Node) {
        if (inMenu(open, target)) {
          return;
        }

        if (open.trigger.mode !== 'context' && element.contains(target)) {
          // Safari can move focus to the surrounding region on the press before the toggle click.
          if (event.button === 0) {
            event.preventDefault();
          }

          return;
        }
      }

      close();
    };

    // A flyout the pointer opened covers what is below it and the focus is usually elsewhere, so Escape dismisses it from anywhere (WCAG 1.4.13), ahead of the page's own routes.
    const dismissHovered = (event: KeyboardEvent) => {
      if (
        event.key === 'Escape' &&
        open.hovered === true &&
        !event.defaultPrevented &&
        !event.isComposing &&
        !event.altKey &&
        !event.ctrlKey &&
        !event.metaKey
      ) {
        event.preventDefault();
        close(false);
      }
    };

    const dismissForLayout = () => {
      if (open.trigger.key === null || win === null) {
        close();
        return;
      }

      // A row can recycle in a scroll handler after this capture listener runs. Check its identity after layout.
      const at = epoch;
      close(false);
      win.requestAnimationFrame(() => {
        if (epoch === at && session === undefined && menuHosts.has(doc)) {
          restoreFocus(open);
        }
      });
    };

    const scroll = (event: Event) => {
      const target = event.target;
      if (target instanceof Node && target !== doc) {
        if (inMenu(open, target)) {
          // A scrolling parent panel must not leave a child at its row's old position.
          const child = open.view.levels.find(
            (level) => level.position.kind === 'branch' && target.contains(level.position.row),
          );
          if (child !== undefined) {
            closeBranch(open, child);
          }

          clearHover();
          follow(open);
          return;
        }

        if (!target.contains(element)) {
          return;
        }
      }

      // A scroll event is delivered a frame after the scroll it reports, so it can arrive after a menu that was opened once the scroll was over: a script or a person brings the trigger into view and presses it within that frame. The menu was laid out where the trigger is now.
      const { anchored } = open;
      const now = element.getBoundingClientRect();
      // A trigger that is itself what scrolls contains itself and keeps its box while its content moves: that scroll dismisses, as it did.
      if (
        target !== element &&
        anchored?.left === now.left &&
        anchored.top === now.top &&
        anchored.right === now.right &&
        anchored.bottom === now.bottom
      ) {
        return;
      }

      dismissForLayout();
    };

    const resize = () => {
      dismissForLayout();
    };

    const focus = (event: FocusEvent) => {
      const target = event.target;
      if (target instanceof Node && (element.contains(target) || inMenu(open, target))) {
        return;
      }

      close(false);
    };

    const ownerToggle = (event: ToggleEvent) => {
      if (event.target === open.overlay && event.newState === 'closed') {
        close(false);
      }
    };

    const ownerClose = () => {
      close(false);
    };

    win?.addEventListener('pointerdown', press, true);
    win?.addEventListener('scroll', scroll, true);
    win?.addEventListener('resize', resize);
    if (open.trigger.mode === 'flyout') {
      win?.addEventListener('keydown', dismissHovered, true);
    }

    const stopWindow = whenWindowLeft(win, () => {
      close(false);
    });
    doc.addEventListener('focusin', focus);
    open.overlay?.addEventListener('toggle', ownerToggle);
    open.overlay?.addEventListener('close', ownerClose);
    return () => {
      observer.disconnect();
      win?.removeEventListener('pointerdown', press, true);
      win?.removeEventListener('scroll', scroll, true);
      win?.removeEventListener('resize', resize);
      win?.removeEventListener('keydown', dismissHovered, true);
      stopWindow();
      doc.removeEventListener('focusin', focus);
      open.overlay?.removeEventListener('toggle', ownerToggle);
      open.overlay?.removeEventListener('close', ownerClose);
    };
  }

  function openMenu(trigger: Trigger, focus: Focus, position: Position): boolean {
    const shown = session;
    if (trigger.mode !== 'context' && shown !== undefined && sameTrigger(shown.trigger, trigger)) {
      // A click or a key on a flyout the pointer opened keeps it open: the person chose it. Any other second press closes the menu.
      if (shown.hovered === true) {
        claim(shown);
        const root = shown.view.levels[0];
        if (root !== undefined) {
          focusInitial(shown, root, focus);
        }

        return true;
      }

      close();
      return true;
    }

    if (portal === undefined || !isLive(trigger)) {
      return false;
    }

    const definition = definitionFor(trigger.id);
    let items =
      typeof definition === 'function'
        ? definition(trigger.key ?? undefined, trigger.element)
        : definition;
    let source: MenuSource | undefined;
    if (items != null && 'subscribe' in items) {
      source = items;
      items = source.items;
    }

    if (items === null || items === undefined || items.length === 0 || !isLive(trigger)) {
      return false;
    }

    const model = buildMenu(items);
    if (model.rows.length === 0) {
      return false;
    }

    const previous = finish(false);
    if (previous?.dismiss !== undefined) {
      previous.dismiss();
      if (session !== undefined || portal === undefined || !isLive(trigger)) {
        publish();
        return false;
      }
    }

    const { element } = trigger;
    const doc = element.ownerDocument;
    const overlay = element.closest<HTMLElement>(OVERLAY);
    const scope = element.parentElement?.closest<HTMLElement>('[data-ov-menu-scope]');
    const mount =
      scope != null && (overlay === null || overlay.contains(scope))
        ? scope
        : (overlay ?? doc.body);
    // Mirror local tokens that the portal would otherwise miss, without inserting a div into a table or button.
    for (const attribute of SCOPE_TOKENS) {
      const source = element.closest(`[${attribute}]`);
      const value =
        source === null || source.contains(mount) ? null : source.getAttribute(attribute);
      if (value === null) {
        portal.removeAttribute(attribute);
      } else {
        portal.setAttribute(attribute, value);
      }
    }

    mount.append(portal);
    const computedDir = doc.defaultView?.getComputedStyle(element).direction;
    const dir =
      computedDir === 'rtl' || computedDir === 'ltr'
        ? computedDir
        : element.closest('[dir]')?.getAttribute('dir');
    const active = doc.activeElement;
    const row = element.closest(ROW) ?? element;
    const region =
      row.parentElement?.closest<HTMLElement>('[tabindex]:not([data-ov-menu])') ?? null;
    const level: MenuLevel = {
      id: rootId,
      epoch: ++epoch,
      depth: 0,
      position,
      focus,
      model,
      label: labelOf(trigger),
    };
    const open: Session = {
      trigger,
      invoker: active instanceof HTMLElement && element.contains(active) ? active : element,
      region,
      overlay,
      view: {
        mount: portal,
        ownerId: trigger.id,
        rtl: dir === 'rtl',
        mode: trigger.mode,
        levels: [level],
      },
      contextKeyTime: undefined,
      origin: active instanceof HTMLElement && active !== doc.body ? active : null,
      disconnect: () => undefined,
      anchored: undefined,
      pendingSource: source,
    };
    session = open;
    open.disconnect = observe(open);
    if (trigger.mode !== 'context') {
      element.setAttribute('aria-expanded', 'true');
      element.setAttribute('aria-controls', rootId);
    }

    publish();
    return true;
  }

  function setLevels(open: Session, levels: readonly MenuLevel[]) {
    open.view = { ...open.view, levels };
    publish();
  }

  function update(open: Session, items: readonly MenuItem[] | null) {
    const previous = open.view.levels;
    const root = previous[0];
    if (session !== open || root === undefined || live(root) !== open) {
      return;
    }

    if (items === null) {
      close();
      return;
    }

    const active = open.view.mount.ownerDocument.activeElement;
    if (active instanceof HTMLElement && open.view.mount.contains(active)) {
      open.focusBeforeUpdate = active;
      open.rowBeforeUpdate = previous
        .map((level) => rowAt(level, active)?.index)
        .find((index) => index !== undefined);
    }

    if (hoverTimer === undefined) {
      hover = undefined;
    }

    const levels: MenuLevel[] = [];
    let model = buildMenu(items);
    let parent: MenuLevel | undefined;
    for (const level of previous) {
      let position = level.position;
      let label = level.label;
      if (position.kind === 'branch') {
        const index = position.parentIndex;
        const row = parent && matchingRow(parent.model, model, index);
        if (row?.submenu === undefined || row.disabled) {
          break;
        }

        model =
          row.submenu === parent?.model.rows[index]?.submenu ? level.model : buildMenu(row.submenu);
        label = row.entry.label;
        if (row.index !== index) {
          position = { ...position, parentIndex: row.index };
        }
      }

      // Keep the panel's React key, but retire its event handlers immediately, even before React commits the new rows.
      const next: MenuLevel = { ...level, label, model, position, focus: 'none' };
      const panel = panels.get(level);
      if (panel !== undefined) {
        panels.set(next, panel);
      }

      levels.push(next);
      parent = level;
    }

    setLevels(open, levels);
  }

  function closeBranch(open: Session, level: MenuLevel) {
    if (level.position.kind !== 'branch') {
      return;
    }

    clearHover();
    const focus = level.position.row.ownerDocument.activeElement;
    if (focus !== null && inMenu(open, focus)) {
      tryFocus(level.position.row);
    }

    setLevels(open, open.view.levels.slice(0, level.depth));
  }

  function openBranch(open: Session, level: MenuLevel, row: MenuRow, focus: Focus) {
    const parent = panels.get(level);
    const button = parent?.buttons.item(row.index);
    if (
      parent === undefined ||
      button === null ||
      button === undefined ||
      row.submenu === undefined ||
      row.disabled
    ) {
      return;
    }

    const depth = level.depth + 1;
    const current = open.view.levels[depth];
    if (current?.position.kind === 'branch' && current.position.row === button) {
      if (focus === 'first') {
        focusInitial(open, current, focus);
      }

      return;
    }

    const next: MenuLevel = {
      id: `${rootId}-${depth}`,
      epoch: ++epoch,
      depth,
      position: { kind: 'branch', row: button, panel: parent.element, parentIndex: row.index },
      focus,
      model: buildMenu(row.submenu),
      label: row.entry.label,
    };
    setLevels(open, [...open.view.levels.slice(0, depth), next]);
    (row.entry as Partial<MenuSubmenu>).onOpen?.();
  }

  function focusRow(open: Session, level: MenuLevel, index: number, reveal: boolean) {
    const button = panels.get(level)?.buttons.item(index);
    if (button === null || button === undefined) {
      return;
    }

    const child = open.view.levels[level.depth + 1];
    if (child?.position.kind === 'branch' && child.position.row !== button) {
      setLevels(open, open.view.levels.slice(0, level.depth + 1));
    }

    pointed = undefined;
    button.focus({ preventScroll: true });
    if (reveal) {
      button.scrollIntoView?.({ block: 'nearest', inline: 'nearest' });
    }
  }

  /** The pointer highlights a row. */
  function point(open: Session, level: MenuLevel, index: number) {
    focusRow(open, level, index, false);
    pointed = panels.get(level)?.buttons.item(index);
  }

  /** What the hit test answers where the pointer last was: null for nothing, as after it left the menus; undefined in an environment that lays nothing out, where nothing moves either. */
  function underPointer(doc: Document): Element | null | undefined {
    return lastAt === undefined ? null : doc.elementFromPoint?.(lastAt.x, lastAt.y);
  }

  /**
   * One rule for a highlight the pointer gave: it is good only while the pointer is still on its row. Else the highlight goes to the row under the pointer now, or to none, and this answers that it did.
   * It is asked whenever rows may have moved under a resting pointer, and at every activation that a key made, before the row runs.
   */
  function follow(open: Session): boolean {
    const row = pointed;
    if (row === undefined || row.ownerDocument.activeElement !== row) {
      return false;
    }

    const hit = underPointer(row.ownerDocument);
    if (hit === undefined || (hit !== null && row.contains(hit))) {
      return false;
    }

    const panelOf = (element: Element | null) =>
      open.view.levels.find((level) => panels.get(level)?.element.contains(element) === true);
    const over = panelOf(hit);
    const next = over === undefined ? undefined : rowAt(over, hit);
    if (over !== undefined && next !== undefined) {
      point(open, over, next.index);
    } else {
      pointed = undefined;
      const held = panelOf(row);
      if (held !== undefined) {
        panels.get(held)?.element.focus({ preventScroll: true });
      }
    }

    return true;
  }

  function focusInitial(open: Session, level: MenuLevel, focus = level.focus) {
    if (focus === 'none') {
      return;
    }

    if (focus !== 'panel') {
      const rows = level.model.rows;
      const index =
        focus === 'first'
          ? rows.findIndex((row) => !row.disabled)
          : rows.findLastIndex((row) => !row.disabled);
      if (index >= 0) {
        focusRow(open, level, index, true);
        return;
      }
    }

    panels.get(level)?.element.focus({ preventScroll: true });
  }

  function panelReady(level: MenuLevel, upward: boolean) {
    const open = live(level);
    if (open === undefined) {
      return;
    }

    focusInitial(open, level);
    const focused = open.focusBeforeUpdate;
    if (focused !== undefined) {
      delete open.focusBeforeUpdate;
      const doc = focused.ownerDocument;
      if (
        (doc.activeElement === doc.body || doc.activeElement === null) &&
        !(open.view.mount.contains(focused) && tryFocus(focused))
      ) {
        const deepest = open.view.levels.at(-1);
        if (deepest !== undefined) {
          // A row that did nothing yet and went ("Reading…") leaves the keyboard at its place: on what stands there now, else on the last before it.
          const at =
            focused.getAttribute('aria-disabled') === 'true' ? open.rowBeforeUpdate : undefined;
          const rows = deepest.model.rows;
          // Never on what destroys: a key pressed as the answer comes would choose it.
          const takes = (row: MenuRow) => !row.disabled && row.entry.destructive !== true;
          const after =
            at === undefined ? -1 : rows.findIndex((row, index) => index >= at && takes(row));
          const index = after >= 0 || at === undefined ? after : rows.findLastIndex(takes);
          if (index >= 0) {
            focusRow(open, deepest, index, true);
          } else {
            panels.get(deepest)?.element.focus({ preventScroll: true });
          }
        }
      }
    }

    // A crossing to a submenu that is still being timed is answered by its timer.
    if (hoverTimer === undefined) {
      follow(open);
    }

    const source = open.pendingSource;
    if (source !== undefined && level.depth === 0 && session === open) {
      open.pendingSource = undefined;
      // A synchronous first notification (or a reentrant selection) can close before subscribe returns its cleanup.
      let selected: MenuRow | undefined;
      open.dismiss = (row) => {
        selected = row;
      };

      const unsubscribe = source.subscribe((items) => {
        update(open, items);
      }, upward);
      open.dismiss = (row) => {
        unsubscribe(row?.entry.id);
        row?.select?.();
      };

      if (session !== open) {
        open.dismiss(selected);
      }
    }
  }

  function select(level: MenuLevel, row: MenuRow, byKey: boolean) {
    const open = live(level);
    if (
      open === undefined ||
      panels.get(level)?.level !== level ||
      row.disabled ||
      level.model.rows[row.index] !== row
    ) {
      return;
    }

    if (byKey && panels.get(level)?.buttons.item(row.index) === pointed && follow(open)) {
      return;
    }

    clearHover();
    if (row.select === undefined) {
      openBranch(open, level, row, 'first');
    } else {
      close(true, row);
    }
  }

  // Only protect motion inside the triangle from the previous pointer sample to the near edge of the menu the pointer is heading for.
  function approaching(
    child: MenuLevel,
    from: { readonly x: number; readonly y: number } | undefined,
    x: number,
    y: number,
  ): boolean {
    if (!from || x === from.x) {
      return false;
    }

    const box = panels.get(child)?.element.getBoundingClientRect();
    if (!box) {
      return false;
    }

    const edge = x > from.x ? box.left : box.right;
    const progress = (x - from.x) / (edge - from.x);
    return (
      progress > 0 &&
      progress <= 1 &&
      y >= from.y + progress * (box.top - from.y) &&
      y <= from.y + progress * (box.bottom - from.y)
    );
  }

  /**
   * The pointer over a column of flyout triggers. Resting on a trigger opens its menu after `HOVER_DELAY`, with the focus left where it is; moving to another trigger while one is open switches at once,
   * unless the pointer is heading for the open menu (the triangle from where it was on its trigger to the menu's near edge), when it waits the same delay so that a diagonal path keeps the menu. Leaving
   * the triggers closes a menu the pointer opened after `FLYOUT_CLOSE_DELAY`, unless the pointer reaches the menu first. A menu opened by a click or a key is never closed by the pointer.
   */
  function hoverFlyout(target: EventTarget | null, x: number, y: number) {
    const trigger = target === null ? null : triggerAt(target, 'flyout');
    const over = trigger?.element;
    if (over !== flyoutRest) {
      flyoutRest = undefined;
    }

    flyoutOver = over;
    const open = session;
    const shown = open?.trigger.mode === 'flyout' ? open : undefined;
    if (trigger !== null && shown !== undefined && sameTrigger(shown.trigger, trigger)) {
      clearFlyout();
      flyoutFrom = { x, y };
      return;
    }

    if (trigger === null) {
      if (flyoutPending !== null) {
        clearFlyout();
        if (shown?.hovered === true) {
          flyoutPending = null;
          flyoutTimer = setTimeout(() => {
            flyoutTimer = undefined;
            flyoutPending = undefined;
            if (session === shown && shown.hovered === true) {
              close(false);
            }
          }, FLYOUT_CLOSE_DELAY);
        }
      }

      return;
    }

    // A trigger whose menu just closed under the pointer stays closed until the pointer leaves it; a menu the person opened is theirs.
    if (
      over === flyoutRest ||
      (flyoutPending != null && sameTrigger(flyoutPending, trigger)) ||
      (open !== undefined && open.hovered !== true)
    ) {
      return;
    }

    clearFlyout();
    const root = shown?.view.levels[0];
    const run = () => {
      flyoutTimer = undefined;
      flyoutPending = undefined;
      const now = session;
      if (
        (now !== undefined && (now.hovered !== true || sameTrigger(now.trigger, trigger))) ||
        !openMenu(trigger, 'none', { kind: 'trigger', element: trigger.element })
      ) {
        return;
      }

      if (session !== undefined) {
        session.hovered = true;
        flyoutFrom = { x, y };
      }
    };

    // An open flyout with no root level has no menu to head for: the switch is at once.
    if (shown !== undefined && (root === undefined || !approaching(root, flyoutFrom, x, y))) {
      run();
      return;
    }

    flyoutPending = trigger;
    flyoutTimer = setTimeout(run, HOVER_DELAY);
  }

  function pointerMove(level: MenuLevel, row: MenuRow | undefined, x: number, y: number) {
    const open = live(level);
    if (open === undefined) {
      return;
    }

    if (open.trigger.mode === 'flyout') {
      // The pointer reached the flyout: whatever its trip across the triggers scheduled is dropped.
      clearFlyout();
    }

    lastAt = { x, y };
    if (row === undefined) {
      clearHover();
      return;
    }

    const child = open.view.levels[level.depth + 1];
    const otherBranch =
      child?.position.kind === 'branch' && child.position.parentIndex !== row.index;
    const crossing = otherBranch && hover?.level === level && approaching(child, hover, x, y);
    if (hover?.level === level && hover.row === row && (!otherBranch || crossing)) {
      hover.x = x;
      hover.y = y;
      return;
    }

    clearHover();
    hover = { level, row, x, y };
    if (!crossing) {
      // A dimmed row takes the highlight too: left on the row before it, Enter would choose what the pointer is no longer on. It also closes another row's submenu.
      point(open, level, row.index);
      if (row.disabled || row.submenu === undefined || (child !== undefined && !otherBranch)) {
        return;
      }
    }

    const button = panels.get(level)?.buttons.item(row.index);
    hoverTimer = setTimeout(() => {
      hoverTimer = undefined;
      const pointer = hover;
      hover = undefined;
      const latest = open.view.levels[level.depth];
      if (button == null || latest?.epoch !== level.epoch || live(latest) !== open) {
        return;
      }

      // A source can publish during the delay. Follow the same committed button, never the row now at its old index.
      const panel = panels.get(latest);
      const target = latest === level ? row : rowAt(latest, button);
      const hit = underPointer(button.ownerDocument);
      // A row that went, or moved from under the pointer while the delay ran, is not acted on: the highlight goes to what came under the pointer.
      if (
        panel?.level !== latest ||
        target === undefined ||
        panel.buttons.item(target.index) !== button ||
        (hit !== undefined && (hit === null || !button.contains(hit)))
      ) {
        follow(open);
        return;
      }

      hover = { level: latest, row: target, x: pointer?.x ?? x, y: pointer?.y ?? y };
      const branch = open.view.levels[latest.depth + 1];
      if (
        target.disabled ||
        (branch?.position.kind === 'branch' && branch.position.row !== button)
      ) {
        point(open, latest, target.index);
      }

      if (target.submenu !== undefined) {
        openBranch(open, latest, target, 'none');
      }
    }, HOVER_DELAY);
  }

  function keyDown(level: MenuLevel, event: KeyboardEvent): boolean {
    const handled = menuKey(level, event);
    if (handled && session?.hovered === true) {
      claim(session);
    }

    return handled;
  }

  function menuKey(level: MenuLevel, event: KeyboardEvent): boolean {
    if (
      event.defaultPrevented ||
      event.isComposing ||
      event.keyCode === 229 ||
      event.metaKey ||
      event.ctrlKey ||
      event.altKey
    ) {
      return false;
    }

    const open = live(level);
    const panel = panels.get(level);
    if (open === undefined || panel === undefined) {
      return false;
    }

    const { key } = event;
    if (key === 'Tab') {
      // Let native Tab start at the restored trigger, not at the portal's position in DOM order.
      close();
      return false;
    }

    clearHover();
    if (key === 'Escape') {
      // Hover can open a child without moving focus into it. Close the visible top layer first.
      const deepest = open.view.levels.at(-1);
      if (deepest?.position.kind === 'branch') {
        pointed = undefined;
        closeBranch(open, deepest);
      } else {
        close();
      }

      return true;
    }

    const row = rowAt(level, event.target);
    const forward = open.view.rtl ? 'ArrowLeft' : 'ArrowRight';
    const back = open.view.rtl ? 'ArrowRight' : 'ArrowLeft';
    if (key === back) {
      const deepest = open.view.levels.at(-1);
      if (deepest?.position.kind === 'branch') {
        pointed = undefined;
        closeBranch(open, deepest);
        return true;
      }

      // The arrow back toward the column closes a flyout and gives the focus back to its trigger, as Escape does.
      if (open.view.mode === 'flyout') {
        close();
        return true;
      }
    }

    if (key === forward && row?.submenu !== undefined) {
      openBranch(open, level, row, 'first');
      return true;
    }

    const searchInProgress =
      key === ' ' && panel.prefix !== '' && Date.now() - panel.typedAt <= TYPE_TIMEOUT;
    if (key === 'Enter' || (key === ' ' && !searchInProgress)) {
      if (row !== undefined && !event.repeat) {
        select(level, row, true);
      }

      return true;
    }

    const { rows } = level.model;
    const page = key === 'PageUp' || key === 'PageDown';
    const wraps = key === 'ArrowDown' || key === 'ArrowUp';
    if (page || wraps || key === 'Home' || key === 'End') {
      panel.prefix = '';
      const direction = key === 'ArrowUp' || key === 'PageUp' || key === 'End' ? -1 : 1;
      let index =
        key === 'Home'
          ? -1
          : key === 'End'
            ? rows.length
            : (row?.index ?? (direction > 0 ? -1 : rows.length));
      let remaining = rows.length;
      let steps = page ? 10 : 1;
      let selected = -1;
      while (remaining > 0) {
        remaining -= 1;
        index += direction;
        if (index < 0 || index >= rows.length) {
          if (!wraps) {
            break;
          }

          index = (index + rows.length) % rows.length;
        }

        // An unavailable entry is stopped at like any other: it says why, and nothing activates it. Skipped, its neighbour would be chosen by the same keys, and its reason never read.
        const next = rows[index];
        if (next !== undefined) {
          selected = index;
          steps -= 1;
          if (steps === 0) {
            break;
          }
        }
      }

      if (selected !== -1) {
        focusRow(open, level, selected, true);
      }

      return true;
    }

    if (key.length !== 1 && !(key.length === 2 && (key.codePointAt(0) ?? 0) > 0xffff)) {
      return false;
    }

    const at = Date.now();
    const char = key.toLocaleLowerCase();
    const same = at - panel.typedAt <= TYPE_TIMEOUT && panel.prefix === char;
    panel.prefix = same || at - panel.typedAt > TYPE_TIMEOUT ? char : panel.prefix + char;
    panel.typedAt = at;
    const start = row === undefined ? 0 : row.index + (panel.prefix === char ? 1 : 0);
    for (let i = 0; i < rows.length; i += 1) {
      const item = rows[(start + i + rows.length) % rows.length];
      // Search also reaches unavailable items so keyboard users can read the reason without activating them.
      if (item?.entry.label.trimStart().toLocaleLowerCase().startsWith(panel.prefix)) {
        focusRow(open, level, item.index, true);
        break;
      }
    }

    return true;
  }

  function attach(container: HTMLDivElement): () => void {
    const doc = container.ownerDocument;
    if (menuHosts.has(doc)) {
      throw new Error('Mount only one MenuHost per document');
    }

    menuHosts.set(doc, hoverFlyout);
    portal = container;

    const click = (event: MouseEvent) => {
      if (event.defaultPrevented || event.button !== 0) {
        return;
      }

      const trigger = triggerAt(event.target, 'dropdown') ?? triggerAt(event.target, 'flyout');
      if (trigger === null) {
        return;
      }

      const focus =
        event.detail === 0 || trigger.element.getAttribute('data-ov-menu-pointer-focus') === 'first'
          ? 'first'
          : 'panel';
      if (openMenu(trigger, focus, { kind: 'trigger', element: trigger.element })) {
        event.preventDefault();
      }
    };

    const context = (event: MouseEvent) => {
      if (event.defaultPrevented) {
        return;
      }

      const trigger = triggerAt(event.target, 'context');
      if (trigger === null || keepsNativeContext(event.target, trigger.element)) {
        return;
      }

      // Some engines issue a zero-button contextmenu event after a keyboard invocation.
      const open = session;
      if (
        event.button === 0 &&
        open?.contextKeyTime !== undefined &&
        sameTrigger(open.trigger, trigger) &&
        Date.now() - open.contextKeyTime < 500
      ) {
        event.preventDefault();
        return;
      }

      const focus =
        trigger.element.getAttribute('data-ov-menu-pointer-focus') === 'first' ? 'first' : 'panel';
      if (openMenu(trigger, focus, { kind: 'point', x: event.clientX, y: event.clientY })) {
        event.preventDefault();
      }
    };

    const key = (event: KeyboardEvent) => {
      if (
        event.defaultPrevented ||
        event.isComposing ||
        event.keyCode === 229 ||
        event.altKey ||
        event.ctrlKey ||
        event.metaKey
      ) {
        return;
      }

      const open = session;
      if (
        open !== undefined &&
        event.target instanceof Node &&
        open.trigger.element.contains(event.target)
      ) {
        if (event.key === 'Tab') {
          close();
          return;
        }

        if (event.key === 'Escape') {
          close();
          event.preventDefault();
          return;
        }
      }

      const contextKey = event.key === 'ContextMenu' || (event.shiftKey && event.key === 'F10');
      const dropdownKey =
        !event.shiftKey &&
        (event.key === 'Enter' ||
          event.key === ' ' ||
          event.key === 'ArrowDown' ||
          event.key === 'ArrowUp');
      if (!contextKey && !dropdownKey) {
        // A flyout opens with the arrow that points away from its column (Enter and Space click it). The vertical arrows are the column's.
        const flyout =
          !event.shiftKey && (event.key === 'ArrowRight' || event.key === 'ArrowLeft')
            ? triggerAt(event.target, 'flyout')
            : null;
        if (flyout === null || flyout.element !== event.target) {
          return;
        }

        const rtl = doc.defaultView?.getComputedStyle(flyout.element).direction === 'rtl';
        if (
          event.key === (rtl ? 'ArrowLeft' : 'ArrowRight') &&
          !event.repeat &&
          openMenu(flyout, 'first', { kind: 'trigger', element: flyout.element })
        ) {
          event.preventDefault();
        }

        return;
      }

      const trigger = triggerAt(event.target, contextKey ? 'context' : 'dropdown');
      if (
        trigger === null ||
        (contextKey
          ? keepsNativeContext(event.target, trigger.element)
          : trigger.element !== event.target)
      ) {
        return;
      }

      if (
        (event.key === 'Enter' || event.key === ' ') &&
        (trigger.element instanceof HTMLButtonElement ||
          (trigger.element instanceof HTMLInputElement &&
            Object.hasOwn(NATIVE_BUTTON_INPUTS, trigger.element.type)))
      ) {
        // Let native activation dispatch a click so the trigger's own onClick can veto opening.
        return;
      }

      const focus = event.key === 'ArrowUp' ? 'last' : 'first';
      if (event.repeat) {
        if (open !== undefined && sameTrigger(open.trigger, trigger)) {
          event.preventDefault();
        }

        return;
      }

      if (openMenu(trigger, focus, { kind: 'trigger', element: trigger.element })) {
        if (contextKey && session !== undefined) {
          session.contextKeyTime = Date.now();
        }

        event.preventDefault();
      }
    };

    doc.addEventListener('click', click);
    doc.addEventListener('contextmenu', context);
    doc.addEventListener('keydown', key);
    return () => {
      close(false);
      portal = undefined;
      doc.removeEventListener('click', click);
      doc.removeEventListener('contextmenu', context);
      doc.removeEventListener('keydown', key);
      menuHosts.delete(doc);
    };
  }

  return {
    attach,
    subscribe(listener: () => void): () => void {
      return addListener(listeners, listener);
    },
    snapshot(): MenuView | null {
      return session?.view ?? null;
    },
    setMenus(next: MenuRegistry | undefined) {
      menus = next;
      if (session !== undefined && definitionFor(session.trigger.id) === undefined) {
        close();
      }
    },
    openAt(element: HTMLElement, id: string, key?: string): void {
      openMenu({ element, id, mode: 'dropdown', key: key ?? null, asked: true }, 'first', {
        kind: 'trigger',
        element,
      });
    },
    register(id: string, definition: MenuDefinition): () => void {
      local.set(id, definition);
      return () => {
        local.delete(id);
        const open = session;
        if (open?.trigger.id === id) {
          queueMicrotask(() => {
            if (session === open && definitionFor(id) === undefined) {
              close();
            }
          });
        }
      };
    },
    invalidate(id: string) {
      if (session?.trigger.id === id) {
        close();
      }
    },
    attachPanel(level: MenuLevel, element: HTMLDivElement): () => void {
      const previous = panels.get(level);
      panels.set(level, {
        level,
        element,
        buttons: element.querySelectorAll<HTMLButtonElement>(ITEM),
        prefix: previous?.prefix ?? '',
        typedAt: previous?.typedAt ?? 0,
      });
      return () => {
        panels.delete(level);
      };
    },
    anchor(level, edges) {
      const open = session;
      if (open?.view.levels[level.depth] === level) {
        open.anchored = edges ?? open.trigger.element.getBoundingClientRect();
      }
    },
    panelReady,
    panelBlur({ depth, epoch: at }: MenuLevel) {
      closeAfterBlur({
        holdsFocus: () => {
          const active = session?.trigger.element.ownerDocument.activeElement;
          return session !== undefined && active != null && inMenu(session, active);
        },
        isOpen: () => session?.view.levels[depth]?.epoch === at,
        close: () => {
          close(false);
        },
      });
    },
    keyDown,
    pointerMove,
    pointerLeave(level: MenuLevel, into?: EventTarget | null) {
      lastAt = undefined;
      // The highlight goes with the pointer. It stays for another of the menus, and on the row whose submenu is open: that is the way there.
      const open = session;
      const held = pointed;
      if (
        held?.ownerDocument.activeElement === held &&
        held !== undefined &&
        open?.view.levels.length === level.depth + 1 &&
        !(into instanceof Node && inMenu(open, into))
      ) {
        pointed = undefined;
        panels.get(level)?.element.focus({ preventScroll: true });
      }

      if (hover?.level.epoch === level.epoch) {
        clearHover();
      }

      // Leaving a flyout the pointer opened is leaving the triggers: it closes unless the pointer comes back to it or its trigger.
      if (session?.view.levels[level.depth] === level && session.trigger.mode === 'flyout') {
        hoverFlyout(null, 0, 0);
      }
    },
    select,
  };
}

export function rowAt(level: MenuLevel, target: EventTarget | null): MenuRow | undefined {
  const row = target instanceof Element ? target.closest<HTMLElement>(ITEM) : null;
  const index = row?.getAttribute('data-ov-menu-item');
  return index == null ? undefined : level.model.rows[Number(index)];
}
