// The tab and open model of the shell: its data, and the seam it calls through. Plain data only: no React, no DOM, nothing a plugin owns.
// A tab is a route plus restorable state, never DOM (ch16 S16): the shell stores the record and a plugin draws the page from it.
// Every rule cites the design chapter.

/** Plain JSON: what a route, a reveal request and a page's saved state may hold. */
export type Json =
  | string
  | number
  | boolean
  | null
  | readonly Json[]
  | { readonly [key: string]: Json };

/** The members of a route a plugin owns. The shell never reads them: it compares them (canonical order, empty members left out). */
export type Params = Readonly<Record<string, Json>>;

/**
 * Where a tab is, in terms no plugin owns: a plugin, one of the pages (contributions) it offers, and that page's parameters. This
 * object, in canonical form, is what identifies a tab; nothing else of the host knows what a parameter means.
 */
export type Route = {
  readonly kind?: undefined;
  readonly plugin: string;
  readonly contribution: string;
  readonly params: Params;
};

/** A route as a caller writes it: `params` may be left out, and a member that is `undefined` is left out. */
export type RouteInput = {
  readonly kind?: undefined;
  readonly plugin: string;
  readonly contribution: string;
  readonly params?: Readonly<Record<string, Json | undefined>> | undefined;
};

/** Host-only address of a Body in an owner's sidebar. All IDs are locators, not proof of admission or authority. */
export type ExtensionViewRoute = {
  readonly kind: 'extension-view';
  readonly plugin: string;
  readonly point: string;
  readonly offer: string;
  readonly connection?: string | undefined;
  /** What the view keeps in its tab's address (`useViewParams`): what a plugin wrote, to be trusted by no one. In the order of the names; absent when there are none. Never a part of which place the location is (`sameView`). */
  readonly params?: Readonly<Record<string, string>> | undefined;
};

export type TabRoute = Route | ExtensionViewRoute;

/** Somewhere to go (ch16 S63): a route, and what the page is asked to show once it draws it (never part of the route, the key or the history). */
export type Destination = { readonly route: RouteInput; readonly reveal?: Json | undefined };

/** Plugin-facing destinations remain ordinary pages. A mounted Body cannot receive a reveal payload. */
export type TabDestination =
  | Destination
  | { readonly route: RouteInput | ExtensionViewRoute; readonly reveal?: never };

export type TabId = string;

/** Which pages a tab may go to: those of one connection, of one app outside every connection, or of the window itself (`area.ts`). Text to compare, never to read or draw. */
export type AreaKey = string;

/** The context a page is read in (a connection, an account): the model compares ids and shows the label, at most 24 characters (ch16 S10). */
export type Scope = { readonly id: string; readonly label: string };

/** One step of the status bar's path (ch16 S61); `route` is the place a parent crumb navigates to. */
export type Crumb = { readonly label: string; readonly route?: Route | undefined };

/** A crumb as a plugin describes it: its label alone, or the label with the route it opens. */
export type CrumbInput =
  | string
  | { readonly label: string; readonly route?: RouteInput | undefined };

/** What stands for a connection (`connectionIdentity`): its key in the window's visual store and its name. */
export type ContextIdentity = { readonly visual: string; readonly name: string };

/**
 * What a tab or a session is about, for its glyph (the visual engine's surfaces): the key of the resource itself, whose own visual (a rule, a pack, a user's choice) the glyph draws when there is one; the key of its type, whose
 * default stands in when the resource has none; and a glyph of the kit's registry for when the window's visual store has nothing for either. The keys are the host's text and the model never reads them (`subject.ts`).
 */
export type VisualSubject = {
  /** The connection it is: its tile is drawn, and none of the other members. */
  readonly identity?: ContextIdentity | undefined;
  readonly visual?: string | undefined;
  readonly type?: string | undefined;
  readonly fallback?: string | undefined;
  /** The glyph stays as a mark in the corner of the resource's own picture (the kit's `ResourceGlyph`). */
  readonly marked?: boolean | undefined;
};

/** The hues a plugin's icon is drawn in: the design's brand hues (the token scale has seven). */
export type ContextTone = 'orange' | 'green' | 'blue' | 'purple' | 'pink' | 'red' | 'teal';

/** A reference to a glyph the window draws: a name of the kit's registry and the hue it is drawn in. The model keeps the text and never reads it (`context.ts`). */
export type ContextIcon = {
  readonly glyph: string;
  readonly tone?: ContextTone | undefined;
  /** The id of the brand mark the window draws in place of the glyph; the model keeps the text and never reads it. */ readonly brand?:
    | string
    | undefined;
};

