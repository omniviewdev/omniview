import type { ComponentType, ReactNode } from 'react';
import type {
  DataTableLayout,
  IconName,
  IdentityRef,
  KindTileTone,
  LogFeed,
  LogFeedSnapshot,
  LogFeedSourceReplay,
  LogFeedSourceState,
  MenuItem,
  MenuSource,
  PageHeaderCommands,
  NoticeTone,
  PageHeaderCommand,
  PageHeaderState,
  PageLinkTarget,
  StackBarPart,
  StatItem,
  StatusRefinement,
  StatusRole,
  VisualRef,
} from '@omniviewdev/kit';
import type {
  ExtensionRootV1,
  FindingsHostV1,
  GraphHostV1,
  HostRecord,
  ResourceReference,
  ScopeEntry,
  TypeActionTarget,
  Value,
  VisualKey,
} from '@omniviewdev/runtime/ui/v2';
import type {
  ListFilterDefinition,
  ListFilterSource,
  ListCardPropsV1,
  ListPageDefinition,
  ListRowGroupV1,
  ListSource,
  MenuOutlet,
} from './definition.js';
import type { DetailPageDefinition, DetailSource, DetailTab } from './detailDefinition.js';
import type { ShellAccent, ShellRowStatus, ShellScopeFace, ShellTreeNode } from './shell.js';

// A plugin writes its contribution against this one module: the types of the list page, the detail page, the overview page and the shell it fills in come out of it.
export type {
  DetailBarSection,
  DetailBucketsSection,
  DetailChartSection,
  DetailDonutSection,
  DetailEvent,
  DetailIdentity,
  DetailKvRow,
  DetailKvSection,
  DetailListRow,
  DetailListSection,
  DetailMetersSection,
  DetailOutlet,
  DetailPageDefinition,
  DetailPlacement,
  DetailSection,
  DetailSectionBase,
  DetailSource,
  DetailState,
  DetailStatsSection,
  DetailTab,
  DetailTableColumn,
  DetailTableSection,
  DetailTabContent,
  DetailTagsSection,
  DetailView,
} from './detailDefinition.js';
export type {
  ListFilterCatalog,
  ListFilterDefinition,
  ListFilterField,
  ListFilterLabel,
  ListFilterSource,
  ListCardPropsV1,
  ListPageDefinition,
  ListRowGroupV1,
  ListSource,
  ListSourceState,
  MenuOutlet,
  RowDetail,
} from './definition.js';
export type {
  ShellAccent,
  ShellApproximateCount,
  ShellCount,
  ShellRowStatus,
  ShellScopeFace,
  ShellTreeNode,
} from './shell.js';
export type { MenuActionItemV1 } from '@omniviewdev/runtime/ui/extensions/v2';

