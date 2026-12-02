// The runtime's curated surface for a plugin's NEW-UI bundle: `@omniviewdev/runtime/ui/v1`.
//
// A plugin built for the new shell imports its data hooks from here and from nowhere else in this package. The host serves this module to the
// plugin at run time as one shared instance (`ui-next/plugins/loader`), so a hook here reads the host's QueryClient, its connection readiness
// store and its Wails runtime. It is its own entry, not a subset served under the main entry's name, so TypeScript rejects any other name at
// compile time.
//
// Rules (docs/ui-next/slices/n19-plugin-seam.md, section 2.3):
//   1. A name is added only by a reviewed change to this file AND to the API report (`api/ui-v1.api.md`, `pnpm run api:update`; CI fails on drift).
//   2. Nothing reachable from here may import the previous UI libraries (`@omniviewdev/base-ui`, `ai-ui`, `editors`), the router or Monaco, in
//      source or in declarations: `scripts/check-ui-v1.ts` proves it on the module graph and on `dist/`, and the host's `next` build is checked
//      the same way (`scripts/ui-flavour.test.mjs`).
//   3. A later contract is `./v2` beside this file; this one keeps its meaning (the export name is the version).
//   4. An addition is MINOR: a new name with the types its signature mentions, and nothing that exists is removed, renamed or given another
//      meaning (P1b-1 added `openLogStream` on these terms, and LOGS-MS S2b `openLogSession`). It lands in this file, the report and the list of names in `v1.test.ts` together. An
//      older host's entry lacks the name and a plugin that imports it gets `undefined`, so a plugin that needs a newer name says which host
//      version has it. Anything else is `./v2`.
//
// The values are the owner's data accessors and helpers, the two log stores, a plugin's own saved data and the opaque native-root accessor. No component, no router, no raw RPC.
// The TYPES are the closure of their signatures: every type a hook's parameters or results mention is exported here, so the API report holds the
// whole shape a plugin compiles against and a change to any of them shows in its diff (the build fails on a type that is mentioned and not exported).

import { collectionRootOf, type ExtensionRootV1 } from '../resource/v2/extensionRoot';
import type { HostRecord } from '../resource/v2/host';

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
// The call is an options object, like its neighbours' (`useConnectionReadiness`, `useResources`). The main entry's `useConnectionMetadata(pluginID, connectionID)` is a shipped API that
// plugins of the previous UI call positionally, so it is not changed: this entry's function is a thin wrapper over it (`./useConnectionMetadata`), one cache and one subscription for both.
export { useConnectionMetadata } from './useConnectionMetadata';
export type { UseConnectionMetadataOptions } from './useConnectionMetadata';
export type { ConnectionMetadataState } from '../hooks/connection/useConnectionMetadata';
export type { ConnectionMetadataEntry, ConnectionMetadataError, ConnectionMetadataSnapshot, ConnectionMetadataValue } from '../connection/metadata';

// The catalog, the resolved target and the records of a collection.
export { useResourceTypes } from '../hooks/resource/useResourceTypes';
export { useResolvedResourceTarget } from '../hooks/resource/useResolvedResourceTarget';
export { useResources } from '../hooks/resource/useResources';
export type { AcquiredResourcePage, UseResourcesOptions } from '../hooks/resource/useResources';
/** Returns an opaque handle only for the original record of a currently following native collection view. */
export function extensionRootOf(record: HostRecord): ExtensionRootV1 | undefined {
  return collectionRootOf(record);
}
export type { ExtensionRootV1 } from '../resource/v2/extensionRoot';
export type {
  AuthorityDisclosure,
  HostEnumerateRequest,
  HostRecord,
  HostSourcePage,
  HostSourceStatus,
  ResolvedResourceTarget,
  ResolveTargetRequest,
  ResourceView,
} from '../resource/v2/host';
export type { SourceContinuity, SourceCoverage, SourceMode, SourceSessionState } from '../types/source';
// `Record` is `ResourceRecord` here: a module that exports `Record` shadows the global one for whoever imports it.
export type {
  AccessRoute,
  Count,
  Coverage,
  Dimension,
  EnumerateRequest,
  NativeAuthorityHint,
  NativeQueryDescriptor,
  Operation,
  QueryScope,
  ReadTarget,
  Record as ResourceRecord,
  Representation,
  ResourceAddress,
  ResourceCapability,
  ResourceReference,
  ResourceType,
  ScopeConstraint,
  ScopeEntry,
  SourcePage,
  Value,
} from '../resource/v2/domain';
export type { Schema, SchemaProperty, SchemaType } from '../resource/v2/ancillary';

