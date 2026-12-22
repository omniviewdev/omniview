import { IconButton, RailItem, RovingGroup, Text, menuTrigger, tip, useMenu } from '@omniviewdev/kit';
import { useCallback, useEffect, useId, useLayoutEffect, useRef, useSyncExternalStore, type ReactNode, type RefObject } from 'react';
import { useCommandChord } from './chords/useKeymap';
import type { Platform } from './core/chords';
import { SIDEBAR_COLLAPSED, sidebarLimits, type PanelStore, type SidebarLayout } from './core/panel';
import type { ModifierEvent } from './core/tabs';
import type { TreeMemory } from '@omniviewdev/kit/tree';
import { useMaybePanel } from './panel/context';
import type { ShellSidebar } from './registration';
import styles from './Sidebar.module.css';
import { flyoutItems, holdsCurrent } from './sidebarMenus';
import { Tree, type TreeIntent } from './Tree';
import { sidebarWidth, useSidebarSplitter } from './useSidebarSplitter';

type SidebarProps = {
  /** Absent while the plugin's frame is on its way: the region is there, at its rectangle, with no title and no tree. */
  readonly sidebar: ShellSidebar | undefined;
  /** An entry was chosen: its id, and the click that chose it (its modifiers pick the disposition, ch16 S64). */
  readonly onChoose: ((id: string, event: ModifierEvent | undefined) => void) | undefined;
  /** The rail entry whose sidebar this is. The tree is another tree when it changes: what was opened in one entry's sidebar stays with that entry, even if another's is called the same and has the same ids. */
  readonly owner: string | undefined;
  /** The groups of the tree that are open on screen, and the rail entry whose tree they are: told when the tree mounts, on each change, and as none when it goes away. */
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
 * node, whose groups open their entries in a flyout (status/ux-sidebar.md). In a window with a panel model its width and collapse are the model's (`PanelState.sidebar`, saved with the panel), and
 * its inline end is a separator in the gutter after it; without one it is the default width, with no separator and no toggle. While the frame is pending it is the same element, busy and empty, so the
 * entries arrive in it without anything moving.
 */
export function Sidebar(props: SidebarProps) {
  const panel = useMaybePanel();
  return panel === null ? <SidebarRegion {...props} /> : <SizedSidebar {...props} store={panel.store} />;
}

/** The sidebar of a window that sizes it: its layout from the model, fitted to the window, and its separator. A drag costs what `../splitter.ts` says: one inline width a frame and no render. */
function SizedSidebar({ store, platform, ...props }: SidebarProps & { readonly store: PanelStore }) {
  const layout = useSyncExternalStore(store.subscribe, () => store.getSnapshot().sidebar);
  const viewport = useViewportWidth();
  // A remembered width that does not fit the window is brought within it for good, on load and on every resize of the window, as the panel's height is (`fitHeight`).
  useEffect(() => {
    store.fitSidebar(viewport);
  }, [store, viewport]);
  const element = useRef<HTMLElement>(null);
  const splitter = useSidebarSplitter(element, store, layout);
  // The focus was inside the sidebar when it collapsed or expanded (by its toggle, its chord or the palette): the control that held it is gone with the form it was in, so the toggle of the new form takes it.
  const inside = useRef(false);
  const collapsed = layout.collapsed;
  useLayoutEffect(() => {
    const doc = element.current?.ownerDocument;
    if (inside.current && (doc?.activeElement === doc?.body || doc?.activeElement === null)) {
      element.current?.querySelector<HTMLElement>('[data-shell-part="sidebarToggle"]')?.focus();
    }
  }, [collapsed]);
  const chord = useCommandChord('host.sidebar.toggle', { platform });
  const id = useId();
  const { min, max } = sidebarLimits(viewport);
  const size = Math.round(sidebarWidth(layout, viewport));
  const toggle = (
    <IconButton
      icon="panel-left"
      label={layout.collapsed ? 'Expand sidebar' : 'Collapse sidebar'}
      variant="ghost"
      data-shell-part="sidebarToggle"
      {...tip(layout.collapsed ? 'Expand sidebar' : 'Collapse sidebar', chord === undefined ? {} : { shortcut: chord.text })}
      onClick={() => {
        store.toggleSidebar();
      }}
    />
  );
  return (
    <>
      <SidebarRegion {...props} platform={platform} id={id} element={element} layout={layout} toggle={toggle} onFocusWithin={(within) => {
        inside.current = within;
      }} />
      <div
        className={styles.handle}
        role="separator"
        aria-orientation="vertical"
        aria-label="Resize sidebar"
        aria-controls={id}
        aria-valuemin={layout.collapsed ? SIDEBAR_COLLAPSED : min}
        aria-valuemax={max}
        aria-valuenow={size}
        aria-valuetext={layout.collapsed ? 'Sidebar collapsed' : `Sidebar ${String(size)} pixels`}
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
        <Column sidebar={sidebar} onChoose={onChoose} toggle={toggle} />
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

/**
 * The collapsed sidebar: the toggle, then one item for each top-level node, drawn with the node's own visual. A group is a flyout (`menuTrigger(…, 'flyout')`): the pointer resting on it, a click, Enter,
 * Space or the right arrow open its entries beside it, and choosing one tells `onChoose` as the tree does. An entry navigates on a click and is named by its tip. The node that holds the page on screen
 * carries the accent bar, and is where F6 lands (else the first).
 */
function Column({ sidebar, onChoose, toggle }: Pick<SidebarProps, 'sidebar' | 'onChoose'> & { readonly toggle: ReactNode }) {
  const nodes = sidebar?.nodes;
  const current = sidebar?.current;
  const flyout = useMenu((key) => {
    const group = key === undefined ? undefined : nodes?.find((node) => node.id === key);
    // The group's name heads its flyout (a labelled group of the kit's menu), so the menu says which group it is; it also names the menu (`data-ov-menu-label`).
    return group?.children === undefined ? null : [{ kind: 'group', id: 'heading', label: group.label, items: flyoutItems(group.children, current, (chosen) => {
      onChoose?.(chosen, undefined);
    }) }];
  });
  const landing = nodes?.find((node) => holdsCurrent(node, current))?.id ?? nodes?.[0]?.id;
  return (
    <>
      <div className={styles.columnHeader} data-shell-part="sidebarHeader">{toggle}</div>
      {sidebar === undefined || nodes === undefined ? null : (
        <div className={styles.column}>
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
                  ? {}
                  : { ...menuTrigger(flyout, node.id, 'flyout'), 'data-ov-menu-label': node.label })}
                onClick={node.children === undefined ? (event) => {
                  onChoose?.(node.id, event);
                } : undefined}
              />
            ))}
          </RovingGroup>
        </div>
      )}
    </>
  );
}
