import {
  Tree as KitTree,
  type MenuItem,
  type TreeHandle,
  type TreeNode as KitNode,
} from '@omniviewdev/kit';
import { useEffect, useLayoutEffect, useMemo, useRef, useState, type RefObject } from 'react';
import { countValue } from './core/count';
import { platformOf } from './core/chords';
import { dispositionOf, type ModifierEvent } from './core/tabs';
import { useOpensWindows } from './tabs/context';
import {
  expandedIds,
  hasNode,
  revealed,
  startingOpen,
  visibleRows,
  type TreeMemory,
} from '@omniviewdev/kit/tree';
import type { ShellAccent, ShellTreeNode } from '@omniviewdev/runtime/ui/pages/v1';
import type { ShellSidebar } from './registration';
import styles from './Tree.module.css';

/** Which of the two an intent is: the pointer resting on an entry, or the focus on it. */
type IntentHow = 'pointer' | 'focus';

/** What the tree tells its host of the pointer and the focus on an entry (`TreeProps.onIntent`). The sidebar adds the pane whose tree it is, when that is not the main one. */
export type TreeIntent = (id: string, phase: 'on' | 'off', how: IntentHow, pane?: string) => void;

type TreeProps = {
  readonly label: string;
  readonly nodes: readonly ShellTreeNode[];
  readonly auxiliary?: ShellSidebar['auxiliary'];
  /** The groups open at first, and the entry that is current: read once, when the tree mounts. A tree that was on screen before under its key (`memory`) starts where its user left it instead of from `open`. */
  readonly open: readonly string[] | undefined;
  readonly current: string | undefined;
  readonly accent: ShellAccent | undefined;
  /**
   * What the window remembers of its trees, and the key of this one: the tree keeps its record there while it is on screen and recalls it when it mounts, so a sidebar that went away (its plugin stopped and was
   * loaded again, the rail showed another entry) comes back with its groups as they were left. Absent: the tree remembers nothing and always starts from `open` and `current`.
   */
  readonly memory?: TreeMemory | undefined;
  readonly memoryKey?: string | undefined;
  /** The rows stand one step in: the header over them has a mark. */
  readonly inset?: boolean | undefined;
  /**
   * An entry (not a group) was chosen, by click, Enter or Space: its id, and the click when it was one (its modifiers pick where the page opens, ch16 S64; a key opens the plain way).
   * What it opens is the host's to decide.
   */
  readonly onChoose: ((id: string, event: ModifierEvent | undefined) => void) | undefined;
  /**
   * The groups that are open on screen, told to the host when the tree mounts and each time they change, and told as none when the tree goes away: the host tells the plugin's sidebar hook, which then asks for the
   * counts of the entries that are on screen and of no others. A group inside a closed group is not told, for none of its entries is on screen. Sorted, so that the same groups are the same list in whatever order they were opened.
   * Absent: nobody listens.
   */
  readonly onOpenChange?: ((open: readonly string[]) => void) | undefined;
  /**
   * The pointer rests on an entry or leaves it (a mouse or a pen, never a touch), or the focus arrives at it or leaves it: the entry's id, `on` or `off`, and which of the two it was (`pointer` or `focus`, two intents of their own: a focus waits longer than a pointer that
   * rests, and the pointer that leaves does not end the focus that stays). An entry that may be chosen soon, told before it is: the host may get its page ready. It says nothing of groups, starts no timer here, and a hover draws nothing: the host does the timing.
   * The tree remembers only what it has told `on` and not `off`: a tree that goes away (its sidebar built again, its plugin stopped) with the pointer or the focus on an entry gets no leave and no blur, so it says `off` for each of them then, to the function it said `on` to.
   * Absent: nobody listens.
   */
  readonly onIntent?: TreeIntent | undefined;
  /** Receives the kit tree's handle, for a command that moves the tree from outside. */
  readonly handle?: RefObject<TreeHandle | null> | undefined;
  /** Brings the entry of the page on screen into sight each time it is another one, and when the tree mounts: for a tree that shares its height, whose entries may stand below its edge. Absent: the tree scrolls only by its user. */
  readonly follow?: boolean | undefined;
  /** With `follow`: what the height of the tree is made of. The entry is brought into sight again when it changes. */
  readonly place?: string | undefined;
};

/**
 * A sidebar node as the kit's tree draws it. A node is mapped once for as long as the plugin hands the same object: the kit's rows are memoised on their node, so an answer that changes one count draws that row and not the tree.
 * The count is read as the plugin's data: a number the tree cannot draw is no count (`null`, the slot held), an estimate says so.
 */
