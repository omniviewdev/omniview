import {
  Suspense,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactElement,
  type ReactNode,
} from 'react';
import { PlacementBoundary } from '../../../page';
import type { SidebarLayoutStore } from '../../../page/columnLayout';
import {
  MAIN_PANE,
  PANE_WEIGHT,
  paneKey,
  type ShellPaneAction,
  type ShellSidebar,
  type ShellSidebarPane,
} from '../../../shell';
import type {
  ContributionV1,
  PaneContextV1,
  SidebarNodeV1,
  SidebarPaneActionV1,
  SidebarPaneHeaderV1,
  SidebarPaneV1,
  SidebarV1,
  TreeV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import {
  openable,
  paneHeader,
  readPanes,
  readTree,
  unconnected,
  type TreeLimits,
} from '../../../../packages/omniviewdev-runtime/src/ui/contract/admit';
import { Published } from '../context/published';
import { tellAuthor, useSidebarContext, type SidebarHookProps } from './sidebarContext';
import { PLUGIN_TREE_PREFIX } from './sidebarMount';
import { arrangeViews } from './sidebarViews';

// The panes under the main tree of a sidebar (`SidebarV1.panes`): what each has to draw, from its plugin's words and from what its hooks answered. A pane's header hook is always mounted. Its tree's hook is in the element the shell mounts in the
// pane's body or flyout (`ShellSidebarPane.source`), so it runs while the tree can be seen and at no other time. A hook of another pane, or of the main tree, is never touched by what one of them does.

/** What the window draws at most. It is the host's own rule and no reason to refuse a plugin: what is over it is left out and said, and a person can always reach a tree that is, in the list of views. */
export const SIDEBAR_LIMITS = Object.freeze({
  /** Trees of the plugin under its main one. */ panes: 16,
  tree: Object.freeze<TreeLimits>({ nodes: 1000, levels: 8 }),
  /** Answers of one tree that are drawn in a second. */ answers: 4,
});

type Drawable = ReadonlyArray<Omit<ShellPaneAction, 'onSelect'>>;
type HeldHeader = { readonly status: SidebarPaneHeaderV1['status']; readonly actions: Drawable };
/** What a tree's hook answered, and the run it answered in (`runOf`): of another connection, or of another load of the plugin, it says nothing. `threw`: the hook did not answer. */
type HeldTree = { readonly run: string } & (
  | { readonly state: 'loading' | 'threw' }
  | {
      readonly state: 'ready';
      readonly nodes: readonly SidebarNodeV1[];
      readonly actions: Drawable;
      readonly left: number;
    }
  | { readonly state: 'unavailable'; readonly reason: keyof typeof REASON }
);

/** The panes that `usePanes` answered, without their hooks, and the run it answered in. */
type HeldPanes = {
  readonly run: string;
  readonly panes: ReadonlyArray<
    Omit<SidebarPaneV1, 'useTree' | 'useHeader'> & {
      readonly tree: boolean;
      readonly header: boolean;
    }
  >;
};

/** What the hooks of every pane answered, by `paneKey`, as plain data, and apart from it the functions they gave: a hook makes those anew on every render, and a press runs the last. */
export type PaneStores = {
  readonly headers: Published<HeldHeader>;
  readonly trees: Published<HeldTree>;
  /** By plugin; and each pane whole, by `paneKey`, as its plugin first gave it. */
  readonly found: Published<HeldPanes>;
  readonly given: Map<string, SidebarPaneV1>;
  /** The plugin whose list of views is open, under `open`. */
  readonly choosing: Published<string | null>;
  readonly commands: Record<'header' | 'tree', Map<string, readonly SidebarPaneActionV1[]>>;
  readonly retries: Map<string, () => void>;
  /** The command of a pane's header, from whichever hook gave it. */
  readonly command: (key: string, id: string) => SidebarPaneActionV1 | undefined;
};

export function createPaneStores(): PaneStores {
  const commands = {
    header: new Map<string, readonly SidebarPaneActionV1[]>(),
    tree: new Map<string, readonly SidebarPaneActionV1[]>(),
  };
  return {
    headers: new Published(),
    trees: new Published(),
    found: new Published(),
    given: new Map(),
    choosing: new Published(),
    commands,
    retries: new Map(),
    command: (key, id) =>
      [...(commands.header.get(key) ?? []), ...(commands.tree.get(key) ?? [])].find(
        (one) => one.id === id,
      ),
  };
}

const plain = (actions: readonly SidebarPaneActionV1[]): Drawable =>
  actions.map(({ id, label, icon, disabledReason, busy }) => ({
    id,
    label,
    icon,
    disabledReason,
    busy: busy === true,
  }));

type HookProps<Hook> = {
  readonly hooks: SidebarHookProps;
  readonly pane: string;
  readonly use: Hook;
  readonly pages: ContributionV1['pages'];
  /** Whether the tree is read in a connection. */
  readonly bound: boolean;
  readonly stores: PaneStores;
  readonly at: string;
};

/** What a hook of a pane is told: the sidebar's context, with the open groups of its own tree and the pane it is of. */
function usePaneContext(
  {
    plugin,
    route,
    open,
    panelHost,
    graph,
    connections,
    selection,
    dimensions,
    readIn,
    tree,
  }: SidebarHookProps,
  pane: string,
): PaneContextV1 {
  const context = useSidebarContext(
    plugin,
    route,
    open,
    panelHost,
    graph,
    connections,
    selection,
    dimensions,
    readIn,
    tree,
  );
  return useMemo(() => ({ ...context, pane }), [context, pane]);
}

/** Runs a pane's header hook, whether the pane is open or closed. */
function HeaderSource({
  hooks,
  pane,
  use: useHeader,
  pages,
  bound,
  stores,
  at,
}: HookProps<NonNullable<SidebarPaneV1['useHeader']>>) {
  const answer = useHeader(usePaneContext(hooks, pane));
  useLayoutEffect(() => {
    const { status, actions, problems } = paneHeader(answer, pages, bound);
    tellAuthor(`${hooks.plugin} sidebar pane ${pane}`, problems, pages);
    stores.commands.header.set(at, actions);
    stores.headers.publish(at, { status, actions: plain(actions) });
  }, [stores, hooks.plugin, pane, at, answer, pages, bound]);

  return null;
}

/** What a pane's header has when its hook fails: nothing. */
function NoHeader({ stores, at }: Pick<HookProps<never>, 'stores' | 'at'>) {
  useLayoutEffect(() => {
    stores.headers.publish(at, { status: undefined, actions: [] });
  }, [stores, at]);

  return null;
}

/** Calls `hold` with each new answer, at most `SIDEBAR_LIMITS.answers` times in a second for the answers that changed something: a later one waits, and the last is always held. */
function usePaced(answer: TreeV1, hold: (answer: TreeV1) => boolean): void {
  const held = useRef<readonly number[]>([]);
  const [failure, setFailure] = useState<{ readonly error: unknown }>();
  if (failure !== undefined) {
    // An answer that is held back is read in a timer, where no boundary is: what is wrong with it is thrown here, in the tree's own.
    throw failure.error;
  }

  useLayoutEffect(() => {
    const take = () => {
      if (hold(answer)) {
        held.current = [...held.current, performance.now()].slice(-SIDEBAR_LIMITS.answers);
      }
    };

    const oldest = held.current.length < SIDEBAR_LIMITS.answers ? undefined : held.current[0];
    const wait = oldest === undefined ? 0 : oldest + 1000 - performance.now();
    if (wait <= 0) {
      take();
      return undefined;
    }

    const timer = setTimeout(() => {
      try {
        take();
      } catch (error) {
        setFailure({ error });
      }
    }, wait);
    return () => {
      clearTimeout(timer);
    };
  }, [answer, hold]);
}

type TreeProps = HookProps<NonNullable<SidebarPaneV1['useTree']>> & { readonly run: string };

function TreeHook({ hooks, pane, use: useTree, pages, bound, stores, at, run }: TreeProps) {
  const answer = useTree(usePaneContext(hooks, pane));
  const { plugin } = hooks;
  usePaced(
    answer,
    useCallback(
      (next: TreeV1) => {
        const { problems, ...read } = readTree(next, pages, bound, SIDEBAR_LIMITS.tree);
        tellAuthor(`${plugin} sidebar pane ${pane}`, problems, pages);
        stores.commands.tree.set(at, read.state === 'ready' ? read.actions : []);
        return stores.trees.publish(
          at,
          read.state === 'ready'
            ? { ...read, run, actions: plain(read.actions) }
            : { ...read, run },
        );
      },
      [stores, plugin, pane, at, run, pages, bound],
    ),
  );
  return null;
}

/** A tree whose hook threw, until the person asks for it again. */
function Threw({
  stores,
  at,
  run,
  retry,
}: Pick<TreeProps, 'stores' | 'at' | 'run'> & { readonly retry: () => void }) {
  useLayoutEffect(() => {
    stores.commands.tree.delete(at);
    stores.trees.publish(at, { run, state: 'threw' });
    stores.retries.set(at, () => {
      stores.trees.publish(at, { run, state: 'loading' });
      retry();
    });
    return () => {
      stores.retries.delete(at);
    };
  }, [stores, at, run, retry]);

  return null;
}

/** What asks for a pane's tree: its hook, which starts again in another connection. A hook that throws or suspends stops here. */
function TreeSource(props: TreeProps) {
  const { stores, at, run, hooks, pane } = props;
  return (
    <PlacementBoundary
      placement={`${hooks.plugin} sidebar pane ${pane}`}
      plugin={hooks.plugin}
      fallback={(retry) => <Threw stores={stores} at={at} run={run} retry={retry} />}
    >
      <Suspense fallback={null}>
        <TreeHook {...props} />
      </Suspense>
    </PlacementBoundary>
  );
}

type PanesProps = {
  readonly hooks: SidebarHookProps;
  readonly usePanes: NonNullable<SidebarV1['usePanes']>;
  readonly contribution: ContributionV1;
  readonly stores: PaneStores;
  readonly run: string;
};

/** Runs a sidebar's `usePanes`. What it does not know yet changes nothing. */
function PanesSource({
  hooks: { plugin, route, open, panelHost, graph, connections, selection, dimensions, readIn },
  usePanes,
  contribution,
  stores,
  run,
}: PanesProps) {
  const answer = usePanes(
    useSidebarContext(
      plugin,
      route,
      open,
      panelHost,
      graph,
      connections,
      selection,
      dimensions,
      readIn,
    ),
  );
  useLayoutEffect(() => {
    const read = readPanes(answer, contribution.sidebar.panes?.map(({ id }) => id) ?? []);
    if (read === undefined) {
      return;
    }

    tellAuthor(`${plugin} sidebar`, read.problems, contribution.pages);
    const last = stores.found.get(plugin);
    const known = last?.run === run ? last.panes : [];
    for (const pane of read.panes) {
      // A pane that was there in this run keeps the hooks it runs: a hook that is another function may call other hooks.
      if (!known.some(({ id }) => id === pane.id)) {
        stores.given.set(paneKey(plugin, pane.id), pane);
      }
    }

    stores.found.publish(plugin, {
      run,
      panes: read.panes.map(({ useTree, useHeader, ...pane }) => ({
        ...pane,
        tree: useTree !== undefined,
        header: useHeader !== undefined,
      })),
    });
  }, [answer, contribution, stores, plugin, run]);
  return null;
}

/** The panes of a sidebar whose `usePanes` fails: none but the static ones. */
function NoPanes({
  stores,
  plugin,
  run,
}: {
  readonly stores: PaneStores;
  readonly plugin: string;
  readonly run: string;
}) {
  useLayoutEffect(() => {
    stores.found.publish(plugin, { run, panes: [] });
  }, [stores, plugin, run]);

  return null;
}

const loads = new WeakMap<ContributionV1, number>();
let lastLoad = 0;

/** What one run of a tree's hook is of: this load of the plugin, and the connection. */
function runOf(contribution: ContributionV1, { connection, bare }: PlaceOfSidebar): string {
  const load = loads.get(contribution) ?? ++lastLoad;
  loads.set(contribution, load);
  return JSON.stringify([load, bare, connection ?? null]);
}

/** Where the sidebar on the rail is read. */
type PlaceOfSidebar = {
  readonly plugin: string;
  readonly connection: string | undefined;
  /** Its page is read in no connection. */
  readonly bare: boolean;
  /** Its trees are read in a connection, so that an object an entry names is one of it. */
  readonly bound: boolean;
};

/** A pane as the shell draws it, but for the current entry and what its commands do, which the window says; and what asks for its header. */
export type DrawnPane = Omit<ShellSidebarPane, 'current' | 'actions'> & {
  readonly nodes: readonly SidebarNodeV1[];
  readonly actions: Drawable;
  readonly header: ReactElement | null;
};

/** Each key's value, the same list until one of them changes. */
function useHeld<Value>(
  held: Published<Value>,
  keys: readonly string[],
): ReadonlyArray<Value | undefined> {
  const last = useRef<ReadonlyArray<Value | undefined>>([]);
  return useSyncExternalStore(held.subscribe, () => {
    const next = keys.map((key) => held.get(key));
    if (
      next.length !== last.current.length ||
      next.some((value, at) => value !== last.current[at])
    ) {
      last.current = next;
    }

    return last.current;
  });
}

const NO_PANES: readonly SidebarPaneV1[] = [];
const REASON = {
  'no-access': 'You have no access to this.',
  'not-lent': 'The plugin was not given this.',
  'not-running': 'The plugin is not running.',
  failed: 'This could not be read.',
} as const;

/** What the window says of a tree in its own words: nothing of one that is whole, or that has its skeleton while it loads. */
function wordsOf(
  tree: HeldTree | undefined,
  title: string,
  skeleton: boolean,
  onRetry: () => void,
): ShellSidebarPane['say'] {
  switch (tree?.state) {
    case 'ready':
      return tree.nodes.length === 0
        ? { text: 'Nothing here.' }
        : tree.left === 0
          ? undefined
          : { text: `${tree.left.toLocaleString('en')} more entries are not shown.` };
    case 'unavailable':
      return { text: REASON[tree.reason] };
    case 'threw':
      return { text: `${title} could not be shown.`, onRetry };
    case 'loading':
    case undefined:
      return skeleton ? undefined : { text: 'Loading…', busy: true };
  }
}

/** The panes a plugin has now: its static ones, then what its `usePanes` last answered in this run. */
function usePanesOf(
  stores: PaneStores,
  contribution: ContributionV1 | undefined,
  plugin: string,
  run: string | undefined,
): readonly SidebarPaneV1[] {
  const found = useSyncExternalStore(stores.found.subscribe, () => stores.found.get(plugin));
  const fixed = contribution?.sidebar.panes ?? NO_PANES;
  const live =
    contribution?.sidebar.usePanes !== undefined && found?.run === run ? found : undefined;
  return useMemo(
    () =>
      live === undefined || live.panes.length === 0
        ? fixed
        : [
            ...fixed,
            ...live.panes.map(({ tree, header, ...pane }): SidebarPaneV1 => {
              const { useTree, useHeader } = stores.given.get(paneKey(plugin, pane.id)) ?? {};
              return { ...pane, ...(tree ? { useTree } : {}), ...(header ? { useHeader } : {}) };
            }),
          ],
    [stores, plugin, fixed, live],
  );
}

export type SidebarTrees = {
  /** The panes that are shown and have something to draw or somebody to ask, from the top. */
  readonly panes: readonly DrawnPane[];
  /** Their ids with the main tree's among them. */
  readonly order: readonly string[];
  readonly views: ShellSidebar['views'];
  /** What asks which panes there are. */
  readonly source: ReactElement | null;
};

const NO_TREES: SidebarTrees = { panes: [], order: [MAIN_PANE], views: undefined, source: null };
const NONE_KEPT = { trees: [], writable: false } as const;
const NO_STOP = () => () => undefined;

/** The trees that are not the plugin's own, which the window draws of others: `above` stand before the plugin's panes, `below` after them, until the person moves one. */
export type OtherPanes = {
  readonly above: readonly DrawnPane[];
  readonly below: readonly DrawnPane[];
};

/** The trees of the sidebar on the rail beside its main one, as the person arranged them. `hooksOf` is what the hooks of a tree are called with, by its `paneKey`, or of the sidebar itself. */
export function useSidebarPanes(
  stores: PaneStores,
  contribution: ContributionV1 | undefined,
  place: PlaceOfSidebar,
  layouts: SidebarLayoutStore | undefined,
  hooksOf: (tree?: string) => SidebarHookProps | undefined,
  others: OtherPanes,
): SidebarTrees {
  const { plugin, bare, bound } = place;
  const run = contribution && runOf(contribution, place);
  const all = usePanesOf(stores, contribution, plugin, run);
  const kept = useSyncExternalStore(
    layouts?.subscribe ?? NO_STOP,
    layouts?.snapshot ?? (() => NONE_KEPT),
  );
  const choosing = useSyncExternalStore(
    stores.choosing.subscribe,
    () => stores.choosing.get('open') === plugin,
  );
  const title =
    (bare ? contribution?.sidebar.pluginScope?.title : undefined) ??
    contribution?.sidebar.title ??
    '';
  // A tree of another plugin that is called what one of this plugin's is called says which it is.
  const taken = new Set([title, ...all.map((pane) => pane.title)].map((one) => one.toLowerCase()));
  const told = (pane: DrawnPane): DrawnPane =>
    pane.note === undefined && taken.has(pane.title.toLowerCase())
      ? { ...pane, note: pane.id.slice(PLUGIN_TREE_PREFIX.length) }
      : pane;
  const above = others.above.map(told);
  const below = others.below.map(told);
  const theirs = [...above, ...below];
  // The list is made anew only when its trees change: what is drawn from it stays as it was through a render of the window.
  const listed = `${JSON.stringify([[MAIN_PANE, title], ...[...above, ...all, ...below].map((pane) => [pane.id, pane.title])])}`;
  const lastOnes = `${JSON.stringify(below.map((pane) => pane.id))}`;
  const { shown, list } = useMemo(() => {
    const views = (JSON.parse(listed) as ReadonlyArray<readonly [string, string]>).map(
      ([id, name]) => ({ id, title: name }),
    );
    const last = JSON.parse(lastOnes) as readonly string[];
    // Others' trees are bounded where they are placed, and take none of the plugin's own places.
    const most =
      SIDEBAR_LIMITS.panes + views.filter(({ id }) => id.startsWith(PLUGIN_TREE_PREFIX)).length;
    return arrangeViews(
      views,
      kept.trees,
      most,
      kept.writable ? layouts?.write : undefined,
      new Set(last),
    );
  }, [listed, lastOnes, kept, layouts]);
  const panes = useMemo(
    () => shown.flatMap((id) => all.filter((pane) => pane.id === id)),
    [shown, all],
  );
  const keys = panes.map((pane) => paneKey(plugin, pane.id));
  const headers = useHeld(stores.headers, keys);
  const trees = useHeld(stores.trees, keys);
  const skeletons = useMemo(
    () =>
      contribution === undefined
        ? []
        : panes.map(({ nodes = [] }) =>
            openable(
              bare ? unconnected(nodes, contribution.pages) : nodes,
              contribution.pages,
              bound,
            ),
          ),
    [contribution, panes, bare, bound],
  );
  const isOver = list.note !== undefined && all.length > SIDEBAR_LIMITS.panes;
  useEffect(() => {
    if (contribution !== undefined && isOver) {
      tellAuthor(
        `${plugin} sidebar`,
        [
          `it has more than ${String(SIDEBAR_LIMITS.panes)} panes, and the window draws the first ${String(SIDEBAR_LIMITS.panes)}`,
        ],
        contribution.pages,
      );
    }
  }, [contribution, isOver, plugin]);
  if (contribution === undefined || run === undefined) {
    return NO_TREES;
  }

  const {
    pages,
    sidebar: { usePanes },
  } = contribution;
  const hooks = hooksOf();
  const drawn = panes.flatMap(
    (
      { id, title, icon, visual, size, collapsed, useTree, useHeader },
      index,
    ): readonly DrawnPane[] => {
      const at = keys[index] ?? '';
      const hooks = hooksOf(at);
      const held = trees[index];
      const tree = useTree !== undefined && held?.run === run ? held : undefined;
      const skeleton = skeletons[index] ?? [];
      const nodes = tree?.state === 'ready' ? tree.nodes : skeleton;
      if (nodes.length === 0 && (useTree === undefined || hooks === undefined)) {
        return [];
      }

      const source: ReactNode =
        useTree === undefined || hooks === undefined ? undefined : (
          <TreeSource
            key={`${at} ${run}`}
            hooks={hooks}
            pane={id}
            use={useTree}
            pages={pages}
            bound={bound}
            stores={stores}
            at={at}
            run={run}
          />
        );
      const header = useHeader === undefined ? undefined : headers[index];
      const own = header?.actions ?? [];
      return [
        {
          id,
          title,
          icon,
          visual,
          nodes,
          source,
          weight: size ?? PANE_WEIGHT,
          collapsed,
          status: header?.status,
          say:
            useTree === undefined
              ? undefined
              : wordsOf(tree, title, skeleton.length > 0, () => stores.retries.get(at)?.()),
          actions:
            tree?.state === 'ready'
              ? [
                  ...own,
                  ...tree.actions.filter((action) => !own.some((one) => one.id === action.id)),
                ]
              : own,
          header:
            useHeader === undefined || hooks === undefined ? null : (
              <PlacementBoundary
                key={`${at} ${run}`}
                placement={`${plugin} sidebar pane ${id} header`}
                plugin={plugin}
                fallback={() => <NoHeader stores={stores} at={at} />}
              >
                <Suspense fallback={<NoHeader stores={stores} at={at} />}>
                  <HeaderSource
                    hooks={hooks}
                    pane={id}
                    use={useHeader}
                    pages={pages}
                    bound={bound}
                    stores={stores}
                    at={at}
                  />
                </Suspense>
              </PlacementBoundary>
            ),
        },
      ];
    },
  );

  const every = [...drawn, ...theirs];
  return {
    panes: shown.flatMap((id) => every.filter((pane) => pane.id === id)),
    order: shown.filter((id) => id === MAIN_PANE || every.some((pane) => pane.id === id)),
    views:
      all.length === 0 && theirs.length === 0
        ? undefined
        : {
            ...list,
            open: choosing,
            onOpen: () => {
              stores.choosing.publish('open', plugin);
            },
            onClose: () => {
              stores.choosing.publish('open', null);
            },
          },
    source:
      usePanes === undefined || hooks === undefined ? null : (
        <PlacementBoundary
          key={`${plugin} ${run}`}
          placement={`${plugin} sidebar panes`}
          plugin={plugin}
          fallback={() => <NoPanes stores={stores} plugin={plugin} run={run} />}
        >
          <Suspense fallback={null}>
            <PanesSource
              hooks={hooks}
              usePanes={usePanes}
              contribution={contribution}
              stores={stores}
              run={run}
            />
          </Suspense>
        </PlacementBoundary>
      ),
  };
}