/** The plugin a tab belongs to: its id as it is installed (what the tabs of one plugin are grouped by), its name and its icon. */
export type ContextPlugin = {
  readonly id: string;
  readonly name: string;
  readonly icon?: ContextIcon | undefined;
};

/**
 * The connection a tab is read in: the plugin's own key for it, which tells connections apart and is never drawn, and the NAME a person knows it by (empty while the window knows none: nothing says the key). Where two have one name, the host's name says which. `visual` is its key in the
 * window's visual store (`conn:<plugin>/<key>`), from which its tile is drawn: with the name it is the connection's identity (`connectionIdentity`), which the host makes and the model never reads.
 */
export type ContextConnection = { readonly id: string; readonly name: string } & Partial<
  Pick<ContextIdentity, 'visual'>
>;

/** The resource a tab is about: what kind of thing it is, and its own name. */
export type ContextResource = { readonly kind: string; readonly name: string };

/**
 * Where a tab belongs: ONE descriptor for every tab of the window, a page of the top strip or a session of the bottom panel alike, supplied by the host's registration (the plugin host makes it from what the plugin says and what the host's
 * own lists hold: `plugins/host/pages/tabContext.ts`) and never worked out by what draws it. Plain JSON that holds nothing of one window (no tab id, no handle, no node), so it is saved with the tab, travels with it to another window and is
 * read by whatever groups, colours, lists or describes tabs (`connectionGroup`). Every member is optional: a page of the host's own belongs to no plugin, a page of a plugin read in no connection has no connection, and a tab about
 * no one resource has none.
 *
 * `resourceType` and `resourceKey` say which resource the page is about to whatever reads the tab's context, as the window's visual store keys them (`type:<provider>/<type>` and the resource's address key), where `resource` says it in words: the host
 * sets them from what the page's own view gives it, the `typeTarget` of a list and the `record` of a detail page. A tab whose page has not given one yet has neither; a page about no one resource has none.
 */
export type TabContext = {
  readonly plugin?: ContextPlugin | undefined;
  readonly connection?: ContextConnection | undefined;
  readonly resource?: ContextResource | undefined;
  /** The key of the type of resource the page lists or shows (`typeVisualKey`: `type:<provider>/<type>`). */
  readonly resourceType?: string | undefined;
  /** The address key of the one resource a detail page shows. */
  readonly resourceKey?: string | undefined;
};

/** What an area is called and drawn by: the tile of its connection, the mark of its app, or its name alone. */
export type AreaFace = {
  readonly name: string;
  readonly connection?: ContextIdentity | undefined;
  readonly plugin?: ContextPlugin | undefined;
};

/** The picture of the plugin that added a view to another's sidebar: its image on the window's own origin, else its brand's mark. */
export type TabMark = { readonly image?: string | undefined; readonly brand?: string | undefined };

/** What a plugin says about a route (ch16 DM1: the closed set `describe(route)` returns). The host reads nothing else. */
export type Description = {
  /** The page's own name: `{name} · {Kind}` for an object (TI1), at most three words for a page (S17). */
  readonly title: string;
  readonly icon?: string | undefined;
  /** The host's word on an extension view (`describeView`), read for no other route: the tab draws it in place of `icon`, which stays its fallback. */
  readonly mark?: TabMark | undefined;
  /** The host's word on an extension view as well: whose it is ("From Acme"), where the title does not say it. */
  readonly note?: string | undefined;
  /** What the page is about, for the glyph of its tab (`VisualSubject`). Absent: the tab draws its `icon`. */
  readonly subject?: VisualSubject | undefined;
  /** Where the page belongs, for the tab's tooltip and its short label (`TabContext`). Absent: the host says none. */
  readonly context?: TabContext | undefined;
  readonly scope?: Scope | undefined;
  /** The status bar's crumbs, root first; the last is the page itself (S61). Empty for a host page. */
  readonly path?: readonly CrumbInput[] | undefined;
  /** The plugin's qualifiers, most to least preferred: from them the model builds the qualifier of a tab that would read like another (TI1). */
  readonly facets?: readonly string[] | undefined;
  /**
   * What the page itself said to tell it from another that reads alike, in a person's words: it comes before `facets`, whose words can be ids of the route. `''`: the page said that it has none. Absent: the page has not said yet, and a tab keeps what its page said before.
   */
  readonly qualifier?: string | undefined;
  /** The name the page gives the object it is about, where the route names it by an id: `title` and the last crumb say it already. `''`: the page gives none. Absent: the page has not said yet, and a tab keeps what its page said before. */
  readonly named?: string | undefined;
  /** What the plugin is called, for the tooltip and as the last facet. Absent for a host page. */
  readonly pluginName?: string | undefined;
  /** `none`: a fresh blank view, so every open is a new tab (S26). */
  readonly identity?: 'none' | undefined;
  /** The page of an empty tab: the next page that is opened takes its place in the tab and in its history, and a tab closed on it is not kept to be reopened. */
  readonly empty?: boolean | undefined;
  /** One tab of this page in the whole app (the host's Settings, Plugins, Developer Tools): a singleton beats every disposition (S26). */
  readonly singleton?: boolean | undefined;
  /** The part of the key that says which page this is. Absent: the contribution and its parameters. A plugin leaves out what is not identity (a sub-tab). */
  readonly key?: string | undefined;
  /**
   * A stand-in the host made from what it knows (the plugin's name) because the plugin has not said anything yet: it is still loading, or the name a tab is about is one the host does not hold yet (LH8, a page about a connection). It names a tab that has no face of its
   * own (one opened at the plugin before it loaded), and is never taken for what the plugin says: a tab that already has a face (restored with one, or described by the plugin before) keeps it, as it does when
   * the plugin says nothing.
   */
  readonly provisional?: true | undefined;
};