// The first contribution contract, version 1: what a plugin's new-UI bundle hands the host, and nothing else. This entry defines only types;
// the host admits the bundle's contribution at run time.
//
// A bundle exports ONE value, named for the contract it implements: `contributionV1`. A later contract is a new export beside it
// (`contributionV2`), so one archive can serve hosts of two contract generations and a host takes the highest version it knows. There is no
// version field inside the object: the export name is the version.
//
// What a version may grow without a new export (decided at D1a, which added the detail page; recorded in docs/ui-next/status/D1a.md). The export name is the contract of a
// GENERATION of hosts, so a new export is owed when a bundle written for the old reading would be misread, or refused, by a host that has the new one, or when one archive must serve
// two generations that both exist in the field. An addition is MINOR, and stays in `contributionV1`, when all three hold: (1) it is new, an optional member or a new kind, and nothing
// that exists is removed, renamed or given another meaning; (2) every bundle written before it is admitted by this host and drawn exactly as before (`admit.test.ts` keeps one such
// bundle); (3) a host that lacks it refuses a bundle that uses it by name, at admission, from the artifact (`kind is "detail", and this version draws "list" pages`: the `contract`
// failure, "built for another version of the app", R11's refusal on proof of mismatch), and never draws it wrong. Anything else is `contributionV2`: a member removed or renamed, a
// member that becomes required of an existing kind, a hook whose input or answer changes meaning. The detail page is minor: a new page kind and a new member (`RouteV1.params`) the
// older hooks ignore, no list page changes, and an older host answers a plugin that uses it with its named refusal, where a second export would have made the plugin build and keep
// a list-only contribution for hosts that, on the feature channel, update together with their plugins.
//
// ONE member became required of an existing kind in version 1, against the rule above: `DetailPageV1.resourceType` (decision V5-7), which says what type a detail page shows. The host and the first-party plugins update together, so there is no second export: a bundle with a detail page
// that names no type is refused at admission, by naming the page. The `resourceType` of a list stays optional. In the same change admission became stricter about what routes are made from. A page id is ASCII letters and digits in parts joined by one of `.`, `_`, `-` or `/`, at most 128
// characters, and one that begins `omniview.` in any case is the host's. `pages`, `home` and `landing`, and each page, its definition and the definition's `identity` and `list`, are plain data (no accessor, nothing inherited), which the host reads once into its own copy.
//
// The rail entry (S2a) is minor on the same terms. `rail` grows from `true` to `true | RailV1`, a new optional shape that names the glyph, the name and the place of the plugin's entry in the
// window's rail. (1) `true` and an absent `rail` are still accepted and read nothing new: the entry gets the host's own glyph and the plugin's name. (2) Every bundle written before it is
// admitted, and drawn as before but for the entry the window now gives every plugin that contributes (`admit.test.ts` keeps one such bundle). (3) A host without it refuses a bundle that
// writes an entry, by name: its admission reads `rail` only as absent or `true` (`rail is neither absent nor true`), so the bundle is never drawn without the entry it asked for.
//
// The panel (P1a) is minor, and is the one place rule (3) cannot be kept by the letter. `panel` is a NEW optional member of the contribution: (1) nothing that exists is removed, renamed or given
// another meaning; (2) every bundle written before it is admitted, and drawn as before (`admit.test.ts` keeps one such bundle: it has no `panel`). (3) A host that predates it admits a bundle
// that has one and draws it without the tool, because admission has never refused a member it does not know: a new MEMBER, unlike a new kind of an existing member (`kind: "detail"`) or a new
// shape of one (`rail`), is not something an older admission can name. The host that ships it refuses a malformed `panel` by name (a tool with no body, a third tool). The decision this leaves
// to the owner is whether a new member needs `contributionV2` for the sake of rule (3); recorded in docs/ui-next/status/P1a.md. What a plugin brings is at most two tools of its own (S114) and,
// for the sessions it opens in a tool of the host, how their card reads; the body of a host tool is the host's, so a plugin supplies a body only for a tool of its own.
//
// The panel handle (P1b-3a) is minor, on the terms of the panel: `ContextV1.panel` is a NEW optional member, and what it holds is how a plugin asks the host to open a session in a tool of the HOST. (1) Nothing that
// exists is removed, renamed or given another meaning. (2) Every bundle written before it is admitted and drawn as before: a hook that never reads `ctx.panel` is unchanged (`admit.test.ts` keeps its bundle
// with no `panel`, and the host's tests keep a page that reads none). (3) Rule (3) turns round for a member the HOST fills in: there is nothing in the artifact for an older admission to refuse, and a host
// that lacks the handle simply leaves `ctx.panel` absent, so a plugin that needs it tests for it (`ctx.panel?.logs.open(...)`, and a command may say why it is unavailable). The handle is the plugin's side of
// owner decision A20: a Logs session starts from the resource (a plugin's page or command), never from the panel, and the thing a plugin hands over is a plain target descriptor (`LogTargetV1`), so a
// registry and a picker can later list the very same descriptors and call the same function without a change to this contract.
//
// The sidebar's open groups and the entry's count (Q2a) are minor, on the terms of the panel handle: `useNodes` is told ONE member more, `open`, and a node's `count` has two shapes more. (1) Nothing that exists is removed,
// renamed or given another meaning: `SidebarContextV1` is `ContextV1` and one member, so a hook that reads the context every hook gets is called with all of it, and a plain number draws as it always did. (2) Every bundle written
// before it is admitted and drawn as before (`admit.test.ts` keeps one: its hook reads only the context every hook gets and its entries carry plain numbers; `PluginHost.test.tsx` runs one). (3) What a host that lacks them does is
// settled in the bundle, not at run time: a count is read as a number only before this, so a bundle that writes an approximate count or a `null` count in its static skeleton, as a plugin that draws counts does (the `null` of an
// entry is the slot it fills, and the slot's width), is refused by name by a host that predates them (`count is not a number`, the `contract` failure, R11's refusal on proof of mismatch) and is never drawn wrong; `open` is a member
// the HOST fills in, and a host that lacks it leaves it `undefined`, which a plugin that reads it without declaring a `null` count has nothing to be refused by (it tests for it). An approximate count is how the owner approved an estimate
// to read: "~1,234", named "about 1,234"; the mock's own word for it in a footer is "About 120" (`H.count`, core.js:1879), for which the slot has no room.
//
// The palette's providers (C1c) are minor, on the terms of the panel: `palette` is a NEW optional member of the contribution. (1) Nothing that exists is removed, renamed or given another meaning. (2) Every bundle
// written before it is admitted and drawn as before: a bundle with no `palette` registers no provider and the palette lists what it listed (`admit.test.ts` keeps one, and `PluginHost.palette.test.tsx` runs a window with
// one). (3) Rule (3) cannot be kept by the letter for a new member, as for `panel`: an older host's admission has never refused a member it does not know, so it admits a bundle that has one and the palette has none of that
// plugin's providers (`admit.test.ts` shows the member is the only difference: the same bundle without it is the older contract, and the two are assignable to each other in types). Admission refuses a malformed DECLARATION
// by name, as it does a malformed `panel` (a provider of a kind this version does not know, a provider with no way to answer, a fifth provider), and reads the ROWS a provider answers one at a time while the palette runs
// (`paletteRows.ts`): a row that is not valid is left out with a problem for its provider, and no other row, provider or plugin is affected. A row is DATA: words, a glyph from the kit's registry, and either a route to
// one of the plugin's own pages or the id of one of its own commands. It never holds code that draws.
//
// The sidebar's keywords (C1e) are minor, on the terms of the palette's providers: `keywords` is a NEW optional member of a sidebar NODE, the other names its page is known by (the short name a tool gives the thing:
// `ws` for Workshops). (1) Nothing that exists is removed, renamed or given another meaning. (2) Every bundle written before it is admitted and drawn as before: a node with no `keywords` is a page the palette finds
// by its title, its group and its plugin's name, as it did (`admit.test.ts` keeps one, and `PluginHost.palette.test.tsx` runs a window with one). (3) Rule (3) cannot be kept by the letter for a new member, as for
// `panel` and `palette`: an older host's admission has never refused a member it does not know, so it admits a bundle whose nodes carry keywords, draws its sidebar as before and finds the page by its title alone
// (`admit.test.ts` shows the member is the only difference, and that a node of either contract is a node of the other in types). Admission does not refuse for a keyword that is not valid, and does not read the member at
// all: a sidebar hook answers its nodes anew on every render, so the words are read where they are used (`sidebarKeywords.ts`), one at a time, and a keyword that is not one word of at most 32 characters, or comes after the
// eighth, is left out with a problem for the plugin's author and costs the node nothing else. Only the keywords of an entry (a leaf, a page the palette can go to) are read: a group is not a page.
//
// The title of a not-found detail state (K2c-2) is minor, on the terms of the sidebar's keywords: `title` is a NEW optional member of the `not-found` state a detail hook answers, the plugin's own title for the state ("lathe-4 was deleted"
// over its `message`, "It no longer exists in north."), where the page's is "<name> was not found" for an object that was deleted as well as for one that never was. (1) Nothing that exists is removed, renamed or given another meaning.
// (2) Every bundle written before it is drawn as before: a `not-found` with no `title` has the page's title and, with no `message`, the page's message (`detailView.test.ts`, `PluginHost.detail.test.tsx`). (3) Rule (3) cannot be kept by the
// letter for a new member, as for `keywords`: a host that predates it never reads `title`, so a bundle that gives one is admitted and drawn with the old title over its message (`detailView.test.ts` shows the member is the only difference,
// and that a state of either contract is a state of the other in types); nothing is refused. The page reads `title` where it is used and never refuses for it: a title that is not text, is empty, or is longer than 120 characters is
// no title, and white space in one is one space.
//
// The connection marker (C1g) is minor, on the terms of the keywords: `role` is a NEW optional member of a FACE of the scope lane (`ShellScopeFace`), and its one value, `'connection'`, says the face's text is the NAME of the connection the
// page is read in. A route carries a connection by a KEY, a plugin's own id for it, which is not for reading: the host says a connection by its name wherever it says one (the tab strip, the status bar, a detail page's header, the palette)
// and by the key nowhere, and where it knows no name it says no connection. (1) Nothing that exists is removed, renamed or given another meaning: a face with no `role` is what it was. (2) Every bundle written before it is admitted and
// drawn as before: a lane whose connection face is labelled Connection is still read as the connection by that label, the convention the marker replaces and the host keeps for the plugins built before it (`connectionName.test.ts` keeps the
// reading, and `PluginHost.names.test.tsx` runs a window with one). (3) Rule (3) cannot be kept by the letter for a new member, as for `keywords`: admission does not read a lane (a hook answers it anew on every render), so a host that
// predates the marker draws a marked face as a face and has no other name for the connection. A lane that marks a face is read by the mark alone (a face labelled Connection beside it is not the connection), a marked face with no text
// says no connection, and a face that is not valid is not the connection and costs the page nothing else.
//
// The list's default sort (K3a) is minor, on the terms of the connection marker: `defaultSort` is a NEW optional member of a list page's definition (`ListPageDefinition`), a column of its `columns` and a direction, which the page opens in and
// says in the header of that column (`aria-sort`). What makes a header sort at all is the column's own `sortKey`, a member of the kit's column type that a list was always free to declare and that the host did not act on until this step: the
// list page passed no sort to the table, so no header of any plugin's list had a button (the demo's D1). (1) Nothing that exists is removed, renamed or given another meaning: a definition with no `defaultSort` is drawn in the source's order, as it was,
// and a header has a button only where its column declares a key. (2) Every bundle written before it is admitted and drawn as before, but for the one thing the host now does with a member that was always there: a column that declares a key has the
// button the key was written for (no plugin of the new UI declared one before this step; `ListPage.sort.test.tsx` keeps a definition with neither, and `PluginHost.sort.test.tsx` runs a plugin whose list has no key and no default: no button, no
// `aria-sort`, the source's order). (3) Rule (3) cannot be kept by the letter for a new member, as for `keywords`: admission reads a list's definition only for what it needs to draw the page, so a host that predates `defaultSort` admits a bundle that
// gives one and draws its list unsorted (it passes no sort to the table, so no header has a button whatever its columns declare); nothing is refused, and a bundle is never drawn wrong (`admit.test.ts` shows the member is the only difference
// between a definition of either contract, and that each is the other's in types). The page reads `defaultSort` where it is used and never refuses for it: one that names a column that does not sort (no such column, or one with no `sortKey`) is
// no default, and the list is drawn in the source's order. The sort a person chose is the page's own, kept in the tab's page state for the window to give back (`ui-next/page/memory.ts`); a plugin never writes it.
//
// The ports handle (PF1) is minor, on the terms of the panel handle: `PanelHostV1.ports` is a NEW optional member of the handle the HOST fills in, and what it holds is how a plugin's page asks the host to forward a port of one of its
// resources to this computer, `ctx.panel?.ports?.forward(request)`. (1) Nothing that exists is removed, renamed or given another meaning: `PanelHostV1` is what it was and one member more, so a handle written without it (a test's, a
// plugin's own stand-in) is still a `PanelHostV1`, and so is a context, or a command's context, with no handle at all (`contract/ports.test.ts` proves both with the compiler). (2) Every bundle written before it is admitted and drawn as
// before: a hook that never reads `ctx.panel.ports` is unchanged, and admission reads nothing of it, because the handle is not in the artifact. (3) Rule (3) turns round exactly as it does for the panel handle: a host that lacks the
// member leaves `ctx.panel.ports` absent, and so does a window with no port-forward service, and so does a handle made for no connection (a page that is read in none, which is a page whose route names none in a plugin that has not exactly one connection, and a command of the palette: a member that could only refuse is
// worse than one that is absent), so a plugin that offers a forward tests for it, `ctx.panel?.ports?.forward(...)`, and a command may say why it is unavailable; no bundle is drawn wrong, because a page has the member or has not. What
// the host fills in is what the page's own scope already says: the plugin that asks and the connection the page is read in (`ContextV1.route.connection`, or, when the route names none, the plugin's only connection: a route of a plugin with one connection names none), so a page forwards in its own connection and in no other, whatever its request
// carries. What the plugin is answered is a forward it can read and stop (`PortForwardSessionV1`), and what it is refused with is a `PortForwardErrorV1`: the host's own code and plain words, never a stack and never raw JSON. How long a forward
// lives, which rules a call is held to (a user action; the bounds on the request; the caps on what a plugin and a window may hold), what address it is reached at (none unless the producer states one) and which codes a refusal has are written where the
// member is (`PanelHostV1.ports`, `PortForwardRequestV1`, `PortForwardSessionV1`, `PortForwardErrorCodeV1`), and a change to any of them is a change to this contract. The rules of a call were written before any plugin used the member, because
// a rule can only be tightened while nothing depends on it (a plugin that calls from an effect, or that holds many forwards, would break) and loosening one never breaks a plugin. For the same reason `localHost` of the answer became optional,
// and `limit` of a refusal was added as an optional member, then.
//
// The overview page (HM3) is minor, on the terms of the detail page, the other kind of page version 1 gained after its first release: `overview` is a NEW kind of page (`OverviewPageV1`, a member of the `PageV1` union) and optional, and a contribution that has none is what it was.
// It is the page of a SCOPE, a connection, where a detail page is the page of an object: it draws the detail page's anatomy (the page header, the in-page tabs and the Overview's typed sections, with the connection's NAME as the heading) for the connection the
// route names, so that a plugin can land a freshly opened connection on a page about the connection itself. A detail page cannot be that, because it needs an object (admission refuses it as `home` and as an entry of the sidebar); an overview page needs none, takes no route
// parameters, and may be both. (1) It is new, and nothing that exists is removed, renamed or given another meaning: its hook answers what a detail page's hook answers (`DetailPageViewV1`), no kind of section and no type of view is added, and a list page and a detail page are read and drawn
// exactly as they were. (2) Every bundle written before it is admitted and drawn as before (`admit.test.ts` keeps one with list pages only and one with a detail page, and the tests of every other kind of page are unchanged). (3) A host that lacks it refuses a bundle that uses it by name, at
// admission, from the artifact: its check reads a page's `kind` as `list` or `detail` and nothing else, so it answers `pages.<id>.kind is "overview", and this version draws "list" and "detail" pages`. That is a `ContractError`, which the loader reports as the `contract` failure ("This plugin does
// not describe its pages in a way this version understands", the problems in its detail), R11's refusal on proof of mismatch: a typed refusal, never a crash, and the page is never drawn wrong. The cost falls on the plugin's whole contribution on that host, as it did for the detail page: a plugin that
// makes the overview its `home` has no list-only contribution to give a host that predates the kind, and a second export would have meant two builds of one plugin for hosts that, on the feature channel, update together with their plugins.
//
// What an overview page says, and what it shares with the detail page (HM3, from the review of #724). Three things are called `overview` and they are three: the PAGE KIND (`kind: 'overview'`, a member of `PageV1`: the page of a scope), the IN-PAGE TAB a plugin names by its own id
// (`tabs: [{ id: 'overview', label: 'Overview' }]`: an id is the plugin's own word, the host reads no meaning from it, and `metrics` or `status` would do as well), and `DetailTabContent.kind: 'overview'` (the typed content a tab may hold, the sections the page lays out, as against
// `custom`: it is the OVERVIEW OF A TAB, and any tab of any detail page or overview page may hold it). None implies another: an overview page's first tab may be called `overview` and hold `custom` content, and a detail page has the typed content in its first tab. AN OVERVIEW FOLLOWS THE DETAIL VIEW: a
// change to the detail view's types (`DetailPageViewV1`, `DetailView`, `DetailSource`, `DetailState`, `DetailSection`, `DetailTab`, the tile) reaches overviews, because an overview page is drawn by the detail page and its hook answers the detail page's view (`OverviewPageV1.usePage` returns
// `DetailPageViewV1`). That is the point of the reuse, and nobody should change one believing it is the other's alone: a change of that kind is judged for both kinds, by the rule above.
//
// No fake zeros (the rule of the Overview's sections, which an overview page is made of). A section states loading, partial, failed or not available; a plugin never draws a zero, a dash or `None` for a read that has not answered or has failed. An overview is the aggregate of independent reads, so a
// partial failure is its normal failure, and every plugin has to say it. What the PAGE says is one state for the whole page (`DetailState`: loading, ready, not found, denied, failed: it replaces the body, or, once a view is on screen, is a failed Refresh in the header's slot) and nothing of any one section. A
// section's own state is the plugin's own words IN THE SECTION, in its rows and its cells, its `count` and its `action` (a Retry on the section): a count that is still being read says it is, a list built from some of the reads says which it lacks, a read that failed says that it failed and, where asking again
// helps, offers the way. The kit's `MissingValue` is the dash of a value that does not apply and never the answer for a read that failed. The host cannot enforce this rule, because it cannot know what a read is; what it does enforce is that a section cannot take the page with it. A section that throws while it
// draws, or whose rows or items are not a list, is that section's card saying `<title> failed to display.` with a Retry, and the header and every other section stay (`PlacementBoundary`, `ui-next/page`).
//
// The Overview has no summary line (DHT1, the owner's request after the detail page was seen with real data). `DetailTabContent`'s overview had a `summary`, the one line that led the first screen: it stood between the strip and the first section, came with the data, and moved
// every section below it, and in the page's two columns only the main column had it, so the aside's first section started higher than the main column's. What a plugin put in it is a row of a section (a count or a state of the object in Details), or nothing when the page already says
// it (a table's own columns, a section that lists the same things). It is a member REMOVED, which the rule above sends to a second export; the SDK is alpha and the only bundles that wrote it are the host's fixture and one plugin, which moved in the same effort, so there is
// no `contributionV2` and no member kept for a host that predates the change (docs/ui-next/status/DHT1.md).
//
// The custom page and the landing (KL2) are minor, on the terms of the overview page: `custom` is a NEW kind of page (`CustomPageV1`, a member of the `PageV1` union) and `landing` a NEW optional member of the contribution. A custom page is a page the PLUGIN draws, whole,
// from the kit's parts (the page header, a data view, cards, rows): the host draws its frame, its tab, its error boundary and, for a page read in a connection, the scope lane, and nothing inside. Its `scope` says what it is read in: `connection`, where it is a page of a
// connection as the others are (its route names the connection, a connection chosen on its tab keeps the page), or `plugin`, where it is read in NO connection (none is ever carried to it, it has no lane, and the panel handle it is given has no `ports`). What the window opens
// when a plugin is opened and no connection is named is the plugin's `landing`, a custom page of scope `plugin`, instead of Home or a connection the window chooses; `home` keeps its meaning, the page a chosen connection opens. A Body reads the plugin's connections through
// `context.connections` (`ConnectionsHostV1`): the host's own list, words and way of opening one, handed over as plain data and functions, so a plugin draws them and holds no second store. (1) It is new, and nothing that exists is removed, renamed or given another meaning: no
// list, detail or overview page is read or drawn differently, `ContextV1` is what it was (a Body is given it and one member more, as the sidebar's hook is given `open`), and `home` is read as before. (2) Every bundle written before it is admitted and drawn as before
// (`admit.test.ts` keeps one), and a plugin that declares no `landing` is completed exactly as it was (`contributions.test.ts`). (3) A host that lacks the kind refuses a bundle that uses it by name, at admission, from the artifact: its check reads a page's `kind` as `list`,
// `detail` or `overview` and nothing else, so a custom page, and a `landing`, which must name one, are refused with `pages.<id>.kind is "custom", and this version draws "list", "detail" and "overview" pages` (the `contract` failure, R11's refusal on proof of mismatch): a typed
// refusal, never a crash, and the page is never drawn wrong. The cost falls on the plugin's whole contribution on that host, as it did for the detail page and the overview page.
//
// The sidebar on a landing (KL5) is minor, on the terms of the custom page. A sidebar NODE gains five NEW optional members: `page` and `params` (the page a leaf opens, and the route parameters it opens it with), `connection` (a leaf that opens one of the plugin's
// connections) and, from the shell's tree node, `status` (a badge at the end of the row) and `tone` (a hue of the kit's data palette for the row's glyph); the sidebar's hook is given one member more, `connections` (what a custom page is given); and a custom
// page's `context.route.params` is the route's parameters, where it was empty. (1) Nothing that exists is removed, renamed or given another meaning: a leaf that names none of the new members is the entry it was, the page whose key is its `id`; the hook's context is what it was
// and one member more, as it was when it gained `open`; and nothing of a custom page but the contents of one member it had is different. (2) Every bundle written before it is admitted and drawn as before (`admit.test.ts` keeps one, and `PluginHost.test.tsx` runs
// a plugin whose sidebar is made of such entries). The one thing the host does that it did not is draw the plugin's sidebar on a page that is read in no connection, when the plugin's hook answers entries for it: where it answers none, or the plugin has no hook, there is no sidebar there as before, and the
// skeleton is never drawn there (its entries are pages of a connection, and none is there to open them in). (3) Rule (3) cannot be kept by the letter for a new member, as for `keywords`: a host that predates them reads a leaf as the page its `id` names, so a leaf of the skeleton
// that names its page with `page` (or opens a connection) is refused at admission as an entry that opens no page, and one a hook answers is left out of the tree, never drawn as a place it does not open; `status` and `tone` are not drawn, and `connections` is absent from the hook's
// context, which a plugin that reads it tests for, as it tests for `open`. A leaf that carries `params` has an `id` that is no page's key (it is the leaf's own name, and `page` says the page): were it a page's key, a host that predates the members would open that page without the parameters.
//
// The landing's seams (KL7) are minor, on the terms of the sidebar on a landing. A custom page's context gains ONE member the host fills in, `setParams`; a sidebar node gains ONE optional member, `expanded`, and the sidebar ONE, `pluginScope`; and the sidebar hook's `context.route.params` is
// the route's parameters, where it was always empty. (1) Nothing that exists is removed, renamed or given another meaning: `CustomPageContextV1` is what it was and one member more, as it was when it gained `connections`; a node with no `expanded` is the group it was, closed unless it is asked
// open or holds the current entry; a sidebar with no `pluginScope` is called as it was everywhere; and the hook's route is the route it was told of, with the parameters it was never given (a hook that never read them is unchanged). What a change of a custom page's parameters alone does is different:
// by `setParams`, a link, an entry of the sidebar, Back or Forward, it no longer draws the page again from scratch. The page host keys a custom page by its page and its connection, so its Body is kept, with what it keeps in state, and is given the new `context.route.params`; another page,
// another connection, another tab and a reload are drawn again as they were, and a list, a detail and an overview page are keyed by their place as they were. (2) Every bundle written before it is admitted and drawn as before (`admit.test.ts` keeps one; `PluginHost.landing.test.tsx` runs a page that
// keeps state across a change of its parameters). (3) Rule (3) cannot be kept by the letter for new members, as for `keywords`: admission never refused a member it does not know, so a host that predates them admits a bundle that has them and draws it without them: `setParams` is absent from
// the Body's context, which a plugin that calls it tests for, as it tests for `connections`; a group that says `expanded` starts closed; the sidebar has the one heading, and a page that changes its parameters is drawn again from scratch. The host that ships `pluginScope` refuses a malformed one by name.
//
// The sidebar's outlet context (EX6) is minor, on the terms of the sidebar's open groups: `SidebarV1.useOutletContext` is a NEW optional hook, and what it answers are the facts of the sidebar's extension point (`outlet`): strings, numbers and lists of strings. (1) Nothing that exists is removed,
// renamed or given another meaning: a sidebar without it is called as it was, and an extension point that declares no fact is told none. (2) Every bundle written before it is admitted and drawn as before (`admit.test.ts` keeps one). (3) Rule (3) cannot be kept by the letter for a new member, as for
// `keywords`: admission never refused a member it does not know, so a host that predates it admits a bundle that has the hook and never calls it, and a contributor's entry that tests one of the facts is not listed there, never listed wrong. The host that ships it refuses a hook that is not a function by name.
//
// The menus of a list and of a custom page (EX7b) are minor, on the terms of the sidebar's outlet context: `ListPageDefinition` gains TWO NEW optional members, `rowMenu` (the page's own items for a row's menu) and `rowOutlet` (the extension point of a row's menu and the row's facts for it), `ListPageViewV1` ONE,
// `headerMenuOutlet` (the point of the list's header menu), and a custom page's context ONE that the host fills in, `extensions`, whose `menu` makes the items of a menu the page registers itself from its own and what contributors offer for a point of the plugin's. (1) Nothing that exists is removed, renamed or
// given another meaning: a list with none of them draws every row as it did, a custom page that never reads `extensions` is as it was, and a list's header menu is the page's own. (2) Every bundle written before it is admitted and drawn as before (`admit.test.ts` keeps one). (3) Rule (3) cannot be kept by the letter
// for new members, as for `keywords`: admission never refused a member it does not know, so a host that predates them admits a bundle that has them and draws a list with no row menu and no contributed item in any header, which is the page's own menu or none, never a wrong one, and `extensions` is absent from a custom
// page's context, which a plugin that calls it tests for, as it tests for `setParams`. The host that ships them refuses a `rowMenu` or a `rowOutlet` that is not a function by name.
//
// A tab of a row's own detail page (EX7c) is minor, on the terms of `rowOutlet`: `ListPageDefinition` gains ONE NEW optional member, `rowDetail` (the detail page of a row's object, in the words of the link the row gives to it, with the key the page gives its object), and `DetailPageDefinition` ONE, `tabPoints` (the
// detail-tab points the page's view places, stated ahead of its data). (1) Nothing that exists is removed, renamed or given another meaning: a list without `rowDetail` offers a row no item that opens a tab, as it did, and a page without `tabPoints` is offered an item for any tab point of its owner. (2) Every bundle
// written before it is admitted and drawn as before. (3) Rule (3) cannot be kept by the letter for new members, as for `rowOutlet`: a host that predates them admits a bundle that has them and offers a row no item that opens a tab, never a wrong one. The host that ships them refuses a `rowDetail` that is not a function
// and `tabPoints` that is not a list of point IDs by name.
//
// What a contributed command says it was chosen for (EX13) is minor, on the terms of `rowOutlet`: `ListPageDefinition` gains ONE NEW optional member, `rowLabel` (what a person calls a row), and the `menu` of a custom page's `extensions` ONE NEW optional argument, `about` (what a person calls the card or row it is for). A detail, an
// overview and a list page need none: the host says the page's own heading or title. (1) Nothing that exists is removed, renamed or given another meaning: a list without `rowLabel`, and a call of `menu` without `about`, are as they were, except that the key of a scope, which the question and the result of a command used to
// say, is no longer said for it is no name (a command chosen in a row of such a list says no row). (2) Every bundle written before it is admitted and drawn as before. (3) Rule (3) cannot be kept by the letter for new members, as for `rowOutlet`: a host that predates them admits a bundle that has them and says the key, as it
// did. The host that ships them refuses a `rowLabel` that is not a function by name.
//
// The open verbs of a custom page (LH1) are minor, on the terms of the landing's seams (KL7): `ConnectionOpenOptionsV1` gains ONE NEW optional member, `newWindow`, and a custom page's context TWO that the host fills in, `openPage` and `settings`. (1) Nothing that exists is removed, renamed or given another
// meaning: an open that says no `newWindow` is what it was, and a page that never reads the two members is as it was. (2) Every bundle written before it is admitted and drawn as before (`admit.test.ts` keeps one). (3) Rule (3) cannot be kept by the letter for new members, as for `setParams`: admission never
// refused a member it does not know, so a host that predates them reads `newTab` alone and leaves `openPage` and `settings` absent from the Body's context, which a plugin that uses them tests for, as it tests for `setParams` (`newWindow` has no member of its own to test for: a host that has it has `openPage` as
// well, so a plugin that offers a new window offers it where `context.openPage` is there). The two members are for a person's action (a press, a menu item), where the kit's `Link` cannot be put, and name no plugin: the host binds them to the plugin whose page calls, so a page opens a page of its own plugin and
// the Settings page of its own plugin, and no other. A contributor never reaches them (decision A29): a contributed view is given its `input` (and `related`), a card and an information item their input and a signal, and a command its `CommandContextV1` (`signal`, `openPage` for the contributor's own pages, in the
// background, and `copyText`); the page context is made in one place, for the owner's Body. `openPage` is bounded as a command's is (at most 16 parameters, each name and value at most 1,024 characters) and opens at most 8 new tabs from one page in any second: a page that loops opens a handful and is told once in the console, and a call beyond either bound is ignored.
//
// A plugin's own saved data (LH2) is minor, and it is not a member of the contribution: it is a NEW NAME of the curated runtime entry a bundle imports, `pluginData({ pluginID, key })` of `@omniviewdev/runtime/ui/v2`, which gives a store of one JSON value under a key of the
// plugin's own saved data in the host (`{ subscribe, getSnapshot, swap, refresh }`: read on the first subscriber, written by compare-and-swap on the revision that was read, and read again when the host tells every window `plugin/data/changed` or the events connection comes back). (1) Nothing that exists is
// removed, renamed or given another meaning: the entry has one name more, and the host's data service, which the store is made of, has no new method (its `CompareAndSwap` refuses a value over 8 MiB of compact JSON, a limit of the host's own that is far above the 512 KiB the store refuses at before it asks, because the previous UI's functional updates write through it; `Set` is not bounded). (2) Every bundle written before
// it is admitted and drawn as before: a bundle that never imports the name is unchanged. (3) Rule (3) turns round, as for `ctx.panel`: there is nothing in the artifact for an older admission to refuse, and a host that predates the name has an entry without it, so a plugin that needs it tests for it
// (`typeof pluginData === 'function'`) and hides what depends on it, and is never drawn wrong. A contributor never has it: the entry the host links for extension contributors leaves the name out, and a contributor's build is refused for importing it by name. Any plugin's code can
// name another plugin's ID, because the host's data service does not check who asks: accepted, and minimisation only (R10, docs/ui-next/decisions.md). The event is told to every window and session of the host: any code there can see THAT a plugin wrote a key, and when, and never the value (it holds none).
//
// The quick view of a custom page (LH4c) is minor, on the terms of the open verbs (LH1): `CustomPageContextV1` gains ONE NEW optional member that the host fills in, `inspector`, and `InspectRecordV1` is the data it takes. (1) Nothing that exists is removed, renamed or given another meaning. (2) Every bundle written before it is admitted and
// drawn as before (`admit.test.ts` keeps one). (3) Rule (3) cannot be kept by the letter, as for `openPage`: admission never refused a member it does not know, so a host that predates it leaves `inspector` absent from the Body's context, which a plugin that offers a quick view tests for. `inspector.show(record)` draws the record in the window's
// right region, beside the page (`ShellRegistration.inspector`, LH4b), on the kit's `InspectorPanel`; `show(null)` takes it away. ADMISSION comes first (`InspectRecordV1` says the bounds): a record that fails, or that the host cannot read at all (a getter that throws), is REFUSED whole with one line in the console (`[plugins] <plugin> page <page>: inspector.show was refused: <why>`), nothing is drawn,
// and the record on screen is dropped with it, so the region never says more than the page's last call. A new record replaces the old in place (the region is not drawn again and the focus does not move). LIFECYCLE, written once: the host drops the quick view, and does NOT call `onClose`, when the page calls `show(null)`, when a record is refused, and when the page, its connection or its tab changes
// (a hidden page holds none, a page drawn again starts with none, and a change of the page's parameters alone keeps it). `onClose` means the PERSON closed it (its Close, Escape inside it, or a window narrower than 1,024 px that cannot draw it): the host drops it first and then calls it. A page that keeps something open therefore mirrors that state in a `useEffect` that calls `show(record)` whenever it is on
// screen with something open (so the view is back after a tab switch, and again once a refused record is fixed), and sets its state from `onClose`. The functions in a record are the page's own: the host contains them (one that throws is said in the console and harms nothing) and holds them to the page that made them, as `setParams` is, so a call from a page that left the screen is refused and a record's
// functions are called only while it is the one on screen. A contributor never has the member (decision A29): the page context is made in one place, `CustomContribution`, for the owner's Body. Not built: a quick view of a list row, a point for peers to add a section, and any saved open state.
//
// The quick view's room (LH7) is minor, on the terms of the quick view's own paragraph above: `inspector` gains ONE NEW optional member, `hasRoom()`, which answers whether the window is wide enough to draw the region NOW (1,024 px or more: below it the host draws nothing and calls `onClose` at once). It is a read, not a subscription: a page asks when it builds what it offers (a row's menu, a press) and hides its quick view item, or says why, when the answer is false.
// (1) Nothing is removed, renamed or given another meaning. (2) Every bundle written before it is drawn as before. (3) A host that predates it leaves `hasRoom` absent, which a page that asks tests for (`inspector?.hasRoom?.() ?? true`): it is never drawn wrong, for `show` still draws nothing in a window that cannot hold the region.
//
// The rename verb (LH3b) is minor, on the terms of the open verbs (LH1): `ConnectionsHostV1` gains ONE NEW optional member, `rename`. Nothing that exists is removed, renamed or given another meaning (`ConnectionV1.name` is still what a person reads: the name a person gave the connection when one did), and every bundle written before it is admitted and drawn as before (`admit.test.ts` keeps one).
// Rule (3) cannot be kept by the letter, as for `openPage`: a host that predates it leaves `rename` absent from the handle, which a plugin that offers a name field tests for (`typeof context.connections.rename === 'function'`) and hides the field when it is absent.
// `rename(key, name)` is answered as every verb of the handle is, `{ ok: true }` or `{ ok: false, reason }` in a sentence and never a rejection. The host binds it to the plugin whose handle the page was given, so a page names a connection of its own plugin and of no other; like the other verbs it is not held to the page that made it. The name is the person's text and the host decides what it may be
// (one line of at most 120 characters, with no tabs, line breaks or invisible formatting characters). It keeps it for the connection, across restarts, and says it wherever it says that connection, in every window and with no reload (the view's `name`, Home, the palette, the scope lane's picker, the face of every tab, the status bar's path and an overview's heading); what the source says of the connection
// (data, labels, description) goes on following the source, and a started client stays started. An empty `name` gives the source's own name back. A refusal answers the host's own sentence ("A connection name is 120 characters at most.", "<plugin> is restarting; try again in a moment."), which the page shows as it is: it changes nothing and tells no window.
// The answer comes once the window's list was read again, as long as that read takes; a read that fails leaves the view as it was and the answer is still ok. The host draws no dialog: the plugin draws its own field.
//
// The identity of a connection: `ConnectionV1` gains one optional member, `identity`, which a page hands to the kit's part that names the connection (`connectionIdentity` of `@omniviewdev/runtime/ui/v2` makes one where a page has only the key and the name); `ConnectionsHostV1` gains two optional members, `editIdentity` and `offerTone`; `ShellTreeNode`, `ShellScopeFace` and `InspectRecordV1` gain `identity`. A colour that is offered stands under every visual rule and under what a person chooses. Nothing
// that exists is removed or given another meaning: `connectionVisualKey` and the forms of the kit's `Avatar` without an `identity` are deprecated and draw as before (MIGRATING.md). The host makes the letters and the colour of a connection and keeps what a person chose.
//
// The source's name (LH8) is minor, on the terms of the rename verb: `ConnectionV1` gains ONE NEW optional member, `sourceName`, the name the connection's source gave it, present only while a person's own name is `name`. (1) Nothing that exists is removed, renamed or given another meaning: `name` is still what a person reads. (2) Every bundle written before it is admitted and drawn as before.
// (3) Rule (3) cannot be kept by the letter, as for `rename`: a host that predates it leaves `sourceName` absent, which a name field tests for. It is absent for a connection nobody named and once the name is given back (`rename(key, '')`), is cut as a name is (200 characters) and follows the source. The host tells it to the page of the connection's own plugin and to no other, and to no contributor, the MCP relay, the console or a log.
//
// The subject of a page (LH8) is minor, on the same terms: `CustomPageV1` gains ONE NEW optional member, `subject`, the name of the route parameter that holds the key of the one connection of THIS plugin that a page of scope `plugin` is about (a connection's settings, opened with `openPage({ page, params: { id: key } })`). (1) A page that declares none is described as it was. (2) Every bundle written before it is admitted and drawn as before.
// (3) Admission refuses a `subject` that is not a non-empty string, by name; a host that predates it draws every tab of the page alike, as the page was. The host says the connection by its NAME (never the key) in the tab (the qualifier of tabs that read alike), the status bar's path and the palette's tab row, from its own live list: a rename changes them with no reload and no call of the page, a saved tab shows its last name until the list has the connection, and a route
// that names no connection of this plugin says none. The name goes to the window's tabs and to no one else: not another plugin, a contributor, the console or a log.
//
// The scope a person chooses (SC1) is minor, on the terms of the connection marker: the contribution gains ONE NEW optional member, `scopes` (the dimensions of the plugin's resources that a person narrows a connection by, in the plugin's words), `ContextV1` ONE that the HOST fills in, `scope` (what is chosen
// in the connection the page is read in: the one its route names, else the plugin's only connection), and a FACE of the scope lane TWO, `dimension` (the face is the control of that dimension: the host writes its text and gives it a picker) and `cue`. (1) Nothing that exists is removed, renamed or given another meaning: a face with no `dimension` is drawn as the plugin says
// it. (2) Every bundle written before it is admitted and drawn as before. (3) A host that predates it draws the face's own `text` and fills in no `scope`: a plugin that reads an absent `scope` as every value is what it was. The host holds the choice for a connection, in every tab of the window, and reads the
// values of a dimension from the plugin's backend itself (the SDK's scope values), so a plugin draws no picker and keeps no choice. The host never tells an empty `oneOf`: nothing chosen is `any`.
//
// The prefetch hook (P1) is minor, on the terms of the optional members above: EVERY kind of page (`list`, `filter-list`, `detail`, `overview`, `custom`) gains ONE NEW optional member, `usePrefetch(context)`, a read-only warm-up of what the page's `usePage` (a custom page's Body) will read. The host mounts it, in a slot that draws nothing and inside its own error boundary, while a person shows intent to open the page (the pointer rests on its sidebar entry or a link, the keyboard focuses one, a palette row is highlighted) and unmounts it whenever it likes: at most two at once, two seconds after the intent ends, at once when the page opens. The plugin warms by calling the same data hooks `usePage` calls, with the same arguments, so that the keys, reference counts and cancellation are the page's own and the click finds what was read. It must not connect, record, publish counts, open sessions or write, and it draws nothing. It gets the context the page would get, minus `panel`, `history` and `deleteResources`. (1) Nothing that exists is removed, renamed or given another meaning. (2) Every bundle written before it is admitted and drawn as before (`admit.test.ts` keeps one such bundle). (3) Rule (3) cannot be kept by the letter, as for `panel`: a host that predates it admits a bundle that has one and never calls it, which merely means it does not prefetch; the member changes nothing a page draws. Admission refuses a `usePrefetch` that is present and not a function, by name.
//
// The target menus of a header command (action-target-menus) are minor, on the terms of the subject of a page: the commands of a page's header (`ListPageDefinition.commands`, `DetailView.commands`, the kit's `PageHeaderCommands`) gain ONE NEW optional member of a command, `menu`, and an entry of their overflow menu a second form, `items`.
// A command that acts on one of several targets (a feed or a console of one of several workers) gives them as `menu`, the kit Menu's items: groups under a label, a glyph, a state text as `metadata` and, for a target that cannot be used, `disabled` as the reason (its tip, read as its description). Its button is then a menu button, a chevron after its label, and a
// press opens the targets where it called `onSelect`; the target that is chosen runs its own `onSelect`, which the host guards as it guards a command's (a throw or a rejection is the plugin's failure notice, with a way to ask for the same target again). A command with a `disabledReason` keeps its chevron and opens nothing. An overflow entry with `items` and no `onSelect`
// opens a submenu of them, and a secondary command beyond the two that are drawn, if it has a `menu`, goes into the overflow menu as such an entry. (1) Nothing that exists is removed, renamed or given another meaning: a command with no `menu`, or an empty one, is the button it was, an entry with an `onSelect` is the entry it was, and `onSelect` stays required of a command
// (it is what a command with no targets does). (2) Every bundle written before it is admitted and drawn as before: the host reads no header command at admission (a hook answers its commands anew on every render), and the kit's `PageHeader.test.tsx` and `pageFailures.test.ts` keep commands with no target. (3) Rule (3) cannot be kept by the letter for new members, as for `keywords`: admission never refused
// a member it does not know, so a host that predates them admits a bundle that uses them. It draws a command that has a `menu` as the plain button that calls its `onSelect` (a plugin gives such a command the `onSelect` that is right when no target is chosen, or one that does nothing), and an entry with `items` as an entry that has nothing to run, so that choosing it is an error
// (the failure notice, where the host guards the page's commands) and never another action. The host that ships them opens a menu of targets through the window's `MenuHost`, as the overflow menu is opened, and keeps it open while the header is of the same page or object: its targets are drawn again as the newest view has them (a target's label, glyph, state text or availability), and the one that is chosen runs that view's `onSelect`, or nothing where the newest view no longer offers it.
//
// The title of a resource shell's tab (action-target-menus) is minor, on the terms of the target menus: `ResourceShellRequestV1` gains ONE NEW optional member, `title`, what the session's tab is called. A resource that a shell opens in one place of several (a worker of one item) is named by its owner for that place, in the form a log
// session of one place has (`orders-api/app`), where the host's own name for the tab, the resource's id, made two such shells one name told apart only as twins (`orders-api`, `orders-api (2)`). (1) Nothing that exists is removed, renamed or given another meaning: a request with no `title` is named by the resource's id as it was, and the title is no
// selector, no part of the locator a session's menu is checked against and not told to the producer. (2) Every bundle written before it is admitted and drawn as before: admission reads no shell request (a plugin makes one when a person asks for a shell), and a bundle that never gives a `title` opens the tab it did. (3) Rule (3) turns round here, as
// for `ctx.panel`: a host that predates the member reads a request of three members and refuses one that has a fourth (`This resource shell is unavailable.`), so a bundle that gives a `title` opens no shell there and never one that is named otherwise than it asked; the handle has no member to test for, so a plugin gives `title` to the host it was built
// for. The host that ships it gives the text the bounds the panel gives every title (its text gate, 200 characters), takes an empty or blank one as none, refuses one that is not text before anything starts, numbers two sessions of one name as twins as it always did, and keeps the name the person saw in the saved panel, so a restored window shows the same tab.
//
// What a plugin's own pages read and write of each connection's settings (LH5) is minor, on the terms of the open verbs (LH1): `ContextV1` gains ONE NEW optional member that the HOST fills in, `settings`, with ONE member, `connection` (`ConnectionSettingsV1`: `read`, `write`, `resetAll` and `subscribe`), and a custom page's `settings` holds it beside `open`. (1) Nothing that exists is removed, renamed or given another meaning. (2) Every bundle written before it is admitted and drawn as before. (3) Rule (3) cannot be kept by the letter, as for `openPage`: a host that predates it leaves `settings.connection` absent, which a page that draws a connection's settings tests for.
// It is the OWNER's: a detail page and a custom page have it, and a contributor, a list page, an overview and a sidebar never do (decision A29). The host binds it to the plugin whose page it is, so a page names a connection of its own plugin and of no other (a key that is not one of its connections in this window is answered `failed`). A refusal is an answer and never a rejection: `invalid` has the plugin's own words for each setting it refused (at most 16, each cut to 256 characters) and changes nothing; `corrupt` is stored values the host cannot read, which only `resetAll` clears, and it empties EVERY connection's values of the plugin, which a page says where it asks. `write` with `clearAll: true` clears every value ONE connection holds, those the plugin no longer uses too, which `clear` cannot name.
// A plugin that ran in this session and has stopped answers from the host's store with `running: false`, and one that has not run in it is `notRunning`; a `value` is in effect only while `running` and `inSync`. An integer or a float is its DIGITS, a string (`'9007199254740993'`), because a page's JSON.parse rounds it. `subscribe` takes no key, for the events are the plugin's: it calls its listener in every window after a change of the plugin's settings, of either level, when the plugin starts, stops or falls out of or into step with its stored values, and when the window's connection to the host's events comes back (a change may have gone by while it was down), and tells nothing of what changed; a listener that throws does not stop the others. What it reads is the person's own and goes nowhere else: not to another plugin, a contributor's facts, the console or a log.
//
// Asking the person for a folder is minor, on the terms of the open verbs (LH1): a custom page's `settings` gains ONE NEW optional member that the HOST fills in, `pickFolder`. (1) Nothing that exists is removed, renamed or given another meaning. (2) Every bundle written before it is admitted and drawn as before. (3) A host that predates it leaves
// the member absent, which a plugin that uses it tests for. It names a setting of the page's own plugin and of no other, and it answers what came of it, never a path.
//
// Stopping a run is minor, on the same terms: a custom page's context gains ONE NEW optional member that the HOST fills in, `stopRun`. It names a run of the page's own plugin, in the page's connection, on one object or, by its id, on one type, and it stops nothing that the person cannot stop in Activity: the host asks its question first, as it does there.
//
// Taking back a start is minor, on the terms of the open verbs (LH1): `ConnectionsHostV1` gains ONE NEW optional member that the HOST fills in, `cancel`, and a start that waits for a login is told in `word` without `busy`, which a page would draw over it.
//
// `reread` of a failed source (`ListSourceState`, `DetailState`) is minor: an optional member that an older host ignores. A host that has it never calls the `retry` of a source that gives `reread` by itself, which the runtime tells a plugin by
// `useConnectionReadiness().retryByPress`: where that is absent, a page's `retry` must not start a connection, for the host calls it when a login ends.
//
// Confirmed resource deletion adds optional members only. An older host leaves `context.deleteResources` absent and ignores list and detail answers about deletion. The host binds the action to the owner's current page and connection, asks before sending any mutation, and reports each outcome. Acceptance does not mean the resource disappeared.
//
// The log feed of a set of sources (LOGS-MS S4b) is minor, on the terms of the panel handle: what a plugin hands over to `ctx.panel.logs.open` says more, and every member it says it with is NEW and optional. `LogFeedSourceV1` gains `label`, `state`, `message`, `replay`, `selected`, `pinned`, `waitingReason` and `code`;
// `LogFeedSnapshotV1` gains `dimensions`, `summary`, `options`, `stalled` and `endMessage`; `LogFeedV1` gains `sources`, the calls that page the feed's catalog and change which of its sources stream (`list`, `facetValues`, `select`); and `LogTargetV1.open` takes an optional argument, the options the host reopens
// the target with (`selection`, `limit`, `since`, `previous`). (1) Nothing that exists is removed, renamed or given another meaning: a feed written before them (a feed over lines a plugin made itself) is still a `LogFeedV1`, and a target whose `open` takes no parameter is still a `LogTargetV1` (`contract/logFeedSources.test.ts`
// proves both with the compiler, beside the proof that `openLogSession`'s session is the widened feed as it is). (2) Every bundle written before them is admitted and drawn as before, but for the one thing the host now does with a member
// that was always there: a feed that lists several sources and has no `sources` is drawn with the view-only filter in the log's filter row, where the reader hides sources in the log and the plugin is asked for nothing, which it was not
// drawn with before; a feed that lists no source and says no summary has no strip, as before. (3) Rule (3) turns round, as for `ctx.panel`: the members are in no artifact, a host that predates them never reads them, and a plugin that uses them has a feed that such a host draws as the feed it always drew (the lines, and the sources it lists). The host reads every word of them as the plugin
// wrote it and invents none: it has no vocabulary of what a source is.
//
// Why a log feed goes on trying (`LogFeedSnapshotV1.retrying`) is minor: a NEW and optional member. A feed without it is drawn as before, and a host that predates it never reads it.
//
// The graph of the plugin's own connections is `ContextV1.graph` (`GraphHostV1`, declared in the runtime's entry), a member that the HOST fills in on every page: a host that predates it leaves it absent, so a plugin tests for it. It REPLACES the `history` member of
// the context, which is gone: a bundle that reads that finds it absent, as on a host with no history, and offers no view of it (docs/graph/MIGRATING.md has the member table). Its requests name the connection, and the resource where a read is about one, as the hub's reads do, and the host refuses any plugin's but the page's. It reads and never writes,
// and holds no statement of the history's own language: a statement is the host's. A page follows what changes through `useBinding({ source: 'graph' })`.
//
// What a page reads of its own checks' findings (C4 PR 9) is minor, on the terms of the panel handle: `ContextV1` gains ONE NEW optional member that the HOST fills in on a list, detail, overview and custom page, `findings` (`FindingsHostV1`, declared in the
// runtime's entry and read with its `useFindings`). (1) Nothing that exists is removed, renamed or given another meaning. (2) Every bundle written before it is admitted and drawn as before. (3) A host that predates it leaves the member absent, which
// `useFindings` answers as `unavailable`, never as no findings; its entry has no `useFindings` either, so a plugin tests for the name. It reads and never writes, holds no evidence and answers for the plugin's own objects and checks alone.
//
// `DetailView.extraTabs` is minor, on the terms of the panel handle: (1) nothing that exists is removed, renamed or given another meaning; (2) a view with no `extraTabs` has the tabs its definition names; (3) a host that predates it never reads it and draws the
// strip of the definition. What `extraTabs` is for, and how a tab that is not in the definition is selected and restored, is written at `DetailView.extraTabs`.
//
// The figures of a list and of an Overview (pages-summary) are minor, on the terms of the panel handle: `ListPageViewV1` gains ONE NEW optional member, `summary` (`ListSummaryV1`: the kit's `StatStrip` items and a `StackBar` with its key, which
// the page's hook computes from the rows it lists), and `DetailSection` TWO NEW kinds, `stats` (`DetailStatsSection`, a `StatStrip`) and `bar` (`DetailBarSection`, a `StackBar` with its key). (1) Nothing that exists is removed, renamed or given
// another meaning: a list whose hook answers no `summary` is drawn as it was, and the four kinds of section that were there are what they were. (2) Every bundle written before them is admitted and drawn as before: admission reads neither a hook's
// answer nor its sections (`ListPage.summary.test.tsx` keeps a list with no summary, and `DetailPage.sections.test.tsx` the sections it had). (3) Rule (3) turns round, as for `ctx.panel`: the members are in no artifact, so a host that predates them
// draws the list without its summary and leaves out a section of a kind it does not know (`hasContent`: nothing to show, not a crash), never a wrong figure. The host that ships them draws the summary between the list's page header and its toolbar,
// only once the source has rows or has listed them all, and for a structured list only while its rows are readable (it draws no figure from rows that nothing vouches for); it says "Of the N <nouns> loaded so far" under it while the set is not whole,
// and holds it in a boundary of its own, so a summary that cannot be drawn takes nothing else with it. It draws a `stats` or a `bar` section in the kit's section card, as it draws the others, in either column.
//
// The charts of an Overview (kit wave B) are minor, on the terms of the figures: `DetailSection` gains TWO NEW kinds, `chart` (`DetailChartSection`, the kit's `LineChart`) and `donut` (`DetailDonutSection`, the kit's `Donut` with its key).
// (1) Nothing that exists is removed, renamed or given another meaning: the six kinds of section that were there are what they were. (2) Every bundle written before them is admitted and drawn as before: admission reads no section
// (`DetailPage.sections.test.tsx` keeps the sections it had). (3) Rule (3) turns round, as for `stats` and `bar`: the kinds are in no artifact, so a host that predates them leaves out a section of a kind it does not know (`hasContent`:
// nothing to show, not a crash), never a wrong figure. The host that ships them draws a `chart` or a `donut` section in the kit's section card, as it draws the others, in either column, and leaves out one with no series or no parts.
//
// The buckets of an Overview (VIS-09) are minor, on the terms of the charts: `DetailSection` gains ONE NEW kind, `buckets` (`DetailBucketsSection`, the kit's `BarChart`). (1) Nothing that exists is removed, renamed or given another meaning. (2) Every bundle written before it is
// admitted and drawn as before. (3) Rule (3) turns round, as for `chart`: a host that predates the kind leaves the section out, never a wrong figure. That is why it is a kind and not a member of `chart`, which such a host would draw as a line through amounts that are not a level. With it the host bounds the series
// and the points of a `chart` section, as it bounds the rows of the others: what is within the bounds is drawn as before, and a section that is cut says so.
//
// The events of an Overview (VIS-07) are minor, on the terms of the charts: the typed content of a tab gains ONE NEW optional member, `events` (`DetailEvent`), which its charts draw. (1) Nothing that exists is removed, renamed or given another meaning. (2) Every bundle written before it is admitted
// and drawn as before. (3) Rule (3) turns round, as for `extraTabs`: a host that predates it never reads it and draws the charts without the events.
//
// The graph of a tab is minor, on the terms of the charts: `DetailTabContent` gains ONE NEW kind, `graph`, which says how far to follow the relationships of the page's own object and leaves the reading, the drawing and what is said of both to the host. (1) Nothing that exists is removed, renamed or given another
// meaning. (2) Every bundle written before it is admitted and drawn as before. (3) Admission does not read a view, which a hook answers at run time, so a host that predates the kind is not refused by it: it draws the tab with nothing in it. A plugin that offers one asks for a host that has it (`min_ide_version`).
//
// The meters of an Overview are minor, on the terms of the figures: `DetailSection` gains ONE NEW kind, `meters` (`DetailMetersSection`, the kit's `MeterStrip`). (1) Nothing that exists is removed, renamed or given another meaning. (2) Every
// bundle written before it is admitted and drawn as before. (3) Rule (3) turns round, as for `stats`: the kind is in no artifact, so a host that predates it leaves such a section out (`hasContent`), never a wrong figure; a plugin that states it
// in place of another raises the least host version it installs on. The host that ships it draws the section in the kit's section card, in either column, and leaves out one with no items.
//
// The object of a custom page is minor, on the terms of the subject of a page (LH8): `CustomPageV1` gains ONE NEW optional member, `definition`, the `kind`, `tile`, `identity` and `list` of a detail page's definition, for a page of scope `connection` that the plugin draws itself and that is the page of ONE object. (1) Nothing that exists is removed, renamed or given another meaning: a page that declares none is described by its `title` and `icon` as it was.
// (2) Every bundle written before it is admitted and drawn as before (`admit.test.ts` keeps one). (3) Rule (3) cannot be kept by the letter, as for `subject`: admission never refused a member it does not know, so a host that predates it admits the page and calls each of its tabs by `title`, which is why `title` and `icon` stay required. A host that has it gives the page what a detail page has from its route: the tab `{name} · {Kind}` with the
// shortest qualifier and the type's glyph, the path with a link to the list, and the list's entry current in the sidebar; a connection chosen on the tab opens the list there, because the object is the old connection's. The Body, its layout, `setParams` and the page's key are as they were: a change of the parameters that `identity` does not name changes nothing the host says. `list.page` may name a custom page of scope `connection` that names no object. The page
// claims no resource type (`resourceType` stays a detail page's), and has no typed sections, contributed tabs or Relationships.
// A chart's points are `{ timeMs, value }`, a `null` value a gap.
//
// The rows of a key-value, list and table section are cells (V4 PR 4) and the one contract break of this version that is NOT given a `contributionV2`: the owner decided (Roadmap 2026, V4-11) that until the contract is snapshotted a break that moves every caller in one effort is allowed, with an entry in
// `docs/views/MIGRATING.md` instead of a second export. `DetailKvSection.rows` are `DetailKvRow` (`cell`, no `value` or `mono`), `DetailListSection.rows` are `DetailListRow` (`title` and `meta` are cells, `lead` is a `status` or `finding` cell, `to` is a `LinkTarget`, no `icon`, `aside` or `onActivate`),
// `DetailTableSection.columns` are `DetailTableColumn` (`cell` returns a `Cell`, `keepEnd` is kept; no `fit`, `sortKey` or `text`), and `DetailView` gains `layer`. A host from before this change misdraws a bundle written for it (its cells are not what that host's kit reads), and one from after it draws an older bundle's
// values as the dash, so a plugin and the host it is built against are updated together.
//
// The columns a person chose for a custom page's tables (TC6b) are minor, on the terms of the open verbs (LH1): `CustomPageContextV1` gains ONE NEW optional member that the HOST fills in, `columns` (`ColumnLayoutsHostV1`), and the types of what it hands over are NEW. (1) Nothing that exists is removed, renamed or given another
// meaning. (2) Every bundle written before it is admitted and drawn as before (`admit.test.ts` keeps one). (3) Rule (3) cannot be kept by the letter, as for `openPage`: admission never refused a member it does not know, so a host that predates it leaves `columns` absent from the Body's context, which a page that offers its table's columns
// to the person tests for: where it is absent the page draws the columns it declares, with no chooser and no resize, as it did. `columns` is the plugin's own store of those choices, the one its list pages draw from and write to (the plugin's view of the window's layout document, one list for each SCOPE: the exact type a table shows, as the key of its
// visual (`typeVisualKey`, at most 1,024 bytes), else a name of the page's own, `page:<page id>` for the only table of a page), as an external store: the page reads its table's choice with `useSyncExternalStore(columns.subscribe, () => columns.snapshot(scope))`, draws the kit's `DataView` or `DataTable` with the snapshot's `layout` and `columns.writer(scope)` as
// `layout` and `onLayoutChange`, and the kit's `ColumnChooser` with the same two. It is drawn again only for a change of THAT scope's choice: another list's change, a remote write that leaves this list as it was and the echo of this window's own write give the same snapshot object. A choice is applied in the call that makes it (the listeners are told before
// the writer returns, which the table's resize asks of its owner), shown from then on, and written once for each burst of choices, 300 ms after the last, and at once when the page is hidden; the write is a compare-and-swap over a document that keeps every other list as it was read. Nothing is written before the host has read what it holds, or over a document of another
// build, and `writable` says so: while it is false the writer does nothing and the page offers no change. While the host's first read is out, `waiting()` is true, for at most 150 ms: a page that applies the choices holds the first draw of its table until it is false, so that its columns are the person's from the first frame, and draws the columns it declares
// when the host did not answer in time (the answer is applied when it comes). `unreadable()` is true when the host cannot read the choices (its read failed, or it holds a document of another build): the page draws the columns it declares and says why it offers no change. The handle is bound to the plugin whose page it is given to, so a page reads and writes
// the choices of its own plugin's lists and of no other's, and it is the same object for as long as the page is drawn. It has no way to start, stop or write out the store, which are the window's. A contributor never has it (decision A29): the page context is made in one place, `CustomContribution`, for the owner's Body.
//
// The panes of a sidebar are minor, on the terms of the object of a custom page: `SidebarV1` gains TWO NEW optional members, `panes`, more trees under the main one, as many as the plugin has, and `usePanes`, those that are known only at run time. (1) Nothing that exists is removed, renamed or given another meaning: a sidebar without it is drawn as it was, with no pane around its tree.
// (2) Every bundle written before it is admitted and drawn as before (`admit.test.ts` keeps one). (3) Rule (3) cannot be kept by the letter, as for `definition`: admission never refused a member it does not know, so a host that predates it draws the main tree alone, and what a plugin has in a pane cannot be reached from its sidebar there. A
// plugin that moves entries to a pane raises the least host version it installs on. The host that ships it refuses malformed panes by name.
//
// The parameters that name a page are minor, on the terms of the object of a custom page: `CustomPageV1` gains ONE NEW optional member, `pageParams`. (1) Nothing that exists is removed, renamed or given another meaning. (2) Every bundle written before it is admitted and drawn as before (`admit.test.ts` keeps one).
// (3) Rule (3) cannot be kept by the letter, as for `definition`: admission never refused a member it does not know, so a host that predates it goes to the tab that shows the target for every press, as it did. The host that ships it refuses a malformed one by name.
//
// The panel of a list is minor, on the terms of the panel handle: `ListPageViewV1` (so `ListFilterPageViewV1` too) gains FIVE NEW optional members, `panel` (as `DetailView.panel`), `commands` (as `DetailView.commands`, over the definition's member by member),
// `current`, `onOpenRow` and `unsaved` (as `DetailPageViewV1.unsaved`). (1) Nothing that exists is removed, renamed or given another meaning. (2) Every bundle written before them is admitted and drawn as before. (3) A host that predates them never reads them: it draws the list
// with no panel and no current row, with the definition's commands, and marks no tab.
//
// The lead, groups and cards of a list are minor, on the terms of the panel handle: `ListPageViewV1` gains ONE NEW optional member, `lead`, and `ListPageDefinition` TWO, `groups` and `cards`. (1) Nothing that exists is removed, renamed or given another meaning. (2) Every bundle
// written before them is admitted and drawn as before. (3) A host that predates them never reads them: it draws a flat table with no lead.
//
// Everything a plugin may use at run time is on the host's shared module list: React, the kit and, with the curated runtime entry, the
// data hooks. A contribution is plain data and functions; it never reaches into the shell's DOM and never imports the host.