const mapped = new WeakMap<ShellTreeNode, KitNode>();

function kitNode(node: ShellTreeNode): KitNode {
  const known = mapped.get(node);
  if (known !== undefined) {
    return known;
  }

  const kit: KitNode = {
    id: node.id,
    label: node.label,
    ...(node.identity === undefined
      ? { visual: { visual: node.visual, fallback: node.icon }, tone: node.tone }
      : { identity: node.identity, connected: node.connected }),
    status: node.status,
    ...(node.children === undefined ? {} : { children: node.children.map(kitNode) }),
    ...(node.count === undefined ? {} : countValue(node.count)),
  };
  mapped.set(node, kit);
  return kit;
}

type TreeState = { readonly open: ReadonlySet<string>; readonly seeded: ReadonlySet<string> };

/** The groups that were given their start: none, for a tree that was never on screen under its key. */
const NO_GROUPS: ReadonlySet<string> = new Set();

/**
 * What a tree has told its host the pointer or the focus is on and has not told it left, for each entry and way, with the function it was told to: the host makes its function again with every render of the window, and what ends an intent
 * is said to the one that began it.
 */
type Told = Map<
  string,
  { readonly id: string; readonly how: IntentHow; readonly told: TreeIntent }
>;

/**
 * `onIntent` as entries tell it, remembered until it ends, or undefined when nobody listens. What goes away with the pointer or the focus on an entry (a sidebar built again, its plugin stopped, the other form of the sidebar) gets no leave and no blur: what it has not ended ends then.
 */
export function useToldIntent(onIntent: TreeIntent | undefined): TreeIntent | undefined {
  const [kept] = useState<Told>(() => new Map());
  useEffect(() => {
    return () => {
      for (const { id, how, told: onEnd } of kept.values()) {
        onEnd(id, 'off', how);
      }

      kept.clear();
    };
  }, [kept]);
  return useMemo(
    () =>
      onIntent === undefined
        ? undefined
        : (id: string, phase: 'on' | 'off', how: IntentHow) => {
            const key = `${how}\u0000${id}`;
            if (phase === 'on') {
              kept.set(key, { id, how, told: onIntent });
              onIntent(id, 'on', how);
              return;
            }

            const held = kept.get(key);
            if (held !== undefined) {
              kept.delete(key);
              held.told(id, 'off', how);
            }
          },
    [onIntent, kept],
  );
}

/**
 * The tree view of a sidebar: a roving tab stop on the current entry, the WAI-ARIA tree view keys (core/tree.ts holds every rule), and a
 * click on a group to open or close it. What a user opened or closed lives here, survives the screen registering again, and (with a `memory`) survives the tree going away and coming back: the groups
 * are the user's, and a plugin that stopped and was loaded again, or a rail that went to another entry and returned, shows them as they were left.
 * Choosing an entry (a click, Enter or Space) tells the host which one; the tree does not move the current entry itself: the host registers the page
 * it opened, and that entry becomes current. It is the kit's Tree over the sidebar's nodes, so its indentation is every tree's.
 */
