import { quitsByChord } from '../../../shell/chords/useQuitChord';
import type { ThemeCatalogTheme } from '@omniviewdev/kit';
import type { Intent, Updates } from '../../../shell/updates/store';
import { restartLabel } from '../../../shell/updates/words';
import type { ThemePreview } from '../../../appearance';
import type { ChromeBindings } from '../../../shell/chrome/types';
import {
  ACCESSIBLE_VIEW_CHORD,
  ACCESSIBLE_VIEW_COMMAND,
  createAnnouncer,
  createPaletteStore,
  NEW_TERMINAL,
  normaliseRoute,
  SCREEN_READER_COMMAND,
  screenReaderSaid,
  seedChips,
  TAB_PALETTE_COMMANDS,
  tabCommands,
  TERMINAL_TOOL,
  TERMINAL_TOOL_ID,
  togglePanel,
  togglePanelMaximized,
  equaliseTool,
  focusPane,
  focusSashOfActivePane,
  MAIN_PANE,
  moveToPane,
  paneDefaults,
  sidebarPanes,
  type Contributions,
  type Description,
  type OpenPalette,
  type PaletteBindings,
  type PaletteCandidate,
  type PaletteSeam,
  type PaletteCommandOutcome,
  type PaletteCommandRef,
  type PaletteScope,
  type PaletteSource,
  type PanelStore,
  type Route,
  type ShellSidebar,
  type TabsStore,
} from '../../../shell';
import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import type { WindowCommand } from '../../../shell/palette/host';
import type { AcceptedAction, KeymapBindings } from '../../../shell/chords/bindings';
import { chordGlyphs } from '@omniviewdev/kit';
import { shortcutText } from '../../../shell/core/keymap/shortcuts';
import { defaultKeymap, PAGE_SEARCH_KEY, type Keymap } from '../../../shell/core/keymap/keymap';
import { activePageIn } from '../../../shell/core/context';
import type { TabId, TabResult, TabRoute } from '../../../shell/core/tabs';
import { KEYMAP_SETTINGS_TARGET } from '../../../shell/settings/model/target';
import { openable } from '../../../../packages/omniviewdev-runtime/src/ui/contract/admit';
import { readTarget } from '../../../../packages/omniviewdev-runtime/src/ui/contract/sidebarTargets';
import { readKeywords } from '../../contract/sidebarKeywords';
import type {
  ContributionV1,
  FrameV1,
  PanelHostV1,
  SidebarNodeV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import type { ActionHost } from '../actions/host';
import { actionChordKey, KEYMAP_PROBLEMS, projectChords } from '../actions/project/chords';
import {
  ACCEPT_PALETTE_ACTION,
  findPaletteAction,
  PREVIEW_PALETTE_ACTION,
  projectPalette,
  RUN_PALETTE_ACTION,
} from '../actions/project/palette';
import { followActive, triggerAction } from '../actions/run';
import type { ActionItemV1 } from '../actions/types';
import { laneNameOf, type ConnectionNames } from '../../../shell/connections/connectionName';
import { disconnectLabel } from '../connections/picker';
import type { ConnectionVerbs } from '../connections';
import type { HostConnections } from '../../../shell/connections/contracts';
import type { HostConnection } from '../../../shell/connections/types';
import { canDisconnect, faceOf } from '../../../shell/connections/words';
import { newTabPlace } from '../pages/newTabRoute';
import {
  areaConnectionOf,
  connectionOf,
  objectOf,
  placeOf,
  routeKey,
} from '../context/contributions';
import { type PluginSource } from '../../loader/pluginSource';
import { focusPageSearch, hasPageSearch } from '../../../shell/tabs/pageFocus';
import { allHostPages, HOME_PAGE_ID, openHostPage } from '../../../shell/hostPages';
import { layoutOn, PAGES_WITH_LAYOUTS } from '../../../page/columnLayout/pageLayouts';
import type { PageLayoutStore } from '../../../page/columnLayout';
import { HIDE_SLOTS, SHOW_SLOTS, slotsAnnouncement } from '../extensions/slotSwitch';
import { type SlotSwitch } from '../../../shell/slotSwitch';
import { commandOf, providersOf, runCommand } from './paletteProviders';
import type { PluginEntry } from '../../loader/pluginStore';
import type { Published } from '../context/published';
import { failedOf, fallbackGlyphOf, inRailOrder, railOf } from '../../../shell/pluginRail';
import {
  graphIdentifierSource,
  IDENTIFIER_REF,
  type GraphIdentifierHost,
} from './graphIdentifierSource';
import {
  observedResourceSource,
  refreshObservedResources,
  type ObservedRankingContextSource,
  type ObservedResourceTransport,
} from './resourceSearch';
import type { TabNavigation } from '../window/useViewNavigation';
import { DATA_SOURCES_PAGE } from '../../../shell/data-sources-page/route';
import { labelOf } from '../../../shell/connections/labels';
import { clipText } from '../../../page/sectionClip';
import { entrySubject } from '../../../shell/entrySubject';

/** What a person reports from the palette and the Help menu: a problem, or slowness (`shell/report`). */
export type ReportCategory = 'bug' | 'slow';

type Ready = Extract<PluginEntry, { readonly phase: 'ready' }>;

function lostConnection(
  previous: readonly HostConnection[],
  next: readonly HostConnection[],
): boolean {
  if (previous === next) {
    return false;
  }

  const connected = new Map<string, Set<string>>();
  for (const row of next) {
    if (row.state !== 'connected') {
      continue;
    }

    const keys = connected.get(row.plugin);
    if (keys === undefined) {
      connected.set(row.plugin, new Set([row.key]));
    } else {
      keys.add(row.key);
    }
  }

  return previous.some(
    (row) => row.state === 'connected' && !connected.get(row.plugin)?.has(row.key),
  );
}

// The host's side of the command palette (ui-next/shell/core/palette is the model, ui-next/shell/palette draws it): the sources the host registers, the commands it can run, what the palette opens
// with, and what it keeps up to date while the window lives. The model is plugin-agnostic and so is this: what a plugin is called, where its pages are and whether a route can open all come from
// what the host already answers (`Contributions`, the plugin source, the sidebar nodes a plugin's hook published), and the host's own words are the only ones written here.
//
// The host's sources answer synchronously from current window state. A source returns candidates without looking at the query; the model scores, filters and ranks them.
// While the palette is narrowed to a plugin (ch16 S69), it offers that plugin's places and actions alongside the host's own commands.
//   Pages     the home of each plugin, whatever state it is in, and a row for each page of a plugin that is ready that its sidebar opens (section Go to). A page's row says where it is as the design lab's kind rows do
//             ("Workloads", the connection first when the palette is not narrowed to it) and is found by the keywords its sidebar entry gives it (`contract/sidebarKeywords.ts`), which the palette ranks as names.
//   Tabs      the open tabs, in the strip's order (section Tabs).
//   Commands  what the host can do from here, including actions for the foreground, each with the reason it cannot when it cannot (section Commands).
// And one more for each provider a plugin that is ready declares (contract/v1.ts, `palette`; `paletteProviders.ts` makes them): registered when the plugin is ready and taken away, with its pending requests and its rows,
// when it is not (PO1). A plugin's rows open through the tab model exactly as the host's own do, and a command a row names runs the plugin's own function, looked up again immediately before it runs.

/** What the host hands the palette. */
export type HostPaletteDeps = {
  /** The tab model: places open through it, its tabs are listed, and the tab commands run on it. */
  readonly tabs: TabsStore;
  readonly tabNavigation?: Pick<TabNavigation, 'answered'> | undefined;
  /** The installed plugins and the state each is in. */
  readonly plugins: PluginSource;
  /** What the tab model asks the host: a route's words and whether it can open, and a plugin's home. */
  readonly contributions: Contributions;
  /** The sidebar nodes the plugin on screen published, by plugin id. Nothing, or null: the contribution's skeleton stands. */
  readonly nodes: Published<readonly SidebarNodeV1[] | null>;
  /** The window's bottom panel. Absent: there is no panel to toggle. */
  readonly panel: PanelStore | undefined;
  readonly platform: 'mac' | 'other';
  /** The layouts chosen for pages (`page/columnLayout/pageLayouts.ts`): a command for each layout that is not on. Absent: the window has nothing to keep a choice in, and offers none. */
  readonly pageLayouts?: PageLayoutStore | undefined;
  /** What the top row's Data sources button follows (`WindowCommand.needs`). Absent: the button says nothing of the sources. */
  readonly sourceNeeds?: WindowCommand['needs'];
  /** The same for the Home button. */
  readonly homeNeeds?: WindowCommand['needs'];
  /** Closes the window, where the app has one of its own. */
  readonly onCloseWindow: (() => void) | undefined;
  /** Quits the app. It is offered where the app has no application menu to quit from. */
  readonly onQuit?: (() => void) | undefined;
  /** Opens Settings (the shell's control: `shell/settings/host.ts`). Absent: the window has none, and the command is not offered. */
  readonly openSettings?: ((target?: string) => void) | undefined;
  /** The window's updates (`shell/updates`). Absent: the commands are not offered. */
  readonly updates?: Pick<Updates, 'getSnapshot' | 'request'> | undefined;
  /** Opens the Report a problem window for a category (`shell/report`). Absent: the window has none, and the two commands are not offered. */
  readonly openReport?: ((category: ReportCategory) => void) | undefined;
  /** The way from the page on screen to one list over several connections (`together/host.ts`): what it is called, `undefined` where the page has none, and its key. Absent: the window has no such lists. */
  readonly several?:
    | {
        readonly title: () => string | undefined;
        readonly shortcut: () => string | undefined;
        readonly open: () => void;
      }
    | undefined;
  /** The window's temporary theme paint and its committed theme selection. */
  readonly themePreview?: ThemePreview | undefined;
  /** The Add filter control of the active, readable and visible list. */
  readonly filterButton?: (() => HTMLButtonElement | undefined) | undefined;
  /**
   * The Terminal tool's screen reader mode: `toggle` flips the window's one choice and answers what it is now, and `say` tells a person who cannot see the screen what it came to, through the window's live region.
   * Absent: the window has no Terminal tool, and the command is not offered.
   */
  readonly terminalScreenReader?:
    | { readonly toggle: () => boolean; readonly say: (text: string) => void }
    | undefined;
  /** Opens the accessible scrollback view of the terminal on screen (`Terminals.openAccessibleView`; says whether there was one). Absent: the window has no Terminal tool, and the command is not offered. */
  readonly terminalAccessibleView?: (() => boolean) | undefined;
  /** Starts a session in the Terminal tool, as its `+` does. Absent: the window has no Terminal tool, and the command is not offered. */
  /** Opens an empty tab (`openNewTab`). Absent: the window has none. */
  readonly newTab?: ((after?: TabId) => TabResult) | undefined;
  readonly newTerminal?: (() => void) | undefined;
  /**
   * The Terminal's pane commands: focus the next and the previous pane, resize a pane (the keyboard goes to a sash) and equalise the panes. A terminal takes Tab and every Control chord and F6 leaves it, so these are the way to the other panes and to a
   * sash on every platform, also where the pane chords are the browser's. Absent: the window has no Terminal tool, and they are not offered.
   */
  readonly terminalPanes?: boolean | undefined;
  /** Where the tab of a plugin that was used last is, while one is open. A page of a plugin that is not on screen opens in the connection of that tab, and its row says which. Absent: no connection is carried. */
  readonly lastShown?: ((plugin: string) => Route | undefined) | undefined;
  /**
   * What each mounted page published for the frame around it, by `routeKey` (the host's `frames`): the scope lane is where the shell knows the NAME of a connection. A route carries a connection by its key, which is not for
   * reading; the palette says the text of the lane's face marked as the connection, or labelled Connection in a plugin built before the marker (`connectionName.ts`), and no connection when none is known. Absent: no name is known, so no row says a connection.
   */
  readonly frames?: Published<FrameV1> | undefined;
  /** The names this window has for its connections (LH3b): the name the host gave a connection (its list's, which a rename changes at once, else the last it gave) comes before what a page's lane says. Absent: the rows say what the lanes of the pages say. */
  readonly names?: Pick<ConnectionNames, 'named' | 'get'> | undefined;
  /** What each plugin may ask of the bottom panel: handed to the plugin's commands as `context.panel`. Absent: the commands are given none. */
  readonly panelHosts?: ((plugin: string) => PanelHostV1) | undefined;
  /** Hears the rows a plugin's provider answered that were left out, and why: a problem for its author, said once for each. Default: the console. */
  readonly report?: ((problem: PaletteProblem) => void) | undefined;
  /** What the window knows of the connections of its plugins and what choosing one does (HM1). Absent: the window has none, and no row offers one. */
  readonly connections?: HostConnections | undefined;
  /** What asks before a connection is disconnected (`../connections/verbs.ts`). Absent: nothing here disconnects. */
  readonly verbs?: ConnectionVerbs | undefined;
  /** The slot overlay's switch, and where what a choice came to is said (EX5b). Absent: the window has no extension slots, and the command is not offered. */
  readonly slots?:
    | { readonly overlay: SlotSwitch; readonly say: (text: string) => void }
    | undefined;
  readonly resources?:
    | {
        readonly transport: ObservedResourceTransport;
        readonly open: NonNullable<PaletteSeam['openDeferred']>;
        readonly context: ObservedRankingContextSource;
      }
    | undefined;
  /**
   * The window's identifier search: a text the person pastes is read by the hub as an identifier (a security group ID, an ARN, a DNS name) and the resources that hold it are listed, in every plugin. `find` and `offered` are the window's reads, `recorded` is which connections the person records, `active` is the connection the page on screen is read in, and `open` opens a row of it. The connection the
   * read is made through, and the names the rows say, are the window's own (`connections`, `names`). Absent: the window has no graph history, and the palette has no such source.
   */
  readonly identifiers?:
    | (Pick<GraphIdentifierHost, 'find' | 'offered' | 'recorded' | 'active'> & {
        readonly open: NonNullable<PaletteSeam['openDeferred']>;
      })
    | undefined;
  /** The window's single catalog and runner for actions eligible in the foreground. */
  readonly actions?:
    | Pick<ActionHost, 'active' | 'current' | 'gone' | 'pin' | 'snapshot' | 'subscribe' | 'runner'>
    | undefined;
  /** What a person chose for the keys (the host commands and the actions they accepted a chord for). Absent: the defaults, and no suggestion is offered. */
  readonly bindings?:
    | Pick<KeymapBindings, 'getSnapshot' | 'subscribe' | 'validateAction' | 'setAction'>
    | undefined;
};

/** A thing a plugin's provider did that the palette did not take: which provider (`<plugin>:<its own id>`), and a sentence for the plugin's author. */
export type PaletteProblem = { readonly provider: string; readonly message: string };

/** What the shell is given (`PaletteBindings`), and what the host starts once the window is on screen. */
export type HostPalette = PaletteBindings & {
  /**
   * Keeps the palette in step with the window: it remembers the place on screen and each one the user moves to (Recent), and, while the palette is open, makes its list again when the tabs, the
   * plugins or the published nodes change. Answers the function that undoes all of it. A palette that is closed costs nothing: there is no timer, no listener on the document, and nothing here
   * but those subscriptions.
   */
  readonly attach: () => () => void;
  /**
   * Runs a command of the host by its id, as the palette does when a row is chosen: looked up again, and checked against what is true now, immediately before it runs. The app menu's items run through it,
   * and so does `host.search`, which opens the palette and is the one command it never lists.
   */
  readonly run: (
    command: PaletteCommandRef,
  ) => PaletteCommandOutcome | Promise<PaletteCommandOutcome>;
  /** The commands of the host a person can bind a chord to: every command the palette registers now, as the Keyboard page lists them. Commands a plugin contributes are not among them. */
  readonly commands: () => ReadonlyArray<{ readonly id: string; readonly title: string }>;
  /** Tells the palette which bars the window draws once the code that draws them is read (`../placements/chrome.ts`), and none when it goes: Customize layout is listed for each bar that has something to arrange, and for none before. */
  readonly seat: (bars: ChromeBindings | undefined) => void;
  /** Tells the palette the sidebar that is on screen and the plugin it is of: with panes, there is a command that goes to each and one that resets their sizes. */
  readonly showPanes: (owner: string | undefined, sidebar: ShellSidebar | undefined) => void;
};

/** What the model calls the host's own sources, and the plugin it says owns them. */
const OWN = { plugin: 'host', pluginName: 'Omniview' } as const;

const UNSAVED = 'This tab has unsaved changes.';
const CHANGE_THEME = 'Change theme';
const APPLY_THEME = 'host.appearance.applyTheme';
/** The most distinct things the host says of one plugin's sidebar, whatever the plugin does next (`tell`). */
const MAX_SAID = 8;

/**
 * A list of places as one text: a place another part already named is said once ("north", never "north · north"). A part is a list of places joined by ` › `, and the parts are joined by
 * ` · `. The model says the places of a recent the same way, and the design lab's palette says those of a tab.
 */
function placesOf(parts: readonly string[]): string {
  const seen = new Set<string>();
  const said: string[] = [];
  for (const part of parts) {
    const chunks: string[] = [];
    for (const chunk of part.split(' · ')) {
      const fresh = chunk.split(' › ').filter((place) => {
        const key = place.toLowerCase();
        if (place === '' || seen.has(key)) {
          return false;
        }

        seen.add(key);
        return true;
      });
      if (fresh.length > 0) {
        chunks.push(fresh.join(' › '));
      }
    }

    if (chunks.length > 0) {
      said.push(chunks.join(' · '));
    }
  }

  return said.join(' · ');
}

/** The words a row is found by, each once whatever its case: the keywords of a candidate. */
function wordsOf(parts: readonly string[]): string {
  const seen = new Set<string>();
  return parts
    .filter((part) => {
      const key = part.trim().toLowerCase();
      if (key === '' || seen.has(key)) {
        return false;
      }

      seen.add(key);
      return true;
    })
    .join(' ');
}

type Leaf = {
  readonly node: SidebarNodeV1;
  /** The labels of the groups it sits in, outermost first. */
  readonly groups: readonly string[];
};

/** The entries of a sidebar that are not groups, in the order the sidebar draws them. */
function leavesOf(nodes: readonly SidebarNodeV1[], groups: readonly string[] = []): Leaf[] {
  return nodes.flatMap((node) =>
    node.children === undefined
      ? [{ node, groups }]
      : leavesOf(node.children, [...groups, node.label]),
  );
}

/** What the host says to a plugin's author about the entries of its sidebar: the plugin's entry in the store (so a plugin that is loaded again is told again) and a sentence. */
type Tell = (entry: PluginEntry, message: string) => void;

/**
 * Two page rows of different plugins that would read alike (the same title and the same words under it) are told apart by the plugin's name, put first ("Acme · Group", "Acme · north · Group"): on those rows only, in the text the row
 * draws and so in the name a screen reader reads. It is the rule a session tab's scope follows when two tabs read alike: said when it is needed, so it is judged on the rows the source lists and never on the query. The name does not tell
 * apart two plugins of one name, nor two pages of one plugin: such rows read as they did. `owners` is the name of the plugin each page row (by its place in `rows`) belongs to.
 */
function tellApart(
  rows: PaletteCandidate[],
  owners: ReadonlyMap<number, string>,
): PaletteCandidate[] {
  const reading = new Map<string, number[]>();
  for (const index of owners.keys()) {
    const row = rows[index];
    if (row !== undefined) {
      const key = JSON.stringify([row.title, row.context ?? '']);
      reading.set(key, [...(reading.get(key) ?? []), index]);
    }
  }

  for (const alike of reading.values()) {
    if (new Set(alike.map((index) => owners.get(index))).size < 2) {
      continue;
    }

    for (const index of alike) {
      const row = rows[index];
      if (row !== undefined) {
        rows[index] = { ...row, context: placesOf([owners.get(index) ?? '', row.context ?? '']) };
      }
    }
  }

  return rows;
}

/**
 * The rows of the pages source. For each plugin, ready ones first in the order of the rail and then the others as the source lists them: its home, then a row for each page its sidebar opens.
 * A plugin that is not ready has its home alone: that opens a page that says what is wrong, and the model draws the row as Degraded. The home says where it is: its page's title when that is
 * not the plugin's name again. The sidebar's entry for the home is not a second row: its label is said by the home instead, when the home had nothing to say, and found by it, and so are its keywords.
 *
 * A page's row says where it is as the design lab's kind rows do (`shell-search.js`, `connectionRows`: `where(place)` is the connection and a place, or the place alone): the groups it sits in ("Workloads"), with the
 * connection it opens in before them, by its NAME (`connectionNameOf`: never the key the route carries), unless a chip has narrowed the palette to that connection (it says it); a page that sits in no group says the connection
 * alone, chip or none (the design lab says "Cluster" there: a group only its plugin can name, so the host makes none up), and the plugin's name only for a page with neither. A connection no lane names is not said. Rows of different plugins that would read alike are told apart (`tellApart`). One route is one row, as in the design lab
 * (`gotoCandidates`: "the same destination offered twice is one row that keeps the context and the keywords either one gave"): an entry the sidebar names twice is listed once, with the keywords and the group names of both and the first group there was to say. The open tab
 * of a page is a row of the tabs source besides, and not this one's business. The keywords of an entry are the other names its page is known by (`contract/sidebarKeywords.ts`): the row's aliases, which the model
 * ranks as names and never draws.
 */
function pagesOf(
  { tabs, plugins, contributions, nodes, frames, names, lastShown }: HostPaletteDeps,
  scope: PaletteScope,
  tell: Tell,
): PaletteCandidate[] {
  const only = scope.plugin;
  const entries = plugins.getSnapshot();
  const rail = railOf(entries);
  // The palette draws a plugin's home by one glyph, with no room for the badge of a state: a plugin that did not load has the fault glyph, as it always had; the rail and the page of plugins draw its own icon with the badge on it.
  const glyphs = new Map(
    [...rail, ...failedOf(entries)].map((entry) => [
      entry.id,
      entry.status === 'error' ? 'status-error' : entry.icon,
    ]),
  );
  // A plugin that is the product of a brand is drawn by the brand's mark, as the rail draws it, unless it did not load: the fault glyph says that.
  const brands = new Map(
    [...rail, ...failedOf(entries)].flatMap((entry) =>
      entry.brand === undefined || entry.status === 'error'
        ? []
        : [[entry.id, entry.brand] as const],
    ),
  );
  const wanted = inRailOrder(entries).filter((entry) => only === null || entry.id === only);
  const active = paletteRoute(activePageIn(tabs)?.location.route);
  const onScreen = active?.plugin;
  const rows: PaletteCandidate[] = [];
  const owners = new Map<number, string>();
  for (const entry of wanted) {
    // A page of a plugin that is not on screen opens in the connection of the tab of that plugin that was used last (the tab model gives a page the connection of the tab it is opened from, and that tab is another plugin's).
    const last = onScreen === entry.id ? undefined : lastShown?.(entry.id);
    const connection = last === undefined ? undefined : connectionOf(last);
    // The route the page opens from: the tab on screen's when the plugin is on screen, else the one its last used tab is at. Its connection is a KEY, which a chip may already name (the chip's id); what a row says is the NAME the
    // page's lane gave it, and no connection when none is known. A row says it before its groups unless a chip has narrowed the palette to that connection and says it already (a palette keeps its chips when the tab moves on,
    // so a chip of another connection does not say it); a page that sits in no group says it whatever the chip says, as there is nothing else for it to say.
    const from = onScreen === entry.id ? active : last;
    const opensIn = from === undefined ? undefined : connectionOf(from);
    const opensAs = connectionNameOf(frames, names, from);
    const said = scope.scope !== null && scope.scope.id === opensIn ? undefined : opensAs;
    const name = entry.phase === 'ready' ? entry.contribution.plugin.name : entry.name;
    const input = contributions.home?.(entry.id);
    const home = input === undefined ? undefined : normaliseRoute(input);
    const title = home === undefined ? '' : (contributions.describe(home)?.title ?? '').trim();
    let context = title.toLowerCase() === name.toLowerCase() ? '' : title;
    const found = [name, title];
    const homeWords: string[] = [];
    const pages = new Map<
      string,
      {
        readonly node: SidebarNodeV1;
        groups: readonly string[];
        readonly route: Route;
        readonly words: string[];
        readonly places: string[];
      }
    >();
    // The entries of the panes are their skeletons': what a pane's hook answers is live, and comes from the search.
    const leaves =
      entry.phase === 'ready'
        ? [
            ...leavesOf(
              openable(
                nodes.get(entry.id) ?? entry.contribution.sidebar.nodes,
                entry.contribution.pages,
              ),
            ),
            ...(entry.contribution.sidebar.panes ?? []).flatMap((pane) =>
              leavesOf(openable(pane.nodes ?? [], entry.contribution.pages), [pane.title]),
            ),
          ]
        : [];
    for (const { node, groups } of leaves) {
      // What an entry opens (KL5): a page with the parameters it opens with is that place, one row for each place; an entry that opens a connection is no page (the palette lists the plugin's connections itself).
      const opens = readTarget(node);
      const plain =
        'target' in opens && opens.target.kind === 'page' && opens.target.connection === undefined
          ? normaliseRoute({
              plugin: entry.id,
              contribution: opens.target.page,
              params: opens.target.params,
            })
          : undefined;
      // An object that a hook lists is no page of the plugin's to go to: objects come from the search.
      if (
        plain === undefined ||
        (entry.phase === 'ready' &&
          objectOf(entry.contribution.pages[plain.contribution]) !== undefined)
      ) {
        continue;
      }

      const route: Route =
        connection === undefined ? plain : { ...plain, params: { ...plain.params, connection } };
      const read = readKeywords(node);
      for (const problem of read.problems) {
        tell(entry, problem);
      }

      if (home !== undefined && routeKey(plain) === routeKey(home)) {
        found.push(node.label);
        homeWords.push(...read.words);
        context =
          context === '' && node.label.toLowerCase() !== name.toLowerCase() ? node.label : context;
      } else {
        const same = pages.get(routeKey(plain));
        if (same === undefined) {
          pages.set(routeKey(plain), {
            node,
            groups,
            route,
            words: [...read.words],
            places: [...groups],
          });
        } else {
          // The row keeps what either entry gave: the words of both, the groups of both as words it is found by, and the first group there was to say (a page named at the top and again in a group is in the group).
          same.words.push(...read.words);
          same.places.push(...groups);
          if (same.groups.length === 0) {
            same.groups = groups;
          }
        }
      }
    }

    if (home !== undefined) {
      rows.push({
        id: `home:${entry.id}`,
        kind: 'home',
        noun: 'Plugin home',
        title: name,
        icon: glyphs.get(entry.id) ?? fallbackGlyphOf(entry),
        tone: 'neutral',
        ...(brands.has(entry.id) ? { brand: brands.get(entry.id) } : {}),
        route: home,
        context,
        keywords: wordsOf(found),
        aliases: wordsOf(homeWords),
        order: rows.length,
      });
    }

    for (const { node, groups, route, words, places } of pages.values()) {
      owners.set(rows.length, name);
      rows.push({
        id: `page:${entry.id}:${node.id}`,
        kind: 'page',
        noun: 'Page',
        title: node.label,
        icon: node.icon,
        ...(node.visual === undefined && node.identity === undefined
          ? {}
          : { subject: entrySubject(node) }),
        tone: 'neutral',
        route,
        context:
          groups.length === 0
            ? (opensAs ?? name)
            : placesOf([said ?? '', groups.join(' › ')]) || name,
        keywords: wordsOf([name, ...places]),
        aliases: wordsOf(words),
        order: rows.length,
      });
    }
  }

  return tellApart(rows, owners);
}

/**
 * The name the connection a route names has now: the one the host gave it (`ConnectionNames.named`), else the one the scope lane the page at `route` published says (`connectionName.ts`: the face marked as the connection, else the one labelled Connection). A route that names a connection
 * has its face made by `contributions.describe`; this reads the names for a route that names none (the plugin reads its own connection, and its page says which), and for a row of a page that was not drawn. `undefined` when none is known: a row then says no connection.
 */
function connectionNameOf(
  frames: Published<FrameV1> | undefined,
  names: HostPaletteDeps['names'],
  route: Route | undefined,
): string | undefined {
  if (route === undefined) {
    return undefined;
  }

  const key = connectionOf(route);
  const named = key === undefined ? undefined : names?.named(route.plugin, key);
  if (named !== undefined) {
    return named;
  }

  // A frame stays only while a tab is at its route. For a page whose last tab closed, a route that names its connection has the name the window learned for that connection from the page's lane. A route that names none goes to the connection the
  // plugin has when the row opens, which a lane that was published earlier does not say: it has no name.
  const lane = laneNameOf(frames?.get(routeKey(route))?.scope);
  if (lane === null) {
    return undefined;
  }

  return key === undefined || names === undefined ? lane : names.get(route.plugin, key, lane);
}

/**
 * Whether what a row opens is in another connection than the one the palette is narrowed to. A tab is where it is now. A route is where the window takes it: one that names no connection is read in that of the tab it is opened from, which may have
 * moved on since the palette was opened.
 */
function isElsewhere(
  { tabs, contributions }: HostPaletteDeps,
  ...[{ tab, route }, { chips }]: Parameters<NonNullable<PaletteSeam['isElsewhere']>>
): boolean {
  const state = tabs.getSnapshot();
  const from = state.active === null ? undefined : state.tabs[state.active]?.location.route;
  const lands =
    tab !== undefined
      ? state.tabs[tab]?.location.route
      : route && (contributions.complete?.(route, { from, source: 'search' }) ?? route);
  const key = lands && connectionOf(lands);
  const scope = chips.find(({ kind }) => kind === 'scope');
  return scope !== undefined && key !== undefined && key !== scope.id;
}

/**
 * The rows of the tabs source: each open tab in the strip's order, naming the tab as the tab model does and carrying its route, so a tab of a plugin that did not load is Degraded. Where it is
 * reads as the design lab's does: the crumbs of its path between the plugin's name and the page's own title, then its scope, and the tab on screen is marked. The mark is drawn and never
 * matched, so a search for those words does not find the one tab that holds them.
 */
function tabsOf(
  { tabs, plugins, frames, names }: HostPaletteDeps,
  only: string | null,
): PaletteCandidate[] {
  const state = tabs.getSnapshot();
  const rows: PaletteCandidate[] = [];
  const installed = new Set(plugins.getSnapshot().map((entry) => entry.id));
  for (const id of state.order) {
    const tab = state.tabs[id];
    const identity = tabs.selectors.identity(state, id);
    if (
      tab === undefined ||
      identity === undefined ||
      (only !== null && tab.location.route.plugin !== only)
    ) {
      continue;
    }

    const { route } = tab.location;
    const { pluginName } = tab.face;
    // The face the tab model made says the connection by its name or not at all (`contributions.describe`): the crumbs above the page's own, then the scope. A route that carries no key has no scope, and its page's lane says
    // the connection it is read in.
    const above = identity.path.slice(0, -1).map((crumb) => crumb.label);
    if (above[0]?.toLowerCase() === pluginName.toLowerCase()) {
      above.shift();
    }

    const page = paletteRoute(route);
    const where = placesOf([
      above.join(' › '),
      connectionNameOf(frames, names, page) ?? tab.face.scope?.label ?? '',
    ]);
    rows.push({
      id,
      kind: 'tab',
      noun: 'Tab',
      title: identity.title,
      icon: tab.face.icon,
      ...(tab.face.subject === undefined ? {} : { subject: tab.face.subject }),
      tab: id,
      // A tab whose plugin is gone can still be switched to (the strip does, and its page says what happened): its row names no destination, so it is not refused as one.
      route: installed.has(route.plugin) ? page : undefined,
      context: state.active === id ? placesOf([where, 'Current tab']) : where,
      matchContext: where,
      keywords: wordsOf([
        pluginName === '' ? route.plugin : pluginName,
        page?.contribution ?? identity.title,
      ]),
    });
  }

  return rows;
}

/** What a tab operation answers, as far as a command reads it. */
type TabAnswer =
  | { readonly status: 'done' | 'noop' | 'window' }
  | { readonly status: 'confirm' }
  | { readonly status: 'refused'; readonly message: string };

/** A refusal is reported with the tab model's reason. Without a UI question, a dirty tab is left alone. */
function outcomeOf(answer: TabAnswer): PaletteCommandOutcome {
  if (answer.status === 'refused') {
    return { ok: false, reason: answer.message };
  }

  return answer.status === 'confirm' ? { ok: false, reason: UNSAVED } : true;
}

/** A command of the host: what the palette lists, and what runs when it is chosen. */
type HostCommand = {
  readonly id: string;
  readonly title: string;
  readonly context: string;
  readonly icon: string;
  /** Words it is found by besides its title. */
  readonly keywords?: string | undefined;
  /** The chord the host binds to it, written for the platform. Absent: none is bound, and none is invented. */
  readonly shortcut?: string;
  /** Why it cannot run now. Absent: it can. */
  readonly unavailable?: string;
  readonly run: () => PaletteCommandOutcome | Promise<PaletteCommandOutcome>;
};

/** The host pages the top row draws a button for, in its order. */
const WINDOW_PAGES: readonly string[] = [HOME_PAGE_ID, 'plugins', DATA_SOURCES_PAGE];

const PAGE_SEARCH = 'host.page.search';

/** What the ids of the commands of a sidebar's panes begin with. They are of the plugin on screen, so a person binds no key to one. */
const PANE_COMMAND = 'host.pane.';

/** The sidebar on screen, when it has panes, and the plugin it is of. */
type Stacked = { readonly owner: string; readonly sidebar: ShellSidebar };

/**
 * The commands the host can run from here, made from what is true now: the tab commands (`shell/tabs/commands.ts`, the tab context menu's too), Toggle panel (when there is a panel), New terminal and the Terminal's screen reader switch (when the window has the Terminal tool), Settings (when the window has them),
 * Close window (only on a Mac, and only when the app can close its window: elsewhere the main window hides and nothing brings it back, decision A17). The palette lists them and the runner looks them
 * up here, so what it runs is what it checked a moment before.
 */
function commandsOf(
  {
    tabs,
    tabNavigation,
    panel,
    platform,
    onCloseWindow,
    onQuit,
    openSettings,
    openReport,
    updates,
    filterButton,
    terminalScreenReader,
    terminalAccessibleView,
    newTab,
    newTerminal,
    terminalPanes,
    slots,
    bindings,
    pageLayouts,
    several,
  }: HostPaletteDeps,
  changeTheme: (() => boolean) | undefined,
  bars: ChromeBindings | undefined,
  stacked: Stacked | undefined,
): HostCommand[] {
  // The app's own window gets the chords the shell binds natively; a browser tab keeps those for itself, and the shell's Control Option chords are what work there.
  const native = onCloseWindow !== undefined;
  const keymap: Keymap = bindings?.getSnapshot().keymap ?? defaultKeymap(platform, native);
  const tabRows = tabCommands(
    { tabs, platform, native, keymap, onNewTab: newTab },
    tabs.getSnapshot().active,
  );
  const commands: HostCommand[] = TAB_PALETTE_COMMANDS.map((id) => ({
    id: `host.tab.${id}`,
    title: tabRows[id].title,
    context: 'Tabs',
    icon: tabRows[id].icon,
    shortcut: tabRows[id].shortcut,
    unavailable: tabRows[id].unavailable,
    run: (): PaletteCommandOutcome | Promise<PaletteCommandOutcome> => {
      const result = tabRows[id].run();
      const answered = result.status === 'confirm' ? tabNavigation?.answered(result) : undefined;
      return answered
        ? answered.then((applied) =>
            applied === undefined ? { keepOpen: true } : outcomeOf(applied),
          )
        : outcomeOf(result);
    },
  }));
  const add = filterButton?.();
  if (add !== undefined) {
    commands.push({
      id: 'host.list.addFilter',
      title: 'Add filter',
      context: 'List',
      icon: 'list-filter',
      run: () => {
        // The modal returns focus on close. Open the native control afterwards, only if it still belongs to this list.
        setTimeout(() => {
          if (filterButton?.() === add) {
            add.focus({ preventScroll: true });
            add.click();
          }
        }, 0);
        return true;
      },
    });
  }

  // The page's search key (`PAGE_SEARCH_KEY`) runs this on the page on screen, and the palette lists it where that page has a search field to go to. From the palette it runs one task later, when the palette has given the focus back, as Settings does.
  if (hasPageSearch()) {
    commands.push({
      id: PAGE_SEARCH,
      title: 'Search this page',
      context: 'Window',
      icon: 'search',
      shortcut: chordGlyphs(PAGE_SEARCH_KEY, platform),
      run: () => {
        setTimeout(focusPageSearch, 0);
        return true;
      },
    });
  }

  if (panel !== undefined) {
    commands.push({
      id: 'host.panel.maximize',
      title: 'Toggle maximized panel',
      context: 'Panel',
      icon: 'external-link',
      run: () => {
        togglePanelMaximized(panel);
        return true;
      },
    });
    commands.push({
      id: 'host.panel.toggle',
      title: 'Toggle panel',
      context: 'Panel',
      icon: 'panel-bottom',
      run: () => {
        togglePanel(panel);
        return true;
      },
    });
    const title = several?.title();
    if (several !== undefined && title !== undefined) {
      commands.push({
        id: 'host.place.several',
        title,
        context: 'Places',
        icon: 'layers',
        shortcut: several.shortcut(),
        keywords: 'several together multiple combine compare',
        run: () => {
          several.open();
          return true;
        },
      });
    }

    commands.push({
      id: 'host.sidebar.toggle',
      title: 'Toggle sidebar',
      context: 'Sidebar',
      icon: 'panel-left',
      run: () => {
        panel.toggleSidebar();
        return true;
      },
    });
    commands.push({
      id: 'host.sidebar.resetWidth',
      title: 'Reset sidebar width',
      context: 'Sidebar',
      icon: 'panel-left',
      run: () => {
        panel.resetSidebar();
        return true;
      },
    });
  }

  if (panel !== undefined && stacked !== undefined) {
    const { owner, sidebar } = stacked;
    const defaults = paneDefaults(sidebar);
    const panes = () => sidebarPanes(panel.getSnapshot().sidebar, owner, defaults);
    for (const { id } of defaults) {
      const shown = id === MAIN_PANE ? sidebar : sidebar.panes?.find((pane) => pane.id === id);
      if (
        shown !== undefined &&
        (shown.nodes.length > 0 || ('source' in shown && shown.source !== undefined))
      ) {
        commands.push({
          id: `${PANE_COMMAND}focus.${encodeURIComponent(id)}`,
          title: `Focus ${shown.title} pane`,
          context: 'Sidebar',
          icon: 'panel-left',
          run: () => {
            if (panel.getSnapshot().sidebar.collapsed) {
              panel.toggleSidebar();
            }

            panel.setPanes(
              owner,
              defaults,
              Object.fromEntries(
                panes()
                  .filter((pane) => pane.id === id)
                  .map(() => [id, { collapsed: false }]),
              ),
            );
            // The palette gives the focus back when it closes, so the pane takes it one task later.
            setTimeout(focusPane, 0, id);
            return true;
          },
        });
      }
    }

    if (sidebar.views !== undefined) {
      const { onOpen } = sidebar.views;
      commands.push({
        id: `${PANE_COMMAND}views`,
        title: 'Choose sidebar views',
        context: 'Sidebar',
        icon: 'panel-left',
        run: () => {
          if (panel.getSnapshot().sidebar.collapsed) {
            panel.toggleSidebar();
          }

          setTimeout(onOpen, 0);
          return true;
        },
      });
    }
  }

  if (newTerminal !== undefined) {
    commands.push({
      id: 'host.terminal.new',
      title: NEW_TERMINAL,
      context: 'Panel',
      icon: TERMINAL_TOOL.icon,
      run: () => {
        // One task later, as Settings: the palette first gives the keyboard back to where it was, and the new terminal takes it from there.
        setTimeout(newTerminal, 0);
        return true;
      },
    });
  }

  if (panel !== undefined && terminalPanes === true) {
    // Made from what is true now (the palette asks when it opens): a Terminal that shows one terminal has no pane to go to and no sash, and the commands are not listed.
    const layout = panel.selectors.paneLayout(panel.getSnapshot(), TERMINAL_TOOL_ID);
    const several = layout !== null && layout.panes.length > 1;
    // The palette gives the keyboard back to where it was when it closes, so what moves it runs one task later, when the palette is gone (as Settings does).
    const later = (act: () => void): boolean => {
      panel.show({ tool: TERMINAL_TOOL_ID });
      setTimeout(act, 0);
      return true;
    };

    if (several) {
      commands.push(
        {
          id: 'host.terminal.focusNextPane',
          title: 'Terminal: Focus Next Pane',
          context: 'Panel',
          icon: TERMINAL_TOOL.icon,
          run: () =>
            later(() => {
              moveToPane(panel, 'next', TERMINAL_TOOL_ID);
            }),
        },
        {
          id: 'host.terminal.focusPreviousPane',
          title: 'Terminal: Focus Previous Pane',
          context: 'Panel',
          icon: TERMINAL_TOOL.icon,
          run: () =>
            later(() => {
              moveToPane(panel, 'previous', TERMINAL_TOOL_ID);
            }),
        },
        {
          id: 'host.terminal.resizePane',
          title: 'Terminal: Resize Pane…',
          context: 'Panel',
          icon: TERMINAL_TOOL.icon,
          run: () =>
            later(() => {
              focusSashOfActivePane(panel, TERMINAL_TOOL_ID);
            }),
        },
        {
          id: 'host.terminal.equalisePanes',
          title: 'Terminal: Equalise Panes',
          context: 'Panel',
          icon: TERMINAL_TOOL.icon,
          run: () =>
            later(() => {
              equaliseTool(panel, TERMINAL_TOOL_ID);
            }),
        },
      );
    }
  }

  if (terminalScreenReader !== undefined) {
    commands.push({
      id: 'host.terminal.toggleScreenReader',
      title: SCREEN_READER_COMMAND,
      context: 'Panel',
      icon: TERMINAL_TOOL.icon,
      // The palette is a modal dialog while this runs: the rest of the window, its live region with it, is outside the accessibility tree until the palette is gone, and a change in a region that is not there is not heard.
      // One task later the palette is gone, so what the choice came to is said then, once.
      run: () => {
        const on = terminalScreenReader.toggle();
        setTimeout(() => {
          terminalScreenReader.say(screenReaderSaid(on));
        }, 0);
        return true;
      },
    });
  }

  if (terminalAccessibleView !== undefined) {
    commands.push({
      id: 'host.terminal.accessibleView',
      title: ACCESSIBLE_VIEW_COMMAND,
      context: 'Panel',
      icon: TERMINAL_TOOL.icon,
      shortcut: chordGlyphs(ACCESSIBLE_VIEW_CHORD, platform),
      // The palette gives the keyboard back to where it was when it closes, so the view that takes the keyboard opens one task later, when the palette is gone (as Settings and the pane commands do).
      run: () => {
        setTimeout(terminalAccessibleView, 0);
        return true;
      },
    });
  }

  if (updates !== undefined) {
    // The dialog opens one task later, when the palette is gone and the focus is back where the person was.
    const ask = (intent: Intent) => (): boolean => {
      setTimeout(updates.request, 0, intent);
      return true;
    };

    commands.push({
      id: 'host.updates.check',
      title: 'Check for updates',
      context: 'Window',
      icon: 'download',
      run: ask({ check: true }),
    });
    // Only the main window can ask before it restarts.
    const { main, status } = updates.getSnapshot();
    if (main === true && status?.state === 'ready') {
      commands.push({
        id: 'host.updates.restart',
        title: restartLabel(status),
        context: 'Window',
        icon: 'rotate-cw',
        run: ask({ restart: true }),
      });
    }
  }

  if (openSettings !== undefined) {
    commands.push({
      id: 'host.settings.open',
      title: 'Settings',
      context: 'Window',
      icon: 'settings',
      // The palette gives the focus back to where it was when it closes, and the sheet gives it back to what had it when it opened: opened now, that would be the palette's input. One task later the palette
      // is gone and the focus is where the person was, so the sheet remembers that.
      run: () => {
        setTimeout(openSettings, 0);
        return true;
      },
    });
    if (bindings !== undefined) {
      commands.push({
        id: 'host.settings.keymap',
        title: 'Keymap',
        context: 'Window',
        icon: 'settings',
        run: () => {
          setTimeout(openSettings, 0, KEYMAP_SETTINGS_TARGET);
          return true;
        },
      });
    }
  }

  if (openReport !== undefined) {
    // As Settings does: the palette gives the focus back when it closes, so the window is asked for one task later.
    for (const [id, title, category] of [
      ['host.report.problem', 'Report a Problem…', 'bug'],
      ['host.report.slowness', 'Report Slowness…', 'slow'],
    ] as const) {
      commands.push({
        id,
        title,
        context: 'Window',
        icon: 'bug',
        run: () => {
          setTimeout(openReport, 0, category);
          return true;
        },
      });
    }
  }

  if (changeTheme !== undefined) {
    commands.push({
      id: 'host.appearance.changeTheme',
      title: CHANGE_THEME,
      context: 'Window',
      icon: 'paintbrush',
      run: changeTheme,
    });
  }

  // The list of Customize layout of each bar that has something to arrange, an item the person hid included: a person who hid every item has none to press, and the keyboard has the menu key only on a control of the bar. The palette gives the focus back to where it was when
  // it closes, so the list opens one task later, when the palette is gone, and remembers that control (as Settings does).
  for (const [id, title, seat] of [
    ['host.statusBar.customize', 'Status bar: Customize layout', bars?.statusBar],
    ['host.topBar.customize', 'Top bar: Customize layout', bars?.topBar],
  ] as const) {
    if (seat?.bar.arrangeable()) {
      commands.push({
        id,
        title,
        context: 'Window',
        icon: 'sliders-horizontal',
        run: () => {
          setTimeout(seat.bar.customize.open, 0);
          return true;
        },
      });
    }
  }

  if (slots !== undefined) {
    commands.push({
      id: 'host.extensions.slots',
      // Made when the palette opens: it says what it will do now.
      title: slots.overlay.on ? HIDE_SLOTS : SHOW_SLOTS,
      context: 'Window',
      icon: 'layers',
      // The palette is a modal dialog while this runs: the window's live region is outside the accessibility tree until the palette is gone, so what the choice came to is said one task later (as the Terminal's screen reader command does).
      run: () => {
        const on = slots.overlay.toggle();
        setTimeout(() => {
          slots.say(slotsAnnouncement(on));
        }, 0);
        return true;
      },
    });
  }

  if (platform === 'mac' && onCloseWindow !== undefined) {
    commands.push({
      id: 'host.window.close',
      title: 'Close window',
      context: 'Window',
      icon: 'close',
      run: () => {
        onCloseWindow();
        return true;
      },
    });
  }

  if (platform !== 'mac' && onQuit !== undefined) {
    commands.push({
      id: 'host.app.quit',
      title: 'Quit',
      context: 'Window',
      icon: 'close',
      // The chord is not the keymap's (`useQuitChord`).
      shortcut: quitsByChord(window) ? 'Ctrl+Q' : undefined,
      run: () => {
        onQuit();
        return true;
      },
    });
  }

  // The host's own pages. Home, Plugins and Data sources (`WINDOW_PAGES`, the top row's buttons too) show the page's own tab where it is open and else open one of their own (`openHostPage`, `'new'`): they never replace another page's tab.
  // A page the window does not offer (`HostPageDefinition.unavailable`) is left out.
  for (const page of allHostPages().filter(
    (candidate) => candidate.empty !== true && candidate.unavailable?.() === undefined,
  )) {
    commands.push({
      id: `host.${page.id}`,
      title: page.title,
      context: 'Window',
      icon: page.icon,
      keywords: page.keywords,
      run: () => {
        const opened = openHostPage(
          tabs,
          page,
          'command',
          WINDOW_PAGES.includes(page.id) ? 'new' : undefined,
        );
        return opened.status === 'refused' ? { ok: false, reason: opened.message } : true;
      },
    });
  }

  // A page with several layouts has one command for each that is not on, while the choice can be kept. It takes effect when the page is drawn, open now or not.
  for (const page of PAGES_WITH_LAYOUTS) {
    const kept = pageLayouts?.snapshot(page.page);
    for (const layout of kept?.writable === true ? page.layouts : []) {
      if (layout.id !== layoutOn(page, kept?.layout)) {
        commands.push({
          id: `host.layout.${page.page}.${layout.id}`,
          title: `${page.title}: show as ${layout.label}`,
          context: 'Layout',
          icon: layout.icon,
          run: () => {
            pageLayouts?.write(page.page, layout.id);
            return true;
          },
        });
      }
    }
  }

  // What each command says of its chord is the keymap's: the default's and what a person chose. A command with none says none.
  return commands.map((command) => {
    if (command.shortcut !== undefined) {
      return command;
    }

    const shortcut = shortcutText(
      keymap,
      command.id,
      platform,
      native,
      command.id === 'host.window.close',
    );
    return shortcut === undefined ? command : { ...command, shortcut };
  });
}

/** Extension views can be switched to, but never offered as destinations. */
function paletteRoute(route: TabRoute | undefined): Route | undefined {
  return route === undefined || route.kind === 'extension-view' ? undefined : route;
}

/** The command a connection's row runs: the plugin and the connection's key are its argument. */
const GO_CONNECTION = 'host.connection.go';
/** The command of the second row of a connection that runs: the question the plugin's page and the picker ask too, and the stop when the person says yes. */
const DISCONNECT_CONNECTION = 'host.connection.disconnect';

/** The command that edits the card of a connection, or opens the app that keeps it. */
const EDIT_CARD = 'host.connection.card';
/** How much of a name the title of a command says, and of its end. */
const NAME_AT = 32;
const NAME_END = 12;

const ACTION_UNAVAILABLE: PaletteCommandOutcome = Object.freeze({
  ok: false,
  reason: 'This action is no longer available for the current target.',
});
const ACTION_BUSY: PaletteCommandOutcome = Object.freeze({
  ok: false,
  reason: 'Another action is already running in this window.',
});

/**
 * A row for each connection of each plugin that is ready (HM1): found by its NAME, saying the plugin and the state it is in, and by the words "connection" and "switch". Choosing one runs `host.connection.go`: the tab on screen goes to it when
 * the tab is the plugin's, else a tab opens at the plugin's first page in it, and a connection that is not connected is started first, with the palette saying why when it cannot be. A palette narrowed to one connection lists none: they are
 * what that chip chose from. A connection that runs, failed or not (`canDisconnect`), has a second row, which disconnects it: that one is listed for the connection a palette is narrowed to as well.
 */
function connectionsOf(
  { plugins, connections, verbs }: HostPaletteDeps,
  scope: PaletteScope,
): PaletteCandidate[] {
  if (connections === undefined) {
    return [];
  }

  const narrowed = scope.scope;
  const rail = new Map(railOf(plugins.getSnapshot()).map((entry) => [entry.id, entry]));
  return connections.store
    .getSnapshot()
    .connections.flatMap((connection, order): PaletteCandidate[] => {
      const entry = rail.get(connection.plugin);
      if (
        entry === undefined ||
        (scope.plugin !== null && scope.plugin !== connection.plugin) ||
        (narrowed !== null && narrowed.id !== connection.key)
      ) {
        return [];
      }

      const label = labelOf(connection);
      const arg = { plugin: connection.plugin, connection: connection.key };
      const rows: PaletteCandidate[] = [
        {
          id: `${connection.plugin}:${connection.key}`,
          kind: 'command',
          noun: 'Connection',
          title: label,
          context: placesOf([entry.label, faceOf(connection).word]),
          icon: 'server',
          subject: { identity: connectionIdentity(connection) },
          tone: 'neutral',
          keywords: wordsOf([entry.label, 'connection', 'switch connection', 'go to connection']),
          command: { id: GO_CONNECTION, arg },
          order,
        },
      ];
      if (verbs !== undefined && canDisconnect(connection)) {
        const [go] = rows;
        rows.push({
          ...go,
          id: `disconnect:${connection.plugin}:${connection.key}`,
          title: disconnectLabel(label),
          icon: 'unplug',
          subject: undefined,
          // Found by the whole name, whatever the title cuts of it.
          keywords: wordsOf([entry.label, 'connection', 'disconnect', label]),
          command: { id: DISCONNECT_CONNECTION, arg },
        });
      }

      const where = connections.cards?.where(connection.plugin);
      if (where !== undefined) {
        const [go] = rows;
        const name = clipText(label, NAME_AT, NAME_END);
        rows.push({
          ...go,
          id: `card:${connection.plugin}:${connection.key}`,
          title: where === 'here' ? `Edit details of ${name}` : `Edit ${name} in ${entry.label}`,
          icon: 'pencil',
          subject: undefined,
          keywords: wordsOf(['edit details', label]),
          command: { id: EDIT_CARD, arg },
        });
      }

      // What a palette is narrowed to is not listed to be gone to.
      return narrowed === null ? rows : rows.slice(1);
    });
}

/**
 * The host's palette: the announcer and the store the shell draws, with the host's sources registered in the store and the tab model, the plugins and the commands behind its seam. The window
 * calls `attach` once it is on screen.
 */
export function createHostPalette(deps: HostPaletteDeps): HostPalette {
  const {
    tabs,
    plugins,
    contributions,
    nodes,
    frames,
    names,
    platform,
    themePreview,
    actions,
    bindings,
  } = deps;
  /**
   * What the model is told of a place when it lists Recent: the plugin's description, which says a connection by its name or not at all (`contributions.describe`). A route that carries no key has no scope, but its page's lane
   * still says which connection it is read in, as Go to and Tabs say it: Recent says it too, in a scope that has no key to give.
   */
  const described = (route: Route): Description | undefined => {
    const description = contributions.describe(route);
    const named =
      description === undefined || connectionOf(route) !== undefined
        ? undefined
        : connectionNameOf(frames, names, route);
    return description === undefined || named === undefined
      ? description
      : { ...description, scope: { id: '', label: named } };
  };

  const announcer = createAnnouncer();
  let lastThemes: readonly ThemeCatalogTheme[] | undefined;
  let themeChoices: readonly PaletteCandidate[] = [];
  const changeTheme =
    themePreview &&
    (() =>
      store.open({
        picker: {
          title: CHANGE_THEME,
          placeholder: 'Search themes',
          initial: themePreview.committed(),
          choices: () => {
            const themes = themePreview.catalog.getSnapshot();
            if (lastThemes !== themes) {
              lastThemes = themes;
              themeChoices = themes.map(({ id, name, family, scheme, contrast, ownerKind }) => ({
                id,
                kind: 'command',
                noun: 'Theme',
                icon: 'paintbrush',
                title:
                  family === undefined || name === family.name || name.startsWith(`${family.name} `)
                    ? name
                    : `${family.name}: ${name}`,
                context: `${family === undefined ? 'Built in' : ownerKind === 'user' ? 'Yours' : 'Installed'} · ${contrast === 'high' ? `High contrast ${scheme}` : scheme === 'dark' ? 'Dark' : 'Light'}`,
                command: { id: APPLY_THEME, arg: id },
              }));
            }

            return themeChoices;
          },
        },
      }));
  let bars: ChromeBindings | undefined;
  let stacked: Stacked | undefined;
  let actionLaunchPending = false;
  let lastActionReceipt = 0;
  const actionReceipts = new WeakMap<ActionItemV1, number>();
  // The command is looked up again, and checked against what is true now, immediately before it runs: the palette may have listed it a moment ago, and the host answers for the rest. The app menu runs its items through it too.
  const run = (
    command: PaletteCommandRef,
  ): PaletteCommandOutcome | Promise<PaletteCommandOutcome> => {
    // The app menu's Search opens the palette, as its chord does. The palette never lists it: it is open when a person could choose it.
    if (command.id === 'host.search') {
      store.open(opening());
      return true;
    }

    if (command.id === APPLY_THEME) {
      if (
        themePreview === undefined ||
        store.getSnapshot().picker === undefined ||
        typeof command.arg !== 'string'
      ) {
        return false;
      }

      return themePreview
        .commit(command.arg)
        .then((applied): PaletteCommandOutcome =>
          applied ? true : { ok: false, reason: 'Could not save this theme.' },
        );
    }

    const found = commandsOf(deps, changeTheme, bars, stacked).find(
      (candidate) => candidate.id === command.id,
    );
    if (found !== undefined) {
      return found.unavailable === undefined
        ? found.run()
        : { ok: false, reason: found.unavailable };
    }

    if (command.id === EDIT_CARD) {
      const { plugin, connection } =
        typeof command.arg === 'object' && command.arg !== null
          ? (command.arg as Readonly<Record<string, unknown>>)
          : {};
      const where = typeof plugin === 'string' ? deps.connections?.cards?.where(plugin) : undefined;
      if (typeof plugin !== 'string' || typeof connection !== 'string' || where === undefined) {
        return { ok: false, reason: 'This command is not available.' };
      }

      if (where === 'here') {
        deps.connections?.cards?.edit(plugin, connection);
        return true;
      }

      const home = contributions.home?.(plugin);
      const opened =
        home === undefined
          ? undefined
          : tabs.open({ route: home }, { how: 'smart', source: 'command' });
      return opened !== undefined && opened.status !== 'refused'
        ? true
        : { ok: false, reason: opened?.message ?? 'This command is not available.' };
    }

    if (command.id === DISCONNECT_CONNECTION) {
      const given =
        typeof command.arg === 'object' && command.arg !== null
          ? (command.arg as Readonly<Record<string, unknown>>)
          : undefined;
      const { plugin, connection } = given ?? {};
      if (
        deps.verbs === undefined ||
        typeof plugin !== 'string' ||
        typeof connection !== 'string'
      ) {
        return { ok: false, reason: 'This command is not available.' };
      }

      // The question is the window's and stands on its own: the palette closes under it.
      void deps.verbs.disconnect(plugin, connection);
      return true;
    }

    // A connection's row: the host starts the connection when it is not connected and goes to it, and the palette says why when it could not (the row is inert while it runs; a failure leaves the palette open for another choice).
    if (command.id === GO_CONNECTION) {
      // The argument is the row's own: `{ plugin, connection }`, copied and frozen by the model, and read here as data again because the plugin that was listed may have left.
      const given: Readonly<Record<string, unknown>> | undefined =
        typeof command.arg === 'object' && command.arg !== null && !Array.isArray(command.arg)
          ? (command.arg as Readonly<Record<string, unknown>>)
          : undefined;
      const target = given?.plugin;
      const connection = given?.connection;
      if (
        deps.connections === undefined ||
        typeof target !== 'string' ||
        typeof connection !== 'string'
      ) {
        return { ok: false, reason: 'This command is not available.' };
      }

      return deps.connections.actions
        .goOrSwitch(target, connection)
        .then((result): PaletteCommandOutcome =>
          result.ok
            ? true
            : result.cancelled === true || result.told === true
              ? { keepOpen: true }
              : { ok: false, reason: result.reason },
        );
    }

    if (command.id === ACCEPT_PALETTE_ACTION) {
      const { arg } = command;
      const state = store.getSnapshot();
      if (
        actions === undefined ||
        bindings === undefined ||
        !state.open ||
        !state.frameCurrent ||
        state.picker !== undefined ||
        !Array.isArray(arg) ||
        arg.length !== 2 ||
        typeof arg[0] !== 'string' ||
        typeof arg[1] !== 'number'
      ) {
        return ACTION_UNAVAILABLE;
      }

      const [plugin, ...chips] = state.chips;
      const item = findPaletteAction(
        actions.active(),
        { plugin: plugin?.plugin ?? null, chips, scope: chips[0] ?? null, kind: state.kind },
        arg[0],
      );
      const suggestion = item?.descriptor.keybinding;
      if (
        item === undefined ||
        suggestion === undefined ||
        suggestion === '' ||
        actionReceipts.get(item) !== arg[1] ||
        !actions.current(item)
      ) {
        return ACTION_UNAVAILABLE;
      }

      // An accepted chord is one click, and the palette stays open: the row then shows the chord it runs with.
      return bindings
        .setAction(actionChordKey(item), suggestion, undefined)
        .then((problem): PaletteCommandOutcome =>
          problem === undefined
            ? { keepOpen: true }
            : { ok: false, reason: KEYMAP_PROBLEMS[problem] },
        );
    }

    if (command.id === RUN_PALETTE_ACTION || command.id === PREVIEW_PALETTE_ACTION) {
      const preview = command.id === PREVIEW_PALETTE_ACTION;
      const { arg } = command;
      const state = store.getSnapshot();
      if (
        actions === undefined ||
        !state.open ||
        !state.frameCurrent ||
        state.picker !== undefined ||
        !Array.isArray(arg) ||
        arg.length !== 2 ||
        typeof arg[0] !== 'string' ||
        typeof arg[1] !== 'number'
      ) {
        return ACTION_UNAVAILABLE;
      }

      const [plugin, ...chips] = state.chips;
      const item = findPaletteAction(
        actions.active(),
        { plugin: plugin?.plugin ?? null, chips, scope: chips[0] ?? null, kind: state.kind },
        arg[0],
      );
      if (item === undefined || actionReceipts.get(item) !== arg[1] || !actions.current(item)) {
        return ACTION_UNAVAILABLE;
      }

      if (item.disabledReason !== undefined) {
        return { ok: false, reason: item.disabledReason };
      }

      const runner = actions.runner;
      // An open question is what the pick is for: the palette closes on it.
      if (runner.front()) {
        return true;
      }

      if (actionLaunchPending || runner.busy()) {
        return ACTION_BUSY;
      }

      // The palette returns focus when it closes. Let it close before the runner can open a parameter sheet.
      actionLaunchPending = true;
      setTimeout(() => {
        actionLaunchPending = false;
        // The receipt fences the pick; the exact catalog item and foreground visit fence the draft.
        triggerAction(runner, item, {
          current: actions.pin(),
          follow: followActive(actions, item),
          watch: (changed) => actions.subscribe(changed),
          preview,
        });
      }, 0);
      return true;
    }

    // A command a plugin's row names, by the id the plugin and the command make together: the plugin may have left since the row was listed.
    const plugin = commandOf(plugins.getSnapshot(), command.id);
    if (plugin === undefined) {
      return { ok: false, reason: 'This command is not available.' };
    }

    return runCommand(plugin, command.arg, deps.panelHosts?.(plugin.plugin), (error) => {
      console.error(`[palette] ${plugin.plugin}:${plugin.local} failed`, error);
    });
  };

  const store = createPaletteStore({
    // What the tab model made of the open (the route with the connection the tab was given) is what is remembered, whichever tab it opened, so a place is remembered as it was reached and not as its row named it.
    open: (destination, options) => {
      const result = tabs.open(destination, options);
      const route =
        result.status === 'done'
          ? paletteRoute(tabs.getSnapshot().tabs[result.id]?.location.route)
          : undefined;
      if (route !== undefined) {
        store.record({ route, kind: 'page' });
      }

      return result;
    },
    // A row that is a resource of the observed index and one that holds a pasted identifier are opened by their own openers: the text of an identifier row's reference says which.
    openDeferred:
      deps.resources === undefined && deps.identifiers === undefined
        ? undefined
        : async (ref, options, signal) =>
            (ref.startsWith(IDENTIFIER_REF) ? deps.identifiers : deps.resources)?.open(
              ref,
              options,
              signal,
            ),
    recordOpens: false,
    activate: tabs.activate,
    availability: contributions.availability,
    describe: described,
    placeOf: (route) => placeOf(plugins, route),
    isElsewhere: (opens, scope) => isElsewhere(deps, opens, scope),
    announce: announcer.announce,
    platform,
    windows: tabs.windows !== undefined,
    run,
  });

  const report =
    deps.report ??
    ((problem: PaletteProblem): void => {
      console.warn(`[palette] ${problem.provider}: ${problem.message}`);
    });

  // What a plugin's sidebar did wrong that the pages source left out (a keyword that is not valid): said to the plugin's author once for each sentence, and at most `MAX_SAID` for one load of the plugin, because the
  // source is asked on every keystroke and a hook that is wrong in a new way on every render is not to be said a thousand times. The plugin's entry in the store is the key: a plugin that is loaded again is told again.
  const told = new WeakMap<PluginEntry, Set<string>>();
  const tell: Tell = (entry, message) => {
    const said = told.get(entry) ?? new Set<string>();
    told.set(entry, said);
    if (said.size < MAX_SAID && !said.has(message)) {
      said.add(message);
      report({ provider: `${entry.id}:sidebar`, message });
    }
  };

  // A receipt names one live item, not the window-wide snapshot. Unrelated loads do not rewrite a pressed row.
  let actionRows:
    | {
        revision: number;
        readonly items: readonly ActionItemV1[];
        readonly bindings: readonly AcceptedAction[] | undefined;
        readonly shortcuts: ReadonlyMap<ActionItemV1, string> | undefined;
        readonly scope: PaletteScope;
        readonly rows: readonly PaletteCandidate[];
      }
    | undefined;
  const sources: readonly PaletteSource[] = [
    {
      id: 'host:pages',
      ...OWN,
      title: 'Pages',
      section: 'goto',
      match: (_query, scope) => pagesOf(deps, scope, tell),
    },
    {
      id: 'host:tabs',
      ...OWN,
      title: 'Tabs',
      section: 'tabs',
      match: (_query, scope) => tabsOf(deps, scope.plugin),
    },
    {
      id: 'host:connections',
      ...OWN,
      title: 'Connections',
      section: 'goto',
      match: (_query, scope) => connectionsOf(deps, scope),
    },
    {
      id: 'host:commands',
      ...OWN,
      title: 'Commands',
      section: 'commands',
      match: (_query, scope) => {
        const rows = commandsOf(deps, changeTheme, bars, stacked).map<PaletteCandidate>(
          ({ id, title, context, icon, shortcut, unavailable, keywords }) => ({
            id,
            kind: 'command',
            title,
            context,
            icon,
            shortcut,
            unavailable,
            keywords:
              keywords === undefined ? title.toLowerCase() : `${title.toLowerCase()} ${keywords}`,
            command: { id },
          }),
        );
        if (actions === undefined) {
          return rows;
        }

        const revision = actions.snapshot();
        const previous = actionRows;
        const items = previous?.revision === revision ? previous.items : actions.active();
        const accepted = bindings?.getSnapshot().actions;
        const bindingsChanged = previous?.items !== items || previous?.bindings !== accepted;
        let currentRows: readonly PaletteCandidate[];
        if (
          previous === undefined ||
          bindingsChanged ||
          previous.scope.kind !== scope.kind ||
          previous.scope.plugin !== scope.plugin ||
          previous.scope.chips.length !== scope.chips.length ||
          scope.chips.some(
            (chip, index) =>
              chip.kind !== previous.scope.chips[index]?.kind ||
              chip.id !== previous.scope.chips[index]?.id,
          )
        ) {
          for (const item of items) {
            if (!actionReceipts.has(item)) {
              actionReceipts.set(item, ++lastActionReceipt);
            }
          }

          let shortcuts = previous?.shortcuts;
          if (bindingsChanged) {
            const held =
              accepted === undefined ? undefined : projectChords(items, accepted, platform);
            shortcuts = held?.length
              ? new Map(
                  held.map(({ item, chord }) => [item, chordGlyphs(chord, platform)] as const),
                )
              : undefined;
          }

          // A suggestion that the person has not accepted and that they could accept now is offered with Accept; it does nothing before that.
          const suggestions = new Map<ActionItemV1, string>();
          for (const item of bindings === undefined ? [] : items) {
            const suggested = item.descriptor.keybinding;
            if (
              suggested !== undefined &&
              suggested !== '' &&
              shortcuts?.has(item) !== true &&
              accepted?.some(
                (one) =>
                  actionChordKey(item).action === one.action &&
                  actionChordKey(item).pluginID === one.pluginID,
              ) !== true &&
              bindings?.validateAction(actionChordKey(item), suggested) === undefined
            ) {
              suggestions.set(item, suggested);
            }
          }

          currentRows = projectPalette(items, scope, actionReceipts, shortcuts, suggestions);
          actionRows = { revision, items, bindings: accepted, shortcuts, scope, rows: currentRows };
        } else {
          previous.revision = revision;
          currentRows = previous.rows;
        }

        for (const row of currentRows) {
          rows.push(row);
        }

        return rows;
      },
    },
    ...(deps.resources === undefined
      ? []
      : [
          observedResourceSource(
            deps.resources.transport,
            deps.resources.context,
            names?.named.bind(names),
          ),
        ]),
    ...(deps.identifiers === undefined
      ? []
      : [
          {
            ...OWN,
            ...graphIdentifierSource({
              ...deps.identifiers,
              connections: () => deps.connections?.store.getSnapshot().connections ?? [],
              connectionName: names?.named.bind(names),
            }),
          },
        ]),
  ];
  for (const source of sources) {
    const registration = store.registerProvider(source);
    if (!registration.ok) {
      throw new Error(
        `The palette refused the host's own source ${source.id}: ${registration.reason}`,
      );
    }
  }

  // The plugins' providers. What is registered is the contribution each plugin's providers were made of, so a plugin whose contribution is the same object as before is left alone, one that was replaced has its
  // providers made again, and one that is not ready (or is gone) has none. `attached` counts the windows that keep the palette current: the providers stay until the last one is undone, and none are registered before the first.
  // The model keeps sections that match equally in the order their providers were registered in, and what Enter opens is the first row: so the plugins are registered in the order of the rail (`inRailOrder`, R2), which is
  // the same on every run, and never in the order they happened to finish loading (a race between two plugins decided what a plain Enter opened, from one run to the next).
  const registered = new Map<string, ContributionV1>();
  const refused = new WeakSet<ContributionV1>();
  let attached = 0;

  const withdraw = (plugin: string): void => {
    // The host's own sources are registered under this id too, and no plugin's leaving may take them.
    if (registered.delete(plugin) && plugin !== OWN.plugin && !store.removePlugin(plugin)) {
      store.invalidate();
    }
  };

  const syncProviders = (): void => {
    if (attached === 0) {
      return;
    }

    const entries = plugins.getSnapshot();
    const rail = railOf(entries);
    const wanted: Ready[] = [];
    for (const entry of inRailOrder(entries)) {
      if (entry.phase !== 'ready' || entry.contribution.palette === undefined) {
        continue;
      }

      if (entry.id === OWN.plugin) {
        // A plugin called host would have its providers asked whatever the palette is narrowed to, and `removePlugin` would take the host's own sources with it.
        if (!refused.has(entry.contribution)) {
          refused.add(entry.contribution);
          for (const local of Object.keys(entry.contribution.palette.providers ?? {})) {
            report({
              provider: `${entry.id}:${local}`,
              message:
                'the plugin\'s id is "host", which names the palette\'s own sources: its providers are not registered',
            });
          }
        }

        continue;
      }

      wanted.push(entry);
    }

    // A plugin that is gone, or no longer brings providers, leaves: the others keep their place.
    const live = new Set(wanted.map((entry) => entry.id));
    for (const plugin of [...registered.keys()]) {
      if (!live.has(plugin)) {
        withdraw(plugin);
      }
    }

    // From the first plugin whose registration is not the one the rail's order puts there, the plugins are registered again in that order. A plugin that arrives behind the others (the usual case) is the only one
    // registered; one that arrives ahead of others has them registered again after it, and their sections are asked once more.
    const order = [...registered.keys()];
    let kept = 0;
    for (const entry of wanted) {
      if (order[kept] !== entry.id || registered.get(entry.id) !== entry.contribution) {
        break;
      }

      kept += 1;
    }

    for (const plugin of order.slice(kept)) {
      withdraw(plugin);
    }

    for (const entry of wanted.slice(kept)) {
      const marked = rail.find((candidate) => candidate.id === entry.id);
      const icon = marked?.icon;
      const tell = (provider: string, message: string): void => {
        report({ provider, message });
      };

      for (const source of providersOf(entry, { icon, brand: marked?.brand, report: tell })) {
        const registration = store.registerProvider(source);
        if (!registration.ok) {
          report({ provider: source.id, message: registration.reason });
        }
      }

      registered.set(entry.id, entry.contribution);
    }
  };

  /** The route on screen, and the chips that narrow the search to the tab's own plugin and scope when that plugin is ready (ch16 S69). */
  const opening = (): OpenPalette => {
    const tab = activePageIn(tabs)?.tab;
    const entries = plugins.getSnapshot();
    // An empty tab, and a connection whose last page was closed, are a place as a page is.
    const vacant = tab === undefined ? tabs.getSnapshot().left : tab.location.route;
    const place =
      tab === undefined || newTabPlace(vacant) !== undefined
        ? vacant && (areaConnectionOf(entries, vacant) ?? newTabPlace(vacant))
        : undefined;
    if (tab === undefined && place === undefined) {
      return { current: undefined, scope: [] };
    }

    const current = tab && paletteRoute(tab.location.route);
    const owner = place === undefined ? tab?.location.route.plugin : place.plugin;
    const entry = entries.find((candidate) => candidate.id === owner);
    if (entry?.phase !== 'ready') {
      return { current, scope: [] };
    }

    const marked = railOf(entries).find((candidate) => candidate.id === entry.id);
    const pluginIcon = marked?.icon;
    const at = place && 'key' in place ? place.key : undefined;
    const scope =
      place === undefined
        ? tab?.face.scope
        : at === undefined
          ? undefined
          : { id: at, label: names?.named(entry.id, at) ?? names?.get(entry.id, at) ?? '' };
    // The chips say the connection by its name; its key stays the chip's id, which is what a plugin's provider is asked with. With no name known the palette is narrowed to the plugin alone: a chip would have to say the key.
    const named =
      connectionNameOf(frames, names, current) ??
      (scope === undefined || scope.label === '' ? undefined : scope.label);
    const chips = seedChips({
      plugin: entry.id,
      pluginName: entry.contribution.plugin.name,
      pluginIcon,
      pluginBrand: marked?.brand,
      scope: scope === undefined ? undefined : { id: scope.id, label: named ?? scope.label },
      scopeIdentity:
        scope === undefined || named === undefined
          ? undefined
          : connectionIdentity({ plugin: entry.id, key: scope.id, name: named }),
    });
    return { current, scope: named === undefined ? chips.slice(0, 1) : chips };
  };

  const attach = (): (() => void) => {
    const remember = (route: Route | undefined): void => {
      if (route !== undefined) {
        store.record({ route, kind: 'page' });
      }
    };

    const refresh = (moved?: { readonly route: Route | undefined }): void => {
      if (store.getSnapshot().open) {
        store.refresh(moved);
      }
    };

    attached += 1;
    syncProviders();
    let shown = paletteRoute(activePageIn(tabs)?.location.route);
    let inventory = plugins.getSnapshot();
    const connections = deps.connections?.store;
    let roster = connections?.getSnapshot().connections ?? [];
    remember(shown);
    const stops = [
      // Invalidate context-dependent evidence before tab or connection listeners publish their new state.
      ...(deps.resources === undefined
        ? []
        : [refreshObservedResources(store, deps.resources.context, deps.resources.transport)]),
      tabs.subscribe(() => {
        const route = paletteRoute(activePageIn(tabs)?.location.route);
        const moved = route !== shown;
        if (moved) {
          shown = route;
          refresh({ route });
          remember(route);
        } else {
          refresh();
        }
      }),
      // A place the plugins could not describe when it was remembered (a window restored before they had loaded) is remembered again once they do.
      plugins.subscribe(() => {
        const previous = inventory;
        inventory = plugins.getSnapshot();
        // Host-owned results can belong to plugins with no palette provider of their own.
        if (
          store.getSnapshot().open &&
          previous.some(
            (entry) =>
              entry.phase === 'ready' &&
              !registered.has(entry.id) &&
              !inventory.some(
                (next) =>
                  next.id === entry.id &&
                  next.phase === 'ready' &&
                  next.contribution === entry.contribution,
              ),
          )
        ) {
          store.invalidate();
        }

        syncProviders();
        remember(paletteRoute(activePageIn(tabs)?.location.route));
        refresh();
      }),
      nodes.subscribe(refresh),
      ...(actions === undefined ? [] : [actions.subscribe(refresh)]),
      ...(bindings === undefined ? [] : [bindings.subscribe(refresh)]),
      ...(deps.panel === undefined || deps.filterButton === undefined
        ? []
        : [
            deps.panel.subscribeTo(
              (state) => state.maximized,
              () => {
                refresh();
              },
            ),
          ]),
      // A connection that connects, fails or appears while the palette is open changes its rows: the state each says.
      ...(connections === undefined
        ? []
        : [
            connections.subscribe(() => {
              const previous = roster;
              roster = connections.getSnapshot().connections;
              if (store.getSnapshot().open && lostConnection(previous, roster)) {
                store.invalidate();
              } else {
                refresh();
              }
            }),
          ]),
      ...(frames === undefined ? [] : [frames.subscribe(refresh)]),
      ...(themePreview === undefined
        ? []
        : [
            themePreview.catalog.subscribe(() => {
              if (store.getSnapshot().picker !== undefined) {
                store.refresh();
              }
            }),
            store.subscribeTo(({ picker, frameCurrent, rows, activeIndex }) => {
              if (picker === undefined || !frameCurrent) {
                return undefined;
              }

              const action = rows[activeIndex]?.action;
              return action?.type === 'run' &&
                action.command.id === APPLY_THEME &&
                typeof action.command.arg === 'string'
                ? action.command.arg
                : undefined;
            }, themePreview.preview),
          ]),
    ];
    return () => {
      // Close before dropping the preview listener so an unmounted palette cannot keep painting.
      store.close();
      for (const stop of stops) {
        stop();
      }

      attached -= 1;
      if (attached === 0) {
        for (const plugin of [...registered.keys()]) {
          withdraw(plugin);
        }
      }
    };
  };

  // The top row's buttons of the host's pages run these commands through `run`, as the palette's rows do: one path. A page the window does not offer has no button.
  const windowCommands = WINDOW_PAGES.flatMap((id) => {
    const page = allHostPages().find(
      (candidate) => candidate.id === id && candidate.unavailable?.() === undefined,
    );
    return page === undefined
      ? []
      : [
          {
            id: `host.${id}`,
            title: page.title,
            icon: page.icon,
            needs:
              id === DATA_SOURCES_PAGE
                ? deps.sourceNeeds
                : id === HOME_PAGE_ID
                  ? deps.homeNeeds
                  : undefined,
          },
        ];
  });
  return {
    store,
    announcer,
    opening,
    attach,
    run,
    windowCommands: {
      items: windowCommands,
      run: (id) => {
        const outcome = run({ id });
        if (typeof outcome === 'object' && 'reason' in outcome && outcome.reason !== undefined) {
          announcer.announce(outcome.reason);
        }
      },
    },
    // What Keyboard settings lists: every command but the page search, whose key is fixed (`isPageSearchKey`).
    commands: () =>
      commandsOf(deps, changeTheme, bars, undefined)
        .filter(({ id }) => id !== PAGE_SEARCH)
        .map(({ id, title }) => ({ id, title })),
    seat: (next) => {
      bars = next;
    },
    showPanes: (owner, sidebar) => {
      stacked =
        owner === undefined ||
        sidebar?.panes === undefined ||
        (sidebar.panes.length === 0 && sidebar.views === undefined)
          ? undefined
          : { owner, sidebar };
    },
  };
}