/**
 * A node of the sidebar's tree: an entry (a leaf) or a group (it has `children`). A leaf opens one PLACE; by default it is the page whose key is the leaf's `id`, and (KL5) a leaf says another place with one of two targets: a page with the
 * route parameters it is opened with (`page` and `params`), or one of the plugin's connections (`connection`). `connection` with `page` is that page in that connection, for an entry a hook answers. With `params` and no `page` it is not a leaf the window can open, and it is left out. A group opens
 * nothing, whatever it names: it only expands (a group that both opens a place and expands is not built).
 *
 * Which leaf is selected is a question of place: the leaf whose page and `params` are those of the page on screen is, and where none has the very parameters of the page on screen, the leaf of that page that names none (a page opened with a parameter nobody
 * listed, and an object's page, whose list is selected: a detail page's parameters are its object's). A leaf that opens a connection is never selected.
 *
 * A leaf that a hook answers may open the page of one object (a detail page, or a custom page with a `definition`) when its `params` have the object's name and every facet of `definition.identity`; it is then current while that object is on screen. One whose `params` do not is
 * left out, and the plugin's author is told in the log, once. A leaf of the static skeleton opens no such page: admission refuses it. The object is one of the connection the tree is read in, unless the leaf names another with `connection`. Where the tree is read in none (a
 * page of scope `plugin`, or several connections and a route that names none) the leaf must name it, and is left out when it does not.
 *
 * `keywords` (C1e) are the other names the entry's page is known by, which its label does not say: the short name a tool gives the thing (`ws` for Workshops, `rk` for Racks), or its kind written out. The window's palette
 * finds the page by them as it finds it by its label: typed whole, a keyword ranks the page with an exact match on its label, and typed as the start of one, with a prefix of it; nothing of them is drawn. A keyword is
 * one word (no white space) of 1 to 32 characters; at most eight are read, and one that is not valid is left out with a problem for the plugin's author (`sidebarKeywords.ts`). The keywords of a group are not read.
 *
 * `expanded` (KL7, from the shell's tree node) is a group's way of saying it starts open: the tree opens it once, the first time it has the group on screen (when it mounts, when a later answer of the hook brings the group, or when the group comes into view inside one that was closed), and from then on
 * what the person did with it is theirs: a group they closed is not opened again by a later answer, nor by the tree coming back. Initial state only; only a group can say it, and only the value `true` does.
 */
export type SidebarNodeV1 = Omit<ShellTreeNode, 'children'> & {
  readonly keywords?: readonly string[] | undefined;
  /**
   * The page the leaf opens, a key of `pages`, when it is not the leaf's `id` (KL5): two leaves that open one page with different `params` cannot both be called by its key. Absent: the page whose key is the `id`. The page is opened in the connection of the tab
   * the entry is opened from, as a plain entry's is; a page that is read in no connection is read in none.
   */
  readonly page?: string | undefined;
  /**
   * The route parameters the leaf opens its page with (KL5), as text: what the page reads as `context.route.params`. A parameter that is empty is none. A parameter cannot be called `connection`: that is the connection a page is read in, which a leaf never names
   * (a leaf that opens a connection says so with `connection`). The page and these parameters are one place (a tab that shows it is shown, and the same place from another entry is the same tab).
   */
  readonly params?: Readonly<Record<string, string>> | undefined;
  /**
   * The key of one of the plugin's connections (KL5, `ConnectionV1.key`): the leaf opens it as `ConnectionsHostV1.open` does, the plugin's `home` in that connection, and the host starts the connection first when it is not connected (a leaf is pressed by a person: Enter, Space,
   * a click, and Command or Control with a click opens a tab in the background). A start that fails, and an open the window refuses, are told in the window's own notice, `Couldn't open <name>`, with the reason; nothing of the leaf changes. The keywords of such a leaf are not read, and it is no
   * row of the palette (the palette lists the connections itself).
   *
   * With `page`, in an entry that a hook answers: the connection that page is opened in, whatever the tab on screen is read in. It does not start the connection. The entry is current only in that connection. A page that is read in no connection has none to name.
   */
  readonly connection?: string | undefined;
  readonly children?: readonly SidebarNodeV1[];
};

/** What is chosen of one dimension (SC1): every value, or exactly these (at least one). A value is the plugin backend's own and may no longer exist: a read of it finds nothing. */
export type ScopeSelectionV1 =
  | { readonly dimension: string; readonly match: 'any' }
  | { readonly dimension: string; readonly match: 'oneOf'; readonly values: readonly string[] };

/**
 * A dimension a person narrows a connection by (SC1): a query dimension of the plugin's resource types whose values the plugin's backend lists. The words are the plugin's; the host draws the control and keeps the choice.
 */
export type ScopeDimensionV1 = {
  /** The dimension's name, as the plugin's resource types declare it. */
  readonly dimension: string;
  /** What the control is, read before its value and the picker's title ("Zones"). */
  readonly label: string;
  readonly icon: IconName;
  readonly words: {
    /** Every value ("All zones"). */
    readonly all: string;
    /** What several are called after their number ("zones": "3 zones"). */
    readonly other: string;
    /** What the picker's empty field says ("Search zones"). */
    readonly search: string;
    /** What the picker says when there is none ("No zones"). */
    readonly empty: string;
  };
  /** `one`: one value or every value. Absent or `many`: several. */
  readonly select?: 'many' | 'one' | undefined;
};

/**
 * Where the host asks a contribution to show itself. `connection` is the scope the user chose; it is absent until one is chosen. `params` are the route's other parameters, strings (`connection` is not repeated in them): empty for a list page's and an overview page's own hooks, the object's identity for a detail
 * page, a custom page's own parameters (`CustomPageContextV1.setParams` changes them), and, for the sidebar's hook (KL7), those of the route it is called for, whatever its page.
 */
export type RouteV1 = {
  /** A key of `ContributionV1.pages`. */
  readonly page: string;
  readonly connection?: string | undefined;
  readonly params: Readonly<Record<string, string>>;
};