/** Whether a destination can be opened (ch16 S65). A degraded one opens, to a recovery page; an unavailable one is refused with its reason. */
export type Availability =
  | { readonly state: 'available' }
  | { readonly state: 'degraded'; readonly reason?: string | undefined }
  | { readonly state: 'unavailable'; readonly reason: string };

/**
 * What the model asks of whoever owns the plugins (the plugin host). Every member is synchronous and pure, and a member that throws is
 * isolated: the model falls back and goes on, and `onError` hears of it (ch16 S89: one plugin never breaks the model).
 */
/** The words of a view about what it shows: an object's name with the kind the host knows it as, or, with no kind, the words of a place that is no object. */
export type ViewWords = { readonly name: string; readonly kind?: string | undefined };

export type Contributions = {
  /** What a plugin says about a route. `undefined`: it says nothing, and the title comes from the route. */
  readonly describe: (route: Route) => Description | undefined;
  /** Static host metadata only. Never call a page hook, load a Body, or grant access to describe a place. */
  readonly describeView?:
    | ((route: ExtensionViewRoute, said?: ViewWords) => Description | undefined)
    | undefined;
  /** Default: available. A route no plugin can serve (not installed, disabled, built for another version) is unavailable. */
  readonly availability?: ((route: Route) => Availability) | undefined;
  /**
   * Fills in what a route leaves out, from the route the user is working in (the connection a sidebar entry did not name). Returns the
   * route to open; `undefined` refuses it. It runs before the route is described, so a plugin's defaults are part of its identity.
   */
  readonly complete?:
    | ((
        route: Route,
        context: { readonly from: TabRoute | undefined; readonly source: string },
      ) => Route | undefined)
    | undefined;
  /** The area a page belongs to (`AreaKey`). `undefined`: it is read in a connection that nobody has chosen yet. `UNKNOWN_AREA`: its plugin has not loaded, and no tab goes there or leaves it. Absent, or failing: a route is of the connection that it names. */
  readonly area?: ((route: TabRoute) => AreaKey | undefined) | undefined;
  /** The page that the window shows once the last tab of the area of `route` is closed: its Home. `undefined`: the window stays there with no page (`TabsState.left`), as in a connection. Absent: so for an area, and the neighbour in the strip for a page of none. */
  readonly afterLast?: ((route: TabRoute) => RouteInput | undefined) | undefined;
  /** What a person knows the area of a page by. Absent: what the tab's own face says. */
  readonly describeArea?: ((route: TabRoute) => AreaFace | undefined) | undefined;
  /** Runs on a saved or recently closed tab before it comes back: the plugin may rewrite its route or drop the tab (`false`) (ch16 DM1). */
  readonly restore?: ((route: Route) => Route | false) | undefined;
  /**
   * Runs on the face a saved tab comes back with, whether or not its plugin has said anything yet: the host takes out of it what it must not draw (a build before the names saved a connection's key in it) and may learn from it (the name it holds). Returns the face to keep. A plugin that has said
   * something is described again and its face replaces this one. While the plugin says nothing it is asked again each time the plugins change, so the host may correct the face the tab keeps (the name of its connection, once the host's list has it).
   */
  readonly restoreFace?: ((face: Face, route: Route) => Face) | undefined;
  /** The route a window opens with, or a plugin's own first page when given its id. */
  readonly home?: ((plugin?: string) => RouteInput | undefined) | undefined;
  /** Called when what the plugins say changed (one loaded, one left): the model describes its tabs again. */
  readonly subscribe?: ((listener: () => void) => () => void) | undefined;
};

