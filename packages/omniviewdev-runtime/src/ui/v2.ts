// The runtime's curated surface for a plugin's NEW-UI bundle: `@omniviewdev/runtime/ui/v2`.
//
// A plugin built for the new shell imports its data hooks from here and from nowhere else in this package. The host serves this module to the
// plugin at run time as one shared instance (`ui-next/plugins/loader`), so a hook here reads the host's QueryClient, its connection readiness
// store and its Wails runtime. It is its own entry, not a subset served under the main entry's name, so TypeScript rejects any other name at
// compile time.
//
// Rules (docs/ui-next/slices/n19-plugin-seam.md, section 2.3):
//   1. A name is added only by a reviewed change to this file AND to the API report (`api/ui-v2.api.md`, `pnpm run api:update`; CI fails on drift).
//   2. Nothing reachable from here may import the previous UI libraries (`@omniviewdev/base-ui`, `ai-ui`, `editors`), the router or Monaco, in
//      source or in declarations: `scripts/check-ui-v2.ts` proves it on the module graph and on `dist/`, and the host's `next` build is checked
//      the same way (`scripts/ui-flavour.test.mjs`).
//   3. A breaking change uses a new subpath. Cut over the host and plugin builds together without keeping the old subpath as an alias.
//   4. An addition is MINOR: a new name with the types its signature mentions, and nothing that exists is removed, renamed or given another
//      meaning. It lands in this file, the report and the list of names in `v2.test.ts` together. Plugins that need a new name state which host
//      version first serves it.
//
// The values are the owner's data accessors and helpers, the log session store, a plugin's own saved data, the one-shot action call, the opaque native-root accessor and the helpers that draw the history's graph. No component, no router, no raw RPC.
// The TYPES are the closure of their signatures: every type a hook's parameters or results mention is exported here, so the API report holds the
// whole shape a plugin compiles against and a change to any of them shows in its diff (the build fails on a type that is mentioned and not exported).

