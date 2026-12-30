import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type PointerEvent,
  type ReactElement,
} from 'react';
import { Avatar } from '../Avatar';
import { fallbackOf } from '../../shared/visualRef';
import { BrandMark } from '../BrandMark';
import { isBrandMarkId } from '../BrandMark/marks';
import { Count } from '../Count';
import { countText } from '../Count/Count';
import { Icon } from '../Icon';
import { KeyHint } from '../KeyHint';
import { PluginIcon } from '../PluginIcon';
import { ResourceGlyph } from '../ResourceGlyph';
import { rowAt, type MenuController, type MenuLevel, type MenuView } from './controller';
import type { MenuKeyHint, MenuModel, MenuRow } from './items';
import { keepMenu, placeMenu, type MenuPlacement, type MenuPosition } from './placement';
import { fadeOut } from '../../shared/fadeOut';
import styles from './Menu.module.css';

/** The room beside a menu that a tip of a sentence's length takes. */
const TIP_ROOM = 240;

type Expanded = { readonly index: number; readonly id: string };

function MenuButton({
  row,
  expanded,
}: {
  readonly row: MenuRow;
  readonly expanded: Expanded | undefined;
}): ReactElement {
  const { entry, reason, submenu } = row;
  const metadata = typeof entry.metadata === 'string' ? entry.metadata : entry.metadata?.text;
  const metadataIcon = typeof entry.metadata === 'object' ? entry.metadata.icon : undefined;
  const radio = row.role === 'menuitemradio';
  const intent = useIntent(entry.onIntent);
  const description = [
    reason ?? entry.tip,
    entry.destructive === true ? 'Destructive action' : undefined,
    metadata,
    entry.count === undefined ? undefined : countText(entry.count),
    entry.shortcut,
  ];
  for (const hint of entry.hints ?? []) {
    description.push(`${hint.spokenKeys ?? hint.keys}: ${hint.label}`);
  }

  const described = description.filter(Boolean).join('; ');
  return (
    <button
      type="button"
      role={row.role}
      tabIndex={-1}
      className={styles.item}
      data-ov-menu-item={row.index}
      data-ov-chosen={row.disabled ? undefined : 'focus'}
      onPointerEnter={intent?.onPointerEnter}
      onPointerLeave={intent?.onPointerLeave}
      onFocus={intent?.onFocus}
      onBlur={intent?.onBlur}
      data-ov-destructive={entry.destructive === true ? '' : undefined}
      data-ov-tip={reason ?? entry.tip}
      aria-label={entry.label}
      aria-description={described || undefined}
      aria-disabled={row.disabled || undefined}
      aria-checked={row.checked}
      aria-haspopup={submenu === undefined ? undefined : 'menu'}
      aria-expanded={submenu === undefined ? undefined : expanded !== undefined}
      aria-controls={expanded?.id}
    >
      {row.checked === true || row.checked === 'mixed' ? (
        <span
          className={styles.mark}
          data-ov-menu-mark=""
          data-ov-menu-radio={radio ? '' : undefined}
          aria-hidden="true"
        >
          {radio ? null : <Icon name={row.checked === 'mixed' ? 'minus' : 'check'} />}
        </span>
      ) : null}
      {entry.mark !== undefined ? (
        <span className={styles.icon} data-ov-menu-icon="">
          <PluginIcon
            src={entry.mark.image}
            fallback={entry.mark.icon}
            brand={entry.mark.brand}
            tone={entry.mark.tone ?? 'inherit'}
            size={16}
          />
        </span>
      ) : entry.identity !== undefined ? (
        <span className={styles.icon} data-ov-menu-icon="">
          <Avatar identity={entry.identity} size={16} connected={entry.connected} />
        </span>
      ) : isBrandMarkId(entry.brand) ? (
        <span className={styles.icon} data-ov-menu-icon="">
          <BrandMark brand={entry.brand} icon={entry.icon ?? 'box'} size={16} />
        </span>
      ) : entry.visual === undefined ? (
        entry.icon === undefined || !row.glyph ? null : (
          <span className={styles.icon} data-ov-menu-icon="">
            <Icon name={entry.icon} />
          </span>
        )
      ) : (
        <span className={styles.icon} data-ov-menu-icon="">
          <ResourceGlyph
            visual={entry.visual.visual}
            type={entry.visual.type}
            fallback={entry.icon ?? fallbackOf(entry.visual)}
            marked={entry.visual.marked}
            size={16}
          />
        </span>
      )}
      <span className={styles.label} data-ov-menu-clip="">
        {entry.label}
      </span>
      {entry.metadata === undefined && entry.count === undefined ? null : (
        <span
          className={styles.metadata}
          data-ov-menu-metadata=""
          data-ov-metadata-icon={metadataIcon === undefined ? undefined : ''}
        >
          {metadataIcon === undefined ? null : <Icon name={metadataIcon} />}
          {entry.metadata === undefined ? null : (
            <span className={styles.metadataText} data-ov-menu-clip="">
              {metadata}
            </span>
          )}
          {entry.count === undefined ? null : <Count value={entry.count} />}
        </span>
      )}
      {entry.shortcut === undefined ? null : (
        <span className={styles.shortcut}>
          <KeyHint keys={entry.shortcut} />
        </span>
      )}
      {submenu === undefined ? null : (
        <span className={styles.arrow}>
          <Icon name="chevron-right" />
        </span>
      )}
    </button>
  );
}