/** A description, normalised: every field present, every string trimmed, the scope label cut at 24 characters. Cached in the tab, saved with it, and drawn before a plugin loads. */
export type Face = {
  readonly title: string;
  readonly icon: string;
  readonly scope?: Scope | undefined;
  readonly path: readonly Crumb[];
  readonly facets: readonly string[];
  /** What the page said to tell it from another (`Description.qualifier`), before `facets`. */
  readonly qualifier?: string | undefined;
  /** The name the page gave its object (`Description.named`). */
  readonly named?: string | undefined;
  readonly pluginName: string;
  readonly singleton: boolean;
  readonly identity: 'key' | 'none';
  /** `Description.empty`. */
  readonly empty?: true | undefined;
  /** What the page is about: the tab draws the resource's own visual, or its type's, over `icon` (`VisualSubject`). */
  readonly subject?: VisualSubject | undefined;
  /** Where the tab belongs (`TabContext`). */
  readonly context?: TabContext | undefined;
  /** Whose the view is, where another plugin added it (`Description.mark`, `Description.note`). */
  readonly mark?: TabMark | undefined;
  readonly note?: string | undefined;
};

/** Where the page on screen is: all a page host needs to draw a tab's page. It changes when the route does, not when a title does. */
export type Location = {
  readonly route: TabRoute;
  /** `{plugin}:{scope}:{page}`: two tabs with one key show one place (ch16 S26). Derived; recomputed with the face. */
  readonly key: string;
  /** Raised by a reload: a page host that keys its page by `id` and `generation` draws it again. */
  readonly generation: number;
  /** The key it had when the tab came to it, present once its route was said in fuller words there (`restate`): the tab is still at that place. */
  readonly place?: string | undefined;
};

/** The routes of a tab's back and forward stack (ch16 S60): at most 50, the current one at `index`. This is all of a history that is saved to disk. */
export type PersistedHistory = { readonly entries: readonly TabRoute[]; readonly index: number };

/**
 * A tab's own back and forward stack (ch16 S60) with what each page kept when the tab LEFT it (H7): a history entry carries the page state of the page it left, and Back and Forward give it back.
 * `states[i]` is that state for `entries[i]`, `null` for a page that kept nothing and ALWAYS `null` at `index`: the page on screen keeps its state in the tab's `pageState`, which is the one place it
 * lives. The member is absent while no page has left anything (a history that saved nothing is the history it always was), and when present it is as long as `entries` and the oldest entry and its
 * state go together at the cap. Each state is at most `LIMITS.pageStateBytes`, so a tab holds at most `LIMITS.history + 1` of them. A closed tab and a saved session hold none: they are for the window's life.
 */
export type History = PersistedHistory & {
  readonly states?: readonly Json[] | undefined;
  /** `own[i]`: the page of `entries[i - 1]` pushed `entries[i]` itself (`NavigateOptions.byPage`), so a step between the two keeps what is typed in its forms. Absent while no entry is so, and for the window's life alone. */
  readonly own?: readonly boolean[] | undefined;
};

export type Attention = false | 'warning' | 'error';

export type Flags = {
  readonly pinned: boolean;
  /** The page holds a draft that closing would discard (ch16 S27): it says so itself (`reported`), a form in it holds typed text (`holding`), or the window keeps such text for it (`keeping`). Leaving the page keeps the first two: it opens elsewhere (`open.ts`). */
  readonly unsaved: boolean;
  /** What `setUnsaved` said of the page. */
  readonly reported: boolean;
  /** What `setHolding` said of the forms in the page. A move that the page makes itself asks nothing of them (`NavigateOptions.byPage`). */
  readonly holding: boolean;
  /** What `setKeeping` said: the window keeps typed text for this tab, wherever in it it was typed. A move within the tab loses none of it, so only an end of the tab asks. */
  readonly keeping: boolean;
  /** An operation started here ended badly while the tab was not on screen (ch16 S22). Cleared when the tab is shown. */
  readonly attention: Attention;
};

export type OpenHow = 'smart' | 'new' | 'background' | 'window';

/** A request to show something in the page, left by an open for the page host to answer (ch16 K1). Transient: never saved, dropped when the tab leaves its route or closes. */
export type Reveal = {
  /** Unique in the store: answer with `consumeReveal(id, seq)`. */
  readonly seq: number;
  /** The route that was asked for, which may say more than the tab's own (a row, a sub-tab). */
  readonly route: Route;
  readonly payload?: Json | undefined;
  readonly source: string;
  readonly how: OpenHow;
  /** The tab was made by this open. */
  readonly fresh: boolean;
  /** The open moved the tab to another route. */
  readonly navigated: boolean;
};

