import {
  Button,
  createMatcher,
  KeyHint,
  Tree,
  type Matcher,
  type TreeHandle,
  type TreeNode,
} from '@omniviewdev/kit';
import { useRef, useState } from 'react';
import styles from './Tree.examples.module.css';

/** The groups open and the row selected are the example's own state: the tree draws what it is given. */
function useTreeState(start: readonly string[], first: string | undefined) {
  const [open, setOpen] = useState<ReadonlySet<string>>(() => new Set(start));
  const [selected, setSelected] = useState(first);
  return { open, onOpenChange: setOpen, selected, onSelect: setSelected };
}

const SETTINGS: readonly TreeNode[] = [
  {
    id: 'core',
    label: 'Appearance & Behavior',
    emphasis: 'strong',
    children: [
      { id: 'appearance', label: 'Appearance' },
      { id: 'menus', label: 'Menus and Toolbars' },
      {
        id: 'system',
        label: 'System Settings',
        children: [
          { id: 'proxy', label: 'HTTP Proxy' },
          { id: 'updates', label: 'Updates', modified: true },
        ],
      },
      { id: 'notifications', label: 'Notifications', count: 3 },
    ],
  },
  { id: 'keymap', label: 'Keymap', emphasis: 'strong' },
  {
    id: 'editor',
    label: 'Editor',
    emphasis: 'strong',
    children: [
      { id: 'fonts', label: 'Font' },
      { id: 'general', label: 'General', modified: true },
    ],
  },
  {
    id: 'plugins',
    label: 'Plugins',
    emphasis: 'strong',
    children: [{ id: 'installed', label: 'Installed', count: 12 }],
  },
];

/** A settings navigation: the categories in semibold, a chevron slot on every row so the pages line up, the selection edge to edge, and a dot where a page has changes. */
export const SettingsNavigation = () => {
  const state = useTreeState(['core', 'system'], 'appearance');
  return (
    <div className={styles.pane}>
      <Tree
        label="Settings"
        nodes={SETTINGS}
        open={state.open}
        onOpenChange={state.onOpenChange}
        selected={state.selected}
        onSelect={state.onSelect}
      />
    </div>
  );
};

const SIDEBAR: readonly TreeNode[] = [
  {
    id: 'workloads',
    label: 'Workloads',
    visual: { fallback: 'layers' },
    children: [
      {
        id: 'tasks',
        label: 'Tasks',
        visual: { fallback: 'box' },
        count: 42,
        status: { role: 'error', label: '2 failing' },
      },
      { id: 'deployments', label: 'Deployments', visual: { fallback: 'server' }, count: 8 },
      {
        id: 'jobs',
        label: 'Jobs',
        visual: { fallback: 'clock' },
        count: 3,
        status: { role: 'running', label: 'Running' },
      },
    ],
  },
  {
    id: 'network',
    label: 'Network',
    visual: { fallback: 'ethernet-port' },
    children: [{ id: 'services', label: 'Services', visual: { fallback: 'server' }, count: 17 }],
  },
  { id: 'nodes', label: 'Nodes', visual: { fallback: 'server' }, count: 5 },
];

/** A sidebar: a glyph for what each row stands for, so every label of a level lines up, then a count and a state at the end. */
export const Sidebar = () => {
  const state = useTreeState(['workloads'], 'tasks');
  return (
    <div className={styles.pane}>
      <Tree
        label="Resources"
        nodes={SIDEBAR}
        open={state.open}
        onOpenChange={state.onOpenChange}
        selected={state.selected}
        onSelect={state.onSelect}
      />
    </div>
  );
};

const KEYMAP: readonly TreeNode[] = [
  {
    id: 'editor-actions',
    label: 'Editor Actions',
    visual: { fallback: 'folder' },
    children: [
      { id: 'copy', label: 'Copy', detail: 'inherited from Default' },
      { id: 'paste', label: 'Paste' },
      { id: 'find', label: 'Find in File', modified: true },
    ],
  },
  {
    id: 'main-menu',
    label: 'Main Menu',
    visual: { fallback: 'folder' },
    children: [
      { id: 'close-tab', label: 'Close Tab' },
      { id: 'copy-path', label: 'Copy Path' },
    ],
  },
];

const KEYS: Readonly<Record<string, string>> = {
  copy: 'Mod+C',
  paste: 'Mod+V',
  find: 'Mod+F',
  'close-tab': 'Mod+W',
};

const keycaps = (node: TreeNode) => {
  const keys = KEYS[node.id];
  return keys === undefined ? null : <KeyHint keys={keys} />;
};

/** A keymap: a bordered box, folders and actions, the keycaps of each action at the end of its row, the matches of a search marked in the labels. */
export const Keymap = () => {
  const state = useTreeState(['editor-actions', 'main-menu'], undefined);
  const matcher = createMatcher('cop') as Matcher;
  return (
    <div className={styles.tall}>
      <Tree
        label="Keymap"
        nodes={KEYMAP}
        surface="bordered"
        matcher={matcher}
        trailing={keycaps}
        open={state.open}
        onOpenChange={state.onOpenChange}
        selected={state.selected}
        onSelect={state.onSelect}
      />
    </div>
  );
};

function manyNodes(): TreeNode[] {
  return Array.from({ length: 100 }, (_, group) => ({
    id: `g${String(group)}`,
    label: `Group ${String(group)}`,
    children: Array.from({ length: 100 }, (__, leaf) => ({
      id: `g${String(group)}.${String(leaf)}`,
      label: `Item ${String(group)}.${String(leaf)}`,
    })),
  }));
}

const MANY = manyNodes();

/** Ten thousand rows, every group open: only the rows in view, and a few more, are in the document. Expand all and Collapse all move the tree through its handle. */
export const TenThousandRows = () => {
  const handle = useRef<TreeHandle>(null);
  const [open, setOpen] = useState<ReadonlySet<string>>(() => new Set(MANY.map((node) => node.id)));
  const [selected, setSelected] = useState<string | undefined>('g0.0');
  return (
    <div className={styles.column}>
      <div className={styles.actions}>
        <Button
          onClick={() => {
            handle.current?.collapseAll();
          }}
        >
          Collapse all
        </Button>
        <Button
          onClick={() => {
            handle.current?.expandAll();
          }}
        >
          Expand all
        </Button>
      </div>
      <div className={styles.fill}>
        <Tree
          label="Items"
          nodes={MANY}
          open={open}
          onOpenChange={setOpen}
          selected={selected}
          onSelect={setSelected}
          handle={handle}
          surface="bordered"
        />
      </div>
    </div>
  );
};