import type { OpenPageOptionsV1, OpenPageTargetV1, SetParamsOptionsV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { collectionRootOf, type ExtensionRootV1 } from '../resource/v2/extensionRoot';
import type { HostRecord } from '../resource/v2/host';
import { noTelemetry, type PluginTelemetry } from './pluginTelemetry';
import type { LinkedResource } from '@omniviewdev/kit';
import { useCallback, useContext, useState } from 'react';
import { OwnViewDoubleContext } from '../viewdata/readsDouble';

/**
 * Says that the calling component holds text a person typed and has not sent: in a view, a tab, a panel, a sheet, a dialog or a page of the plugin. While `unsaved` is true, an automatic update of the plugin waits, and a person's Update, Reload, Disable or
 * Uninstall of it asks first and names the form by `title`, as does a close of its window. In a tab, the tab is marked as unsaved and its page is kept: closing it, reloading it and every move to another place ask, also a link to the same page with other
 * parameters, and moving it to another window is refused until the text is discarded. Only the page's own `setParams`, and Back and Forward between the entries it pushed with it, ask nothing: keep the form drawn across them. Another section or tab of the same page (the own tabs of a detail page or of an overview) does not keep a form that is in
 * one: showing another drops its text with no question, though the tab was marked. Where the text is to outlast that, keep it with `useDraft`. It holds nothing once `unsaved` is false (the form was sent or emptied) or the component is gone, also after it threw; a form that closes and stays mounted passes false,
 * and so does one that opens another page once it is sent, before it does.
 * Pass true only for input worth that question: not for an empty form, nor for one as it opened. A page that reports `unsaved` itself needs no call for the same text. The host's loader replaces the function in the entry it serves, so the plugin is the host's
 * to say; anywhere else it does nothing. A plugin linked for development is not waited for: when a save of its source loads it again, the window says that typed text was lost.
 * A MINOR addition, on the terms of rule 4: a host that predates it has an entry without the name, so a plugin tests for it.
 */
export function useUnsaved(title: string, unsaved: boolean): void {
  // Only a host that draws the plugin has anyone to tell.
  void title;
  void unsaved;
}

/**
 * What a view of a sidebar says its tab shows: an object, by reference, which the window names with its kind in its own words ("web-1 · Pod"), or the words of a place that is no object, which the window puts before the name of the view's plugin ("Spot · Karpenter").
 */
export type ViewTitle = { readonly resource: LinkedResource } | { readonly words: string };

/**
 * Says what the tab of the view that calls it shows, as a person moves within the view. A title names a place, never a state or a count: it changes when the person moves, not when what is there changes. One line, which the window cleans and cuts. The tab keeps it, and
 * says it again when the window opens again, before the view is drawn. `null`: the view shows its own page, whose label the tab has without the call. `undefined`: nothing to say yet (the object is not read), and the tab keeps what it says. Call it where the place is drawn: a part of the view that goes takes its words with it, `null` elsewhere never takes their place, and a view in which nothing calls is called by its entry's label once it is drawn. It does nothing anywhere but
 * in a view of a sidebar that is a tab of its own, and an object that the window shows no page of, or one of another connection, leaves the title as it was.
 * A MINOR addition, on the terms of rule 4: a host that predates it has an entry without the name, so a plugin tests for it.
 */
export function useViewTitle(title: ViewTitle | null | undefined): void {
  // Only a host that draws the view has a tab to name.
  void title;
}

const nothing = (): void => undefined;

/**
 * The parameters of a view that your plugin adds to a sidebar: what the view shows of itself, kept in its tab's address, so that Back and Forward, a restart, Duplicate tab and a copied link (the tab's menu in a browser, Copy link) bring it back.
 * They are what `context.route.params` and `context.setParams` are to a custom page: short texts by name, and the connection is never one of them.
 *
 * `params` is what `parse` makes of them. The address holds whatever a plugin once wrote there, or a person typed into a link, so `parse` is handed `unknown`, as `useDraft`'s is: check what you read and answer `undefined` for what you
 * cannot use. The view then gets `undefined`, as it does where there are none, and a plugin in development is told. `parse` reads its argument alone: it is called again only when the parameters change.
 * **Parameters only choose what is shown.** Never run, confirm or prefill an action from them: anyone can send a link. **Put no password, token or other secret in them**: they are saved to disk with the window's tabs and are in every copied link.
 *
 * `setParams(next, options)` takes the whole set, with the rules of a page's: an empty value names nothing, and `history` is `replace` (the default) or `push`, a new entry that Back leaves. `push` is for a person's press (without one it replaces).
 * The view stays drawn, with what it keeps in state, and nothing is asked about typed text. A call that holds anything but at most 16 texts of at most 1,024 characters each, without control characters, whose address is at most 8 KiB, is ignored
 * whole, with a line in the console: nothing is cut. A call from a view that is no longer the one on screen does nothing: `setParams` is one function while the view is on screen, and another after its tab or its window was hidden.
 *
 * A view anywhere but in a sidebar (a tab of a page, a panel) has no parameters. A host that predates it has an entry without the name, so a plugin tests for it. A MINOR addition, on the terms of rule 4.
 *
 * To open another of your views with parameters, link to it, `page` being the id of its offer, or call `useOpenPage`:
 *
 * ```tsx
 * // In any view of yours, on a page of the connection:
 * <Link to={{ page: 'map', params: { item: name } }}>Show on the map</Link>
 *
 * // In the offer `map`, a view of the sidebar:
 * const readItem = (kept: unknown) => (typeof kept === 'object' && kept !== null && 'item' in kept && typeof kept.item === 'string' ? kept.item : undefined);
 * const [item, setParams] = useViewParams(readItem);
 * return <Map chosen={item} onChoose={(next) => setParams({ item: next })} />;
 * ```
 */
export function useViewParams<T>(parse: (kept: unknown) => T | undefined): readonly [params: T | undefined, setParams: (next: Readonly<Record<string, string>>, options?: SetParamsOptionsV1) => void] {
  // Only a host that draws the view keeps anything of it, and in a test its double (`createViewDouble`). A double is there for a whole test tree or not at all, so the hooks of one draw keep their order.
  const useKept = useContext(OwnViewDoubleContext)?.useViewParams ?? useNoParams;
  return useKept(parse);
}

function useNoParams<T>(_parse: (kept: unknown) => T | undefined): readonly [params: T | undefined, setParams: (next: Readonly<Record<string, string>>) => void] {
  return [undefined, nothing];
}

/**
 * Opens a view that your own plugin adds to the sidebar of the connection the calling view is in, for a person's press where a `Link` cannot stand (a button, a menu item): what `context.openPage` is to a custom page. `target.page` is the id of the
 * view's offer, alone: no other plugin's view can be named, and `target.params` are its parameters (`useViewParams`). It moves the tab as the link does, and `options.newTab` opens a new one. It takes a person's press, one for each call that opens;
 * without one it does nothing. Where that view is not offered in this connection now, the window says so. A call from a view that is no longer on screen does nothing. A host that predates it has an entry without the name, so a plugin tests for it.
 */
export function useOpenPage(): (target: OpenPageTargetV1, options?: OpenPageOptionsV1) => void {
  return useContext(OwnViewDoubleContext)?.openPage ?? nothing;
}

export type { OpenPageOptionsV1, OpenPageTargetV1, SetParamsOptionsV1 };

/** What `useDraft` answers: the value, what changes it (as the setter of `useState` does), and what goes back to the opening value and lets go of what was kept: call it when the form is sent or cancelled. */
export type Draft<T> = readonly [value: T, set: (next: T | ((previous: T) => T)) => void, clear: () => void];

/** What `useDraft` is told beside the title and the opening value. */
export type DraftOptions<T> = {
  /**
   * The thing on the page that the form is for, by a short name that a person knows it by: a port, a row, an object. **Required wherever a page has several** things that one form can be for (a form on each row, a sheet for one port of many, a page that shows
   * one thing after another by `setParams`): without it they share one value, and what was typed for one is sent to another.
   */
  readonly of?: string;
  /** Reads what an earlier load of the plugin kept, so that a new version decides what it can use: answer `undefined` to drop it, which the window says. */
  readonly parse?: (kept: unknown) => T | undefined;
};

/**
 * State for what a person types in a form, which the host keeps: it is there again when the form is drawn again, after another section or tab was shown, the tab was hidden or the window minimized, a view was drawn anew, and the plugin was updated,
 * reloaded, saved in development or stopped. It is kept for this window's tab, this plugin, this place (the page and its object, and the contribution for a contributed view), `title` and `of`: `title` is fixed text that names the form, never built from
 * what is typed, and `of` the thing the form is for. Two forms of one place with one title and one `of` share one value, and a plugin in development is warned of it. A page keeps its place while it changes its own parameters (`setParams`).
 *
 * `initial` is what the form opens with, read once, as by `useState`. While the value differs from it the host keeps it and the tab is marked unsaved, whether the form is drawn or not; set back to it, or `clear`, ends that. It asks before the tab or its
 * window is closed, naming the form and the object, and before the plugin is disabled or uninstalled. It does not ask for a move within the tab, an update or a reload, and an automatic update does not wait. A removed connection takes what was typed for it.
 *
 * Call `clear` when the form is sent or cancelled. A change from a form that is gone, or from a load of the plugin that has ended, does nothing, save the `clear` of a form that wrote the value last. A send that restarts its own plugin has ended the load by
 * the time it answers: call `clear` before it, or the text is there again.
 *
 * The value is plain JSON, in memory only: never on disk or in a log, and no other plugin can read it. Do not keep a password or a token with it: it stays after its form closes.
 *
 * The value stays for as long as this load of the plugin does, whatever its size and shape. Those decide only whether a new load (an update, a reload, a dev save, a restart) gets it: without `parse` it does while it has the shape of `initial` (the same
 * types and keys). One of another shape, one of more than 1,048,576 characters of JSON, and one that would take the window's kept values over 8,388,608 goes when the load ends: an automatic update waits for it and a person's Update or Reload asks, as
 * with `useUnsaved`. A new load that cannot read what it gets drops it, and the window says that typed text was lost. What one load alone holds has no limit of its own: it is the plugin's memory, as state is.
 *
 * The host replaces the function in the entry it serves; anywhere else it is `useState`. A MINOR addition, on the terms of rule 4: a host that predates it has an entry without the name, so a plugin tests for it.
 */
export function useDraft<T>(title: string, initial: T, options?: DraftOptions<T>): Draft<T> {
  // Only a host that draws the plugin has anywhere to keep it.
  void title;
  void options;
  const [opening] = useState(initial);
  const [value, setValue] = useState(opening);
  return [value, setValue, useCallback(() => setValue(() => opening), [opening])];
}

// The connection a page reads through: its readiness, and the list of the plugin's connections. `listConnections` is the list asked once, for code that is not a component (an extension command; the host links a contribution to a copy that lists its own plugin's).
export { useConnectionReadiness } from '../hooks/connection/useConnectionReadiness';
export type { ConnectionReadiness, ConnectionReadinessPhase, UseConnectionReadinessOptions } from '../hooks/connection/useConnectionReadiness';
export { useConnections } from '../hooks/connection/useConnections';
export type { UseConnectionsOptions } from '../hooks/connection/useConnections';
export { listConnections } from './listConnections';
export type { ListConnectionsOptions } from './listConnections';
export type {
  Connection,
  ConnectionAutoConnect,
  ConnectionAutoConnectRetry,
  ConnectionAutoConnectTrigger,
  ConnectionLifecycle,
} from '../bindings/github.com/omniviewdev/plugin-sdk/pkg/types/models';

// What the plugin's backend publishes about a connection (the server's version and address, the API groups that did not answer; HM3): a read that subscribes and fetches, and never connects.
// A fact is current, stale (its last value and why it is not fresh) or unavailable (and why): a page says which, never a value it does not have.
// The call is an options object, like its neighbours' (`useConnectionReadiness`, `useResolvedResourceTarget`). The main entry's `useConnectionMetadata(pluginID, connectionID)` is a shipped API that
// plugins of the previous UI call positionally, so it is not changed: this entry's function is a thin wrapper over it (`./useConnectionMetadata`), one cache and one subscription for both.
export { useConnectionMetadata } from './useConnectionMetadata';
export type { UseConnectionMetadataOptions } from './useConnectionMetadata';
export type { ConnectionMetadataState } from '../hooks/connection/useConnectionMetadata';
export type { ConnectionMetadataEntry, ConnectionMetadataError, ConnectionMetadataSnapshot, ConnectionMetadataValue } from '../connection/metadata';

// The catalog and the resolved target. The records of a collection are read through `useBinding`, below; `useResources` is the main entry's, for the old app.
export { useResourceTypes } from '../hooks/resource/useResourceTypes';
export { useResolvedResourceTarget } from '../hooks/resource/useResolvedResourceTarget';

// What a panel reads, as a plain value (`omniview.binding/v1`), and the one state it is in. `useBinding(binding, projection?)` answers `{ data, state, refresh }`: the records of a `resources` binding, or the one record (or none) of an `object` binding, and a `DataState` that
// says where the binding is (`phase`), how it stands to its owner (`freshness`), whether it is all of what it names (`coverage`, never healthy while `unknown`), which bound cut it short (`truncated`), when the owner last confirmed it (`asOf`) and how much of it there then was (`heldCoverage`, where `coverage` no longer says), who answers it and a failure in
// the host's own words (`error`). `listSourceStateOf` and `detailStateOf` map that state onto the words of the page contract (`ListSourceState`, `DetailState`), so that no plugin writes its own. The host refuses a field that the binding's source does not define, and a source
// that no arm reads yet, and `state` says which field. A MINOR addition, on the terms of rule 4: a host that predates it has an entry without the names, so a plugin tests for them.
export { useBinding } from '../viewdata/useBinding';
export type { BindingData, BindingResult } from '../viewdata/useBinding';
// What a contributed view reads of the plugin whose page it is on: the page's object, the object of a linked or listed row, and the objects of a type that `requires` asks for (`requires.gen.ts`).
export { useObject, useObjects, usePageObject } from '../viewdata/lentHooks';
export type { ObjectRow, ObjectsOptions, Requires, TypeValue } from '../viewdata/lentHooks';
export type { GraphAnswers, GraphRequests } from '../viewdata/binding';
export type { Binding, BindingProjection, CountsAnswer, CountsBinding, HandleBinding, ObjectBinding, PluginGraphBinding, PluginGraphRead, ProblemRow, ProblemsAnswer, ProblemsBinding, ProblemSubject, ReadActionTarget, ReadBinding, ResourcesBinding, SchemaBinding, TypeCount } from '../viewdata/binding';
export { detailStateOf, listSourceStateOf } from '../viewdata/state';
export { linkedRead, readField } from '../viewdata/panelReads';
export type { LinkedRowV2, LinkedV2 } from './extensions/v2';
export type { BindingDetailState, BindingListState, DataCoverage, DataFreshness, DataPhase, DataState, DataTruncation } from '../viewdata/state';
// What the plugin's own checks found on one of its own resources (`ContextV1.findings`): what the Findings section of its page shows, narrowed to the plugin's checks, without evidence, and with the states that keep "not checked" and "could not judge"
// apart from "nothing found". It reads and never writes. A MINOR addition, on the terms of rule 4: a host that predates it has an entry without the name and a context without the member.
export { useConnectionFindings, useFindings } from './findings';
export type { ConnectionFindingsOfV1, ConnectionFindingsV1, ConnectionFindingV1, FindingsHostV1, FindingsV1, FindingV1, MutedTargetV1, NotCheckedV1 } from './findings';

/** Returns an opaque handle only for the original record of a currently following native collection view. */
export function extensionRootOf(record: HostRecord): ExtensionRootV1 | undefined {
  return collectionRootOf(record);
}
export type { ExtensionRootV1 } from '../resource/v2/extensionRoot';
export type {
  AuthorityDisclosure,
  HostEnumerateRequest,
  HostFactValue,
  HostRecord,
  HostSourcePage,
  HostSourceStatus,
  PlainRecord as ResourceRecord,
  ResolvedResourceTarget,
  ResolveTargetRequest,
  ResourceView,
} from '../resource/v2/host';
export type { SourceContinuity, SourceCoverage, SourceMode, SourceSessionState } from '../types/source';
export type {
  AccessRoute,
  ActionRequest,
  PluginActionRequest,
  Count,
  Coverage,
  Dimension,
  EnumerateRequest,
  NativeAuthorityHint,
  NativeQueryDescriptor,
  Operation,
  QueryScope,
  ReadTarget,
  Representation,
  ResourceAddress,
  ResourceCapability,
  ResourceReference,
  ResourceType,
  ScopeConstraint,
  ScopeEntry,
  SourcePage,
  TypeActionTarget,
  TypePresentation,
  StatusCondition,
  WriteOnlyStep,
  WriteOnlyValues,
  ColumnCellKind,
  ColumnHint,
  ConditionsHint,
  FieldPath,
  Value,
} from '../resource/v2/domain';
export type {
  ActionAvailability,
  ActionCancellation,
  ActionCondition,
  ActionConfirmation,
  ActionDescriptor,
  ActionEffect,
  ActionOrigin,
  ActionPresentation,
  ActionPreviewMode,
  ActionProviderAccess,
  ActionScalar,
  ActionScope,
  Schema,
  SchemaProperty,
  SchemaType,
} from '../action/types';

// The measurements of the records a page shows (B-33). The plugin's backend serves them through the SDK's finite metric capability; the host admits, batches, caches and polls, and pauses while the window is hidden. A page asks
// for its records' latest values or their trend over a moving window and never schedules a read of its own: `useTableMetricObservation` asks for the rows a table has on screen (its cells register them), `useMetricObservation`
// for the targets it names (an object's page), and `useMetricCatalog` says what a source serves for a type before anything is asked. They are the main entry's own hooks, in the runtime's own types. A MINOR addition, on the terms
// of rule 4: a host that predates it has an entry without the names, so a plugin tests for them.
export { useMetricCatalog, useMetricObservation } from '../hooks/metric/useMetricObservation';
export type { MetricObservation, PreparedMetricResult, UseMetricCatalogOptions, UseMetricObservationOptions } from '../hooks/metric/useMetricObservation';
export { useTableMetricObservation } from '../hooks/metric/useTableMetricObservation';
export type { TableMetricObservation, UseTableMetricObservationOptions } from '../hooks/metric/useTableMetricObservation';
export type {
  MetricCatalog,
  MetricDescriptor,
  MetricSource,
  MetricTarget,
  MetricTargetReference,
  PreparedMetricPoint,
  PreparedMetricReference,
  PreparedMetricUnit,
} from '../hooks/metric/types';

// The schema of a type, or of one field of it, is read through `useBinding` with a `schema` binding (above): there is no other path to a schema in this entry. `SchemaAnswer` is what such a binding answers.
export type { AuxiliarySchemaTarget, SchemaTarget } from '../resource/v2/domain';
export type {
  BranchCondition, EditorSchemaDocument, EditorSchemaResult, EditorSchemaStatus, FieldInfo, HostEvaluation, PathSegment, PathSegmentKind, SchemaAnswer, SchemaConstraint, SchemaFieldType, TypeOverlay,
} from '../resource/v2/schema';

// One action of a plugin's backend, run once (B-34): `callAction({ pluginID, request, signal? })` asks the host to run a unary action and answers the value to its caller. It is the reverse of the main entry's `useExecuteAction`: nothing is kept in the query client, nothing is
// invalidated and no notification is raised. The host obtains any required confirmation and leaves quiet reads out of activity. A rejection holds the host's public problem and nothing else.
// A contributor is given no copy of it (`ui-next/plugins/host/extensionRuntime.ts`), and a plugin's own page is given one that runs only for its own plugin (`ui-next/plugins/loader/importBundle.ts`).
export { callAction } from './callAction';
export type { CallActionOptions } from './callAction';

// One action of a plugin's own catalog that a page starts (`runAction({ pluginID, request, signal? })`), answered as an outcome: its value, the host's class and sentence of a failure, a cancellation, or a denial. The host runs it as a run that the window started from a row menu: it
// asks the person in the native window when the action needs it, as it does for a press, so the page requests and never approves. `callAction` is the quiet lane for reads, and the host refuses an action that is not a read on it. It is a narrowed call that the host sanctions, not a security boundary: the page shares its window's JavaScript
// realm. A contributor is given no copy of it (`ui-next/plugins/host/extensionRuntime.ts`), and a plugin's own page is given one that runs only for its own plugin (`ui-next/plugins/loader/importBundle.ts`). The one host action it takes is the apply,
// `omniview/resource.apply.v1`, on the record the page on screen shows: the window's gate builds the request it sends (`ui-next/plugins/loader/pageApplyGate.ts`). A MINOR addition, on the terms of rule 4: a host that predates it has an entry without the name, so a plugin tests for it.
export { runAction } from './runAction';
export type { ActionOutcome, RunActionOptions } from './runAction';

// The page that shows a resource, opened from code that has no link to put it behind (a press on a menu item, a canvas node): `openResource(resource, activation?)` asks the window to open the page of the plugin that serves the resource, in the connection it is in, as a `Link` to
// the same resource (the kit's `LinkTarget` with a `resource`) does, and answers at once whether it did. It navigates and reads nothing: the page it opens reads under the same reach as any page. A MINOR addition, on the terms of rule 4: a host that predates it has an entry without
// the name, so a plugin tests for it. A contributor is given no copy of it (`ui-next/plugins/host/extensionRuntime.ts`): what it draws links through the kit, and its Body opens nothing.
export { openResource } from './openResource';
export type { OpenedResource } from './openResource';

// What a window and a plugin share of drawing the history's graph: the scene of a neighbourhood as the kit's canvas draws it, the rows and the comparisons of the versions of one resource as the kit's list and diff draw them, and what a read made again does with what a page
// holds. Each is pure and reads the hub's answers as plain data (the `Read*` types, which the generated model satisfies). The caller supplies its words (`SceneWords`, `VersionWords`); the built-in lenses provide default labels. The helpers return the kit's data
// types, which this entry names and does not import at run time (the kit carries a stylesheet, and `scripts/check-ui-v2.ts` fails a script of this entry that imports it): the kit's functions that they call are an argument too (`GraphKit`: its `parseInstant`, `justBefore` and
// `diffRecords`). A MINOR addition, on the terms of rule 4: a host that predates it has an entry without the names, so a plugin tests for them.
export {
  axisChangesOf,
  defaultVersionRow,
  gapSpansOf,
  ghostOf,
  graphAttributes,
  graphHintAttributes,
  graphLensChoices,
  graphLenses,
  hueOf,
  idOfEdge,
  instantOfVersionRow,
  joinTail,
  joinVersions,
  membersOf,
  notedGroups,
  offeredGraphLenses,
  projectGraph,
  recordedOfVersion,
  roleOf,
  sameNeighbourhood,
  sceneOf,
  settledMillis,
  versionAt,
  versionDetailOf,
  versionRowsOf,
  versionsCompare,
  visualOf,
  withGhost,
} from '../graph';
export type {
  ChangesTail,
  GraphGroupBy,
  GraphKit,
  GraphLens,
  GraphProjection,
  GraphProjectionEdge,
  GraphProjectionOptions,
  NamedResource,
  ReadChange,
  ReadChanges,
  ReadCoverageResult,
  ReadDetails,
  ReadEdge,
  ReadEndReason,
  ReadGap,
  ReadNeighbourhood,
  ReadNode,
  ReadNodeState,
  ReadPopulation,
  ReadReference,
  ReadResource,
  ReadVersion,
  RecordedFact,
  RecordedVersion,
  RecordedWhen,
  RemovalEntry,
  Scene,
  SceneEdge,
  SceneGhost,
  SceneKindFacet,
  SceneNode,
  SceneOptions,
  SceneRelationshipFacet,
  SceneStub,
  SceneWords,
  VersionCause,
  VersionCompare,
  VersionDetail,
  VersionEntry,
  VersionRowEntry,
  VersionRows,
  VersionWords,
} from '../graph';

// Signals: what a subject has (`useSignalCatalog`), and its values once or watched (`useSignalQuery`). A page or a view reads its own plugin's subjects, whatever a subject names.
// A MINOR addition, on the terms of rule 4: a host that predates it has an entry without the names, so a plugin tests for them.
export { useSignalCatalog } from '../signals/useSignalCatalog';
export type { SignalCatalog, SignalClaim, SignalFailure, SignalSourceClaim } from '../signals/useSignalCatalog';
export { useSignalQuery } from '../signals/useSignalQuery';
export type { SignalQuery, SignalQueryOptions, SignalRange, SignalResult, SignalSeries } from '../signals/useSignalQuery';
// The signals of the rows of a table that are in view, watched as one request. As above.
export { useTableSignalDemand } from '../signals/useTableSignalDemand';
export type { TableSignalDemand, UseTableSignalDemandOptions } from '../signals/useTableSignalDemand';
// The events of a subject as rows that the kit's `EventList` draws. As above.
export { useSignalEvents } from '../signals/useSignalEvents';
export type { SignalEventRow, SignalEvents, SignalEventsOptions } from '../signals/useSignalEvents';
export type { SignalSubjectRequest } from '../signals/request';
export type { SignalLabel } from '../signals/frame';

// The demand of a canvas for signals: `useGraphSignalDemand(subjects, measures, enabled)` batches the subjects of the nodes in view, at most 256 of them, 120 ms after the view goes quiet, no later than 250 ms after its first change and no more than once per 250 ms, and publishes nothing while the tab is hidden or `enabled` is off.
// The canvas names the subjects in view (the kit's `onVisibleNodes`) and either the metric ids to collect or `'catalog'`; the hook only schedules and bounds that demand. It reads no graph, no catalog and no metric: the caller asks `useMetricCatalog` and `useMetricObservation` for what it publishes.
// A MINOR addition, on the terms of rule 4: a host that predates it has an entry without the name, so a plugin tests for it.
export { useGraphSignalDemand } from '../hooks/metric/useGraphSignalDemand';
export type { GraphSignalDemand, GraphSignalSubject } from '../hooks/metric/useGraphSignalDemand';

// The visuals the host resolved (packs, user rules and inheritance are the host's; nothing here evaluates one), by key: a resource or one of its
// parts, something that is no resource yet, a resource type, a connection, a folder. A key is built by these functions alone. `useVisual` reads one (the object's, else its type's);
// the kit's `ResourceGlyph` draws one through the `VisualSourceProvider` the host mounts with `visualSource`. A key that no open view covers
// (a tab's resource) is kept current by `useWatchedVisual`.
export { connectionVisualKey, describedVisualKey, folderVisualKey, resourceVisualKey, typeVisualKey } from '../visuals/keys';
export type { DescribedFacts, VisualKey } from '../visuals/keys';
export { useVisual, useWatchedVisual } from '../visuals/useVisual';
export { visualSource } from '../visuals/host';
export type {
  GraphChipFormat,
  GraphChipHint,
  GraphHints,
  GraphRelationHint,
  GraphSelector,
  GraphTypeHint,
  HostRecordVisuals,
  VisualMode,
  VisualReader,
  VisualStyle,
  VisualTone,
} from '../visuals/types';

// A record's body is the JSON it is, and a page reads it as it stands. What compares, edits or sends a value reads the exact `Value` with `exactBody` or `exactAt`. An action takes a `Value` and answers one:
// `jsonToValue` makes one, and `valueToJSON` is its presentation projection.
export { exactAt, exactBody, jsonToValue, valueToJSON } from '../resource/v2/value';
export type { BodyKinds, PlainBody, PlainValue } from '../resource/v2/value';

// What the runtime's errors are called and how to read one.
export { ErrorTypes } from '../errors/types';
export type {
  AppError,
  AppErrorAction,
  AppErrorProviderAccess,
  AppErrorShellAttempt,
  AppErrorShellReason,
  AppErrorShellSource,
} from '../errors/types';
export { isCancelledError, parseAppError } from '../errors/parseAppError';

// The types of the graph handle that a plugin's pages are given (`ContextV1.graph`: the typed reads of the graph of the plugin's own connections) and what its reads answer. The handle is the host's and every page has it; a plugin's tests of a view
// make a stand-in with `createGraphDouble` (`@omniviewdev/runtime/ui/testing`).
export type { GraphAnchorV1, GraphByHandleV1, GraphHandleTargetV1, GraphHostV1, GraphLinkedByHandleV1, GraphPageActionRun, GraphPageActionRunsRequest, GraphPageActionRunsResult, GraphPageChangesRequest, GraphPageInfo, GraphReadOptionsV1, GraphResourceTarget, GraphShowRequestV1, GraphShowResultV1 } from './graphHost';
export type {
  GraphActionRun,
  GraphActionRunsRequest,
  GraphActionRunsResult,
  GraphCatalogRequest,
  GraphCatalogResult,
  GraphCause,
  GraphChangeKind,
  GraphChanges,
  GraphChangesRequest,
  GraphCoverage,
  GraphCoverageRequest,
  GraphCoverageResult,
  GraphDependents,
  GraphDependentsRequest,
  GraphDiffRequest,
  GraphEdge,
  GraphEdgeChange,
  GraphEndReason,
  GraphExplainRequest,
  GraphExplanation,
  GraphFindRequest,
  GraphGap,
  GraphHistoryBuildReason,
  GraphHistoryCoveredConnection,
  GraphHistoryDetails,
  GraphHistoryInfo,
  GraphHistoryInfoRequest,
  GraphHistoryInstant,
  GraphHistoryNodeState,
  GraphHistoryOlderDetails,
  GraphHistoryOlderDetailsState,
  GraphHistoryReason,
  GraphHistoryRecordedType,
  GraphHistoryRecording,
  GraphHistoryRemovalFailure,
  GraphHistoryRequest,
  GraphHistoryResult,
  GraphHistoryTypeState,
  GraphLinked,
  GraphLinkedRequest,
  GraphMatch,
  GraphMatches,
  GraphNeighbourhood,
  GraphNeighbourhoodRequest,
  GraphNode,
  GraphNodeChange,
  GraphOrigin,
  GraphPath,
  GraphPathRequest,
  GraphPopulation,
  GraphPopulationCoverage,
  GraphResource,
  GraphSense,
  GraphTarget,
  GraphTruncation,
  GraphUnit,
  GraphUnread,
  GraphUnreadReason,
  GraphVersion,
  GraphVia,
} from '../resource/v2/graph-history';

// The key of an address: the bytes Go writes for it, the same text as `HostRecord.addressKey` and a hub resource's `addressKey`, or `undefined` for an address Go refuses. It is the one key function: a plugin compares resources by it and keys its own maps with it,
// and takes the key of a record it holds from `record.addressKey`. A MINOR addition, on the terms of rule 4. It replaces the key function this entry had before, whose text had no version tag and was not the bytes Go writes.
export { addressKey } from '../resource/v2/addressKey';

// The names a resource has in the history, written as the host writes them (a scope key, a population), and what tells which resources a read could not observe (`coverage.unobserved`) and which populations a coverage read
// is asked about: the same text on both sides, so a view and the host agree on the population a resource is in. Pure. A MINOR addition, on the terms of rule 4.
export { coverageUnitsOf, populationOf, scopeKeyOf, sortedScope, unobservedSet } from '../graph/scope';
export type { UnobservedPopulations } from '../graph/scope';

// A plugin's own saved data (LH2): a JSON value under a key of the plugin's store in the host, read on the first subscriber, swapped on the revision that was read, and followed across windows (`./pluginData` says how it works). A MINOR addition, on the terms of rule 4: a host
// that predates it has an entry without the name, so a plugin tests for it. The contributor's copy of this entry never has it (`ui-next/plugins/host/extensionRuntime.ts`).
export { pluginData } from './pluginData';
export type { PluginData, PluginDataOptions, PluginDataPhase, PluginDataSnapshot, PluginDataSwap } from './pluginData';

// The telemetry of the plugin's own page (plans/03 section 2.13): `telemetry()` answers the handle the host issued for the page, which records only what the `telemetry.ui` block of the plugin's manifest declares. The host's loader
// replaces the function in the entry it serves a page, so the handle is the page's own and no plugin names another; anywhere else (this entry used outside a plugin's page, or by the host) it answers a frozen handle that records nothing.
// A MINOR addition, on the terms of rule 4: a host that predates it has an entry without the name, so a plugin tests for it. The host's recorder and the clients of its own telemetry service are never part of this entry.
export function telemetry(): PluginTelemetry {
  return noTelemetry;
}
export type { PluginTelemetry, PluginTelemetryAttrs, PluginTelemetrySpan, PluginTelemetryValue } from './pluginTelemetry';

// The log viewer's data contract for a SET of sources (LOGS-MS S2b, log contract v2): opens a session on a resource and returns a framework-free store of the lines of the sources that stream and the status of each source, with the bounds, the pause and the
// drop counts a viewer needs and the calls that page the catalog of the sources and change which of them stream (src/logSession.ts says how it works). It is a kit `LogFeed` as it is, and the contract's `LogFeedV1`. A MINOR addition, on the terms of rule 4:
// a host that predates it has an entry without the name, so a plugin tests for it. The contributor's copy of this entry has it, bound to the contributor's own plugin and closed when its load ends (`ui-next/plugins/host/extensionRuntime.ts`).
export { openLogSession } from '../logSession';
// The same log store over a logs signal of one subject (src/signals/logs.ts): the lines of the sources that stream, their states, and the calls that page them and change which of them stream. A MINOR addition, as above.
export { openSignalLogs } from '../signals/logs';
export type { SignalLogRequest } from '../signals/logs';
export type {
  LogBatch,
  LogFacet,
  LogFacetValue,
  LogFacetValuePage,
  LogLine,
  LogLineLevel,
  LogLineOrigin,
  LogSelectionResult,
  LogSession,
  LogSessionBatch,
  LogSessionCatalog,
  LogSessionCause,
  LogSessionDimension,
  LogSessionOpenOptions,
  LogSessionContinuation,
  LogSessionOpenRequest,
  LogSessionOption,
  LogSessionOrigin,
  LogSessionSnapshot,
  LogSessionSource,
  LogSessionSourceState,
  LogSessionRetrying,
  LogSessionStalled,
  LogSessionSummary,
  LogSessionSupportedOptions,
  LogSessionWaitingReason,
  LogSourceFilter,
  LogSourcePage,
  LogSourceQuery,
  LogSourceReplay,
  LogSourceRow,
  LogSourceRule,
  LogSourceSelection,
  LogSourceVisual,
  LogSourceVisualInput,
  LogStreamState,
  LogStreamStats,
} from '../logSessionTypes';