export type Tab = {
  readonly id: TabId;
  readonly location: Location;
  readonly face: Face;
  /** What the view on screen said its tab shows (`setViewTitle`). A tab that moves says it no more (`changeTab`). */
  readonly said?: ViewWords | undefined;
  readonly history: History;
  readonly flags: Flags;
  /**
   * What the page on screen asked to keep: plain data (what a person chose in it, and where it is scrolled under `scroll`), at most `LIMITS.pageStateBytes`, never saved to disk. It lives with the tab for
   * the window's life: through a switch of tabs, a reload and a reopen. A navigation saves it with the history entry it leaves and starts a clean page, but for a place the tab has been at before,
   * which opens as it was left (not where it was scrolled); Back and Forward give back what the entry they go to kept (H7, `History`).
   */
  readonly pageState: Json;
  /** Raised by every move of the tab that its page did not make itself: a link, an open, Back and Forward, also to the same page or place. What the page does to its own route (`replace`, `NavigateOptions.byPage`) and what the host says of it (`refresh`, `restate`, `reroute`) raise nothing. Never saved. */
  readonly moves: number;
  /** The tab that what is opened from a tab that holds its page goes to (`open.ts`): `pins` for the pinned tabs of its area, else the id of the edited tab. Pinned, moved by hand or in another window it is so no more. Only `pins` is saved. */
  readonly beside?: 'pins' | TabId | undefined;
  readonly reveal?: Reveal | undefined;
};

/** What a closed tab keeps so it can come back (ch16 S30): its place, and the page state of the entry it was on while the window lives. The saved states of its history are dropped with it (H7). */
export type ClosedTab = {
  readonly id: TabId;
  readonly location: Location;
  readonly face: Face;
  readonly history: History;
  readonly pageState: Json;
  readonly pinned: boolean;
  /** Where it was in the strip when it went; reopening puts it back there, clamped. */
  readonly index: number;
};

/**
 * How many pages stay mounted, as data the UI layer reads (ch16 S29, docs/ui-next/optimisations.md HSH-21). The old shell kept every tab it had shown mounted for
 * as long as it was open, with no cap. `cap: null` is that policy; a number is the most pages mounted at once, the one on screen included.
 */
export type KeepAlive = {
  readonly cap: number | null;
  /** A tab with an unsaved draft is never evicted, and does not count toward the cap. */
  readonly keepUnsaved: boolean;
};

export const STATE_VERSION = 3;

export type TabsState = {
  readonly version: typeof STATE_VERSION;
  readonly tabs: Readonly<Record<TabId, Tab>>;
  /** The strip, left to right. Pinned tabs lead: the pinned zone is never interleaved (ch16 S38). This is also the order of the All tabs list (ch16 S49). */
  readonly order: readonly TabId[];
  /** The tab on screen; null in an empty strip or when only background views have opened and none was selected. */
  readonly active: TabId | null;
  /** The page that was on screen when the last tab of its connection was closed: the window is still in that connection, with no page, until a tab is shown. Only while `active` is null. It is saved. */
  readonly left?: TabRoute | undefined;
  /** Changes when another tab is shown, even if the user returns to the same tab and location. Never saved. */
  readonly activeVisit: number;
  /**
   * The tabs whose page is mounted, most recently shown first; the tab on screen leads (ch16 S29, S32); with none on screen they all stay behind, with what is typed in them. A tab enters when it is shown, never before (a tab restored or opened in the
   * background has no page); it leaves when it is closed or when `keepAlive` evicts it, the least recently shown first. A tab that left is mounted again only when it is shown again:
   * closing a tab or raising the cap brings nothing back. `selectors.mounted` lists the same tabs in strip order.
   */
  readonly mounted: readonly TabId[];
  /** The order of use: every tab that was shown and is still open, most recently shown first, so the tab on screen leads where there is one. A tab that was only opened behind is not in it. Unlike `mounted` it has no cap, and it is saved. */
  readonly recent: readonly TabId[];
  /** Newest first, at most 25 (ch16 S30). */
  readonly closed: readonly ClosedTab[];
  readonly keepAlive: KeepAlive;
  /** Counts reveal requests. */
  readonly serial: number;
  /**
   * A tab has been opened in this window, including a background view that has not been shown. Until then an empty strip opens the window's home page by itself (ch16 S30,
   * `ensureHome`); from then on an empty strip stays empty because the user emptied it (decision A17).
   * Not saved: a window restored from tabs has started, and one restored from none has not.
   */
  readonly started: boolean;
};