type Intent = NonNullable<MenuRow['entry']['onIntent']>;

/** The handlers that tell an item's intent, and `off` for whatever is still on when the item goes away: a menu that closes gives no leave and may give no blur. */
function useIntent(onIntent: Intent | undefined) {
  const told = useRef(new Map<'pointer' | 'focus', Intent>());
  useEffect(() => {
    const held = told.current;
    return () => {
      for (const [how, to] of held) {
        to('off', how);
      }

      held.clear();
    };
  }, []);
  if (onIntent === undefined) {
    return undefined;
  }

  const on = (how: 'pointer' | 'focus') => {
    told.current.set(how, onIntent);
    onIntent('on', how);
  };

  const off = (how: 'pointer' | 'focus') => {
    const to = told.current.get(how);
    told.current.delete(how);
    to?.('off', how);
  };

  return {
    onPointerEnter: (event: PointerEvent) => {
      if (event.pointerType !== 'touch') {
        on('pointer');
      }
    },
    onPointerLeave: () => {
      off('pointer');
    },
    onFocus: () => {
      on('focus');
    },
    onBlur: () => {
      off('focus');
    },
  };
}

type RowsProps = { readonly nodes: MenuModel['nodes']; readonly expanded: Expanded | undefined };

function MenuRows({ nodes, expanded }: RowsProps): ReactElement {
  return (
    <>
      {nodes.map((node) => {
        if (node.kind === 'row') {
          return (
            <MenuButton
              key={node.row.entry.id}
              row={node.row}
              expanded={node.row.index === expanded?.index ? expanded : undefined}
            />
          );
        }

        if (node.kind === 'separator') {
          return <div key={node.id} role="separator" className={styles.separator} />;
        }

        return (
          <div key={node.id} role="group" className={styles.group} aria-label={node.label}>
            {node.label === undefined ? null : (
              <div className={styles.title} data-ov-menu-title="" aria-hidden="true">
                {node.label}
              </div>
            )}
            <MenuRows nodes={node.children} expanded={expanded} />
          </div>
        );
      })}
    </>
  );
}

function Hints({ hints }: { readonly hints: readonly MenuKeyHint[] | undefined }): ReactElement {
  return (
    <span className={styles.hints}>
      {hints?.map((hint) => (
        <KeyHint key={`${hint.keys}:${hint.label}`} keys={hint.keys} label={hint.label} />
      ))}
    </span>
  );
}

type PanelProps = {
  readonly controller: MenuController;
  readonly level: MenuLevel;
  readonly view: MenuView;
  readonly parentPlaced?: boolean;
};

/** How far the first item's top is below the panel's top: a panel beside a row or a trigger is moved up by it, so that the item lines up with what opened it. */
function leadOf(popup: HTMLDivElement, mode: MenuView['mode']): number {
  const win = popup.ownerDocument.defaultView;
  const border = Number.parseFloat(win?.getComputedStyle(popup).borderTopWidth ?? '') || 1;
  const first =
    popup.querySelector<HTMLElement>('[data-ov-menu-item]:not([aria-disabled="true"])') ??
    popup.querySelector<HTMLElement>('[data-ov-menu-item]');
  const offset = first?.offsetTop ?? 0;
  return border + (offset > 0 ? offset : mode === 'context' ? 6 : 8);
}

