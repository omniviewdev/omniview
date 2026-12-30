import type { HomeProblems } from './panel/problems/hostProblems';
import type { IconName } from '@omniviewdev/kit';
import type { ReactNode } from 'react';
import type { ModifierEvent, Route, ShellRegistration, TabId, TabsStore } from '.';
import type { LeftOpen } from './activity/leftopen/types';
import type { DrawFinding, Operations } from './panel/operations';
import type { OpenSubject } from './panel/subject';
import type { OpenResult, TabResult } from './core/tabs/types';
import type { HostConnections } from './connections/contracts';
import type { PluginSource } from '../plugins/loader/pluginSource';
import type { SlotSwitch } from './slotSwitch';
import { compareText } from './core/values';

// The pages the HOST itself offers, as tabs: the Plugins page today (ch16 S9: Settings, Plugins and Developer Tools are app-wide singleton tabs, rendered by the host through the same contract as any plugin, the plugin id `host`).
// A host page is registered once. The tab model, page host, and palette read that registry. Pages with `rail` also appear below the plugins.

/** The plugin id every host page's route carries. */
export const HOST_PLUGIN = 'host';

/** What a page says of the things behind its rail entry that only a person can end: how many, and in words (`3 need your action`), which the entry's name and tip carry. Never for work under way. */
export type RailBadge = { readonly count: number; readonly label: string };

/** Where an entry reads its badge, as `useSyncExternalStore` reads a store: the same object while the badge says the same, and `undefined` while there is nothing to say. */
export type RailBadgeSource = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => RailBadge | undefined;
};

/**
 * The page a route names when it names no page the plugin has: the plugin's own first page, whatever that is. A route is made with it where the host does not know the page yet (a link
 * to a plugin that is still loading, a plugin whose interface failed) and `complete` turns it into the plugin's `home` as soon as the plugin has one, so a tab made before that is
 * moved to the real page when the plugin loads (the model describes its tabs again when the plugins change). A character no page id has, so no page can be taken for it.
 */
export const HOME_PAGE = '$home';

/** The id of the Home page among the host's pages (`homePage.tsx`), and the route that opens it. */
export const HOME_PAGE_ID = 'home';
export const HOME_ROUTE: Route = { plugin: HOST_PLUGIN, contribution: HOME_PAGE_ID, params: {} };

/** The id of the Credentials page. */
export const CREDENTIALS_PAGE = 'credentials';

/** What the window gives a host page when it draws it in a tab. */
export type HostPageProps = {
  readonly tabs: TabsStore;
  /** The tab the page is drawn in: where it keeps what the person chose (`usePageMemory`). */
  readonly tabId: TabId;
  /** The window's plugin store: what each plugin's interface came to (the entries the rail reads). */
  readonly plugins: PluginSource;
  /** The window's Retry for a plugin that is not there. */
  readonly onRetry: (id: string) => void;
  /** Opens a plugin at its own first page, the way the window does for the plugin's entry in the empty window (the model's disposition from the event). */
  readonly openPlugin: (plugin: string, event: ModifierEvent | undefined) => void;
  /** Opens the registry of plugins: none is installed. Absent: one is, or what is installed is not known yet. */
  readonly addPlugin?: (() => void) | undefined;
  /** The same, whatever is installed. */
  readonly browsePlugins?: (() => void) | undefined;
  /** Whether the plugin contributes a destination the host can open. */
  readonly canOpenPlugin?: ((id: string) => boolean) | undefined;
  /** What the window knows of the connections of its plugins and what choosing one does (`connections/`). Absent: the window has none (a test of another part), and a page that lists them lists none. */
  readonly connections?: HostConnections | undefined;
  /** The window's slot overlay switch (EX5b): the Extensions page turns it on and off. Absent: the window has none, and a page that offers it offers none. */
  readonly slots?: SlotSwitch | undefined;
  /** The window's operations, and the way to what one is about. Absent: the window has none. */
  readonly runs?:
    | {
        readonly model: Operations;
        readonly open: OpenSubject;
        readonly finding: DrawFinding;
        readonly leftOpen?: LeftOpen | undefined;
      }
    | undefined;
  /** Opens a settings page in this window's Settings surface. */
  readonly openSettings?: ((target: string) => void) | undefined;
  /** The window's problems, of which Home shows what resolved. Absent: the window has no list of problems. */
  readonly problems?: HomeProblems | undefined;
};