export const LIMITS = Object.freeze({
  /** Back and forward entries per tab (ch16 S60). */
  history: 50,
  /** History entries saved per tab (ch16 S32). */
  persistedHistory: 10,
  /**
   * One page state, as JSON text in UTF-8 (H7): what a tab's page keeps now (`pageState`) and what each history entry keeps of the page it left. A write over it is refused and the page keeps the state it
   * had. A tab holds at most `history + 1` of them (816 KiB), a closed tab one, so the 25 closed tabs hold at most 400 KiB; what pages keep in practice (a sort, a search, a filter, an offset) is
   * about a hundred bytes.
   */
  pageStateBytes: 16 * 1024,
  /** Closed tabs kept (ch16 S30). */
  closed: 25,
  /** A scope label (ch16 S10). */
  scopeLabel: 24,
  /** What a page says to tell it from another. */
  qualifier: 80,
  /** The most of a view's words that its tab's title holds. */
  viewTitle: 80,
  /** Facets read from a description. */
  facets: 4,
  /** Titles listed for Back and Forward (ch16 S50). */
  historyList: 10,
});

export type GuardedAction = 'close' | 'reload';

export type RefusedReason =
  /** The destination's plugin cannot serve it, or the plugin refused to complete it. */
  | 'unavailable'
  /** The route is not valid data. */
  | 'invalid'
  /** The tab is a singleton and cannot be duplicated. */
  | 'singleton'
  /** There is nothing to reopen. */
  | 'nothing-closed'
  /** The plugin dropped the closed tab when it was asked to restore it. */
  | 'dropped'
  /** The initiating tab is no longer on screen at the captured location. */
  | 'stale'
  /** No such tab. */
  | 'missing';

export type Done<T extends Record<string, unknown> = Record<string, unknown>> = {
  readonly status: 'done';
} & T;
/** A legal request that changed nothing: the state is the same object, nobody is notified. */
export type Noop = { readonly status: 'noop' };
/** The request would discard unsaved changes: ask the user, then repeat it with `confirmed: true` (ch16 S27). */
export type Confirm = {
  readonly status: 'confirm';
  readonly action: GuardedAction;
  readonly tabs: readonly TabId[];
};
export type Refused = {
  readonly status: 'refused';
  readonly reason: RefusedReason;
  readonly message: string;
};

export type OpenChange = 'created' | 'activated' | 'navigated';

export type OpenResult =
  | Done<{
      readonly id: TabId;
      readonly change: OpenChange;
      /** The tab is the one on screen now. False for a background open, so the caller can say "Opened {title} in a new tab". */
      readonly focused: boolean;
    }>
  | Refused
  /** The destination wants a window of its own (ch16 S64) and the model has none: nothing changed. `existing` is the singleton that is already open. */
  | { readonly status: 'window'; readonly route: TabRoute; readonly existing?: TabId | undefined };

/** Which tabs of the area of a tab a close takes: `area` is all of them, the pinned too, which the others skip. */
export type CloseScope = 'others' | 'right' | 'left' | 'unpinned' | 'area';

export type CloseResult =
  | Done<{ readonly closed: readonly TabId[]; readonly active: TabId | null }>
  | Noop
  | Confirm
  | Refused;
export type TabResult = Done<{ readonly id: TabId }> | Noop | Confirm | Refused;

/** Where something was asked for: the tab on screen (`''` with none), the count of its moves (`Tab.moves`) and the visit (`pressedAt`). What ends late compares it with where the person is (`movedOn`). */
export type PressedAt = { readonly tab: TabId; readonly moves: number; readonly visit: number };

/** Captured at a user gesture; the same token must also guard any later confirmation of that gesture. */
export type NavigationOrigin = {
  readonly id: TabId | null;
  readonly location: Location | undefined;
  readonly visit: number;
};

export type Guard = { readonly confirmed?: boolean | undefined };
export type NavigationGuard = Guard & { readonly origin?: NavigationOrigin | undefined };

export type OpenOptions = Pick<NavigationGuard, 'origin'> & {
  readonly how?: OpenHow | undefined;
  /** Where the destination came from. */
  readonly source?: string | undefined;
  /** A new tab goes directly after this one (ch16 S28). Default: after the last one of the area of its page. */
  readonly after?: TabId | undefined;
  /**
   * Where the open was asked for, when it is answered later: the tab, its moves and the visit (`pressedAt`), empty for a window with no tab on screen. Once the person has left that, also when they came back: nothing comes to the front, whatever `how` says. It opens behind what is on screen, and `smart` leaves a tab that already shows the destination as it is.
   */
  readonly follow?: PressedAt | undefined;
};