/**
 * One observed resource to name in a deletion confirmation. Its label is never used to resolve the mutation target. The delete is of the object its `reference` names, at whatever version
 * it is by then: `expectedRevision` protects nothing. The window still refuses a target that states none.
 */
export type ResourceDeleteTargetV1 = {
  readonly reference: ResourceReference;
  readonly name: string;
  readonly kind: string;
  /** A human-readable qualifier when the name is not unique within the connection. */
  readonly scope?: string | undefined;
  readonly expectedRevision?: string | undefined;
};

/** What the host tells a contribution's hooks: which plugin it is (the id it is installed under), the route it is shown for and, on a host that has it, what the plugin may ask of the window's bottom panel. */
export type ContextV1 = {
  readonly plugin: string;
  readonly route: RouteV1;
  /** What the plugin asks of the bottom panel (P1b-3a). Absent on a host that predates it: a plugin that needs it tests for it. A hook and a command's callback both close over the context, so both reach it. */
  readonly panel?: PanelHostV1 | undefined;
  /** What a page reads of the graph of its plugin's own connections (`GraphHostV1`): the resources around a resource, its versions, what changed, what was observed, and the way to the Graph page. The hub answers every connection, recorded or not, and says in each answer what was not recorded. Absent on a host that predates it. */
  readonly graph?: GraphHostV1 | undefined;
  /** What a page reads of what its plugin's own checks found on its plugin's own resources (`FindingsHostV1`): read it with `useFindings`. A list, detail, overview and custom page is given it; a sidebar hook and `usePrefetch` are not. Absent on a host that predates it. */
  readonly findings?: FindingsHostV1 | undefined;
  /** What a detail or custom page asks of the settings of its own plugin (LH5): `connection`, the values each connection holds of the settings the plugin lets them override. A list page is given it too, for what its `layer` asks. Absent on a host that predates it, and on any other page. */
  readonly settings?: { readonly connection?: ConnectionSettingsV1 | undefined } | undefined;
  /** What the person chose in the connection the page is read in (SC1): the one its route names, else the plugin's only connection. One entry for each dimension of `ContributionV1.scopes`; the shape is a query scope's, so it is handed to a read as it is. Absent: a host that predates it, or a page that is read in no connection (its route names none and the plugin has not exactly one); read it as every value. */
  readonly scope?: readonly ScopeSelectionV1[] | undefined;
  /** From an action on a ready list or detail page only. Opens the host confirmation for exact, observed targets; never supplies a plugin or connection. Absent when the host cannot offer it. */
  readonly deleteResources?: ((targets: readonly ResourceDeleteTargetV1[]) => void) | undefined;
};

/**
 * How a page sits in the frame: the tab, the status bar's path and the scope lane. The page learns these from its data, so its hook returns them. The host passes them on to the tab model
 * (the tab's title and glyph, the status bar's crumbs) and to the shell (the lane); a tab is called `{name} · {Kind}` for an object, and a title is at most three words (ch16 S10, S17).
 */
export type FrameV1 = {
  /**
   * The tab's title and glyph. `visual` is the key of the visual of the object the page shows (`resourceVisualKey(record.addressKey)`), once the page has read it: the tab draws it over its glyph, as the page's header does, and keeps
   * it when the tab is restored. Absent: the glyph, or the type's visual when the page's definition names its type.
   */
  readonly tab: {
    readonly title: string;
    readonly icon: IconName;
    readonly visual?: string | undefined;
  };
  /** Root first; the last crumb is the page. */
  readonly path: readonly string[];
  /** At most two faces (ch16 S10). Absent or empty: no lane. */
  readonly scope?: readonly ShellScopeFace[];
};

/** A plugin command for the whole current selection of visible rows, independent of host Delete. */
export type ListSelectionActionV1<TRow> = Pick<
  PageHeaderCommand,
  'id' | 'label' | 'icon' | 'disabledReason' | 'busy'
> & {
  /** Called on invocation, with all the selected rows in the current list, or not at all. */
  readonly onSelect: (rows: readonly TRow[]) => void;
};

/**
 * The figures of a list (the mock's stat strip and capacity bar over a list): what its rows add up to, computed by the page's hook from the rows it lists. The host draws it between the page header and the toolbar once the source has rows or has
 * listed them all, and says under it "Of the N <nouns> loaded so far" while the set is not whole. A value that has not been read is absent, never a zero: the kit draws the dash of a missing value for it.
 */
export type ListSummaryV1 = {
  /** Values that sum the rows up ("Networks 7", "Addresses in use 37%"), drawn with the kit's `StatStrip`. */
  readonly stats?: readonly StatItem[] | undefined;
  /** The columns of `stats`, 2 to 6, which step down when the page is narrow. Default: as many as fit at 140 px each. */
  readonly columns?: 2 | 3 | 4 | 5 | 6 | undefined;
  /** The parts of the whole the rows make, in one bar with its key under it, drawn with the kit's `StackBar`. */
  readonly bar?:
    | {
        /** What the bar divides ("Capacity mix"): the start of its accessible name. */
        readonly label: string;
        /** The parts, in the order they are drawn. A part of zero has no segment and keeps its item of the key. */
        readonly parts: readonly StackBarPart[];
        /** The value of a full track. Default: the total of the parts, so that the bar is their proportions. */
        readonly max?: number | undefined;
        /** The key: on lines that wrap (`row`, the default) or one part a row with its figure at the end (`column`). */
        readonly legend?: 'row' | 'column' | undefined;
      }
    | undefined;
};

/** What a list page's data hook answers: the frame, and the rows with their state. The host draws both; the page reads no data layer. */
export type ListPageViewV1<TRow> = {
  readonly frame: FrameV1;
  readonly source: ListSource<TRow>;
  /**
   * The sheets and dialogs the page's row menus open, as `DetailView.layer` is of a detail page: mounted once beside the list, in a boundary of its own. A surface in the top layer takes no room. A host that predates it draws none, so a page offers an
   * item that needs it only once what it put here is mounted.
   */
  readonly layer?: ReactNode;
  /**
   * What the page draws between the page header and the figures and toolbar: lines of the creates that run, a notice. It takes no room while it is `null` or `undefined`, is in an error boundary of its own, and the list keeps its scroll, selection and focus
   * when it comes, changes or goes. An older host ignores this member.
   */
  readonly lead?: ReactNode;
  /** The figures of the list (pages-summary): what its rows add up to, drawn between the page header and the toolbar. An older host ignores this member. */
  readonly summary?: ListSummaryV1 | undefined;
  /**
   * One place in the list's page header (EX7b): its overflow menu, the same member as `DetailView.headerMenuOutlet`. The host adds what contributors offer for the point after the page's own items (`definition.commands.menu`), behind a separator, after the destructive ones too, and draws the menu for
   * them alone when the page has no item of its own. The page's scope key is its own page's. Absent: the header's menu is the page's own.
   */
  readonly headerMenuOutlet?: MenuOutlet | undefined;
  /**
   * What stands beside the list, at its end: the form or the quick view of one thing of the page (the kit's `InspectorPanel`), as `DetailView.panel` stands beside a page. Beside the list where the pane is wide (960 px), over its end where it is not.
   * The panel fills the height of the page and scrolls by itself. The page names it, holds it in a boundary of its own, gives it the focus when it opens (a field with `autoFocus` keeps it), and gives the focus back to where it was once a panel that held it
   * is gone. `onClose` is what its own Close does: the page calls it for an Escape pressed inside the panel that nothing in it took. The list keeps its scroll, selection and search when the panel opens, changes or closes. An older host ignores this member.
   */
  readonly panel?:
    | {
        readonly label: string;
        readonly content: ReactNode;
        readonly onClose?: (() => void) | undefined;
      }
    | undefined;
  /**
   * The page's commands as its hook has them now (a command that is busy, or disabled for what the page has read), as `DetailView.commands`. Where given they take the place of `definition.commands`, member by member: a member named here wins, also when it is
   * `undefined`, and one left out is the definition's. An older host ignores this member and draws the definition's.
   */
  readonly commands?: Omit<PageHeaderCommands, 'utility'> | undefined;
  /** The key (`definition.getRowKey`) of the row the panel is of: drawn as the table's current row, and said so to assistive technology. An older host ignores this member. */
  readonly current?: string | undefined;
  /**
   * Called for a press on a row, and for Enter on the focused row: the rows then take the focus, with the kit table's keys (`DataTableProps.rowKeys`). A press on a control or a link of the row, or one that selects its text, is not one. An older host ignores
   * this member, so what it opens is also reached by a control or a row menu item.
   */
  readonly onOpenRow?: ((row: TRow) => void) | undefined;
  /** As `DetailPageViewV1.unsaved`: true while this visit owns a dirty in-memory draft, so that the window asks before it lets go of the page. Report false when the draft is discarded or clean. An older host ignores this member. */
  readonly unsaved?: boolean | undefined;
  /** Optional selection commands. An older host ignores this member. */
  readonly selectionActions?: ReadonlyArray<ListSelectionActionV1<TRow>> | undefined;
  /**
   * The already displayed native record for this row. Do not resolve or fetch it here. It is the one thing the host needs to know of a row, and it derives the rest from it: the row's action target; its selection identity, which survives updates to
   * the same row but changes if another object takes its place (the record's reference when it has an incarnation, else the record's key: without one, a changed row object must be selected again); and, for a page that sets `delete`, its Delete
   * target (the record's reference and revision, its `address.id` as its name and the definition's singular noun as its kind). A Resource v2 reference with an incarnation also lets host Delete recognize prior requests.
   */
  readonly record?: ((row: TRow) => HostRecord | undefined) | undefined;
  /** Exact native type and scope read by this list. Omit for a mixed or non-resource list. */
  readonly typeTarget?: TypeActionTarget | undefined;
  /**
   * Opt in to the host's row and selection Delete actions, for the rows that have a `record`. `true`: every one of them. A function: the rows it accepts, so that a row the page knows cannot be deleted now (one already being deleted, one the person
   * may not delete) is not offered the action. Absent: the page offers no Delete.
   */
  readonly delete?: true | ((row: TRow) => boolean) | undefined;
};

/**
 * A list page: a static definition the host's list page draws (the columns, the words, the quick filters), and the page's one data hook
 * (docs/ui-next/optimisations.md MNR-T8). The host calls `usePage` unconditionally, in a component keyed by the page, inside the page's own error
 * boundary: a hook that throws takes this page down and no other contribution.
 */
export type ListPageV1<TRow> = {
  readonly kind: 'list';
  /** Exact `typeVisualKey` of a single native resource type, at most 1,024 UTF-8 bytes. Omit for mixed or non-resource lists. */
  readonly resourceType?: VisualKey | undefined;
  readonly definition: ListPageDefinition<TRow>;
  readonly usePage: (context: ContextV1) => ListPageViewV1<TRow>;
  /** A read-only warm-up of what `usePage` reads (the paragraph at the head of this file): the host mounts it while a person shows intent to open the page, and unmounts it whenever it likes. It must not connect, record, publish counts, open sessions or write, and it draws nothing. */
  readonly usePrefetch?: ((context: ContextV1) => void) | undefined;
};

/** A list hook's answer with evidence of current authority and coverage. Frame and menu outlets work as on `list`. */
export type ListFilterPageViewV1<TRow> = Omit<ListPageViewV1<TRow>, 'source'> & {
  readonly source: ListFilterSource<TRow>;
};

/**
 * An opt-in list with typed local filters. A host that predates this kind refuses the bundle at admission rather than drawing an unfiltered list.
 * The host owns the filter and does not ask the hook to acquire a different source when it changes.
 *
 * A link to the page may ask for some of its rows: the parameter `filter` is values of its choice and text fields as JSON (`{"state":["unavailable"]}`). The person sees it as a filter of the list and can clear it.
 * A field or a value the list does not have asks for nothing.
 */
export type FilterListPageV1<TRow> = {
  readonly kind: 'filter-list';
  /** Exact `typeVisualKey` of a single native resource type, at most 1,024 UTF-8 bytes. Omit for mixed or non-resource lists. */
  readonly resourceType?: VisualKey | undefined;
  readonly definition: ListFilterDefinition<TRow>;
  readonly usePage: (context: ContextV1) => ListFilterPageViewV1<TRow>;
  /** A read-only warm-up of what `usePage` reads (the paragraph at the head of this file): the host mounts it while a person shows intent to open the page, and unmounts it whenever it likes. It must not connect, record, publish counts, open sessions or write, and it draws nothing. */
  readonly usePrefetch?: ((context: ContextV1) => void) | undefined;
};

/**
 * What a detail page's data hook answers: the object's source (its state, and the view while it is read) and, once the plugin has them, the faces of the scope lane. The host draws both. An overview page's hook answers it too (`OverviewPageV1`), so what this type says is what an overview says: a
 * change to it reaches overviews (the rule above, "an overview follows the detail view"). The state is ONE state, for the whole page; a section's own loading, partial, failed or not available is the plugin's own words in the section (the rule above, "no fake zeros").
 */
export type DetailPageViewV1 = {
  /** At most two faces (ch16 S10). Absent or empty: no lane. The tab's title, the status bar's path and the tab's glyph are not here: they come from the route and the definition (`ui-next/page/detailIdentity.ts`). */
  readonly scope?: readonly ShellScopeFace[] | undefined;
  readonly source: DetailSource;
  /** The reference of the displayed record, including while it refreshes. The host uses it to distinguish a pending deletion from a replacement at the same route. */
  readonly resourceReference?: ResourceReference | undefined;
  /** The already displayed native record, only while it is current. Do not resolve or fetch it here. */
  readonly record?: (() => HostRecord | undefined) | undefined;
  /** Read the displayed resource's exact Delete target and revision, or `undefined` when the read is no longer current. Do not fetch or discover actions. If `record` is also present, both must agree. */
  readonly deleteTarget?: (() => ResourceDeleteTargetV1 | undefined) | undefined;
  /** The accepted read generation of `deleteTarget` when the source has no live native root. Change only on a new readable acquisition, not on rerenders or while showing retained content. */
  readonly deleteGeneration?: string | undefined;
  /** True while this visit owns a dirty in-memory draft. Keep reporting it across subtabs and read failures. Report false when the draft is discarded or clean. */
  readonly unsaved?: boolean | undefined;
};

/**
 * A detail page (added to version 1 by D1a, see the rule above): the page of ONE object. A route names it by a page id and the object's identity as string parameters
 * (`definition.identity`), the tab is called `{name} · {Kind}` with the shortest qualifier, and the host draws the page header, the in-page tabs and the Overview's typed sections
 * from the static `definition` and what the one data hook answers. The host calls `usePage` unconditionally, in a component keyed by the route, inside the page's own error boundary,
 * with the route's parameters in `context.route.params`. It has no sidebar entry (it needs an object): it is reached by a link, and `home` is never a detail page (the page of a connection, which needs no object, is an overview page).
 */
export type DetailPageV1 = {
  readonly kind: 'detail';
  /**
   * The exact `typeVisualKey` of the one native resource type whose object the page shows, at most 1,024 bytes. Required: admission refuses a detail page without it, by naming the page. The provider in the key is the one the plugin's catalog answers with.
   * The provider is ASCII letters, digits, `.`, `_` and `-`; the type is one or more such parts, which may also hold `:`, joined by `/`. No part is empty or dots only.
   * The host reads nothing by it alone, and a type that the plugin's catalog does not have is the page of no type there.
   */
  readonly resourceType: VisualKey;
  readonly definition: DetailPageDefinition;
  readonly usePage: (context: ContextV1) => DetailPageViewV1;
  /** A read-only warm-up of what `usePage` reads (the paragraph at the head of this file): the host mounts it while a person shows intent to open the page, and unmounts it whenever it likes. It must not connect, record, publish counts, open sessions or write, and it draws nothing. */
  readonly usePrefetch?: ((context: ContextV1) => void) | undefined;
};

/**
 * What an overview page's static definition says (HM3): the words and the tile its header and its tab are drawn from before any data is read, and its in-page tabs. There is no `identity` (the route names a scope, not an object, and the heading is the connection's name),
 * no `list` (nothing leads back above a page that is a landing) and no `kind`: the page is named by its `title`. The tile and the tabs are a detail page's, member for member (`DetailTab`), so a change to either reaches both kinds. A tab's `id` is the plugin's own word for it ("overview",
 * "metrics"), whatever the page kind is called: the page kind, an in-page tab and `DetailTabContent.kind: 'overview'` are three things (the rule above).
 */
export type OverviewPageDefinition = {
  /**
   * The page's name in the sidebar's words ("Overview"): the title of the tab, the heading while the route names no connection (a page that is read in a connection says that connection's name instead), and the word of the page's states
   * ("Loading", "Couldn't load north").
   */
  readonly title: string;
  /** The tile of the page, before the heading: it is the tab's glyph too where no sidebar entry opens the page. */
  readonly tile: DetailPageDefinition['tile'];
  /** The page's tabs, in order, at least one: the first opens first. The strip is drawn from this before any data is read, so nothing moves when the data arrives. */
  readonly tabs: readonly DetailTab[];
};

/**
 * An overview page (added to version 1 by HM3, see the rule above): the page of a SCOPE, a connection, drawn with the anatomy of a detail page: the page header (its heading is the connection's NAME), the in-page tabs and the Overview's typed summary and sections from the static
 * `definition` and what the one data hook answers. A freshly opened connection lands on it when the plugin makes it `home`. The host calls `usePage` unconditionally, in a component keyed by the route, inside the page's own error boundary, with the route's connection in
 * `context.route.connection` and no parameters (`context.route.params` is empty), and reads what a detail page's hook answers (`DetailPageViewV1`): the source (its state, and the view while it is read) and the faces of the scope lane. The connection's name is the one the lane says (the face marked
 * `role: 'connection'`, `FrameV1`'s `ShellScopeFace`), else the one the window has learned for it; the key the route carries is drawn nowhere. The tab is called `definition.title` and wears the tile's glyph, and the status bar's path is the plugin's name and the connection's. A host that predates the
 * kind refuses the bundle at admission, by naming the kind (the rule above).
 *
 * An overview follows the detail view: the page, its view and its sections are the detail page's, so a change to the detail view's types reaches overviews. And it is the aggregate of independent reads: the page's `DetailState` is one state for the whole page, so a section says its own loading, partial,
 * failed or not available in its own words, and never draws a zero, a dash or `None` for a read that has not answered or has failed (the rule above, "no fake zeros"). A section that cannot be drawn says `<title> failed to display.` with a Retry, in its own card, and the rest of the page stays.
 */
export type OverviewPageV1 = {
  readonly kind: 'overview';
  readonly definition: OverviewPageDefinition;
  readonly usePage: (context: OverviewContextV1) => DetailPageViewV1;
  /** A read-only warm-up of what `usePage` reads (the paragraph at the head of this file): the host mounts it while a person shows intent to open the page, and unmounts it whenever it likes. It must not connect, record, publish counts, open sessions or write, and it draws nothing. */
  readonly usePrefetch?: ((context: ContextV1) => void) | undefined;
};

/**
 * Where a connection stands, as the host says it (HM1): connected; being connected; not connected; or a start that failed, by the class of the failure, which is what the person can do about it (sign in, ask for access, trust the server's certificate, wait for the server). The class is read from the host's own
 * error, never from the text a plugin wrote. `certificate` was added by KL4: the host sends a certificate failure as the code CERTIFICATE_ERROR, which it used to draw as `unreachable`. A plugin that does not know a state treats it as `failed`: the word and the role are the host's and do not depend on it.
 */
export type ConnectionStateV1 =
  | 'connected'
  | 'connecting'
  | 'disconnected'
  | 'unauthorized'
  | 'forbidden'
  | 'certificate'
  | 'unreachable'
  | 'failed';

/** What the host is doing to a connection for this window now: a start (`connecting`), or the verb of `ConnectionsHostV1` that holds it (`checking`, `disconnecting`, `removing`). One at a time: a second verb on a connection that is busy is refused. */
export type ConnectionBusyV1 = 'connecting' | 'checking' | 'disconnecting' | 'removing';

/** One connection of the plugin, as the host holds it: what the SDK gives every connection (a key, a name, a description, a readiness) and the host's own words for where it stands. Nothing of what a connection is (a cluster, an account, a database) is known to the host. */
export type ConnectionV1 = {
  /** What stands for it: hand it to the `identity` of the kit's part that says its name, which then draws its tile. The same object until the connection changes. Absent on a host that predates it. */
  readonly identity?: IdentityRef | undefined;
  /** The plugin's id for the connection: what `ConnectionsHostV1.open` takes and what a route carries. It is never drawn: a connection is said by its `name`. */
  readonly key: string;
  /** What a person reads. Never empty and never the key. */
  readonly name: string;
  /** The name the connection's source gave it (LH8), present only while a person's own name (`rename`) is `name`: a name field offers it where it is empty and offers to give it back only when it is here. Absent for a connection nobody named, and once the name is given back. */
  readonly sourceName?: string | undefined;
  /** The plugin's secondary text for it (the SDK connection's description: a region, a provider), one line as the host makes it: white space collapsed, at most 200 characters. Absent when the plugin gives none. */
  readonly description?: string | undefined;
  /** The labels the plugin's backend put on the connection (the SDK connection's `labels`), as it gave them: the ones whose value is text, in the order the host lists them, and `{}` when there are none. The same object while they do not change, so a page that reads them is not drawn again. The host reads none of them. */
  readonly labels: Readonly<Record<string, string>>;
  readonly state: ConnectionStateV1;
  /** The host's word for the state ("Connected", "Connecting…", "Needs sign-in", "Access denied", "Not responding", "Connection failed", "Disconnected"): one word for each state, so two states are never told apart by a glyph alone. */
  readonly word: string;
  /** The role of the kit's `Status` that draws the state: `<Status role={connection.role}>{connection.word}</Status>`. */
  readonly role: StatusRole;
  /** Why the last start failed, in one line the host made safe to show (never a stack, a payload or a page of output). Absent unless the state is a failure the host saw. */
  readonly reason?: string | undefined;
  /** Set when the host refused to start the connection on its credential (not valid for the server, approved for another, its issuer not running, a record damaged, the store unreadable): `reason` says why in the host's words and `state` is `failed`, never `unauthorized`, because signing in does not end it. The credential is dealt with on the Credentials page (`ConnectionsHostV1.openCredentials`). Absent otherwise. */
  readonly credentialRefused?: true | undefined;
  /** What the host is doing to the connection now, when it is doing something: `connecting` while a start of this window runs, else the verb that holds it. Absent when it is doing nothing, and while a start waits for a login, which `word` says and `state` says as `connecting`: a page draws it over the state's word ("Disconnecting…") and may disable what would be refused. */
  readonly busy?: ConnectionBusyV1 | undefined;
};

/** What the host knows of the plugin's connections now. */
export type ConnectionsViewV1 = {
  /** A read of the host's list has finished, whether it worked or not. Until then `connections` is empty because nothing was asked, not because there is none: a page says it is reading them. */
  readonly loaded: boolean;
  /** The last read failed. `connections` is what the last read that worked said (empty before one): a page says it could not read them, and offers `refresh`. */
  readonly failed: boolean;
  /** The plugin's connections, sorted by name, then by key. The same array until one of them changes. */
  readonly connections: readonly ConnectionV1[];
};

/** How `ConnectionsHostV1.open` places the page. */
export type ConnectionOpenOptionsV1 = {
  /** Opens a new tab even where a tab already shows the connection's page. Absent or `false`: the open model's smart open (a tab that shows it is shown, else a new tab opens, and the tab the person is on keeps its page). */
  readonly newTab?: boolean | undefined;
  /**
   * Opens the page in a window of its own, as an `Open in new window` item says (LH1): the new window has the page as its one tab, whether or not a tab shows it already. It wins over `newTab`. Only the desktop app has windows to open: in a browser, which has one, nothing opens and the open is answered
   * `{ ok: false, reason: 'A new window opens in the desktop app.' }` BEFORE the connection is started, so nothing is started for a window that cannot open. Absent or `false`: `newTab` says. It has no member to test for, but a host that has it has `CustomPageContextV1.openPage` too.
   */
  readonly newWindow?: boolean | undefined;
};