/** What a page may make its badge from: the window's own services, the ones a page it draws is given (`HostPageProps`). */
export type HostPageWindow = { readonly connections?: HostConnections | undefined };

/** Where a host page stands in the rail's bottom group (`HostPageDefinition.rail`). */
export type HostPageRail = {
  /** The place among the pages that have an entry, lowest first; pages that tie are told apart by their id. */
  readonly order: number;
  /**
   * What the entry says of what needs a person behind it: made once for the window, and listened to for as long as the window lives, because the rail is on screen when the page is not. It is the window's own source and never the page's store, which reads nothing
   * while the page is off the screen. Absent: the entry carries no badge.
   */
  readonly badge?: ((window: HostPageWindow) => RailBadgeSource) | undefined;
};

export type HostPageDefinition = {
  /** The page's id in a route (`{ plugin: 'host', contribution: id }`). */
  readonly id: string;
  /** What the tab and the palette call it. */
  readonly title: string;
  readonly icon: IconName;
  /** Other words the palette finds the page by, such as a name it had. */
  readonly keywords?: string | undefined;
  /** The page, drawn in the tab. */
  readonly Page: (props: HostPageProps) => ReactNode;
  /**
   * Whether the page is one tab in the whole window (ch16 S9, S26): Plugins is. Absent: it is. `false` is an ordinary tab, of which several may exist (Home), and an entry to it opens a new tab, unless the page asks to show one that is open (`reuse`).
   */
  readonly singleton?: boolean | undefined;
  /** The page of an empty tab: what is opened next takes its place (`Description.empty`), and no entry of the palette opens it. Absent: it is a page as any other. */
  readonly empty?: boolean | undefined;
  /**
   * An entry to a page that is not a singleton shows a tab that is already open on the page, the first in the strip's order, before it opens another one (the top row's Home button and the palette's command both do). Absent: every entry opens a tab. Moot for a singleton, which is always shown where it is.
   */
  readonly reuse?: boolean | undefined;
  /** How the shell presents the page: bounded `pane` by default, `document` to scroll it as a whole, or `split` when the page paints its own islands. */
  readonly layout?: ShellRegistration['layout'];
  /**
   * What the tab says for a route of the page when it says more than the page's name: the Graph page names the resource it is about. Absent: `title`. Asked each time the tab is described, so it is pure and cheap.
   */
  readonly titleOf?: ((route: Route) => string) | undefined;
  /**
   * The page follows its tab's route: a change of the route's parameters (by the page itself, Back, Forward or a link) is the same page given new ones, which it reads with `usePageLocation`, and not another page drawn from scratch (`pageKeyOf`). Absent: another route is another page.
   */
  readonly followsRoute?: boolean | undefined;
  /**
   * The page says for itself when it has drawn (`useReportSettled`), as a page of a plugin does: the window does not take it for drawn when the tab moves to it. A page that loads its own code says it when the code has drawn, or its failure has; until then the tab keeps
   * the page before, and the window does not take it for ready. Absent: a page of the host draws at once.
   */
  readonly settlesItself?: boolean | undefined;
  /**
   * Why the window does not offer the page, in a sentence, or `undefined` when it does. A page that is not offered is left out of the palette, is refused when a route opens it, and is not brought back with a saved session or a closed tab (`restore`). Asked
   * each time the palette opens and each time a route is opened or restored, so it is cheap.
   * The Graph page is the page that has one: it is offered only in a build that links the history provider, which is private, so a build without it never offers the page. The hook's uses are `availability` and `restore` in `contributions.ts`, the filter in `palette.ts` and the wait for the offer in `PluginHostScreen.tsx`.
   */
  readonly unavailable?: (() => string | undefined) | undefined;
  /**
   * The page has an entry in the rail's bottom group (CU7): below the plugins, pinned to the bottom of the column, named by `title`, drawn with `icon`, and current while the page is the tab on screen. Choosing it opens the page as the palette's command does. Absent: no entry; the
   * page is opened from the palette. A page that is not offered (`unavailable`) has none.
   */
  readonly rail?: HostPageRail | undefined;
  /**
   * An entry to the page (the rail's key, the palette's command) opened it, and `tab` is the tab that shows it now: the page puts itself at its front. A page with sides, the Credentials page on its Connections side, is taken back to its first by the key that names it,
   * which changes nothing of the tab (a singleton that is shown is shown again), so no navigation tells the page. Called once, after the open was done and not refused, with the window's tabs. Absent: the entry changes nothing of the page, as before.
   */
  readonly opened?: ((tabs: TabsStore, tab: TabId) => void) | undefined;
};

