import type {
  PageHeaderCommands,
  PageHeaderFact,
  PageHeaderState,
  PageOperation,
  TabsItem,
} from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import type {
  DetailPageDefinition,
  DetailSection,
  DetailSource,
  DetailTab,
  DetailTabContent,
  DetailView,
} from '@omniviewdev/runtime/ui/pages/v1';
import type { ArrangedItem, DetailArrangement } from './columnLayout';
import { givenName, headingOf, nameOf, type RouteParams } from './detailIdentity';
import { ownData, readPanel, type Panel } from './panel';

// The detail page as a function of its definition, its route and its source: the decisions, in plain data, with no framework. The page draws them (`DetailPage.tsx`); the tests read them.

/** How far a graph follows the relationships of its object, each way, and which of them. */
export type GraphWalk = {
  readonly up: number;
  readonly down: number;
  /** Absent: all of them. */
  readonly relationships?: readonly string[] | undefined;
};

/** What a tab of kind `graph` asks the host to draw, checked: the walk, the plugin's words for a graph with nothing in it, and the name the page gives its object. */
export type GraphAsk = {
  readonly walk: GraphWalk;
  readonly empty: { readonly title: string; readonly hint: string | undefined } | undefined;
  readonly name: string;
};

/** The most steps the host follows each way. */
const MOST_STEPS = 5;

const stepsOf = (value: unknown): number =>
  typeof value === 'number' && !Number.isNaN(value)
    ? Math.min(MOST_STEPS, Math.max(0, Math.trunc(value)))
    : 1;

const wordsOf = (value: unknown): string | undefined =>
  typeof value === 'string' && value.trim() !== '' ? value : undefined;

/** The plugin's data is not trusted: a number of steps that is none is one step, and a relationship or a word that is no text is left out. */
export function graphAskOf(
  content: Extract<DetailTabContent, { readonly kind: 'graph' }>,
  name: string,
): GraphAsk {
  const given: unknown = content.relationships;
  const relationships = Array.isArray(given)
    ? given.filter((type): type is string => typeof type === 'string' && type !== '')
    : [];
  const title = wordsOf(content.empty?.title);
  return {
    walk: {
      up: stepsOf(content.up),
      down: stepsOf(content.down),
      ...(relationships.length === 0 ? {} : { relationships }),
    },
    empty: title === undefined ? undefined : { title, hint: wordsOf(content.empty?.hint) },
    name,
  };
}

/** The words of the states the page itself words (the plugin's own detail goes under them). */
export type DetailBody =
  | { readonly kind: 'loading'; readonly label: string }
  | { readonly kind: 'not-found'; readonly title: string; readonly hint: string }
  | { readonly kind: 'denied'; readonly title: string; readonly message: string }
  | {
      readonly kind: 'failed';
      readonly title: string;
      readonly message: string | undefined;
      readonly retry: (() => void) | undefined;
    }
  | { readonly kind: 'tab'; readonly tab: string; readonly content: DetailTabContent | undefined };

/** A read that failed after the object was shown: the page keeps what it has and says so. `retry` is the plugin's, given only when asking again can help. */
export type DetailFailure = {
  readonly title: string;
  readonly message: string | undefined;
  readonly retry: (() => void) | undefined;
};

export type DetailModel = {
  /** The object's name: the one its page gives it once it is on screen, else the route's, or an empty string when there is none. */
  readonly name: string;
  /** The page's one h1: the name, or the kind when there is no name. */
  readonly heading: string;
  /** The key of the object's own visual, only while the object is on screen. */
  readonly visual: string | undefined;
  /** The identity line's state chip: the object's own once it is read. None while it is on its way: the progress word is `LOADING_STATE`, which the page draws once the wait has run long enough (`loading`). */
  readonly state: PageHeaderState | undefined;
  /** Whether the object is on its way: its source is loading, or says ready and has no view yet. */
  readonly loading: boolean;
  /** The identity line's facts: never none while there is no state, so the line is there from the first frame. */
  readonly facts: readonly PageHeaderFact[];
  /** The plugin's commands: only for an object that is on screen. */
  readonly commands: Omit<PageHeaderCommands, 'utility'> | undefined;
  /** The plugin's own operation, when it has one. Absent: the slot shows the page's own acknowledgements (the Refresh feedback, a failed read). */
  readonly operation: PageOperation | undefined;
  /** A read that failed after the object was shown: what the page keeps on screen and says in the header's slot. Absent otherwise: a failure that left nothing to show is the body. */
  readonly failure: DetailFailure | undefined;
  /** Whether the object is on screen: its state is `ready`, or a failure followed it. */
  readonly shown: boolean;
  readonly tabs: readonly TabsItem[];
  /** The tab on screen: the one asked for when the definition has it, else the first. */
  readonly selected: string;
  readonly body: DetailBody;
  /** The sheets and dialogs the plugin's sections open: mounted once for the page, while the object is on screen. */
  readonly layer: ReactNode;
  /** What stands beside the whole page. */
  readonly panel: Panel | undefined;
};