/** What opening a connection came to: done, or why not, in a sentence a person reads. */
export type ConnectionOpenResultV1 =
  | { readonly ok: true }
  | { readonly ok: false; readonly reason: string };

/** What a verb on a connection came to: done, or why not, in a sentence a person reads. `cancelled` is set when the person answered the host's question with no: nothing ran, and there is nothing to tell them. */
export type ConnectionVerbResultV1 =
  | { readonly ok: true }
  | { readonly ok: false; readonly reason: string; readonly cancelled?: true | undefined };

/**
 * What a custom page asks of the window about its plugin's connections (KL2): the host's own store, words and actions, for this plugin alone, so a plugin that draws its connections (a landing) holds no second store and words no state of its own. It is read the way React reads
 * an external store, `useSyncExternalStore(connections.subscribe, connections.getSnapshot)`: the snapshot is the same object until something in it changes, and a change of another plugin's connection is none of this one's. In a window with no connection data it
 * says no connection and `open` and every verb refuse.
 *
 * The verbs (KL4) are the host's own calls, made for this plugin and no other, and each answers `{ ok: true }` or why not in a sentence and never rejects. ONE VERB AT A TIME on a connection: while one runs the view marks the connection (`busy`), and a second verb on it (`open` and `connect` included) is refused
 * in a sentence; the host's own stop waits behind a start that does not end, so a connection that is `connecting` is not checked, disconnected or removed either. `disconnect` and `remove` are the HOST's to confirm, not the plugin's: they open the host's own dialog, which names the connection, and
 * do nothing until the person says yes, so a plugin cannot run either without asking; a person who says no is answered `{ ok: false, cancelled: true }`.
 */
export type ConnectionsHostV1 = {
  /** Calls `listener` after every change of the view, and never for a read or a start that changed nothing of this plugin's. Answers the function that stops it. */
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => ConnectionsViewV1;
  /**
   * Opens the plugin's `home` page in the connection, as a press on one of Home's rows does. A connection that is not connected is started FIRST, by the host, with its state saying `connecting` while it runs and its `reason` saying why when it failed; only a connection that is
   * connected is routed to, and a page is never left to start the connection it finds stopped. Call it from a person's action (a press, a menu item), not from an effect. Resolves when the tab has opened or when it could not; it never rejects. A key that is not one of this plugin's
   * connections is a failed start like any other.
   */
  readonly open: (
    key: string,
    options?: ConnectionOpenOptionsV1,
  ) => Promise<ConnectionOpenResultV1>;
  /** Starts the connection and opens no page, for a plugin that connects from its own landing. Resolves when it is connected (a connection that is connected already is), or why not; `state` says `connecting` meanwhile, and `busy` too, except while the start waits for a login. Call it from a person's action. */
  readonly connect: (key: string) => Promise<ConnectionVerbResultV1>;
  /** Takes back a start of the connection that runs, as `Cancel` on Home does, with the login that it waits for. Resolves when the host has, or did not: the view says what the connection is then. Call it from a person's action, while `state` is `connecting`. Absent on a host that predates it: a plugin tests for it. */
  readonly cancel?: ((key: string) => Promise<void>) | undefined;
  /** Asks the plugin whether the connection is healthy and reads the host's list again, so the view is current: `{ ok: true }` when it is, else what is wrong with it. `busy` says `checking` while it runs. The host's list does not change for the answer: a check says what it found to the page that asked. */
  readonly check: (key: string) => Promise<ConnectionVerbResultV1>;
  /** Asks the person, in the host's dialog (the connection's name and how many open tabs and sessions of it will lose it), and then stops the connection. `busy` says `disconnecting` while it runs; a person who says no is answered `cancelled`. */
  readonly disconnect: (key: string) => Promise<ConnectionVerbResultV1>;
  /** Asks the person, in the host's dialog, and then removes the connection from the plugin's list: nothing it points to is changed. `busy` says `removing` while it runs; a person who says no is answered `cancelled`. */
  readonly remove: (key: string) => Promise<ConnectionVerbResultV1>;
  /**
   * Gives the connection `key` the name a person typed, or its own name back when `name` is empty (LH3b), for a person's action (a press, a menu item). The host keeps it and says it wherever it says the connection, in every window, with no reload. The answer comes once the window's list was read again, as long as that read takes (one that fails leaves the view as it was):
   * `{ ok: true }`, or why not in the host's own sentence (a name it does not accept, a plugin that is restarting, a name it could not save). THIS plugin's connection only: the host binds the call to the plugin whose handle this is, and, like the other verbs, does not hold it to the page that made it. The host draws no dialog: the page draws its own field. Absent on a host that predates it: a plugin tests for it.
   */
  readonly rename?: ((key: string, name: string) => Promise<ConnectionVerbResultV1>) | undefined;
  /** Opens the host's editor of how the connection looks (its name, letters, glyph, picture and colour), for a menu item or a button that says `Edit identity…`. The host saves what the person chooses and every window draws it. Absent on a host that predates it: a plugin tests for it. */
  readonly editIdentity?: ((key: string) => void) | undefined;
  /**
   * Hands over a colour that the plugin itself kept for the connection before the host did, once: the host takes it when the person has chosen none, and leaves it otherwise. `{ ok: true }` says that the host has dealt with it, so the plugin drops its own; on `{ ok: false }` the plugin keeps it and offers it again the next time.
   * Absent on a host that predates it: a plugin tests for it.
   */
  readonly offerTone?:
    | ((key: string, tone: KindTileTone) => Promise<ConnectionVerbResultV1>)
    | undefined;
  /** Opens the window's Credentials page, where the credential a connection was refused on (`ConnectionV1.credentialRefused`) is chosen, replaced or bound again: a tab, and the tab that shows it is shown. For a person's action (a press, a menu item). Absent on a host that predates it: a plugin tests for it. */
  readonly openCredentials?: (() => void) | undefined;
  /** Asks the plugin's backend to load its connections again (it may find new ones and lose others) and reads the host's list; calls that overlap share one. It used to read only what the host already holds (KL4), so call it from a person's action, not from an effect. It never rejects: a load that failed is `failed: true` in the view. */
  readonly refresh: () => Promise<void>;
};

/** The value of a setting a connection holds (LH5): text, true or false, or the chosen values of a multiselect, in which a number is a JSON number, exact only to 2^53; an integer or a float setting's value is its DIGITS, a string, so that no page rounds it. */
export type ConnectionSettingValueV1 = string | boolean | ReadonlyArray<string | number>;

/** A setting of this plugin that each connection may hold its own value of (LH5): `inherited` is what a connection without one uses, `value` its own. `type` is the SDK's (`text`, `integer`, `float`, `toggle`, `select`, `multiselect`, `color`, `datetime`). */
export type ConnectionSettingV1 = {
  readonly id: string;
  readonly label: string;
  readonly type: string;
  readonly inherited: ConnectionSettingValueV1;
  readonly value?: ConnectionSettingValueV1 | undefined;
};

/** What a read or a write of one connection's settings came to (LH5). `withheld` counts the stored values, of any connection, that the plugin's version does not use: kept until cleared or edited. */
export type ConnectionSettingsResultV1 =
  | {
      readonly ok: true;
      readonly settings: readonly ConnectionSettingV1[];
      readonly running: boolean;
      readonly inSync: boolean;
      readonly withheld: number;
    }
  | {
      readonly ok: false;
      readonly reason: 'invalid' | 'notRunning' | 'unsupported' | 'corrupt' | 'failed';
      readonly fields?: Readonly<Partial<Record<string, string>>> | undefined;
    };

export type ConnectionSettingsResetV1 =
  | { readonly ok: true }
  | {
      readonly ok: false;
      readonly reason: 'invalid' | 'notRunning' | 'unsupported' | 'corrupt' | 'failed';
    };

/** What came of `settings.pickFolder`: the folder is in the setting now, it is saved there and in effect only after a restart (the plugin did not take it, or may not have: the page says so), it was there already, the person chose none, it could not be added, another dialog is open, or the window has no dialog for it. */
export type PickFolderResultV1 =
  | 'added'
  | 'saved'
  | 'there'
  | 'cancelled'
  | 'failed'
  | 'busy'
  | 'unavailable';

/** The settings of each connection of this plugin (LH5), for a person's action or a read; `key` is `ConnectionV1.key`. `write` sets the values of `set` and clears the settings of `clear`, or with `clearAll` clears everything the connection holds and does nothing else. `resetAll` empties EVERY connection's values of the plugin and never refuses as `invalid`. `subscribe` takes no key: its listener is called after any change of the plugin's connection settings. */
export type ConnectionSettingsV1 = {
  readonly read: (key: string) => Promise<ConnectionSettingsResultV1>;
  readonly write: (
    key: string,
    change: {
      readonly set?: Readonly<Record<string, ConnectionSettingValueV1>> | undefined;
      readonly clear?: readonly string[] | undefined;
      readonly clearAll?: boolean | undefined;
    },
  ) => Promise<ConnectionSettingsResultV1>;
  readonly resetAll: () => Promise<ConnectionSettingsResetV1>;
  readonly subscribe: (listener: () => void) => () => void;
};

/**
 * What the person chose for one table of a custom page (TC6b), in the kit table's words: `layout` is what `DataTable.layout` and `ColumnChooser.layout` take, and `undefined` is nothing chosen, so that the table draws the columns it declares. It is the same object for as long as THAT list's choice
 * and `writable` are the same, so a page that reads it as an external store is drawn again for a change of its own list alone.
 */
export type ColumnLayoutSnapshotV1 = {
  readonly layout: DataTableLayout | undefined;
  /** Whether a choice can be kept now: the host has read what it holds, and what it holds is a document of this build. Until then the writer does nothing, and the page offers no change (the chooser's `disabledReason`). */
  readonly writable: boolean;
};

/**
 * The columns a person chose for the tables a custom page draws itself (TC6b): the plugin's own store of them, as the host's list pages read it, with no way to start, stop or write out the store. A SCOPE names one table: text of 1 to 1,100 characters, the key of the visual of the exact type the table shows
 * (`typeVisualKey`), else a name of the page's own (`page:<page id>` for the only table of a page); a choice filed under a scope that is empty or longer is not kept, and the host says so once in the console. The handle is bound to the plugin it is given to and is the same object for as long as the page is drawn.
 */
export type ColumnLayoutsHostV1 = {
  /** Calls `listener` when the store changes (any list's choice, whether choices can be kept, the wait for the first read) and for the echo of a write, which changes nothing a snapshot says, and answers what stops it. Read a table's choice with `useSyncExternalStore(subscribe, () => snapshot(scope))`: the snapshot is the same object while that scope's choice is the same, so the page is drawn again for its own table's change and for nothing else. */
  readonly subscribe: (listener: () => void) => () => void;
  /** The choice for the table filed under `scope`. */
  readonly snapshot: (scope: string) => ColumnLayoutSnapshotV1;
  /** Whether the host's first read of the plugin's choices is out and has not run out of time (at most 150 ms): the page holds the first draw of its table until it is false, so that the columns drawn are the person's from the first frame. */
  readonly waiting: () => boolean;
  /** Whether the choices cannot be read: the host's read failed, or it holds a document of another build. A read that has not answered yet is late, and not unreadable. */
  readonly unreadable: () => boolean;
  /** The function a table calls with the whole layout the person chose (`DataTable.onLayoutChange`, `ColumnChooser.onLayoutChange`): one for each scope, the same function every time. The choice is applied before it returns, and it does nothing while the scope is not `writable`. */
  readonly writer: (scope: string) => (next: DataTableLayout) => void;
};

/**
 * What an overview page's hook is told beyond `ContextV1`: the plugin's connections, as a custom page has them, for what the page says of its own (`context.route.connection`): the state and the host's word for it, the labels. A host that predates the member gives none:
 * a page says nothing of the connection then, and never "not connected".
 */
export type OverviewContextV1 = ContextV1 & {
  readonly connections?: ConnectionsHostV1 | undefined;
};

/**
 * The run to stop, as the action that started it named what it runs on: an object (`reference`), where `activityId` (`ActionOutcome.activityId`) names one of several, or a type (`typeTarget`), as an install does, where `activityId` is needed: a type alone names no run.
 */
export type StopRunTargetV1 =
  | {
      readonly reference: ResourceReference;
      readonly activityId?: string | undefined;
      readonly typeTarget?: undefined;
    }
  | {
      readonly typeTarget: TypeActionTarget;
      readonly activityId: string;
      readonly reference?: undefined;
    };

/**
 * What is known of a stop. None of these says that the work has stopped, which the plugin says in the run itself.
 *
 * - `reached`: the plugin has it.
 * - `asked`: it is not known to have reached the plugin. The host gives it again while the run lives. The plugin can still refuse it, and the run goes on then.
 * - `ended`: the run is over, however it ended.
 * - `unfollowed`: a stop of this run ends only the watching. The work goes on, so do not offer to start it again.
 * - `cancelled`: the person said no.
 * - `several`: there is more than one run on the object, and the call named none. A page that knows no id tells the person to stop it in Activity.
 * - `none`: the host has no run there that the person may stop: there is none, or it cannot be stopped, or it is one of a batch, or the target is not the one it was started with. A page may use its own way then, and where that is refused too, tells the person to look in Activity.
 * - `failed`: it could not be asked, or was refused, or there was no press for it: none yet, or one that has asked already.
 *
 * A later host may answer another word: a page treats one that it does not know as `failed`.
 */
export type StopRunResultV1 =
  | 'reached'
  | 'asked'
  | 'ended'
  | 'unfollowed'
  | 'cancelled'
  | 'several'
  | 'none'
  | 'failed';

/**
 * What a custom page's Body is told: the context every hook of the plugin gets, and the plugin's connections. The route names a page, its parameters (`route.params`: the route's, as text; empty when it names none) and, for a page of scope `connection`, the connection; for a page of scope `plugin`, `route.connection` is
 * `undefined`. A change of the parameters alone keeps the Body (KL7): the place a tab is at is still its page and its parameters (it is saved with the tab, and a tab that shows it is shown), but the page host draws a custom page again from scratch only when its page, its connection or the tab's generation changes,
 * and otherwise gives the same Body the new `context`. Two tabs of one page with different parameters are two pages: each keeps its own.
 */
export type CustomPageContextV1 = ContextV1 & {
  /**
   * Stops a run that an action of THIS plugin started on an object or a type of this page's connection, for a person's action, as Stop in Activity does: it asks the person first, once for a press, and it reaches the plugin also while the connection does not answer. The host binds the plugin and the connection. It never rejects. Absent on a host that
   * predates it and on a page that is read in no connection: a plugin tests for it, and has its own way for `none`.
   */
  readonly stopRun?: ((target: StopRunTargetV1) => Promise<StopRunResultV1>) | undefined;
  readonly connections: ConnectionsHostV1;
  /**
   * Changes this page's own route parameters (KL7), where a link to the same page with other ones would do the same but would draw nothing in place: the tab's route changes (the sidebar's current entry follows it, a saved window comes back at it, and Back and Forward step through it by the tab's own
   * history rules) and the SAME Body, with what it keeps in state (a search, an open picker, the focus), is given the new `context.route.params`. `next` is the whole set: the parameters it does not name are gone, an empty value names nothing, and a call that names the parameters the page has changes
   * nothing. It is text only, and a parameter cannot be called `connection` (the connection a page is read in is never changed by it, nor is the one that its `subject` names): a call that holds anything else is ignored, with a line in the console. `options.history` is `replace` (the default: the page's own entry in the tab's history takes the new
   * parameters, nothing is pushed, and the tab's page memory stays) or `push` (a new entry: Back returns to the parameters it left, as it does for a link). A call is held to the page that made it: it never throws and does nothing once that page is gone (the tab is at another plugin, page or connection, or the page was drawn again: a reload of the tab, a return to the page, a plugin that came back) or while it is not on screen, so a callback a page left behind is dropped. Absent on a host that predates it: a plugin tests for it.
   */
  readonly setParams: (
    next: Readonly<Record<string, string>>,
    options?: SetParamsOptionsV1,
  ) => void;
  /**
   * Opens another page of THIS plugin (LH1), as a link to it would, for a person's action (a press, a menu item) where the kit's `Link` cannot be put. `target.page` is a key of the plugin's `pages` and `target.params` the route parameters it opens with, text only and never `connection` (the connection a page is read in is the host's;
   * a page of a connection opens in the one this page is read in, and where this page is read in none the window completes the route as it completes any that names none). The plugin is not in the target: the host binds the call to the plugin whose page makes it, so no other plugin's page can be named. It lands where a link
   * does: this tab goes there; Back returns. If the page is read in another connection, the tab there that shows it comes on screen, or a new one opens. If this tab is pinned or holds unsaved changes, the page opens in the tab beside it, so a form clears its unsaved mark before it opens its next step. A page that exists once is shown where it is. `options.newTab` always opens a new tab. At most 8 calls of `newTab`, or to a page of another connection, are answered from one page in any second. A page the plugin does not have, parameters that are not text, more than 16 of them or a name or a value of more than 1,024 characters (a contributed command's `openPage` is bounded the same), and a ninth such call in a second, are a developer's error, CONTAINED: the call is ignored with one line in the
   * console (`[plugins] <plugin> page <page>: openPage was ignored: <why>`; a burst of refused tabs says it once) and throws nothing. A call is held to the page that made it, as `setParams` is: it does nothing once that page is gone or while it is not on screen. Absent on a host that predates it: a plugin tests for it.
   */
  readonly openPage?: ((target: OpenPageTargetV1, options?: OpenPageOptionsV1) => void) | undefined;
  /**
   * Opens an address outside the app, in the system's browser. Use the kit's `ExternalLink` where a link can stand: it calls the same, always shows the host that opens, says a refusal beside itself and has Copy address. The call is for a button that
   * does more than open, and such a page shows the address and the refusal itself. The host checks the address: `http` and `https` only, no user name or password in it, none of the host's own servers, at most 2,083 bytes.
   *
   * It is taken from a person's press in the window that has the focus, and a press opens one address. That is a guard against mistakes, such as a call from an effect or a loop. It does not hold off script: the code of a plugin shares the window.
   *
   * It never rejects: a refusal is an answer (`OpenExternalRefusalV1`). No agent is offered it. Absent on a host that predates it: a plugin tests for it, and offers Copy.
   */
  readonly openExternal?: ((address: string) => Promise<OpenExternalResultV1>) | undefined;
  /**
   * What the page asks of the window's Settings (LH1). `open` shows Settings on THIS plugin's own page and no other: in the desktop app the Settings window, on that page, and in a browser the Settings sheet, which it opens on that page. The plugin is not in the call: the host binds it to the plugin whose page makes it. A plugin
   * that declares no settings has no page there, and Settings opens on its first page. For a person's action; a call is held to the page that made it, as `setParams` is. Absent on a host that predates it: a plugin tests for it.
   */
  readonly settings?:
    | {
        readonly open: () => void;
        /**
         * Asks the person, in the native dialog of this window, for a folder to add to the setting `setting` of THIS plugin, which must be declared as a list with `AllowFolders`. The host adds the folder; the page is told what came of it and never
         * the path, so it asks its own plugin for what it may show. It opens for a person's press, once for each, and one dialog is open at a time: a press for another folder meanwhile is answered `busy`. It never rejects. `unavailable`: the window has no such dialog, as in a browser; `open` shows the
         * setting, where a path is typed. No agent is offered it. Absent on a host that predates it: a plugin tests for it.
         */
        readonly pickFolder?: ((setting: string) => Promise<PickFolderResultV1>) | undefined;
      }
    | undefined;
  /**
   * The quick view of one thing the page shows (LH4c): `show(record)` draws it in the window's right region beside the page, `show(null)` drops it, and a new record replaces the old in place. Its admission, its lifecycle (what drops it, and that the host does not call `onClose` for that), its callbacks and its bounds are written once, in the paragraph at the head of this file and in `InspectRecordV1`. Call it from a
   * person's action or from `useEffect`, never while rendering. A page that keeps something open mirrors its own state, which brings the view back after the host dropped it with the page: `useEffect(() => { inspector?.show(open === undefined ? null : { ...recordOf(open), onClose: () => { setOpen(undefined); } }); }, [inspector, open]);` where `onClose` only means "the person closed it". A call is held to
   * the page that made it, as `setParams` is. Absent on a host that predates it: a plugin tests for it. `hasRoom()` says, before anything is shown, whether the window can draw the region now (see the paragraph at the head of this file); absent on a host that predates it.
   */
  readonly inspector?:
    | {
        readonly show: (record: InspectRecordV1 | null) => void;
        readonly hasRoom?: (() => boolean) | undefined;
      }
    | undefined;
  /**
   * What the page asks of the host to let other plugins add to the menus it registers itself (EX7b). `menu` is called INSIDE a menu's opening (the definition of a kit `useMenu`, or a `PageHeader`'s `extendMenu.items`) and nowhere else: not while the page renders and not in an effect. It takes the outlet
   * that the plugin's SDK builds for one of its own menu points (`menuOutlet(point, facts)`, the value a list's `rowOutlet` and a header's `headerMenuOutlet` hold), the key of what the menu is about (`scopeKey`: a card's or a row's key, at most 256 characters; the page's own for a menu of the page) and the
   * page's own items. It answers those items and, after one separator, what contributors offer for the point whose conditions the facts meet, in the host's order and within its caps (three of one contributor, twelve in all), as a source that closes the open menu when an item it offers goes away; or the page's
   * own items, the same array, when nothing is offered, the outlet is not one of this plugin's menu points, or the page is not the one on screen in a connection that is connected (a page read in no connection needs none). Pass `[]` to get the items to add alone, for `extendMenu`. A call that is no menu's
   * opening harms no menu that is open and makes a lease that nothing shows, which the next call drops. A choice is checked again when it is made, and a stale item does nothing; a menu that is shown ends the one before. WHAT IS OFFERED: information on every page; an item that opens a view only where the page
   * has the plugin's sidebar to open it in, which is a page read in a connection, so a page read in no connection (a landing) is offered information alone. A command chosen in the menu says what it was chosen for, in its question and in its result: `about` (the fourth argument, optional, text of at most 256 characters, which the host
   * says through its text gate in one line of at most 80) is the name of the card or the row the menu is of, and where the page gives none (or gives what is not text of at most 256 characters, which is its error and is said once in the console) it is the page's own `title`; text that is nothing once cleaned is a name that says nothing, not an omission: no
   * subject is said and the title is not put in its place. The key (`scopeKey`) is never said, for it is an identity and no name. Absent on a host that predates it: a plugin tests for it.
   */
  readonly extensions?:
    | {
        readonly menu: (
          outlet: MenuOutlet,
          scopeKey: string,
          own: readonly MenuItem[],
          about?: string,
        ) => readonly MenuItem[] | MenuSource;
      }
    | undefined;
  /**
   * The person's choices of columns for the tables this page draws itself (TC6b): the plugin's own store of them, the one its list pages draw from, so that a table of a custom page has what a list page's has: the Columns chooser (the kit's `ColumnChooser`), the width of a column the person dragged, the order they gave, and all of it kept
   * for the next time. A table is filed under a scope (`ColumnLayoutsHostV1`: the key of the visual of the type it shows, else `page:<page id>`), so each table of a page, and each type a page shows, keeps its own; hand the table the snapshot's `layout` and `columns.writer(scope)` as `layout` and `onLayoutChange`. Absent on a host that predates it and in a window that keeps no
   * choices: a page that offers the chooser tests for it, and draws the columns it declares where it is absent. Written once, in the paragraph at the head of this file and in `ColumnLayoutsHostV1`.
   */
  readonly columns?: ColumnLayoutsHostV1 | undefined;
};

