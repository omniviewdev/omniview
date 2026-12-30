import type { IconName, IdentityRef } from '@omniviewdev/kit';
import type { ShellCount, ShellTreeNode } from '@omniviewdev/runtime/ui/pages/v1';
import type {
  Contributions,
  ModifierEvent,
  TabRoute,
  TabsState,
  VisualSubject,
} from '../../../shell/core/tabs';
import { entrySubject } from '../../../shell/entrySubject';
import { routeKey } from '../context/contributions';
import { SCHEMA_OBJECT_PAGE } from '../schemaPages/routes';

/** What an empty tab and a connection with no page open offer: the pages of the place, and what was looked at there. */
export type StartPlace = {
  /** What a person knows the place by. */
  readonly name: string;
  /** The connection it is. Absent: an app, or the window's own pages. */
  readonly connection?: IdentityRef | undefined;
  readonly pages: readonly StartPage[];
  readonly seen: readonly SeenObject[];
  /** Opens a page or an object, with the keys held on the press. */
  readonly onPage: (page: StartPage, event: ModifierEvent | undefined) => void;
  readonly onSeen: (route: TabRoute, event: ModifierEvent | undefined) => void;
  /** Goes on in the window's search with what was typed. */
  readonly onSearch: (query: string) => void;
};

/** One entry of the sidebar of the place, by the tree it stands in. */
export type StartPage = {
  readonly id: string;
  readonly pane?: string | undefined;
  readonly label: string;
  readonly icon: IconName;
  /** What its glyph is drawn from, as in the sidebar. */
  readonly subject?: VisualSubject | undefined;
  readonly count?: ShellCount | null | undefined;
};

export type SeenObject = {
  readonly key: string;
  readonly route: TabRoute;
  readonly name: string;
  readonly kind: string;
  readonly icon: IconName | undefined;
  readonly subject?: VisualSubject | undefined;
};

type Entry = Pick<ShellTreeNode, 'id' | 'label' | 'icon' | 'visual' | 'identity' | 'count'> & {
  readonly children?: readonly Entry[] | undefined;
};

/** The entries that open something, in the order of the sidebar. */
export function pagesIn(nodes: readonly Entry[], pane?: string): readonly StartPage[] {
  return nodes.flatMap((node): readonly StartPage[] =>
    node.children === undefined
      ? [
          {
            id: node.id,
            pane,
            label: node.label,
            icon: node.icon,
            subject: entrySubject(node),
            count: node.count,
          },
        ]
      : pagesIn(node.children, pane),
  );
}

const MOST_SEEN = 10;

/** The objects that the open and the closed tabs of the place of `at` were on, the ones shown last first. */
export function seenIn(
  state: TabsState,
  contributions: Pick<Contributions, 'area' | 'describe'>,
  at: TabRoute,
): readonly SeenObject[] {
  const area = contributions.area?.(at);
  if (area === undefined) {
    return [];
  }

  const used = new Set(state.recent);
  const tabs = [
    ...state.recent.map((id) => state.tabs[id]),
    ...state.order.filter((id) => !used.has(id)).map((id) => state.tabs[id]),
    ...state.closed,
  ];
  const seen = new Map<string, SeenObject>();
  for (const { history } of tabs.flatMap((tab) => tab ?? [])) {
    const { entries, index } = history;
    // Where the tab is, back from there, and then what it went back from.
    for (const route of [...entries.slice(0, index + 1).reverse(), ...entries.slice(index + 1)]) {
      const key = routeKey(route);
      if (
        seen.has(key) ||
        route.kind === 'extension-view' ||
        contributions.area?.(route) !== area
      ) {
        continue;
      }

      const face = contributions.describe(route);
      const object =
        face?.context?.resource ??
        (face !== undefined && route.contribution === SCHEMA_OBJECT_PAGE
          ? { name: face.title, kind: '' }
          : undefined);
      if (face === undefined || object === undefined) {
        continue;
      }

      seen.set(key, {
        key,
        route,
        name: object.name,
        kind: object.kind,
        icon: face.icon as IconName | undefined,
        subject: face.subject,
      });
      if (seen.size === MOST_SEEN) {
        return [...seen.values()];
      }
    }
  }

  return [...seen.values()];
}