/** A point in a window's own pixels (the client space of its page). */
export type WindowPoint = { readonly x: number; readonly y: number };

/** A tab dragged out of its strip (S58): told where the pointer is in this window's pixels while it is out of the strip, and how the drag ends: released there, or ended any other way (Escape, the window's blur, the pointer back in the strip). */
export type DragOut = {
  readonly move: (x: number, y: number) => void;
  readonly drop: (x: number, y: number) => void;
  readonly cancel: () => void;
};

/** Where a tab dropped on a strip goes: the index it takes and, beside the separator of the pinned tabs, which side of it it is dropped on (the index says anywhere else). */
export type TabPlace = { readonly to: number; readonly pinned: boolean | undefined };

/** The strip of this window as the place a tab dragged in from another window lands. Given the point of the window the tab is over, it marks the place a drop there would give the tab and says it; a point that is not over the strip, or none, takes the mark away and says nothing. */
export type TabReceiver = (at: WindowPoint | undefined) => TabPlace | undefined;

/** What a tab can do about the other windows of the app. A move answers at once and runs on: the tab leaves this window only after the other one has it, so a move that fails loses nothing. */
export type TabWindows = {
  /** The other workspace windows, in creation order, named by that order. */
  readonly others: () => ReadonlyArray<{ readonly name: string; readonly label: string }>;
  /** Why a tab cannot leave this window. Returns `undefined` when it can move. */
  readonly moveUnavailable: (id: TabId) => string | undefined;
  readonly moveToNew: (id: TabId, guard?: Guard) => Done | Noop | Refused;
  readonly moveTo: (window: string, id: TabId, guard?: Guard) => Done | Noop | Refused;
  /** The pointer takes a tab out of its strip: it goes over the other windows, and released over a strip of one it moves there; released over none it opens a window of its own under the pointer (the only tab of a window other than the main one moves that window instead). Returns `undefined` if an outgoing drag cannot start. */
  readonly dragOut: (id: TabId) => DragOut | undefined;
  /** Makes `strip` the place a tab dragged in from another window lands. Answers the way to stop. */
  readonly receive: (strip: TabReceiver) => () => void;
};

export type NavigateOptions = Pick<NavigationGuard, 'origin'> & {
  /** `push` (the default) adds an entry to the tab's history; `replace` swaps the current one (ch16 S60). A page of another area opens in a tab of its own, whichever is said. */
  readonly history?: 'push' | 'replace' | undefined;
  readonly source?: string | undefined;
  /** The page asks for itself, for a change of its own parameters (`setParams`), which is refused where it would leave its area: it stays drawn and knows what it keeps, so it moves its tab whatever that holds. */
  readonly byPage?: boolean | undefined;
  /**
   * A place is one tab (ch16 S26: `{plugin}:{scope}:{page}`): `open` shows the tab that already shows a key instead of opening a second one, but a navigation moves THIS tab within its area, so two tabs may come to show one place, as `new` and Duplicate let them. With `reuse`, a destination that another tab already
   * shows is that tab's: it is shown, and this tab stays where it is with its route and its history, as it does for a singleton page. A page of another area is asked so always (`area.ts`).
   */
  readonly reuse?: boolean | undefined;
};

export type ReopenOptions = {
  /** A closed tab to bring back. Default: the newest that its plugin can still serve. */
  readonly id?: TabId | undefined;
  /** Only a tab of this area. */
  readonly area?: AreaKey | undefined;
};

/** Whether a closed tab can come back, and if not why (ch16 CR3). `message` is for a person; `reason` is for a program. */
export type ReopenCheck =
  | { readonly ok: true }
  | {
      readonly ok: false;
      readonly reason: 'nothing-closed' | 'unavailable';
      readonly message: string;
    };

export type HistoryDirection = 'back' | 'forward';

/** The key and pointer state that picks a disposition (ch16 S64). Structural: a DOM event satisfies it. */
export type ModifierEvent = {
  readonly metaKey?: boolean | undefined;
  readonly ctrlKey?: boolean | undefined;
  readonly altKey?: boolean | undefined;
  readonly shiftKey?: boolean | undefined;
  readonly button?: number | undefined;
  readonly type?: string | undefined;
};

/** One entry of Back and Forward's list (ch16 S50), nearest first. */
export type HistoryItem = {
  readonly index: number;
  readonly route: TabRoute;
  readonly title: string;
};