/**
 * One fact of a quick view (LH4c): a label and its value, text or a short list of texts (drawn as chips). `mono` draws a text in the code face (an identifier). `copy` puts a Copy control after a text value that is not empty, named "Copy <label>" from the label: the host copies through its own clipboard function and tells the person; a list has none.
 */
export type InspectRowV1 = {
  readonly label: string;
  readonly value: string | readonly string[];
  readonly mono?: boolean | undefined;
  readonly copy?: boolean | undefined;
};

/**
 * What `CustomPageContextV1.inspector.show` takes (LH4c): the quick view of one thing, as data, admitted before anything is drawn. Every text goes through the host's text gate (one line, escapes, control and format characters out). Text that is only read is CUT at its bound with the gate's ellipsis, so a long name never costs the view: `title`, `meta` and a notice's `title` at most 120 characters; a `label` (the status's, a row's, the primary's) at most 40;
 * a notice's `message`, the primary's `disabled` reason and a row's `value` without `copy` at most 512; an item of a list `value` at most 64. What a cut would make a wrong fact is REFUSED over its bound, with the whole record: a `copy` row's `value` (512 characters), the `menu`'s `id` (64) and `key` (256), more than 24 `rows` and more than 16 items in a list `value`. `title`, a `label` and a `message` must not be nothing once cleaned. `icon` is a name of the kit's registry (an unknown name draws the host's own glyph)
 * and `status` the state vocabulary of a page header (`{ label, role }`, and `queued` for `progress`). `notice` is a message about the thing under its facts, in a box tinted by its `tone` (not a live region). `primary` is the command the view is for: a function of the page's own, and a command that cannot run says why in `disabled` (a reason, never a bare flag) and `busy` says its request is in flight. `menu` is the page's own menu for "More actions": the `useMenu` id it registered and the key of the thing the menu is about, so what the page's menu offers is what the view offers,
 * and so are the items contributors add through `context.extensions.menu`: the menu's resolver passes that call `about`, the thing's name, so that a contributed command says it was chosen for that thing and not for the page. `onClose` is the person's close (see the paragraph at the head of this file).
 */
export type InspectRecordV1 = {
  readonly title: string;
  readonly icon?: IconName | undefined;
  /** The connection the record is about (`ConnectionV1.identity`): its tile stands in place of `icon`. One without a key of the visual store or a name is refused, with the record. */
  readonly identity?: IdentityRef | undefined;
  readonly meta?: string | undefined;
  readonly status?: PageHeaderState | undefined;
  readonly rows?: readonly InspectRowV1[] | undefined;
  readonly notice?:
    | {
        readonly tone?: NoticeTone | undefined;
        readonly title?: string | undefined;
        readonly message: string;
      }
    | undefined;
  readonly primary?:
    | {
        readonly label: string;
        readonly onSelect: () => void;
        readonly disabled?: string | undefined;
        readonly busy?: boolean | undefined;
      }
    | undefined;
  readonly menu?: { readonly id: string; readonly key: string } | undefined;
  readonly onClose?: (() => void) | undefined;
};

/** How `CustomPageContextV1.setParams` records the change in the tab's history. */
export type SetParamsOptionsV1 = {
  /** `replace` (the default): the page's entry takes the new parameters. `push`: a new entry, which Back leaves. */
  readonly history?: 'push' | 'replace' | undefined;
};

/** The page `CustomPageContextV1.openPage` opens: a key of the calling plugin's own `pages`, and the route parameters it opens with. */
export type OpenPageTargetV1 = {
  readonly page: string;
  readonly params?: Readonly<Record<string, string>> | undefined;
};

/** What `CustomPageContextV1.openExternal` answers: the browser was started, or why not. */
export type OpenExternalResultV1 =
  | { readonly ok: true }
  | { readonly ok: false; readonly reason: OpenExternalRefusalV1 };

/** Why an address was not opened. A later host may add one: a `switch` has a `default`. */
export type OpenExternalRefusalV1 =
  /** Not `http` or `https`. */
  | 'scheme'
  /** A user name or a password is in the address: it can show one host and open another. */
  | 'userinfo'
  /** A server of the host itself, in any spelling. */
  | 'own-server'
  /** Not an address, or one with a space, a control character or a character the system's opener does not take. */
  | 'malformed'
  | 'too-long'
  /** No press of a person is under way, or an address was opened for it already. */
  | 'no-press'
  /** The window has not the focus, or the page is not on screen. */
  | 'not-in-front'
  /** Another address is being opened. */
  | 'busy'
  /** The host did not answer within 10 seconds. The browser may still open. */
  | 'timeout'
  /** The browser could not be started. */
  | 'failed';

/** How `CustomPageContextV1.openPage` places the page. */
export type OpenPageOptionsV1 = {
  /** Opens a new tab even where a tab already shows the place. Absent or `false`: the open model's smart open. */
  readonly newTab?: boolean | undefined;
};

/**
 * A custom page (added to version 1 by KL2, see the rule above): a page the plugin draws itself, whole, from the kit's parts. The host draws the tab (`title`, `icon`), the page's frame and, for a page of scope `connection`, the scope lane (the connection's NAME, made from the host's own list
 * of connections, with the picker every lane has); the Body is the page: its header, its data and its states are the plugin's. A Body is a component, so it may use hooks, the kit (a `PageHeader`, a `DataView`, cards, rows, `useMenu` and `menuTrigger` as Home does, a `Link` that names a page of
 * this plugin, which the host's `LinkProvider` opens) and the runtime's data hooks, and it is given its `context`. The host runs it inside the page's own error boundary: a Body that throws is replaced, alone, by `This page failed to display.` with a Retry, and the frame, the sidebar and the
 * other tabs stay. It is kept alive, and loses what it keeps in state when the tab's page is evicted, as every page does (the tab model's keep-alive policy, which keeps pages by tab). A change of its parameters alone (KL7: `context.setParams`, a link, an entry of the sidebar, Back and Forward) does not draw it again.
 *
 * Opening a page STARTS NO CONNECTION: a page that reads one asks for it, once, so that a connection which a person then disconnects stays so.
 *
 * ```tsx
 * const { phase, connect } = useConnectionReadiness({ connectionID: context.route.connection ?? '' });
 * const asked = useRef(false);
 * useEffect(() => {
 *   if (phase === 'disconnected' && !asked.current) {
 *     asked.current = true;
 *     void connect();
 *   }
 * }, [phase, connect]);
 * ```
 *
 * `scope: 'plugin'` is a page read in NO connection: the route names none (a connection that a link or a sidebar entry carries to it is dropped, so the page is one place whoever opened it), there is no scope lane, the panel handle it is given has no `ports` member (nothing says which connection to
 * forward in), and the tab is told from another plugin's by the plugin's name. While it is on screen the plugin's rail entry is current, and the window draws the plugin's sidebar only as the sidebar's hook answers it for the page (`SidebarV1`: the skeleton's entries are pages of a connection, and there is
 * none to open them in). `scope: 'connection'` is a page of a connection as a list page is: its route names the connection, taken from the tab it is opened from, and a route that names none is the plugin's landing when it has one (else the one the plugin was last used in, else Home); a connection
 * chosen on its tab keeps the page.
 *
 * `layout` is who scrolls the page, as the host's own pages say it: `document` (the default) the island, header and body together; `pane` the page itself, whose root fills the island, as a kit data view (`DataView`) does: it takes the height it is given; `frame` a page whose root is a kit `ViewFrame` (fixed chrome over one scroll region): like `pane`, and the host adds no padding around it because the frame owns its inset.
 */
export type CustomPageV1 = {
  readonly kind: 'custom';
  readonly scope: 'plugin' | 'connection';
  /** The page's name in the sidebar's words: the title of the tab (at most three words) and of the palette's row for it. */
  readonly title: string;
  /** The tab's glyph, a name from the kit's registry. A name the host's kit does not have draws the host's own glyph, as a tab's glyph does. */
  readonly icon: IconName;
  readonly layout?: 'document' | 'pane' | 'frame' | undefined;
  /** For a page of scope `plugin` (LH8, the paragraph at the head of this file): the name of the route parameter that holds the key of the one connection of THIS plugin the page is about. The host says that connection by its name in the page's tabs, so two tabs of the page differ, and follows a rename by itself. Ignored on a page of scope `connection`. */
  readonly subject?: string | undefined;
  /**
   * The names of the route parameters that say which page this is, beside its id: a page with several lists names the one that says which list it shows. A press on a link to another value of one goes to the tab that shows it, as for another page. The other parameters are filters:
   * a press that changes them alone stays in its tab, as a step that Back leaves. Absent: every parameter of a page with `layout: 'pane'` is a filter, and of another page nothing is known, so such a press goes to the tab that shows the target. `definition` and `subject` say it for the page of one object and of one connection.
   */
  readonly pageParams?: readonly string[] | undefined;
  /**
   * For the page of ONE object: the words a detail page's definition names its object with. The host then gives the tab what it gives a detail page's, from the route and this alone, before the Body has run:
   * the title `{name} · {Kind}` with the shortest qualifier, the type's visual, the path with a link to the list, and the list's entry current in the sidebar. `list.page` may be a custom page of the same scope, and for a page of scope `plugin` it is one; its tab and its path then name no connection. A host that predates that refuses a page of scope `plugin` with a definition. Absent, or a host that predates it: the page is called by its `title`.
   */
  readonly definition?:
    | Pick<DetailPageDefinition, 'kind' | 'tile' | 'identity' | 'list'>
    | undefined;
  /**
   * For a page of scope `connection` that is read in what a person chose (`ContextV1.scope`): the dimension of the contribution's `scopes` it follows, by name. The host draws its control in the scope lane beside the connection, as it does for a list page whose frame has a face
   * with that `dimension`. At most one: the lane has two faces, and the connection is the first. A page that does not read the choice names none, because the control would change nothing. Absent, empty, or a host that predates it: the lane has the connection alone.
   */
  readonly dimensions?: readonly string[] | undefined;
  readonly Body: ComponentType<{ readonly context: CustomPageContextV1 }>;
  /** A read-only warm-up of what `usePage` reads (the paragraph at the head of this file): the host mounts it while a person shows intent to open the page, and unmounts it whenever it likes. It must not connect, record, publish counts, open sessions or write, and it draws nothing. */
  readonly usePrefetch?: ((context: ContextV1) => void) | undefined;
};

/**
 * What the host tells the sidebar's data hook: the context every hook of the plugin gets, which groups of the sidebar's tree are open (Q2a), and the plugin's connections (KL5).
 */
export type SidebarContextV1 = ContextV1 & {
  /**
   * The ids of the groups of the tree that are open on screen, sorted: the entries of an open group are on screen and those of a closed one are not, so a hook that reads something for each entry (what it counts) has a
   * reason to read it only for the entries of these groups, and of the entries that have no group. A group inside a closed group is not listed: none of its entries is on screen. Empty until the tree is on screen, and
   * again when it is not (the rail shows another plugin's sidebar). The list is the same array for as long as the set of groups is the same, and the context is the same object for as long as it and the route (its page, its connection and its parameters, which are the route's, KL7) are, so
   * a hook may use either as a dependency and is not run again by a render of the host.
   */
  readonly open: readonly string[];
  /**
   * The plugin's connections, as a custom page is given them (`ConnectionsHostV1`, KL5): the window's own list, words and way of opening one, read as an external store (`useSyncExternalStore(connections.subscribe, connections.getSnapshot)`), so a sidebar that lists them
   * (a landing's navigator) holds no second store and draws a connection in the words every page draws it in. The handle is the same object for as long as the plugin is, and so is the context. Absent on a host that predates it: a plugin that reads it tests for it.
   */
  readonly connections: ConnectionsHostV1;
};

/**
 * The sidebar: its words and a static skeleton that draws before any data is read, and optionally a hook for what depends on the connection.
 * While the hook answers `undefined` the skeleton stays; an array replaces it. A hook that throws leaves the skeleton and the failure in the
 * sidebar's own boundary. An entry's `count` is a number, an approximate count (`{ value, approximate: true }`), or `null`: a count is expected, draw nothing yet (the entry has the count slot and no number to draw in it):
 * the slot is held at the width of a count, so a skeleton that declares `null` on the entries that will have a count draws them with no number and no shift, and a number that arrives moves no label.
 *
 * On a page that is read in no connection (a custom page of scope `plugin`, such as the landing: KL5) the hook is called as it is for any page, with a route that names no connection, and what it answers is the sidebar: the skeleton is never drawn there, because its
 * entries are pages of a connection. Where the hook answers `undefined` or no entry that opens something, or the plugin has none, the window draws no sidebar for the page. A hook that answers on its first render draws the sidebar with the page; one that answers later moves the page once.
 *
 * What the sidebar is called on such a page can differ from what it is called on a page of a connection (KL7, `pluginScope`): the navigator there is another list than the tree of a connection's own pages, and its heading says which.
 */
export type SidebarV1 = {
  /** Names the navigation landmark and its tree. */
  readonly label: string;
  /** The title of the sidebar's header. */
  readonly title: string;
  /** What the sidebar is called on a page that is read in no connection, where that is not what it is called on a page of a connection (KL7). Absent: it is called as it is everywhere. */
  readonly pluginScope?: SidebarPluginScopeV1 | undefined;
  /** Local ID of the owner's sidebar extension point. This declaration does not grant or mount an offer. */
  readonly outlet?: string | undefined;
  readonly nodes: readonly SidebarNodeV1[];
  readonly useNodes?:
    | ((context: SidebarContextV1) => readonly SidebarNodeV1[] | undefined)
    | undefined;
  /**
   * More trees under the main one, in this order, as many as the plugin has. A person sizes, closes and opens each, moves it and hides it, and the host remembers it. Absent: one tree, drawn as it always was. A pane is for another way of working with a scope of its own ("Orders" under "Parts"), or
   * for one of several like things that is worked in by itself, not for a kind of thing, which is a group of the main tree. How many the host draws is the host's to say, and never a reason to refuse the plugin. The host's Extensions group stays in the main tree.
   */
  readonly panes?: readonly SidebarPaneV1[] | undefined;
  /**
   * More panes, after those of `panes`: for as many as there are now, such as one for each of what the plugin has found. It is mounted for as long as the sidebar is on the rail, so it reads what the plugin holds or needs to know which panes there are, and never what is in one. `undefined`:
   * not known yet, and the panes that were there in this connection stay. A pane it leaves out goes, and its size, its place, its open groups and whether the person hid it are kept for its `id`. The hooks of a pane are the ones it was first answered with: give one function, and read `context.pane` in it.
   */
  readonly usePanes?:
    | ((context: SidebarContextV1) => readonly SidebarPaneV1[] | undefined)
    | undefined;
  /**
   * The facts of the sidebar's extension point (`outlet`) for the connection the sidebar is for: what a contributor's entry may test (`{ field: 'capabilities', includes: 'logs' }`) and be told, by the names the point declares. A string, a finite number, or a list of at most 64 strings of
   * at most 256 characters; a fact that is anything else is no fact, and a field the point does not declare reaches nobody. It is called with the context `useNodes` is, in a component of its own inside the sidebar's boundary, where it may read a hook of the plugin's own.
   * What it answers is one of three things, and the host never takes one for another. An object is KNOWN: every condition is tested against it, and a field it lacks never matches. `undefined` is NOT KNOWN YET (the data has not arrived, or is being read again): the host keeps what it last knew, so a
   * view that is open stays open and an entry that was listed stays listed, lists no entry with a condition before the first object, and says a restored view is loading, not unavailable, until it comes. A hook that throws or suspends, and a sidebar with no hook, give NO FACTS: every
   * condition fails and an entry with none is listed all the same. Unknown is never taken as true. The facts are read when a condition is tested, not when they are answered: a new object with the same facts withdraws nothing, and answering the same object while they do not change spares the host testing every condition again.
   */
  readonly useOutletContext?:
    | ((
        context: SidebarContextV1,
      ) => Readonly<Record<string, string | number | readonly string[]>> | undefined)
    | undefined;
};

/** What the hooks of a pane are told: what the main tree's hook is, and which pane it is, so that one function serves panes made from data. `open` has the open groups of this tree. */
export type PaneContextV1 = SidebarContextV1 & { readonly pane: string };

/**
 * What the hook of a tree answers. `loading`: the pane's `nodes` stand, else the host says that it loads. `ready`: the tree, whole each time; with no entry that opens anything the host says that nothing is here. `unavailable`: why there is no live tree, which the host says in its own words
 * under the pane's `nodes`, and never as an empty tree. A hook that throws is told so too, with a Retry, and costs no other tree anything. The host draws a bounded number of nodes and levels, says to the person what it left out, and takes a bounded number of answers a second (the last one always).
 */
export type TreeV1 =
  | { readonly state: 'loading' }
  | {
      readonly state: 'ready';
      readonly nodes: readonly SidebarNodeV1[];
      /** Commands of the open pane, after those of `useHeader`. */
      readonly actions?: readonly SidebarPaneActionV1[] | undefined;
    }
  | {
      readonly state: 'unavailable';
      readonly reason: 'no-access' | 'not-lent' | 'not-running' | 'failed';
    };

/**
 * One more tree of the sidebar, in a pane of its own under the main one. It stays the same pane when the tree above it changes from a page to another: its size and its open groups are kept by the plugin and `id`.
 *
 * The page on screen has one current entry in all the trees together: the trees are read in order, and the first entry that fits is it. The tree of a pane that was closed is known as its hook last answered in this connection. A pane with no `useTree` is not drawn where none of its
 * `nodes` can be opened (a page that is read in no connection). The palette lists the entries of `nodes`, by the pane's title and the entry's groups, and never those of the hook alone.
 */
export type SidebarPaneV1 = {
  /** 1 to 128 characters, none of them a control character (the host keeps those for its own keys), unique among the plugin's panes: a word of the plugin's (`orders`), or the name of what the pane is of. The size and the open groups are kept under it, so it stays the same. `main` is the main tree's. */
  readonly id: string;
  /** The pane's header, the accessible name of its tree and the heading of its flyout. One or two words. */
  readonly title: string;
  /** Its one entry in the collapsed sidebar, whose flyout holds the tree. */
  readonly icon: IconName;
  readonly visual?: string | undefined;
  /** The whole tree of a pane with no `useTree`; else what is drawn until the hook has answered. On a page that is read in no connection, only its entries that need none are there. The id of a node is unique in this tree. */
  readonly nodes?: readonly SidebarNodeV1[] | undefined;
  /** The live tree. The host mounts it while the tree can be seen (the pane is open, or its flyout is) and only then, so a closed pane reads nothing. It is one function for as long as the pane is there: what differs between panes is `context.pane`. */
  readonly useTree?: ((context: PaneContextV1) => TreeV1) | undefined;
  /** What the pane's header has. It is mounted while the pane is closed too, so it reads nothing the window does not hold already. */
  readonly useHeader?: ((context: PaneContextV1) => SidebarPaneHeaderV1 | undefined) | undefined;
  /** Its share of the height against the 100 of the main tree, 25 to 100, until the person sizes it. A pane is no higher than what is in it before that. Default 80. */
  readonly size?: number | undefined;
  /** The pane is closed until the person opens it. */
  readonly collapsed?: true | undefined;
};

export type SidebarPaneHeaderV1 = {
  /** What a closed pane still has to say ("2 failed"). It is drawn while the pane is closed. */
  readonly status?: ShellRowStatus | undefined;
  /** The first two are buttons, and the others are in the header's More menu, where the host has Collapse all groups and Reset pane sizes. */
  readonly actions?: readonly SidebarPaneActionV1[] | undefined;
};

/** A command of a pane's header: it opens a page of the plugin, as an entry of the tree does, or runs a function. */
export type SidebarPaneActionV1 = {
  /** Unique in the header. */
  readonly id: string;
  readonly label: string;
  readonly icon: IconName;
  /** Why it cannot run now: it stays where it is, and says so. */
  readonly disabledReason?: string | undefined;
  readonly busy?: boolean | undefined;
} & (
  | {
      readonly page: string;
      readonly params?: Readonly<Record<string, string>> | undefined;
      /** As an entry's: the connection the page is opened in. */ readonly connection?:
        | string
        | undefined;
      readonly onSelect?: undefined;
    }
  | { readonly onSelect: () => void; readonly page?: undefined }
);

/**
 * What a sidebar is called on a page that is read in no connection (KL7: a custom page of scope `plugin`, such as the landing). A member that is left out is the sidebar's own: `title` heads the sidebar, and `label` names its landmark and its tree. A label of its own makes the tree another tree than the one of a page of a
 * connection (the window remembers what the person opened in a tree by the tree's name), which is right: it is another list.
 */
export type SidebarPluginScopeV1 = {
  readonly label?: string | undefined;
  readonly title?: string | undefined;
};

/**
 * A page of any kind and any row type. Each list definition and hook share their row type where the plugin declares them; only this union erases it.
 */
export type PageV1 =
  | ListPageV1<any>
  | FilterListPageV1<any>
  | DetailPageV1
  | OverviewPageV1
  | CustomPageV1;

/**
 * The plugin's entry in the window's rail, the 40 px column left of the sidebar: one entry for every plugin that contributes, and choosing it shows this plugin's sidebar. The entries are
 * ordered by `order`, lowest first; a plugin that gives none sits after every plugin that does, by name, so the order never depends on how the host happens to list its plugins.
 */
export type RailV1 = {
  /** The entry's glyph, a name from the kit's registry. A name the host's kit does not have draws the host's own glyph, as a tab's glyph does. */
  readonly icon: IconName;
  /** What the entry is called: its accessible name and its tooltip. Absent: the plugin's name. */
  readonly label?: string | undefined;
  /** Where the entry sits among the plugins', lowest first. A finite number. */
  readonly order?: number | undefined;
};

/** The state of a panel session, as the host tells a body and a card (ch16 section H): `ended` is a session that finished or was ended, its output kept; `failed` could not start or broke. */
export type PanelSessionStateV1 = 'starting' | 'running' | 'ended' | 'failed';

/** A panel session as a plugin's body and card read it: a record the host holds, never a connection. */
export type PanelSessionV1 = {
  readonly id: string;
  /** The id the panel knows the tool by: `<plugin id>:<tool id>` for a tool of the plugin's own, a host tool's plain id otherwise. */
  readonly tool: string;
  /** What the tab is called. */
  readonly title: string;
  /** The muted qualifier after the title; empty when there is none. */
  readonly scope: string;
  readonly state: PanelSessionStateV1;
  /** When it entered its state, in epoch milliseconds. */
  readonly since: number;
  /** Why it ended or failed, in a sentence; empty while it runs. */
  readonly cause: string;
  /** The resource the session belongs to, a page of the plugin that opened it. */
  readonly route?: RouteV1 | undefined;
};

/** What a body of a tool of the plugin's own is given. A body that streams keeps its buffer while hidden (`visible` false) and may skip the work only a visible body needs. */
export type PanelBodyPropsV1 = {
  readonly session: PanelSessionV1;
  /** The panel is open and this body is the one on screen. A hidden body is not laid out and not painted; its effects keep running, because its session does. */
  readonly visible: boolean;
};

/** A session started from the plugin's tool, `+` in the header or the button of an empty tool. */
export type PanelSessionOpenV1 = {
  readonly title: string;
  readonly scope?: string | undefined;
  readonly route?: RouteV1 | undefined;
  /** Where it starts. Default: `starting`. */
  readonly state?: PanelSessionStateV1 | undefined;
  /** Why, for a session that opens ended or failed. */
  readonly cause?: string | undefined;
};

