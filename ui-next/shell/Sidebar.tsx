import { IconButton, RailItem, RovingGroup, Text, menuTrigger, tip, useMenu, type MenuItem } from '@omniviewdev/kit';
import { useCallback, useEffect, useEffectEvent, useId, useLayoutEffect, useRef, useSyncExternalStore, type ReactNode, type RefObject } from 'react';
import { useCommandChord } from './chords/useKeymap';
import type { Platform } from './core/chords';
import { SIDEBAR_COLLAPSED, sidebarLimits, type PanelStore, type SidebarLayout } from './core/panel';
import type { ModifierEvent } from './core/tabs';
import type { TreeMemory } from '@omniviewdev/kit/tree';
import { useMaybePanel } from './panel/context';
import type { ShellSidebar } from './registration';
import styles from './Sidebar.module.css';
import type { ShellTreeNode } from '@omniviewdev/runtime/ui/pages/v1';
import { flyoutGroups, flyoutItems, holdsCurrent } from './sidebarMenus';
import { Tree, useToldIntent, type TreeIntent } from './Tree';
import { sidebarWidth, useSidebarSplitter } from './useSidebarSplitter';

type SidebarProps = {
  /** Absent while the plugin's frame is on its way: the region is there, at its rectangle, with no title and no tree. */
  readonly sidebar: ShellSidebar | undefined;
  /** An entry was chosen: its id, and the click that chose it (its modifiers pick the disposition, ch16 S64). */
  readonly onChoose: ((id: string, event: ModifierEvent | undefined) => void) | undefined;
  /** The rail entry whose sidebar this is. The tree is another tree when it changes: what was opened in one entry's sidebar stays with that entry, even if another's is called the same and has the same ids. */
  readonly owner: string | undefined;
  /** The groups whose entries are on screen, and the rail entry whose sidebar they are of: the tree's open groups (told when it mounts, on each change, and as none when it goes away), or, collapsed, those of the open flyout. */
  readonly onOpen: ((owner: string | undefined, open: readonly string[]) => void) | undefined;
  /** What the window remembers of its sidebars' trees: the tree of this entry recalls its groups there when it mounts, so a plugin that stopped and was loaded again shows them as they were left. Absent: the tree forgets with its screen. */
  readonly memory?: TreeMemory | undefined;
  /** An entry may be chosen soon: the pointer rests on it or the focus is on it (`on`), or it no longer does (`off`), and which of the two it was. Told as the tree tells it. */
  readonly onIntent?: TreeIntent | undefined;
  readonly platform: Platform;
};

const subscribeResize = (listener: () => void): (() => void) => {
  window.addEventListener('resize', listener);
  return () => {
    window.removeEventListener('resize', listener);
  };
};

/** The window's width: what the sidebar's limits and its separator's `aria-valuenow` are read against. It changes when the window is resized, and for nothing else. */
const useViewportWidth = (): number => useSyncExternalStore(subscribeResize, () => window.innerWidth, () => 0);

/**
 * The sidebar: a navigation landmark named by the registration. Expanded, it is the header's title and toggle above the tree; collapsed, a 40 px column of the toggle and one icon for each top-level
 * node, whose groups open their entries in a flyout. In a window with a panel model its width and collapse are the model's (`PanelState.sidebar`, saved with the panel), and
 * its inline end is a separator in the gutter after it; without one it is the default width, with no separator and no toggle. While the frame is pending it is the same element, busy and empty, so the
 * entries arrive in it without anything moving.
 */
export function Sidebar(props: SidebarProps) {
  const panel = useMaybePanel();
  return panel === null ? <SidebarRegion {...props} /> : <SizedSidebar {...props} store={panel.store} />;
}