/** The answer for every surface that names a tab: its label, accessible name, tooltip's breadcrumb and path (ch16 TI1). No surface builds its own. */
export type Identity = {
  readonly id: TabId;
  /** The plugin's own title. */
  readonly title: string;
  /** The title in the short label format: the name of the resource the tab is about, without its kind, when the host says one (`TabContext.resource`); else the title. Drawn in place of `title` when the window is set to short labels. */
  readonly shortTitle: string;
  /** The shortest text that tells this tab from another that reads the same; empty when none is needed. */
  readonly qualifier: string;
  /** `qualifier` in the parts of `cutNames`, where it is long: the parts drawn at any width are what tells it from the others of the strip, and the others are drawn as far as there is room. */
  readonly cut?: readonly string[] | undefined;
  readonly parts: readonly string[];
  /** `{title} · {qualifier}`, or the title: the tab's label and the window's title. */
  readonly label: string;
  /** The accessible name, without state words. */
  readonly name: string;
  /** Where the tab sits under its plugin and its connection, for the tooltip's breadcrumb: the crumbs of `path` without the plugin's name and the connection's, which the card says on lines of their own. */
  readonly place: readonly string[];
  /** The status bar's crumbs, with the qualifier on the leaf when the path does not hold it. */
  readonly path: readonly Crumb[];
};

/** What the strip draws for a tab. The identity object is the same while the face and the other tabs' faces stay the same. */
export type StripItem = {
  readonly id: TabId;
  readonly identity: Identity;
  readonly icon: string;
  readonly subject?: VisualSubject | undefined;
  readonly mark?: TabMark | undefined;
  readonly note?: string | undefined;
  /** Where the tab belongs: always an object, empty for a tab the host says nothing of. */
  readonly context: TabContext;
  /** The scope's label, for the face's muted text. */
  readonly scope: string;
  readonly pinned: boolean;
  readonly unsaved: boolean;
  readonly attention: Attention;
  readonly singleton: boolean;
};

/** The status bar's path: the tab on screen, root first (ch16 S61). */
export type Breadcrumb = { readonly tab: TabId; readonly crumbs: readonly Crumb[] };

/** What a tab strip, a page host and a breadcrumb each subscribe to. All are functions of the snapshot; the memoised ones return the same object while their slice is the same. */
export type Selectors = {
  readonly ids: (state: TabsState) => readonly TabId[];
  readonly active: (state: TabsState) => TabId | null;
  readonly tab: (state: TabsState, id: TabId) => Tab | undefined;
  /** The page host's slice of one tab. */
  readonly location: (state: TabsState, id: TabId) => Location | undefined;
  readonly face: (state: TabsState, id: TabId) => Face | undefined;
  readonly flags: (state: TabsState, id: TabId) => Flags | undefined;
  readonly reveal: (state: TabsState, id: TabId) => Reveal | undefined;
  readonly identity: (state: TabsState, id: TabId) => Identity | undefined;
  readonly strip: (state: TabsState) => readonly StripItem[];
  readonly stripItem: (state: TabsState, id: TabId) => StripItem | undefined;
  readonly breadcrumb: (state: TabsState) => Breadcrumb | undefined;
  /** The pages to keep mounted, in strip order (see `KeepAlive`). */
  readonly mounted: (state: TabsState) => readonly TabId[];
  readonly closed: (state: TabsState) => readonly ClosedTab[];
};

/** What a saved tab holds: no page state (not the page on screen's, and none of its history's), no flags that mean "now" (unsaved, attention), no reveal request. */
export type PersistedTab = {
  /** The place of an empty tab, which `route` says as Home. */
  readonly empty?: Route | undefined;
  readonly id: TabId;
  /** A view's is saved without its parameters, which stand beside it (`params`, `history.params`): an app that knows none of them then keeps the tab and opens the view at its start. */
  readonly route: TabRoute;
  readonly params?: Readonly<Record<string, string>> | undefined;
  /** Only ordinary pages save a presentation. A mount is always described anew. */
  readonly key?: string;
  readonly face?: Face;
  /** What the view of a sidebar said its tab shows, so that the tab says it again before the view is drawn. */
  readonly said?: ViewWords;
  readonly pinned: boolean;
  readonly beside?: 'pins';
  /** `params[i]`: those of the view of `entries[i]`; absent while no entry has any. */
  readonly history: PersistedHistory & {
    readonly params?: ReadonlyArray<Readonly<Record<string, string>> | null> | undefined;
  };
};

/** What the session saves for the strip: the version first, then the tabs in order and the one on screen (ch16 S32). */
export type PersistedTabs = {
  readonly version: typeof STATE_VERSION;
  readonly active: TabId | null;
  /** The order of use (`TabsState.recent`). */
  readonly recent: readonly TabId[];
  /** `TabsState.left`. A build that does not know it opens with nothing chosen. */
  readonly left?: TabRoute;
  readonly tabs: readonly PersistedTab[];
};