/** An action of a card: a button. The host shows at most two buttons in all, `Open <resource>` first when the card names a resource with a route. */
export type PanelCardActionV1 = {
  readonly label: string;
  readonly icon?: IconName | undefined;
  readonly onSelect: () => void;
  /** Why the action is unavailable now; the button stays, with this as its reason. */
  readonly disabledReason?: string | undefined;
};

/**
 * What the card of a session says on hover and keyboard focus (ch16 SCD1): the kind of session, the resource it belongs to as a link, a compact list of facts, what it is doing and since
 * when, at most two actions. Every member is optional: a session whose plugin says nothing gets the host's own card. A failed session's card shows its reason and never Stop: nothing is running.
 */
export type PanelCardV1 = {
  /** What kind of session it is ("Logs", "Shell"). Default: the tool's label. */
  readonly kind?: string | undefined;
  readonly icon?: IconName | undefined;
  /** The resource, by its whole display text ("Item orders-api-7d8c6f49b-f8q4m"): a link when it has a `route`, which opens the page through the tab model. */
  readonly resource?:
    | {
        readonly label: string;
        readonly kind?: string | undefined;
        readonly icon?: IconName | undefined;
        readonly route?: RouteV1 | undefined;
      }
    | undefined;
  /** The rows between the resource and the state: a label and its text. A fact with no text is left out. */
  readonly facts?: ReadonlyArray<readonly [label: string, text: string]> | undefined;
  /** The plugin's words for the state ("Streaming") and, for a failure, the cause and the next step in one or two sentences. Default: the state's own word and the session's cause. */
  readonly state?:
    | { readonly label?: string | undefined; readonly reason?: string | undefined }
    | undefined;
  readonly actions?: readonly PanelCardActionV1[] | undefined;
};

/** A tool of the plugin's own in the bottom panel. The host draws the chrome (the tab, the strip of sessions, the card, the close control, the empty state); the plugin draws the body. */
export type PanelToolV1 = {
  /** The tab's text and accessible name: one or two words. */
  readonly label: string;
  readonly icon: IconName;
  /** Where the tab sits among the tools, lowest first. A finite number. */
  readonly order?: number | undefined;
  /** Draws a session of this tool. The host calls it for every session whose body is mounted, inside the tool's own error boundary: a body that throws takes that body down and no other. */
  readonly Body: (props: PanelBodyPropsV1) => ReactNode;
  /** What the card of a session of this tool says. Absent: the host's own card. */
  readonly card?: ((session: PanelSessionV1) => PanelCardV1 | undefined) | undefined;
  /** How a session starts from the tool: the label of the `+` and of the button an empty tool shows, and what opens. `undefined` from `open` opens nothing. Absent: the tool has no `+`. */
  readonly newSession?:
    | { readonly label: string; readonly open: () => PanelSessionOpenV1 | undefined }
    | undefined;
};

/** How the card of a session this plugin opened in a tool of the HOST reads. The body of a host tool is the host's. */
export type PanelSessionsV1 = {
  readonly card?: ((session: PanelSessionV1) => PanelCardV1 | undefined) | undefined;
};

/** The resource owner's locator, captured at the verified launch. No terminal handle, bytes or launch options. */
export type TerminalMenuOriginV1 = {
  readonly surface: 'session-tab' | 'terminal-body';
  readonly route: Pick<RouteV1, 'page' | 'params'>;
  readonly connection: string;
  readonly extensionScopeKey: string;
};

/** Return a point only after a current authorized record matches this session's origin. */
export type TerminalMenuOutletV1 = {
  readonly extensionScopeKey: string;
  /** Opaque witness for the current row used to derive these facts. Host-only; never part of the contributor's input. */
  readonly extensionRoot: ExtensionRootV1;
  readonly outlet: {
    readonly point: string;
    readonly context: Readonly<Record<string, string | number | readonly string[]>>;
  };
};

/** Session cards and the optional menu outlet for the host's terminal tool. */
export type TerminalSessionsV1 = PanelSessionsV1 & {
  readonly useMenuOutlet?:
    | ((origin: TerminalMenuOriginV1) => TerminalMenuOutletV1 | undefined)
    | undefined;
};

/** Open the producer's integrated resource shell, never an arbitrary command. The host supplies the connection. */
export type ResourceShellRequestV1 = {
  readonly record: HostRecord;
  readonly route: Pick<RouteV1, 'page' | 'params'>;
  /** Producer-specific selectors (for example, a selected child). Each must agree with the original route parameters. */
  readonly params?: Readonly<Record<string, string>>;
  /**
   * What the session's tab is called. Name the place the shell is in, in the form a log session of one place has (`orders-api/app`): the tab cuts a long name with a head that gives way and a tail that stays whole, so what tells sessions apart goes last, and two sessions of one name are told apart as twins (`orders-api/app`, `orders-api/app (2)`).
   * Text: the host's text gate cleans it (one line, escapes and control and format characters out, white space one space) and cuts it at 200 characters, what the panel keeps of a title, with the gate's ellipsis. Absent, or nothing once cleaned, the tab is named by the resource's id, as it was before the member. Anything that is not text refuses the request.
   * The name is the tab's and no more: it is no selector, no part of the locator a session's menu is checked against, and it is not told to the producer.
   */
  readonly title?: string | undefined;
};

/** What a plugin brings to the bottom panel. At most two tools of its own (ch16 S114); the sessions it opens in a tool of the host, by the host tool's id. */
export type PanelV1 = {
  readonly tools?: Readonly<Record<string, PanelToolV1>> | undefined;
  /** Session cards remain open to host tool IDs. Only the actual terminal slot admits a menu hook at runtime. */
  readonly sessions?:
    | (Readonly<Record<string, PanelSessionsV1 | TerminalSessionsV1>> & {
        readonly terminal?: TerminalSessionsV1;
        readonly logs?: PanelSessionsV1 & { readonly useMenuOutlet?: never };
      })
    | undefined;
};

/**
 * A source a feed lists, as far as the host draws it: its id (what a line's `source` says; `orders-api/app`), the labels the backend gave it (its values of the feed's dimensions), what it is doing and the words behind it, and
 * whether the selection takes it. Every member but the id is optional: a feed that says no more than the id and the labels is still a feed.
 */
export type LogFeedSourceV1 = {
  readonly id: string;
  /** The values of the source for the dimensions of its feed, by the dimension's key. */
  readonly labels?: Readonly<Record<string, string>> | undefined;
  /** The full name of the source: its tooltip, its copy and its export. The id when the feed gives none. */
  readonly label?: string | undefined;
  /** What the source is doing now. Absent: the feed does not say, and the host takes a listed source to be followed. */
  readonly state?: LogFeedSourceState | undefined;
  /** The feed's last word about the source: why it waits, the attempt to reconnect, how it failed. */
  readonly message?: string | undefined;
  /** Where the source stands in the replay of the lines it already held when its stream opened. */
  readonly replay?: LogFeedSourceReplay | undefined;
  /** The selection takes the source: it streams, or waits for a slot. Absent: the feed does not say. */
  readonly selected?: boolean | undefined;
  /** The selection names the source: it stays selected whatever the rules say. */
  readonly pinned?: boolean | undefined;
  /** Why a waiting source waits (`limit`: the session's limit on the sources that stream at once). A reason the host does not know says nothing. */
  readonly waitingReason?: string | undefined;
  /** The class of the failure of a failed source (`FORBIDDEN`, `NOT_FOUND`, ...). */
  readonly code?: string | undefined;
  /**
   * What the source is drawn as where it is a control of its own: the glyph beside its name in a chip and in a row of the picker, from the window's visual store (a part's key is its resource's with `#<category>/<name>`).
   * Never drawn on a line. Each key is `res:`, `like:`, `type:`, `conn:` or `folder:`; `fallback` is a glyph of the kit's registry.
   */
  readonly visual?: VisualRef | undefined;
};

/** A key the sources of a feed vary by, in the order that matters: the first that varies gives each value a hue, and the values of the keys that vary are what the log's Source column says. */
export type LogFeedDimensionV1 = {
  readonly key: string;
  /** What a person calls it: a facet of the picker. */
  readonly label: string;
};

/** The counts of a session, as the feed says them. A count it does not know is left out, never 0. */
export type LogFeedSummaryV1 = {
  /** How many sources the catalog holds. */
  readonly total?: number | undefined;
  /** How many of them are selected. */
  readonly selected?: number | undefined;
  /** How many hold a slot. */
  readonly streaming: number;
  readonly waiting?: number | undefined;
  readonly pending?: number | undefined;
  readonly failed?: number | undefined;
  /** The class of the failure that holds promotions back, or of the latest failed source; empty or absent when there is none. */
  readonly failureClass?: string | undefined;
  /** How many sources may stream at once now, and the most the feed allows. */
  readonly limit: number;
  readonly ceiling: number;
  /** Counts the changes of the selection, the limit and the catalog; a change of the state of a source does not count. A page of the catalog and the answer to a selection are told apart from a later one by it. */
  readonly revision: number;
  /** The feed has stopped following its catalog: the list is no longer live, and the sources that stream keep streaming. */
  readonly catalogStopped?: boolean | undefined;
  /** How many sources the catalog leaves out, when the feed says. */
  readonly unlisted?: number | undefined;
};

/** Which of the options a session may be opened with the feed's resource supports, each with the word a view shows for it. A view offers an option only when it is here. */
export type LogFeedOptionsV1 = {
  readonly since?: { readonly label: string } | undefined;
  readonly previous?: { readonly label: string } | undefined;
  readonly tail?: { readonly label: string } | undefined;
};

/** Why nothing streams while the feed goes on trying: no source streams, and the sources that are followed are opened again after a failure that may pass. Held through each new attempt. */
export type LogFeedRetryingV1 = {
  readonly failureClass?: string | undefined;
  /** One sentence to show: the class of the failure in words. */
  readonly message: string;
};

/** Why nothing streams while the session stays open: every selected source failed, and none waits for a slot or is not openable yet, so nothing starts by itself. */
export type LogFeedStalledV1 = {
  /** The class of the failure that holds promotions back, or else of the first source that failed. */
  readonly failureClass?: string | undefined;
  /** How many selected sources failed. */
  readonly failed: number;
  /** One sentence to show: the words of the first source that failed. */
  readonly message: string;
};

/**
 * The status of a feed: the kit's, the sources it lists when it can (a feed that lists none says nothing of them), and, for a feed of a SET of sources, the keys they vary by, the counts
 * (`summary`), what the resource supports (`options`), why nothing streams (`stalled`) and how the session ended (`endMessage`). The host says them as they are: it has no word of what the sources are. The same object until
 * something in it changes.
 */
export type LogFeedSnapshotV1 = LogFeedSnapshot & {
  readonly sources?: readonly LogFeedSourceV1[] | undefined;
  readonly dimensions?: readonly LogFeedDimensionV1[] | undefined;
  readonly summary?: LogFeedSummaryV1 | undefined;
  readonly options?: LogFeedOptionsV1 | undefined;
  readonly stalled?: LogFeedStalledV1 | undefined;
  readonly retrying?: LogFeedRetryingV1 | undefined;
  /** True, and for good, once what the feed gave may no longer be shown: a view lets go of every line, source and copy at once. */
  readonly revoked?: boolean | undefined;
  /** The words the end of the session carried, whatever its cause. Absent while it runs and when the end carried none. */
  readonly endMessage?: string | undefined;
};

/** A narrowing by one dimension: the sources whose value for `key` is one of `values`, or, with `not`, is none of them. A source with no value for the key fails a positive filter and passes a negated one. */
export type LogSourceFilterV1 = {
  readonly key: string;
  readonly values: readonly string[];
  readonly not?: boolean | undefined;
};

/** What a search says, kept as a rule: a source matches it when it satisfies every part that is set. */
export type LogSourceRuleV1 = {
  /** Only the sources inside the feed's default rule. */
  readonly defaultsOnly?: boolean | undefined;
  /** A case-insensitive substring of the source's label, id or one of its values of a dimension. */
  readonly text?: string | undefined;
  readonly where?: readonly LogSourceFilterV1[] | undefined;
};

/**
 * Which sources of a session stream: the sources any rule matches, and the ones named in `include` (pinned), and never the ones in `exclude`. A selection with no rule is fixed: sources that join the catalog later are not
 * selected. The default selection is one rule, the default sources: `{ rules: [{ defaultsOnly: true }], include: [], exclude: [] }`, which a feed starts with unless it is opened with another.
 */
export type LogSourceSelectionV1 = {
  readonly rules: readonly LogSourceRuleV1[];
  readonly include: readonly string[];
  readonly exclude: readonly string[];
};

/** What a page of the catalog is asked for: the sources that match the text, every filter and one of the states. */
export type LogSourceQueryV1 = {
  readonly text?: string | undefined;
  readonly where?: readonly LogSourceFilterV1[] | undefined;
  /** The states a source may be in; none: every state but `removed`. */
  readonly states?: readonly LogFeedSourceState[] | undefined;
  /** How many sources a page holds, from 1 to 200. */
  readonly limit?: number | undefined;
};

/** A source of the catalog, as a page lists it. */
export type LogSourceRowV1 = {
  readonly id: string;
  readonly label: string;
  readonly labels: Readonly<Record<string, string>>;
  readonly state: LogFeedSourceState;
  readonly message?: string | undefined;
  readonly code?: string | undefined;
  readonly waitingReason?: string | undefined;
  readonly selected: boolean;
  readonly pinned: boolean;
  /** What kind of source it is, as the feed names it. Optional: the host does not read it. */
  readonly kind?: string | undefined;
  /** The source is inside the feed's default rule: a rule that selects the defaults covers it. */
  readonly default: boolean;
};

/** A value of a dimension, with how many sources have it when the feed knows. */
export type LogFacetValueV1 = { readonly value: string; readonly count?: number | undefined };

/** The values of one dimension among the sources that match every filter but its own: at most twenty, the most frequent first. */
export type LogFacetV1 = {
  readonly key: string;
  readonly values: readonly LogFacetValueV1[];
  /** The dimension has more values than listed: `facetValues` pages through all of them. */
  readonly more: boolean;
};

/** A page of the catalog, in label order and then id. */
export type LogSourcePageV1 = {
  readonly sources: readonly LogSourceRowV1[];
  /** The cursor of the next page, to give back with the same query; absent on the last. */
  readonly next: string | undefined;
  /** The revision of the catalog the page was read at. Optional: the host reads the summary's revision, and not this one. */
  readonly revision?: number | undefined;
  /** How many sources the catalog holds, and how many match the query; absent when the feed does not know. They come with the first page. */
  readonly total?: number | undefined;
  readonly matching?: number | undefined;
  /** The values of each dimension, with counts. They come with the first page. */
  readonly facets?: readonly LogFacetV1[] | undefined;
};

/** A page of the values of one dimension, in value order. */
export type LogFacetValuePageV1 = {
  readonly values: readonly LogFacetValueV1[];
  /** The cursor of the next page; absent on the last. */
  readonly next: string | undefined;
};

/** What a new selection did: the revision it produced (a summary with this revision or a later one reflects it) and the limit after the feed clamped it. */
export type LogSelectionResultV1 = { readonly revision: number; readonly limit: number };

/**
 * The calls that page the catalog of a session and change its selection: what the host's picker asks, and what its chips and its Apply tell. `openLogSession(...)`'s `sources` is this as it is. A call that takes a signal is
 * cancelled when the signal aborts, and rejects with its reason.
 */
export type LogFeedSourcesV1 = {
  /** One page of the catalog: the sources that match the query, from the cursor the previous page gave (undefined for the first). */
  readonly list: (
    query: LogSourceQueryV1,
    cursor: string | undefined,
    signal?: AbortSignal,
  ) => Promise<LogSourcePageV1>;
  /** One page of the values of a dimension that hold `text`, from a cursor (undefined for the first). */
  readonly facetValues: (
    key: string,
    text: string,
    cursor: string | undefined,
    signal?: AbortSignal,
  ) => Promise<LogFacetValuePageV1>;
  /**
   * Replaces the selection, and the limit unless it is left out. It answers the revision it produced and never waits for output; it rejects when the feed refuses, and the host puts the sources back as they were. What the host
   * relies on a feed to honour:
   * - A selection the feed holds already changes nothing, and a source that failed is tried again only when a pin on it changes. Pinning a failed source that was not pinned retries it, whether a rule selects it or not, and the
   *   pin stays. A source that is pinned already is retried by taking its pin away and putting it back: two calls, which the host's Retry sends one after the other as one unit.
   * - The listing (`getSnapshot().sources`) reflects the selection no later than the summary that carries the revision this call answers (a summary with that revision or a later one): until then the host shows what the reader
   *   asked for, and from then on what the listing says.
   * - A source that is selected and live (it streams, waits for a slot or is not openable yet) stays in the listing, whatever the size of the catalog. A feed that lists only some of its sources (`summary.total` is more) lists the
   *   ones that are selected; the host takes a source it saw listed that is no longer listed to be selected still, and hides its lines only when the selection leaves it out.
   */
  readonly select: (
    selection: LogSourceSelectionV1,
    limit?: number,
  ) => Promise<LogSelectionResultV1>;
};

/**
 * What a plugin hands the host to read a log session from: the kit's `LogFeed` and a `close`. `openLogSession(...)` from `@omniviewdev/runtime/ui/v2` returns one as it is (a type test proves it:
 * `logFeedSession.test.ts`, `logFeedSources.test.ts`), so for a real plugin there is nothing to adapt. The host reads it with the kit's log view, a frame at a time, and calls `close` when the session's tab closes or its plugin
 * unloads: `close` releases every listener and what the feed holds in the backend. A `close` that rejects is logged; the feed is closed either way.
 *
 * A feed of a SET of sources lists them with their states (`getSnapshot().sources`), says its counts (`summary`) and has `sources`, the calls that page the catalog and change which sources stream: the host then draws a strip of
 * sources with a picker over the catalog. A feed with no `sources` and several sources listed has the view-only filter: the reader hides sources in the log, and the feed is asked for nothing. So has a session that is over (it
 * ended, failed, was stopped or kept by an unload), whatever its feed has: the reader hides sources in the lines the log still holds, and the feed is asked for nothing.
 */
export type LogFeedV1 = Pick<LogFeed, 'subscribe' | 'read' | 'stats' | 'pause' | 'resume'> & {
  readonly getSnapshot: () => LogFeedSnapshotV1;
  readonly close: () => Promise<void> | void;
  /**
   * The calls that page the catalog and change which sources stream. A feed that has them honours what `select` says (a pin retries a failed source, the listing reflects a selection no later than the summary that carries its
   * revision, a listed source that is selected and live stays listed), since the host's strip, picker and Retry are written against it.
   */
  readonly sources?: LogFeedSourcesV1 | undefined;
};

/**
 * What the host opens a target with when it opens it again (the reader changed Since or Previous): the selection and the limit the session had, which the host keeps, and the options of the resource. A target that is opened for the
 * first time is opened with none of them, and starts with the default selection.
 */
export type LogOpenOptionsV1 = {
  readonly selection?: LogSourceSelectionV1 | undefined;
  readonly limit?: number | undefined;
  /** Start from this time. */
  readonly since?: Date | undefined;
  /** Read the previous instance of each source. */
  readonly previous?: boolean | undefined;
};

/**
 * A log session a plugin asks the host to open: owner decision A20. A session starts from the resource, a plugin's page or command; a panel-side picker is deferred, and when it comes it lists
 * descriptors like this one and calls the same function. So this is plain data and one function, which a registry can hold, list and call again. Everything else is the host's: the tab, the card, the
 * words of the state, the lifecycle.
 */
export type LogTargetV1 = {
  /** Names what is read, as the plugin knows it, and is the same each time the same thing is opened (`item/orders-api/app`): a registry lists by it, comparing it exactly as given. With the plugin it is the session's identity (A22): a target whose session is starting or running is shown, not opened again, and the host answers that session even when it has nowhere to show it. */
  readonly id: string;
  /** What the tab is called. The shell cuts a long one (SCT1): a head that gives way with an ellipsis and a tail that stays whole, so what tells sessions apart goes last (`orders-api/app`). */
  readonly title: string;
  /** The muted qualifier after the title: the connection two sessions of one name are told apart by. */
  readonly scope?: string | undefined;
  /**
   * The resource the lines belong to: its whole display text ("Item orders-api"), the word of the card's button ("Item" makes "Open Item") and its page, a link in the card that opens through the tab model. `addressKey` (the record's
   * `HostRecord.addressKey`) and `type` (its provider and type) give the session's tab the resource's visual as a badge on the tool's glyph, and its type's default when it has none.
   */
  readonly resource?:
    | {
        readonly label: string;
        readonly kind?: string | undefined;
        readonly icon?: IconName | undefined;
        readonly route?: RouteV1 | undefined;
        readonly addressKey?: string | undefined;
        readonly type?: { readonly provider: string; readonly type: string } | undefined;
      }
    | undefined;
  /**
   * Starts the stream, once, when the host opens the session, and again when it reopens the target (with the options it reopens it with). A throw opens no session and is logged. For a real plugin:
   * `(options) => openLogSession({ ..., selection: options?.selection, limit: options?.limit, sinceTime: options?.since, previous: options?.previous })`. The host asks a feed that has `sources` for the selection and the limit it
   * reopened the target with once more, through `sources.select`, when `open` returns (a feed that took them in `open` is not changed by it), so a feed that does not read them runs them all the same. `since` and `previous` are only
   * the plugin's to honour: an `open` that does not read them opens the same session every time.
   */
  readonly open: (options?: LogOpenOptionsV1) => LogFeedV1;
};

/** A session the host opened for a plugin. */
export type LogSessionV1 = {
  /** The id the panel knows the session by. */
  readonly id: string;
  /** Closes the session's tab, and with it the stream. Safe to call again. */
  readonly close: () => void;
};

/**
 * What a plugin's page asks the host to forward (PF1): one port of one resource, to a port of this computer. The plugin says WHICH resource and WHICH ports; the host says the rest. The plugin that asks and the connection are not in the
 * request: the host fills them in from the page's own scope (the plugin's id, and `ContextV1.route.connection`), so a page forwards in its own connection and in no other. The members after the resource's id are the ones the plugin's
 * forwarder reads, written as the runtime's typed start has them (`NetworkerClient.StartResourcePortForwardingSession`): a plugin that holds a `ResourceReference` of the resource, or its body, hands them over as they are. The request has no
 * `route`: the host's networker admits a reference only with a route of the connection the forward is started in, which is the page's, so the host writes that route itself whenever there is a reference. A member this type does not list is not read.
 *
 * THE BOUNDS (PF2). Every text of the request and its size are bounded, and a request over a bound is refused `INVALID_REQUEST`, in words that name the member and the number, before the plugin's forwarder is asked: `resourceId` at most 1024
 * characters, `resourceKey` at most 256, every text in `reference` (a value or a name) at most 1024, `resourceData` at most 64 KiB as the JSON it is sent as (UTF-8) and the whole request, as the host sends it, at most 128 KiB. A value that nests
 * more than 64 levels deep, which one that refers to itself does, is refused too. A text is counted in characters and the sizes in the bytes of the JSON; the host measures without serialising what is far too large.
 */
export type PortForwardRequestV1 = {
  /** The resource whose port is forwarded, by the id the plugin knows it by. A blank id is refused, and so is one of more than 1024 characters. */
  readonly resourceId: string;
  /** The plugin's key for the kind of resource it is, which says which of its forwarders takes the request. Absent: the empty key, which only a forwarder registered under it takes. At most 256 characters. */
  readonly resourceKey?: string | undefined;
  /** The resource's reference, when the plugin holds one. The host's networker admits it only for the connection the forward is started in, which is the page's own: the host writes the route that says so. Every text in it is at most 1024 characters. */
  readonly reference?: ResourceReference | undefined;
  /** The resource's body, for a forwarder that reads it. At most 64 KiB as the JSON it is sent as, and no more than 64 levels deep. */
  readonly resourceData?: Value | undefined;
  /** The port of the resource to forward: a whole number from 1 to 65535. */
  readonly remotePort: number;
  /** The port on this computer: a whole number from 1 to 65535. Absent: the host takes a free one (0 is not a way to say so: it is refused). */
  readonly localPort?: number | undefined;
  /** The transport. Absent: TCP. */
  readonly protocol?: 'TCP' | 'UDP' | undefined;
};