// A record's body is an exact `Value` tree: `valueToJSON` is its presentation projection, `jsonToValue` its inverse (a test builds a record with it).
export { jsonToValue, valueToJSON } from '../resource/v2/value';

// What the runtime's errors are called and how to read one.
export { ErrorTypes } from '../errors/types';
export type {
  AppError,
  AppErrorAction,
  AppErrorShellAttempt,
  AppErrorShellReason,
  AppErrorShellSource,
} from '../errors/types';
export { isCancelledError, parseAppError } from '../errors/parseAppError';

// A plugin's own saved data (LH2): a JSON value under a key of the plugin's store in the host, read on the first subscriber, swapped on the revision that was read, and followed across windows (`./pluginData` says how it works). A MINOR addition, on the terms of rule 4: a host
// that predates it has an entry without the name, so a plugin tests for it. The contributor's copy of this entry never has it (`ui-next/plugins/host/extensionRuntime.ts`).
export { pluginData } from './pluginData';
export type { PluginData, PluginDataOptions, PluginDataPhase, PluginDataSnapshot, PluginDataSwap } from './pluginData';

// The log viewer's data contract (P1b-1): opens a log session for a target and returns a framework-free store of its lines and its status, with the
// bounds, the pause and the drop counts a viewer needs (src/logStream.ts says how it works). It serves log contract v1: the old shell and the plugins built for it.
export { openLogStream } from '../logStream';
export type {
  LogBatch,
  LogLevel,
  LogLine,
  LogLineOrigin,
  LogSourceInfo,
  LogSourceReplay,
  LogSourceState,
  LogStream,
  LogStreamCause,
  LogStreamMarkers,
  LogStreamOptions,
  LogStreamRequest,
  LogStreamSnapshot,
  LogStreamState,
  LogStreamStats,
} from '../logStream';

// The log viewer's data contract for a SET of sources (LOGS-MS S2b, log contract v2): opens a session on a resource and returns a framework-free store of the lines of the sources that stream and the status of each source, with the bounds, the pause and the
// drop counts of `openLogStream` and the calls that page the catalog of the sources and change which of them stream (src/logSession.ts says how it works). It is a kit `LogFeed` as it is, and the contract's `LogFeedV1`. A MINOR addition, on the terms of rule 4:
// a host that predates it has an entry without the name, so a plugin tests for it. The contributor's copy of this entry has it, bound to the contributor's own plugin and closed when its load ends (`ui-next/plugins/host/extensionRuntime.ts`). `LogLine`,
// `LogBatch` and the words of the replay and of the state of a stream are the ones above: the two stores read lines of the same shape.
export { openLogSession } from '../logSession';
export type {
  LogFacet,
  LogFacetValue,
  LogFacetValuePage,
  LogSelectionResult,
  LogSession,
  LogSessionBatch,
  LogSessionCatalog,
  LogSessionCause,
  LogSessionDimension,
  LogSessionOpenOptions,
  LogSessionOpenRequest,
  LogSessionOption,
  LogSessionOrigin,
  LogSessionSnapshot,
  LogSessionSource,
  LogSessionSourceState,
  LogSessionStalled,
  LogSessionSummary,
  LogSessionSupportedOptions,
  LogSessionWaitingReason,
  LogSourceFilter,
  LogSourcePage,
  LogSourceQuery,
  LogSourceRow,
  LogSourceRule,
  LogSourceSelection,
} from '../logSessionTypes';
