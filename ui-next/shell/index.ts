// The shell's public surface: the frame, the registration a screen hands it, and the tab model a host builds to drive it. Everything else in this directory is internal.
export { Shell } from './Shell';
export type { ShellProps } from './Shell';
export { inspectorRoom } from './useInspectorRoom';
export type {
  ShellInspector,
  ShellLaneFace,
  ShellRail,
  ShellRailEntry,
  ShellRailFooter,
  ShellRegistration,
  ShellScopePicker,
  ShellPaneAction,
  ShellSidebar,
  ShellSidebarPane,
} from './registration';
export type { PageTab } from './tabs/PageHost';
export { useDrawnPage, usePageLocation } from './tabs/drawn';
export type { DrawnPage } from './tabs/drawn';
export { PAGE_HOLD_MS, SettleContext, useReportSettled, WindowSettledContext } from './tabs/settle';
export { TAB_PALETTE_COMMANDS, tabCommands } from './tabs/commands';
export { platformOf } from './core/chords';
export { clip, createTabsStore, dispositionOf, LIMITS, normaliseRoute } from './core/tabs';
export type {
  Contributions,
  Description,
  Destination,
  Face,
  Location,
  ModifierEvent,
  Route,
  RouteInput,
  TabId,
  TabsStore,
  VisualSubject,
} from './core/tabs';
export type { ResourceIdentity } from './panel/resourceSubject';
export { isNativeWindow } from './core/native';
export { CaptionBar } from './WindowControls';
export {
  activePageOf,
  createTabContextStore,
  derivePageContext,
  PAGE_CONTEXT_LIMITS,
} from './core/context';
export type {
  ActivePage,
  PageContextV1,
  PageInput,
  PageKindV1,
  PanelToolV1,
  ScopeDimensionV1,
  SelectionV1,
  PageInstance,
  TabContextStore,
  TabParts,
} from './core/context';
export {
  createPanelStore,
  restorePanel,
  createPanelSaver,
  toolIdOf,
  HOST as PANEL_HOST,
  MAIN_PANE,
  paneKey,
  PANE_WEIGHT,
  resetPanes,
  sidebarPanes,
} from './core/panel';
export { focusPane, paneDefaults } from './paneRegions';
export type {
  PanelStore,
  PanelState,
  PluginTools,
  Session as PanelSession,
  SessionInput as PanelSessionInput,
  SessionState as PanelSessionState,
  ToolInput as PanelToolInput,
} from './core/panel';
export type {
  PanelBindings,
  PanelCard,
  PanelCardAction,
  PanelEmpty,
  PanelLink,
  PanelNewSession,
} from './panel/host';
export {
  browserSave,
  completeLogCard,
  createLogStreams,
  DEFAULT_SELECTION,
  LogsBody,
  logCardOf,
  LOGS_EMPTY,
  LOGS_TOOL,
  LOGS_TOOL_ID,
  nativeSave,
  sessionLogKeep,
  summaryFact,
} from './panel/logs';
export type {
  LogFeedHandle,
  LogFeedStatus,
  LogFeedStatusStore,
  LogOpened,
  LogOpenOptions,
  LogSelectionResult,
  LogSessionRecord,
  LogSourceCatalog,
  LogSourceSelection,
  LogStreams,
  LogTarget,
  SaveRoute,
} from './panel/logs';
export { copyToClipboard } from './panel/logs/clipboard';
export {
  hostKnowsPage,
  loadSession,
  newsSlot,
  ranOldInterface,
  resolveWindowName,
  SUPPLIED_SLOT,
  takeSuppliedSession,
  windowStorage,
  withoutTabs,
} from './session';
export { defaultKeymap } from './core/keymap/keymap';
export type { Keymap } from './core/keymap/keymap';
export { chordGlyphs } from '@omniviewdev/kit';
export type { LoadedSession, WindowState } from './session';
export { createPaletteStore, seedChips } from './core/palette';
export type {
  Candidate as PaletteCandidate,
  CommandOutcome as PaletteCommandOutcome,
  CommandRef as PaletteCommandRef,
  OpenPalette,
  PaletteSeam,
  PaletteStore,
  Provider as PaletteSource,
  ProviderAnswer as PaletteAnswer,
  SearchScope as PaletteScope,
} from './core/palette';
export { createAnnouncer } from './palette/host';
export type { Announcer, PaletteBindings } from './palette/host';
export {
  equaliseTool,
  focusSashOfActivePane,
  moveToPane,
  togglePanel,
  togglePanelMaximized,
} from './panel/focus';
export { createNoticesStore } from './core/notices';
export type {
  Availability as NoticeAvailability,
  CommandRef as NoticeCommandRef,
  NoticesOptions,
  NoticesStore,
  Producer as NoticesProducer,
} from './core/notices';
export { createNoticesAnnouncer } from './notices/host';
export type { NoticesAnnouncer, NoticesBindings } from './notices/host';
export { useMaybeNotices, useNotices } from './notices/context';
export { createCentre } from './notices/centreControl';
export type { Centre } from './notices/centreControl';
export { loadNotices, noticesStorage } from './notices/storage';
export type { LoadedNotices, NoticesStorage } from './notices/storage';
export { createSettingsControl } from './settings/host';
export type { SettingsControl, SettingsControlOptions } from './settings/host';
export { pluginTarget } from './settings/model/target';
export { WindowKindScreen } from './settings/WindowKindScreen';
export { resolveWindowKind } from './settings/windowKind';
export type { WindowKind } from './settings/windowKind';
export {
  ACCESSIBLE_VIEW_CHORD,
  ACCESSIBLE_VIEW_COMMAND,
  createTerminals,
  NEW_TERMINAL,
  SCREEN_READER_COMMAND,
  screenReaderSaid,
  TERMINAL_TOOL,
  TERMINAL_TOOL_ID,
} from './panel/terminal';
export type {
  ScreenReaderChoice,
  Terminals,
  TerminalsOptions,
  TerminalsRestored,
  TerminalFeedHandle,
  TerminalFeedSnapshot,
  TerminalTarget,
} from './panel/terminal';
export { createPorts, PORTS_TOOL, PORTS_TOOL_ID, revealPortsTool } from './panel/ports';
export type { PortNames, Ports, PortsDeps, PortsOptions } from './panel/ports';