/** The sidebar of a window that sizes it: its layout from the model, fitted to the window, and its separator. A drag costs what `@omniviewdev/kit/splitter` says: one inline width a frame, and a render only when it crosses the collapse line, which changes the form drawn. */
function SizedSidebar({ store, platform, ...props }: SidebarProps & { readonly store: PanelStore }) {
  const layout = useSyncExternalStore(store.subscribe, () => store.getSnapshot().sidebar);
  const viewport = useViewportWidth();
  // A remembered width that does not fit the window is brought within it for good, on load and on every resize of the window, as the panel's height is (`fitHeight`).
  useEffect(() => {
    store.fitSidebar(viewport);
  }, [store, viewport]);
  const element = useRef<HTMLElement>(null);
  const { splitter, collapsed: drawnCollapsed, previewing } = useSidebarSplitter(element, store, layout);
  // What is on screen: the model's layout, in the form a drag shows while it has crossed the collapse line.
  const drawn = drawnCollapsed === layout.collapsed ? layout : { ...layout, collapsed: drawnCollapsed };
  // The focus was inside the sidebar when it collapsed or expanded (by its toggle or its chord): the control that held it is gone with the form it was in, so the toggle of the new form takes it. The palette
  // took the focus before its command ran and gives it back itself (`palette/focus.ts`): to the page when the toggle removed what had it.
  const inside = useRef(false);
  useLayoutEffect(() => {
    const doc = element.current?.ownerDocument;
    if (inside.current && (doc?.activeElement === doc?.body || doc?.activeElement === null)) {
      element.current?.querySelector<HTMLElement>('[data-shell-part="sidebarToggle"]')?.focus();
    }
  }, [drawnCollapsed]);
  const chord = useCommandChord('host.sidebar.toggle', { platform });
  const id = useId();
  const { min, max } = sidebarLimits(viewport);
  const size = Math.round(sidebarWidth(drawn, viewport));
  const toggle = (
    <IconButton
      icon="panel-left"
      label={drawn.collapsed ? 'Expand sidebar' : 'Collapse sidebar'}
      variant="ghost"
      data-shell-part="sidebarToggle"
      {...tip(drawn.collapsed ? 'Expand sidebar' : 'Collapse sidebar', chord === undefined ? {} : { shortcut: chord.text })}
      onClick={() => {
        store.toggleSidebar();
      }}
    />
  );
  // A drag that has crossed the collapse line draws a width the model does not hold: an expanded form then claims no pixels.
  const unmeasured = previewing && !drawn.collapsed;
  return (
    <>
      <SidebarRegion {...props} platform={platform} id={id} element={element} layout={drawn} toggle={toggle} onFocusWithin={(within) => {
        inside.current = within;
      }} />
      <div
        className={styles.handle}
        role="separator"
        aria-orientation="vertical"
        aria-label="Resize sidebar"
        aria-controls={id}
        aria-valuemin={drawn.collapsed ? SIDEBAR_COLLAPSED : min}
        aria-valuemax={max}
        aria-valuenow={unmeasured ? undefined : size}
        aria-valuetext={drawn.collapsed ? 'Sidebar collapsed' : unmeasured ? 'Sidebar expanded' : `Sidebar ${String(size)} pixels`}
        tabIndex={0}
        data-shell-part="sidebarHandle"
        onPointerDown={splitter.pointerDown}
        onPointerMove={splitter.pointerMove}
        onPointerUp={splitter.pointerUp}
        onPointerCancel={splitter.cancel}
        onLostPointerCapture={splitter.cancel}
        onKeyDown={splitter.key}
        onDoubleClick={splitter.reset}
      />
    </>
  );
}

type RegionProps = SidebarProps & {
  readonly id?: string | undefined;
  readonly element?: RefObject<HTMLElement | null> | undefined;
  readonly layout?: SidebarLayout | undefined;
  readonly toggle?: ReactNode;
  /** Told whether the focus is inside the region: what `SizedSidebar` gives back when a change of form removed the control that held it. */
  readonly onFocusWithin?: ((within: boolean) => void) | undefined;
};

