import {
  Button,
  IconButton,
  menuTrigger,
  PaneStack,
  tip,
  useMenu,
  type MenuItem,
  type PaneStackPane,
  type TreeHandle,
} from '@omniviewdev/kit';
import type { TreeMemory } from '@omniviewdev/kit/tree';
import type { ShellTreeNode } from '@omniviewdev/runtime/ui/pages/v1';
import {
  createRef,
  lazy,
  Suspense,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import {
  MAIN_PANE,
  paneKey,
  resetPanes,
  sidebarPanes,
  type PanelStore,
  type SidebarLayout,
} from './core/panel';
import type { ModifierEvent } from './core/tabs';
import type { ShellSidebar, ShellSidebarPane } from './registration';
import { focusPane, paneDefaults, paneRegion } from './paneRegions';
import styles from './Sidebar.module.css';
import { Tree, type TreeIntent } from './Tree';

/** Read when the person first asks for it. */
const SidebarViews = lazy(async () => import('./SidebarViews'));

/** The commands of a header that are buttons; the others are in its More menu. */
const BUTTONS = 2;

/** A header's own mark for F6 while the tree that would take the focus is not there (`useRegionKeys`). */
const CLOSED_TITLE = { 'data-shell-focus': '' } as const;
/** The entry each closed-by-default pane was last opened for, for the window's life: a sidebar that is drawn anew, or whose connection comes back, does not open what the person has closed since. */
const shownIn = new WeakMap<PanelStore, Map<string, string>>();

type SidebarPanesProps = {
  readonly sidebar: ShellSidebar;
  readonly owner: string | undefined;
  readonly layout: SidebarLayout;
  /** Absent: a window with no layout model, whose panes stand at their defaults. */
  readonly store: PanelStore | undefined;
  /** The sidebar's own toggle, in the header that stands at the top. */
  readonly toggle: ReactNode;
  readonly memory: TreeMemory | undefined;
  /** The key of the main tree in the window's memory. */
  readonly treeKey: string;
  readonly onChoose:
    | ((id: string, event: ModifierEvent | undefined, pane?: string) => void)
    | undefined;
  /** The open groups of a tree, with the pane's id when it is not the main one. */
  readonly onOpen: ((open: readonly string[], pane?: string) => void) | undefined;
  readonly onIntent: TreeIntent | undefined;
};

/** How long a tree that is on its way is only said to load. */
const LATE_MS = 5000;

/** The words in the place of a tree, or under one that is not whole. They take the focus from Retry, which goes when it is pressed. */
function PaneWords({
  say,
  alone,
}: {
  readonly say: NonNullable<ShellSidebarPane['say']>;
  readonly alone: boolean;
}) {
  const element = useRef<HTMLDivElement>(null);
  const [late, setLate] = useState(false);
  const busy = say.busy === true;
  useEffect(() => {
    if (!busy) {
      return undefined;
    }

    const timer = setTimeout(() => {
      setLate(true);
    }, LATE_MS);
    return () => {
      clearTimeout(timer);
      setLate(false);
    };
  }, [busy]);
  return (
    <div
      ref={element}
      className={styles.words}
      role="status"
      aria-busy={busy ? 'true' : undefined}
      tabIndex={-1}
      {...(alone ? { 'data-shell-focus': '' } : {})}
    >
      <span>{busy && late ? 'Still loading' : say.text}</span>
      {say.onRetry === undefined ? null : (
        <Button
          size="row"
          variant="secondary"
          onClick={() => {
            element.current?.focus();
            say.onRetry?.();
          }}
        >
          Retry
        </Button>
      )}
    </div>
  );
}

/** One pane's tree, telling what happens in it as its own. */
function PaneTree({
  pane,
  onOpen,
  onChoose,
  onIntent,
  ...tree
}: Omit<Parameters<typeof Tree>[0], 'onOpenChange'> &
  Pick<SidebarPanesProps, 'onOpen' | 'onChoose'> & { readonly pane: string | undefined }) {
  const report = useCallback(
    (open: readonly string[]) => {
      onOpen?.(open, pane);
    },
    [onOpen, pane],
  );
  const choose = useCallback(
    (id: string, event: ModifierEvent | undefined) => {
      onChoose?.(id, event, ...(pane === undefined ? [] : [pane]));
    },
    [onChoose, pane],
  );
  const intend = useCallback<TreeIntent>(
    (id, phase, how) => {
      onIntent?.(id, phase, how, ...(pane === undefined ? [] : [pane]));
    },
    [onIntent, pane],
  );
  return (
    <Tree
      {...tree}
      onOpenChange={onOpen === undefined ? undefined : report}
      onChoose={onChoose === undefined ? undefined : choose}
      onIntent={onIntent === undefined ? undefined : intend}
    />
  );
}

/** The buttons of a pane's header. */
function PaneActions({
  title,
  actions,
  menu,
  id,
}: {
  readonly title: string;
  readonly actions: ShellSidebarPane['actions'];
  readonly menu: string;
  readonly id: string;
}) {
  const more = `More actions for ${title}`;
  return (
    <>
      {actions
        ?.slice(0, BUTTONS)
        .map(({ id: action, label, icon, disabledReason, busy, onSelect }) => (
          <IconButton
            key={action}
            icon={icon}
            label={label}
            variant="ghost"
            size="row"
            disabledReason={disabledReason}
            busy={busy}
            onClick={onSelect}
            {...tip(label)}
          />
        ))}
      <IconButton
        icon="ellipsis"
        label={more}
        variant="ghost"
        size="row"
        data-ov-menu-label={title}
        {...tip('More actions')}
        {...menuTrigger(menu, id)}
      />
    </>
  );
}

/**
 * The expanded sidebar with more trees than one: the kit's `PaneStack` with a tree in each pane, the main one first. The window's layout keeps each pane's share and whether it is closed, by the rail entry and the pane's
 * id; the window's memory of its trees keeps a pane's open groups under the same two, so both stay when the main tree becomes another list. Each pane is a region for F6. What asks for a pane's tree (`source`) is
 * mounted in its body, which only an open pane has. A pane with nothing in it and nothing that asks for it is not drawn.
 */
export function SidebarPanes({
  sidebar,
  owner = '',
  layout,
  store,
  toggle,
  memory,
  treeKey,
  onChoose,
  onOpen,
  onIntent,
}: SidebarPanesProps) {
  const defaults = paneDefaults(sidebar);
  const main: Pick<
    ShellSidebarPane,
    'title' | 'note' | 'nodes' | 'source' | 'say' | 'current' | 'status' | 'actions'
  > &
    Pick<Partial<ShellSidebarPane>, 'mark' | 'onPress' | 'revealed'> = sidebar;
  const extra = sidebar.panes ?? [];
  const drawn = sidebarPanes(layout, owner, defaults).flatMap((state) => {
    const pane = state.id === MAIN_PANE ? main : extra.find((one) => one.id === state.id);
    return pane === undefined || (pane.nodes.length === 0 && pane.source === undefined)
      ? []
      : [{ ...state, pane }];
  });
  const ids = JSON.stringify(defaults.map(({ id }) => id));
  const trees = useMemo(
    () => new Map((JSON.parse(ids) as string[]).map((id) => [id, createRef<TreeHandle>()])),
    [ids],
  );
  const menu = useMenu((key): readonly MenuItem[] | null => {
    const found = drawn.find(({ id }) => id === key);
    if (found === undefined) {
      return null;
    }

    const rest = (found.pane.actions ?? [])
      .slice(BUTTONS)
      .map(({ id, label, icon, disabledReason, onSelect }): MenuItem => ({
        kind: 'action',
        id,
        label,
        icon,
        disabled: disabledReason,
        onSelect: () => {
          onSelect();
        },
      }));
    return [
      ...rest,
      ...(rest.length === 0 ? [] : [{ kind: 'separator', id: 'own' } as const]),
      {
        kind: 'action',
        id: 'host.collapse',
        label: 'Collapse all groups',
        onSelect: () => trees.get(found.id)?.current?.collapseAll(),
      },
      {
        kind: 'action',
        id: 'host.reset',
        label: 'Reset pane sizes',
        onSelect: () =>
          store?.setPanes(
            owner,
            defaults,
            resetPanes(store.getSnapshot().sidebar, owner, defaults),
          ),
      },
      ...(sidebar.views === undefined
        ? []
        : [
            {
              kind: 'action',
              id: 'host.views',
              label: 'Choose views…',
              onSelect: sidebar.views.onOpen,
            } as const,
          ]),
    ];
  });

  // A closed pane that is to show what is on screen opens once for each entry of its own that comes to be current: what the person closes after stays closed.
  const revealing = drawn.filter(
    ({ pane }) => pane.revealed === true && pane.onPress === undefined,
  );
  const reveal = revealing.map(({ id, pane }) => `${id}\u0000${pane.current ?? ''}`).join('\n');
  useEffect(() => {
    if (store === undefined) {
      return;
    }

    const seen = shownIn.get(store) ?? new Map<string, string>();
    shownIn.set(store, seen);
    const open: string[] = [];
    for (const { id, pane, collapsed } of revealing) {
      const key = paneKey(owner, id);
      if (pane.current === undefined) {
        seen.delete(key);
      } else {
        if (collapsed && seen.get(key) !== pane.current) {
          open.push(id);
        }

        seen.set(key, pane.current);
      }
    }

    if (open.length > 0) {
      store.setPanes(
        owner,
        defaults,
        Object.fromEntries(
          drawn.map(({ id, weight, collapsed }) => [
            id,
            { weight, collapsed: collapsed && !open.includes(id) },
          ]),
        ),
      );
    }
  }, [reveal]); // oxlint-disable-line react/exhaustive-deps

  // What the panes' heights are made of: the tree that follows its page looks again when it changes.
  const place = drawn
    .map(({ id, weight, collapsed }) => `${id} ${String(weight)} ${String(collapsed)}`)
    .join();
  const treeOf = (
    id: string,
    nodes: readonly ShellTreeNode[],
    title: string,
    current: string | undefined,
    inset?: boolean,
  ): ReactNode => {
    const first = id === MAIN_PANE;
    const key = first ? treeKey : `${owner}\u0000\u0000${id}`;
    return (
      <PaneTree
        key={key}
        pane={first ? undefined : id}
        onOpen={onOpen}
        label={first ? sidebar.label : title}
        nodes={nodes}
        auxiliary={sidebar.auxiliary}
        open={first ? sidebar.open : undefined}
        current={current}
        accent={sidebar.accent}
        inset={inset}
        memory={memory}
        memoryKey={key}
        onChoose={onChoose}
        onIntent={onIntent}
        handle={trees.get(id)}
        follow
        place={place}
      />
    );
  };

  // A pane may go at any time, and so may what is in one: its tree, the words in its place, a command of its header. The focus that was on what went goes to that pane, else to the first that is left, as the reading order has it, and never to the
  // document. A row that leaves a tree that stays is the tree's own to follow.
  const focused = useRef<{
    readonly element: Element;
    readonly tree: Element | null;
    readonly pane: string | undefined;
  }>(undefined);
  useLayoutEffect(() => {
    const last = focused.current;
    if (last === undefined || last.element.isConnected || last.tree?.isConnected === true) {
      return;
    }

    focused.current = undefined;
    if (
      document.activeElement === document.body &&
      !focusPane(last.pane ?? MAIN_PANE) &&
      !focusPane(MAIN_PANE) &&
      drawn[0] !== undefined
    ) {
      focusPane(drawn[0].id);
    }
  });

  const stack = useRef<HTMLDivElement>(null);
  return (
    <div
      ref={stack}
      className={styles.stack}
      onFocus={({ target }) => {
        const region = target.closest('[data-shell-region]')?.getAttribute('data-shell-region');
        focused.current =
          region == null || !stack.current!.contains(target)
            ? undefined
            : {
                element: target,
                tree: target.closest('[role="tree"]'),
                pane: drawn.find(({ id }) => paneRegion(id) === region)?.id,
              };
      }}
      onBlur={({ target }) => {
        // The window that loses the focus keeps the element that has it; what is taken out of the document is told of by nobody.
        if (document.activeElement !== target) {
          focused.current = undefined;
        }
      }}
    >
      <PaneStack
        key={owner}
        onMove={sidebar.views?.onMove}
        onChange={(next) => {
          store?.setPanes(owner, defaults, next);
        }}
        panes={drawn.map(({ id, weight, collapsed, defaultWeight, pane }, at): PaneStackPane => ({
          id,
          title: pane.title,
          note: pane.note,
          weight,
          collapsed: collapsed || pane.onPress !== undefined,
          defaultWeight,
          status: pane.status,
          current: pane.current !== undefined,
          mark: pane.mark,
          onPress: pane.onPress,
          actions:
            pane.onPress === undefined ? (
              <PaneActions id={id} title={pane.title} actions={pane.actions} menu={menu} />
            ) : undefined,
          end: at === 0 ? toggle : undefined,
          closedTitle: CLOSED_TITLE,
          'data-shell-region': paneRegion(id),
          children: (
            <>
              {pane.source}
              {pane.nodes.length === 0
                ? null
                : treeOf(id, pane.nodes, pane.title, pane.current, pane.mark !== undefined)}
              {pane.say === undefined ? null : (
                <PaneWords say={pane.say} alone={pane.nodes.length === 0} />
              )}
            </>
          ),
        }))}
      />
      {sidebar.views?.open === true ? (
        <Suspense fallback={null}>
          <SidebarViews views={sidebar.views} anchor={stack} />
        </Suspense>
      ) : null}
    </div>
  );
}