/** What the person asked of the page: the tab they chose. */
export type DetailQuery = { readonly tab: string | undefined };

/** The progress word of the identity line while the object is on its way: the page draws it only after the pending delay, so a quick read never flashes it. */
export const LOADING_STATE: PageHeaderState = { role: 'progress', label: 'Loading' };

/** A view is on screen while the object is read, and after a failure that came once it was: a failure does not take away what was shown. `not-found` and `denied` do. */
function shownView(source: DetailSource): DetailView | undefined {
  const { state, view } = source;
  return view !== undefined && (state.kind === 'ready' || state.kind === 'failed')
    ? view
    : undefined;
}

/** The article before a name: "orders-api was not found", or the kind alone when the route names nothing. */
const subject = (name: string, kind: string): string => (name === '' ? kind : name);

/** The longest title a plugin may give a state, in characters: a title is a heading of one line, not a paragraph. */
const MAX_STATE_TITLE = 120;

/** The title a plugin gave a state: text on one line (white space of any kind is one space, the ends are trimmed) of 1 to `MAX_STATE_TITLE` characters. Anything else is no title: the page's own stands. */
function givenTitle(value: unknown): string | undefined {
  if (typeof value !== 'string' || value.length > MAX_STATE_TITLE * 8) {
    return undefined;
  }

  const one = value.replace(/\s+/g, ' ').trim();
  return one.length > 0 && one.length <= MAX_STATE_TITLE ? one : undefined;
}

function bodyOf(
  definition: DetailPageDefinition,
  name: string,
  source: DetailSource,
  view: DetailView | undefined,
  tab: string,
): DetailBody {
  if (view !== undefined) {
    return { kind: 'tab', tab, content: view.tabs[tab] };
  }

  const { state } = source;
  const who = subject(name, definition.kind);
  switch (state.kind) {
    case 'not-found':
      return {
        kind: 'not-found',
        title: givenTitle(state.title) ?? `${who} was not found`,
        hint:
          state.message ??
          `${definition.kind}${name === '' ? '' : ` ${name}`} doesn't exist here. It may have been deleted.`,
      };
    case 'denied':
      return {
        kind: 'denied',
        title: `Access to ${who} is denied`,
        message: state.message ?? "You don't have permission to read it.",
      };
    case 'failed':
      return {
        kind: 'failed',
        title: `Couldn't load ${who}`,
        message: state.message,
        retry: state.retry,
      };
    case 'loading':
    case 'ready':
      // A `ready` source that has no view yet is still on its way.
      return { kind: 'loading', label: who };
  }
}

/**
 * The tabs the page draws: the definition's, and after them the extra tabs the object offers (`DetailView.extraTabs`) that can be drawn. The view is the plugin's data and is not trusted: an extra tab that is not a tab (no text for an id or a label), whose id a tab before it
 * already has, or that has no content to show, is left out, and the others are drawn.
 */
function offeredTabs(
  definition: DetailPageDefinition,
  view: DetailView | undefined,
): readonly DetailTab[] {
  const extra = view?.extraTabs;
  if (view === undefined || !Array.isArray(extra)) {
    return definition.tabs;
  }

  const taken = new Set(definition.tabs.map((tab) => tab.id));
  const added: DetailTab[] = [];
  for (const tab of extra as readonly unknown[]) {
    if (
      typeof tab !== 'object' ||
      tab === null ||
      !('id' in tab) ||
      !('label' in tab) ||
      typeof tab.id !== 'string' ||
      typeof tab.label !== 'string' ||
      tab.id === '' ||
      tab.label === '' ||
      taken.has(tab.id) ||
      !Object.hasOwn(view.tabs, tab.id)
    ) {
      continue;
    }

    taken.add(tab.id);
    added.push(tab as DetailTab);
  }

  return added.length === 0 ? definition.tabs : [...definition.tabs, ...added];
}

const NOTHING_ARRANGED: DetailArrangement = { tabs: [], sections: [], panels: [] };

/**
 * The owner's items as the person arranged them: the first `pinned` items stay where they are and are never hidden (the first tab), the ones the arrangement names follow in its order, the ones it does not name (new to the person) come
 * after them in the owner's order, and the ones it hides are left out. An id the arrangement names and the owner does not offer is ignored: it stays in the stored arrangement, and a plugin that is briefly off loses nothing. An item with no id
 * is never hidden and never moves. With nothing arranged the items are returned as they are.
 */
export function arrangeItems<T extends { readonly id?: unknown }>(
  items: readonly T[],
  arranged: readonly ArrangedItem[],
  pinned = 0,
): readonly T[] {
  if (arranged.length === 0) {
    return items;
  }

  const rank = new Map(arranged.map(({ id }, index) => [id, index]));
  const hidden = new Set(arranged.filter((item) => item.hidden === true).map(({ id }) => id));
  const rest = items.slice(pinned);
  const named = rest
    .filter((item) => rank.has(item.id as string))
    .sort((a, b) => (rank.get(a.id as string) ?? 0) - (rank.get(b.id as string) ?? 0));
  const fresh = rest.filter((item) => !rank.has(item.id as string));
  return [
    ...items.slice(0, pinned),
    ...[...named, ...fresh].filter((item) => !hidden.has(item.id as string)),
  ];
}