function positionOf(level: MenuLevel, mode: MenuView['mode'], popup: HTMLDivElement): MenuPosition {
  const position = level.position;
  if (position.kind === 'point') {
    return position;
  }

  if (position.kind === 'trigger') {
    if (mode === 'flyout') {
      const rect = position.element.getBoundingClientRect();
      return {
        kind: 'beside',
        panel: rect,
        rowTop: rect.top,
        lead: leadOf(popup, mode),
        side: undefined,
      };
    }

    return {
      kind: 'trigger',
      rect: position.element.getBoundingClientRect(),
      align: mode === 'dropdown' ? 'end' : 'start',
    };
  }

  const side = position.panel.getAttribute('data-ov-side');
  return {
    kind: 'branch',
    panel: position.panel.getBoundingClientRect(),
    rowTop: position.row.getBoundingClientRect().top,
    lead: leadOf(popup, mode),
    side: side === 'left' || side === 'right' ? side : undefined,
  };
}

/** Compute the tip once at the final width, before the button receives keyboard focus. */
function describeClippedRows(popup: HTMLDivElement, level: MenuLevel) {
  for (const button of popup.querySelectorAll<HTMLButtonElement>('[data-ov-menu-item]')) {
    const row = rowAt(level, button);
    let tip = row?.reason ?? row?.entry.tip;
    for (const part of button.querySelectorAll<HTMLElement>('[data-ov-menu-clip]')) {
      const text = part.textContent;
      if (text && part.scrollWidth > part.clientWidth + 1) {
        tip = tip ? `${tip}\n${text}` : text;
      }
    }

    if (tip !== undefined && button.getAttribute('data-ov-tip') !== tip) {
      button.setAttribute('data-ov-tip', tip);
    } else if (tip === undefined && button.hasAttribute('data-ov-tip')) {
      button.removeAttribute('data-ov-tip');
    }
  }
}

