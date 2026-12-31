import {
  SheetMarkProvider,
  EmptyState,
  ErrorBody,
  LinkProvider,
  LoadingRegion,
  PageTileProvider,
  ViewFrame,
  isIconName,
} from '@omniviewdev/kit';
import { ResourcePrefetchScope } from '@omniviewdev/runtime';
import {
  provideResourceOpener,
  SaveFileDialog,
  useGraphBinding,
  RefusedToldContext,
  useListStanding,
  WriteFileContent,
} from '@omniviewdev/runtime/api';
import { addressKey, type ResourceReference, connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import type { ActivityBinding } from '../../shell/ActivityIndicator';
import { useRecordingActivity } from '../../graph/recordingActivity';
import {
  lazy,
  Suspense,
  useCallback,
  useContext,
  useEffect,
  useInsertionEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactElement,
  type ReactNode,
} from 'react';
import { useTabLabelsSetting, useThemePreview, type ThemePreview } from '../../appearance';
import { TEXT_SIZE_UNSAVED, TextSizeFailures } from '../../textSizeFailures';
import { PageLiveMetrics } from '../../shell/live-metrics/LiveMetrics';
import type { SelectedRows } from '../../page/selection';
import {
  DetailPage,
  headingOf,
  ListPage,
  PageLayer,
  PlacementBoundary,
  recallOffered,
  rememberOffered,
  type ListPageProps,
  type PageMemory,
} from '../../page';
import { SignInContext } from '../../page/signIn';
import { StandingContext } from '../../page/standing';
import { checkListFilterMemory, clearListFilterMemory } from '../../page/listFilters';
import {
  ColumnLayoutsContext,
  layoutScope,
  useColumnLayoutWait,
  type ColumnLayoutBinding,
  type ColumnLayoutStore,
  type DetailLayoutBinding,
  type PageLayoutStore,
} from '../../page/columnLayout';
import { ListStatusPage } from '../../page/ListPage';
import { perfMark } from '../../perf/perfMark';
import {
  browserSave,
  createLogStreams,
  createTerminals,
  createPanelStore,
  createPorts,
  createSettingsControl,
  createTabsStore,
  dispositionOf,
  completeLogCard,
  inspectorRoom,
  isNativeWindow,
  logCardOf,
  LOGS_EMPTY,
  LOGS_TOOL,
  LOGS_TOOL_ID,
  LogsBody,
  sessionLogKeep,
  nativeSave,
  normaliseRoute,
  platformOf,
  pluginTarget,
  summaryFact,
  PORTS_TOOL,
  PORTS_TOOL_ID,
  paneKey,
  revealPortsTool,
  TERMINAL_TOOL,
  TERMINAL_TOOL_ID,
  Shell,
  useReportSettled,
  type Contributions,
  type LoadedNotices,
  type LoadedSession,
  type LogStreams,
  type ModifierEvent,
  type NoticesStore,
  type PageTab,
  type PaletteStore,
  type PanelBindings,
  type PanelSession,
  type PanelStore,
  type Ports,
  type PortsDeps,
  type Route,
  type SaveRoute,
  type SettingsControl,
  type ShellInspector,
  type ShellLaneFace,
  type ShellRail,
  type ShellRailFooter,
  type ShellRegistration,
  type ShellSidebar,
  type ShellSidebarPane,
  type TabId,
  type Terminals,
  type TerminalsOptions,
  type TabsStore,
} from '../../shell';
import {
  movedOn,
  navigationOrigin,
  placeOf,
  pressedAt,
  sameRoute,
  sameView,
  staleOrigin,
  type ExtensionViewRoute,
  type Face,
  type History,
  type Location,
  type NavigationOrigin,
  type PressedAt,
  type TabRoute,
} from '../../shell/core/tabs';
import { isExtensionIdSegment } from '@omniviewdev/runtime/internal/extensions-v2';
import { askedViewParams } from './extensions/ownView';
import { TabAddressContext } from '../../shell/tabs/context';
import {
  activePageIn,
  activePlaceIn,
  createTabContextStore,
  railTarget,
  recentTabOf,
  type TabContextStore,
} from '../../shell/core/context';
import {
  draftLost,
  outlivesPlugin,
  tabsKeeping,
  tabsWithForms,
  takeAgreed,
  watchDrafts,
  watchLostDrafts,
} from '../../shell/core/drafts';
import { forgetTabs, samePlace } from '../../shell/core/keptDrafts';
import { draftPageOf } from './pages/draftPageOf';
import { DraftPlace, type DraftPlaceValue } from '../draftPlace';
import { DiscardTyped } from '../DraftOffer';
import type { PaletteState } from '../../shell/core/palette';
import {
  createActivityFeed,
  type ActivityFeed,
  type SourceResolver,
} from '../../shell/panel/activity';
import type { ToolBadges } from '../../shell/panel/badge';
import { createRunTeller, type RunTeller } from '../../shell/activity/notice/source';
import { readTextsOnOpen } from '../../shell/activity/texts';
import { followPresses, type PressedRuns } from '../../shell/activity/pressed';
import { mutedOf } from '../../shell/activity/unseen';
import { followRunNames, OPERATIONS_PAGE } from '../../shell/activity/page/route';
import { isInSight } from '../../shell/activity/useSeen';
import {
  createOperations,
  OPERATIONS_TOOL,
  OPERATIONS_TOOL_ID,
  OPERATIONS_WORDS,
  type DrawFinding,
  type Operations,
} from '../../shell/panel/operations';
import { PROBLEMS_TOOL, PROBLEMS_TOOL_ID } from '../../shell/panel/problems/tool';
import type { ProblemsApi } from '../../shell/panel/problems/hostProblems';
import { createHostProblems } from './problems/store';
import { type HostProblems } from '../../shell/panel/problems/hostProblems';
import type { OpenSubject } from '../../shell/panel/subject';
import { openThemeRegistry, PLUGINS_ROUTE, pluginsPage } from '../../shell/plugins-page';
import { hostModalOpen } from '../../shell/consent/ConsentPrompt';
import { UpdatesContext } from '../../shell/updates/context';
import { createUpdates, type Updates } from '../../shell/updates/store';
import type { UpdateClient } from '../../shell/updates/types';
import { UpdatesHost } from '../../shell/updates/UpdatesHost';
import { WhatsNewHost } from '../../shell/whats-new/WhatsNewHost';
import type { SeenSlot } from '../../shell/whats-new/seen';
import { whatsNewPage } from './whatsNew/page';
import type { PluginUpdate } from '../../shell/updates/types';
import { MAIN_WINDOW } from '../../shell/session/window';
import { isWorkspacePage, OPEN_WORKSPACE_PAGE_EVENT } from '../../shell/settings/workspacePages';
import { createLeftOpen, type LeftOpenApi } from './leftopen/model';
import { type LeftOpen } from '../../shell/activity/leftopen/types';
import { operationsPage } from '../../shell/activity/page';
import { credentialsPage } from '../../shell/credentials-page';
import { dataSourcesPage } from '../../shell/data-sources-page';
import { resourceVisualsPage } from './resource-visuals-page';
import {
  liveProblems,
  openable,
  readNodes,
  unconnected,
} from '../../../packages/omniviewdev-runtime/src/ui/contract/admit';
import {
  currentIn,
  leafOf,
  readTarget,
  type LeafTarget,
} from '../../../packages/omniviewdev-runtime/src/ui/contract/sidebarTargets';
import { openLogSession } from '@omniviewdev/runtime/ui/v2';
import type {
  ColumnLayoutsHostV1,
  ConnectionSettingsV1,
  ConnectionsHostV1,
  ContextV1,
  ContributionV1,
  CustomPageContextV1,
  CustomPageV1,
  DetailSource,
  FilterListPageV1,
  FrameV1,
  ListFilterSource,
  ListPageV1,
  ListSource,
  OverviewContextV1,
  PageV1,
  PanelHostV1,
  ScopeDimensionV1,
  ScopeSelectionV1,
  ShellScopeFace,
  SidebarContextV1,
  SidebarNodeV1,
  SidebarV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { canRetry, needsNewerOmniview } from '../loader/failure';
import { provideNoConnectionGate } from '../loader/noConnectionGate';
import { providePageApplyGate, providePageFront, providePageRuns } from '../loader/pageApplyGate';
import { forgetReadsOfPagesLeft } from './pages/pageLeft';
import { pageFrontOf, type PageFrontWindow } from './pages/pageFront';
import { ActionDialogs } from './actions/ActionDialogs';
import { useBulkActions } from './actions/bulk';
import { MAX_LENT_TARGETS, useLentSelectionActions } from './actions/lentSelection';
import { ActionHostContext } from './actions/context';
import { ListActionHeader } from './actions/header';
import { createActionHost, type ActionHost, type WindowActionHost } from './actions/host';
import { ListActionPublication, useListActionPage } from './actions/pages';
import { useActionChords } from './actions/project/chords';
import type { KeymapBindings } from '../../shell/chords/bindings';
import { useQuitChord } from '../../shell/chords/useQuitChord';
import { useInstalledKeymap } from '../../shell/chords/windowBindings';
import { HostCommandsContext, type BindableCommand } from './actions/hostCommands';
import { createOperationRetry } from './actions/project/operations';
import { watchHostCatalogFailure } from './actions/hostFailureNotice';
import { useOwnerOutlets } from './detail/DetailOutlets';
import { ConnectionNames, connectionNameOf, laneFor } from '../../shell/connections/connectionName';
import { CardPlace } from './organization/CardPlace';
import { createCards } from './organization/cards';
import { createFolders } from './organization/folders';
import { createRemoveFromHome } from './organization/removeFromHome';
import { createEnvironments } from './organization/environments';
import {
  ConnectionInWords,
  EnvironmentsContext,
  keyOf,
  useEnvironment,
  type ConnectionKey,
} from '../../shell/organization/environment';
import type { EnvironmentSource } from '../../shell/organization/contracts';
import { createOrganization } from './organization/store';
import type { OrganizationState } from '../../shell/organization/types';
import {
  ConnectionQuestion,
  createConnectionActions,
  createConnectionsStore,
  createConnectionVerbs,
  createIdentityEdits,
  createSignIns,
  IdentityEditing,
  pickerOf,
  type ConnectionsApi,
  type ConnectionVerbs,
  SignInPrompt,
} from './connections';
import { type ConnectionsStore, type HostConnections } from '../../shell/connections/contracts';
import { type ConnectionsState } from '../../shell/connections/types';
import { isReading } from '../../shell/connections/words';
import { connectionSettingsOf } from './connections/connectionSettings';
import { connectionsHostsOf } from './connections/connectionsHost';
import {
  createPageContext,
  PageContextSourceContext,
  readInOf,
  type PageContextSource,
  type PageFacts,
} from './context/context';
import { pageAnswered, useDrawnAfterAnswer } from './pages/pageAnswers';
import { admitPageApply, takenBackSentence, type PageApplyWindow } from './pages/pageApply';
import {
  createRowRecords,
  SelectionCleared,
  useSelectionClearedAfterCommit,
  useSelectionPublisher,
} from './pages/pageSelection';
import { labelIn } from '../../shell/connections/labels';
import { drawnConnectionOf, nameTabs, placeKeyOf } from './connections/naming';
import {
  choiceOfList,
  resolveConnection,
  sameResolved,
  type ResolvedConnection,
} from './context/connection';
import {
  areaConnectionOf,
  askedPage,
  askedParams,
  connectionOf,
  iconOfOverview,
  iconOfPage,
  createContributions,
  describeCustom,
  describeDetail,
  describeOverview,
  identityOf,
  objectOf,
  OVERVIEW_SUBJECT,
  overviewAsDetail,
  pageOf,
  readsNoConnection,
  routeKey,
  samePage,
  textParamsOf,
  type PluginChoice,
} from './context/contributions';
import { HOME_PAGE } from '../../shell/hostPages';
import { type PluginSource, entryOf } from '../loader/pluginSource';
import { pageTile } from './pages/pageTile';
import { createBurst, MAX_NEW_TABS, NEW_TAB_WINDOW_MS } from './pages/openLimits';
import type { ExtensionAuthority, ExtensionBinding } from './extensions/extensionAuthority';
import {
  ContributorLinksContext,
  ExtensionAuthorityContext,
} from './extensions/extensionAuthorityContext';
import {
  connectionComing,
  countLosses,
  isPluginTree,
  leafRoute,
  sidebarScope,
  useSidebarMount,
  VIEW_NODE_PREFIX,
  viewFace,
  viewLeaf,
  watchViewFaces,
  type PluginTree,
  type SidebarGroup,
  type SidebarMount,
} from './pages/sidebarMount';
import { ExtensionView, Restarting } from './extensions/ExtensionView';
import { ViewStays } from './extensions/ViewStays';
import { Still } from './extensions/Still';
import { readPanelStarts } from './pages/panelStarts';
import {
  couldNotRead,
  doesNotServe,
  PLUGIN_FAILED,
  PLUGIN_OFF,
} from '../../shell/plugins-page/extensionWords';
import { pluginOf } from './extensions/extensionDeclarations';
import { ViewTitles } from './pages/ViewTitles';
import { spaced, viewWords } from './pages/viewTitle';
import {
  ExtensionMenuNavigationContext,
  menuDestination,
  useDetailMenuNavigation,
  type ExtensionMenuNavigation,
  type OwnViews,
} from './extensions/extensionMenuNavigation';
import {
  createTabNavigation,
  useViewNavigation,
  type OpenView,
  type TabNavigation,
} from './window/useViewNavigation';
import { sayNewTabs } from './window/tabsSaid';
import { followNeeds } from './home/followNeeds';
import { homePage } from './home/homePage';
import { showApp } from './home/showApp';
import { type HomeProblems } from '../../shell/panel/problems/hostProblems';
import { sourceGapOf } from './pages/sourceGap';
import {
  CREDENTIALS_PAGE,
  HOME_PAGE_ID,
  allHostPages,
  hostPageOf,
  openHostPage,
  railBadgesOf,
  railPages,
  registerHostPage,
  type RailBadges,
} from '../../shell/hostPages';
import { HOST_PLUGIN, type RailBadge } from '../../shell/hostPages';
import { canStep, stepHistory } from '../../shell/tabs/pageFocus';
import { HOST_PLUGIN as ACTIONS_HOST } from './actions/types';
import { createLinkHandler } from './pages/links';
import { createResourceLinks, resourceRoute } from './pages/resources';
import { deferredPart, PartBoundary } from './pages/deferredPart';
import { lazyPart, readAhead } from './pages/lazyPart';
import { NoPages } from './pages/NoPages';
import { newTabPage, StartContext } from './pages/NewTab';
import { newTabPlace, newTabRoute } from './pages/newTabRoute';
import { openNewTab } from './pages/openNewTab';
import { pagesIn, seenIn, type StartPlace } from './pages/startPlace';
import { NoTabs } from './pages/NoTabs';
import { runOnScreen, type OnScreen } from './pages/runOnScreen';
import { contributorName, createHostNotices, type HostNotices } from './notices/notices';
import type { HostValue } from '../../shell/settings/hostValue';
import { useChromeBindings } from './placements/useChromeBindings';
import { useChromeItems } from '../../shell/chrome/hostItems';
import {
  createHostPalette,
  type HostPalette,
  type ReportCategory,
  type HostPaletteDeps,
} from './palette/palette';
import {
  cardOfSession,
  newSessionOf,
  panelPluginsOf,
  routeAddressOf,
  sessionV1,
  toolOf,
} from './panel/panel';
import { usePageLife, type PageLife } from './pages/pageLife';
import { panelHostsOf, type PanelHosts } from './panel/panelHost';
import {
  hostPageGraph,
  pageGraphsOf,
  useGraphShow,
  windowGraphOf,
  type Graphs,
  type GraphSource,
  type OpenGraph,
  type PageGraphSource,
} from './relationships/graphHost';
import { createRefreshes } from './relationships/refreshes';
import { RelationshipsSlot } from './relationships/RelationshipsSlot';
import { FindingsSlot, type FindingsSlotProps } from './checks/FindingsSlot';
import { pageFindingsOf } from './panel/findingsHost';
import { watchRecordingNotice } from './notices/recordingNotice';
import { watchAgentAccessNotice } from './notices/agentAccessNotice';
import type { UnreadSetups } from './notices/unreadSetupNotice';
import type { PageSharingClient } from './context/PageSharing';
import type { AgentAccessClient } from '../../shell/settings/model/agentAccess';
import { watchCrashNotices, type CrashNoticeHost } from './notices/crashNotice';
import { watchSourceChanges, type SourceChanges } from './notices/sourceChangedNotice';
import { watchWebviewNotices, type WebviewNoticeSource } from './notices/webviewNotice';
import { createResourceShells } from './panel/resourceShells';
import { resolveIdentifier } from './palette/graphIdentifierSource';
import {
  activeResourceTypeOf,
  createObservedKindHints,
  openObservedResource,
  openResolvedResource,
  type ObservedRankingContext,
  type ObservedResourceTransport,
} from './palette/resourceSearch';
import { detailAbout, listAbout } from './pages/pageAbout';
import { appNameOf, contextResolver, type PageAbout } from './pages/tabContext';
import {
  createResourceDeletes,
  listDeleteActions,
  listDeleteTarget,
  listRowWitness,
  matchesDeleteSelection,
  usePageResourceDelete,
  type ResourceDeletes,
} from './detail/resourceDelete';
import {
  createTerminalExtensionMenu,
  type TerminalExtensionMenu,
} from './panel/terminalExtensionMenu';
import { TerminalMenuContent } from './panel/TerminalMenuContent';
import {
  attachPanelTools,
  badgesOf,
  cancelFailed,
  createProblemActionOwners,
  questionNotShown,
  resolverOf,
  subjectOpener,
  type ProblemActionOwners,
} from './panel/panelTools';
import {
  createExternalOpener,
  ExternalOpenContext,
  type ExternalOpen,
} from './window/externalOpener';
import {
  createPageStops,
  PageStopQuestion,
  PageStopsContext,
  type PageStops,
} from './detail/pageStop';
import {
  createFolderPicker,
  FolderPickerContext,
  pickFolder,
  type FolderPicker,
} from './window/folderPicker';
import { openExternal } from '../../shell/openExternal';
import { connectedOf, portNamesOf } from './panel/portNames';
import { countPresses, lastPress } from './pages/presses';
import {
  windowActivation,
  type PortForwardNetwork,
  type PortForwarding,
} from './panel/portForward';
import { useGuardedHeader } from './detail/pageFailures';
import {
  linkedPageOf,
  useDetailCommands,
  useReturnOnceDeleted,
  useHostDeleteEntry,
} from './detail/detailResource';
import { usePageMemory } from '../../shell/pageMemory';
import { ownData } from './detail/detailScope';
import { askedRecord } from './detail/inspectRecord';
import { Inspectors } from './detail/inspectors';
import { useLinkedColumns } from './detail/linkedColumns';
import { useContributedColumns } from './detail/useContributedColumns';
import { useRowMarks } from './detail/useRowMarks';
import { createDrawnRows } from '../../page/drawnRows';
import { ListWithMenus } from './detail/ListWithMenus';
import { useListSelectionCommands } from './detail/listSelectionCommands';
import { useCustomMenus } from './detail/pageMenus';
import { PlaceholderPage, type PlaceholderPageProps } from './pages/PlaceholderPage';
import { HeldPage } from './pages/HeldPage';
import {
  createPrefetcher,
  PrefetchHost,
  routeKeyOf,
  type IntentSource,
  type Prefetcher,
  type ResolvedPrefetch,
} from './pages/prefetch';
import { QuickView } from './detail/QuickView';
import { sameLoad, type PluginEntry } from '../loader/pluginStore';
import { PageFrames } from './pages/frameLifetime';
import { Published } from './context/published';
import { useRouteGeneration } from './pages/useRouteGeneration';
import { ObjectEditorHold } from './schemaPages/editor';
import { SchemaObjectGate } from './schemaPages/detailGate';
import { preloadSchemaList, SchemaListPart } from './schemaPages/listPart';
import { isSchemaPage, SCHEMA_OBJECT_PAGE } from './schemaPages/routes';
import { SCHEMA_LIST_PAGE } from '../../../packages/omniviewdev-runtime/src/ui/contract/sidebarTargets';
import { NEW_FRAME } from '../../shell/newFrame';
import type { HostConnection } from '../../shell/connections/types';
import type { LinkHandler } from '@omniviewdev/kit';
import type { ColumnLayouts } from '../../page/columnLayout';
import { createTogether, faceOfSet, type TogetherHost } from './together/host';
import { dimensionsOf, useTogetherLane } from './together/lane';
import { recordsOf, togetherOf } from './together/route';
import { createSets, type Sets, type Together } from './together/sets';
import { placeMenu } from './places/menu';
import { createPlaces } from './places/store';
import { HOME_ROUTE } from '../../shell/hostPages';
import { currentRail, failedOf, listedOf, railOf, type RailEntry } from '../../shell/pluginRail';
import type { RailControls } from './window/railLayout';
import { addressOf, NO_PARAMS, type HostRoute } from './pages/route';
import { withWindows, type WindowService } from './window/windows';
import { useScope, useScopeControls, useScopeFollow } from './scopes/scopeHooks';
import type { HostScopes, ScopeSelectionStore } from './scopes';
import { tellAuthor, useSidebarContext, type SidebarHookProps } from './pages/sidebarContext';
import {
  createPaneStores,
  useSidebarPanes,
  type DrawnPane,
  type PaneStores,
} from './pages/sidebarPanes';
import { forgetDropped, type WindowScopes } from './window/windowScopes';
import { extensionsPage } from './extensions-page';
import { devPluginsPage } from '../../shell/dev-plugins-page';
import type { LinkedResource, MenuItem } from '@omniviewdev/kit';
import { graphPage } from '../../graph';
import { SlotOverlayGate } from './extensions/SlotOverlayGate';
import { createSlotSwitch } from './extensions/slotSwitch';
import { type SlotSwitch } from '../../shell/slotSwitch';
import { useSlotsChord } from './extensions/useSlotsChord';

/** What a window tells the app of where the tab on screen can go: `backend/menus/history.go`. */
const HISTORY_EVENT = 'window/history';
const FirstStart = lazy(async () =>
  import('./pages/FirstStart').catch(() => ({
    default: ({ fallback }: { readonly fallback: ReactNode }): ReactNode => fallback,
  })),
);

// The Plugins page is the host's own page (ch16 S9): one registration, and a test or a probe registers another in its place.
registerHostPage(pluginsPage);
registerHostPage(homePage);
registerHostPage(extensionsPage);
registerHostPage(graphPage);
registerHostPage(newTabPage);
registerHostPage(credentialsPage);
registerHostPage(dataSourcesPage);
registerHostPage(resourceVisualsPage);
registerHostPage(devPluginsPage);
registerHostPage(operationsPage);
registerHostPage(whatsNewPage);

// The host of contributed pages: given what each installed plugin's interface came to (`PluginStore`), it drives the shell's tab model with them. A tab is a route in a plugin; the model asks
// the host what a route is called (`contributions.ts`) and the host draws each mounted tab's page, the list page for the plugin's contribution, or the kit's collection state where there
// is no page to draw. The registration the shell reads is built here from the contribution (the plugin never imports the shell); the contribution's hooks run here, each page's inside its
// own tab's component and its own error boundary, so a plugin that throws loses its page or its sidebar entries and the frame, the other tabs and the other plugins stay
// (docs/ui-next/slices/n19-plugin-seam.md, 2.4). The window does not wait for plugins: until one has loaded the frame is drawn with its regions reserved, and nothing moves when it registers.
//
// The window has one rail (`shell/pluginRail.ts`): an entry for each plugin that contributes. The tab on screen alone says where the window is: the rail's current entry, the sidebar, the island, the scope lane and
// the landmarks that name them are read from its route, and nothing remembers another app or connection. Choosing an entry of the rail goes to a tab of that app (`railTarget`).

export type PluginHostProps = {
  /** Every installed plugin the host has started to load, by id: what `PluginStore` is. */
  readonly plugins: PluginSource;
  /** Whether the list of installed plugins itself was read. */
  readonly inventory: 'loading' | 'ready' | 'failed';
  /** A plugin is installed, also where the window has none to show because each is turned off. Absent: the window has what is installed. */
  readonly installed?: boolean | undefined;
  /** The installed plugins that are not turned off, one with no interface too. Absent: not known, and no plugin counts as gone. */
  readonly pluginsOn?: ReadonlySet<string> | undefined;
  /**
   * What the page's address names (`#/<plugin>/<page>?connection=<id>`). The window never takes one (the native window loads `/`), so this is a request from outside: a deep link at
   * load and a hash a person or a check types later. It opens a tab through the model like any destination, and is never written back: where the window is, is the tabs'.
   */
  readonly link: HostRoute;
  /** Loads a plugin's interface again from its files. */
  readonly onRetry: (id: string) => void;
  /** Asks again for the list of installed plugins. */
  readonly onRetryInventory: () => void;
  /** Closes the window, where the app has one of its own: what the command Close window does, on a Mac. Absent in a browser tab. */
  readonly onCloseWindow?: (() => void) | undefined;
  /** Quits the app; absent where the window is a browser tab. */
  readonly onQuit?: (() => void) | undefined;
  /** Shows the host's own Settings window, where the app has native windows: the gear, the palette's Settings and the chord ask it, and a custom page asks it for its own plugin's page (`CustomPageContextV1.settings`), by a target (`/settings?section=plugins&plugin=<id>`). Absent in a browser tab, where Settings is a sheet in the window. */
  readonly openSettingsWindow?: ((target?: string) => Promise<unknown>) | undefined;
  /** Shows the host's own Report a problem window, where the app has native windows: the palette's Report a problem and Report slowness ask it. Absent in a browser tab, which has no such window. */
  readonly openReportWindow?: ((category: ReportCategory) => Promise<unknown>) | undefined;
  /**
   * The window's bottom panel: its model. Default: the host makes one, from the panel the session saved, and it lives as long as the window does. One that is passed is the caller's as it stands:
   * the session saves it and does not restore into it.
   */
  readonly panel?: PanelStore | undefined;
  /**
   * The window's saved session, read before the window draws (`loadSession`): its tabs and the panel come back, and it is saved from then on, one burst after each change and when
   * the window is hidden. Absent: the empty window, which restores nothing and saves nothing. The window opens no page by itself in either case (decision A17); a session is what puts one there.
   */
  readonly session?: LoadedSession | undefined;
  /** The window's saved notification history, read before the window draws (`loadNotices`): it comes back as the centre's history and is saved from then on. Absent: the history starts empty and is not saved. */
  readonly savedNotices?: LoadedNotices | undefined;
  /** How long a toast that closes by itself stays, in milliseconds: the person's notification duration, followed while the window is on screen (`appToastDuration`). Absent: the model's own eight seconds. */
  readonly toastDuration?: HostValue<number> | undefined;
  /** What the Terminal tool starts and loads. Default: the host's own shell and the emulator's lazy chunk; a probe or a test gives a synthetic shell and a fake emulator (`shell/panel/terminal`). */
  readonly terminals?: TerminalsOptions | undefined;
  /** What the window reads and starts of its plugins' connections: the runtime's calls and events (`connections/`). Absent: the window has no connection data, the scope chip stays text, and Home and the palette list no connection (a test of another part). */
  readonly connections?: ConnectionsApi | undefined;
  /** The host's local index of previously observed resource identities. */
  readonly resourceSearch?: ObservedResourceTransport | undefined;
  /**
   * The records of the host's activity service, as the window holds them (`shell/panel/activity.ts`): what the Problems tool reads for the alerts plugins report and the Operations tool for their tasks, and how Operations
   * asks the host to cancel a task and keeps that a record was read. The screen gives it the runtime provider's records. Absent: no plugin reports anything, and both tools list only what the window itself knows.
   */
  readonly activity?: ActivityFeed | undefined;
  /**
   * How the window reaches the host's networker for a page's port forward, `ctx.panel.ports.forward`, and for the `stop` of the forward it answers (`portForward.ts`): the runtime's typed start and its close of a forward by its id, which the screen
   * binds. Absent: the window has no port-forward service, and the handle a page is given has no `ports` member, as a host that predates it (a test of another part).
   */
  readonly networker?: PortForwardNetwork | undefined;
  /**
   * Whether a user action (a click, a key press) is under way now, as a page's `ctx.panel.ports.forward` asks it at the call: a forward is started from a user action only (`portForward.ts`). `true` inside one, `false` outside, and `undefined` when
   * the engine cannot tell, which refuses too. Absent: the window's own engine is asked (`navigator.userActivation`); a test or a probe that has no real input gives its own.
   */
  readonly userActivation?: (() => boolean | undefined) | undefined;
  /**
   * What the Ports tool is given beyond what the runtime gives it itself (`shell/panel/ports`): the host's calls and events, the clipboard, the names of connections, the way to open an address. Absent: the runtime's own, the names the window
   * knows for its connections, and the host's own way of opening an address (`openExternal.ts`). A test or a probe gives a fake host.
   */
  readonly ports?: Partial<PortsDeps> | undefined;
  /** The host's window service, where the app has native windows: a destination can open a window (`how: 'window'`), a tab can move to another window or be dragged out into one, and a secondary window closes when its last tab leaves. Absent in a browser tab, which has one window and refuses the request. */
  readonly windows?: WindowService | undefined;
  /**
   * What the window knows of the scope a person chooses in a connection (SC1): the window's choices, read before it drew and saved from then on, and the values each dimension offers, read from the plugin's backend when a picker opens (`windowScopes.ts`). With it the face a plugin placed for a
   * dimension it declared is a control, and a page and the sidebar of a connection are told what was chosen in it (`ContextV1.scope`). Absent: the window keeps no choice, every such face is the text the plugin wrote, and no page is told a scope (a test of another part).
   */
  readonly scopes?: WindowScopes | undefined;
  /**
   * What the window's own readers of the graph are made over (`graphHost.ts`): the history's reads, the authority a resource is named under, the connections the person records and whether this build has a history. Absent: the window draws no
   * Relationships section, offers no identifier search and no way from that section to the Graph page (a test of another part).
   */
  readonly graph?: GraphSource | undefined;
  /** What `ctx.graph` of a plugin's page is made over (`graphHost.ts`). Absent: the host's own service (a test gives a fake). */
  readonly pageGraph?: PageGraphSource | undefined;
  /** The host's word that the window's webview is unresponsive or keeps crashing (`webviewNotice.ts`): shown as notices, with Reload window for a page that stopped answering. Absent: the window hears none (a test of another part). */
  readonly webviewNotices?: WebviewNoticeSource | undefined;
  /** The notifications of the system that a person presses. Absent: the window hears of none. */
  readonly pressedRuns?: PressedRuns | undefined;
  /** The host's update service (`shell/updates`). Absent: the window shows nothing of updates. */
  readonly updates?: UpdateClient | undefined;
  /** The host's word that Omniview quit unexpectedly last time (`crashNotice.ts`): shown as a notice per the consent level, with Review, Send and Don't send, or the safe start after a crash loop. Absent: the window shows none (a test of another part). */
  readonly crashNotices?: CrashNoticeHost | undefined;
  /** The data sources that this window saved, as the host says them. */
  readonly sourceChanges?: SourceChanges | undefined;
  /** The host's list of what was left open. Absent: the window has none, and Activity has no filter for it. */
  readonly leftOpen?: LeftOpenApi | undefined;
  /** The built-ins with a setup that is not read, each answered one time (`unreadSetupNotice.ts`). Absent: the window says nothing of them. */
  readonly unreadSetups?: (() => Promise<UnreadSetups>) | undefined;
  /** Whether an earlier Omniview left open tabs that this window does not open, answered one time (`takeEarlierTabs`): the same notice says so. */
  readonly earlierTabs?: (() => Promise<boolean>) | undefined;
  /** The window was opened with its tabs by the person, and none of them comes from an earlier run: the one on screen is one that they opened. */
  readonly supplied?: boolean | undefined;
  /** Whether this window ran the interface before 0.37.0 (`ranOldInterface`): what is new is told against that. */
  readonly ranOldInterface?: (() => Promise<boolean>) | undefined;
  /** Where the host keeps what was told of updates (`newsSlot`). */
  readonly newsSlot?: SeenSlot | undefined;
  /** The host's policy for agents (`agentAccess.ts`): the window says once that saved rules refuse agents, while any connection is refused by one (`agentAccessNotice.ts`). Absent: the window says nothing of it (a test of another part). */
  readonly agentAccess?: Pick<AgentAccessClient, 'list' | 'onChanged'> | undefined;
  /** The host's services of page context (`context/PageSharing.tsx`): the window sends the record of the page on screen while the host wants it, and says so on the status bar. Absent in a browser tab, whose word the host refuses: nothing is computed or sent. */
  readonly pageSharing?: PageSharingClient | undefined;
  /**
   * The host's order of the rail and what the person can do with it (`railLayout.ts`): which plugins they took off the rail, and the two things they say, an entry dropped before another and an entry taken off the rail or put back. The window waits for the host's
   * answer before it draws the rail (`status`), so no entry is drawn and then moved. Absent: no order but the plugins' own, and a rail that cannot be arranged (a test of another part).
   */
  readonly rail?: RailControls | undefined;
  /** The host's list of problems (`problems/api.ts`), which the Problems tool reads. Absent: the window reads none. */
  readonly problemsService?: ProblemsApi | undefined;
  /** How the Data sources button of the top row follows what needs the person (`followSources`). Absent: it says nothing of the sources. */
  readonly sourceNeeds?: HostPaletteDeps['sourceNeeds'];
};

type Host = {
  /** What the lists over several connections are of: saved with the window, whether it draws them or not. */
  readonly sets: Sets;
  /** The lists over several connections. Absent: the window has none. */
  readonly together: TogetherHost | undefined;
  /** How often a connection was lost (`countLosses`). Absent: the window has no connection API. */
  readonly lost: ((plugin: string, key: string) => number) | undefined;
  readonly frames: PageFrames;
  /** The quick view each tab's custom page shows in the shell's right region (LH4c; `inspectors.ts`): the window draws the one of the tab on screen. */
  readonly inspectors: Inspectors;
  /** The names this window has learned for its connections (`connectionName.ts`): from the lanes its pages publish and from the faces its tabs were saved with. */
  readonly names: ConnectionNames;
  readonly nodes: Published<readonly SidebarNodeV1[] | null>;
  /** What each plugin's sidebar hook answered for a page that is read in no connection (KL5), by plugin: its navigator on a landing. Kept apart from `nodes`, which is the plugin's pages and what the palette lists them from: a navigator is not a list of pages. */
  readonly pluginScopeNodes: Published<readonly SidebarNodeV1[] | null>;
  /** What the hooks of the panes of a sidebar (`SidebarV1.panes`) answered. */
  readonly panes: PaneStores;
  /** The groups of each plugin's sidebar that are open on screen, by plugin (its main tree's) and by `paneKey`: what the plugin's sidebar hook is told (`SidebarContextV1.open`). Nothing is held for a plugin whose tree is not on screen. */
  readonly sidebarOpen: Published<readonly string[]>;
  /** What the shell's tree tells the host: the rail entry whose tree it is, the groups of it that are open on screen, and the pane it is in when it is not the main tree. */
  readonly reportSidebarOpen: (
    owner: string | undefined,
    open: readonly string[],
    pane?: string,
  ) => void;
  /** What the view of a sidebar on a tab said its title shows (`useViewTitle`), as the tab is to say it. */
  readonly sayViewTitle: (tabId: TabId, view: ExtensionViewRoute, title: unknown) => void;
  /** The view of a sidebar on a tab asks for other parameters (`useViewParams`): taken where that view is the one on screen. `push` adds a history entry for a person's press, and replaces without one. */
  readonly moveView: (
    tabId: TabId,
    view: ExtensionViewRoute,
    params: unknown,
    push: boolean,
  ) => void;
  /** Whether a person's press stands that nothing has taken: each press opens one view of a contributor, or pushes one entry. */
  readonly takePress: () => boolean;
  readonly tabs: TabsStore;
  /** What a page says it is focused on and what is selected in it, for each open tab: never saved, and dropped with the tab (`shell/core/context`). Attached to the tabs while the window is on screen. */
  readonly parts: TabContextStore;
  /** The window's record of the page on screen, and the page facts the window's readers share (`context.ts`). Host-internal: it is not given to a plugin. */
  readonly pageContext: PageContextSource;
  readonly navigation: TabNavigation;
  /** The window's bottom panel. Its tools and sessions come from the plugins that are ready (`panel.ts`). */
  readonly panel: PanelStore;
  /** The feeds of the Logs tool's sessions: the host owns each from the moment a plugin hands over a target until the session goes (`shell/panel/logs`). */
  readonly logs: LogStreams;
  /** Where the Logs tool saves the log a person exports: the window decides (`logSaveOf`). */
  readonly logSave: SaveRoute;
  /** The Terminal tool: the feeds of its sessions, the dialog of its close question and the panel's answers for it (`shell/panel/terminal`). */
  readonly terminals: Terminals;
  readonly terminalMenu: TerminalExtensionMenu | undefined;
  /** The Ports tool: the store of the forwards the host reports, its body, and the way to show it (`shell/panel/ports`). It asks the host for nothing until its body is on screen. */
  readonly ports: Ports;
  /** What `ctx.panel` is for each plugin and each connection a page of it is read in: the Logs registry and the port-forward start, bound to the plugin that asks and to the page's connection (`panelHost.ts`). */
  readonly panelHosts: PanelHosts;
  /** The window's `ctx.graph` handles, and what its own sections read the graph through (`graphHost.ts`). */
  readonly graphs: Graphs;
  readonly contributions: Contributions;
  /** The request at the address the window last opened, by key: a link opens once, however often the plugins change. */
  readonly opened: Published<string>;
  /** The window's command palette: the shell draws it, and the window attaches it to the models once it is on screen (`palette.ts`). */
  readonly palette: HostPalette;
  /** What a person's intent to open a page warms in this window (`createWarmup`): the prefetcher, how an intent reaches it, and what the palette, the tabs and the plugins do to it. */
  readonly warmup: Warmup;
  /** What the rail's entries of the host's pages say of what needs a person behind them (`HostPageRail.badge`): listened to for as long as the window lives, because the rail is on screen when the page is not. */
  readonly railBadges: RailBadges;
  /** The window's toasts: the store the shell draws, and the one source that feeds it, a plugin's command that failed (`notices.ts`). The window attaches it to the models once it is on screen. */
  readonly notices: HostNotices;
  /** The window's slot overlay switch: whether it numbers the places plugins may extend, which the Extensions page, the palette and the chord turn. Off at start, and kept nowhere (`slotSwitch.ts`). */
  readonly slots: SlotSwitch;
  /** Settings: whether the sheet is open and where it was left. The sheet's code is a lazy chunk, fetched when it is first asked for (`shell/settings/host.ts`). */
  readonly settings: SettingsControl;
  /** The connections of the plugins and what choosing one does (HM1; `connections/`). Absent: the window has no connection API. */
  readonly connections: HostConnections | undefined;
  /** What the person chose in each connection, and what each dimension offers to be chosen (SC1; `scopes/`). Absent: the window has no scope store. */
  readonly scopes: HostScopes | undefined;
  /** What `context.connections` is for each plugin: the window's connections cut to the plugin, with the way to open one and to read them again (`connectionsHost.ts`). A custom page is given it (KL2). */
  readonly connectionsHosts: (plugin: string) => ConnectionsHostV1;
  /** What the verbs of `context.connections` do and the question they ask (KL4; `connections/verbs.ts`): made with the connections, so absent when the window has none. The window draws the question (`ConnectionQuestion`). */
  readonly verbs: ConnectionVerbs | undefined;
  readonly deletes: ResourceDeletes;
  readonly actions: WindowActionHost;
  /** The Problems and Operations tools of the bottom panel: their models, fed by what the window already holds (`panelTools.ts`), the badges their tabs carry, and the answer to "what is this plugin or connection called". */
  /** Opens an address outside the app for a page (`externalOpener.ts`). */
  readonly external: ExternalOpen;
  readonly folders: FolderPicker;
  readonly pageStops: PageStops;
  readonly problems: HostProblems;
  readonly problemActionOwners: ProblemActionOwners;
  readonly operations: Operations;
  readonly runs: RunTeller;
  /** What the host's page of the operations is given: one object for the window. */
  readonly operationsPage: {
    readonly model: Operations;
    readonly open: OpenSubject;
    readonly finding: DrawFinding;
    readonly leftOpen?: LeftOpen | undefined;
  };
  /** What the status bar reads of them, and what its rows open. */
  readonly activity: ActivityBinding;
  readonly toolBadges: ToolBadges;
  readonly feed: ActivityFeed;
  readonly resolve: SourceResolver;
  /** What choosing a row of each tool does: it opens the thing the row is about (`subjectOpener`). */
  readonly openers: {
    readonly problems: OpenSubject;
    readonly operations: OpenSubject;
    readonly sidebar: OpenSubject;
  };
  /** What a detail page's Findings section is given: one object for the window, so that a page is drawn again for nothing of it. */
  readonly findings: Omit<FindingsSlotProps, 'subject'> & Pick<HomeProblems, 'leftOpen'>;
};

/**
 * The window's connections: the store over the runtime's calls (kept current for as long as the window is on screen: `attach`), what the host says of them as the person organized them (`organization/store.ts`), and the actions that choose one. The store follows the connections of every plugin the window has, ready or not: the host tells their list whatever their page is doing.
 */
function makeConnections(
  api: ConnectionsApi | undefined,
  tabs: TabsStore,
  plugins: PluginSource,
  viewBinding: (route: ExtensionViewRoute) => ExtensionBinding | undefined,
  notify: NoticesStore['notify'],
  say: (words: string) => void,
  panel: PanelStore,
): HostConnections | undefined {
  if (api === undefined) {
    return undefined;
  }

  const named = () =>
    [
      ...Object.values(tabs.getSnapshot().tabs).map(({ face }) => face.context),
      ...Object.values(panel.getSnapshot().sessions).map(({ context }) => context),
    ].flatMap((context) =>
      context?.plugin === undefined || context.connection === undefined
        ? []
        : [
            {
              plugin: context.plugin.id,
              key: context.connection.id,
              name: context.connection.name,
            },
          ],
    );
  const store = createConnectionsStore(api, {
    named,
    plugins: () => plugins.getSnapshot().map((entry) => entry.id),
    onPlugins: (listener) => plugins.subscribe(listener),
  });
  tabs.subscribe(store.relabel);
  panel.subscribe(store.relabel);
  const organization = api.organization && createOrganization(api.organization);
  const cards = organization && createCards({ organization, store, notify });
  return {
    store,
    organization,
    cards,
    folders: organization && createFolders({ organization, notify }),
    environments: organization && createEnvironments(organization),
    removeFromHome: organization && createRemoveFromHome(organization, notify),
    actions: createConnectionActions({
      tabs,
      plugins,
      connections: store,
      viewBinding,
      notify,
      say,
    }),
    signIns: createSignIns(api),
    ...(api.looks === undefined ? {} : { identity: createIdentityEdits(api.looks) }),
  };
}

/**
 * What a route of a plugin that names no connection is completed from (HM1; `contributions.ts`, `complete`): whether the window knows the connections, their keys for the plugin, and the one of the plugin that was opened last, which the host says.
 * Absent: the window has no connection data.
 */
function choiceOf(
  connections: HostConnections | undefined,
  plugin: string,
): PluginChoice | undefined {
  if (connections === undefined) {
    return undefined;
  }

  const choice = choiceOfList(connections.store.getSnapshot(), plugin);
  return choice && { ...choice, last: connections.organization?.last(plugin) };
}

/** Only the visible connection, and only its recording metadata. Detail and Graph pages already observe it themselves. */
function RecordingStatus({
  plugin,
  connection,
}: {
  readonly plugin: string;
  readonly connection: string;
}) {
  const { data, state } = useGraphBinding({
    source: 'graph',
    read: 'info',
    request: { pluginID: plugin, route: { connection } },
  });
  useRecordingActivity(
    plugin,
    connection,
    state.freshness === 'paused' ? undefined : data?.recording,
  );
  return null;
}

/**
 * The active page's locator and scope for the search's ranking, never the palette's chips: the window's facts of the page on screen (`PageFacts`), as the search sends them. The connection is the one the page is read in
 * while the window's list does not say it is not connected (`connection.connected`), and for an extension view the one its route names and the list proves (`connection.verified`). The scope is the one dimension the page is read in with one value: a
 * detail page's identity facet, else the window's choice (`PageFacts.scope`). The same object while the facts are.
 */
function observedRankingContext(
  page: Pick<PageContextSource, 'facts'>,
): () => ObservedRankingContext | undefined {
  let held:
    | {
        readonly facts: PageFacts | undefined;
        readonly context: ObservedRankingContext | undefined;
      }
    | undefined;
  return () => {
    const facts = page.facts();
    if (held !== undefined && held.facts === facts) {
      return held.context;
    }

    const context = rankingOf(facts);
    held = { facts, context };
    return context;
  };
}

function rankingOf(facts: PageFacts | undefined): ObservedRankingContext | undefined {
  if (facts?.entry?.phase !== 'ready') {
    return undefined;
  }

  const {
    entry: { id: pluginID },
    route,
    page,
    connection,
    scope,
  } = facts;
  if (route.kind === 'extension-view') {
    return connection.verified ? { pluginID, connectionID: connection.verified } : undefined;
  }

  if (page === undefined || !connection.connected || !connection.readIn) {
    return undefined;
  }

  const activeTypeVisualKey = activeResourceTypeOf(page);
  const context = {
    pluginID,
    connectionID: connection.readIn,
    ...(activeTypeVisualKey === undefined ? {} : { activeTypeVisualKey }),
  };
  let chosen: { readonly scopeDimension: string; readonly scopeValue: string } | undefined;
  for (const entry of scope ?? []) {
    if (entry.match === 'oneOf') {
      const value = entry.values[0];
      if (chosen !== undefined || entry.values.length !== 1 || !value?.trim()) {
        return context;
      }

      chosen = { scopeDimension: entry.dimension, scopeValue: value };
    }
  }

  return chosen === undefined ? context : { ...context, ...chosen };
}

/** The ordinary owner sidebar keeps its node source. Never put a peer ID, tagged location or another tab's params into SidebarContextV1. */
function sidebarPageRoute(
  entry: PluginEntry | undefined,
  route: TabRoute | undefined,
  history?: History,
): Route | undefined {
  if (route?.kind !== 'extension-view') {
    return route;
  }

  if (entry?.phase !== 'ready' || route.plugin !== entry.id) {
    return undefined;
  }

  // Continue the ordinary node hook in exactly the owner context this document left. A different document or scope contributes no params.
  for (let i = (history?.index ?? 0) - 1; i >= 0; i--) {
    const before = history?.entries[i];
    if (before?.plugin !== entry.id || connectionOf(before) !== route.connection) {
      break;
    }

    if (before.kind === 'extension-view') {
      continue;
    }

    const page = entry.contribution.pages[before.contribution];
    if (
      (page !== undefined || isSchemaPage(before.contribution)) &&
      readsNoConnection(page) === (route.connection === undefined)
    ) {
      return before;
    }

    break;
  }

  if (
    readsNoConnection(entry.contribution.pages[entry.contribution.home]) !==
    (route.connection === undefined)
  ) {
    return undefined;
  }

  return {
    plugin: entry.id,
    contribution: entry.contribution.home,
    params: route.connection === undefined ? NO_PARAMS : { connection: route.connection },
  };
}

/**
 * Prefetch on intent (`prefetch.tsx`) for this window: the prefetcher, and the answers it asks of the window. A person who rests the pointer on a sidebar entry or on a link, or highlights a row of the palette, is about to open a route. The route is completed as the tab model
 * completes an open from the tab on screen (`Contributions.complete`), so the page that opens finds what was read under its own keys. It is warmed only where that is safe: the plugin is ready, the page has a `usePrefetch`, no tab that is on screen or kept alive is at the route (that
 * page holds its own reads), and the connection it is read in is connected (a warm-up never connects). The hook is called with the context the page would be given, without what a page acts through: its panel and its delete.
 */
type Warmup = {
  readonly prefetcher: Prefetcher;
  /** Whoever holds `key` is about to open `route` (the one they name now), or no longer is (`undefined`). */
  readonly intent: (key: string, route: Route | undefined, source: IntentSource) => void;
  /** The hook and the context of a route to warm, for the slot that warms it. */
  readonly resolve: (route: Route) => ResolvedPrefetch | undefined;
  /** Follows the palette's highlighted row, the tabs and the plugins, for as long as the window is on screen. Answers the function that ends it, which lets every warm-up go. */
  readonly attach: (palette: PaletteStore) => () => void;
};

type WarmupDeps = {
  readonly plugins: PluginSource;
  readonly tabs: TabsStore;
  readonly contributions: Contributions;
  readonly connections: HostConnections | undefined;
  /** What the person chose in each connection (SC1): the context of a warm-up is told it as the page's is. */
  readonly selection: ScopeSelectionStore | undefined;
  readonly connectionsHosts: (plugin: string) => ConnectionsHostV1;
  readonly pageGraph: Graphs['page'];
};

/** What opening a route is called to the tab model, by what showed the intent to open it: the `source` that `Contributions.complete` is asked with. */
const OPENED_BY: Readonly<Record<IntentSource, string>> = {
  pointer: 'sidebar',
  focus: 'sidebar',
  palette: 'search',
  link: 'link',
  'link-focus': 'link',
};

/** What an intent that ends names: the prefetcher reads its key and nothing else. */
const NOWHERE: Route = { plugin: '', contribution: '', params: NO_PARAMS };

/** Which connection the page of a tab is read in (`resolveConnection`), followed through the window's list. The same object until it says something else, so a change of the list that leaves it as it was draws nothing again. */
function useResolvedConnection(
  connections: HostConnections | undefined,
  route: TabRoute,
  page: PageV1 | undefined,
): ResolvedConnection {
  const read = useMemo(() => {
    let last: ResolvedConnection | undefined;
    return () => {
      const next = resolveConnection(route, page, connections?.store.getSnapshot());
      last = last !== undefined && sameResolved(last, next) ? last : next;
      return last;
    };
  }, [connections, route, page]);
  return useSyncExternalStore(connections?.store.subscribe ?? ABSENT.subscribe, read);
}

/**
 * The place the palette would open now: the row Enter acts on, when it can be opened and the person has said which they mean, by typing something or by moving to a row. The row the palette starts on, before either, is nobody's choice,
 * and a person who opens it to run a command is not about to open that page.
 */
function highlighted(state: PaletteState): Route | undefined {
  if (
    !state.open ||
    !state.frameCurrent ||
    state.view !== 'results' ||
    !(state.focused || state.query.trim() !== '')
  ) {
    return undefined;
  }

  const row = state.rows[state.activeIndex];
  return row === undefined || row.inert || row.availability.state === 'unavailable'
    ? undefined
    : row.route;
}

function createWarmup({
  plugins,
  tabs,
  contributions,
  connections,
  selection,
  connectionsHosts,
  pageGraph,
}: WarmupDeps): Warmup {
  const connectionSettings = connectionSettingsOf(connectionsHosts);

  // The page a route opens, found as `HostPage` finds it, when its plugin is ready and the page has a warm-up.
  const warmPage = (route: Route) => {
    // The host reads such a list itself.
    if (togetherOf(route) !== undefined) {
      return undefined;
    }

    const entry = entryOf(plugins, route.plugin);
    if (entry?.phase !== 'ready') {
      return undefined;
    }

    const name = pageOf(entry.contribution, route);
    const page = entry.contribution.pages[name];
    return page?.usePrefetch === undefined
      ? undefined
      : { entry, name, page, usePrefetch: page.usePrefetch };
  };

  // A warm-up never connects: a page that is read in a connection is warmed while that connection is connected. A window that knows no connections (a test of another part) warms as it is.
  const reachable = (route: Route, page: PageV1): boolean => {
    if (connections === undefined || readsNoConnection(page)) {
      return true;
    }

    const known = connections.store.getSnapshot();
    const { kind, key } = resolveConnection(route, page, known);
    return (
      kind === 'listed' &&
      known.connections.some(
        (row) => row.plugin === route.plugin && row.key === key && row.state === 'connected',
      )
    );
  };

  const eligible = (route: Route): boolean => {
    const found = warmPage(route);
    return found !== undefined && reachable(route, found.page);
  };

  const resolve = (route: Route): ResolvedPrefetch | undefined => {
    const found = warmPage(route);
    if (found === undefined || !reachable(route, found.page)) {
      return undefined;
    }

    const { entry, name, page, usePrefetch } = found;
    // The context the page is given (`ListData`, `DetailContribution`, `OverviewContribution`, `CustomContribution`), without its panel and its delete: what is chosen in the connection the page is read in, and the parameters of a page that has an object or a place of its own.
    const readIn = resolveConnection(route, page, connections?.store.getSnapshot()).key;
    const { scopes } = entry.contribution;
    const chosen =
      selection === undefined || readIn === undefined || scopes === undefined || scopes.length === 0
        ? undefined
        : selection.get(entry.id, readIn, scopes);
    const named = page.kind === 'detail' || page.kind === 'custom';
    const context: ContextV1 = {
      plugin: entry.id,
      graph: pageGraph(entry.id),
      route: { page: name, connection: readIn, params: named ? textParamsOf(route) : NO_PARAMS },
      ...(named ? { settings: { connection: connectionSettings(entry.id) } } : {}),
      ...(chosen === undefined ? {} : { scope: chosen }),
    };
    return { usePrefetch, context };
  };

  // Whether a tab that is on screen or kept alive is at the route: its page holds its own reads, and a second copy would only compete with it.
  const mounted = (key: string): boolean => {
    const state = tabs.getSnapshot();
    return tabs.selectors.mounted(state).some((id) => {
      const at = state.tabs[id]?.location.route;
      return at !== undefined && at.kind !== 'extension-view' && routeKeyOf(at) === key;
    });
  };

  const prefetcher = createPrefetcher({ hidden: () => document.hidden, mounted, eligible });

  const intent: Warmup['intent'] = (key, route, source) => {
    // The route a click would open: as the tab model completes it from the tab on screen, and in its canonical form, so that one key is one route and the page that opens is the page that was warmed. An open the plugin would refuse is no intent.
    const { complete } = contributions;
    const completed =
      route === undefined
        ? undefined
        : complete === undefined
          ? route
          : complete(route, {
              from: activePageIn(tabs)?.location.route,
              source: OPENED_BY[source],
            });
    const to = normaliseRoute(completed);
    if (to === undefined) {
      perfMark('prefetch.off');
      prefetcher.intent(key, NOWHERE, source, 'off');
      return;
    }

    perfMark('prefetch.on');
    prefetcher.intent(key, to, source, 'on');
  };

  const attach = (palette: PaletteStore): (() => void) => {
    const stops = [
      palette.subscribeTo(
        highlighted,
        (route) => {
          intent('palette', route, 'palette');
        },
        (a, b) =>
          a === b || (a !== undefined && b !== undefined && routeKeyOf(a) === routeKeyOf(b)),
      ),
      // A page that opened holds what it read, in the same commit its warm-up is let go in, so the view it acquired is handed over and not closed.
      tabs.subscribe(() => {
        for (const { key } of prefetcher.getSnapshot()) {
          if (mounted(key)) {
            prefetcher.opened(key);
          }
        }
      }),
      // A plugin that is not ready any more, or whose page has no warm-up now, is not warmed: the warm-up of the plugin that was is let go.
      plugins.subscribe(() => {
        for (const { key, route } of prefetcher.getSnapshot()) {
          if (!eligible(route)) {
            prefetcher.opened(key);
          }
        }
      }),
    ];
    return () => {
      for (const stop of stops) {
        stop();
      }

      prefetcher.dispose();
    };
  };

  return { prefetcher, intent, resolve, attach };
}

/**
 * The tab model, the panel and the command palette of a window, over its plugins, from the session when there is one. They live as long as the window does. A part the session has
 * nothing for starts as it does with no session: no tab (the empty window), a closed panel.
 */
function createHost(
  plugins: PluginSource,
  panel: PanelStore | undefined,
  session: LoadedSession | undefined,
  onCloseWindow: (() => void) | undefined,
  saved: LoadedNotices | undefined,
  openSettingsWindow: ((target?: string) => Promise<unknown>) | undefined,
  terminalOptions: TerminalsOptions | undefined,
  connectionsApi: ConnectionsApi | undefined,
  activity: ActivityFeed | undefined,
  networker: PortForwardNetwork | undefined,
  userActivation: (() => boolean | undefined) | undefined,
  portsOptions: Partial<PortsDeps> | undefined,
  windows: WindowService | undefined,
  authority: ExtensionAuthority | null,
  scopes: WindowScopes | undefined,
  graph: GraphSource | undefined,
  pageGraph: PageGraphSource,
  resourceSearch: ObservedResourceTransport | undefined,
  themePreview: ThemePreview | undefined,
  bindings: Pick<KeymapBindings, 'getSnapshot' | 'subscribe' | 'validateAction' | 'setAction'>,
  openReportWindow: ((category: ReportCategory) => Promise<unknown>) | undefined,
  toastDuration: HostValue<number> | undefined,
  updates: Updates | undefined,
  problemsService: ProblemsApi | undefined,
  pageLayouts: PageLayoutStore | undefined,
  sourceNeeds: HostPaletteDeps['sourceNeeds'],
  onQuit: (() => void) | undefined,
  leftOpenApi?: LeftOpenApi,
  columnLayouts?: ColumnLayouts,
): Host {
  // Where a choice of a row of the panel, or of a sidebar's own, goes.
  const opening = () => ({
    tabs: navigation.tabs,
    resourceRoute: (resource: LinkedResource) => resourceRoute(plugins, resource),
    contributions,
    connections,
    notices: notices.store,
    resolve,
    platform: platformOf(navigator),
  });
  const frames = new PageFrames();
  const nodes = new Published<readonly SidebarNodeV1[] | null>();
  const pluginScopeNodes = new Published<readonly SidebarNodeV1[] | null>();
  const sidebarOpen = new Published<readonly string[]>();
  const names = new ConnectionNames();
  // The connections are made after the tab model, whose open they drive, and the contributions the model asks read them: a reference closes the circle.
  const known: { current: HostConnections | undefined } = { current: undefined };
  const ownerOf = (id: string) => entryOf(plugins, id);
  const mountNodes = (route: ExtensionViewRoute) =>
    (route.connection === undefined ? pluginScopeNodes : nodes).get(route.plugin);
  // The lists over several connections. The new frame alone draws them, and every window keeps them. What the tabs name is read before the tabs are.
  const sets = createSets(session?.sets);
  const model: { current: TabsStore | undefined } = { current: undefined };
  const faceOf = (id: string) => {
    const set = sets.get(id);
    return (
      set &&
      faceOfSet(
        set,
        known.current?.store.getSnapshot().connections ?? [],
        known.current?.organization?.getSnapshot().home,
      )
    );
  };

  const contributions = createContributions({
    plugins,
    frames,
    names,
    together: {
      nameOf: (id) => faceOf(id)?.name,
      fullOf: (id) => faceOf(id)?.full,
      backOf: (id) => {
        const from = sets.get(id)?.from;
        const state = model.current?.getSnapshot();
        const area = from && contributions.area?.(from);
        const last = state?.recent.find((tab) => model.current?.areaOf(tab) === area);
        const route = last === undefined ? undefined : state?.tabs[last]?.location.route;
        return route?.kind === undefined ? (route ?? from) : from;
      },
      subscribe: sets.subscribe,
    },
    choice: (plugin) => choiceOf(known.current, plugin),
    describeView: (route, said) => {
      const owner = ownerOf(route.plugin);
      return viewFace(
        authority,
        owner,
        route,
        known.current?.store.getSnapshot(),
        mountNodes(route),
        said,
      );
    },
  });
  const restored = session?.restore({ contributions });
  const store = panel ?? createPanelStore({ initial: restored?.panel });
  const logs = createLogStreams(store, {
    keep: { ...sessionLogKeep(window), open: openLogSession },
  });
  // A move that leaves the drawn page drawn leaves its tab marked, also once a person has agreed to it: a form that survives it still holds its text.
  const keepsPage = (from: PageTab, to: { readonly route: TabRoute; readonly key: string }) =>
    pageKeyOf(plugins.getSnapshot(), from) ===
    pageKeyOf(plugins.getSnapshot(), {
      id: from.id,
      location: { ...from.location, route: to.route, key: to.key },
    });
  const tabs = withWindows(
    createTabsStore({
      contributions,
      initial: restored?.tabs,
      keepsPage,
      samePage: (from, to) => samePage(plugins, from, to),
      holds: (id) => tabsWithForms().has(id),
    }),
    store,
    windows,
    { of: ({ route }) => sets.get(togetherOf(route)), take: sets.take },
  );
  model.current = tabs;
  frames.follow(tabs);
  const navigation = createTabNavigation(
    tabs,
    windows === undefined
      ? undefined
      : async (unsaved) => windows.confirmDiscard(await windows.name(), unsaved),
  );
  // A page forwards a port where the window has a networker to ask, from a user action: the Ports tool is shown once a forward has started, and a plugin that stops has no forwards left (the host says nothing of it, the window's own store does).
  const forwarding: PortForwarding | undefined =
    networker === undefined
      ? undefined
      : {
          ...networker,
          revealPortsTool: () => {
            revealPortsTool(store);
          },
          userActivation: userActivation ?? windowActivation,
          plugins: {
            running: (id) =>
              plugins.getSnapshot().some((entry) => entry.id === id && entry.phase === 'ready'),
            subscribe: plugins.subscribe,
          },
          ends: {
            ...networker.ends,
            connected: (plugin, connection) =>
              connectedOf(known.current?.store, plugin, connection),
          },
        };
  countPresses();
  let spent: number | undefined;
  const takePress = (): boolean => {
    const press = lastPress();
    if ((userActivation ?? windowActivation)() !== true || press === spent) {
      return false;
    }

    spent = press;
    return true;
  };

  const external = createExternalOpener({
    open: portsOptions?.openExternal ?? openExternal,
    lastPress,
    userActivation: userActivation ?? windowActivation,
    focused: () => document.hasFocus(),
  });
  const folders = createFolderPicker({
    pick: pickFolder,
    userActivation: userActivation ?? windowActivation,
    lastPress,
    focused: () => document.hasFocus(),
  });
  sayNewTabs(tabs, (words) => {
    notices.announcer.polite.announce(words);
  });
  const connections = makeConnections(
    connectionsApi,
    tabs,
    plugins,
    (route) => {
      const owner = ownerOf(route.plugin);
      const listed = known.current?.store.getSnapshot();
      // A view whose connection is gone is still the view that a person opens in another.
      return owner?.phase === 'ready' &&
        (sidebarScope(owner, route, listed) !== undefined ||
          resolveConnection(route, undefined, listed).kind === 'gone')
        ? viewLeaf(authority, owner, route, mountNodes(route))?.binding
        : undefined;
    },
    (notice) => notices.store.notify(notice),
    (words) => {
      notices.announcer.polite.announce(words);
    },
    store,
  );
  known.current = connections;
  if (connections !== undefined) {
    // From before the first page is drawn: what a page of a restored tab says at once is weighed against the list, and a rename describes every tab again.
    names.follow(connections.store);
    nameTabs(
      tabs,
      plugins,
      (plugin) => choiceOf(connections, plugin),
      connections.store,
      (tab) => draftPageOf(plugins.getSnapshot(), tab),
    );
  }

  // The menus of the page on screen take no newcomer once open: what they ask of its connection is read from when it is shown.
  const showPage = () => {
    const route = activePageIn(tabs)?.location.route;
    authority?.showPage(route?.plugin, route && connectionOf(route));
  };

  tabs.subscribe(showPage);
  forgetReadsOfPagesLeft(tabs);
  connections?.store.subscribe(showPage);

  // A connection that points elsewhere has the tabs taken off its objects (`moves.ts`).
  connections?.store.onMoves((moves) => {
    moves.watch(connections.store, tabs, plugins, store);
  });

  showPage();
  // What the page on screen is, worked out once for the window (`context.ts`), before the action host, which reads its facts: the record reads the action host's evidence through a getter, since the host is made after the facts it reads.
  // The per-tab store follows the tabs from the moment it is made, and for as long as the window lives, like the tab model it follows: a restored page writes in its first layout effect, which runs before any effect of this component, so a store that an
  // effect attached would lose that write. It listens to the tabs store of this window alone, so a host that is made and dropped (a replayed render) leaves nothing behind.
  const parts = createTabContextStore();
  parts.attach(tabs);
  const pageContext = createPageContext({
    tabs,
    plugins,
    connections: connections?.store,
    scopes: scopes?.saved.store,
    parts,
    panel: store,
    actions: () => actions,
  });
  // A window with no activity service (a test, a part that reports nothing) has a feed with no records.
  const feed =
    activity ??
    createActivityFeed({
      cancel: async () => undefined,
      markRead: async () => undefined,
      clear: async () => undefined,
      restore: async () => undefined,
    }).feed;
  const actions = createActionHost({
    plugins,
    tabs,
    facts: pageContext.facts,
    connections: connections?.store,
    contributors: authority ?? undefined,
    native: windows !== undefined,
    runs: activity,
    unheard: (title) => {
      notices.store.notify({
        severity: 'warning',
        title,
        detail: 'Outcome unknown',
        initiator: 'user',
      });
    },
  });
  const verbs =
    connections === undefined || connectionsApi === undefined
      ? undefined
      : createConnectionVerbs({
          store: connections.store,
          api: connectionsApi,
          reach: async (plugin, key) =>
            (await import('./connections/reach')).reachOf(
              tabs,
              store,
              windows,
              connectionsApi.ends,
            )(plugin, key),
        });
  // A forward's connection is named by what the window knows of its connections, and an address is opened with the window's own way; what a test gives wins.
  const ports = createPorts(store, {
    openExternal,
    names: portNamesOf(connections?.store, names),
    ...portsOptions,
  });
  const notices = createHostNotices({
    tabs,
    plugins,
    contributions,
    platform: platformOf(navigator),
    saved,
    authority,
    toastDuration,
    reportError:
      openReportWindow === undefined
        ? undefined
        : () => {
            void openReportWindow('bug');
          },
  });
  const ranking = observedRankingContext(pageContext);
  const resources =
    resourceSearch === undefined
      ? undefined
      : {
          transport: resourceSearch,
          context: {
            read: ranking,
            kindHints: createObservedKindHints(ownerOf),
            subscribe: (listener: () => void) => {
              const stops = [
                tabs.subscribe(listener),
                plugins.subscribe(listener),
                connections?.store.subscribe(listener),
                scopes?.saved.store.subscribe(listener),
              ];
              return () => {
                for (const stop of stops) {
                  stop?.();
                }
              };
            },
          },
          open: openObservedResource(resourceSearch, plugins, tabs),
        };
  // A pasted identifier is read by the hub through the window's own reads of the history, and its rows open as a link to the resource does.
  const identifiers =
    graph === undefined
      ? undefined
      : {
          find: graph.reads.find,
          offered: graph.offered,
          recorded: graph.recorded,
          active: ranking,
          open: openResolvedResource(resolveIdentifier, plugins, tabs),
        };
  // The Terminal's screen reader choice is the window's: it comes back from the session as the person left it (off when the session says nothing), and the session saves it again. A command that ran long in a terminal that is not in front is
  // told to the window's notices (the tool's own rule); what a test gives as the options wins.
  const terminals = createTerminals(
    store,
    { notices: notices.store, ...terminalOptions },
    { screenReader: restored?.terminalScreenReader },
  );
  // Where a session of the bottom panel belongs is said as a tab's is, from the window's plugins and the names it holds for their connections.
  const contextOf = contextResolver(plugins, names);
  // An open session says its connection by the list's label too, which another connection of its name changes.
  names.onListed(() => {
    store.nameConnections((plugin, key) => {
      const entry = ownerOf(plugin);
      return entry && names.amongApps(plugin, key, appNameOf(entry));
    });
  });
  const shells =
    connections &&
    createResourceShells({
      plugins,
      connections: connections.store,
      sessions: terminals.sessions,
      activated: userActivation ?? windowActivation,
      contextOf,
      shown: authority?.showShell,
    });
  const panelHosts = panelHostsOf(logs, forwarding, shells, contextOf);
  // Showing a resource in the Graph page opens that page in a new tab beside the page that asked, as the palette's command does; the tab model's refusal is the answer.
  const openGraph: OpenGraph = ({ contribution, params }) => {
    const opened = tabs.open(
      { route: { plugin: HOST_PLUGIN, contribution, params } },
      { how: 'new', source: 'history' },
    );
    return opened.status === 'refused'
      ? ({ ok: false, reason: opened.message } as const)
      : ({ ok: true } as const);
  };

  const resolve = resolverOf(plugins, connections?.store);
  // A window with no problems service (a test, a part that reports nothing) reads no list.
  const problems = createHostProblems(
    problemsService,
    (plugin) => resolve.plugin(plugin).name,
    (plugin, connection) => resolve.connection(plugin, connection),
    () =>
      connections?.store
        .getSnapshot()
        .connections.filter((one) => one.state === 'connecting')
        .map((one) => ({ plugin: one.plugin, connection: one.key })) ?? [],
  );
  const graphs: Graphs = {
    window: graph === undefined ? undefined : windowGraphOf(graph, openGraph),
    page: pageGraphsOf(
      pageGraph,
      openGraph,
      () => graph?.recorded.getSnapshot().weakLinks === true,
      actions.store,
    ),
    findings: pageFindingsOf(problems),
  };
  const terminalMenu =
    shells && authority
      ? createTerminalExtensionMenu({
          shells,
          panel: store,
          sessions: terminals.sessions,
          authority,
          actions,
          tabs,
          notices: notices.store,
          name: (plugin) => contributorName(plugins.getSnapshot(), authority, plugin),
        })
      : undefined;
  // The Problems and Operations tools read the window's producers: its plugins, its connections and the activity service's records. Without a feed there are none of the last (a window of a test, or of a part that reports nothing).
  const operations = createOperations({
    feed,
    resolve,
    muted: mutedOf(notices.store),
    retry: createOperationRetry(actions),
    fail: (failure) => {
      cancelFailed(notices.store, failure);
    },
    unanswerable: (title, another) => {
      questionNotShown(notices.store, title, another);
    },
  });
  const onScreen: OnScreen = {
    dialog: () => actions.runner.getSnapshot(),
    records: feed.getSnapshot,
  };
  const clearFailed = (count: number, what: 'clear' | 'undo'): void => {
    notices.store.notify({
      severity: 'error',
      title:
        what === 'undo'
          ? "Couldn't undo"
          : `Couldn't clear ${String(count)} ${count === 1 ? OPERATIONS_WORDS.one : OPERATIONS_WORDS.many}`,
      initiator: 'user',
    });
  };

  // The host answers its own windows alone: a page in a browser is refused, so it keeps none and asks for none.
  const leftOpen =
    leftOpenApi === undefined || !isNativeWindow()
      ? undefined
      : createLeftOpen({
          api: leftOpenApi,
          actions,
          fail: (entry, error) => {
            console.error(`[left-open] ${entry.id} was not dismissed`, error);
            notices.store.notify({
              severity: 'error',
              title: `Couldn't dismiss ${entry.object.name}`,
              initiator: 'user',
            });
          },
        });
  const runs = createRunTeller({
    operations,
    notices: notices.store,
    take: feed.takeNotices,
    refused: clearFailed,
    inSight: (row) => isInSight(row.id) || runOnScreen(onScreen, row),
  });
  const deletes = createResourceDeletes(notices.store, actions, runs.tellsEnd);
  const settings = createSettingsControl({
    load: async () => import('../../shell/settings/surface'),
    openWindow: openSettingsWindow,
    openPage: (page) =>
      (page === 'themes'
        ? openThemeRegistry(tabs)
        : openHostPage(tabs, resourceVisualsPage, 'settings', 'new')
      ).status === 'done',
  });
  const slots = createSlotSwitch();
  const filterButton = (): HTMLButtonElement | undefined => {
    if (store.getSnapshot().maximized) {
      return undefined;
    }

    const page = activePageIn(tabs);
    const route = page?.location.route;
    if (page === undefined || route === undefined || route.kind === 'extension-view') {
      return undefined;
    }

    const owner = ownerOf(route.plugin);
    if (
      owner?.phase !== 'ready' ||
      owner.contribution.pages[pageOf(owner.contribution, route)]?.kind !== 'filter-list'
    ) {
      return undefined;
    }

    for (const slot of document.querySelectorAll<HTMLElement>('[data-page-slot]')) {
      if (slot.dataset.tabId === page.tabId) {
        return (
          slot.querySelector<HTMLButtonElement>(
            '[data-ov-part="list-filter-bar"] > [data-ov-part="add-filter"]',
          ) ?? undefined
        );
      }
    }

    return undefined;
  };

  // The connections' hosts are made once, for the pages and for the warm-ups of them (`createWarmup`).
  const connectionsHosts = connectionsHostsOf(connections, verbs, () => {
    openHostPage(navigation.tabs, credentialsPage, 'connection');
  });
  const warmup = createWarmup({
    plugins,
    tabs,
    contributions,
    connections,
    selection: scopes?.saved.store,
    connectionsHosts,
    pageGraph: graphs.page,
  });

  const railBadges = railBadgesOf({ connections });
  const credentials: HostConnections['credentials'] = {
    subscribe: railBadges.subscribe,
    getSnapshot: () => railBadges.getSnapshot().get(CREDENTIALS_PAGE),
  };
  const together =
    !NEW_FRAME || connections === undefined || connectionsApi?.together === undefined
      ? undefined
      : createTogether({
          api: connectionsApi.together,
          sets,
          tabs: navigation.tabs,
          plugins,
          connections,
          selection: scopes?.saved.store,
          panel: store,
          layouts: () => columnLayouts,
          open: (plugin, connection) => {
            openers.sidebar({ kind: 'connection', plugin, connection }, undefined);
          },
          tell: (title) => {
            notices.store.notify({ severity: 'info', title, initiator: 'user' });
          },
        });
  const openers = {
    problems: subjectOpener(opening(), 'problems'),
    operations: subjectOpener(opening(), 'operations'),
    sidebar: subjectOpener(opening(), 'sidebar'),
  };
  return {
    lost: connections && countLosses(connections.store),
    sets,
    together,
    frames,
    parts,
    pageContext,
    inspectors: new Inspectors(),
    names,
    nodes,
    pluginScopeNodes,
    sidebarOpen,
    sayViewTitle: (tabId, view, title) => {
      const words = viewWords(title, view, plugins, contributions.describe);
      if (words !== undefined) {
        tabs.setViewTitle(tabId, view, words ?? undefined);
      }
    },
    takePress,
    moveView: (tabId, view, params, push) => {
      const state = tabs.getSnapshot();
      const at = state.tabs[tabId]?.location;
      if (
        state.active !== tabId ||
        at?.route.kind !== 'extension-view' ||
        !sameView(at.route, view)
      ) {
        return;
      }

      const asked = askedViewParams(at.route, params);
      if ('problem' in asked) {
        console.warn(
          `[plugins] ${pluginOf(view.offer)} view ${view.offer}: setParams was ignored: ${asked.problem}`,
        );
        return;
      }

      // Nothing to change takes nothing of the person's press.
      if (sameRoute(at.route, asked.route)) {
        return;
      }

      // What is typed in a form of the view is kept by the location's key (`draftPageOf`), which parameters are no part of.
      if (push && takePress()) {
        navigation.tabs.navigate(
          tabId,
          { route: asked.route },
          { history: 'push', source: 'page', byPage: true },
        );
      } else {
        tabs.replace(tabId, asked.route);
      }
    },
    panes: createPaneStores(),
    reportSidebarOpen: (owner, open, pane) => {
      if (owner !== undefined) {
        sidebarOpen.publish(pane === undefined ? owner : paneKey(owner, pane), open);
      }
    },
    tabs,
    navigation,
    panel: store,
    logs,
    logSave: logSaveOf(),
    terminals,
    terminalMenu,
    ports,
    panelHosts,
    graphs,
    contributions,
    opened: new Published<string>(),
    palette: createHostPalette({
      onQuit,
      tabs: navigation.tabs,
      tabNavigation: navigation,
      plugins,
      contributions,
      nodes,
      frames,
      names,
      connections,
      verbs,
      resources,
      identifiers,
      actions,
      bindings,
      filterButton,
      panel: store,
      platform: platformOf(navigator),
      onCloseWindow,
      openSettings: settings.open,
      pageLayouts,
      several: together && {
        title: together.places.way.label,
        shortcut: () => together.places.way.shortcut?.(),
        open: together.places.way.open,
      },
      sourceNeeds,
      homeNeeds: followNeeds(plugins, connections && { ...connections, credentials }, operations),
      updates,
      ...(openReportWindow === undefined
        ? {}
        : {
            openReport: (category: ReportCategory) => {
              void openReportWindow(category);
            },
          }),
      themePreview,
      lastShown: (plugin) =>
        sidebarPageRoute(ownerOf(plugin), recentTabOf(tabs.getSnapshot(), plugin)?.location.route),
      panelHosts,
      terminalScreenReader: {
        toggle: terminals.screenReader.toggle,
        say: notices.announcer.polite.announce,
      },
      terminalAccessibleView: terminals.openAccessibleView,
      terminalPanes: true,
      newTab: (after) => openNewTab(tabs, plugins, after),
      newTerminal: terminals.newSession.start,
      slots:
        authority === null ? undefined : { overlay: slots, say: notices.announcer.polite.announce },
    }),
    notices: { ...notices, runs },
    settings,
    slots,
    connections: connections &&
      verbs && {
        ...connections,
        credentials,
        folderItems: together?.folderItems,
        disconnect: (plugin, key) => {
          void verbs.disconnect(plugin, key);
        },
      },
    scopes: scopes && { selection: scopes.saved.store, values: scopes.values },
    connectionsHosts,
    warmup,
    verbs,
    deletes,
    actions,
    external,
    folders,
    pageStops: createPageStops(feed, operations, lastPress),
    problems,
    problemActionOwners: createProblemActionOwners(),
    operations,
    runs,
    activity: { operations, open: subjectOpener(opening(), 'activity'), clearFailed },
    operationsPage: {
      model: operations,
      open: subjectOpener(opening(), 'operations'),
      // The sheet of the finding that a fix run was for, fetched when one is first opened.
      finding: (finding, close) => (
        <Suspense fallback={null}>
          <FindingSheet host={problems} finding={finding} open={openers.operations} close={close} />
        </Suspense>
      ),
      leftOpen,
    },
    toolBadges: badgesOf(problems, operations),
    railBadges,
    feed,
    resolve,
    openers,
    findings: {
      host: problems,
      open: openers.problems,
      showProblems: () => {
        store.show({ tool: PROBLEMS_TOOL_ID });
      },
      leftOpen:
        leftOpen === undefined
          ? undefined
          : {
              list: leftOpen,
              showActivity: () => {
                store.show({ tool: OPERATIONS_TOOL_ID });
              },
            },
    },
  };
}

/** What Copy link of the tab menu copies: the address of a view of a sidebar, which the view's own links do not say. A page's links say theirs. */
const tabAddressOf = (route: TabRoute): string | undefined =>
  route.kind === 'extension-view' ? addressOf(route) : undefined;

/** Which place of a view a tab is at: its view and connection (the location's key), and the tab's generation, which a reload raises. Its parameters are none of it. */
const viewPlaceOf = (location: Location | undefined): string | undefined =>
  location === undefined ? undefined : `${String(location.generation)} ${location.key}`;

const memberOf = (value: unknown, name: string): unknown =>
  typeof value === 'object' && value !== null ? Reflect.get(value, name) : undefined;

/**
 * The sidebar as the shell reads it: the contribution's words, the nodes that open something (`openable`), and the entry of the page on screen as current, when it is this plugin's. On a page that is read in no connection (`bare`) the sidebar may be called something else (`pluginScope`,
 * KL7): each of its members that is left out is the sidebar's own.
 */
function sidebarOf(
  contribution: ContributionV1,
  nodes: readonly SidebarNodeV1[],
  trees: Pick<ShellSidebar, 'panes' | 'order' | 'views'> | undefined,
  current: string | undefined,
  bare: boolean,
  group: SidebarGroup | undefined,
  leaves: SidebarGroup['leaves'] | undefined,
): ShellSidebar {
  const { label, title, pluginScope } = contribution.sidebar;
  return {
    label: (bare ? pluginScope?.label : undefined) ?? label,
    title: (bare ? pluginScope?.title : undefined) ?? title,
    nodes: group ? [...nodes, group.node] : nodes,
    ...trees,
    auxiliary: leaves?.length
      ? { group: group?.node.id ?? '', leaves: leaves.map((leaf) => leaf.node.id) }
      : undefined,
    current,
  };
}

type ReadyEntry = Extract<PluginEntry, { readonly phase: 'ready' }>;

type FrameInputs = {
  readonly entries: readonly PluginEntry[];
  /** The window is waiting for a plugin: the inventory, a plugin's interface, or the plugin a link names. */
  readonly coming: boolean;
  /** A link at load is waiting for its plugin: a tab is on its way. */
  readonly waiting: boolean;
  /** The list of plugins was read and the host was heard: with no plugin to show, the empty window then draws Home or a first start, each a view frame. */
  readonly heard: boolean;
  /** The plugins have not all settled yet, once: the rail is not listed and no sidebar is drawn, and their regions are reserved empty (the sidebar's only for a page that will have one). */
  readonly held: boolean;
  /** The route of the tab on screen, or, with the last page of a connection closed (`emptied`), of its plugin's first page there. */
  readonly route: TabRoute | undefined;
  readonly emptied: boolean;
  /** The owner's own entries of its sidebar point. */
  readonly group: SidebarGroup | undefined;
  /** Another plugin declares a page there, so the sidebar is a stack from the start. */
  readonly stacked: boolean;
  /** Every entry of the point that is listed, of whichever tree. */
  readonly leaves: SidebarGroup['leaves'] | undefined;
  readonly frame: FrameV1 | undefined;
  /** The plugins that contribute, in the order of the rail. */
  readonly rail: readonly RailEntry[];
  /** The plugins that did not load: entries of the rail with no sidebar. */
  readonly failed: readonly RailEntry[];
  /** The plugins the person took off the rail (`RailControls.hidden`): the shell lists them in the rail's overflow menu and does not draw them on the rail. */
  readonly hidden: ReadonlySet<string>;
  /** The plugin whose sidebar shows: the ready plugin of the page on screen. */
  readonly shown: ReadyEntry | undefined;
  /** The main tree of the sidebar: what its hook answered that opens something, else the contribution's skeleton (on a page read in no connection, `bare`: none under a hook, and without one the entries that need no connection). */
  readonly opened: readonly SidebarNodeV1[];
  /** The sidebar is that of a page read in no connection (KL5): it is called what `pluginScope` says, and none is drawn while it has no entry. */
  readonly bare: boolean;
  /** The other trees of that sidebar, and what a command of a pane's header does. */
  readonly panes: readonly DrawnPane[];
  /** Every tree that is drawn, from the top, and the list the person arranges them in. */
  readonly order: readonly string[];
  readonly views: ShellSidebar['views'];
  readonly onPaneAction: (pane: string, action: string, event: ModifierEvent | undefined) => void;
  /** What the host pages' entries of the rail's bottom group say of what needs a person behind them, by the page's id. */
  readonly badges: ReadonlyMap<string, RailBadge>;
  /** The scope lane the page on screen published, as the shell draws it: its connection face a control when the window knows the plugin's connections (HM1; `connectionName.ts`, `laneFor`). */
  readonly lane: readonly ShellLaneFace[] | undefined;
  /** The quick view the custom page on screen shows (LH4c), as the shell's right region takes it: absent when the page shows none. Only a custom page's registration has it. */
  readonly inspector: ShellInspector | undefined;
};

/**
 * What a tab's page is drawn from scratch for (`Shell`'s `pageKey`, KL7): the tab's place, which holds the route's parameters, except for a custom page, whose Body keeps what it keeps in state across a change of its own parameters (`context.setParams`, a link or an entry of the sidebar to the same
 * page, Back and Forward). It is another page when its plugin, its page or the connection it is read in changes, and the same page, given the new parameters, when they alone do; a reload and another tab draw it again as they always did (the tab's generation and its slot are not here). Keep-alive is by
 * tab (`state.mounted`), and a tab's page memory (`pageState`) by tab and history entry, so neither depends on the parameters: two tabs of one page with different parameters keep a Body each. A tab whose plugin is not ready draws a state and not a page, and its place stands.
 */
function pageKeyOf(entries: readonly PluginEntry[], tab: PageTab): string {
  const { location } = tab;
  const { route } = location;
  const key = placeOf(location);
  if (route.kind === 'extension-view') {
    return key;
  }

  // A host page that follows its route is the same page whatever the parameters are: the page reads them, and keeps what it holds.
  const hosted = hostPageOf(route);
  if (hosted?.followsRoute === true) {
    return routeKey({ plugin: route.plugin, contribution: route.contribution, params: {} });
  }

  const entry = entries.find((candidate) => candidate.id === route.plugin);
  if (entry?.phase !== 'ready') {
    return key;
  }

  const page = pageOf(entry.contribution, route);
  const connection = drawnConnectionOf(tab.id, route);
  return entry.contribution.pages[page]?.kind === 'custom'
    ? routeKey({
        plugin: route.plugin,
        contribution: page,
        params: connection === undefined ? {} : { connection },
      })
    : key;
}

/** Whether a plugin that is ready declares a landing (KL2): what it opens when it is opened and no connection is named is the landing, which needs no list of connections to be chosen from. */
const hasLanding = (entries: readonly PluginEntry[], plugin: string | undefined): boolean =>
  entries.some(
    (entry) =>
      entry.id === plugin && entry.phase === 'ready' && entry.contribution.landing !== undefined,
  );

/** What the window reads where it has no connection API: nothing, ever. */
const ABSENT = {
  subscribe: (): (() => void) => () => undefined,
  getSnapshot: (): undefined => undefined,
};

/** The plugins taken off the rail when the window has no order of the host's: none. One set, so that a window without one does not make a new set in each render. */
const NO_HIDDEN: ReadonlySet<string> = new Set();

/**
 * What the shell draws around the tab on screen. The island, the lane and the landmarks follow the tab on screen: while its plugin is loading (or a tab is on its way, from a link, or from a
 * session whose plugin is not known yet) the frame is pending, its regions reserved, so the plugin's frame lands in the rectangles they hold; a plugin that did not load is drawn bare. The rail
 * and the sidebar follow it too: every plugin has an entry, the current one is the plugin of the page on screen, and the sidebar is that plugin's with the page current in it. Until every
 * plugin has settled once the rail is held (`held`): reserved empty, listed when the last plugin has said what it is, so a plugin that registers late moves no entry that is drawn; the sidebar comes with it. With no plugin
 * that contributes there is nothing to reserve for and nothing to show: the frame is bare.
 */
function registrationOf({
  entries,
  coming,
  waiting,
  heard,
  held,
  route,
  emptied,
  lane,
  inspector,
  rail,
  failed,
  hidden,
  shown,
  opened,
  bare,
  panes,
  order,
  views,
  onPaneAction,
  group,
  stacked: isStacked,
  leaves,
  badges,
}: FrameInputs): ShellRegistration {
  const active =
    route === undefined ? undefined : entries.find((candidate) => candidate.id === route.plugin);
  const loading = entries.find((candidate) => candidate.phase === 'loading');

  const sidebar = ((): ShellSidebar | undefined => {
    if (shown?.phase !== 'ready') {
      return undefined;
    }

    const { contribution } = shown;
    // The entry that stays selected while an object is open is the list it belongs to.
    const ordinary = route?.kind === 'extension-view' ? undefined : route;
    const onScreen = ordinary && contribution.pages[pageOf(contribution, ordinary)];
    // The window draws a page that is read in no connection with the rail and no tree (an empty `role=tree` is an axe fault) while there is no entry for one.
    if (bare && opened.length === 0 && !group && panes.length === 0) {
      return undefined;
    }

    // The entry of the page on screen: the leaf that opens that page with the parameters the route carries, else the page's leaf that names none. An object's page selects the list it belongs to (its parameters are the object's, and no leaf is made of them).
    // The host's page of an object selects the host's list of its type.
    const listOfObject =
      ordinary?.contribution === SCHEMA_OBJECT_PAGE
        ? { page: SCHEMA_LIST_PAGE, params: { type: textParamsOf(ordinary).type ?? '' } }
        : undefined;
    const asked = ordinary
      ? (listOfObject ??
        (objectOf(onScreen) !== undefined
          ? { page: objectOf(onScreen)?.list?.page, params: NO_PARAMS }
          : { page: pageOf(contribution, ordinary), params: textParamsOf(ordinary) }))
      : undefined;
    const viewed = route?.kind === 'extension-view' && route.point === contribution.sidebar.outlet;
    const readIn = ordinary && connectionOf(ordinary);
    const trees = [opened, ...panes.map((pane) => pane.nodes)];
    // An object that has an entry of its own (a hook may list some) selects it, by the parameters that name the object, whatever else the route holds; any other object selects its list.
    const object = ordinary && objectOf(onScreen);
    const own =
      ordinary &&
      object &&
      currentIn(
        trees,
        pageOf(contribution, ordinary),
        identityOf(object, textParamsOf(ordinary)),
        readIn,
      );
    const onPage =
      viewed || emptied
        ? undefined
        : (own ??
          (asked?.page === undefined
            ? undefined
            : currentIn(trees, asked.page, asked.params, readIn)));
    const onView = viewed
      ? leaves?.find((leaf) => leaf.binding.offer === route.offer)?.node.id
      : undefined;
    const current = viewed
      ? group?.leaves.find((leaf) => leaf.node.id === onView)?.node.id
      : onPage?.at === 0
        ? onPage.id
        : undefined;
    const stacked = panes.map(({ actions, header: _header, ...pane }, at): ShellSidebarPane => ({
      ...pane,
      current:
        onPage?.at === at + 1 ? onPage.id : pane.nodes.find((node) => node.id === onView)?.id,
      actions: actions.map((action) => ({
        ...action,
        onSelect: (event) => {
          onPaneAction(pane.id, action.id, event);
        },
      })),
    }));
    const single =
      (contribution.sidebar.panes?.length ?? 0) === 0 &&
      contribution.sidebar.usePanes === undefined &&
      !isStacked;
    return sidebarOf(
      contribution,
      opened,
      single ? undefined : { panes: stacked, order, views },
      current,
      bare,
      group,
      leaves,
    );
  })();
  // Every entry in the place the host gave it, the ones that did not load among them: a plugin that is being updated or failed is where the person put it, and not at the end.
  const listed = listedOf(rail, failed);
  // The host's own pages that ask for an entry (`HostPageDefinition.rail`): the rail's bottom group, with the page on screen current.
  const pages = railPages();
  const hostOnScreen =
    route?.kind !== 'extension-view' && route?.plugin === HOST_PLUGIN
      ? route.contribution
      : undefined;
  const footer: ShellRailFooter | undefined =
    pages.length === 0
      ? undefined
      : {
          label: 'Pages',
          entries: pages.map(({ id, title, icon }) => ({
            id,
            label: title,
            icon,
            ...(badges.has(id) ? { badge: badges.get(id) } : {}),
          })),
          current: hostOnScreen,
        };
  const railData: ShellRail | undefined =
    held || listed.length === 0
      ? undefined
      : {
          label: 'Plugins',
          moreLabel: 'More plugins',
          entries: listed.map(({ id, label, icon, image, brand, status, problem }) => ({
            id,
            label,
            icon,
            ...(image === undefined ? {} : { image }),
            ...(brand === undefined ? {} : { brand }),
            ...(status === undefined ? {} : { status }),
            ...(problem === undefined ? {} : { problem }),
            ...(hidden.has(id) ? { hidden: true as const } : {}),
          })),
          current: currentRail(listed, route),
          ...(footer === undefined ? {} : { footer }),
        };

  // The rail waits for the plugins with its track reserved, and so does the sidebar of a page that has one; no lane is reserved (it is the frame's, and a frame that is known says whether it has one).
  const holding = held ? { held: true as const } : {};
  const holdingBoth = held ? { ...holding, pending: true as const } : {};
  if (route?.kind !== 'extension-view' && route?.plugin === HOST_PLUGIN) {
    // A page of the host's own (the Plugins page) draws its own list beside its detail: the frame has the rail, no sidebar track and no scope lane, and the page is its own scroll owner.
    return {
      plugin: { name: 'Omniview' },
      layout: hostPageOf(route)?.layout ?? 'pane',
      rail: railData,
      ...holding,
    };
  }

  if (route === undefined || active === undefined) {
    // No tab, or a tab of a plugin the host does not have (its page says so). With no tab the window is loading, or it is empty: the empty window is a view frame (Home, or the first start with no plugin), loading is
    // a collection state (the kit's loading skeleton). A tab is on its way when a link waits for its plugin, or when the tab on screen is one whose plugin is not known yet: its frame is pending.
    // The empty window has no lane and no sidebar, and no tab is coming for it: only its rail is reserved.
    const empty = route === undefined && !coming && (entries.length > 0 || heard);
    const pending = route === undefined ? waiting : coming;
    return {
      plugin: { name: loading?.name ?? 'Omniview' },
      layout: empty ? 'frame' : 'pane',
      ...(pending ? { pending: true as const } : holding),
      rail: railData,
    };
  }

  if (active.phase === 'loading') {
    return { plugin: { name: active.name }, layout: 'pane', pending: true, rail: railData };
  }

  if (active.phase === 'failed') {
    return { plugin: { name: active.name }, layout: 'pane', rail: railData, ...holding };
  }

  const { contribution } = active;
  if (route.kind === 'extension-view') {
    return {
      plugin: { name: contribution.plugin.name },
      ...holdingBoth,
      rail: railData,
      layout: 'frame',
      sidebar,
      scope: lane,
    };
  }

  const page = contribution.pages[pageOf(contribution, route)];
  return {
    plugin: { name: contribution.plugin.name },
    ...holdingBoth,
    rail: railData,
    // A detail page and an overview page (which draws the same anatomy for a scope) are frames (a pane whose root is a kit view frame): their header and strip are the frame's fixed chrome and the active tab's panel is its one scroll region (`ViewFrame`). A custom page is a document unless it says it owns its scrolling (`layout`). A list owns its own scrolling.
    layout: emptied
      ? 'frame'
      : page?.kind === 'custom'
        ? (page.layout ?? 'document')
        : page?.kind === 'detail' || page?.kind === 'overview'
          ? 'frame'
          : 'pane',
    sidebar,
    scope: lane,
    ...(page?.kind === 'custom' && inspector !== undefined ? { inspector } : {}),
  };
}

type NoPagesInputs = Parameters<typeof NoPages>[0];

type EmptyInputs = Pick<FrameInputs, 'entries' | 'coming'> &
  Pick<PluginHostProps, 'inventory' | 'onRetryInventory'> & {
    /** Whether there is something of a plugin to show Home for, though none is to be opened (`useSomethingKept`). */
    readonly kept: boolean | undefined;
    readonly onOpen: (plugin: string) => void;
    /** The window's plugin store and what it knows of the connections of its plugins (HM1, HM2): the empty window is Home, which reads them itself, as the Home tab does. Absent connections: the window has no connection API, and Home lists none. */
    readonly plugins: PluginSource;
    readonly connections: HostConnections | undefined;
    /** The window's problems, of which Home shows what resolved. */
    readonly findings: Omit<FindingsSlotProps, 'subject'>;
    /** The window's runs, and its Retry for a plugin that did not load. */
    readonly runs: Parameters<typeof NoTabs>[0]['runs'];
    readonly openSettings: Parameters<typeof NoTabs>[0]['openSettings'];
    readonly onRetry: (id: string) => void;
    /** Opens the Plugins page: what an installation with no plugin offers. */
    readonly onBrowse: () => void;
    /** What the connection shows whose last page was closed. Absent: the window is in none. */
    readonly noPages: NoPagesInputs | undefined;
    /** The same for Home, where it is drawn with no plugin installed. Absent: one is, or it is not known yet. */
    readonly addPlugin: (() => void) | undefined;
  };

/** The glyph of what the island shows while there is no tab: the plugin that is waited for by its own, else the Plugins page's. */
function emptyTileOf(entries: readonly PluginEntry[], coming: boolean) {
  const loading = coming && entries.find((entry) => entry.phase === 'loading');
  return { icon: loading ? (loading.categoryGlyph ?? 'box') : 'puzzle' } as const;
}

const NOTHING_SAID = {
  subscribe: (): (() => void) => () => undefined,
  getSnapshot: () => undefined,
};

/** Whether Home has something to show with no plugin to open: one that is installed, or a connection that the host knows. `undefined`: the host was not heard yet. */
function useSomethingKept(
  installed: boolean,
  connections: HostConnections | undefined,
): boolean | undefined {
  const { subscribe, getSnapshot } = connections?.organization ?? NOTHING_SAID;
  const said = useSyncExternalStore<OrganizationState | undefined>(subscribe, getSnapshot);
  return installed || (said?.phase === 'asked' ? undefined : (said?.home?.apps.length ?? 0) > 0);
}

/** Where a window is that shows no page of a plugin: an empty tab, or a connection whose last page was closed (`left`). It is the plugin's first page there. `undefined` once the connection is not in the list any more, or its plugin does not run. */
function emptiedIn(
  entries: readonly PluginEntry[],
  left: TabRoute | undefined,
  known: ConnectionsState | undefined,
): Route | undefined {
  const at = left && areaConnectionOf(entries, left);
  const plugin = at?.plugin ?? newTabPlace(left)?.plugin;
  const entry = entries.find((candidate) => candidate.id === plugin);
  if (plugin === undefined || entry?.phase !== 'ready') {
    return undefined;
  }

  const { home, landing, pages } = entry.contribution;
  if (at === undefined) {
    return { plugin, contribution: landing ?? home, params: {} };
  }

  const route = { plugin: at.plugin, contribution: home, params: { connection: at.key } };
  return resolveConnection(route, pages[home], known).kind === 'gone' ? undefined : route;
}

/** What the island shows while there is no tab: the plugins' own states, in the host's words; and once they have settled, the empty window (decision A17). */
function EmptyWindow({
  entries,
  coming,
  inventory,
  kept,
  onRetryInventory,
  onOpen,
  onBrowse,
  addPlugin,
  plugins,
  connections,
  findings,
  runs,
  openSettings,
  onRetry,
  noPages,
}: EmptyInputs): ReactNode {
  // Home that was shown stays while the plugins are asked for again, as after a host that ended: what a person has open on it would be gone.
  const [isShown, setShown] = useState(false);
  const isWaiting =
    entries.length > 0
      ? coming
      : inventory === 'loading' || (inventory === 'ready' && kept === undefined);
  const isHome =
    (isShown && isWaiting) ||
    (entries.length > 0 ? !coming : inventory === 'ready' && kept === true);
  if (isHome !== isShown) {
    setShown(isHome);
  }

  // A state that is not loading is the window's first meaningful state when no tab is open (`useReportSettled`): no tab waits for it, but the window's startup marks do.
  if (!isHome && entries.length === 0) {
    if (inventory === 'failed') {
      return (
        <>
          <PlaceholderPage
            title="Plugins"
            state={{
              kind: 'failed',
              message: 'The list of installed plugins could not be read.',
              retry: onRetryInventory,
            }}
          />
          <Settled />
        </>
      );
    }

    return inventory === 'loading' || kept === undefined ? (
      <>
        <PlaceholderPage title="Plugins" state={{ kind: 'loading' }} />
      </>
    ) : (
      <>
        <Suspense fallback={null}>
          <FirstStart
            fallback={<PlaceholderPage title="Plugins" state={{ kind: 'ready' }} empty />}
            onBrowse={onBrowse}
          />
        </Suspense>
        <Settled />
      </>
    );
  }

  const loading = entries.find((entry) => entry.phase === 'loading');
  if (!isHome) {
    // A fragment as every other state is, so that the page in it keeps its place in the tree between them.
    return (
      <>
        <PlaceholderPage title={loading?.name ?? 'Plugins'} state={{ kind: 'loading' }} />
      </>
    );
  }

  if (noPages !== undefined) {
    return (
      <>
        <NoPages {...noPages} />
        <Settled />
      </>
    );
  }

  return (
    <>
      <NoTabs
        plugins={plugins}
        connections={connections}
        onOpen={onOpen}
        onAddPlugin={addPlugin}
        onBrowsePlugins={onBrowse}
        problems={findings}
        runs={runs}
        openSettings={openSettings}
        onRetry={onRetry}
      />
      <Settled />
    </>
  );
}

type ListProps = {
  readonly entry: PluginEntry & { readonly phase: 'ready' };
  readonly route: Route;
  readonly page: string;
  readonly frames: PageFrames;
  /** What the plugin asks of the bottom panel: `ctx.panel`. */
  readonly panelHost: PanelHostV1;
  /** The window's `ctx.graph` handles and its own readers of the graph (`graphHost.ts`). */
  readonly graphs: Graphs;
  /** Where the page keeps what the person chose in it (the sort of the list), for this window to give back when the page is drawn again: the tab's own. */
  readonly memory: PageMemory;
  /** The tab model and the tab this page is drawn for, what the window knows of its connections and the installed plugins, by which a contributor is named: the menus of the rows and of the header are placed in the tab on screen, in a connection that is connected. */
  readonly tabs: TabsStore;
  readonly tabId: TabId;
  readonly location: PageTab['location'];
  readonly actions: WindowActionHost;
  readonly activity: ActivityFeed;
  readonly connections: HostConnections | undefined;
  readonly entries: readonly PluginEntry[];
  /** What the person chose in each connection (SC1): the page's hook is told what was chosen in the connection it is read in, and is drawn again when that changes. Absent: the window keeps no choice. */
  readonly selection: ScopeSelectionStore | undefined;
  /** The connection the page is read in (`resolveConnection`). What is chosen is read for it. */
  readonly readIn: string | undefined;
  readonly deletes: ResourceDeletes;
  readonly plugins: PluginSource;
  /** The settings of the plugin's connections, which a list hook is given as a detail page's is. */
  readonly connectionSettings?: ConnectionSettingsV1 | undefined;
};

/** Two subscriptions as one. */
function both(
  first: ((changed: () => void) => () => void) | undefined,
  second: (changed: () => void) => () => void,
) {
  return (changed: () => void) => {
    const stops = [first?.(changed), second(changed)];
    return () => {
      for (const stop of stops) {
        stop?.();
      }
    };
  };
}

/**
 * Whether a list draws more than its skeleton, so that the page it replaces can go (`useReportSettled`): rows, a failure, the whole set when it has none, and of a source that gives evidence its reply or its refusal. A source that is read in part and has nothing yet is loading
 * (`deriveListView`, `FilterList`), and a page that waits for it shows the page before, not an empty body.
 */
function listSettled<TRow>(source: ListSource<TRow>, filtering: boolean): boolean {
  if (source.rows.length > 0 || source.state.kind === 'failed') {
    return true;
  }

  if (!filtering) {
    return source.state.kind === 'ready' && source.complete;
  }

  // A source that gives no valid evidence is the page's own error, which is drawn at once.
  if (!isFilterListSource(source)) {
    return true;
  }

  const { access, received } = source.filtering;
  return (
    received !== 'none' ||
    access === 'denied' ||
    (access === 'unavailable' && source.state.kind !== 'loading')
  );
}

/** Whether the rows of a source that is ready are its current ones, and not the first part of a snapshot that is still read or the last rows of a source that opens again. A source that gives no evidence of its rows vouches for them by being ready. */
const isVouched = <TRow,>(source: ListSource<TRow>): boolean =>
  !isFilterListSource(source) ||
  (source.filtering.access === 'readable' && source.filtering.received === 'snapshot');

/** Whether a detail or overview page draws more than its loading body (`deriveDetailModel`): the object, or what became of it. A source that says ready and has no view yet is still on its way. */
function detailSettled({ state, view }: DetailSource): boolean {
  return state.kind === 'ready' ? view !== undefined : state.kind !== 'loading';
}

/**
 * What a page that draws a state of its own, with nothing to wait for, renders beside it: the tab shows the page at once (`useReportSettled`). A component of its own and not a call in the page's body, because `ListContribution` reads what its tab kept while it renders
 * (`memory.read()`), which the React Compiler leaves alone as long as it only decides what is drawn; a hook that is given a value derived from it makes the compiler keep that value from the first render, and the page would then be as old as that.
 */
function Settled(): null {
  useReportSettled(true);
  return null;
}

/** Check saved filters before dispatching either list hook, including a list without filters after a bundle rollback. */
function ListContribution(
  props: ListProps & {
    /** The page the route names: the plugin's, or the one the host made for a type. */ readonly list:
      | PageV1
      | undefined;
  },
) {
  const { list: page, page: pageId, memory } = props;
  if (page?.kind !== 'list' && page?.kind !== 'filter-list') {
    throw new Error(`The plugin has no list page "${pageId}"`);
  }

  const [retry, setRetry] = useState<{ readonly revision: number; readonly problem?: string }>({
    revision: 0,
  });
  const kept = memory.read();
  const valid = useMemo(
    () =>
      checkListFilterMemory(
        kept,
        page.kind === 'filter-list' ? page.definition.filters : undefined,
      ),
    [kept, page],
  );
  if (!valid) {
    // What the tab kept that this page cannot apply is its own state, drawn at once.
    return (
      <>
        <Settled />
        <SelectionCleared />
        <ListStatusPage
          definition={page.definition}
          state={{
            kind: 'error',
            title: 'Unavailable filter',
            message: retry.problem ?? 'This plugin version cannot apply the saved filters.',
            action: {
              label: 'Clear saved filters',
              onSelect: () => {
                const cleared = clearListFilterMemory(memory.read());
                if (cleared.kind === 'rejected') {
                  setRetry({
                    revision: retry.revision,
                    problem: 'The saved filters could not be cleared within the tab state limit.',
                  });
                  return;
                }

                memory.write(cleared.value);
                setRetry({ revision: retry.revision + 1 });
              },
            },
          }}
        />
      </>
    );
  }

  return (
    <RefusedToldContext.Provider value={typeOf(page)}>
      <ListData
        key={`${page.kind}:${props.entry.generation ?? ''}:${page.resourceType ?? ''}`}
        {...props}
        list={page}
      />
    </RefusedToldContext.Provider>
  );
}

type ListDataProps<TRow> = ListProps & { readonly list: ListPageV1<TRow> | FilterListPageV1<TRow> };

/** The type that a list page lists, as its plugin's catalog names it. */
const typeOf = ({ resourceType }: { readonly resourceType?: string | undefined }) =>
  resourceType?.slice(resourceType.indexOf('/') + 1);

/** The plugin's one list hook and frame publication. List commands and outlets are read below the authority gate. */
function ListData<TRow>({
  entry,
  route,
  page: pageId,
  list: page,
  frames,
  panelHost,
  graphs,
  memory,
  tabs,
  tabId,
  location,
  actions,
  activity,
  connections,
  entries,
  selection,
  readIn,
  deletes,
  plugins,
  connectionSettings,
}: ListDataProps<TRow>) {
  // What the person chose in the connection the page is read in (SC1): the same list until that choice changes, which is the one change of it that draws this page again.
  const chosen = useScope(selection, entry.id, readIn, entry.contribution.scopes);
  // A list page's route has no parameters of its own (`RouteV1.params`): what an address adds to one is not an identity the page reads, so its hook is told none.
  const host = { entry, route, tabs, tabId, connections: connections?.store };
  // The host's own list says what Delete is called and looks like; with no entry in it the page offers none.
  const deleteEntry = useHostDeleteEntry(actions);
  // The host's generic list declares no plural: what it counts as `× <name>` is said as the host says it.
  const many = pageId === SCHEMA_LIST_PAGE ? undefined : page.definition.nouns.other;
  const { bind, ask } = usePageResourceDelete(
    deletes,
    plugins,
    host,
    readIn,
    deleteEntry !== undefined,
    many,
  );
  const graph = graphs.page(entry.id);
  const context = useMemo<ContextV1>(
    () => ({
      plugin: entry.id,
      graph,
      findings: graphs.findings(entry.id),
      route: { page: pageId, connection: readIn, params: NO_PARAMS },
      panel: panelHost,
      ...(connectionSettings === undefined ? {} : { settings: { connection: connectionSettings } }),
      ...(chosen === undefined ? {} : { scope: chosen }),
      ...(ask === undefined ? {} : { deleteResources: ask }),
    }),
    [entry.id, graph, graphs, pageId, readIn, panelHost, connectionSettings, chosen, ask],
  );
  const view = page.usePage(context);
  const { frame } = view;
  const standing = useListStanding(entry.id, readIn, typeOf(page), chosen);
  const source = view.source;
  // Where the person's choices of columns for this list are kept: its owner's store, under the scope of the type it lists (else the page's own id). The window's store was started with the window (`PluginHostScreen`), so it is reading, or has read, by now.
  const layouts = useContext(ColumnLayoutsContext);
  const columnLayout = useMemo<ColumnLayoutBinding | undefined>(
    () =>
      layouts === undefined
        ? undefined
        : { store: layouts.of(entry.id), scope: layoutScope(page.resourceType, pageId) },
    [layouts, entry.id, page.resourceType, pageId],
  );
  // A list opens with the columns the person chose, or, if the host is slow to say what they are, with the declared ones after a moment (`FIRST_READ_MS`): until then the page before it stays, as it does for a plugin that loads.
  const choosing = useColumnLayoutWait(columnLayout);
  // Which rows of the list are on screen: what is read of those alone, for menus and columns, asks here.
  const [drawn] = useState(() => createDrawnRows(page.definition.getRowKey));
  useLayoutEffect(() => {
    drawn.list(source.rows, view.record);
  }, [drawn, source.rows, view.record]);
  // The columns that count what each row is linked to, where the window reads the graph and the page vouches for its rows.
  const linked = useLinkedColumns(graphs.window, entry.id, readIn, view.record, source.rows, drawn);
  // What the checks found on each row, which a person ticks as one narrow lane.
  const marked = useRowMarks({
    pluginID: entry.id,
    readIn,
    resourceType: page.resourceType,
    recordOf: view.record,
    columnLayout,
    drawn,
    linked,
  });
  // The columns that other plugins add to lists of this type, after the linked ones.
  const contributed = useContributedColumns({
    window: graphs.window,
    entries,
    pluginID: entry.id,
    readIn,
    resourceType: page.resourceType,
    recordOf: view.record,
    rows: source.rows,
    columnLayout,
    memory,
    linked: marked,
    drawn,
  });
  const waiting = choosing || contributed.waiting;
  // The tab shows this page in place of the one before it when it draws more than its skeleton (`useReportSettled`), and not before.
  useReportSettled(!waiting && listSettled(source, page.kind === 'filter-list'));
  // Keyed by the plugin's generation, so a plugin that reloads never reads what the old one offered.
  const listKey = useMemo(
    () =>
      readIn === undefined
        ? undefined
        : JSON.stringify([
            entry.id,
            entry.generation ?? '',
            readIn,
            pageId,
            page.resourceType ?? '',
            chosen ?? null,
          ]),
    [entry.id, entry.generation, readIn, pageId, page.resourceType, chosen],
  );
  const { refresh, refreshing, state } = source;
  // What the page vouches for a row with (`record`) is all the host needs of it: its action target, its selection identity and, when the page opts in (`delete`), its Delete target are derived from it.
  const { record: recordOf, typeTarget, delete: deletable } = view;
  // An accepted write can retire a displayed row's record before the next read of the source: for that moment a row object keeps the identity its record last proved, so that a batch that succeeded still finds the rows it was started on. A replacement object has no proof.
  const [proven] = useState(() => new WeakMap<WeakKey, unknown>());
  // The address of the object a row stands for: a row object stands for one.
  const [named] = useState(() => new WeakMap<WeakKey, string>());
  // The record each row was last read with, for the identity it is selected by: what the page context names a selected row from, so that selecting reads each row's record once (`pageSelection.ts`).
  const [records] = useState(createRowRecords);
  const noting = useMemo(() => records.noting(recordOf), [recordOf, records]);
  const ready = state.kind === 'ready' && !refreshing;
  const { getRowKey } = page.definition;
  const { one: rowKind } = page.definition.nouns;
  const rowDeleteTarget = useMemo(
    () => listDeleteTarget(recordOf, deletable, rowKind, readIn),
    [recordOf, deletable, rowKind, readIn],
  );
  const actionPage = useListActionPage({
    actions,
    entry,
    tabId,
    location,
    connection: readIn,
    selection,
    chosen,
    view,
    getRowKey,
  });
  // What is selected in the list goes to the window's page context, as the rows an action from this page would target (`pageSelection.ts`).
  const readFrom = useMemo(() => readInOf(readIn, chosen), [readIn, chosen]);
  const published = useSelectionPublisher({
    referenceOf: actionPage.referenceOf,
    records,
    recordOf,
    delivery: view,
    scope: readFrom,
  });
  const bindDelete = useCallback(
    (
      rows: readonly TRow[] | undefined,
      scope: unknown,
      verifyFilter: (() => boolean) | undefined,
    ) => {
      bind({
        scope,
        verifySelection:
          rows === undefined
            ? undefined
            : (confirmed, rowKeys) =>
                verifyFilter?.() !== false &&
                matchesDeleteSelection(rows, getRowKey, rowDeleteTarget, confirmed, rowKeys),
        refresh,
      });
    },
    [bind, getRowKey, rowDeleteTarget, refresh],
  );
  const clearDelete = useCallback(() => {
    bind(null);
  }, [bind]);
  const commands = useListSelectionCommands(view.selectionActions, host, plugins, readIn, chosen);
  const bulk = useBulkActions({
    host,
    plugins,
    readIn,
    scope: chosen,
    typeTarget,
    recordOf,
    activity,
  });
  const sending = useSyncExternalStore(deletes.subscribeReceipts, () => deletes.running(entry));
  const deletion = useMemo(
    () =>
      deleteEntry === undefined ||
      rowDeleteTarget === undefined ||
      ask === undefined ||
      readIn === undefined
        ? undefined
        : listDeleteActions({
            entry: deleteEntry,
            deletes,
            owner: entry,
            connection: readIn,
            ask,
            targetOf: rowDeleteTarget,
            ready,
            running: sending,
          }),
    [deleteEntry, deletes, entry, readIn, ask, rowDeleteTarget, ready, sending],
  );
  const reserved = useMemo(
    () =>
      new Set(
        [...(commands ?? []), ...(bulk ?? []), ...(deletion ? [deletion.action] : [])].map(
          ({ label }) => label,
        ),
      ),
    [commands, bulk, deletion],
  );
  // And the actions other plugins offer to these rows that take several of them.
  const lent = useLentSelectionActions({
    host,
    plugins,
    definition: page.definition,
    readIn,
    typeTarget,
    recordOf,
    rows: source.rows,
    reserved,
    activity,
  });
  // The rows of a selection are given once: they are listed here where more than the page context takes them.
  const lentOffered = lent.actions !== undefined;
  const { chosen: lentChosen } = lent;
  const onSelected = useCallback(
    (selected: SelectedRows<TRow>) => {
      if (!lentOffered || !selected.ready) {
        published(selected);
        return;
      }

      const rows = selected.count <= MAX_LENT_TARGETS ? Array.from(selected.rows) : [];
      published(selected.count <= MAX_LENT_TARGETS ? { ...selected, rows } : selected);
      lentChosen(rows);
    },
    [published, lentOffered, lentChosen],
  );
  const selectable =
    commands !== undefined || bulk !== undefined || deletion !== undefined || lentOffered;
  const selectionScope = useMemo(
    () => (selectable ? { readIn, chosen } : undefined),
    [selectable, readIn, chosen],
  );
  const selectionOptions = useMemo<ListPageProps<TRow>['selection']>(() => {
    if (!selectable) {
      return undefined;
    }

    // In the order a row's menu has them: the page's own, the plugins', and what destroys the rows last.
    const actions = [
      ...(commands ?? []),
      ...(bulk ?? []),
      ...(lent.actions ?? []),
      ...(deletion ? [deletion.action] : []),
    ];

    const getRowIdentity = (row: TRow) => {
      let reference: ResourceReference | undefined;
      const witness = listRowWitness(
        row,
        noting &&
          ((read) => {
            const host = noting(read);
            reference = host?.record.reference;
            return host;
          }),
      );
      if (typeof row !== 'object' || row === null) {
        return witness;
      }

      const address = reference === undefined ? undefined : addressKey(reference.address);
      if (address !== undefined) {
        named.set(row, address);
      }

      // A record that is present decides; without one the row stands for what it last proved, else for itself.
      if (witness !== row) {
        proven.set(row, witness);
      }

      return proven.get(row) ?? row;
    };

    return {
      actions,
      scope: selectionScope,
      owner: readIn,
      // A row's key is of the reading it came in; its record's address names the object in every reading.
      getSelectionKey: (row) => {
        if (typeof row !== 'object' || row === null) {
          return getRowKey(row);
        }

        if (!named.has(row)) {
          getRowIdentity(row);
        }

        return named.get(row) ?? getRowKey(row);
      },
      getRowIdentity,
      capture: deletion?.capture,
      rowItems: deletion?.rowItems,
      rowItemsRevision: deletion?.rowItemsRevision,
      rowButtons: deletion?.rowButtons,
      subscribe:
        lent.actions === undefined
          ? deletion?.subscribe
          : both(deletion?.subscribe, lent.subscribe),
    };
  }, [
    commands,
    bulk,
    deletion,
    lent,
    selectable,
    noting,
    selectionScope,
    readIn,
    getRowKey,
    proven,
    named,
  ]);
  // What the page offered the last time it was ready is what its toolbar and table keep a place for while the rows load or are read again: nothing is predicted from what the host could offer any page.
  // Only rows that the source vouches for say what the page offers: a page that offers nothing on a first part of its rows, or on a stale reply, has not stopped offering it.
  const vouched = ready && isVouched(source);
  const selectionHint = useMemo(
    () => (vouched ? undefined : recallOffered(listKey)),
    [vouched, listKey],
  );
  useLayoutEffect(() => {
    if (listKey !== undefined && vouched) {
      rememberOffered(
        listKey,
        selectionOptions?.actions.map(({ id, label, icon, tone }) => ({ id, label, icon, tone })) ??
          [],
      );
    }
  }, [listKey, vouched, selectionOptions]);
  // The list a person's filter is of: the plugin's page in this connection (`ui-next/page/ListPage.tsx`).
  const listConnection = 'params' in route ? route.params.connection : undefined;
  const ownerKey = useMemo(
    () =>
      page.kind === 'filter-list' ? JSON.stringify([entry.id, pageId, listConnection]) : undefined,
    [entry.id, pageId, page.kind, listConnection],
  );
  const withMenus: NonNullable<ListPageProps<TRow>['withMenus']> = (
    rows,
    draw,
    scope,
    visibleRows,
    verifyFilter,
    held,
  ) => (
    <>
      {actionPage.bind === undefined ? null : (
        <ListActionPublication
          bind={actionPage.bind}
          clear={actionPage.clear}
          rows={visibleRows}
          scope={scope}
          verifyFilter={verifyFilter}
        />
      )}
      {deletion === undefined ||
      rows === undefined ||
      (scope === undefined && state.kind !== 'ready') ? null : (
        <ListDeleteBinding
          rows={visibleRows}
          chosen={chosen}
          scope={scope}
          bind={bindDelete}
          clear={clearDelete}
          verifyFilter={verifyFilter}
        />
      )}
      <ListWithMenus
        definition={page.definition}
        rows={rows}
        held={held}
        visibleRows={visibleRows}
        readIn={readIn}
        menuScope={scope}
        host={host}
        entries={entries}
        view={view}
        drawn={drawn}
        plugins={plugins}
        context={context}
        verifyFilter={verifyFilter}
      >
        {(menus) => (
          <ListActionHeader
            own={menus.commands}
            target={actionPage.header?.target}
            capture={actionPage.header?.capture ?? ABSENT.getSnapshot}
          >
            {(commands) => draw({ ...menus, commands, menuRevision: actionPage.header?.revision })}
          </ListActionHeader>
        )}
      </ListWithMenus>
      {view.layer === undefined ? null : (
        <PageLayer name="list layer" layer={view.layer} data-list-layer="" />
      )}
    </>
  );
  // Before the first paint, so the scope lane and the tab's words are there with the page; a frame equal to the one held changes nothing. What the page is about is read off the `typeTarget` of its view, and stays what it was while the view gives none:
  // a page that is read again has not become another one.
  const lastAbout = useRef<PageAbout | undefined>(undefined);
  // `generation`: a page that stays mounted while its tab is elsewhere cannot publish, and publishes again when the tab is back at its route.
  const generation = useRouteGeneration(frames, route);
  useLayoutEffect(() => {
    lastAbout.current = listAbout(typeTarget) ?? lastAbout.current;
    frames.publish(
      routeKey(route),
      lastAbout.current === undefined ? frame : { ...frame, about: lastAbout.current },
    );
  }, [frames, route, frame, typeTarget, generation]);

  if (waiting) {
    return (
      <>
        <SelectionCleared />
        <StatePage title={page.definition.title} state={{ kind: 'loading' }} />
      </>
    );
  }

  if (page.kind === 'filter-list') {
    if (!isFilterListSource(source)) {
      return (
        <>
          <SelectionCleared />
          <ListStatusPage
            definition={page.definition}
            state={{
              kind: 'error',
              message: 'This plugin did not supply a valid filtering source.',
            }}
          />
        </>
      );
    }

    return (
      <StandingContext.Provider value={standing}>
        <ListPage
          kind="filter-list"
          definition={page.definition}
          source={source}
          memory={memory}
          ownerKey={ownerKey}
          selectionHint={selectionHint}
          asked={
            'params' in route && typeof route.params.filter === 'string'
              ? route.params.filter
              : undefined
          }
          selection={selectionOptions}
          withMenus={withMenus}
          onRowFocus={actionPage.onRowFocus}
          onSelected={onSelected}
          linked={contributed.columns}
          columnLayout={columnLayout}
          summary={view.summary}
          onDrawnRows={drawn.report}
        />
      </StandingContext.Provider>
    );
  }

  return (
    <StandingContext.Provider value={standing}>
      <ListPage
        definition={page.definition}
        source={source}
        memory={memory}
        selectionHint={selectionHint}
        selection={selectionOptions}
        withMenus={withMenus}
        onRowFocus={actionPage.onRowFocus}
        onSelected={onSelected}
        linked={contributed.columns}
        columnLayout={columnLayout}
        summary={view.summary}
        onDrawnRows={drawn.report}
      />
    </StandingContext.Provider>
  );
}

/** A readable scope gets its own evidence identity, even if it returns after being withdrawn. */
function ListDeleteBinding<TRow>({
  rows,
  chosen,
  scope,
  bind,
  clear,
  verifyFilter,
}: {
  readonly rows: readonly TRow[] | undefined;
  readonly chosen: readonly ScopeSelectionV1[] | undefined;
  readonly scope: string | undefined;
  readonly bind: (
    rows: readonly TRow[] | undefined,
    scope: unknown,
    verifyFilter: (() => boolean) | undefined,
  ) => void;
  readonly clear: () => void;
  readonly verifyFilter: (() => boolean) | undefined;
}) {
  // The delete coordinator compares this identity at approval and before refreshing.
  const identity = useMemo(
    () => (scope === undefined ? chosen : { scope, chosen }),
    [scope, chosen],
  );
  // Disable approval during refresh without discarding a still-readable scope.
  useLayoutEffect(() => clear, [clear]);
  useLayoutEffect(() => {
    bind(rows, identity, verifyFilter);
  }, [bind, rows, identity, verifyFilter]);
  return null;
}

/** A hook answer is not part of static admission. Missing evidence must not fall back to the list without filters. */
function isFilterListSource<TRow>(source: ListSource<TRow>): source is ListFilterSource<TRow> {
  const filtering = ownData(source, 'filtering');
  const contextKey = ownData(filtering, 'contextKey');
  const access = ownData(filtering, 'access');
  const received = ownData(filtering, 'received');
  const enumeration = ownData(filtering, 'enumeration');
  return (
    typeof contextKey === 'string' &&
    contextKey !== '' &&
    (access === 'readable' ||
      access === 'stale' ||
      access === 'denied' ||
      access === 'unavailable') &&
    (received === 'none' || received === 'page' || received === 'snapshot') &&
    (enumeration === 'unknown' || enumeration === 'partial' || enumeration === 'exhausted')
  );
}

type OwnerPageProps = {
  readonly entry: PluginEntry & { readonly phase: 'ready' };
  readonly route: Route;
  readonly page: string;
  readonly frames: PageFrames;
  readonly names: ConnectionNames;
  readonly memory: PageMemory;
  /** What the plugin asks of the bottom panel: `ctx.panel`. */
  readonly panelHost: PanelHostV1;
  /** The window's `ctx.graph` handles and its own readers of the graph (`graphHost.ts`). */
  readonly graphs: Graphs;
  readonly connectionSettings?: ConnectionSettingsV1 | undefined;
  /** The tab model and the tab this page is drawn for, and what the window knows of its connections: the owner's outlets are placed in the tab on screen, in a connection that is connected. */
  readonly tabs: TabsStore;
  readonly tabId: TabId;
  readonly location: PageTab['location'];
  readonly connections: HostConnections | undefined;
  /** The installed plugins, by which a contributor is named. */
  readonly entries: readonly PluginEntry[];
  /** What the person chose in each connection (SC1): the page's hook is told what was chosen in the connection it is read in, and is drawn again when that changes. Absent: the window keeps no choice. */
  readonly selection: ScopeSelectionStore | undefined;
  /** The connection the page is read in (`resolveConnection`). What is chosen is read for it. */
  readonly readIn: string | undefined;
};

/** The name a page says its connection by in its heading and path: the host's list first (LH3b), else `connectionNameOf`. It is drawn again when the list renames the connection, also while the page is kept alive and hidden. */
function useConnectionName(
  lane: unknown,
  names: ConnectionNames,
  plugin: string,
  connection: string | undefined,
): string | undefined {
  const subscribe = useCallback((onChange: () => void) => names.onListed(onChange), [names]);
  const listed = useSyncExternalStore(subscribe, () =>
    connection === undefined ? undefined : names.listed(plugin, connection),
  );
  return listed ?? connectionNameOf(lane, names, plugin, connection);
}

/** Owner loss discards its drafts, including the ones in hidden Activity slots. A move of the owner on the rail gives the store another entry for the same load, and is not a loss. A plugin in development is told of: no one was asked. */
function watchDraftOwners(plugins: PluginSource, tabs: TabsStore): () => void {
  let entries = plugins.getSnapshot();
  return plugins.subscribe(() => {
    const before = entries;
    const next = plugins.getSnapshot();
    entries = next;
    for (const id of tabs.getSnapshot().order) {
      const tab = tabs.getSnapshot().tabs[id];
      // What a form holds goes with its view (`watchForms`).
      if (!tab?.flags.reported) {
        continue;
      }

      const owner = before.find((entry) => entry.id === tab.location.route.plugin);
      if (
        owner?.phase === 'ready' &&
        !sameLoad(
          next.find((entry) => entry.id === owner.id),
          owner,
        )
      ) {
        tabs.setUnsaved(id, false);
        // The schema editor's draft is the host's, and stays.
        if (!takeAgreed(id) && owner.dev === true && !outlivesPlugin(id)) {
          draftLost(owner.id);
        }
      }
    }
  });
}

/**
 * A plugin's form in a tab's page that holds typed text marks the tab, as a page that says it is unsaved does: closing, leaving and moving it ask, and the cap keeps its page. Text that the window keeps for the tab marks it too and asks only at its end, and
 * goes with the tab.
 */
function watchForms(tabs: TabsStore): () => void {
  let due = false;
  const mark = () => {
    due = false;
    const holding = tabsWithForms();
    const keeping = tabsKeeping();
    for (const id of tabs.getSnapshot().order) {
      tabs.setHolding(id, holding.has(id));
      tabs.setKeeping(id, keeping.has(id));
    }
  };

  mark();
  let order = tabs.getSnapshot().order;
  const stopTabs = tabs.subscribe(() => {
    const before = order;
    order = tabs.getSnapshot().order;
    if (before !== order && before.some((id) => !order.includes(id))) {
      forgetTabs(order);
    }
  });
  // A draft is held while React commits, where no store is written.
  const stopDrafts = watchDrafts(() => {
    if (!due) {
      due = true;
      queueMicrotask(mark);
    }
  });
  return () => {
    stopTabs();
    stopDrafts();
  };
}

function useDraftFlag(
  tabs: TabsStore,
  tabId: TabId,
  location: PageTab['location'],
  unsaved: boolean | undefined,
): void {
  useLayoutEffect(() => {
    if (typeof unsaved === 'boolean' && tabs.getSnapshot().tabs[tabId]?.location === location) {
      tabs.setUnsaved(tabId, unsaved);
    }
    // No cleanup: Activity hides effects but keeps the draft. Departure, owner retirement and error fallbacks clear lost drafts.
  }, [tabs, tabId, location, unsaved]);
  // A save that ends behind another tab takes the mark off there: only an insertion effect runs then, and it may write no store.
  useDrawnAfterAnswer(tabId);
  useInsertionEffect(() => {
    if (unsaved !== false) {
      return undefined;
    }

    let live = true;
    queueMicrotask(() => {
      if (live && tabs.getSnapshot().tabs[tabId]?.location === location) {
        tabs.setUnsaved(tabId, false);
      }
    });
    return () => {
      live = false;
    };
  }, [tabs, tabId, location, unsaved]);
}

/**
 * The detail page's own component, as the list's: its data hook runs here with the route's parameters, and the scope lane's faces it answers are published for the frame to read. The tab's
 * title, glyph and path are not the hook's: the tab model gets them from the route and the definition (`describeDetail`), even before this component mounts.
 */
function DetailContribution({
  entry,
  route,
  page: pageId,
  frames,
  names,
  tabs,
  tabId,
  location,
  actions,
  connections,
  entries,
  panelHost,
  graphs,
  connectionSettings,
  memory,
  selection,
  readIn,
  deletes,
  plugins,
  findings,
}: OwnerPageProps &
  Pick<ListProps, 'actions' | 'deletes' | 'plugins'> &
  Pick<HostPageProps, 'findings'>) {
  const page = entry.contribution.pages[pageId];
  if (page?.kind !== 'detail') {
    throw new Error(`The plugin has no detail page "${pageId}"`);
  }

  const chosen = useScope(selection, entry.id, readIn, entry.contribution.scopes);
  const params = useMemo(() => textParamsOf(route), [route]);
  const host = { entry, route, tabs, tabId, connections: connections?.store };
  const deleteEntry = useHostDeleteEntry(actions);
  const { bind, ask } = usePageResourceDelete(
    deletes,
    plugins,
    host,
    readIn,
    deleteEntry !== undefined,
  );
  const graph = graphs.page(entry.id);
  const show = useGraphShow(graphs.window, entry.id, readIn);
  // The page's Refresh, told to the Relationships section (the host's own, below) so that it reads again with the object.
  const [refreshes] = useState(createRefreshes);
  const context = useMemo<ContextV1>(
    () => ({
      plugin: entry.id,
      graph,
      findings: graphs.findings(entry.id),
      route: { page: pageId, connection: readIn, params },
      panel: panelHost,
      ...(connectionSettings === undefined ? {} : { settings: { connection: connectionSettings } }),
      ...(chosen === undefined ? {} : { scope: chosen }),
      ...(ask === undefined ? {} : { deleteResources: ask }),
    }),
    [entry.id, graph, graphs, pageId, readIn, params, panelHost, connectionSettings, chosen, ask],
  );
  const evidence = page.usePage(context);
  const { scope, source, resourceReference, unsaved } = evidence;
  useDraftFlag(tabs, tabId, location, unsaved);
  const { state, view } = source;
  useReportSettled(detailSettled(source));
  const {
    guardedCommands,
    menuRevision,
    onMenuNotice,
    source: shown,
    gone,
    requested,
    operationFallback,
  } = useDetailCommands(
    { actions, entry, tabId, location, connection: readIn, selection, chosen, deletes, bind },
    evidence,
  );
  const { definition } = page;
  // What the person arranged for this kind of page (the order and hiding of its tabs and sections) is filed under the type the page shows, else under the page: the same scope as the list of the type.
  const windowLayouts = useContext(ColumnLayoutsContext);
  const layout = useMemo<DetailLayoutBinding | undefined>(
    () =>
      windowLayouts === undefined
        ? undefined
        : {
            store: windowLayouts.detailsOf(entry.id),
            scope: layoutScope(definition.tile.type, pageId),
          },
    [windowLayouts, entry.id, definition.tile.type, pageId],
  );
  const relationshipsSource = graphs.window?.relationships;
  const linked = linkedPageOf(
    entry.id,
    readIn,
    resourceReference,
    relationshipsSource,
    names,
    tabId,
  );
  const outlets = useOwnerOutlets(
    { ...host, source, layout },
    entries,
    headingOf(definition, route.params),
    graphs.page,
    linked,
    { record: evidence.record, relationships: relationshipsSource, names },
  );
  const displayed = {
    ...shown,
    refresh: async () => {
      refreshes.ask();
      await source.refresh();
    },
  };
  // The host's own Relationships section, for the object the page displays: every detail page has it, whether or not its plugin contributes to the strip, where the window has a hub to read. It reads the connection the page is read in.
  const relationships =
    relationshipsSource === undefined ||
    readIn === undefined ||
    resourceReference === undefined ? undefined : (
      <RelationshipsSlot
        source={relationshipsSource}
        request={{ plugin: entry.id, connection: readIn, reference: resourceReference }}
        refreshes={refreshes}
        show={state.kind === 'ready' && view !== undefined ? show : undefined}
      />
    );
  // The host's own Findings section of the same object: what its checks found, or why they do not cover it.
  const found =
    readIn === undefined || resourceReference === undefined ? undefined : (
      <FindingsSlot
        {...findings}
        subject={{ plugin: entry.id, connection: readIn, address: resourceReference.address }}
      />
    );
  const list = definition.list;
  const listKind = list === undefined ? undefined : entry.contribution.pages[list.page]?.kind;
  const returnToList =
    gone && list !== undefined && (listKind === 'list' || listKind === 'filter-list')
      ? {
          label: `Return to ${list.label}`,
          onSelect: () => {
            const now = tabs.getSnapshot();
            if (now.active === tabId && now.tabs[tabId]?.location.route === route) {
              tabs.open(
                {
                  route: {
                    plugin: entry.id,
                    contribution: list.page,
                    params: readIn === undefined ? {} : { connection: readIn },
                  },
                },
                { how: 'smart', source: 'link' },
              );
            }
          },
        }
      : undefined;
  const listPage =
    list !== undefined && (listKind === 'list' || listKind === 'filter-list')
      ? list.page
      : undefined;
  const listRoute = useMemo(
    (): Route | undefined =>
      listPage === undefined
        ? undefined
        : {
            plugin: entry.id,
            contribution: listPage,
            params: readIn === undefined ? {} : { connection: readIn },
          },
    [entry.id, listPage, readIn],
  );
  useReturnOnceDeleted(requested, gone, { tabs, tabId, route, list: listRoute });
  const pluginName = entry.contribution.plugin.name;
  // Published frames carry labels. The footer reads the tab's description instead, which retains the list crumb's actual route.
  const name = useConnectionName(scope, names, entry.id, readIn);
  const face = useMemo(
    () => describeDetail(pluginName, route, definition, name),
    [pluginName, route, definition, name],
  );
  // The key of the object's visual, from the first time the page shows the object: the tab keeps it through a refresh or a failed read, as the page keeps the object.
  const visual = state.kind === 'ready' ? view?.visual : undefined;
  const lastVisual = useRef(visual);

  // Before the first paint, so the scope lane is there with the page; a frame equal to the one held changes nothing. What the page is about is read off the record its view displays, once it displays one, and stays what it was while it displays none.
  // What the page is about belongs to the connection it was read in: when that changes, what was read in the other is not what the page is about (the frame of a route that names no connection stays through such a change).
  const lastAbout = useRef<PageAbout | undefined>(undefined);
  const aboutRead = useRef(readIn);
  const { record: displayedRecord } = evidence;
  const generation = useRouteGeneration(frames, route);
  useLayoutEffect(() => {
    const shownVisual = visual ?? lastVisual.current;
    lastVisual.current = shownVisual;
    if (aboutRead.current !== readIn) {
      aboutRead.current = readIn;
      lastAbout.current = undefined;
    }

    lastAbout.current = detailAbout(displayedRecord) ?? lastAbout.current;
    frames.publish(routeKey(route), {
      tab: {
        title: face.title,
        icon: definition.tile.icon,
        ...(shownVisual === undefined ? {} : { visual: shownVisual }),
      },
      path: (face.path ?? []).map((crumb) => (typeof crumb === 'string' ? crumb : crumb.label)),
      scope,
      ...(lastAbout.current === undefined
        ? {}
        : {
            about: {
              ...lastAbout.current,
              ...(readIn === undefined ? {} : { connection: readIn }),
            },
          }),
    });
  }, [
    frames,
    route,
    face,
    definition.tile.icon,
    visual,
    scope,
    displayedRecord,
    generation,
    readIn,
  ]);

  return (
    <>
      {outlets.follower}
      <DetailPage
        definition={definition}
        params={route.params}
        source={displayed}
        notFoundAction={returnToList}
        operationFallback={operationFallback}
        memory={memory}
        guardedCommands={guardedCommands}
        menuRevision={menuRevision}
        onMenuNotice={onMenuNotice}
        renderStrip={outlets.renderStrip}
        extendMenu={outlets.extendMenu}
        hostSections={found}
        relationships={relationships}
        layout={layout}
        gap={sourceGapOf(entry.id, readIn, connections, tabs, tabId)}
      />
    </>
  );
}

/**
 * The overview page's own component (HM3), as the detail's: its data hook runs here, for the route's connection and with no parameters (the page is the page of a scope, and a route to it names no object), and the faces of the scope lane it answers are published for the
 * frame to read. It draws the detail page unchanged, from a definition made from the overview's (`overviewAsDetail`) and the connection's NAME as the one parameter that definition names its subject by, so the heading is the connection's name (the one the host's list gives it,
 * else the one this page's lane says, else the one the window has learned; the key is never drawn) and the page's title while the route names none. The tab model gets its title, glyph and path from the route and the definition (`describeOverview`).
 */
function OverviewContribution({
  entry,
  route,
  page: pageId,
  frames,
  names,
  tabs,
  tabId,
  location,
  connections,
  connectionsHost,
  entries,
  panelHost,
  graphs,
  memory,
  selection,
  readIn,
}: OwnerPageProps & { readonly connectionsHost: ConnectionsHostV1 }) {
  const page = entry.contribution.pages[pageId];
  if (page?.kind !== 'overview') {
    throw new Error(`The plugin has no overview page "${pageId}"`);
  }

  const chosen = useScope(selection, entry.id, readIn, entry.contribution.scopes);
  const graph = graphs.page(entry.id);
  // The page of a scope has no parameters of its own (`RouteV1.params`): what an address adds to a route to it is not an identity the page reads, so its hook is told none.
  const context = useMemo<OverviewContextV1>(
    () => ({
      plugin: entry.id,
      graph,
      findings: graphs.findings(entry.id),
      route: { page: pageId, connection: readIn, params: NO_PARAMS },
      panel: panelHost,
      connections: connectionsHost,
      ...(chosen === undefined ? {} : { scope: chosen }),
    }),
    [entry.id, graph, graphs, pageId, readIn, panelHost, connectionsHost, chosen],
  );
  const { scope, source, unsaved } = page.usePage(context);
  useReportSettled(detailSettled(source));
  useDraftFlag(tabs, tabId, location, unsaved);
  const guardedCommands = useGuardedHeader(source.view?.commands, entry.id);
  const { definition } = page;
  const detail = useMemo(() => overviewAsDetail(definition), [definition]);
  const windowLayouts = useContext(ColumnLayoutsContext);
  const layout = useMemo<DetailLayoutBinding | undefined>(
    () =>
      windowLayouts === undefined
        ? undefined
        : {
            store: windowLayouts.detailsOf(entry.id),
            scope: layoutScope(detail.tile.type, pageId),
          },
    [windowLayouts, entry.id, detail.tile.type, pageId],
  );
  const pluginName = entry.contribution.plugin.name;
  // The name the header's heading and the path say the connection by: the host's own for it (`useConnectionName`), else the one this page's lane says, else the one the window has learned for the connection, else none.
  const name = useConnectionName(scope, names, entry.id, readIn);
  const params = useMemo(() => ({ [OVERVIEW_SUBJECT]: name ?? '' }), [name]);
  const outlets = useOwnerOutlets(
    { entry, route, tabs, tabId, source, layout, connections: connections?.store },
    entries,
    headingOf(detail, params),
    graphs.page,
  );
  const icon = iconOfOverview(entry.contribution, pageId, definition);
  const face = useMemo(
    () => describeOverview(pluginName, route, definition, name, icon),
    [pluginName, route, definition, name, icon],
  );
  const path = useMemo(
    () => (face.path ?? []).map((crumb) => (typeof crumb === 'string' ? crumb : crumb.label)),
    [face],
  );
  // Before the first paint, so the scope lane is there with the page; a frame equal to the one held changes nothing.
  const generation = useRouteGeneration(frames, route);
  useLayoutEffect(() => {
    frames.publish(routeKey(route), { tab: { title: face.title, icon }, path, scope });
  }, [frames, route, face, icon, path, scope, generation]);

  return (
    <>
      {outlets.follower}
      <DetailPage
        lone
        definition={detail}
        params={params}
        source={source}
        memory={memory}
        guardedCommands={guardedCommands}
        renderStrip={outlets.renderStrip}
        extendMenu={outlets.extendMenu}
        layout={layout}
      />
    </>
  );
}

type ConnectionFaceProps = {
  readonly pluginId: string;
  readonly pluginName: string;
  readonly route: Route;
  readonly page: CustomPageV1;
  readonly frames: PageFrames;
  readonly names: ConnectionNames;
  readonly readIn: string | undefined;
  readonly connections: ConnectionsHostV1;
  /** The dimensions the plugin declared (SC1): the page names the one it follows. */
  readonly dimensions: readonly ScopeDimensionV1[] | undefined;
};

/**
 * The face and the scope lane of a custom page that is read in a connection (KL2), published as a list page's frame is: the connection's NAME, from the window's own list of connections (else the one this window has learned for it), as the face that says the connection, which the host makes
 * the control of the picker every lane has, and after it the control of the dimension the page follows. It draws nothing, and it is mounted for a page of a connection alone: a page that is read in no connection publishes none, so no lane claims a connection for it.
 */
function ConnectionFace({
  pluginId,
  pluginName,
  route,
  page,
  frames,
  names,
  readIn,
  connections,
  dimensions,
}: ConnectionFaceProps) {
  const listed = useSyncExternalStore(connections.subscribe, connections.getSnapshot);
  const name =
    readIn === undefined
      ? undefined
      : (names.listed(pluginId, readIn) ??
        listed.connections.find((candidate) => candidate.key === readIn)?.name ??
        names.get(pluginId, readIn));
  const face = useMemo(
    () => describeCustom(pluginName, route, page, name),
    [pluginName, route, page, name],
  );
  const path = useMemo(
    () => (face.path ?? []).map((crumb) => (typeof crumb === 'string' ? crumb : crumb.label)),
    [face],
  );
  const followed = dimensions?.find(({ dimension }) => page.dimensions?.includes(dimension));
  // Before the first paint, so the scope lane is there with the page; a frame equal to the one held changes nothing.
  const generation = useRouteGeneration(frames, route);
  useLayoutEffect(() => {
    const scope: ShellScopeFace[] = [];
    if (name !== undefined) {
      scope.push({ label: 'Connection', icon: 'server', text: name, role: 'connection' });
    }

    if (followed !== undefined) {
      scope.push({
        label: followed.label,
        icon: followed.icon,
        text: followed.words.all,
        dimension: followed.dimension,
      });
    }

    // The visual of the page's header is its header's to say (`RouteTile`).
    frames.publish(routeKey(route), {
      tab: { title: face.title, icon: page.icon },
      drawn: frames.get(routeKey(route))?.drawn,
      qualifier: frames.get(routeKey(route))?.qualifier,
      path,
      scope: scope.length === 0 ? undefined : scope,
    });
  }, [frames, route, face.title, page.icon, path, name, followed, generation]);

  return null;
}

/** What a custom page is given of its owner's store of column choices (`CustomPageContextV1.columns`): what the store reads and writes, and none of what starts, stops or writes it out, which are the window's. */
function columnsOf({
  subscribe,
  snapshot,
  waiting,
  unreadable,
  writer,
}: ColumnLayoutStore): ColumnLayoutsHostV1 {
  return { subscribe, snapshot, waiting, unreadable, writer };
}

type CustomProps = {
  readonly entry: PluginEntry & { readonly phase: 'ready' };
  readonly route: Route;
  readonly page: string;
  readonly frames: PageFrames;
  readonly names: ConnectionNames;
  /** The tab model and the tab this page is drawn for: `context.setParams` changes the route of that tab. */
  readonly tabs: TabsStore;
  readonly tabId: TabId;
  /** What the plugin asks of the bottom panel: `ctx.panel`. */
  readonly panelHost: PanelHostV1;
  /** The window's `ctx.graph` handles and its own readers of the graph (`graphHost.ts`). */
  readonly graphs: Graphs;
  /** What the plugin asks of the window about its connections: `context.connections`. */
  readonly connections: ConnectionsHostV1;
  readonly connectionSettings: ConnectionSettingsV1;
  /** What the window knows of its connections and the installed plugins: the menus the page registers are placed in the tab on screen, in the connection it is read in. */
  readonly hostConnections: HostConnections | undefined;
  readonly entries: readonly PluginEntry[];
  /** The window's Settings: `context.settings.open` asks it for the page of this page's plugin. */
  readonly settings: SettingsControl;
  /** The window's quick views (LH4c): `context.inspector.show` holds a record there for this tab, and the instance of the page takes it away when it goes. */
  readonly inspectors: Inspectors;
  /** What the person chose in each connection (SC1): a page read in a connection is told what was chosen in it, and is drawn again when that changes. Absent: the window keeps no choice. */
  readonly selection: ScopeSelectionStore | undefined;
  /** The connection the page is read in (`resolveConnection`), none for a page that is read in no connection. What is chosen is read for it. */
  readonly readIn: string | undefined;
};

/**
 * The custom page's own component (KL2): the plugin's Body runs here, in its tab's own subtree and the page's own boundary, and is told its context. The host draws nothing around it: no header, no heading, and for a page read in no connection no lane. The page is told its route's
 * parameters (KL5, `RouteV1.params`, as a detail page is: the route's, as text) and, for a page read in no connection, no connection, whatever its route carries. The place a tab is at is its page and its parameters, but the page is drawn again from scratch only when its page or its connection
 * changes (`pageKeyOf`, KL7): a change of the parameters alone, by `setParams`, a link, an entry of the sidebar, Back or Forward, gives the same Body a new context. `setParams` changes the parameters of the route of the tab this page is in, as a link to the same page would, and does it in place:
 * `replace` (the default) takes the tab's history entry, `push` adds one (`navigate` and `replace` of the tab model, which decide the rest: the unsaved-changes question, the singleton rule, the page memory). A call is held to the page instance that made it: this plugin, this page and this connection of this tab, from the commit that draws the instance to the commit that takes it away, so a callback a page left behind (the page of another connection, a page drawn again by a reload of the tab or a return to it, a plugin that came back) changes nothing, and neither does a call from a page that is not on screen (a hidden page's effects are released).
 * The same instance holds `openPage` and `settings.open` (LH1), which are made here and for this plugin alone: `openPage` opens a page of the plugin as a link to it does (`createLinkHandler`: the tab model decides where it lands, and its answer is not the page's to report), and a target that names a page the plugin does not have is ignored, with one line in the console; `settings.open` asks the window's Settings for the page of this plugin, which the host names.
 * The same instance holds `inspector.show` (LH4c): the record is admitted (`askedRecord`), held for this tab as the instance's own (`inspectors.ts`) and drawn by the window in the shell's right region (`QuickView`), and the cleanup of the instance below drops it. Its lifecycle is written once, at the head of `contract/v1.ts`.
 * The context also holds `columns` (TC6b): the owner's store of the columns a person chose (`page/columnLayout`), narrowed to what a page reads and writes (`columnsOf`), for the tables the page draws itself, as a list page's table is drawn from the same store (`ListData`).
 * The tab's face is the route's and the definition's (`describeCustom`), the same before this component has run.
 */
function CustomContribution({
  entry,
  route,
  page: pageId,
  frames,
  names,
  tabs,
  tabId,
  panelHost,
  graphs,
  connections,
  connectionSettings,
  hostConnections,
  entries,
  settings: settingsControl,
  inspectors,
  selection,
  readIn,
}: CustomProps) {
  const page = entry.contribution.pages[pageId];
  if (page?.kind !== 'custom') {
    throw new Error(`The plugin has no custom page "${pageId}"`);
  }

  const chosen = useScope(selection, entry.id, readIn, entry.contribution.scopes);
  // The plugin draws the whole page and says nothing of what it waits for: the page is settled when it is drawn.
  useReportSettled(true);
  const params = useMemo(() => textParamsOf(route), [route]);
  const { contribution } = entry;
  // The connection the route names, which this page was drawn for: the page is another page when it changes (`pageKeyOf`), and a call that finds the tab in another is not this page's.
  const drawnFor = drawnConnectionOf(tabId, route);
  // Whether this instance of the page is the one that is drawn: from the commit that draws it to the commit that takes it away (a page is drawn again for another page, another connection, a reload of the tab, a return to the page and a plugin that came back), and not while its effects are released (a hidden page).
  const drawn = useRef(true);
  // The page instance, which is what its quick view is held for: the same object for as long as the instance lives.
  const [owner] = useState(() => Symbol(`${entry.id} page ${pageId}`));
  useLayoutEffect(() => {
    drawn.current = true;
    return () => {
      drawn.current = false;
      // The quick view goes with the instance that showed it: when the page is hidden, drawn again (another page, connection or tab) or gone. The page's `onClose` is the person's close and is not called.
      inspectors.drop(tabId, owner);
    };
  }, [inspectors, tabId, owner]);
  // The route the tab is at now, when this instance of the page is where it is: this plugin, this page and this connection, drawn and on screen. What the page asks of the window (`setParams`, `openPage`, `settings.open`) is held to it, so a callback a page left behind finds none and does nothing.
  const standing = useCallback((): Route | undefined => {
    const at = tabs.selectors.tab(tabs.getSnapshot(), tabId)?.location.route;
    return drawn.current &&
      at?.plugin === entry.id &&
      at.kind !== 'extension-view' &&
      pageOf(contribution, at) === pageId &&
      drawnConnectionOf(tabId, at) === drawnFor
      ? at
      : undefined;
  }, [tabs, tabId, entry.id, contribution, pageId, drawnFor]);
  const setParams = useMemo<CustomPageContextV1['setParams']>(
    () => (next, options) => {
      // The route the tab is at now, not the one this render was made for, is the one that changes.
      const at = standing();
      if (at === undefined) {
        return;
      }

      const asked = askedParams(at, next);
      if ('problem' in asked) {
        console.warn(
          `[plugins] ${entry.id} page ${pageId}: setParams was ignored: ${asked.problem}`,
        );
        return;
      }

      if (!tabs.sameArea(tabId, asked.route)) {
        console.warn(
          `[plugins] ${entry.id} page ${pageId}: setParams was ignored: a tab stays in its connection. Open the page of another one with openPage`,
        );
        return;
      }

      const before = tabs.getSnapshot().tabs[tabId]?.location;
      if (options?.history === 'push') {
        tabs.navigate(
          tabId,
          { route: asked.route },
          { history: 'push', source: 'page', byPage: true },
        );
      } else {
        tabs.replace(tabId, asked.route);
      }

      const after = tabs.getSnapshot().tabs[tabId]?.location;
      if (before !== undefined && after !== undefined) {
        samePlace(before.route, placeKeyOf({ id: tabId, location: before }), after.route);
      }
    },
    [tabs, tabId, entry.id, pageId, standing],
  );
  // At most `MAX_NEW_TABS` new tabs from this page in any second (`openLimits.ts`): a page that loops over `openPage` with `newTab`, or to pages of another area, which open tabs too, opens a handful and is told once.
  const [newTabs] = useState(() => createBurst(MAX_NEW_TABS, NEW_TAB_WINDOW_MS));
  const openPage = useMemo<NonNullable<CustomPageContextV1['openPage']>>(
    () => (target, options) => {
      if (standing() === undefined) {
        return;
      }

      const asked = askedPage(contribution.pages, entry.id, readIn, target);
      if ('problem' in asked) {
        console.warn(
          `[plugins] ${entry.id} page ${pageId}: openPage was ignored: ${asked.problem}`,
        );
        return;
      }

      const newTab = options?.newTab === true;
      if (newTab || !tabs.sameArea(tabId, asked.route)) {
        const { allowed, first } = newTabs();
        if (!allowed) {
          if (first) {
            console.warn(
              `[plugins] ${entry.id} page ${pageId}: openPage was ignored: at most ${String(MAX_NEW_TABS)} new tabs a second`,
            );
          }

          return;
        }
      }

      // The model's answer is not the page's to report, as a link's is not: a refusal (the plugin cannot serve it) changes nothing, and the page stays where it is.
      tabs.open({ route: asked.route }, { how: newTab ? 'new' : 'smart', source: 'page' });
    },
    [tabs, tabId, entry.id, contribution, pageId, readIn, standing, newTabs],
  );
  const external = useContext(ExternalOpenContext);
  const folders = useContext(FolderPickerContext);
  const stops = useContext(PageStopsContext);
  const stopRun = useMemo<NonNullable<CustomPageContextV1['stopRun']>>(
    () => async (target) =>
      standing() === undefined || stops === null || readIn === undefined
        ? 'failed'
        : stops.ask({ plugin: entry.id, connection: readIn }, target),
    [stops, entry.id, readIn, standing],
  );
  const openAddress = useMemo<NonNullable<CustomPageContextV1['openExternal']>>(
    () => async (address) =>
      standing() === undefined || external === null
        ? { ok: false, reason: 'not-in-front' }
        : external(address),
    [external, standing],
  );
  // Settings is asked for the page of this page's plugin, which the host names: the page names none.
  const settings = useMemo<NonNullable<CustomPageContextV1['settings']>>(
    () => ({
      open: () => {
        if (standing() !== undefined) {
          settingsControl.open(pluginTarget(entry.id));
        }
      },
      ...(folders === null
        ? {}
        : {
            pickFolder: async (setting: string) =>
              standing() === undefined ? 'failed' : folders(entry.id, setting),
          }),
      connection: connectionSettings,
    }),
    [settingsControl, entry.id, standing, connectionSettings, folders],
  );
  // The quick view: a call that finds the page gone does nothing, and a record that is not admitted draws nothing and takes the one on screen away, so that the region never says more than the page's last call.
  const inspector = useMemo<NonNullable<CustomPageContextV1['inspector']>>(
    () => ({
      show: (record) => {
        if (standing() === undefined) {
          return;
        }

        const asked =
          record === null
            ? undefined
            : askedRecord(record, (what, error) => {
                console.error(`[plugins] ${entry.id} page ${pageId}: ${what} threw`, error);
              });
        if (asked !== undefined && 'record' in asked) {
          inspectors.show(tabId, owner, asked.record);
          return;
        }

        if (asked !== undefined) {
          console.warn(
            `[plugins] ${entry.id} page ${pageId}: inspector.show was refused: ${asked.problem}`,
          );
        }

        inspectors.drop(tabId, owner);
      },
      hasRoom: inspectorRoom,
    }),
    [inspectors, tabId, owner, entry.id, pageId, standing],
  );
  const extensions = useCustomMenus(
    { entry, route, tabs, tabId, connections: hostConnections?.store },
    entries,
    page.scope === 'plugin',
    page.title,
  );
  // The columns a person chose for the tables this page draws itself (TC6b): the owner's store, which its list pages draw from (`ListData`), as one handle for as long as the page is. A window with no store of choices gives none.
  const layouts = useContext(ColumnLayoutsContext);
  const columns = useMemo(
    () => (layouts === undefined ? undefined : columnsOf(layouts.of(entry.id))),
    [layouts, entry.id],
  );
  const graph = graphs.page(entry.id);
  const context = useMemo<CustomPageContextV1>(
    () => ({
      plugin: entry.id,
      graph,
      findings: graphs.findings(entry.id),
      route: { page: pageId, connection: readIn, params },
      panel: panelHost,
      connections,
      setParams,
      openPage,
      ...(external === null ? {} : { openExternal: openAddress }),
      settings,
      inspector,
      extensions,
      ...(stops === null || readIn === undefined ? {} : { stopRun }),
      ...(columns === undefined ? {} : { columns }),
      ...(chosen === undefined ? {} : { scope: chosen }),
    }),
    [
      entry.id,
      graph,
      graphs,
      pageId,
      readIn,
      params,
      panelHost,
      connections,
      setParams,
      openPage,
      external,
      openAddress,
      settings,
      inspector,
      extensions,
      stops,
      stopRun,
      columns,
      chosen,
    ],
  );
  const { Body } = page;
  return (
    <>
      {page.scope === 'connection' ? (
        <ConnectionFace
          pluginId={entry.id}
          pluginName={entry.contribution.plugin.name}
          route={route}
          page={page}
          frames={frames}
          names={names}
          readIn={readIn}
          connections={connections}
          dimensions={entry.contribution.scopes}
        />
      ) : null}
      <Body context={context} />
    </>
  );
}

const TogetherPage = NEW_FRAME
  ? lazy(async () => import('./together/TogetherPage'))
  : (): null => null;

/** The entries of a sidebar whose lists can be drawn over several connections, in their groups. */
function severalNodes(
  plugin: string,
  nodes: readonly SidebarNodeV1[],
  pages: ContributionV1['pages'],
): readonly SidebarNodeV1[] {
  return nodes.flatMap((node): readonly SidebarNodeV1[] => {
    if (node.children === undefined) {
      return recordsOf(plugin, pages[node.page ?? node.id]) === undefined ? [] : [node];
    }

    const children = severalNodes(plugin, node.children, pages);
    return children.length === 0 ? [] : [{ ...node, children }];
  });
}

const NO_CONNECTIONS: readonly HostConnection[] = [];
const NO_DIMENSIONS: readonly ScopeDimensionV1[] = [];

/** What the list over several connections on screen is narrowed to, for the line of its page. */
function useWindowTogetherLane(
  host: Host,
  set: Together | undefined,
  entry: ReadyEntry | undefined,
  route: TabRoute | undefined,
  known: ConnectionsState | undefined,
): readonly ShellLaneFace[] | undefined {
  const home = useSyncExternalStore(
    host.connections?.organization?.subscribe ?? ABSENT.subscribe,
    () => host.connections?.organization?.getSnapshot().home,
  );
  const connections = known?.connections ?? NO_CONNECTIONS;
  const face = useMemo(
    () => (set === undefined ? undefined : faceOfSet(set, connections, home)),
    [set, connections, home],
  );
  const page = route?.kind === undefined ? route?.contribution : undefined;
  const dimensions = useMemo(() => {
    const records =
      set === undefined || page === undefined
        ? undefined
        : recordsOf(set.plugin, entry?.contribution.pages[page]);
    return records === undefined
      ? NO_DIMENSIONS
      : dimensionsOf(entry?.contribution.scopes, records);
  }, [set, entry, page]);
  return useTogetherLane({
    sets: host.together?.sets,
    set,
    members: face?.members ?? NO_NAMES,
    names: face?.names ?? NO_NAMES,
    connections,
    dimensions,
    values: host.scopes?.values,
    reaches: face?.reaches ?? NO_NOUNS,
  });
}

const NO_NAMES: readonly string[] = [];
const NO_NOUNS = { one: '', other: '' };

/** A link handler for each connection of an app, the same one for a connection each time it is asked for. */
function linksOfConnections(
  given: Omit<Parameters<typeof createLinkHandler>[0], 'connection'>,
): (connection: string) => LinkHandler {
  const made = new Map<string, LinkHandler>();
  return (connection) => {
    const links = made.get(connection) ?? createLinkHandler({ ...given, connection });
    made.set(connection, links);
    return links;
  };
}

type HostPageProps = {
  readonly entries: readonly PluginEntry[];
  readonly route: Route;
  /** The tab this page is drawn for: what the page keeps (`PageMemory`) is kept in it. */
  readonly tabId: TabId;
  readonly location: PageTab['location'];
  /** What the tab was saved with as the plugin's name (a tab restored from a session names a plugin the host may not have yet); empty when it says none. */
  readonly pluginName: string;
  readonly frames: PageFrames;
  readonly names: ConnectionNames;
  readonly tabs: TabsStore;
  readonly platform: 'mac' | 'other';
  readonly inventory: PluginHostProps['inventory'];
  readonly onRetry: (id: string) => void;
  readonly onRetryInventory: () => void;
  /** What each plugin asks of the bottom panel in the connection the page is read in: its `ctx.panel`. */
  readonly panelHosts: PanelHosts;
  /** What each plugin is given as `ctx.graph`, and what the host's own sections read the graph through (`graphHost.ts`). */
  readonly graphs: Graphs;
  /** The window's plugin store, for a page of the host's own (`hostPages.ts`). */
  readonly source: PluginSource;
  /** The window's connections: what it knows of them and what choosing one does. Absent: it has no connection API. */
  readonly connections: HostConnections | undefined;
  /** What each plugin is told of the window's connections: its `context.connections` on a custom page (KL2). */
  readonly connectionsHosts: (plugin: string) => ConnectionsHostV1;
  /** Opens a plugin at its first page, for the Home page's rows. */
  readonly openPlugin: (plugin: string, event: ModifierEvent | undefined) => void;
  /** Opens the Plugins page at the registry, from a Home with no plugin installed. Absent: one is, or it is not known yet. */
  readonly addPlugin: (() => void) | undefined;
  readonly browsePlugins: () => void;
  readonly canOpenPlugin: (id: string) => boolean;
  /** The window's slot overlay switch, for the Extensions page. */
  readonly slots: SlotSwitch;
  /** The window's Settings, for what a custom page asks of it (`context.settings`). */
  readonly settings: SettingsControl;
  /** The window's quick views, for a custom page's `context.inspector` (LH4c). */
  readonly inspectors: Inspectors;
  /** What the person chose in each connection (SC1), told to the pages of a connection. Absent: the window keeps no choice. */
  readonly selection: ScopeSelectionStore | undefined;
  readonly deletes: ResourceDeletes;
  readonly actions: WindowActionHost;
  readonly activity: ActivityFeed;
  /** The window's operations, for the host's page of them. */
  readonly operations: {
    readonly model: Operations;
    readonly open: OpenSubject;
    readonly finding: DrawFinding;
    readonly leftOpen?: LeftOpen | undefined;
  };
  /** Whoever holds `key` is about to open `route` (`createWarmup`): the pointer resting on a link of a page says so, and what the link opens is read ahead. */
  readonly intent: Warmup['intent'];
  /** What the host's own Findings section of a detail page reads the list of problems with, and how what it lists is opened. */
  readonly findings: Omit<FindingsSlotProps, 'subject'>;
  readonly together: TogetherHost | undefined;
};

type OwnerStateProps = Pick<
  HostPageProps,
  'inventory' | 'pluginName' | 'onRetry' | 'onRetryInventory'
> & { readonly entry: PluginEntry | undefined; readonly plugin: string };

/** Opens the plugin's own page of its connections in the tab: none where it has no such page. */
function landingOpener(
  tabs: TabsStore,
  tabId: TabId,
  { id, contribution: { landing } }: Extract<PluginEntry, { phase: 'ready' }>,
): (() => void) | undefined {
  return landing === undefined
    ? undefined
    : () => {
        tabs.navigate(
          tabId,
          { route: { plugin: id, contribution: landing, params: {} } },
          { history: 'push', source: 'page' },
        );
      };
}

/** A foreground location keeps its own visit across owner loss. The ordinary unavailable-owner surface takes precedence. */
function MountedLocation({
  entry,
  route,
  host,
  tabId,
  inventory,
  pluginName,
  onRetry,
  onRetryInventory,
}: Omit<OwnerStateProps, 'plugin'> & {
  readonly route: ExtensionViewRoute;
  readonly host: Host;
  readonly tabId: TabId;
}) {
  const authority = useContext(ExtensionAuthorityContext);
  const { tabs } = host;
  const state = tabs.getSnapshot();
  const location = state.tabs[tabId]?.location;
  const focus = state.activeVisit;
  const [renewal, renew] = useState(0);
  // The visit is of the view's place and not of the location: other parameters are another location of the same visit, and the view and its demand stay.
  const place = viewPlaceOf(location);
  const visit = useMemo(
    () => ({ id: tabId, place, visit: focus, renewal }),
    [tabId, place, focus, renewal],
  );
  const known = useSyncExternalStore(
    host.connections?.store.subscribe ?? ABSENT.subscribe,
    host.connections?.store.getSnapshot ?? ABSENT.getSnapshot,
  );
  const { lost } = host;
  const { connection: readIn } = route;
  const nodes = route.connection === undefined ? host.pluginScopeNodes : host.nodes;
  const published = useSyncExternalStore(nodes.subscribe, () => nodes.get(route.plugin));
  const owner =
    inventory === 'ready' &&
    entry?.phase === 'ready' &&
    entry.contribution.sidebar.outlet === route.point
      ? entry
      : undefined;
  // The owner's facts are asked with the page this tab came from, as its sidebar is (`sidebarPageRoute`): the same context, so the same facts, as the rail's.
  const pageRoute = owner
    ? sidebarPageRoute(owner, route, tabs.getSnapshot().tabs[tabId]?.history)
    : undefined;
  const panelConnection = pageRoute && connectionOf(pageRoute);
  const { placement, group, scope, pending, provide, clear } = useSidebarMount(
    authority,
    owner,
    route,
    known,
    published,
    visit,
  );
  const useFacts = owner?.contribution.sidebar.useOutletContext;
  const binding = group?.leaves.find((leaf) => leaf.binding.offer === route.offer)?.binding;
  // The view's own code failed in this showing of the place: a build that replaces it (a restart, an update, a crash loop) does not run here by itself.
  const [failed, setFailed] = useState<{ readonly visit: number; readonly why: string }>();
  // Of a plugin in development a new build is a person's save: it runs.
  const held =
    authority?.sourceInfo(pluginOf(route.offer))?.dev === true || failed?.visit !== focus
      ? undefined
      : failed.why;

  // The view in its place, whatever parameters it has: what is held for it stays while they change.
  const { plugin, point, offer, connection } = route;
  const view = useMemo(
    (): ExtensionViewRoute => ({
      kind: 'extension-view',
      plugin,
      point,
      offer,
      ...(connection === undefined ? {} : { connection }),
    }),
    [plugin, point, offer, connection],
  );
  const speaker = useMemo(
    () =>
      spaced((title) => {
        host.sayViewTitle(tabId, view, title);
      }),
    [host, tabId, view],
  );
  useEffect(() => speaker.stop, [speaker]);
  const move = useCallback(
    (params: unknown, push: boolean) => {
      host.moveView(tabId, view, params, push);
    },
    [host, tabId, view],
  );
  // Another view of this sidebar is found by this view's own lease.
  const ownViews: OwnViews = (other) => {
    if (!authority || !placement || !owner || scope === undefined) {
      return undefined;
    }

    const listed = () => {
      const leaf = group?.leaves.find((each) => each.binding.offer === other);
      const route = leaf && leafRoute(owner, leaf, scope);
      return leaf &&
        route &&
        viewLeaf(authority, owner, route, nodes.get(owner.id), authority.eligible(placement))
          ?.binding === leaf.binding
        ? { binding: leaf.binding, route }
        : undefined;
    };

    const found = listed();
    return found && { route: found.route, stands: () => listed()?.binding === found.binding };
  };

  const viewDrawn = (): void => {
    setFailed(undefined);
  };

  useLayoutEffect(() => {
    // A tab that comes back runs this beside the effect that takes its next lease: the one drawn before it went is over, and nothing of it is to be judged.
    if (!authority || !placement || !owner || !binding || !authority.placed(placement)) {
      return;
    }

    // Native replies and promise continuations must not await React's next commit to learn a visit has ended.
    let live = true;
    const withdraw = () => {
      if (!live) {
        return;
      }

      live = false;
      authority.endPlacement(placement);
      renew((n) => n + 1);
    };

    const checkTab = () => {
      const now = tabs.getSnapshot();
      if (
        now.active !== tabId ||
        now.activeVisit !== focus ||
        viewPlaceOf(now.tabs[tabId]?.location) !== place
      ) {
        withdraw();
      }
    };

    const store = host.connections?.store;
    const checkScope = () => {
      if (sidebarScope(owner, route, store?.getSnapshot()) === undefined) {
        withdraw();
      }
    };

    const checkNodes = () => {
      if (
        viewLeaf(authority, owner, route, nodes.get(owner.id), authority.eligible(placement))
          ?.binding !== binding
      ) {
        withdraw();
      }
    };

    const stopTab = tabs.subscribe(checkTab);
    const stopScope = store?.subscribe(checkScope);
    const stopNodes = nodes.subscribe(checkNodes);
    checkTab();
    checkScope();
    checkNodes();
    return () => {
      live = false;
      stopTab();
      stopScope?.();
      stopNodes();
    };
  }, [authority, placement, owner, binding, tabs, tabId, focus, place, host, route, nodes]);
  const subscribeSlots = useCallback(
    (notify: () => void) => authority?.subscribeSlots(notify) ?? (() => undefined),
    [authority],
  );
  const unshown = useSyncExternalStore(subscribeSlots, () =>
    authority && placement ? authority.unshown(placement, route.offer) : undefined,
  );
  const resolved = useResolvedConnection(host.connections, route, undefined);
  // With no scope the view's connection may be the reason: the list of connections is on its way, or says the connection is not open. Nothing here opens it.
  const row = known?.connections.find(
    (c) => c.plugin === route.plugin && c.key === route.connection,
  );
  const closed =
    owner !== undefined &&
    scope === undefined &&
    row !== undefined &&
    row.state !== 'connected' &&
    row.state !== 'connecting';
  const opening = owner !== undefined && scope === undefined && connectionComing(route, known);
  // Where the view's plugin and its owner stand in this window: on its way is loading, never a failure, and off or not installed has nothing for a Connect to draw.
  const subscribeStanding = useCallback(
    (notify: () => void) => authority?.subscribeCatalogue(notify) ?? (() => undefined),
    [authority],
  );
  const standing = useSyncExternalStore(subscribeStanding, () =>
    authority?.standing(pluginOf(route.offer)),
  );
  const ownerStanding = useSyncExternalStore(subscribeStanding, () =>
    authority?.standing(route.plugin),
  );
  const off = standing === 'off' || standing === 'failed';
  const coming = standing === 'starting' || ownerStanding === 'starting';
  const restarting = useSyncExternalStore(
    subscribeStanding,
    () => authority?.restarting(pluginOf(route.offer)) === true,
  );
  // A restored view is neither listed nor refused while an answer is on its way, of its connection or of its owner's hook: that is loading, not unavailable. A read that failed, or that did not say whether the type is there, is not on its way.
  const unread = !binding && !closed && unshown?.startsWith('!') === true;
  const loading =
    !binding &&
    !unread &&
    !off &&
    (opening || coming || unshown?.startsWith('[') === true || (pending && unshown !== 'unserved'));
  const why =
    binding !== undefined
      ? undefined
      : off
        ? standing === 'failed'
          ? PLUGIN_FAILED
          : PLUGIN_OFF
        : row === undefined
          ? undefined
          : unread
            ? couldNotRead(row.name)
            : unshown === 'unserved'
              ? doesNotServe(row.name)
              : undefined;
  const label =
    loading && owner ? viewLeaf(authority, owner, route, published)?.node.label : undefined;
  return (
    <>
      {owner && scope !== undefined && pageRoute && useFacts ? (
        <SidebarFacts
          plugin={owner.id}
          generation={owner.generation}
          visit={visit}
          route={pageRoute}
          useOutletContext={useFacts}
          open={host.sidebarOpen}
          panelHost={host.panelHosts(
            owner.id,
            route.connection === undefined ? undefined : panelConnection,
            owner,
          )}
          graph={host.graphs.page(owner.id)}
          connections={host.connectionsHosts(owner.id)}
          selection={host.scopes?.selection}
          dimensions={owner.contribution.scopes}
          readIn={route.connection === undefined ? undefined : panelConnection}
          provide={provide}
          clear={clear}
        />
      ) : null}
      {/* A contributed view starts no connection: where its own is not connected the host says so in its place, as on the owner's pages, and the view draws once it is up. */}
      <HeldPage
        connections={host.connections}
        plugin={route.plugin}
        connection={owner && !off ? route.connection : undefined}
        unstarted={closed}
        instead={
          owner === undefined || resolved.kind !== 'gone' ? undefined : (
            <Suspense>
              <NothingChosen
                frames={host.frames}
                route={route}
                names={host.names}
                pluginName={pluginName}
                title={viewLeaf(authority, owner, route, published)?.node.label ?? 'View'}
                icon="box"
                without={resolved}
                onConnections={landingOpener(host.navigation.tabs, tabId, owner)}
              />
            </Suspense>
          )
        }
      >
        <ViewFrame label="View content">
          <div hidden={entry?.phase !== 'ready'}>
            {/* An update of the view's plugin shows what the view drew until the new build has drawn. */}
            <Still authority={authority ?? undefined} plugin={pluginOf(route.offer)}>
              {/* One view for as long as the place is: on its way, out of sight and drawn (`ExtensionView`). While it is on its way its tab keeps the title it had. */}
              <ViewTitles say={speaker.say} away={loading}>
                {(titles) => (
                  <ExtensionView
                    pending={
                      loading ? (
                        restarting ? (
                          <Restarting />
                        ) : (
                          <Coming label={label ?? 'view'} />
                        )
                      ) : undefined
                    }
                    surface="sidebar"
                    params={route.params}
                    onParams={move}
                    ownViews={ownViews}
                    placement={placement}
                    binding={binding}
                    why={why}
                    unserved={!binding && unshown === 'unserved'}
                    onReread={
                      unread
                        ? () => {
                            authority?.retryServed();
                          }
                        : undefined
                    }
                    reads={binding && { graph: host.graphs.page(pluginOf(binding.offer)) }}
                    page={
                      route.connection === undefined
                        ? undefined
                        : JSON.stringify({ plugin: route.plugin, connection: route.connection })
                    }
                    onBack={
                      tabs.canBack(tabId)
                        ? () => {
                            tabs.back(tabId, { origin: { id: tabId, location, visit: focus } });
                          }
                        : undefined
                    }
                    held={held}
                    onFailed={(why) => {
                      setFailed({ visit: focus, why });
                      titles.failed();
                    }}
                    onDrawn={() => {
                      viewDrawn();
                      titles.drawn();
                    }}
                    onEnded={titles.ended}
                    onScreen={() => tabs.getSnapshot().active === tabId}
                    lost={
                      lost && readIn !== undefined ? () => lost(route.plugin, readIn) : undefined
                    }
                  />
                )}
              </ViewTitles>
            </Still>
          </div>
          {entry?.phase === 'ready' ? null : (
            <UnavailableOwner
              entry={entry}
              plugin={route.plugin}
              pluginName={pluginName}
              inventory={inventory}
              onRetry={onRetry}
              onRetryInventory={onRetryInventory}
            />
          )}
        </ViewFrame>
      </HeldPage>
    </>
  );
}

/** A view on its way. While its connection's start takes long, or waits for a login, that is said with what a person can do about it, as the owner's pages say it (`SignInContext`). */
function Coming({ label }: { readonly label: string }) {
  const signIn = useContext(SignInContext);
  return signIn?.title === undefined ? (
    <LoadingRegion label={label} />
  ) : (
    <EmptyState
      busy
      icon="unplug"
      title={signIn.title}
      hint={signIn.hint}
      action={{ label: signIn.label, onSelect: signIn.onSelect }}
    />
  );
}

/** While this window has to tell that the page's connection points at another cluster, `moves.tsx` draws that in its place: the page would read, and act on, the objects of the same names there. */
function useMovedPage(
  store: ConnectionsStore | undefined,
  entries: readonly PluginEntry[],
  route: TabRoute,
): ReactElement | undefined {
  'use no memo'; // One read: the compiler's cache is more of the entry bundle than it saves.
  return useSyncExternalStore(store?.subscribe ?? ABSENT.subscribe, () =>
    store?.moves()?.page(entries, store.getSnapshot(), route),
  );
}

/**
 * Gives the header of a tab's page the glyph of its tab, where the page names none: a list, a page the plugin draws itself, a state the host draws for it, a page of the host's own.
 * `face` is given for the page the tab is at: a page the tab left and holds while the next one loads is given none, and keeps the one it had.
 * The tab in turn takes the visual that the header names itself, as the logo of a chart, and the words that tell it apart, until that header names others or none: for a page that the plugin draws whole. A list and an object say the visual of their tab themselves, which this never touches.
 */
function RouteTile({
  store,
  frames,
  route,
  entries,
  plugin,
  face,
  children,
}: {
  readonly store: ConnectionsStore | undefined;
  readonly frames: PageFrames;
  readonly route: TabRoute;
  readonly entries: readonly PluginEntry[];
  readonly plugin: string;
  readonly face: Face | undefined;
  readonly children: ReactNode;
}) {
  const moved = useMovedPage(store, entries, route);
  const [had, setHad] = useState(face);
  if (face !== undefined && had !== face) {
    setHad(face);
  }

  const drawn = face ?? had;
  const title = drawn?.title ?? '';
  const icon = drawn?.icon;
  const generation = useRouteGeneration(frames, route);
  const [onVisual, onQualifier] = useMemo(
    () =>
      (['drawn', 'qualifier'] as const).map(
        (what) => (value: string | undefined, before: string | undefined) => {
          const key = routeKey(route);
          const held = frames.get(key);
          if (generation !== 0 && (value !== undefined || held?.[what] === before)) {
            // A page that takes its words back says that it has none, so that the tab does not keep them as those of a page that has not said yet.
            frames.publish(key, {
              path: [],
              tab: { title, icon: icon !== undefined && isIconName(icon) ? icon : 'box' },
              ...held,
              [what]: value ?? (what === 'qualifier' ? '' : undefined),
            });
          }
        },
      ),
    [frames, route, title, icon, generation],
  );

  return (
    <PageTileProvider
      tile={pageTile(entries, plugin, drawn)}
      onVisual={onVisual}
      onQualifier={onQualifier}
    >
      <PageLiveMetrics>{moved ?? children}</PageLiveMetrics>
    </PageTileProvider>
  );
}

/** The page the host draws for a state of a plugin or of its page (`PlaceholderPage`), which settles with it: a state that waits for something (the plugin is loading) holds the page before it for as long as the tab does, one that does not is shown at once. */
function StatePage({ title, state, empty }: PlaceholderPageProps) {
  useReportSettled(state.kind !== 'loading');
  return <PlaceholderPage title={title} state={state} empty={empty} />;
}

function FailedPluginPage({
  tabs,
  tabId,
  location,
  title,
  retry,
}: Pick<HostPageProps, 'tabs' | 'tabId' | 'location'> & {
  readonly title: string;
  readonly retry: () => void;
}) {
  // What the page that failed had selected is gone with its table.
  useSelectionClearedAfterCommit();
  // A hidden fallback commits without layout effects. Notify the tab store after the commit, not inside the insertion effect.
  useInsertionEffect(() => {
    const tab = tabs.getSnapshot().tabs[tabId];
    if (tab?.location !== location || !tab.flags.reported) {
      return;
    }

    let live = true;
    queueMicrotask(() => {
      if (live && tabs.getSnapshot().tabs[tabId]?.location === location) {
        tabs.setUnsaved(tabId, false);
      }
    });
    return () => {
      live = false;
    };
  }, [tabs, tabId, location]);
  return (
    <>
      {/* What the window keeps for the page comes back with the retry, and may be what it fails on. */}
      <DiscardTyped plugin={location.route.plugin} offer={undefined} />
      <StatePage
        title={title}
        state={{ kind: 'failed', message: 'This page failed to display.', retry }}
      />
    </>
  );
}

/** A page's own handle of the panel. The plugin's load is one of its inputs: a tab is drawn before its plugin is ready, and the plugin can load again under it. */
function usePagePanelHost(
  panelHosts: PanelHosts,
  plugin: string,
  connection: string | undefined,
  entry: PluginEntry | undefined,
  life: PageLife,
) {
  return useMemo(
    () => panelHosts.forPage(panelHosts(plugin, connection, entry), plugin, connection, life),
    [panelHosts, plugin, connection, entry, life],
  );
}

/**
 * One tab's page: the plugin's, in its own boundary and with its links, or the state the plugin is in. A tab whose plugin the host does not have is pending while the list of plugins is on its
 * way (a tab restored from a session is drawn before any plugin is known), says the list could not be read when it could not, and says the plugin is not installed, or is turned off, when the
 * list was read and the plugin is not in it. The tab stays in every case: the plugin may come back, and the tab is the user's.
 */
function HostPage({
  entries,
  route,
  tabId,
  location,
  pluginName,
  frames,
  names,
  tabs,
  platform,
  inventory,
  onRetry,
  onRetryInventory,
  panelHosts,
  graphs,
  connectionsHosts,
  source,
  connections,
  openPlugin,
  addPlugin,
  browsePlugins,
  canOpenPlugin,
  slots,
  settings,
  inspectors,
  selection,
  deletes,
  actions,
  activity,
  operations,
  intent,
  findings,
  together,
}: HostPageProps) {
  // Asked for after the first frame of any page of a plugin, so that the first custom type's list is drawn without waiting.
  useEffect(preloadSchemaList, []);
  // Followed: the compiler would keep the connections that the list began with.
  const set = useSyncExternalStore(together?.sets.subscribe ?? ABSENT.subscribe, () =>
    together?.sets.get(togetherOf(route)),
  );
  const life = usePageLife();
  const entry = entries.find((candidate) => candidate.id === route.plugin);
  const found =
    entry?.phase === 'ready'
      ? entry.contribution.pages[pageOf(entry.contribution, route)]
      : undefined;
  // What the page asks of the bottom panel is bound to the connection it is read in, which is the route's.
  const resolved = useResolvedConnection(connections, route, found);
  const panelConnection = resolved.key;
  const panelHost = usePagePanelHost(panelHosts, route.plugin, panelConnection, entry, life);
  // The links of the page open where the page is: its plugin, and the connection it is read in. The handler changes only when the page moves.
  const connection = connectionOf(route);
  // The page's links to a RESOURCE find the page that shows it from the plugins the page was drawn with, so the handler is another one when they change, and the links below it are drawn again.
  const external = useContext(ExternalOpenContext) ?? undefined;
  const handler = useMemo(
    () =>
      createLinkHandler({
        external,
        tabs,
        platform,
        plugin: route.plugin,
        connection,
        resources: createResourceLinks({
          tabs,
          plugins: { getSnapshot: () => entries, subscribe: source.subscribe },
          platform,
        }),
        intent: (key, to, source, phase) => {
          intent(key, phase === 'on' ? to : undefined, source);
        },
      }),
    [external, tabs, platform, route.plugin, connection, intent, source, entries],
  );
  // The links of a row of a list over several connections: those of a page read in the row's connection.
  const linksOf = useMemo(
    () =>
      linksOfConnections({
        external,
        tabs,
        platform,
        plugin: route.plugin,
        resources: handler.resources,
      }),
    [external, tabs, platform, route.plugin, handler.resources],
  );
  // What a page keeps is the `pageState` of the tab's entry it is drawn for (`usePageMemory`): the same object for as long as the page is, so the page's own hooks may depend on it. A page the tab left, held on screen while the next one loads, reads its own and writes nothing.
  const memory = usePageMemory(tabs, tabId);
  const connectionSettings = useMemo(
    () => connectionSettingsOf(connectionsHosts),
    [connectionsHosts],
  );
  const connectionName = useConnectionName(undefined, names, route.plugin, panelConnection);
  // A page of the host's own, in a boundary of its own so that a page that throws loses itself and nothing of the window.
  const hosted = hostPageOf(route);
  // A page of the host's own draws at once, unless it says for itself (`settlesItself`: the Graph page, whose body is a chunk that loads). A page of a plugin says for itself when it has drawn (`useReportSettled` in each of them, and `StatePage` for the state a plugin is in).
  useReportSettled(hosted !== undefined && hosted.settlesItself !== true);
  if (hosted !== undefined) {
    return (
      <PlacementBoundary
        placement={`host page ${hosted.id}`}
        resetKey={hosted.id}
        fallback={(retry) => (
          <PlaceholderPage
            title={hosted.title}
            state={{ kind: 'failed', message: 'This page failed to display.', retry }}
          />
        )}
      >
        {/* The links of a page of the host open as those of a plugin's page do: through the tab model, with the address they show. They name a page of the host (`host`) and its parameters. */}
        <LinkProvider handler={handler}>
          <hosted.Page
            tabs={tabs}
            tabId={tabId}
            plugins={source}
            onRetry={onRetry}
            connections={connections}
            openPlugin={openPlugin}
            addPlugin={addPlugin}
            browsePlugins={browsePlugins}
            canOpenPlugin={canOpenPlugin}
            slots={slots}
            runs={operations}
            openSettings={settings.open}
            problems={findings}
          />
        </LinkProvider>
      </PlacementBoundary>
    );
  }

  if (entry?.phase !== 'ready') {
    return (
      <UnavailableOwner
        entry={entry}
        plugin={route.plugin}
        pluginName={pluginName}
        inventory={inventory}
        onRetry={onRetry}
        onRetryInventory={onRetryInventory}
      />
    );
  }

  const { contribution } = entry;
  const page = pageOf(contribution, route);
  if (togetherOf(route) !== undefined) {
    const records = recordsOf(entry.id, found);
    return NEW_FRAME &&
      set !== undefined &&
      records !== undefined &&
      found?.kind === 'filter-list' &&
      together !== undefined &&
      connections !== undefined ? (
      <PlacementBoundary
        placement={`${entry.id} page ${page} over several connections`}
        plugin={entry.id}
        resetKey={page}
        fallback={(retry) => (
          <FailedPluginPage
            tabs={tabs}
            tabId={tabId}
            location={location}
            title={found.definition.title}
            retry={retry}
          />
        )}
      >
        <Suspense
          fallback={<StatePage title={found.definition.title} state={{ kind: 'loading' }} />}
        >
          <TogetherPage
            host={together}
            set={set}
            entry={entry}
            pageId={page}
            page={found}
            records={records}
            tabs={tabs}
            tabId={tabId}
            memory={memory}
            connections={connections}
            linksOf={linksOf}
          />
        </Suspense>
      </PlacementBoundary>
    ) : (
      <StatePage
        title={found?.kind === 'filter-list' ? found.definition.title : entry.name}
        state={{
          kind: 'failed',
          message: NEW_FRAME
            ? `This version of ${entry.name} has no list over several connections here.`
            : 'This list over several connections needs the new window layout. It is kept for it.',
        }}
      />
    );
  }

  const title =
    found === undefined
      ? entry.name
      : found.kind === 'detail'
        ? found.definition.kind
        : found.kind === 'custom'
          ? found.title
          : found.definition.title;
  return (
    <LinkProvider handler={handler}>
      <HeldPage
        connections={connections}
        plugin={entry.id}
        connection={panelConnection}
        header={{ frames, route, tabs, tabId, found, contribution }}
        instead={
          resolved.kind !== 'gone' &&
          resolved.kind !== 'unchosen' &&
          (resolved.kind !== 'reading' || resolved.coming !== true) ? undefined : (
            <PlacementBoundary
              placement={`${entry.id} page ${page}`}
              fallback={(retry) => (
                <PlaceholderPage
                  title={title}
                  state={{ kind: 'failed', message: 'This page failed to display.', retry }}
                />
              )}
            >
              <Suspense>
                <NothingChosen
                  frames={frames}
                  route={route}
                  names={names}
                  pluginName={contribution.plugin.name}
                  title={isSchemaPage(page) ? (textParamsOf(route).type ?? title) : title}
                  icon={iconOfPage(contribution, page)}
                  without={resolved}
                  onConnections={landingOpener(tabs, tabId, entry)}
                />
              </Suspense>
            </PlacementBoundary>
          )
        }
      >
        {/* One page id of the host's serves every type, so its boundary starts again for each. */}
        <PlacementBoundary
          placement={`${entry.id} page ${page}`}
          plugin={entry.id}
          resetKey={isSchemaPage(page) ? `${page}:${textParamsOf(route).type ?? ''}` : page}
          fallback={(retry) => (
            <FailedPluginPage
              tabs={tabs}
              tabId={tabId}
              location={location}
              title={title}
              retry={retry}
            />
          )}
        >
          {page === SCHEMA_LIST_PAGE ? (
            <Suspense>
              <SchemaListPart
                plugin={entry.id}
                contribution={contribution}
                type={textParamsOf(route).type ?? ''}
                connection={panelConnection}
                connectionName={connectionName}
                frames={frames}
                route={route}
              >
                {(list) => (
                  <ListContribution
                    entry={entry}
                    list={list}
                    route={route}
                    page={page}
                    frames={frames}
                    panelHost={panelHost}
                    graphs={graphs}
                    memory={memory}
                    tabs={tabs}
                    tabId={tabId}
                    location={location}
                    actions={actions}
                    activity={activity}
                    connections={connections}
                    entries={entries}
                    selection={selection}
                    readIn={panelConnection}
                    deletes={deletes}
                    plugins={source}
                  />
                )}
              </SchemaListPart>
            </Suspense>
          ) : page === SCHEMA_OBJECT_PAGE ? (
            <SchemaObjectGate
              entry={entry}
              route={route}
              connection={panelConnection}
              connectionName={connectionName}
              frames={frames}
              graphs={graphs}
              memory={memory}
              findings={findings}
              names={names}
              tabs={tabs}
              tabId={tabId}
              location={location}
              actions={actions}
              connections={connections}
              entries={entries}
              selection={selection}
              deletes={deletes}
              plugins={source}
            />
          ) : found?.kind === 'detail' ? (
            <DetailContribution
              entry={entry}
              route={route}
              page={page}
              frames={frames}
              names={names}
              tabs={tabs}
              tabId={tabId}
              location={location}
              actions={actions}
              connections={connections}
              entries={entries}
              panelHost={panelHost}
              graphs={graphs}
              connectionSettings={connectionSettings(entry.id)}
              memory={memory}
              selection={selection}
              readIn={panelConnection}
              deletes={deletes}
              plugins={source}
              findings={findings}
            />
          ) : found?.kind === 'overview' ? (
            <OverviewContribution
              entry={entry}
              route={route}
              page={page}
              frames={frames}
              names={names}
              tabs={tabs}
              tabId={tabId}
              location={location}
              connections={connections}
              connectionsHost={connectionsHosts(entry.id)}
              entries={entries}
              panelHost={panelHost}
              graphs={graphs}
              memory={memory}
              selection={selection}
              readIn={panelConnection}
            />
          ) : found?.kind === 'custom' ? (
            // A page read in no connection has no connection-bound panel handle.
            <CustomContribution
              entry={entry}
              route={route}
              page={page}
              frames={frames}
              names={names}
              tabs={tabs}
              tabId={tabId}
              panelHost={readsNoConnection(found) ? panelHosts(entry.id) : panelHost}
              graphs={graphs}
              connections={connectionsHosts(entry.id)}
              connectionSettings={connectionSettings(entry.id)}
              hostConnections={connections}
              entries={entries}
              settings={settings}
              inspectors={inspectors}
              selection={selection}
              readIn={panelConnection}
            />
          ) : (
            <ListContribution
              entry={entry}
              list={found}
              route={route}
              page={page}
              frames={frames}
              panelHost={panelHost}
              graphs={graphs}
              connectionSettings={connectionSettings(entry.id)}
              memory={memory}
              tabs={tabs}
              tabId={tabId}
              location={location}
              actions={actions}
              activity={activity}
              connections={connections}
              entries={entries}
              selection={selection}
              readIn={panelConnection}
              deletes={deletes}
              plugins={source}
            />
          )}
        </PlacementBoundary>
      </HeldPage>
    </LinkProvider>
  );
}

function UnavailableOwner({
  entry,
  plugin,
  pluginName,
  inventory,
  onRetry,
  onRetryInventory,
}: OwnerStateProps) {
  if (entry === undefined) {
    const title = pluginName === '' ? plugin : pluginName;
    if (inventory === 'loading') {
      return <StatePage title={title} state={{ kind: 'loading' }} />;
    }

    if (inventory === 'failed') {
      return (
        <StatePage
          title={title}
          state={{
            kind: 'failed',
            message: 'The list of installed plugins could not be read.',
            retry: onRetryInventory,
          }}
        />
      );
    }

    return <StatePage title={title} state={{ kind: 'failed', message: PLUGIN_OFF }} />;
  }

  if (entry.phase === 'loading') {
    return <StatePage title={entry.name} state={{ kind: 'loading' }} />;
  }

  if (entry.phase === 'failed') {
    // A plugin that is reloading is the mock's starting plugin (ch16 S89, PO1): nothing failed and there is nothing to retry, so its tab keeps its route and draws the loading state until the plugin runs again.
    if (entry.failure.kind === 'unloaded' && entry.failure.cause === 'reloaded') {
      return <StatePage title={entry.name} state={{ kind: 'loading' }} />;
    }

    const page = (
      <StatePage
        title={entry.name}
        state={{
          kind: 'failed',
          message: entry.failure.message,
          // A plugin the host refused for the protocol it speaks gets no Retry: asking again cannot help, and the page says why instead.
          retry: canRetry(entry.failure)
            ? () => {
                onRetry(entry.id);
              }
            : undefined,
        }}
      />
    );
    // A plugin built for another Omniview has a way on: its page leads to the update. No update of one that needs a newer Omniview helps, and its sentence says what does.
    return (entry.failure.kind !== 'incompatible' && entry.failure.cause !== 'incompatible') ||
      needsNewerOmniview(entry.failure.incompatibility) ? (
      page
    ) : (
      <Suspense fallback={page}>
        <FirstStart fallback={page} outdated={entry} />
      </Suspense>
    );
  }

  return null;
}

type NodesProps = SidebarHookProps & {
  readonly useNodes: (context: SidebarContextV1) => readonly SidebarNodeV1[] | undefined;
  readonly nodes: Published<readonly SidebarNodeV1[] | null>;
  readonly pages: ContributionV1['pages'];
  /** Whether the tree is read in a connection. */
  readonly bound: boolean;
};

type FactsProps = SidebarHookProps & {
  readonly useOutletContext: NonNullable<SidebarV1['useOutletContext']>;
  readonly provide: SidebarMount['provide'];
};

/**
 * Runs the data hook of the main tree of the sidebar, and publishes what it answers under the plugin: nothing until it answers, and the skeleton stands (a page read in no connection has none). It draws nothing.
 */
function NodesSource({
  plugin,
  route,
  useNodes,
  nodes,
  pages,
  bound,
  open,
  panelHost,
  graph,
  connections,
  selection,
  dimensions,
  readIn,
}: NodesProps) {
  const answer = useNodes(
    useSidebarContext(
      plugin,
      route,
      open,
      panelHost,
      graph,
      connections,
      selection,
      dimensions,
      readIn,
    ),
  );
  useLayoutEffect(() => {
    // What is kept is the window's copy, which it can walk and draw; an answer that is no list is none.
    const read = readNodes(answer);
    nodes.publish(plugin, read?.nodes ?? null);
    if (answer !== undefined) {
      tellAuthor(
        `${plugin} sidebar`,
        read === undefined
          ? liveProblems(answer, pages, bound)
          : [...read.problems, ...liveProblems(read.nodes, pages, bound)],
        pages,
      );
    }
  }, [nodes, plugin, answer, pages, bound]);

  return null;
}

/**
 * Runs the sidebar's `useOutletContext` for one mount of the owner's extension point and hands what it answers to the mount: the facts that the conditions of the contributors' entries are tested against. It draws nothing. Both mounts of the point have one, the rail's and the tab's, each with its
 * own lease. The hook is told what the plugin's `useNodes` is told, and runs in a component of its own inside the plugin's boundary, so that the hooks it calls are the plugin's and not the window's. It is called on every render and what it answers is told apart by identity, never read here.
 */
function OutletContextSource({
  plugin,
  route,
  useOutletContext,
  open,
  panelHost,
  graph,
  connections,
  selection,
  dimensions,
  readIn,
  provide,
}: FactsProps) {
  const facts = useOutletContext(
    useSidebarContext(
      plugin,
      route,
      open,
      panelHost,
      graph,
      connections,
      selection,
      dimensions,
      readIn,
    ),
  );
  useLayoutEffect(() => {
    provide(facts);
  }, [provide, facts]);

  return null;
}

/** What the mount's facts are when the plugin's hook fails: none, so no condition holds and an entry with none is listed all the same. It draws nothing. */
function NoFacts({ clear }: { readonly clear: SidebarMount['clear'] }) {
  useLayoutEffect(() => {
    clear();
  }, [clear]);

  return null;
}

/** What sends the page on screen for agents, and says so: fetched by a window the host made. */
const PageSharing = lazy(async () => import('./context/PageSharing'));

/** The body of the Problems tool and the list it draws: fetched when the panel first opens, so that it is there when the tool's tab is pressed. */
const loadProblemsTool = lazyPart(async () => import('./problems/ProblemsTool'));
const ProblemsTool = deferredPart(loadProblemsTool, (part) => part.default);
const NothingChosen = lazy(async () => import('./pages/NothingChosen'));

/** The sheet of one finding, as the Operations tool and its page open it. */
const FindingSheet = lazy(async () => ({
  default: (await import('./checks/FindingDetail')).FindingDetail,
}));

/** The same for the Operations tool. */
const loadOperationsTool = lazyPart(
  async () => import('../../shell/panel/operations/OperationsBody'),
);
const OperationsTool = deferredPart(loadOperationsTool, (part) => part.OperationsBody);

/**
 * The owner's facts for one mount of its sidebar point, contained: a hook that throws or suspends costs the entries with a condition and nothing else (`NoFacts`), never the window. The boundary is made anew for each generation of the plugin, because another load can call another
 * number of hooks, and a hook that threw is asked again at the next visit (`visit`, compared by identity).
 */
function SidebarFacts({
  generation,
  visit,
  clear,
  ...source
}: FactsProps & {
  readonly generation: string | undefined;
  readonly visit: unknown;
  readonly clear: SidebarMount['clear'];
}) {
  const lost = <NoFacts clear={clear} />;
  return (
    <PlacementBoundary
      key={`${source.plugin}:${generation ?? ''}`}
      placement={`${source.plugin} sidebar facts`}
      plugin={source.plugin}
      resetKey={visit}
      fallback={() => lost}
    >
      <Suspense fallback={lost}>
        <OutletContextSource {...source} />
      </Suspense>
    </PlacementBoundary>
  );
}

/** What the sidebar shows when its data hook fails: the skeleton, not the nodes an earlier answer published. It draws nothing. */
function NoNodes({
  plugin,
  nodes,
}: {
  readonly plugin: string;
  readonly nodes: Published<readonly SidebarNodeV1[] | null>;
}) {
  useLayoutEffect(() => {
    nodes.publish(plugin, null);
  }, [nodes, plugin]);

  return null;
}

/**
 * The body of a session of a tool a plugin brought: the plugin's own component, in the tool's own error boundary, so a body that throws loses itself and no other (and no page, no frame). The host
 * words the failure; the plugin's words go to the log.
 */
function panelBodyOf(
  entries: readonly PluginEntry[],
  session: PanelSession,
  visible: boolean,
): ReactElement | null {
  const found = toolOf(entries, session.tool);
  if (found === undefined) {
    return null;
  }

  const { Body } = found.tool;
  return (
    <PlacementBoundary
      placement={`${found.plugin} panel ${found.local}`}
      plugin={found.plugin}
      fallback={(retry) => <ErrorBody title="Couldn't show this session" onRetry={retry} />}
    >
      <Body session={sessionV1(session)} visible={visible} />
    </PlacementBoundary>
  );
}

/**
 * Where the window saves the log a person exports from the Logs tool (LOGS-MS 4.5). The native window has the host's save dialog and its write of a whole file (`window.SaveService`'s `SaveFileDialog` and `WriteFileContent`, bound by the runtime), and the web view of
 * that window handles no download by itself, so an anchor that carries a name would save nothing there; a browser that serves the app (server mode) saves a download, and is denied the dialog and the write, which are the host's own authority
 * (`backend/host/audit_policy_test.go`). `shell/panel/logs/save.ts` says what each route does and why the native one is bounded.
 */
function logSaveOf(): SaveRoute {
  if (!isNativeWindow()) {
    return browserSave;
  }

  return nativeSave({
    dialog: async ({ title, defaultFilename, filters }) =>
      SaveFileDialog({
        title,
        defaultFilename,
        filters: [...filters],
        defaultDirectory: '',
        showHiddenFiles: false,
        canCreateDirectories: true,
        resolvesAliases: false,
        treatPackagesAsDirectories: false,
      }),
    write: async (path, text) => WriteFileContent(path, text),
  });
}

/**
 * The body of a session of the host's Logs tool: the host's own log view over the stream a plugin handed over (`shell/panel/logs`), in a boundary of its own so that a stream whose status throws while
 * it renders loses that session's body and no other. What the view does while the body is not on screen is `LogsBody`'s.
 */
function logsBodyOf(
  streams: LogStreams,
  session: PanelSession,
  visible: boolean,
  save: SaveRoute,
): ReactElement {
  return (
    <PlacementBoundary
      placement={`${session.plugin} logs session`}
      plugin={session.plugin}
      fallback={(retry) => <ErrorBody title="Couldn't show this session" onRetry={retry} />}
    >
      <LogsBody streams={streams} session={session} visible={visible} save={save} />
    </PlacementBoundary>
  );
}

/** The body of a session of the host's Terminal tool, in a boundary of its own so that a terminal whose view throws loses that session's body and no other (`shell/panel/terminal`). */
function terminalBodyOf(
  terminals: Terminals,
  session: PanelSession,
  visible: boolean,
): ReactElement {
  return (
    <PlacementBoundary
      placement="terminal session"
      fallback={(retry) => <ErrorBody title="Couldn't show this session" onRetry={retry} />}
    >
      {terminals.bodyOf(session, visible)}
    </PlacementBoundary>
  );
}

/** The body of the host's Ports tool, in a boundary of its own so that a body that throws loses that tool and no other (`shell/panel/ports`). */
function portsBodyOf(ports: Ports): ReactElement {
  return (
    <PlacementBoundary
      placement="ports tool"
      fallback={(retry) => <ErrorBody title="Couldn't show Ports" onRetry={retry} />}
    >
      {ports.bodyOf()}
    </PlacementBoundary>
  );
}

/** Keep one navigation context for the committed rail and document, independent of the rest of the window's renders. */
function useSidebarMenuNavigation(
  host: Host,
  plugins: PluginSource,
  authority: ExtensionAuthority | null,
  mount: SidebarMount,
  shown: PluginEntry | undefined,
  sidebarLocation: TabRoute | undefined,
  sidebarNodes: Host['nodes'],
  openView: OpenView,
  origin: NavigationOrigin,
) {
  const { placement: sidebarPlacement, scope: mountedScopeKey, group } = mount;
  const { connections: hostConnections, tabs } = host;
  const detailNavigation = useDetailMenuNavigation(tabs, authority, openView, host.notices.store);
  return useMemo<ExtensionMenuNavigation>(() => {
    /** The sidebar that is mounted for `connection`, where the window has it. */
    function mounted(connection: string | undefined) {
      if (
        !authority ||
        !sidebarPlacement ||
        mountedScopeKey === undefined ||
        (connection ?? null) !== mountedScopeKey ||
        shown?.phase !== 'ready' ||
        !sidebarLocation ||
        entryOf(plugins, shown.id) !== shown ||
        sidebarScope(shown, sidebarLocation, hostConnections?.store.getSnapshot()) !==
          mountedScopeKey
      ) {
        return undefined;
      }

      return {
        authority,
        shown,
        connection: mountedScopeKey,
        eligible: authority.eligible(sidebarPlacement),
      };
    }

    function leafOf(
      { authority, shown, connection, eligible }: NonNullable<ReturnType<typeof mounted>>,
      binding: ExtensionBinding | undefined,
    ) {
      const leaf = group?.leaves.find((candidate) => candidate.binding === binding);
      if (!binding || !leaf) {
        return undefined;
      }

      const target = leafRoute(shown, leaf, connection);
      return viewLeaf(authority, shown, target, sidebarNodes.get(shown.id), eligible)?.binding ===
        binding
        ? { binding, target }
        : undefined;
    }

    function destination(menu: ExtensionBinding, connection: string | undefined) {
      const at = mounted(connection);
      if (!at || !at.authority.point(menu.point).includes(menu)) {
        return undefined;
      }

      // An item of a bar and an item of the host's menu of a resource are the host's, and open a view of the plugin whose sidebar is mounted: the shown plugin's.
      return leafOf(
        at,
        menuDestination(
          menu,
          at.eligible,
          'sidebar',
          menu.declaration.kind === 'item' || menu.placement === 'resource-item'
            ? at.shown.id
            : undefined,
        ),
      );
    }

    function ownView(offer: string, connection: string | undefined) {
      const at = mounted(connection);
      return (
        at &&
        leafOf(
          at,
          at.eligible.find((binding) => binding.offer === offer),
        )
      );
    }

    return {
      ...detailNavigation,
      opensResource: (resource) => resourceRoute(plugins, resource) !== undefined,
      canOpenSidebar: (menu, connection) => destination(menu, connection) !== undefined,
      openSidebar(menu, connection, current) {
        const found = current() ? destination(menu, connection) : undefined;
        if (!found) {
          return false;
        }

        openView(
          found.target,
          'smart',
          'sidebar',
          () => current() && destination(menu, connection)?.binding === found.binding,
          origin,
        );
        return true;
      },
      viewsAt: (owner, connection) => (offer) => {
        if (mounted(connection)?.shown.id === owner) {
          const listed = ownView(offer, connection);
          return (
            listed && {
              route: listed.target,
              stands: () => ownView(offer, connection)?.binding === listed.binding,
            }
          );
        }

        // The sidebar on screen is not the owner's in this connection: its own is not mounted, and its conditions are not judged here.
        const entry = entryOf(plugins, owner);
        if (
          !authority ||
          entry?.phase !== 'ready' ||
          entry.contribution.sidebar.outlet === undefined
        ) {
          return undefined;
        }

        const route: ExtensionViewRoute = {
          kind: 'extension-view',
          plugin: owner,
          point: entry.contribution.sidebar.outlet,
          offer,
          ...(connection === undefined ? {} : { connection }),
        };
        const stands = () =>
          sidebarScope(entry, route, hostConnections?.store.getSnapshot()) !== undefined &&
          viewLeaf(
            authority,
            entry,
            route,
            (connection === undefined ? host.pluginScopeNodes : host.nodes).get(owner),
          ) !== undefined;
        return stands() ? { route, stands } : undefined;
      },
      openOwnPage(contributor, views, target, how, current) {
        const ignored = (why: string) => {
          console.warn(`[plugins] ${contributor}: openPage was ignored: ${why}`);
        };

        if (!current()) {
          return;
        }

        if (!host.takePress()) {
          ignored("it takes a person's press, and one press opens one view");
          return;
        }

        const page = memberOf(target, 'page');
        // The id of the offer alone, and the plugin is the calling view's: no view of another plugin can be named.
        const offer =
          typeof page === 'string' && isExtensionIdSegment(page)
            ? `${contributor}/${page}`
            : undefined;
        const found = offer === undefined ? undefined : views?.(offer);
        const asked = found && askedViewParams(found.route, memberOf(target, 'params'));
        if (offer === undefined || !found || !asked || 'problem' in asked) {
          if (offer === undefined) {
            ignored(
              "the target names no view: `page` is the id of one of the plugin's own view offers",
            );
          } else if (asked && 'problem' in asked) {
            ignored(asked.problem);
          } else {
            ignored(`no view "${offer}" is offered in this connection now`);
          }

          host.notices.store
            .forSource(contributor)
            .notify({
              severity: 'info',
              title: 'View not available',
              detail: 'That view is not available in this connection now.',
              initiator: 'user',
            });
          return;
        }

        const asKeys =
          how.newTab === true
            ? 'new'
            : dispositionOf(how.event, { platform: platformOf(navigator) });
        // A window that the app cannot open would be a press that does nothing: a new tab then.
        const disposition = asKeys === 'window' && tabs.windows === undefined ? 'new' : asKeys;
        const from = navigationOrigin(tabs.getSnapshot());
        // A link to the place the tab is at changes nothing, as a link of a page does: `openView` would take it for a person asking for the view anew.
        if (
          disposition === 'smart' &&
          from.location &&
          sameRoute(from.location.route, asked.route)
        ) {
          return;
        }

        openView(asked.route, disposition, 'link', () => current() && found.stands(), from);
      },
      canOpenOwnView: (offer, connection) => ownView(offer, connection) !== undefined,
      openOwnView(offer, connection, current) {
        const found = current() ? ownView(offer, connection) : undefined;
        if (!found) {
          return false;
        }

        openView(
          found.target,
          'smart',
          'sidebar',
          () => current() && ownView(offer, connection)?.binding === found.binding,
          origin,
        );
        return true;
      },
      tells: host.runs.tells,
      openPage(contributor, page, params, connection) {
        const entry = entryOf(plugins, contributor);
        if (entry?.phase !== 'ready' || !Object.hasOwn(entry.contribution.pages, page)) {
          return false;
        }

        // In the background: a command answers some time after it was chosen, and must not take the person to another page, which would also end the run, since the page it was chosen in would no longer be on screen.
        openView(
          {
            plugin: contributor,
            contribution: page,
            params: connection === undefined ? params : { ...params, connection },
          },
          'background',
          'menu',
        );
        return true;
      },
    };
  }, [
    authority,
    sidebarPlacement,
    mountedScopeKey,
    shown,
    sidebarLocation,
    group,
    plugins,
    hostConnections,
    sidebarNodes,
    openView,
    origin,
    detailNavigation,
    host,
    tabs,
  ]);
}

/** The runner is replaced with its store on a React effect replay. Only its dialog outlet needs the new handle. */
function WindowActionDialogs({
  actions,
  pluginName,
  names,
}: {
  readonly actions: ActionHost;
  readonly pluginName: (id: string) => string;
  readonly names: ConnectionNames;
}) {
  const runner = useSyncExternalStore(actions.subscribe, () => actions.runner);
  return <ActionDialogs runner={runner} pluginName={pluginName} names={names} />;
}

/** What the dialogs of a page say of the connection that the page is read in, or is about: those that a plugin draws have it from here. */
function PageEnvironment({
  entries,
  tabs,
  tab,
}: {
  readonly entries: readonly PluginEntry[];
  readonly tabs: TabsStore;
  readonly tab: PageTab;
}) {
  const context = useSyncExternalStore(
    tabs.subscribe,
    () => tabs.selectors.face(tabs.getSnapshot(), tab.id)?.context,
  );
  return <ConnectionInWords of={areaConnectionOf(entries, tab.location.route) ?? keyOf(context)} />;
}

/** Has the environment of the connection on screen read before anybody asks about it. */
function FollowedEnvironment({ of }: { readonly of: ConnectionKey | undefined }) {
  useEnvironment(of);
  return null;
}

function WindowProviders({
  actions,
  environments,
  pageContext,
  commands,
  navigation,
  children,
}: {
  readonly actions: ActionHost;
  readonly environments: EnvironmentSource | undefined;
  readonly pageContext: PageContextSource;
  readonly commands: () => readonly BindableCommand[];
  readonly navigation: ExtensionMenuNavigation;
  readonly children: ReactNode;
}) {
  return (
    <ActionHostContext value={actions}>
      <PageContextSourceContext value={pageContext}>
        <HostCommandsContext value={commands}>
          <ExtensionMenuNavigationContext.Provider value={navigation}>
            <EnvironmentsContext value={environments}>
              <TabAddressContext value={tabAddressOf}>{children}</TabAddressContext>
            </EnvironmentsContext>
          </ExtensionMenuNavigationContext.Provider>
        </HostCommandsContext>
      </PageContextSourceContext>
    </ActionHostContext>
  );
}

export function PluginHost({
  plugins,
  inventory,
  installed,
  pluginsOn,
  link,
  onRetry,
  onRetryInventory,
  onCloseWindow,
  onQuit,
  openSettingsWindow,
  openReportWindow,
  panel: given,
  session,
  savedNotices,
  toastDuration,
  terminals: terminalOptions,
  connections: connectionsApi,
  resourceSearch,
  activity,
  networker,
  userActivation,
  ports: portsOptions,
  windows,
  scopes,
  graph,
  pageGraph = hostPageGraph,
  pressedRuns,
  webviewNotices,
  crashNotices,
  sourceChanges,
  unreadSetups,
  earlierTabs,
  supplied,
  ranOldInterface,
  newsSlot,
  agentAccess,
  pageSharing,
  rail: arrangement,
  updates: updateClient,
  problemsService,
  sourceNeeds,
  leftOpen: leftOpenApi,
}: PluginHostProps) {
  const entries = useSyncExternalStore(plugins.subscribe, plugins.getSnapshot);
  // The one rule of the way to the first plugin, in a Home tab and in the empty window: it is known that none is installed. One that is installed and turned off is not shown, and is no reason to add another.
  const noPlugin = inventory === 'ready' && installed !== true && entries.length === 0;
  const tabLabels = useTabLabelsSetting();
  const themePreview = useThemePreview();
  const authority = useContext(ExtensionAuthorityContext);
  // As the window starts: the panels whose last start held it (`panelStarts`).
  useState(readPanelStarts);
  // A view that throws as it is taken away, with its page or its tab, takes nothing of the window.
  const around = useMemo(
    () =>
      authority
        ? (pages: ReactNode) => <ViewStays authority={authority}>{pages}</ViewStays>
        : undefined,
    [authority],
  );
  // The window's keymap is its person's bindings from the moment the window starts until it is gone: the Keyboard page and the hooks only read them.
  const keymapBindings = useInstalledKeymap();
  // Linux and Windows have no application menu to quit from: the palette and Control Q do.
  useQuitChord(onQuit);
  const [updates] = useState(() =>
    updateClient === undefined
      ? undefined
      : createUpdates(updateClient, { modalOpen: hostModalOpen }),
  );
  // Only the main window of the app owns the update dialog and its notices; a browser has one window.
  const isMainWindow = useCallback(
    async () => windows === undefined || (await windows.name()) === MAIN_WINDOW,
    [windows],
  );
  const columnLayouts = useContext(ColumnLayoutsContext);
  const pageLayouts = columnLayouts?.pages;
  const [host] = useState(() =>
    createHost(
      plugins,
      given,
      session,
      onCloseWindow,
      savedNotices,
      openSettingsWindow,
      terminalOptions,
      connectionsApi,
      activity,
      networker,
      userActivation,
      portsOptions,
      windows,
      authority,
      scopes,
      graph,
      pageGraph,
      resourceSearch,
      themePreview,
      keymapBindings,
      openReportWindow,
      toastDuration,
      updates,
      problemsService,
      pageLayouts,
      sourceNeeds,
      onQuit,
      leftOpenApi,
      columnLayouts,
    ),
  );
  const [platform] = useState(() => platformOf(navigator));
  // A link at load waits for its plugin; each distinct link opens once. Where it stands is the host's (an external store), not state of this component: opening it is the effect's whole job.
  const { tabs, frames, names, nodes, opened } = host;
  // Where the session left the person: that is no place they went to.
  const [restoredAt] = useState(() =>
    supplied === true ? undefined : pressedAt(tabs.getSnapshot()),
  );
  const {
    open: openView,
    selection,
    dialog: navigationDialog,
    userTabs,
  } = useViewNavigation(tabs, host.notices.store, host.navigation);
  // The window says how it opens a resource, for the code of a plugin that asks the runtime to (`openResource`): the same opening as a link to the resource has.
  // It finds pages from the plugins the window has now, so it is another when they change, and the links of a contributed view below are drawn again.
  const resourceLinks = useMemo(
    () =>
      createResourceLinks({
        tabs: userTabs,
        plugins: { ...plugins, getSnapshot: () => entries },
        platform,
      }),
    [userTabs, entries, plugins, platform],
  );
  useEffect(() => provideResourceOpener(resourceLinks.open), [resourceLinks]);
  useLayoutEffect(() => watchDraftOwners(plugins, tabs), [plugins, tabs]);
  useLayoutEffect(() => watchForms(tabs), [tabs]);
  useLayoutEffect(
    () =>
      watchLostDrafts((id, name) => {
        host.notices.store.notify({
          severity: 'warning',
          title: 'Typed text was lost',
          detail: name ?? entryOf(plugins, id)?.name ?? authority?.sourceName(id) ?? id,
          initiator: 'user',
        });
      }),
    [host, plugins, authority],
  );
  useLayoutEffect(() => followRunNames(host.operations, tabs), [host, tabs]);
  useLayoutEffect(() => host.actions.attach(), [host]);
  // A page applies an edit only to the record the window shows it with: the window's facts and the action host's verified record, read when the page runs it and again on every change until it is answered.
  useLayoutEffect(() => {
    const onScreen: PageApplyWindow = {
      facts: () => host.pageContext.facts(),
      record: () => host.actions.applyRecord(),
      closed: (replaced) => {
        host.notices.store.notify({
          title: 'Couldn’t apply changes',
          severity: 'error',
          initiator: 'user',
          detail: takenBackSentence(replaced),
        });
      },
      kept: (page, pluginID, connection) =>
        tabs.getSnapshot().tabs[page.tabId]?.location === page.location &&
        host.actions.connectionReady(pluginID, connection),
      subscribe: (listener) => {
        const stops = [
          tabs.subscribe(listener),
          plugins.subscribe(listener),
          host.actions.subscribe(listener),
          host.connections?.store.subscribe(listener),
        ];
        return () => {
          for (const stop of stops) {
            stop?.();
          }
        };
      },
    };
    return providePageApplyGate((pluginID, ask) => admitPageApply(onScreen, pluginID, ask));
  }, [host, tabs, plugins]);
  // The host's question of a run that the page in front made is the window's to draw, as its own runs' questions are.
  useLayoutEffect(() => {
    const shown: PageFrontWindow = {
      facts: () => host.pageContext.facts(),
      focused: () => document.visibilityState === 'visible' && document.hasFocus(),
      kept: (page) => tabs.getSnapshot().tabs[page.tabId]?.location === page.location,
      subscribe: (listener) => {
        const stops = [tabs.subscribe(listener), plugins.subscribe(listener)];
        return () => {
          for (const stop of stops) {
            stop();
          }
        };
      },
      askPage: async (item, question, page) => host.actions.runner.askPage(item, question, page),
    };
    return providePageFront((pluginID, request, signal) =>
      pageFrontOf(shown, pluginID, request, signal),
    );
  }, [host, tabs, plugins]);
  // A run that a page sent is counted on the tab on screen (as a question of it is put there): leaving that tab says that a save is on its way.
  useLayoutEffect(
    () =>
      providePageRuns((pluginID, connection) => {
        const made = host.pageContext.facts();
        if (made?.route.plugin !== pluginID || (made.connection.verified ?? '') !== connection) {
          return undefined;
        }

        const { tabId } = made.active;
        const landed = host.navigation.writing(tabId);
        return () => {
          landed();
          pageAnswered(tabId);
        };
      }),
    [host],
  );
  // A page calls its plugin with no connection only while it is one that declares it is read in none.
  useLayoutEffect(
    () =>
      provideNoConnectionGate((pluginID) => {
        const facts = host.pageContext.facts();
        return facts?.route.plugin === pluginID && readsNoConnection(facts.page);
      }),
    [host],
  );
  useLayoutEffect(() => frames.attach(), [frames]);
  useLayoutEffect(
    () =>
      authority
        ? watchViewFaces(tabs, authority, [host.connections?.store, nodes, host.pluginScopeNodes])
        : undefined,
    [tabs, authority, host, nodes],
  );
  // The connections the window knows (HM1): the scope lane's picker, Home and the palette are made from them, and a link that names no connection waits for them (below).
  const hostConnections = host.connections;
  const kept = useSomethingKept(installed === true, hostConnections);
  const railBadges = useSyncExternalStore(host.railBadges.subscribe, host.railBadges.getSnapshot);
  const knownConnections = useSyncExternalStore(
    hostConnections?.store.subscribe ?? ABSENT.subscribe,
    hostConnections?.store.getSnapshot ?? ABSENT.getSnapshot,
  );
  const ordinaryLink = link.kind === undefined ? link : undefined;
  // Ends the wait of the press whose plugin's list has not come (`whenListed`), and keeps what ends the next one's.
  const [replaceWait] = useState(() => {
    let end: (() => void) | undefined;
    return (next?: () => void): void => {
      end?.();
      end = next;
    };
  });
  const linkKey =
    link.kind === 'extension-view'
      ? addressOf(link)
      : ordinaryLink?.plugin === undefined
        ? undefined
        : JSON.stringify([
            ordinaryLink.plugin,
            ordinaryLink.page,
            ordinaryLink.connection,
            ordinaryLink.params,
          ]);
  const linkWaiting = useSyncExternalStore(
    opened.subscribe,
    () => linkKey !== undefined && opened.get('link') !== linkKey,
  );
  // A link that names no connection is read in one the window chooses (rule R4), so it waits for the list of connections: the plugin is never opened on a connection that nobody chose. A first read that failed leaves nothing to choose
  // from: the window shows what it shows with no tab (Home, with its Retry) and the link keeps waiting for a read that works, which completes it. A plugin that declares a landing (KL2) opens it for such a link, which needs no list.
  const naming =
    ordinaryLink !== undefined &&
    ordinaryLink.connection === undefined &&
    knownConnections !== undefined &&
    !hasLanding(entries, ordinaryLink.plugin);
  const unread =
    naming &&
    (!knownConnections.loaded ||
      (ordinaryLink.plugin !== undefined && isReading(knownConnections, ordinaryLink.plugin)));
  const unreadable =
    naming &&
    knownConnections.loaded &&
    knownConnections.failed &&
    knownConnections.connections.length === 0;
  // A link that waits for one plugin's list, once the others are there, holds up nothing: the window is shown, and the link opens when that list comes.
  const waiting = linkWaiting && !unreadable && !(unread && knownConnections.loaded);
  // Where the person was when the link began to wait: one who has gone elsewhere since is not taken back.
  const linkFrom = useRef<{ readonly key: string; readonly from: PressedAt } | undefined>(
    undefined,
  );
  const known =
    ordinaryLink?.plugin !== undefined && entries.some((entry) => entry.id === ordinaryLink.plugin);
  // Whether the screen has had its turn since the inventory came in: its effect hands the plugins to the store after this component's, so a link looked at in the commit the inventory
  // arrives in would find its plugin missing and be refused for good.
  const settled = useSyncExternalStore(opened.subscribe, () => opened.get('settled') === 'yes');

  useEffect(() => {
    if (linkKey === undefined) {
      linkFrom.current = undefined;
      if (opened.get('link')) {
        opened.publish('link', '');
      }

      return;
    }

    if (opened.get('link') === linkKey) {
      return;
    }

    if (link.kind === 'extension-view') {
      // Takes the place of a link that waits: that one's origin is of no later wait.
      linkFrom.current = undefined;
      opened.publish('link', linkKey);
      openView(link, 'smart', 'link');
      return;
    }

    if (link.kind !== undefined || link.plugin === undefined) {
      return;
    }

    if (!known && inventory === 'loading') {
      return;
    }

    if (!known && !settled) {
      opened.publish('settled', 'yes');
      return;
    }

    // The list is not known yet, or the first read failed: the window stays as it is, and with no tab open that is Home, which says so and offers the Retry. The link opens when a read that worked says which connection it is read in.
    if (unread || unreadable) {
      if (linkFrom.current?.key !== linkKey) {
        linkFrom.current = { key: linkKey, from: pressedAt(tabs.getSnapshot()) };
      }

      return;
    }

    opened.publish('link', linkKey);
    // What a link waited from is of that wait alone: asked for again, it opens wherever the person is by then.
    const waited = linkFrom.current;
    linkFrom.current = undefined;
    if (waited?.key === linkKey && movedOn(tabs.getSnapshot(), waited.from)) {
      return;
    }

    // A link to a plugin the host does not have is refused by the model, and the window stays as it is: it opens no page of its own.
    userTabs.open(
      {
        route: {
          plugin: link.plugin,
          contribution: link.page ?? HOME_PAGE,
          params: { ...link.params, connection: link.connection },
        },
      },
      { how: 'smart', source: 'link' },
    );
  }, [
    tabs,
    userTabs,
    opened,
    link,
    openView,
    linkKey,
    known,
    inventory,
    settled,
    unread,
    unreadable,
  ]);

  // An uninstalled plugin takes what its views wrote in the addresses of tabs, open and closed: the tabs stand, at the views' start. The code for it is asked for only where one of the routes it goes through is such an address.
  useEffect(
    () =>
      plugins.onUninstalled?.((gone) => {
        const without = (route: TabRoute): TabRoute | undefined => {
          if (
            route.kind !== 'extension-view' ||
            route.params === undefined ||
            pluginOf(route.offer) !== gone
          ) {
            return undefined;
          }

          const { params: _gone, ...view } = route;
          return view;
        };

        const { tabs: open, closed } = tabs.getSnapshot();
        if (
          [...Object.values(open), ...closed].some(({ location, history }) =>
            [location.route, ...history.entries].some((route) => without(route) !== undefined),
          )
        ) {
          void import('../../shell/core/tabs/reroute').then(({ reroute }) => {
            tabs.apply((state, context) => reroute(state, context, without));
          });
        }
      }),
    [plugins, tabs],
  );

  // The session is saved from the first commit to the last: the tabs, the panel and the Terminal's screen reader choice, one burst after each change and when the window is hidden. What the session restored
  // is what the models were made with; this only starts the saving.
  useEffect(
    () =>
      session?.attach({
        tabs,
        panel: host.panel,
        terminalScreenReader: host.terminals.screenReader,
        sets: host.sets,
      }),
    [session, tabs, host],
  );

  // What a person chose in each connection is saved from the first commit to the last, one burst after each change and when the window is hidden, in the slot of its own that the window was given (`windowScopes.ts`). What was saved is what the store was made with; this only starts the saving.
  useEffect(() => scopes?.saved.attach(), [scopes]);

  // The palette remembers the places the user goes to and keeps its list up to date while it is open, for as long as the window is on screen. Closed, it costs nothing.
  useEffect(() => host.palette.attach(), [host]);

  // What a person is about to open is warmed while the window is on screen: the palette's highlighted row is followed, and a warm-up is let go when its page opens, its plugin changes or the window goes (`createWarmup`).
  useEffect(() => host.warmup.attach(host.palette.store), [host]);

  // The tools whose bodies have code of their own are read when the panel opens, so that each is there when its tab is pressed.
  useEffect(() => {
    const { subscribeTo, getSnapshot, selectors } = host.panel;
    const preload = (open: boolean): void => {
      if (open) {
        readAhead([loadProblemsTool, loadOperationsTool]);
      }
    };

    preload(selectors.open(getSnapshot()));
    return subscribeTo(selectors.open, preload);
  }, [host]);

  // The connections stay current for as long as the window is on screen: read once, then again when the host says one changed or one started (`connections/store.ts`). Absent: nothing is read.
  useEffect(() => host.connections?.store.attach(), [host]);
  useEffect(() => host.connections?.organization?.attach(), [host]);

  // What the window's stores cached for a connection the same list drops is let go (SC1); the choice saved for it stays.
  useEffect(
    () =>
      host.connections === undefined || host.scopes === undefined
        ? undefined
        : forgetDropped(host.connections.store, host.scopes),
    [host],
  );

  // The toasts follow the window: a modal (the palette) holds them back, and a plugin that leaves or a tab that moves makes every notice ask again what its actions can do. Nothing runs while nothing changes.
  // The toasts' timers are held while a modal dialog is open: the palette, and the question a close of a running terminal asks.
  useEffect(
    () =>
      host.notices.attach({
        subscribe: (listener) => {
          const stops = [
            host.palette.store.subscribe(listener),
            host.terminals.modal.subscribe(listener),
            updates?.subscribe(listener),
          ];
          return () => {
            for (const stop of stops) {
              stop?.();
            }
          };
        },
        open: () =>
          host.palette.store.getSnapshot().open ||
          host.terminals.modal.open() ||
          updates?.getSnapshot().open === true,
      }),
    [host, updates],
  );

  // A profile that records every connection is told once, when the window sees it: "Recording connections", with Settings (`recordingNotice.ts`). A window that has no history, or a build that does not offer one, says nothing.
  useEffect(
    () =>
      graph?.offered() === true
        ? watchRecordingNotice(graph.recorded, host.notices.store, host.settings.open)
        : undefined,
    [graph, host],
  );

  // The host's webview notices (a page that stopped answering, a window that keeps crashing) go to the window's notices; the reload is this window's own.
  useEffect(
    () =>
      webviewNotices === undefined
        ? undefined
        : watchWebviewNotices(webviewNotices, host.notices.store, () => {
            window.location.reload();
          }),
    [webviewNotices, host],
  );

  // What an earlier launch left behind: the host's crash notice, once and for the window it is for.
  useEffect(
    () =>
      crashNotices === undefined ? undefined : watchCrashNotices(crashNotices, host.notices.store),
    [crashNotices, host],
  );
  useEffect(
    () =>
      sourceChanges === undefined
        ? undefined
        : watchSourceChanges(sourceChanges, host.notices.store),
    [sourceChanges, host],
  );
  useEffect(() => {
    // Loaded apart from the entry chunk: nearly every window has nothing to tell.
    if (unreadSetups !== undefined) {
      void import('./notices/unreadSetupNotice').then(async ({ tellUnreadSetups }) =>
        tellUnreadSetups(unreadSetups, host.notices.store, earlierTabs),
      );
    }
  }, [unreadSetups, earlierTabs, host]);

  // Saved rules that refuse agents, once: a person who did not choose it on the connection they see is told where to look.
  useEffect(
    () =>
      agentAccess === undefined
        ? undefined
        : watchAgentAccessNotice(agentAccess, host.notices.store, host.settings.open),
    [agentAccess, host],
  );

  // A host list that cannot be read takes Delete away; the window says so, with a Retry.
  useEffect(() => watchHostCatalogFailure(host.actions, host.notices.store), [host]);

  // Where the window is, read once: the tab on screen, its visit and its location, as every other reader of the page on screen has them. A change of the tab's own title or flags is not a change of this.
  const place = useSyncExternalStore(tabs.subscribe, () => activePlaceIn(tabs));
  const { location, tabId: activeId, visit: activeVisit } = place;
  // With the last page of a connection closed the window is still there: its sidebar is that of the plugin's first page in it, with nothing marked, until a tab is shown.
  const left = useSyncExternalStore(tabs.subscribe, () => tabs.getSnapshot().left);
  const vacant = left ?? (newTabPlace(location?.route) && location?.route);
  const emptied = useMemo(
    () => emptiedIn(entries, vacant, knownConnections),
    [entries, vacant, knownConnections],
  );
  const route = emptied ?? location?.route;
  const rail = railOf(entries);
  const failed = failedOf(entries);

  // Until every plugin has settled once there is no rail to list: an entry drawn before a plugin that registers late and sorts first would be pushed down by it. The rail waits (`held`), reserved empty, and comes all at
  // once with the sidebar; after that a plugin that loads again (a retry) takes nothing away. State kept from the render before.
  // The host's order of the rail is waited for too: an entry drawn before it came would move when it did.
  const coming =
    inventory === 'loading' ||
    arrangement?.status === 'loading' ||
    entries.some((entry) => entry.phase === 'loading') ||
    waiting;
  const [settledOnce, setSettledOnce] = useState(false);
  if (!settledOnce && !coming) {
    setSettledOnce(true);
  }

  const held = !settledOnce;
  const hidden = arrangement?.hidden ?? NO_HIDDEN;
  // The sidebar is the one of the page on screen, for as long as its plugin has one: none with no tab, on a page of the host and beside a plugin that is not ready.
  const shown = held
    ? undefined
    : entries.find(
        (candidate): candidate is ReadyEntry =>
          candidate.id === route?.plugin && candidate.phase === 'ready',
      );
  const sidebarLocation = shown === undefined ? undefined : route;
  // A list over several connections is the host's own page: no hook of the plugin is called for it, and what is contributed in a connection has none to be in.
  const together = useSyncExternalStore(host.together?.sets.subscribe ?? ABSENT.subscribe, () =>
    host.together?.sets.get(togetherOf(route)),
  );

  // The connection the route of the page on screen names, as the window's facts of the page have it (`PageFacts.connection`). Read in the render the change of the tab on screen already causes: it adds no subscription and no commit.
  const namedOnScreen = host.pageContext.facts()?.connection.readIn;
  useLayoutEffect(() => {
    // What the session brought back is no opening: the person has gone nowhere yet.
    if (
      route !== undefined &&
      namedOnScreen !== undefined &&
      (restoredAt === undefined || movedOn(tabs.getSnapshot(), restoredAt))
    ) {
      // An opening that could not be noted costs the person nothing now.
      host.connections?.organization?.opened(route.plugin, namedOnScreen).catch(() => undefined);
    }
  }, [route, namedOnScreen, host, tabs, restoredAt]);
  const ownHistory =
    route?.kind === 'extension-view' && activeId !== null
      ? tabs.getSnapshot().tabs[activeId]?.history
      : undefined;
  const railRoute = sidebarPageRoute(shown, sidebarLocation, ownHistory);
  const railConnection = railRoute && connectionOf(railRoute);
  // The sidebar of a page read in no connection (KL5), by the page of the route the sidebar's hook is called for: what the hook answers for it is a navigator and not a list of the plugin's pages, so it is kept apart (`pluginScopeNodes`, which the palette does not list pages from),
  // and the panel handle the hook is given has no connection, as a page's has none.
  const bare =
    sidebarLocation?.kind === 'extension-view'
      ? sidebarLocation.connection === undefined
      : readsNoConnection(
          shown?.phase === 'ready' && railRoute !== undefined
            ? shown.contribution.pages[pageOf(shown.contribution, railRoute)]
            : undefined,
        );
  const sidebarNodes = bare ? host.pluginScopeNodes : nodes;
  const key = route === undefined ? undefined : routeKey(route);
  const frame = useSyncExternalStore(frames.subscribe, () =>
    key === undefined ? undefined : frames.get(key),
  );
  // The quick view the page of the tab on screen shows (LH4c): the shell draws it in its right region, labelled by its title, and asks `close` when the person closes it or the window is too narrow. One object for as long as it is the same record.
  const quick = useSyncExternalStore(host.inspectors.subscribe, () =>
    activeId === null ? undefined : host.inspectors.get(activeId),
  );
  const inspector = useMemo<ShellInspector | undefined>(
    () =>
      quick === undefined
        ? undefined
        : {
            label: quick.record.panel.title,
            content: <QuickView view={quick} />,
            onClose: quick.close,
          },
    [quick],
  );
  const published = useSyncExternalStore(sidebarNodes.subscribe, () =>
    shown === undefined ? undefined : sidebarNodes.get(shown.id),
  );
  // A different rail owner gets a different lease holder in useSidebarMount, even with the same active document.
  const origin = useMemo(
    () => ({ id: activeId, location, visit: activeVisit }),
    [activeId, location, activeVisit],
  );
  const mount = useSidebarMount(
    authority,
    inventory === 'ready' ? shown : undefined,
    together === undefined ? sidebarLocation : undefined,
    knownConnections,
    published,
    origin,
  );
  const menuNavigation = useSidebarMenuNavigation(
    host,
    plugins,
    authority,
    mount,
    shown,
    sidebarLocation,
    sidebarNodes,
    openView,
    origin,
  );
  // The bars' items: what plugins offer at the host's points and what the host itself says, kept by one controller for the window (placements/items.ts) and drawn by the shell through the bindings. The code that does it is read after the first paint, and only for a bar that has
  // something to arrange (placements/useChromeBindings.ts); a window with no extension authority, no layout store or no host items has bars as they were.
  const layouts = useContext(ColumnLayoutsContext);
  const hostItems = useChromeItems();
  const chrome = useChromeBindings({
    authority,
    layouts,
    hostItems,
    tabs,
    notices: host.notices.store,
    plugins,
    navigation: menuNavigation,
  });
  // The palette lists Customize layout for the bars once they are drawn: the one way by keyboard to the list of a bar whose items are all hidden.
  useEffect(() => {
    host.palette.seat(chrome);
    return () => {
      host.palette.seat(undefined);
    };
  }, [host, chrome]);
  // A tree of a connection that is not listed is the plugin's skeleton: no hook of the plugin is called for it.
  const verifiedTree =
    together !== undefined
      ? false
      : sidebarLocation?.kind !== 'extension-view'
        ? railRoute === undefined ||
          resolveConnection(
            railRoute,
            shown?.phase === 'ready'
              ? shown.contribution.pages[pageOf(shown.contribution, railRoute)]
              : undefined,
            knownConnections,
          ).kind !== 'gone'
        : shown?.phase === 'ready' &&
          sidebarScope(shown, sidebarLocation, knownConnections) !== undefined;
  // Whether the trees are read in a connection, so that an object an entry names is one of it: not on a page that is read in none, nor where a route names none and the plugin has several. A plugin with none has nowhere else to look.
  const bound =
    !bare &&
    (railConnection !== undefined ||
      !knownConnections?.connections.some((row) => row.plugin === shown?.id));
  // On a page that is read in no connection (the landing) the sidebar of a plugin with a hook is what the hook answers for the page, with no skeleton under it (KL5). A plugin with no hook has its declared entries that need no connection, as a further tree has.
  const contributed = shown?.phase === 'ready' ? shown.contribution : undefined;
  const mainNodes = useMemo(() => {
    if (contributed === undefined) {
      return [];
    }

    const { nodes: declared, useNodes } = contributed.sidebar;
    const skeleton = !bare
      ? declared
      : useNodes === undefined
        ? unconnected(declared, contributed.pages)
        : [];
    return together === undefined
      ? openable((verifiedTree ? published : undefined) ?? skeleton, contributed.pages, bound)
      : severalNodes(together.plugin, declared, contributed.pages);
  }, [contributed, verifiedTree, published, bare, bound, together]);
  const togetherLane = useWindowTogetherLane(
    host,
    together,
    shown?.phase === 'ready' ? shown : undefined,
    route,
    knownConnections,
  );
  const mountedScope: FrameV1['scope'] =
    route?.kind === 'extension-view' && route.connection !== undefined
      ? [
          {
            label: 'Connection',
            role: 'connection',
            icon: 'server',
            text:
              labelIn(knownConnections?.connections ?? [], route.plugin, route.connection) ??
              'Choose connection',
          },
        ]
      : undefined;

  // The name the host gave the connection the page on screen is read in is the one the lane says, whatever the page published (LH3b). The window is drawn again for every change of the list (`knownConnections`).
  const hostName =
    route === undefined || namedOnScreen === undefined
      ? undefined
      : host.names.named(route.plugin, namedOnScreen);
  // The face a plugin placed for a dimension it declared is the control of the connection the page on screen is read in (SC1): its text is what is chosen, its picker lists what the plugin's backend says the dimension has, and a choice is the connection's in this window. A page that is read in no
  // connection, a plugin that declares no dimension and a window that keeps no choice make none, and the face stays the text the plugin wrote.
  const onScreen =
    route === undefined || route.kind === 'extension-view'
      ? undefined
      : entries.find((candidate) => candidate.id === route.plugin);
  // The connection the page on screen is read in, for what is chosen in it: the window's one answer for it (`PageFacts.connection.readIn`), none for a view and none for a page that is read in no connection.
  // It follows the window's list of connections, and is a string or nothing, so a change of the list that leaves it as it was draws nothing again.
  const onScreenRoute = route === undefined || route.kind === 'extension-view' ? undefined : route;
  const readIn = useSyncExternalStore(hostConnections?.store.subscribe ?? ABSENT.subscribe, () => {
    const facts = host.pageContext.facts();
    return facts === undefined || facts.route.kind === 'extension-view'
      ? undefined
      : facts.connection.readIn;
  });
  const readsNone =
    onScreen?.phase === 'ready' &&
    onScreenRoute !== undefined &&
    readsNoConnection(onScreen.contribution.pages[pageOf(onScreen.contribution, onScreenRoute)]);
  const controls = useScopeControls(
    host.scopes,
    onScreen?.id,
    readsNone ? undefined : readIn,
    onScreen?.phase === 'ready' ? onScreen.contribution.scopes : undefined,
    host.notices.store,
  );
  const pendingKey = useSyncExternalStore(
    hostConnections?.actions.pending.subscribe ?? ABSENT.subscribe,
    () => (activeId === null ? undefined : hostConnections?.actions.pending.of(activeId)),
  );
  // Who keeps what the person says of the connections of the plugin on screen, once the host has said it.
  const cardsOf = useSyncExternalStore(
    hostConnections?.organization?.subscribe ?? ABSENT.subscribe,
    () => (route === undefined ? undefined : hostConnections?.cards?.where(route.plugin)),
  );
  // The scope lane of the page on screen, with its connection face made a control (HM1): the picker is the host's, made from the state of the plugin's connections, and what it chooses is the tab's change of connection (`actions.switchTab`).
  const laneKey = namedOnScreen ?? readIn;
  const lane =
    together !== undefined
      ? togetherLane
      : emptied === undefined
        ? laneFor(
            route?.kind === 'extension-view' ? mountedScope : frame?.scope,
            hostConnections === undefined ||
              knownConnections === undefined ||
              route === undefined ||
              activeId === null
              ? undefined
              : (face) =>
                  pickerOf({
                    plugin: route.plugin,
                    connections: knownConnections.connections,
                    named: namedOnScreen,
                    pending: pendingKey,
                    text: face.text.trim() === '' ? undefined : face.text,
                    icon: face.icon,
                    onOpen: () => {
                      void hostConnections.store.refresh();
                    },
                    onChoose: (key) => {
                      const now = tabs.getSnapshot();
                      if (
                        (route.kind === 'extension-view' ||
                          now.tabs[activeId]?.location.route.kind === 'extension-view') &&
                        staleOrigin(now, origin)
                      ) {
                        return;
                      }

                      // The list the choice is made in, which says itself why a start failed: no other that is open does.
                      const list = document.querySelector('[data-ov-scope-picker="popup"]');
                      void hostConnections.actions.switchTab(
                        activeId,
                        key,
                        () => list?.isConnected === true,
                      );
                    },
                    onDisconnect: (key) => {
                      hostConnections.disconnect?.(route.plugin, key);
                    },
                    onSignIn: (key) => {
                      void hostConnections.store.startOver(route.plugin, key);
                    },
                    onCancel: (key) => {
                      void hostConnections.store.cancel(route.plugin, key);
                    },
                    onEdit:
                      hostConnections.identity === undefined
                        ? undefined
                        : (key) => {
                            hostConnections.identity?.open(route.plugin, key);
                          },
                    edit:
                      cardsOf === undefined
                        ? undefined
                        : cardsOf === 'here'
                          ? {
                              label: 'Edit details…',
                              run: (key) => {
                                hostConnections.cards?.edit(route.plugin, key);
                              },
                            }
                          : {
                              label: `Edit in ${onScreen?.name ?? route.plugin}`,
                              run: () => {
                                const home = host.contributions.home?.(route.plugin);
                                if (home !== undefined) {
                                  tabs.open(
                                    { route: home },
                                    { how: 'smart', source: 'connection' },
                                  );
                                }
                              },
                            },
                  }),
            route === undefined || laneKey === undefined
              ? undefined
              : {
                  name: hostName,
                  identity: connectionIdentity({
                    plugin: route.plugin,
                    key: laneKey,
                    name: hostName ?? '',
                  }),
                },
            controls,
          )
        : undefined;
  // The values of each dimension whose control the lane on screen draws are followed while it is drawn (SC1, S5b): the host says when the plugin's backend lists them otherwise, so a picker that is open, and what a chosen value that is gone says, follow it with no
  // timer. A connection that is not connected is not followed (its backend refuses a watch, and a watch is asked again when the connection is connected); a window with no list of connections follows whatever is drawn. What the page on screen draws a control of is
  // known once it has published its frame, which is after its first draw: until then nothing is said of it (`useScopeFollow`), and a view of another plugin draws none.
  const scopePlugin = onScreen?.id;
  const scopeIn = readsNone ? undefined : readIn;
  const scopeDrawn =
    route?.kind === 'extension-view'
      ? []
      : frame === undefined
        ? undefined
        : (lane?.flatMap((face) =>
            face.dimension !== undefined && face.picker !== undefined ? [face.dimension] : [],
          ) ?? []);
  const scopeConnected =
    knownConnections === undefined ||
    knownConnections.connections.some(
      (row) => row.plugin === scopePlugin && row.key === scopeIn && row.state === 'connected',
    );
  useScopeFollow(
    host.scopes?.values,
    scopePlugin,
    scopeConnected ? scopeIn : undefined,
    scopeDrawn,
  );

  // What the entry opens (KL5): the page its id names, as it always did, or the page and the parameters it names, or one of the plugin's connections. It is read among what the sidebar draws: what the hook answered, else the skeleton.
  const targetOf = (id: string, pane: string | undefined): LeafTarget | undefined => {
    const leaf = leafOf(
      pane === undefined ? mainNodes : (panes.find((one) => one.id === pane)?.nodes ?? []),
      id,
    );
    const read = leaf && readTarget(leaf);
    if ((!read || !('target' in read)) && id.startsWith(VIEW_NODE_PREFIX)) {
      return undefined;
    }

    return read && 'target' in read
      ? read.target
      : { kind: 'page' as const, page: id, params: NO_PARAMS };
  };

  // The route an entry that opens a page opens: the page and its parameters, in the connection the entry names, else the one of the page on screen (`complete`).
  const pageRouteOf = (
    plugin: string,
    { page, params, connection }: Extract<LeafTarget, { readonly kind: 'page' }>,
  ): Route => ({
    plugin,
    contribution: page,
    params: connection === undefined ? params : { ...params, connection },
  });

  const choose = (id: string, event: ModifierEvent | undefined, pane?: string): void => {
    if (shown === undefined) {
      return;
    }

    const extension =
      pane === undefined || isPluginTree(pane)
        ? mount.listed?.leaves.find((leaf) => leaf.node.id === id)
        : undefined;
    if (extension) {
      const { placement, scope } = mount;
      if (!authority || !placement || scope === undefined || !sidebarLocation) {
        return;
      }

      const target = leafRoute(shown, extension, scope);
      openView(
        target,
        dispositionOf(event, { platform }),
        'sidebar',
        () => {
          if (
            entryOf(plugins, shown.id) !== shown ||
            sidebarScope(shown, sidebarLocation, hostConnections?.store.getSnapshot()) !== scope
          ) {
            return false;
          }

          const eligible = authority.eligible(placement);
          return (
            eligible.includes(extension.binding) &&
            viewLeaf(authority, shown, target, sidebarNodes.get(shown.id), eligible)?.binding ===
              extension.binding
          );
        },
        origin,
      );
      return;
    }

    const target = targetOf(id, pane);
    if (target === undefined) {
      return;
    }

    if (target.kind === 'connection') {
      // As Home's rows and the palette open one: the host starts the connection first, and a start that fails or an open the window refuses is told in a notice. The modifiers of the click pick the tab as they do for a page.
      host.openers.sidebar({ kind: 'connection', plugin: shown.id, connection: target.key }, event);
      return;
    }

    userTabs.open(
      { route: pageRouteOf(shown.id, target) },
      { how: dispositionOf(event, { platform }), source: 'sidebar' },
    );
  };

  // A command of a pane's header: the page it names opens as an entry's does, or the plugin's own function runs.
  const onPaneAction = (pane: string, id: string, event: ModifierEvent | undefined): void => {
    const action =
      shown === undefined ? undefined : host.panes.command(paneKey(shown.id, pane), id);
    if (shown === undefined || action === undefined) {
      return;
    }

    if (action.page === undefined) {
      action.onSelect();
    } else {
      userTabs.open(
        {
          route: pageRouteOf(shown.id, {
            kind: 'page',
            page: action.page,
            params: action.params ?? NO_PARAMS,
            ...(action.connection === undefined ? {} : { connection: action.connection }),
          }),
        },
        { how: dispositionOf(event, { platform }), source: 'sidebar' },
      );
    }
  };

  // The pointer rests on an entry of the sidebar, or the focus is on one (`on`), or neither is any more (`off`): the page the entry opens is warmed (`createWarmup`). The tree says which of the two it was: the pointer's wait is the shorter of the two, and the two
  // are intents of their own, so that the pointer that leaves does not end the one of the focus that stays. An entry of a view of an extension, a connection or a group opens no page of the plugin.
  const onSidebarIntent = (
    id: string,
    phase: 'on' | 'off',
    source: 'pointer' | 'focus',
    pane?: string,
  ): void => {
    let route: Route | undefined;
    if (
      phase === 'on' &&
      shown !== undefined &&
      ((pane !== undefined && !isPluginTree(pane)) ||
        !mount.listed?.leaves.some((leaf) => leaf.node.id === id))
    ) {
      const target = targetOf(id, pane);
      route = target?.kind === 'page' ? pageRouteOf(shown.id, target) : undefined;
    }

    host.warmup.intent(`sidebar:${pane ?? ''}:${id}:${source}`, route, source);
  };

  // An open that names no connection waits for the list of connections when it has not come back (rule R4): the plugin is never opened on a connection nobody chose, and a press that comes first is answered when the list is known. A plugin that
  // declares a landing (KL2) opens it with no list: the landing is what it opens, and says itself that it is reading the connections.
  // This is the one place such a press waits, so it is told where it was made (`follow`). A press whose person went elsewhere meanwhile is dropped, and of the presses that wait only the last opens. One that opens `behind` asks for no screen: it opens wherever the person is, and none takes its place.
  const whenListed = (plugin: string, run: (follow: PressedAt) => void, behind = false): void => {
    const store = hostConnections?.store;
    const isListed = (state: ConnectionsState): boolean =>
      state.loaded && !isReading(state, plugin);
    const follow = pressedAt(tabs.getSnapshot());
    if (!behind) {
      replaceWait();
    }

    if (store === undefined || isListed(store.getSnapshot()) || hasLanding(entries, plugin)) {
      run(follow);
      return;
    }

    const stop = store.subscribe(() => {
      if (isListed(store.getSnapshot())) {
        stop();
        if (behind || !movedOn(tabs.getSnapshot(), follow)) {
          run(follow);
        }
      }
    });
    if (!behind) {
      replaceWait(stop);
    }
  };

  const newTab = (after?: TabId): void => {
    openNewTab(tabs, plugins, after);
  };

  const open = (plugin: string): void => {
    const home = host.contributions.home?.(plugin);
    if (home !== undefined) {
      whenListed(plugin, (follow) => {
        tabs.open({ route: home }, { how: 'smart', source: 'home', follow });
      });
    }
  };

  // Home's rows: a plugin opens at its first page. A plugin with two or more connections and none used opens Home (`contributions.ts`, `complete`): when Home is already what is on screen that would change nothing, so the person is taken to the
  // plugin's connections instead, which is what the row was for, and told so; when the connections could not be read there is nothing to take them to, and they are told that.
  const openPlugin = (plugin: string, event: ModifierEvent | undefined): void => {
    const input = host.contributions.home?.(plugin);
    const home = input === undefined ? undefined : normaliseRoute(input);
    if (home === undefined) {
      return;
    }

    const how = dispositionOf(event, { platform });
    whenListed(
      plugin,
      (follow) => {
        const target = host.contributions.complete?.(home, { from: route, source: 'home' }) ?? home;
        if (
          target.plugin === HOST_PLUGIN &&
          route?.kind !== 'extension-view' &&
          route?.plugin === HOST_PLUGIN &&
          route.contribution === HOME_PAGE_ID
        ) {
          if (movedOn(tabs.getSnapshot(), follow)) {
            return;
          }

          const name = entries.find((candidate) => candidate.id === plugin)?.name ?? plugin;
          const listed = hostConnections?.store.getSnapshot();
          if (listed?.failed === true && listed.connections.length === 0) {
            host.notices.announcer.polite.announce(`The connections of ${name} could not be read.`);
          } else {
            showApp(plugin);
            host.notices.announcer.polite.announce(`Choose one of the connections of ${name}.`);
          }

          return;
        }

        tabs.open({ route: home }, { how, source: 'home', follow });
      },
      how === 'background',
    );
  };

  // Choosing an entry of the rail goes to that app: the tab of it that was used last, else the page it opens with. The rail and the sidebar then follow the tab.
  const selectRail = (id: string): void => {
    const target = railTarget(tabs.getSnapshot(), id);
    if (target.kind === 'tab') {
      tabs.activate(target.id);
    } else if (target.kind === 'landing') {
      openPlugin(id, undefined);
    }
  };

  const browsePlugins = (): void => {
    userTabs.open(
      { route: { ...PLUGINS_ROUTE, params: { source: 'registry' } } },
      { how: 'smart', source: 'home' },
    );
  };

  // An entry of the rail's bottom group opens its host page, as the palette's command does: a singleton is shown where it is open.
  const selectRailFooter = (id: string): void => {
    const page = railPages().find((candidate) => candidate.id === id);
    const opened = page === undefined ? undefined : openHostPage(userTabs, page, 'rail');
    if (opened?.status === 'refused') {
      host.notices.announcer.polite.announce(opened.message);
    }
  };

  // The new frame has no rail: the ways of the rail are a menu there.
  const homeMenu = (): readonly MenuItem[] => [
    {
      kind: 'group',
      id: 'apps',
      label: 'Apps',
      items: listedOf(rail, failed).map(({ id, label, icon, brand }): MenuItem => ({
        kind: 'action',
        id: `app:${id}`,
        label,
        icon,
        brand,
        onSelect: () => {
          selectRail(id);
        },
      })),
    },
    {
      kind: 'group',
      id: 'pages',
      label: 'Pages',
      items: [
        ...(host.palette.windowCommands?.items ?? [])
          .filter(({ id }) => id !== 'host.home')
          .map(({ id, title, icon }): MenuItem => ({
            kind: 'action',
            id,
            label: title,
            icon,
            onSelect: () => {
              host.palette.windowCommands?.run(id);
            },
          })),
        ...railPages().map(({ id, title, icon }): MenuItem => ({
          kind: 'action',
          id: `page:${id}`,
          label: title,
          icon,
          onSelect: () => {
            selectRailFooter(id);
          },
        })),
      ],
    },
  ];
  const [places] = useState(() =>
    NEW_FRAME
      ? createPlaces({
          tabs: userTabs,
          plugins,
          connections: hostConnections?.store,
          organization: hostConnections?.organization,
          environments: hostConnections?.environments,
          folders: hostConnections?.folders,
          panel: host.panel,
          open: (plugin, connection, apart) => {
            if (apart) {
              void hostConnections?.actions.go(plugin, connection, {
                how: 'new',
                source: 'places',
              });
            } else {
              host.openers.sidebar({ kind: 'connection', plugin, connection }, undefined);
            }
          },
          several: host.together?.places,
          home: () => {
            userTabs.open({ route: HOME_ROUTE }, { how: 'smart', source: 'home' });
          },
          itemsOf: (place) =>
            placeMenu(
              {
                tabs: userTabs,
                connections: hostConnections,
                verbs: host.verbs,
                appName: (plugin) => entryOf(plugins, plugin)?.name ?? plugin,
              },
              place,
            ),
        })
      : undefined,
  );

  const cardUnloaded = useCallback((): void => {
    host.notices.store.notify({
      severity: 'error',
      title: 'The details did not open',
      detail: 'Open it again to retry.',
      initiator: 'user',
    });
  }, [host]);
  // The panel. What each plugin that is ready brings to it is registered in a layout effect, in the commit the plugin turned ready in, so a tool does not arrive a frame after the interface it
  // belongs to; a plugin that goes away takes its tools and sessions with it in the same transaction (PO1).
  const { panel, logs, terminals, ports, panelHosts } = host;
  // The Logs tool is the host's: it is in the strip whatever the plugins are (the sessions that plugins open in it show when their plugin is ready). Registered before the plugins are, in the
  // first layout effect, so the strip is never drawn without it; registering it again changes nothing.
  useLayoutEffect(() => {
    panel.registerTool(LOGS_TOOL);
    panel.registerTool(TERMINAL_TOOL);
    // Ports, Problems and Operations are the host's tools too (ch16 S114): singletons, in the strip whatever the plugins are, between and after Terminal and Logs by their orders.
    panel.registerTool(PORTS_TOOL);
    panel.registerTool(PROBLEMS_TOOL);
    panel.registerTool(OPERATIONS_TOOL);
  }, [panel]);
  useLayoutEffect(() => {
    panel.syncPlugins(panelPluginsOf(entries));
  }, [panel, entries]);
  // The feeds of the Logs sessions belong to the host from the moment a plugin hands over a target: they are released with the session, with the plugin, and with the window.
  useEffect(() => logs.attach(), [logs]);
  // The terminals are the host's too: each process is released with its session, with its plugin, and with the window.
  useEffect(() => terminals.attach(), [terminals]);
  const unsavedTextSize = useContext(TextSizeFailures);
  useEffect(() => {
    if (unsavedTextSize > 0) {
      host.notices.store.notify({
        severity: 'warning',
        title: TEXT_SIZE_UNSAVED,
        initiator: 'user',
      });
    }
  }, [unsavedTextSize, host]);
  // The menu bar dims Back and Forward by what the window in front says of itself (`backend/menus/history.go`).
  useEffect(() => {
    if (windows === undefined) {
      return undefined;
    }

    let told: string | undefined;
    const tell = () => {
      const history = { back: tabs.canBack(), forward: tabs.canForward() };
      const now = JSON.stringify(history);
      if (now !== told) {
        told = now;
        windows.emit(HISTORY_EVENT, history).catch((error: unknown) => {
          console.warn('[window] the menu was not told where this window can go', error);
        });
      }
    };

    tell();
    return tabs.subscribe(tell);
  }, [windows, tabs]);
  // A native menu's command bypasses keyboard routing. The host sends it to the window it was chosen in alone, which may not say it has the focus: the menu bar can hold it. Nothing runs behind a workspace modal. The zoom items are `TextZoom`'s.
  useEffect(
    () =>
      windows?.on('menu/command', (id) => {
        if (
          typeof id !== 'string' ||
          id.startsWith('host.view.zoom') ||
          host.palette.store.getSnapshot().open ||
          host.terminals.modal.open() ||
          updates?.getSnapshot().open === true ||
          host.settings.getSnapshot().open ||
          host.actions.runner.getSnapshot() !== null
        ) {
          return;
        }

        const direction =
          id === 'host.tab.back' ? 'back' : id === 'host.tab.forward' ? 'forward' : undefined;
        if (direction !== undefined && canStep(tabs, direction)) {
          stepHistory(tabs, direction);
          return;
        }

        void Promise.resolve(host.palette.run({ id })).then((outcome) => {
          if (typeof outcome === 'object' && outcome.ok === false) {
            host.notices.announcer.polite.announce(outcome.reason ?? 'It could not run.');
          }
        });
      }),
    [windows, host, updates, tabs],
  );
  useEffect(() => {
    if (windows === undefined) {
      return;
    }

    let listening = true;
    const stop = windows.on(OPEN_WORKSPACE_PAGE_EVENT, (page) => {
      if (!isWorkspacePage(page)) {
        return;
      }

      void windows
        .name()
        .then((name) => {
          if (listening && name === MAIN_WINDOW) {
            host.settings.openPage?.(page);
          }
        })
        .catch((error: unknown) => {
          console.error(
            '[plugins] could not identify the workspace for a page that Settings asked for',
            error,
          );
        });
    });
    return () => {
      listening = false;
      stop();
    };
  }, [windows, host]);
  // What the two tools list is read from the producers the window already holds, and kept true by their events for as long as the window is on screen (`panelTools.ts`).
  useEffect(
    () =>
      attachPanelTools({
        plugins,
        connections: host.connections?.store,
        feed: host.feed,
        problems: host.problems,
        operations: host.operations,
        resolve: host.resolve,
        extensions: authority ?? undefined,
        actions: host.actions,
        problemActionOwners: host.problemActionOwners,
      }),
    [plugins, host, authority],
  );
  // The toasts of runs follow the operations, which the effect above attached.
  useEffect(() => host.runs.attach(), [host]);
  useEffect(
    () =>
      readTextsOnOpen(host.notices.centre, host.panel, () => {
        host.feed.readTexts?.();
      }),
    [host],
  );
  useEffect(
    () =>
      pressedRuns === undefined
        ? undefined
        : followPresses(pressedRuns, (id) => {
            host.tabs.open(
              {
                route: {
                  plugin: HOST_PLUGIN,
                  contribution: OPERATIONS_PAGE,
                  params: id === undefined ? {} : { id },
                },
              },
              { how: 'smart', source: 'notification' },
            );
          }),
    [host, pressedRuns],
  );
  // The overlay's chord, from anywhere in the window but over a modal: what it comes to is said to the window's live region.
  const slotGuards = useMemo(
    () => ({
      blocked: () =>
        host.palette.store.getSnapshot().open ||
        host.terminals.modal.open() ||
        host.settings.getSnapshot().open ||
        updates?.getSnapshot().open === true,
      say: host.notices.announcer.polite.announce,
    }),
    [host, updates],
  );
  useSlotsChord(host.slots, slotGuards);
  const pluginGone = (id: string) =>
    pluginsOn !== undefined && id !== ACTIONS_HOST && !pluginsOn.has(id);
  useActionChords(
    host.actions,
    (id) => {
      void Promise.resolve(host.palette.run({ id })).then((outcome) => {
        if (typeof outcome === 'object' && outcome.ok === false) {
          host.notices.announcer.polite.announce(outcome.reason ?? 'It could not run.');
        }
      });
    },
    pluginGone,
  );
  // The chord router gives focused terminal clearing priority over the palette.
  useLayoutEffect(() => terminals.takeKeys(), [terminals]);
  const bindings = useMemo<PanelBindings>(
    () => ({
      store: terminals.store,
      terminalMenu: host.terminalMenu?.open,
      terminalSlot: host.terminalMenu?.slot,
      terminalMenuContent: host.terminalMenu && <TerminalMenuContent menu={host.terminalMenu} />,
      renderBody: (session, visible) => {
        if (session.tool === TERMINAL_TOOL_ID) {
          return terminalBodyOf(terminals, session, visible);
        }

        return session.tool === LOGS_TOOL_ID
          ? logsBodyOf(logs, session, visible, host.logSave)
          : panelBodyOf(entries, session, visible);
      },
      // The Logs card is the host's, completed member by member by what the plugin says for the sessions it opens there (`panel.sessions.logs.card`): the plugin's words win over the host's.
      cardOf: (session) => {
        if (session.tool === TERMINAL_TOOL_ID) {
          return terminals.cardOf(session);
        }

        const given = cardOfSession(entries, session);
        if (session.tool !== LOGS_TOOL_ID) {
          return given;
        }

        const record = logs.recordOf(session.id);
        return completeLogCard(
          logCardOf(session, record),
          given,
          summaryFact(record?.snapshot.summary),
        );
      },
      emptyOf: (toolId) => {
        if (toolId === TERMINAL_TOOL_ID) {
          return terminals.empty;
        }

        return toolId === LOGS_TOOL_ID ? LOGS_EMPTY : undefined;
      },
      // Ports, Problems and Operations have no sessions (S114): the host draws their bodies, only while the tool is on screen, each in a boundary of its own so a body that throws loses that tool and no other.
      renderTool: (toolId) => {
        if (toolId === PORTS_TOOL_ID) {
          return portsBodyOf(ports);
        }

        if (toolId === PROBLEMS_TOOL_ID) {
          return (
            <PartBoundary
              placement="problems tool"
              fallback={(retry) => <ErrorBody title="Couldn't show Problems" onRetry={retry} />}
            >
              <ProblemsTool
                problems={host.problems}
                open={host.openers.problems}
                connections={host.connections}
              />
            </PartBoundary>
          );
        }

        return toolId === OPERATIONS_TOOL_ID ? (
          <PartBoundary
            placement="operations tool"
            fallback={(retry) => (
              <ErrorBody title={`Couldn't show ${OPERATIONS_WORDS.name}`} onRetry={retry} />
            )}
          >
            <OperationsTool
              operations={host.operations}
              open={host.openers.operations}
              finding={host.operationsPage.finding}
              leftOpen={host.operationsPage.leftOpen}
            />
          </PartBoundary>
        ) : undefined;
      },
      badges: host.toolBadges,
      marks: terminals.marks,
      newSessionOf: (toolId) => {
        if (toolId === TERMINAL_TOOL_ID) {
          return terminals.newSession;
        }

        return newSessionOf(entries, toolId, (input) => {
          const opened = panel.openSession(input);
          if (opened.status === 'refused') {
            console.warn(`[panel] a session was refused: ${opened.message}`);
          }
        });
      },
      stopOf: (id) => terminals.sessions.stopOf(id) ?? logs.stopOf(id),
      linkOf: (route) => ({
        href: routeAddressOf(route),
        open: (activation) => {
          // The model's answer is not the card's to report: a refusal changes nothing, and the card closes on the click either way.
          userTabs.open(
            { route },
            { how: dispositionOf(activation, { platform }), source: 'panel' },
          );
        },
      }),
    }),
    [panel, logs, terminals, ports, entries, userTabs, platform, host],
  );

  const paneHooks = (tree?: string): SidebarHookProps | undefined =>
    shown === undefined || railRoute === undefined
      ? undefined
      : {
          plugin: shown.id,
          route: railRoute,
          open: host.sidebarOpen,
          tree,
          panelHost: panelHosts(shown.id, bare ? undefined : railConnection, shown),
          graph: host.graphs.page(shown.id),
          connections: host.connectionsHosts(shown.id),
          selection: host.scopes?.selection,
          dimensions: contributed?.scopes,
          readIn: bare ? undefined : railConnection,
        };
  const sidebarLayouts = shown === undefined ? undefined : layouts?.sidebarOf(shown.id);
  // Each other plugin's entries, as a pane: one that has a single page is that entry.
  const paneOf = (tree: PluginTree): DrawnPane => ({
    id: tree.id,
    title: tree.name,
    note: tree.note,
    icon: 'box',
    mark: tree.mark,
    nodes: tree.leaves.map((leaf) => leaf.node),
    collapsed: true,
    revealed: true,
    actions: [],
    header: null,
    ...(tree.single
      ? {
          onPress: (event: ModifierEvent | undefined) => {
            choose(tree.leaves[0].node.id, event, tree.id);
          },
        }
      : {}),
  });
  const otherPanes = { above: mount.trees.above.map(paneOf), below: mount.trees.below.map(paneOf) };
  const {
    panes,
    order: treeOrder,
    views: treeViews,
    source: panesSource,
  } = useSidebarPanes(
    host.panes,
    verifiedTree ? contributed : undefined,
    { plugin: shown?.id ?? '', connection: bare ? undefined : railConnection, bare, bound },
    sidebarLayouts,
    paneHooks,
    otherPanes,
  );
  const sidebar = shown?.phase === 'ready' ? shown.contribution.sidebar : undefined;
  const startsAt = vacant && (emptied ?? newTabRoute({}));
  const startPlace = (at: Route): StartPlace => {
    const face = host.contributions.describeArea?.(at);
    const open = (to: TabRoute, event: ModifierEvent | undefined, source: string) => {
      userTabs.open({ route: to }, { how: dispositionOf(event, { platform }), source });
    };

    return {
      name: face?.name ?? 'Home',
      connection: face?.connection,
      pages:
        emptied === undefined
          ? allHostPages()
              .filter((page) => page.empty !== true && page.unavailable?.() === undefined)
              .map(({ id, title, icon }) => ({ id, label: title, icon }))
          : [
              ...pagesIn(mainNodes),
              ...pagesIn((mount.listed?.leaves ?? []).map(({ node }) => node)),
              ...panes.flatMap((pane) => pagesIn(pane.nodes, pane.id)),
            ],
      seen: seenIn(tabs.getSnapshot(), host.contributions, at),
      onPage: ({ id, pane }, event) => {
        if (emptied === undefined) {
          open({ plugin: HOST_PLUGIN, contribution: id, params: {} }, event, 'home');
        } else {
          choose(id, event, pane);
        }
      },
      onSeen: (to, event) => {
        open(to, event, 'link');
      },
      onSearch: (query) => {
        host.palette.store.open({ ...host.palette.opening(), query });
      },
    };
  };

  const start = startsAt && startPlace(startsAt);
  const emptiedArea = left && emptied && host.contributions.area?.(emptied);
  const noPages =
    left === undefined || start === undefined || emptiedArea === undefined
      ? undefined
      : { tabs: userTabs, start, area: emptiedArea };
  const registration = registrationOf({
    entries,
    emptied: emptied !== undefined,
    heard: inventory === 'ready' && kept !== undefined,
    coming,
    waiting,
    held,
    route,
    lane,
    inspector,
    frame,
    rail,
    failed,
    hidden,
    shown,
    opened: mainNodes,
    bare,
    panes,
    order: treeOrder,
    views: treeViews,
    onPaneAction,
    group: mount.trees.own,
    stacked: mount.trees.stacked,
    leaves: mount.listed?.leaves,
    badges: railBadges,
  });
  // The palette has a command for each pane that is on screen.
  useEffect(() => {
    host.palette.showPanes(shown?.id, registration.sidebar);
  });
  const updatesShell = useMemo(
    () => (updates === undefined ? undefined : { updates, leave: host.settings.close }),
    [updates, host],
  );
  // An update is reviewed where every release change is confirmed: the Plugins page.
  const reviewPlugin = useCallback(
    ({ pluginID, version, channel }: PluginUpdate) => {
      userTabs.open(
        { route: { ...PLUGINS_ROUTE, params: { plugin: pluginID, version, channel } } },
        { how: 'smart', source: 'notification' },
      );
    },
    [userTabs],
  );
  const openWhatsNew = useCallback(
    () => openHostPage(userTabs, whatsNewPage, 'notification', 'new').status === 'done',
    [userTabs],
  );
  const draftPlaceOf = (tab: PageTab): DraftPlaceValue => ({
    tab: tab.id,
    page: draftPageOf(entries, tab),
    owner: tab.location.route.plugin,
    offer: undefined,
    connection: connectionOf(tab.location.route),
    where: () => tabs.getSnapshot().tabs[tab.id]?.face.title,
  });
  return (
    <ContributorLinksContext value={resourceLinks}>
      <UpdatesContext value={updatesShell}>
        <WindowProviders
          actions={host.actions}
          environments={host.connections?.environments}
          pageContext={host.pageContext}
          commands={host.palette.commands}
          navigation={menuNavigation}
        >
          {graph?.offered() &&
          scopeConnected &&
          knownConnections &&
          scopeIn &&
          onScreen?.phase === 'ready' &&
          onScreenRoute &&
          onScreen.contribution.pages[pageOf(onScreen.contribution, onScreenRoute)]?.kind !==
            'detail' ? (
            <RecordingStatus plugin={onScreen.id} connection={scopeIn} />
          ) : null}
          {verifiedTree &&
          shown?.phase === 'ready' &&
          railRoute !== undefined &&
          sidebar?.useNodes !== undefined ? (
            <PlacementBoundary
              key={shown.id}
              placement={`${shown.id} sidebar`}
              plugin={shown.id}
              fallback={() => <NoNodes plugin={shown.id} nodes={sidebarNodes} />}
            >
              <Suspense fallback={null}>
                <NodesSource
                  plugin={shown.id}
                  route={railRoute}
                  useNodes={sidebar.useNodes}
                  nodes={sidebarNodes}
                  pages={shown.contribution.pages}
                  bound={bound}
                  open={host.sidebarOpen}
                  panelHost={panelHosts(shown.id, bare ? undefined : railConnection, shown)}
                  graph={host.graphs.page(shown.id)}
                  connections={host.connectionsHosts(shown.id)}
                  selection={host.scopes?.selection}
                  dimensions={shown.contribution.scopes}
                  readIn={bare ? undefined : railConnection}
                />
              </Suspense>
            </PlacementBoundary>
          ) : null}
          {panesSource}
          {panes.map((pane) => pane.header)}
          {mount.scope !== undefined &&
          shown?.phase === 'ready' &&
          railRoute !== undefined &&
          sidebar?.useOutletContext !== undefined ? (
            <SidebarFacts
              plugin={shown.id}
              generation={shown.generation}
              visit={origin}
              route={railRoute}
              useOutletContext={sidebar.useOutletContext}
              open={host.sidebarOpen}
              panelHost={panelHosts(shown.id, bare ? undefined : railConnection, shown)}
              graph={host.graphs.page(shown.id)}
              connections={host.connectionsHosts(shown.id)}
              selection={host.scopes?.selection}
              dimensions={shown.contribution.scopes}
              readIn={bare ? undefined : railConnection}
              provide={mount.provide}
              clear={mount.clear}
            />
          ) : null}
          <PrefetchHost
            prefetcher={host.warmup.prefetcher}
            resolve={host.warmup.resolve}
            Scope={ResourcePrefetchScope}
          />
          <Shell
            registration={registration}
            tabs={userTabs}
            around={around}
            pageKey={(tab: PageTab) => pageKeyOf(entries, tab)}
            renderPage={(tab: PageTab) => (
              <SheetMarkProvider mark={<PageEnvironment entries={entries} tabs={tabs} tab={tab} />}>
                <StartContext value={start}>
                  <DraftPlace value={draftPlaceOf(tab)}>
                    <RouteTile
                      store={host.connections?.store}
                      frames={frames}
                      route={tab.location.route}
                      entries={entries}
                      plugin={tab.location.route.plugin}
                      face={
                        tabs.selectors.location(tabs.getSnapshot(), tab.id) === tab.location
                          ? tabs.selectors.face(tabs.getSnapshot(), tab.id)
                          : undefined
                      }
                    >
                      {tab.location.route.kind === 'extension-view' ? (
                        // A view behind another tab stays, with no lease and no demand: what it drew comes back with its tab (`ExtensionView`).
                        <MountedLocation
                          key={selection}
                          route={tab.location.route}
                          entry={entries.find((entry) => entry.id === tab.location.route.plugin)}
                          tabId={tab.id}
                          host={host}
                          inventory={inventory}
                          pluginName={
                            tabs.selectors.face(tabs.getSnapshot(), tab.id)?.pluginName ?? ''
                          }
                          onRetry={onRetry}
                          onRetryInventory={onRetryInventory}
                        />
                      ) : (
                        // An edit of the page's object is held above every state of the page.
                        <ExternalOpenContext.Provider value={host.external}>
                          <FolderPickerContext.Provider value={host.folders}>
                            <PageStopsContext.Provider value={host.pageStops}>
                              <ObjectEditorHold
                                tab={{ store: userTabs, id: tab.id, location: tab.location }}
                              >
                                <HostPage
                                  entries={entries}
                                  route={tab.location.route}
                                  tabId={tab.id}
                                  location={tab.location}
                                  pluginName={
                                    tabs.selectors.face(tabs.getSnapshot(), tab.id)?.pluginName ??
                                    ''
                                  }
                                  frames={frames}
                                  names={names}
                                  tabs={userTabs}
                                  platform={platform}
                                  inventory={inventory}
                                  onRetry={onRetry}
                                  onRetryInventory={onRetryInventory}
                                  panelHosts={panelHosts}
                                  graphs={host.graphs}
                                  connectionsHosts={host.connectionsHosts}
                                  connections={hostConnections}
                                  openPlugin={openPlugin}
                                  addPlugin={noPlugin ? browsePlugins : undefined}
                                  browsePlugins={browsePlugins}
                                  canOpenPlugin={(id) =>
                                    host.contributions.home?.(id) !== undefined
                                  }
                                  source={plugins}
                                  slots={host.slots}
                                  settings={host.settings}
                                  inspectors={host.inspectors}
                                  selection={host.scopes?.selection}
                                  deletes={host.deletes}
                                  actions={host.actions}
                                  activity={host.feed}
                                  operations={host.operationsPage}
                                  intent={host.warmup.intent}
                                  findings={host.findings}
                                  together={host.together}
                                />
                              </ObjectEditorHold>
                            </PageStopsContext.Provider>
                          </FolderPickerContext.Provider>
                        </ExternalOpenContext.Provider>
                      )}
                    </RouteTile>
                  </DraftPlace>
                </StartContext>
              </SheetMarkProvider>
            )}
            empty={
              <PageTileProvider tile={emptyTileOf(entries, coming)}>
                <EmptyWindow
                  entries={entries}
                  coming={coming}
                  inventory={inventory}
                  kept={kept}
                  onRetryInventory={onRetryInventory}
                  noPages={noPages}
                  onOpen={open}
                  onBrowse={browsePlugins}
                  addPlugin={noPlugin ? browsePlugins : undefined}
                  plugins={plugins}
                  connections={hostConnections}
                  findings={host.findings}
                  runs={host.operationsPage}
                  openSettings={host.settings.open}
                  onRetry={onRetry}
                />
              </PageTileProvider>
            }
            onChoose={choose}
            onSidebarOpen={host.reportSidebarOpen}
            onSidebarIntent={onSidebarIntent}
            onSelectRail={selectRail}
            onSelectRailFooter={selectRailFooter}
            onMoveRail={arrangement?.onMove}
            onHideRail={arrangement?.onHide}
            onNewTab={newTab}
            panel={bindings}
            palette={host.palette}
            notices={host.notices}
            settings={host.settings}
            chrome={chrome}
            activity={host.activity}
            tabLabels={tabLabels}
            places={places}
            homeMenu={NEW_FRAME ? homeMenu : undefined}
          />
          {navigationDialog}
          {terminals.prompt}
          {host.verbs === undefined ? null : (
            <ConnectionQuestion questions={host.verbs.questions} />
          )}
          {host.verbs === undefined || host.connections?.identity === undefined ? null : (
            <IdentityEditing
              edits={host.connections.identity}
              connections={host.connections.store}
            />
          )}
          {host.connections?.signIns === undefined ? null : (
            <SignInPrompt signIns={host.connections.signIns} connections={host.connections.store} />
          )}
          {host.connections?.cards === undefined ||
          host.connections.organization === undefined ? null : (
            <CardPlace
              cards={host.connections.cards}
              organization={host.connections.organization}
              onUnloaded={cardUnloaded}
            />
          )}
          <FollowedEnvironment of={route && areaConnectionOf(entries, route)} />
          <PageStopQuestion stops={host.pageStops} operations={host.operations} />
          <WindowActionDialogs
            actions={host.actions}
            names={host.names}
            pluginName={(plugin) => contributorName(entries, authority, plugin)}
          />
          <SlotOverlayGate
            slots={host.slots}
            authority={authority}
            name={(plugin) => contributorName(entries, authority, plugin)}
            connection={(plugin, connection) =>
              host.names.named(plugin, connection) ?? 'the connection'
            }
            onUnloaded={() => {
              host.notices.store.notify({
                severity: 'error',
                title: 'Extension slots did not load',
                detail: 'Turn them on again to retry.',
                initiator: 'user',
              });
            }}
          />
          {pageSharing === undefined ? null : (
            <PlacementBoundary placement="page sharing" fallback={() => null}>
              <Suspense fallback={null}>
                <PageSharing
                  source={host.pageContext}
                  client={pageSharing}
                  notices={host.notices.store}
                  openSettings={host.settings.open}
                  isMain={isMainWindow}
                />
              </Suspense>
            </PlacementBoundary>
          )}
          {updates === undefined ? null : (
            <UpdatesHost
              updates={updates}
              isMain={isMainWindow}
              notices={host.notices.store}
              onReview={reviewPlugin}
            />
          )}
          {updates === undefined ? null : (
            <WhatsNewHost
              updates={updates}
              notices={host.notices.store}
              hasRunBefore={session === undefined ? false : session.saved}
              slot={newsSlot}
              ranOldInterface={ranOldInterface}
              open={openWhatsNew}
            />
          )}
        </WindowProviders>
      </UpdatesContext>
    </ContributorLinksContext>
  );
}