/** The layer the plugin gave, read as data: an own data member, never a getter, so a view that cannot give its layer gives none and the page is drawn all the same. */
function layerOf(view: DetailView | undefined): ReactNode {
  if (view === undefined) {
    return undefined;
  }

  return ownData(view, 'layer') as ReactNode;
}

/** The page, decided. `arranged` is what the person arranged for the page's scope (`columnLayout`): the order and hiding of the owner's tabs, the first of which stays first and shown. */
export function deriveDetailModel(
  definition: DetailPageDefinition,
  params: RouteParams,
  source: DetailSource,
  query: DetailQuery,
  arranged: DetailArrangement = NOTHING_ARRANGED,
): DetailModel {
  const view = shownView(source);
  const given = givenName(view?.name);
  const name = given ?? nameOf(definition, params);
  const loading =
    view === undefined && (source.state.kind === 'loading' || source.state.kind === 'ready');
  // A tab the person hid that was asked for is no tab of the page: the first is on screen, as for a tab that is not there.
  const offered = arrangeItems(offeredTabs(definition, view), arranged.tabs, 1);
  const selected = offered.some((tab) => tab.id === query.tab)
    ? (query.tab ?? '')
    : (offered[0]?.id ?? '');
  const facts =
    view?.facts !== undefined && view.facts.length > 0
      ? view.facts
      : view?.state === undefined
        ? [{ text: definition.kind }]
        : [];
  return {
    name,
    heading: headingOf(definition, params, given),
    visual: view?.visual,
    state:
      source.state.kind === 'failed' && view?.state?.role === 'progress'
        ? { ...view.state, motion: 'still' }
        : view?.state,
    loading,
    facts,
    commands: view?.commands,
    operation: view?.operation,
    failure:
      view !== undefined && source.state.kind === 'failed'
        ? {
            title: `Couldn't refresh ${subject(name, definition.kind)}`,
            message: source.state.message,
            retry: source.state.retry,
          }
        : undefined,
    shown: view !== undefined,
    tabs: offered.map((tab) => ({
      id: tab.id,
      label: tab.label,
      icon: tab.icon,
      count: view?.counts?.[tab.id],
    })),
    selected,
    body: bodyOf(definition, name, source, view, selected),
    layer: layerOf(view),
    panel: readPanel(view === undefined ? undefined : ownData(view, 'panel')),
  };
}

/**
 * A section has something to say. One that has none is not drawn (design 13 OVW1): never an empty heading, never a placeholder. A section is the plugin's data and is not trusted: a value that is no section at all is not drawn, as a kind this
 * version does not know is not, and a section whose rows or items are not a list is DRAWN, so that its own card says it failed to display (`PlacementBoundary`) and neither the page nor the other sections are lost to it.
 */
export function hasContent(section: DetailSection): boolean {
  if (typeof section !== 'object' || section === null) {
    return false;
  }

  switch (section.kind) {
    case 'kv':
    case 'table':
    case 'list':
      return !Array.isArray(section.rows) || section.rows.length > 0;
    case 'tags':
    case 'stats':
    case 'meters':
      return !Array.isArray(section.items) || section.items.length > 0;
    case 'bar':
    case 'donut':
      return !Array.isArray(section.parts) || section.parts.length > 0;
    case 'chart':
      return (
        section.needsSource !== undefined ||
        section.loading === true ||
        !Array.isArray(section.series) ||
        section.series.length > 0
      );
    case 'buckets':
      return !Array.isArray(section.series) || section.series.length > 0;
  }

  // A kind this version does not draw (a plugin of a later contract): nothing to show, not a crash.
  return false;
}

/** The default priority of a section that states none: after every section that does, and in the order given among themselves. */
export const DEFAULT_PRIORITY = 50;

export type OverviewColumns = {
  readonly main: readonly DetailSection[];
  readonly aside: readonly DetailSection[];
};

/**
 * The Overview's sections in their two columns: the ones with something to say, each in the column it asks for (a table is never in the aside), lowest priority first, and in the
 * order they were given among equals.
 */
export function overviewColumns(
  sections: readonly DetailSection[],
  arranged: readonly ArrangedItem[] = [],
): OverviewColumns {
  const drawn = sections
    .map((section, index) => ({ section, index }))
    .filter(({ section }) => hasContent(section))
    .sort(
      (a, b) =>
        (a.section.priority ?? DEFAULT_PRIORITY) - (b.section.priority ?? DEFAULT_PRIORITY) ||
        a.index - b.index,
    )
    .map(({ section }) => section);
  const inAside = (section: DetailSection): boolean =>
    section.kind !== 'table' && section.placement === 'aside';
  // The person's order is inside a column: a section never changes column, whatever it is arranged as.
  return {
    main: arrangeItems(
      drawn.filter((section) => !inAside(section)),
      arranged,
    ),
    aside: arrangeItems(drawn.filter(inAside), arranged),
  };
}