export function Tree({
  label,
  nodes,
  auxiliary,
  open,
  current,
  accent,
  memory,
  memoryKey = label,
  onChoose,
  onOpenChange,
  onIntent,
  handle: given,
  follow = false,
  place,
  inset,
}: TreeProps) {
  const [state, setState] = useState<TreeState>(() => {
    const recalled = memory?.recall(memoryKey);
    return {
      open: recalled?.open ?? revealed(nodes, open ?? [], current),
      seeded: recalled?.seeded ?? NO_GROUPS,
    };
  });
  // The current entry is never hidden: when it is, or becomes, an entry inside a group that is closed (another tab was activated, the plugin's frame registered after the tree did, or the entry only
  // comes with the nodes the plugin's data hook answers after the page did), its ancestors open, once. What the user opened or closed stays when the same entry registers again, and when the tree
  // comes back after it went away: `shown` is what it last made sure of, so a tree that returns on the same entry opens nothing the user closed.
  const [shown, setShown] = useState(() => {
    const recalled = memory?.recall(memoryKey);
    return recalled === undefined
      ? current !== undefined && hasNode(nodes, current)
        ? current
        : undefined
      : recalled.shown;
  });
  if (current === undefined ? shown !== undefined : shown !== current && hasNode(nodes, current)) {
    setShown(current);
    if (current !== undefined) {
      // What the user opened stays, a group the nodes do not hold yet included: the skeleton of a plugin's sidebar comes before its data.
      setState((before) => ({
        ...before,
        open: new Set([...before.open, ...revealed(nodes, [], current)]),
      }));
    }
  }

  useLayoutEffect(() => {
    memory?.keep(memoryKey, { open: state.open, shown, seeded: state.seeded });
  }, [memory, memoryKey, state.open, state.seeded, shown]);

  // A group that says it starts open (`expanded`, KL7) is opened once, the first time the tree has it on screen: with the tree, with a later answer of the plugin that brings the group, or when it comes into view inside a group that was closed. It is then kept as given, so
  // what the user does with it is theirs: a group they closed is not opened again by the next answer, and the tree that comes back from the window's memory opens nothing the user closed. Every group that is newly on screen is settled in this one update, whatever the depth of the
  // chain they make: an update for each level would meet React's limit on the updates of one render (25) at the 26th.
  const starting = startingOpen(nodes, state.open, state.seeded);
  if (starting !== undefined) {
    setState((before) => ({ ...before, ...startingOpen(nodes, before.open, before.seeded) }));
  }

  const rows = visibleRows(nodes, state.open);

  // What is on screen is told to the host: the key stands for the list, so the host hears of a change of the groups and not of a render. The tree that goes away tells it that nothing is open.
  const expanded = expandedIds(rows);
  const expandedKey = JSON.stringify(
    auxiliary === undefined ? expanded : expanded.filter((id) => id !== auxiliary.group),
  );
  useLayoutEffect(() => {
    onOpenChange?.(JSON.parse(expandedKey) as string[]);
  }, [expandedKey, onOpenChange]);
  useLayoutEffect(
    () => () => {
      onOpenChange?.([]);
    },
    [onOpenChange],
  );

  const report = useToldIntent(onIntent);

  const own = useRef<TreeHandle>(null);
  const handle = given ?? own;
  // Only a row that is there is followed: a group the user closed over the current entry stays closed.
  const followed = follow && rows.some((row) => row.id === current) ? current : undefined;
  useLayoutEffect(() => {
    if (followed !== undefined) {
      handle.current?.reveal(followed);
    }
  }, [followed, handle, place]);

  const leaves = auxiliary?.leaves;
  const kitNodes = useMemo(() => nodes.map((node) => kitNode(node)), [nodes]);
  const onOpen = (next: ReadonlySet<string>) => {
    setState((before) => ({ ...before, open: next }));
  };

  const windows = useOpensWindows();
  const menuOf = ({ id, children }: KitNode): readonly MenuItem[] => {
    // An item is the press that opens there: the middle button, and a click with Shift.
    const item = (key: string, words: string, press: ModifierEvent): MenuItem => ({
      kind: 'action',
      id: key,
      label: words,
      onSelect: () => {
        onChoose?.(id, press);
      },
    });
    return children === undefined
      ? [
          item('open-tab', 'Open in new tab', { button: 1 }),
          ...(windows ? [item('open-window', 'Open in new window', { shiftKey: true })] : []),
        ]
      : [];
  };

  return (
    // The region keys (F6) focus what is marked `data-shell-focus`: the box takes the focus for the region and hands it to the tree's Tab stop.
    <div
      className={styles.tree}
      data-shell-focus=""
      tabIndex={-1}
      onFocus={(event) => {
        if (event.target === event.currentTarget) {
          handle.current?.focus();
        }
      }}
    >
      <KitTree
        handle={handle}
        contextMenu={onChoose === undefined ? undefined : menuOf}
        label={label}
        nodes={kitNodes}
        open={state.open}
        onOpenChange={onOpen}
        selected={current}
        selectAgain
        typeahead={false}
        inset={inset}
        expandOnClick
        accent={accent}
        onSelect={(id, node, click) => {
          // A group is opened by the tree; what a group says is never chosen.
          if (node.children === undefined) {
            onChoose?.(id, click);
          }
        }}
        holdFocus={(node, event) =>
          (node.children === undefined || leaves?.includes(node.id) === true) &&
          dispositionOf(event, { platform: platformOf(navigator) }) === 'background'
        }
        onAuxSelect={(id, node, event) => {
          if (node.children === undefined || leaves?.includes(id) === true) {
            event.preventDefault();
            onChoose?.(id, event);
          }
        }}
        onIntent={
          report === undefined
            ? undefined
            : (id, node, phase, how) => {
                // Intent is told for an entry, never for a group (a group opens no page).
                if (node.children === undefined) {
                  report(id, phase, how);
                }
              }
        }
      />
    </div>
  );
}
