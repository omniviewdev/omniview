import { useMemo, useState, useSyncExternalStore } from 'react';
import type {
  ContributionV1,
  PaneContextV1,
  SidebarNodeV1,
  SidebarPaneHeaderV1,
  SidebarPaneV1,
  TreeV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { contributionV1 as landing } from './entry-landing';
import { pluginActionsPage, undeclaredActionsPage } from './plugin-actions-page';

// The connections fixture's bundle with its landing and more trees in its sidebar (`fixture-f-conn` built with `{ panes: true }`, build.mjs; `SidebarV1.panes`): the views of the plugin, which stay under the skeleton of a connection and under the
// navigator of the landing alike, and its notes, closed at first. One page more asks for actions of the plugin with no connection (`plugin-actions-page.tsx`). A variant of its own, so that no scenario that reads the plugin's one tree sees a pane.

/** What the views' tree is made of: the group of the connection comes and goes with it, the group of every connection stays. */
const VIEWS: readonly SidebarNodeV1[] = [
  {
    id: 'views-here',
    label: 'This connection',
    icon: 'server',
    expanded: true,
    children: [
      {
        id: 'views-items',
        label: 'Large items',
        icon: 'box',
        page: 'items',
        params: { size: 'large' },
      },
    ],
  },
  {
    id: 'views-everywhere',
    label: 'Every connection',
    icon: 'layers',
    expanded: true,
    children: [
      { id: 'views-all', label: 'All connections', icon: 'plug', page: 'all', count: null },
      { id: 'views-actions', label: 'Without a connection', icon: 'package', page: 'actions' },
      {
        id: 'views-attention',
        label: 'Needs a look',
        icon: 'bell',
        page: 'landing',
        params: { filter: 'attention', sort: 'state' },
      },
    ],
  },
];

function useViews({ route, connections }: PaneContextV1): TreeV1 {
  const view = useSyncExternalStore(connections.subscribe, connections.getSnapshot);
  const here =
    route.page !== 'landing' &&
    route.page !== 'all' &&
    route.page !== 'settings' &&
    route.page !== 'actions';
  const count = view.loaded ? view.connections.length : null;
  return useMemo(() => {
    const [mine, all] = VIEWS as readonly [SidebarNodeV1, SidebarNodeV1];
    const counted = {
      ...all,
      children: all.children?.map((node) => (node.id === 'views-all' ? { ...node, count } : node)),
    };
    return { state: 'ready', nodes: here ? [mine, counted] : [counted] };
  }, [here, count]);
}

function useViewsHeader({ connections }: PaneContextV1): SidebarPaneHeaderV1 {
  const [pressed, setPressed] = useState(0);
  return {
    status: { role: 'attention', label: '1 needs a look' },
    actions: [
      { id: 'all', label: 'All connections', icon: 'plug', page: 'all' },
      {
        id: 'count',
        label: `Pressed ${String(pressed)} times`,
        icon: 'refresh',
        onSelect: () => {
          setPressed((times) => times + 1);
        },
      },
      {
        id: 'read',
        label: 'Read the connections again',
        icon: 'refresh',
        onSelect: () => {
          void connections.refresh();
        },
      },
    ],
  };
}

const views: SidebarPaneV1 = {
  id: 'views',
  title: 'Views',
  icon: 'layers',
  nodes: VIEWS,
  useTree: useViews,
  useHeader: useViewsHeader,
};
const notes: SidebarPaneV1 = {
  id: 'notes',
  title: 'Notes',
  icon: 'file-text',
  nodes: [
    {
      id: 'notes-items',
      label: 'Items to note',
      icon: 'box',
      page: 'items',
      params: { noted: 'Yes' },
    },
  ],
  size: 40,
  collapsed: true,
};

export const contributionV1 = {
  ...landing,
  pages: { ...landing.pages, actions: pluginActionsPage, undeclared: undeclaredActionsPage },
  sidebar: { ...landing.sidebar, panes: [views, notes] },
} satisfies ContributionV1;