export function MenuPanel({
  controller,
  level,
  view,
  parentPlaced = true,
}: PanelProps): ReactElement {
  const { ownerId, mode, rtl } = view;
  const child = view.levels[level.depth + 1];
  const ref = useRef<HTMLDivElement>(null);
  const measured = useRef<MenuLevel>(undefined);
  const placed = useRef<MenuPlacement>(undefined);
  /** How far the body of a menu that opened upward can scroll. */
  const past = useRef<number>(undefined);
  const [layout, setLayout] = useState<{
    level: MenuLevel;
    placement: MenuPlacement;
    tipSide: 'left' | 'right';
  }>();
  const [focused, setFocused] = useState<number>();

  useLayoutEffect(() => {
    const popup = ref.current;
    if (popup === null) {
      return undefined;
    }

    return controller.attachPanel(level, popup);
  }, [controller, level]);

  // The whole menu fades. A submenu that closes beside a menu that stays is gone at once, as the pointer goes on.
  const root = view.levels[0]?.id;
  useLayoutEffect(() => {
    const popup = ref.current;
    return () => {
      if (popup !== null) {
        const menu = root === undefined ? null : popup.ownerDocument.getElementById(root);
        fadeOut(popup, menu === popup ? null : menu);
      }
    };
  }, [root]);

  useLayoutEffect(() => {
    const popup = ref.current;
    if (!parentPlaced || popup === null || measured.current === level) {
      return;
    }

    // Enter the top layer once per opening, including Strict Mode replays. Measure children after their parent is placed. A panel whose page went in the same moment is in no document, and an engine refuses to show it.
    if (measured.current === undefined && popup.isConnected) {
      popup.showPopover?.();
    }

    measured.current = level;
    const viewport = popup.ownerDocument.documentElement;
    const position = positionOf(level, mode, popup);
    if (level.depth === 0) {
      controller.anchor(
        level,
        position.kind === 'trigger'
          ? position.rect
          : position.kind === 'beside'
            ? position.panel
            : undefined,
      );
    }

    const size = popup.getBoundingClientRect();
    // Keep an already-capped body scrolled. Its clipped content still counts toward the natural height used to place it.
    const body =
      popup.style.getPropertyValue('--_max-height') === '' ? null : popup.firstElementChild;
    const natural =
      body === null
        ? size
        : {
            width: size.width,
            height: size.height + Math.max(0, body.scrollHeight - body.clientHeight),
          };
    const room = { width: viewport.clientWidth, height: viewport.clientHeight };
    // A submenu is placed again, beside the row that holds it; the menu itself is placed once for an opening.
    placed.current =
      level.depth === 0 && placed.current !== undefined
        ? keepMenu(placed.current, natural, room)
        : placeMenu(position, natural, room, rtl);
    // A row's tip stands beside the menu, not over the rows the pointer goes to next: after it in the reading direction where there is room for a tip, else on the wider side.
    const left = placed.current.left;
    const right = room.width - left - natural.width;
    const after = rtl ? left : right;
    const tipSide = (after >= TIP_ROOM || after >= (rtl ? right : left)) !== rtl ? 'right' : 'left';
    setLayout({ level, placement: placed.current, tipSide });
  }, [controller, level, mode, parentPlaced, rtl]);

  useLayoutEffect(() => {
    const popup = ref.current;
    if (layout?.level === level && popup !== null) {
      const upward = layout.placement.side === 'top';
      if (upward) {
        // The rows on screen keep their distance from the edge that stays: what comes is above them.
        const body = popup.firstElementChild!;
        const next = body.scrollHeight - body.clientHeight;
        body.scrollTop += next - (past.current ?? next);
        past.current = next;
      }

      describeClippedRows(popup, level);
      controller.panelReady(level, upward);
      if (level.focus === 'none') {
        const active = popup.ownerDocument.activeElement;
        setFocused(popup.contains(active) ? rowAt(level, active)?.index : undefined);
      }
    }
  }, [controller, layout, level]);

  const expanded =
    child?.position.kind === 'branch'
      ? { index: child.position.parentIndex, id: child.id }
      : undefined;
  const active = focused ?? expanded?.index;
  const { model } = level;
  const placement = layout?.placement;

  const panel = (
    <div
      ref={ref}
      id={level.id}
      role="menu"
      aria-label={level.label}
      dir={rtl ? 'rtl' : 'ltr'}
      tabIndex={-1}
      popover={
        typeof HTMLElement !== 'undefined' &&
        typeof HTMLElement.prototype.showPopover === 'function'
          ? 'manual'
          : undefined
      }
      className={styles.root}
      data-ov-area="floating"
      data-ov-menu-popup=""
      data-ov-menu-owner={ownerId}
      data-ov-menu-profile={mode}
      data-ov-side={placement?.side}
      data-ov-tip-side={layout?.tipSide}
      style={{
        '--_x': placement === undefined ? undefined : `${placement.left}px`,
        '--_y': placement === undefined ? undefined : `${placement.top}px`,
        '--_max-width': placement === undefined ? undefined : `${placement.maxWidth}px`,
        '--_max-height':
          placement?.maxHeight === undefined ? undefined : `${placement.maxHeight}px`,
      }}
      onFocus={(event) => {
        setFocused(rowAt(level, event.target)?.index);
      }}
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget)) {
          setFocused(undefined);
        }

        if (event.relatedTarget === null) {
          controller.panelBlur(level);
        }
      }}
      onClick={(event) => {
        if (event.defaultPrevented) {
          return;
        }

        const row = rowAt(level, event.target);
        if (row !== undefined) {
          // A click with no count was made by a key, or by what stands in for one.
          controller.select(level, row, event.detail === 0);
        }
      }}
      onKeyDown={(event) => {
        if (controller.keyDown(level, event.nativeEvent)) {
          event.preventDefault();
          event.stopPropagation();
        }
      }}
      onPointerMove={(event) => {
        if (event.pointerType !== 'touch') {
          controller.pointerMove(level, rowAt(level, event.target), event.clientX, event.clientY);
        }
      }}
      onPointerLeave={(event) => {
        if (event.pointerType !== 'touch') {
          controller.pointerLeave(level, event.relatedTarget);
        }
      }}
      onMouseDown={(event) => {
        // A press on padding or a separator must not take focus out of the tree.
        if (event.button === 0) {
          event.preventDefault();
        }
      }}
    >
      <div
        className={styles.body}
        data-ov-menu-body=""
        data-ov-mark={model.mark ? '' : undefined}
        data-ov-icon={model.icon ? '' : undefined}
        data-ov-arrow={model.arrow ? '' : undefined}
        data-ov-metadata-icon={model.metadataIcon ? '' : undefined}
      >
        <MenuRows nodes={model.nodes} expanded={expanded} />
      </div>
      {model.hinted.length === 0 ? null : (
        <div className={styles.footer} data-ov-menu-footer="" aria-hidden="true">
          <span className={styles.hintSizes}>
            {model.hinted.map((row) => (
              <Hints key={row.index} hints={row.entry.hints} />
            ))}
          </span>
          <span className={styles.hintLine}>
            <Hints hints={active === undefined ? undefined : model.rows[active]?.entry.hints} />
          </span>
        </div>
      )}
    </div>
  );
  return (
    <>
      {panel}
      {child === undefined ? null : (
        <MenuPanel
          key={child.epoch}
          controller={controller}
          level={child}
          view={view}
          parentPlaced={parentPlaced && layout?.level === level}
        />
      )}
    </>
  );
}
