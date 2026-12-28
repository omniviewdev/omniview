// The host's Logs tool: what a plugin hands over to open a session (`LogTarget`), the registry that owns the feeds (`createLogStreams`), the body that draws one (`LogsBody`) and the words of the
// tool, its card and its empty state. docs/ui-next/status/P1b-3a.md says how they fit together.
export { logCardOf } from './card';
export { DEFAULT_SELECTION } from './catalog';
export type {
  LogFacet,
  LogFacetValue,
  LogFacetValuePage,
  LogSelectionResult,
  LogSourceCatalog,
  LogSourceFilter,
  LogSourcePage,
  LogSourceQuery,
  LogSourceRow,
  LogSourceRule,
  LogSourceSelection,
} from './catalog';
export type {
  LogFeedHandle,
  LogFeedStatus,
  LogOpenOptions,
  LogSourceListing,
  LogStalled,
  LogSummary,
  LogSupportedOptions,
  LogTarget,
} from './feed';
export { sessionLogKeep } from './kept';
export { createLogStreams } from './LogStreams';
export type {
  LogFeedStatusStore,
  LogOpened,
  LogReopened,
  LogSessionRecord,
  LogStreams,
  LogStreamsOptions,
} from './LogStreams';
export type { LogReadChange, LogReads, LogSince, LogSinceId } from './reads';
export { LogsBody } from './LogsBody';
export { browserSave, nativeSave } from './save';
export type { FileSink, NativeSaveHost, SaveDialog, SaveRoute } from './save';
export { causeSentence, sessionStateOf, stateWords } from './state';
export { LOGS_EMPTY, LOGS_TOOL, LOGS_TOOL_ID } from './tool';
export { completeLogCard, summaryFact } from './card';
