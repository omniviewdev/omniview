import { IconButton, PaneStack, Tree, type PaneStackPane, type TreeNode } from '@omniviewdev/kit';
import { useState } from 'react';
import styles from './PaneStack.examples.module.css';

const LIBRARY: readonly TreeNode[] = [
  { id: 'books', label: 'Books', count: 248, visual: { fallback: 'file-text' } },
  { id: 'authors', label: 'Authors', count: 61, visual: { fallback: 'users' } },
  { id: 'shelves', label: 'Shelves', count: 12, visual: { fallback: 'layers' } },
  { id: 'loans', label: 'Loans', count: 9, visual: { fallback: 'clock' } },
];
const ORDERS: readonly TreeNode[] = [
  { id: 'open', label: 'Open orders', count: 4, visual: { fallback: 'box' } },
  {
    id: 'late',
    label: 'Late',
    count: 2,
    visual: { fallback: 'clock' },
    status: { role: 'attention', label: 'Late' },
  },
  { id: 'suppliers', label: 'Suppliers', visual: { fallback: 'folder-tree' } },
];

const Rows = ({
  label,
  nodes,
}: {
  readonly label: string;
  readonly nodes: readonly TreeNode[];
}) => {
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());
  return <Tree label={label} nodes={nodes} open={open} onOpenChange={setOpen} />;
};

const library: PaneStackPane = {
  id: 'library',
  title: 'Library',
  defaultWeight: 100,
  collapsed: false,
  children: <Rows label="Library" nodes={LIBRARY} />,
};
const orders: PaneStackPane = {
  id: 'orders',
  title: 'Orders',
  defaultWeight: 80,
  collapsed: false,
  status: { role: 'attention', label: '2 late' },
  actions: <IconButton icon="plus" label="New order" variant="ghost" size="row" />,
  children: <Rows label="Orders" nodes={ORDERS} />,
};
const repairs: PaneStackPane = {
  id: 'repairs',
  title: 'Repairs',
  defaultWeight: 80,
  collapsed: true,
  children: <Rows label="Repairs" nodes={LIBRARY.slice(0, 2)} />,
};

/** The caller keeps each pane's share, whether it is closed, and the order. */
const Kept = ({ initial }: { readonly initial: readonly PaneStackPane[] }) => {
  const [panes, setPanes] = useState(initial);
  return (
    <div className={styles.column}>
      <PaneStack
        panes={panes}
        onChange={(next) => {
          setPanes(panes.map((pane) => ({ ...pane, ...next[pane.id] })));
        }}
        onMove={(id, before) => {
          const rest = panes.filter((pane) => pane.id !== id);
          rest.splice(
            before === undefined ? rest.length : rest.findIndex((pane) => pane.id === before),
            0,
            ...panes.filter((pane) => pane.id === id),
          );
          setPanes(rest);
        }}
      />
    </div>
  );
};

/** Two trees that share a height: drag the edge, or use its arrow keys. The second pane has a command in its header. */
export const Default = () => <Kept initial={[library, orders]} />;

/** A closed pane stands at the bottom and says what needs a person. The accent bar says that it holds the page on screen. */
export const Closed = () => (
  <Kept initial={[library, { ...orders, collapsed: true, current: true }]} />
);

/** Three panes, the last closed at first. Drag a header, or press Alt with Up or Down on its title, to move it. */
export const ThreePanes = () => <Kept initial={[library, orders, repairs]} />;

/** More panes than fit: each open one has four rows and the stack scrolls. The words after a title say whose the pane is. */
export const Many = () => (
  <Kept
    initial={['North', 'South', 'East', 'West', 'Harbour'].map((title) => ({
      ...repairs,
      id: title,
      title,
      note: 'from the archive',
      collapsed: false,
    }))}
  />
);

/** With every pane closed the headers stand at the top. */
export const AllClosed = () => (
  <Kept
    initial={[
      { ...library, collapsed: true },
      { ...orders, collapsed: true },
    ]}
  />
);