function SidebarRegion({ sidebar, owner, onChoose, onOpen, memory, onIntent, id, element, layout, toggle, onFocusWithin }: RegionProps) {
  const report = useCallback(
    (open: readonly string[]) => {
      onOpen?.(owner, open);
    },
    [onOpen, owner],
  );
  // The tree of one entry's sidebar, by the entry and by its name: what a user opened in one is that tree's (the key of the element and of the memory are the same), even when another is called the same and has the same ids.
  const treeKey = `${owner ?? ''}\u0000${sidebar?.label ?? ''}`;
  const collapsed = layout?.collapsed === true;
  return (
    <nav
      ref={element}
      id={id}
      className={styles.sidebar}
      data-shell-region="sidebar"
      data-collapsed={collapsed ? '' : undefined}
      aria-label={sidebar?.label ?? 'Loading navigation'}
      aria-busy={sidebar === undefined ? 'true' : undefined}
      style={{ '--_size': layout?.width == null ? undefined : `${String(layout.width)}px` }}
      onFocus={onFocusWithin === undefined ? undefined : () => {
        onFocusWithin(true);
      }}
      onBlur={onFocusWithin === undefined ? undefined : (event) => {
        // A blur to nowhere is the focused control removed (an engine may say so), or the window left: the focus has not gone elsewhere in the window.
        if (event.relatedTarget !== null) {
          onFocusWithin(event.currentTarget.contains(event.relatedTarget));
        }
      }}
    >
      {collapsed ? (
        <Column sidebar={sidebar} revision={treeKey} onChoose={onChoose} onOpen={onOpen === undefined ? undefined : report} onIntent={onIntent} toggle={toggle} />
      ) : (
        <>
          <div className={styles.header} data-shell-part="sidebarHeader">
            <span className={styles.title}>{sidebar === undefined ? null : <Text as="h2" variant="title">{sidebar.title}</Text>}</span>
            {toggle}
          </div>
          {sidebar === undefined ? null : <Tree key={treeKey} label={sidebar.label} nodes={sidebar.nodes} auxiliary={sidebar.auxiliary} open={sidebar.open} current={sidebar.current} accent={sidebar.accent} memory={memory} memoryKey={treeKey} onChoose={onChoose} onOpenChange={onOpen === undefined ? undefined : report} onIntent={onIntent} />}
        </>
      )}
    </nav>
  );
}

type ColumnProps = Pick<SidebarProps, 'sidebar' | 'onChoose' | 'onIntent'> & {
  /** Which sidebar this is: an open flyout closes when it becomes another's. */
  readonly revision: string;
  readonly onOpen: ((open: readonly string[]) => void) | undefined;
  readonly toggle: ReactNode;
};

/** The flyout on screen: its group, and how it is given the group's entries again. */
type OpenFlyout = { readonly id: string; readonly update: (items: readonly MenuItem[] | null) => void };

/**
 * The collapsed sidebar: the toggle, then one item for each top-level node, drawn with the node's own visual. A group is a flyout (`menuTrigger(…, 'flyout')`): the pointer resting on it, a click, Enter,
 * Space or the right arrow open its entries beside it, and choosing one tells `onChoose` as the tree does. An entry navigates on a click and is named by its tip. The node that holds the page on screen
 * carries the accent bar, and is where F6 lands (else the first). The groups of the open flyout are told as open, so the plugin loads their counts, and the flyout takes them as they arrive.
 */