/**
 * A forward the host started for a plugin (PF1), as the page that asked holds it. The forward is the HOST's, not the page's: how long it lives is written at `PanelHostV1.ports`. The answer is frozen. `sessionId` and `localPort` are what the
 * host's session states; `localHost` is there only when the producer states it, and is written so below.
 */
export type PortForwardSessionV1 = {
  /** The id the host and the Ports tool know the forward by. */
  readonly sessionId: string;
  /**
   * The port on this computer that the forward listens on, as the host's session states it (its `local_port`): the port the plugin asked for, or the free one the host took when it asked for none, which is how a plugin learns it. A
   * whole number from 1 to 65535. A forward that the host started and did not state a port for is not answered: it is stopped, and the call is refused.
   */
  readonly localPort: number;
  /**
   * The host the forward listens on, present ONLY when the producer states it (the SDK's `local_host`, from plugin-sdk v0.23.0: an IP address or `localhost`; empty is unknown and the member is absent, a plugin must not read an address into its
   * absence). The host passes it on as stated and reads nothing into it. A plugin takes the forward as reachable only from this computer if and only if the value is `localhost` (ASCII, any case) or an IP address that is loopback once an IPv4-mapped
   * IPv6 address is unmapped (127.0.0.0/8, ::1, ::ffff:127.x.y.z); `0.0.0.0`, `::`, a LAN or a link-local address are reachable from other computers. The Ports tool says a host in its rows in the same way: only when the session carries one.
   */
  readonly localHost?: string | undefined;
  /**
   * Stops this forward: the host closes its session (`ClosePortForwardSession`), which ends the tunnel and removes the forward from the host's list and from the Ports tool. It closes the session the forward was answered with, by that session's
   * id, and asks the host once: a second call, and one made while the first is under way, is the first's outcome (it resolves when the first did, and rejects with the same error when it did not). It resolves for a forward the host no longer has
   * too (the person stopped it in the Ports tool, or another window did): what a caller wants is that it does not run. It rejects with a `PortForwardErrorV1` when the host cannot close it, as it does for a forward whose plugin has stopped
   * (`NOT_FOUND`: the plugin is not there). The host closes by the id alone, and the SDK gives every session a fresh UUID, so the id names this forward and no other. A forwarder that chose ids of its own (the SDK lets it; none we have does) and
   * gave one out twice would let a handle that outlived its forward close the later one: the host's index is overwritten by a later session of the same id, and a handle cannot check what the host does not state. That is a gap of the host and the
   * SDK, and not of this contract's shape. It is the page's way to clean up after what it started, as the `close` of a Logs session is, and nothing calls it for the page (see `PanelHostV1.ports`).
   */
  readonly stop: () => Promise<void>;
  /**
   * Settles once, when the forward has ended, and never rejects. For a forward that has ended already it settles at once. It is the page's: when the page goes away, what
   * waits goes with it and is not called. A page of a tab that is only hidden still hears. Absent on a host that predates it: a plugin tests for it.
   */
  readonly ended?: Promise<{ readonly reason: PortForwardEndReasonV1 }>;
};

/** Why a forward ended (`PortForwardSessionV1.ended`). */
export type PortForwardEndReasonV1 =
  /** Closed through the host: `stop()`, the Ports tool, another window, or the host itself when the connection came to reach another system. */
  | 'stopped'
  /** The tunnel broke, as when what it reaches goes. */
  | 'failed'
  /** Its connection is no longer connected. */
  | 'connection'
  /** Its plugin stopped, crashed or was unloaded. */
  | 'plugin'
  /** It no longer runs, and nothing says why. */
  | 'unknown';

/**
 * The classes of refusal a forward meets (PF1). A code is the host's own when the host's answer has one (the classes of `backend/pkg/apperror`, which the plugin's SDK uses too, read as the runtime's `parseAppError` reads them), and
 * `INVALID_REQUEST` is also what the host says of what it refuses itself, before it asks anything. `ALREADY_EXISTS` is said as `CONFLICT` and `CERTIFICATE_ERROR` as `CONNECTION_ERROR`, because the host's own classes put them together; a
 * class a forward does not meet (an expired traversal, a reset, an incomplete result) and a code a later host adds are `UNKNOWN`, as is an answer that carries no code and has no type to read one from. A plugin that tells one class from
 * another uses a `switch`, with a `default` for the codes it does not act on. The examples below of which refusal arrives as which code (a port in use, a privileged port, UDP, a connection that is not started) were measured on the real host by
 * the review of the host's PR #710, and are not read from the host's Go [INFERENCE].
 */
export type PortForwardErrorCodeV1 =
  /** The request is not one the host or the plugin's forwarder takes: no resource, a port that is not a whole number from 1 to 65535, a protocol that is not TCP or UDP, a text or a body over the host's bounds (the host refuses these itself, in words that name the member and the number: the request's size, a resource id of more than 1024 characters), or one the forwarder does not take (UDP, for a TCP forwarder). */
  | 'INVALID_REQUEST'
  /** The plugin cannot forward ports. */
  | 'UNSUPPORTED'
  /** Access to the resource or the connection is refused, or the call was not made from a user action (a click or a key press): a forward cannot be started from a render, an effect or a timer, and a window whose engine cannot tell the two apart cannot start one. */
  | 'FORBIDDEN'
  /** The connection needs the person to sign in. */
  | 'UNAUTHORIZED'
  /** The host has no such plugin, connection or resource. */
  | 'NOT_FOUND'
  /** The request conflicts with the current state. */
  | 'CONFLICT'
  /** The call was cancelled before the host answered. */
  | 'CANCELLED'
  /** The host or the plugin did not answer in time. */
  | 'TIMEOUT'
  /** The source could not be reached, or the port could not be opened: a privileged port that the system refuses is one. */
  | 'UNAVAILABLE'
  /** The connection is not started, or could not be verified: starting it is what helps. */
  | 'CONNECTION_ERROR'
  /** The request is over a limit: the host's (such as the size of the resource's body), or the window's cap on the forwards a plugin may hold (`limit` of the refusal says the number). */
  | 'RESOURCE_LIMIT'
  /** The plugin's forwarder could not do it, and the host does not say why: a local port that is in use and a resource that no forwarder takes both arrive as this code (a gap of the producer's, which states no more than the class). */
  | 'PROVIDER_ERROR'
  /** The host failed in a way it did not classify. */
  | 'INTERNAL'
  /** The answer has none of the codes above: one that could not be read as an error of the host's, or a class a later host adds. */
  | 'UNKNOWN';

/**
 * What `ports.forward` and a forward's `stop` reject with when they cannot do what was asked (PF1): an `Error` named `PortForwardError`, whose `code` is the class of refusal (`PortForwardErrorCodeV1`), whose `message` is plain words for a
 * person (one sentence: never a stack, a page of output or the host's raw JSON) and whose `cause` is what the host's call rejected with, as the runtime delivered it, for a plugin author to log. A rejection is the only way either call
 * fails: neither throws into the page. The class is the host's, and a plugin cannot import it, so a page tells the error by its name and reads it as this type:
 * `if (error instanceof Error && error.name === 'PortForwardError') { const refusal = error as PortForwardErrorV1; ... refusal.code ... }`.
 */
export type PortForwardErrorV1 = Error & {
  readonly name: 'PortForwardError';
  readonly code: PortForwardErrorCodeV1;
  readonly cause?: unknown;
  /**
   * The number the refusal is about, when the host's own count is what refused: for `RESOURCE_LIMIT` from the window's cap, how many forwards the plugin may hold in the connection (64) or the window in all (128); the message says it in
   * words too. Absent for every other refusal, and for a `RESOURCE_LIMIT` that is the host's own (the size of a body, for instance), which states no number the window knows.
   */
  readonly limit?: number | undefined;
};

/**
 * What a plugin asks of the window's bottom panel. Call it from a user's action on a resource (a command, a click), as owner decision A20 has it, and not from an effect while a page mounts: the panel learns
 * that a plugin is live after the page's own first effects have run, so a call made there is refused. `logs.open` opens a session in the host's Logs tool for a target and answers it, or `undefined` when the host could not (the plugin is not live,
 * the target is not well formed, its `open` threw): the reason is in the console. The panel opens on the new session, as it does for any session the user starts. A target whose session is starting or running is not opened again (A22): that session is answered and `open` is not called, and the panel shows it when it can: a returned handle is the session's, not proof that it is on screen (the host's Logs tool may be gone).
 *
 * The handle is the plugin's and, for `ports`, the connection's too, and a page is given the same one for as long as it lives. It and each member it holds are frozen, so a page cannot replace a member for the others.
 */
export type PanelHostV1 = {
  readonly logs: { readonly open: (target: LogTargetV1) => LogSessionV1 | undefined };
  /** User-initiated, owner-only launch on an attested resource. No session or I/O capability is returned. */
  readonly terminal?:
    | { readonly open: (request: ResourceShellRequestV1) => Promise<void> }
    | undefined;
  /**
   * PF1, PF2. `forward` forwards a port of one of the plugin's resources to this computer and answers the forward (`PortForwardSessionV1`: its id, the port it listens on and a way to stop it, and the address when the producer states one) once the
   * host has started it, and the Ports tool is shown then. It is bound to the plugin and to the connection the page is read in, and fills both in: the request names neither. It rejects with a `PortForwardErrorV1`, in the host's own code and plain
   * words, when the call is not from a user action, when the request names no resource, a port that is not a whole number from 1 to 65535 or a protocol that is not TCP or UDP or is over a bound, when the plugin or the window already holds as many
   * forwards as it may, and when the host could not start the forward. The member is absent on a host that predates it, in a window with no port-forward service, and from the handle of a page that is read in no connection (its route names none, and
   * its plugin has not exactly one connection: with exactly one, that is the connection the page is read in) and of a palette command (nothing says which connection to forward in): a plugin tests for it, `ctx.panel?.ports?.forward`.
   *
   * FROM A USER ACTION ONLY. A forward is started from a click or a key press, never from a render, an effect, a timer or a message: it starts a listener in the plugin's process. The host asks the engine at the call, before it reads the request
   * or awaits anything (`navigator.userActivation.isActive`), and refuses `FORBIDDEN` when none is under way: 'A forward can only be started from a user action: a click or a key press.' An action's activation lasts about five seconds, so a page
   * that awaits slow work between the click and the call (a read from the network, say) may lose it: call `forward` in the handler, or after work that is short. An engine that cannot tell a user action from a script (it has no `navigator.userActivation`)
   * is refused as well, `FORBIDDEN` with words of its own, 'This window cannot tell a user action from a script, so it cannot start a forward.': the rule is gesture only, so a forward cannot be started in such an engine. `stop()` asks for no user action.
   *
   * THE BOUNDS are written at `PortForwardRequestV1`: a request over one is `INVALID_REQUEST`, and the check is made before anything is asked of the plugin's forwarder.
   *
   * THE CAPS. A plugin may hold 64 forwards in one connection and a window 128 in all. A call that would pass either is refused `RESOURCE_LIMIT` with the cap as the error's `limit` and in words: 'This plugin already holds 64 forwards in this
   * connection. Stop one first.' and 'This window already holds 128 forwards. Stop one first.' (the connection's is said when both are full). The window counts a forward from the call, before the host answers, so calls made while the host is still
   * answering are counted, and it counts it until `stop()` of its answer has closed it, until the host says it is closed (the person stopped it in the Ports tool, or another window did) or until its plugin stops. A forward whose tunnel ended on
   * its own is counted until it is closed, as it stays listed. The count is the WINDOW's: the host has no owner of a forward, so across windows, and across a reload of the page, it cannot say how many a window started, and another window counts
   * its own. The caps bound what one window asks, not what the host holds.
   *
   * THE FORWARD'S LIFETIME. A forward belongs to the HOST, not to the page that asked, the window it was asked in or the plugin code that holds its answer: it outlives the page, a reload of it and every window (nothing in the host's networker
   * releases a forward when a page or a window goes: `backend/pkg/plugin/networker` keeps the plugin's sessions with no owner), and nothing the page does ends it but `stop()`. It ends when
   * - `stop()` of its answer is called, or the person (or any window) stops it in the Ports tool: the host closes the session, which ends the tunnel and removes the forward from its list;
   * - its plugin stops, or the app quits: the host stops every tunnel of a plugin that stops (`OnPluginStop`), and of every plugin at shutdown (`ServiceShutdown`); a host that is killed outright is not covered here;
   * - its connection stops or is retired: the SDK cancels the tunnels of a connection that retires, and the session stays listed as Stopped until it is closed [INFERENCE: what retires a connection is the connection's own, and was not read here];
   * - its tunnel ends on its own or fails: the session stays listed as Stopped or Failed until it is closed, which is why the Ports tool can show it and `stop()` can remove it.
   * A page hears of each of these ends by `PortForwardSessionV1.ended`.
   */
  readonly ports?:
    | { readonly forward: (request: PortForwardRequestV1) => Promise<PortForwardSessionV1> }
    | undefined;
};

/** One chip of the chain that narrows a palette search under the plugin's own (ch16 S69): the connection, then a type, then an object. */
export type PaletteChipV1 = {
  readonly kind: 'scope' | 'type' | 'resource';
  /** What the plugin knows the chip by (for a connection, the id a route's `connection` carries). */
  readonly id: string;
  readonly label: string;
};

/**
 * What a palette provider is asked in: plain data, a copy the plugin may keep. The palette asks a plugin's providers when it is searching everywhere and when it is narrowed to that plugin, and never when it is narrowed to
 * another (S69), so `plugin` is the plugin's own id or `null`. `kind` is the filter the user chose under the input: a provider is asked in All, Go to and Commands only.
 */
export type PaletteScopeV1 = {
  /** The id of the plugin the palette is narrowed to, or `null` when it searches everywhere. */
  readonly plugin: string | null;
  /** The chips under the plugin's own, outermost first. Empty when the search is not narrowed below the plugin (or not at all). */
  readonly chips: readonly PaletteChipV1[];
  readonly kind: 'all' | 'goto' | 'commands';
};

/** What a command's argument is made of: JSON, and at most 1,024 characters of it. */
export type PaletteJsonV1 =
  | string
  | number
  | boolean
  | null
  | readonly PaletteJsonV1[]
  | { readonly [key: string]: PaletteJsonV1 };

/**
 * A result as data (C1c): what the palette draws and what choosing it does. A row opens ONE of two things: `route`, a page of this plugin (a list page or an overview page with no parameters, or a detail page with the parameter that names
 * its object: the route of a row of another plugin, or of a page the plugin does not have, is not valid), or `command`, one of the commands this plugin registers under `palette.commands`. The host reads each row when it is
 * answered and leaves out one that is not valid, with a problem for its provider: no row is trusted for its type. The lengths are in characters; text is one line (it is trimmed and its white space collapses).
 */
export type PaletteRowV1 = {
  /** Names the row in its provider and is the same each time the same thing is answered: it is what keeps a row focused while the list changes. At most 256 characters, unique in an answer. */
  readonly id: string;
  /** What the row is called, and what a query is matched against. At most 120 characters. */
  readonly label: string;
  /** The muted words after the label: where it is, what it is. They are matched too, by whole words, below the label. At most 160 characters. */
  readonly secondary?: string | undefined;
  /** Words a query also finds the row by that are never drawn (a short name, an alias). At most 200 characters. */
  readonly keywords?: string | undefined;
  /** The row's glyph, a name from the kit's registry. A name the host's kit does not have makes the row not valid. */
  readonly icon: IconName;
  /** A page of this plugin, in its own route space. A list page takes no parameters; a detail page takes the one that names its object. At most 8 parameters (names of 64 characters, values of 256). */
  readonly route?: RouteV1 | undefined;
  /** One of this plugin's commands, by the id it is registered under, with an argument the host copies. */
  readonly command?: { readonly id: string; readonly arg?: PaletteJsonV1 | undefined } | undefined;
  /** What the row is about, drawn over its glyph from the window's visual store: the object's key, its type's, and the glyph that stands in. Each key is `res:`, `like:`, `type:`, `conn:` or `folder:`; a subject that is not valid makes the row not valid. */
  readonly subject?: VisualRef | undefined;
};

/**
 * What a `search` provider answers instead of a bare list: the rows, in the provider's own order, and what it knows of the rest. `limited` is how many there are in all when it returns fewer ("first 20 of 5,000"); `partial`
 * says a part of the source did not answer, and `message` (at most 160 characters) says why and what to do next, as a plain sentence the palette shows with the run.
 */
export type PaletteAnswerV1 = {
  readonly rows: readonly PaletteRowV1[];
  readonly limited?: number | undefined;
  readonly partial?: boolean | undefined;
  readonly message?: string | undefined;
};

/** Section and scope options common to both kinds of palette provider. */
export type PaletteProviderBaseV1 = {
  /** The heading of the provider's section, 40 characters at most. The palette puts the plugin's name before it ("Acme · Widgets") and calls the source by it in its status line. */
  readonly section: string;
  /** Which filter under the input shows the section besides All: Go to (default) or Commands. */
  readonly filter?: 'goto' | 'commands' | undefined;
  /** `false`: the provider has nothing to say in this scope and is not asked. It runs on the palette's own call and must be cheap; one that throws is asked. */
  readonly supports?: ((scope: PaletteScopeV1) => boolean) | undefined;
};

/**
 * A provider for a SMALL set the plugin already holds (its pages, its commands, its kinds): `match` answers the candidates that could answer, and the palette scores, filters and ranks them (a provider may answer its whole list and
 * ignore the query). It runs synchronously on every keystroke while the palette is open and must be cheap; at most 1,000 rows are read. Its rows are pages (or commands, for a row that carries one).
 */
export type PaletteMatchProviderV1 = PaletteProviderBaseV1 & {
  readonly kind: 'match';
  readonly match: (query: string, scope: PaletteScopeV1) => readonly PaletteRowV1[];
};

/**
 * A provider for a set too large to hold, or that lives elsewhere (the objects of a connection): `search` does its own matching and answers the best rows in order. The palette asks it 150 ms after the last keystroke, aborts
 * `signal` when the query moves on or the palette closes (and drops the answer whether or not the provider honours it), gives up on it after 5 seconds, keeps 20 rows, and says how many there were when `limited` does. Its
 * rows are resources (or commands, for a row that carries one), and they are not ranked again: the provider's order is the order shown.
 */
export type PaletteSearchProviderV1 = PaletteProviderBaseV1 & {
  readonly kind: 'search';
  readonly search: (
    query: string,
    scope: PaletteScopeV1,
    signal: AbortSignal,
  ) => Promise<readonly PaletteRowV1[] | PaletteAnswerV1>;
};

export type PaletteProviderV1 = PaletteMatchProviderV1 | PaletteSearchProviderV1;

/** What a command's `run` may answer: `false`, or `{ ok: false, reason }` (a plain sentence of at most 160 characters), refuses; the palette stays open and says why. Anything else is done. */
export type PaletteCommandResultV1 = {
  readonly ok?: boolean | undefined;
  readonly reason?: string | undefined;
};

/** What a command is told: the plugin it belongs to, and, on a host that has it, what the plugin may ask of the bottom panel (as `ContextV1.panel`). A command runs from the palette and not from a page, so the handle it is given is read in no connection and has no `ports` member: a member that could only refuse is left out. */
export type PaletteCommandContextV1 = {
  readonly plugin: string;
  readonly panel?: PanelHostV1 | undefined;
};

/**
 * A command of the plugin, run when a palette row that names it is chosen (Enter, with any modifier: a command ignores them, S64). The host looks it up again immediately before it runs, so a plugin that has left, or a command
 * it no longer has, is refused with a reason. A throw or a rejection is the command's failure: the palette stays open and says so in the host's words; the plugin's are in the console.
 */
export type PaletteCommandV1 = {
  readonly run: (
    arg: PaletteJsonV1 | undefined,
    context: PaletteCommandContextV1,
  ) => void | boolean | PaletteCommandResultV1 | Promise<void | boolean | PaletteCommandResultV1>;
};

/** An exact observed resource address, without access routing. */
export type PaletteResourceAddressV1 = Pick<
  Readonly<ResourceReference['address']>,
  'provider' | 'type' | 'id'
> & { readonly scope: ReadonlyArray<Readonly<ScopeEntry>> };

/**
 * What a plugin brings to the command palette (C1c, minor: the rule is at the head of this file): providers of results, by id (no colon, at most 64 characters; at most four), and the commands their rows may name. A provider's
 * section is the plugin's own: the palette never mixes two plugins' rows. Absent: nothing.
 */
export type PaletteV1 = {
  readonly providers?: Readonly<Record<string, PaletteProviderV1>> | undefined;
  readonly commands?: Readonly<Record<string, PaletteCommandV1>> | undefined;
  /**
   * Observed resource tie-breaks for the searched plugin, or the active route's plugin when searching everywhere.
   * Keys are exact `typeVisualKey` values. Unlisted types are normal.
   * At most 64 entries, each key at most 1,024 UTF-8 bytes. Invalid entries and oversized declarations have no effect.
   */
  readonly resourcePriorities?: Readonly<Record<VisualKey, 'low' | 'normal' | 'high'>> | undefined;
  /**
   * Map a resource to an existing detail or connection-scoped custom page of this plugin.
   * The host calls this synchronously after verifying the exact resource and binds the result to the verified plugin and connection.
   * Return undefined when no page exists. The target has the same shape as an in-page link; it cannot name a connection.
   */
  readonly resourceTarget?:
    | ((address: PaletteResourceAddressV1) => PageLinkTarget | undefined)
    | undefined;
};

export type ContributionV1 = {
  /** The plugin as the frame names it ("<name> workspace"), and the colour of the sidebar's glyphs. */
  readonly plugin: { readonly name: string; readonly accent?: ShellAccent | undefined };
  /** The plugin's entry in the window's rail. `true` or absent: an entry with the host's own glyph and the plugin's name. */
  readonly rail?: true | RailV1 | undefined;
  readonly sidebar: SidebarV1;
  /** The plugin's pages by id. The id of a sidebar leaf names one of them. */
  readonly pages: Readonly<Record<string, PageV1>>;
  /** The page the window opens first for this plugin, with no URL: a key of `pages`. */
  readonly home: string;
  /**
   * The page the window opens when this plugin is opened and no connection is named: a press on its entry in the rail or on Home, `+`, the palette's row for the plugin, a link that names no connection. A key of `pages` that is a `custom` page with `scope: 'plugin'`, which the plugin
   * draws itself (KL2). With it the window completes no such open by choosing for the person (the connection the plugin was last used in, or its first, or Home): the plugin says what is shown, and the person chooses a connection there (`context.connections.open`). `home` keeps its meaning:
   * the page a chosen connection opens. Absent: such an open is completed as it always was.
   */
  readonly landing?: string | undefined;
  /** What the plugin brings to the bottom panel: tools of its own, and the card of the sessions it opens in a tool of the host. Absent: nothing. */
  readonly panel?: PanelV1 | undefined;
  /** What the plugin brings to the command palette: providers of results and the commands their rows may name. Absent: nothing. */
  readonly palette?: PaletteV1 | undefined;
  /** The dimensions a person narrows a connection by (SC1), at most two, in the order their faces are offered. Absent: none. */
  readonly scopes?: readonly ScopeDimensionV1[] | undefined;
  /** Up to 64 plugin-owned status color refinements, unique by local id. Share the same handles with `Status`; they change paint, not the parent role's meaning or glyph. */
  readonly statusRefinements?: readonly StatusRefinement[] | undefined;
};