const pages = new Map<string, HostPageDefinition>();

/** Registers a host page, replacing the one with its id. */
export function registerHostPage(page: HostPageDefinition): void {
  pages.set(page.id, page);
}

/** The host page a route names; `undefined` for a route of a plugin, and for a host route no page is registered for. */
export function hostPageOf(route: Route): HostPageDefinition | undefined {
  return route.plugin === HOST_PLUGIN ? pages.get(route.contribution) : undefined;
}

/** Every registered host page, in the order they were registered. */
export const allHostPages = (): readonly HostPageDefinition[] => [...pages.values()];

/** The host pages that have an entry in the rail's bottom group and are offered now, in the order of their `rail.order`. */
export function railPages(): readonly HostPageDefinition[] {
  return allHostPages()
    .filter(
      (page): page is HostPageDefinition & { readonly rail: HostPageRail } =>
        page.rail !== undefined && page.unavailable?.() === undefined,
    )
    .sort((a, b) => a.rail.order - b.rail.order || compareText(a.id, b.id));
}

/**
 * Opens a host page the way every entry to it does, the palette's command, the top row's buttons and the rail's entry: a singleton is shown where it is open, a page that asks (`reuse`) is shown in the tab that already holds it, any other page opens a new tab.
 * `how: 'new'` is for an entry that must not replace the page on screen (the top row's buttons): a singleton is still shown where it is open, else it gets a tab of its own.
 * A page that asks (`opened`) is told which tab shows it.
 */
export function openHostPage(
  tabs: TabsStore,
  page: HostPageDefinition,
  source: string,
  how?: 'new',
): OpenResult | TabResult {
  const route = { plugin: HOST_PLUGIN, contribution: page.id };
  const state = tabs.getSnapshot();
  const holding =
    page.singleton === false && page.reuse === true
      ? state.order.find((id) => {
          const shown = state.tabs[id]?.location.route;
          return (
            shown?.kind === undefined &&
            shown.plugin === HOST_PLUGIN &&
            shown.contribution === page.id
          );
        })
      : undefined;
  // An empty tab has no page to keep: whatever opens takes its place.
  const empty = state.active !== null && state.tabs[state.active]?.face.empty === true;
  const fresh = how === 'new' || page.singleton === false;
  const opened =
    holding === undefined
      ? tabs.open({ route }, { how: fresh && !empty ? 'new' : 'smart', source })
      : tabs.activate(holding);
  if (opened.status === 'done') {
    page.opened?.(tabs, opened.id);
  }

  return opened;
}

/** The badges of the rail's entries of the host pages: one store, as `useSyncExternalStore` reads one, over the sources of the pages that ask for one. A badge is listened to for as long as somebody listens to this, which is the window's rail. */
export type RailBadges = {
  readonly subscribe: (listener: () => void) => () => void;
  /** The badge of each page that has something to say, by the page's id. The same map while no badge changed. */
  readonly getSnapshot: () => ReadonlyMap<string, RailBadge>;
};

const NO_BADGES: ReadonlyMap<string, RailBadge> = new Map();

/** The badges of this window's rail, over every registered page that asks for one (`HostPageRail.badge`). */
export function railBadgesOf(window: HostPageWindow): RailBadges {
  const sources = allHostPages().flatMap((page): Array<readonly [string, RailBadgeSource]> => {
    const make = page.rail?.badge;
    return make === undefined ? [] : [[page.id, make(window)]];
  });
  let held = NO_BADGES;
  return {
    subscribe: (listener) => {
      const stops = sources.map(([, source]) => source.subscribe(listener));
      return () => {
        for (const stop of stops) {
          stop();
        }
      };
    },
    getSnapshot: () => {
      const read = sources.flatMap(([id, source]): Array<readonly [string, RailBadge]> => {
        const badge = source.getSnapshot();
        return badge === undefined ? [] : [[id, badge]];
      });
      if (read.length === held.size && read.every(([id, badge]) => held.get(id) === badge)) {
        return held;
      }

      held = read.length === 0 ? NO_BADGES : new Map(read);
      return held;
    },
  };
}