function Column({ sidebar, revision, onChoose, onOpen, onIntent, toggle }: ColumnProps) {
  const nodes = sidebar?.nodes;
  const current = sidebar?.current;
  const excluded = sidebar?.auxiliary?.group;
  const told = useToldIntent(onIntent);
  const shown = useRef<OpenFlyout | undefined>(undefined);
  // An open flyout's items outlive the render that made them: they call what the last render was given.
  const latest = useRef({ onChoose, onIntent });
  useLayoutEffect(() => {
    latest.current = { onChoose, onIntent };
  });
  const choose = useCallback((chosen: string) => {
    latest.current.onChoose?.(chosen, undefined);
  }, []);
  const intent = useCallback<TreeIntent>((entry, phase, how) => {
    latest.current.onIntent?.(entry, phase, how);
  }, []);
  // The group's name heads its flyout (a labelled group of the kit's menu), so the menu says which group it is; it also names the menu (`data-ov-menu-label`).
  const itemsOf = (group: ShellTreeNode): readonly MenuItem[] => [{ kind: 'group', id: 'heading', label: group.label, items: flyoutItems(group.children ?? [], current, choose, intent) }];
  const groupAt = (key: string | undefined) => nodes?.find((node) => node.id === key && node.children !== undefined);
  const flyout = useMenu((key) => {
    const group = groupAt(key);
    if (group === undefined) {
      return null;
    }

    return {
      items: itemsOf(group),
      subscribe: (update) => {
        const opened = { id: group.id, update };
        shown.current = opened;
        onOpen?.(flyoutGroups(group, excluded));
        return () => {
          if (shown.current === opened) {
            shown.current = undefined;
            onOpen?.([]);
          }
        };
      },
    };
  }, revision);

  const refresh = useEffectEvent(() => {
    const opened = shown.current;
    if (opened === undefined) {
      return;
    }

    const group = groupAt(opened.id);
    opened.update(group === undefined ? null : itemsOf(group));
    if (group !== undefined) {
      onOpen?.(flyoutGroups(group, excluded));
    }
  });
  useLayoutEffect(() => {
    refresh();
  }, [nodes, current]);
  // The column that goes away (the sidebar expands) says none are open before the tree says which of its own are: the menu closes later, and says nothing then.
  useLayoutEffect(
    () => () => {
      if (shown.current !== undefined) {
        shown.current = undefined;
        onOpen?.([]);
      }
    },
    [onOpen],
  );

  const landing = nodes?.find((node) => holdsCurrent(node, current))?.id ?? nodes?.[0]?.id;
  return (
    <>
      <div className={styles.columnHeader} data-shell-part="sidebarHeader">{toggle}</div>
      {sidebar === undefined || nodes === undefined ? null : (
        <div
          className={styles.column}
          data-shell-part="sidebarColumn"
          onFocus={(event) => {
            const entry = event.target.getAttribute('data-sidebar-entry');
            if (entry !== null) {
              told?.(entry, 'on', 'focus');
            }
          }}
          onBlur={(event) => {
            const entry = event.target.getAttribute('data-sidebar-entry');
            if (entry !== null) {
              told?.(entry, 'off', 'focus');
            }
          }}
        >
          <RovingGroup label={sidebar.label} kind="column" data-ov-tip-side="right">
            {nodes.map((node) => (
              <RailItem
                key={node.id}
                icon={node.icon}
                visual={{ visual: node.visual, fallback: node.icon }}
                label={node.label}
                current={holdsCurrent(node, current)}
                data-shell-focus={node.id === landing ? '' : undefined}
                data-shell-part="sidebarNode"
                {...(node.children === undefined
                  ? {
                    'data-sidebar-entry': node.id,
                    onClick: (event) => {
                      onChoose?.(node.id, event);
                    },
                    onPointerOver: (event) => {
                      // Over fires again as the pointer crosses the item's own parts.
                      if (event.pointerType !== 'touch' && !(event.relatedTarget instanceof Node && event.currentTarget.contains(event.relatedTarget))) {
                        told?.(node.id, 'on', 'pointer');
                      }
                    },
                    onPointerLeave: () => {
                      told?.(node.id, 'off', 'pointer');
                    },
                  }
                  : { ...menuTrigger(flyout, node.id, 'flyout'), 'data-ov-menu-label': node.label })}
              />
            ))}
          </RovingGroup>
        </div>
      )}
    </>
  );
}
