import { PluginRoleProvider } from '@omniviewdev/kit';
import { activityClient, ActivityProvider, useActivities } from '@omniviewdev/runtime';
import type { ReportCategory } from './palette/palette';
import {
  createGraphReads,
  NetworkerClient,
  PluginManager,
  ResourceClient,
  WindowClient,
} from '@omniviewdev/runtime/api';
import { window as windowModels } from '@omniviewdev/runtime/models';
import { Application, Events, onEventsReconnect, Window } from '@omniviewdev/runtime/runtime';
import { useEffect, useLayoutEffect, useMemo, useState, useSyncExternalStore } from 'react';
import {
  MAIN_WINDOW,
  type WindowState,
  type WindowStorageOptions,
} from '../../shell/session/window';
import {
  CaptionBar,
  isNativeWindow,
  loadNotices,
  loadSession,
  newsSlot,
  ranOldInterface,
  noticesStorage,
  resolveWindowName,
  SUPPLIED_SLOT,
  takeSuppliedSession,
  windowStorage,
  withoutTabs,
  type LoadedNotices,
  type LoadedSession,
} from '../../shell';
import { graphHistoryOffer } from '../../graph';
import { ColumnLayoutsContext } from '../../page/columnLayout';
import { recordedConnections } from '../../shell/settings/runtime';
import { productionApi } from './connections';
import type { ConnectionsApi } from './connections/api';
import { windowSeenMoves } from './connections/seenMoves';
import { productionProblemsApi } from './problems/api';
import { openExternal } from '../../shell/openExternal';
import { appToastDuration } from './notices/notices';
import { readRestoreSession } from './window/restoreSession';
import { ExtensionAuthority } from './extensions/extensionAuthority';
import { ExtensionWindow } from './window/extensionWindow';
import { ExtensionAuthorityContext } from './extensions/extensionAuthorityContext';
import { ExtensionFactsContext } from '../../shell/plugins-page/extensionFacts';
import { createHostExtensionSettings } from './extensions/extensionSettings';
import { ExtensionSettingsContext } from './extensions/extensionSettingsContext';
import { createActivityFeed, type ActivityFeedControl } from '../../shell/panel/activity';
import { CLOSED_EVENT } from '../../shell/panel/ports/api';
import { ENDED_EVENT } from '../../shell/panel/ports/ends';
import {
  attachLocalTerminal,
  localRestartTarget,
  restoreLocalTerminals,
  type TerminalsOptions,
} from '../../shell/panel/terminal';
import { createWindowLayouts } from './layout/windowLayouts';
import { loadAppTerminalChannels } from '../../shell/panel/terminal/terminalChannel';
import { listenForLifecycle } from '../loader/lifecycle';
import { PluginHost } from './PluginHost';
import type { PressedRuns } from '../../shell/activity/pressed';
import { hostUpdateClient } from '../../shell/updates/hostUpdateClient';
import { MountedDocument } from '../../MountedDocument';
import type { GraphSource } from './relationships/graphHost';
import { refreshLinks } from './relationships/graphLinksClient';
import { type CrashNoticeHost } from './notices/crashNotice';
import { CrashNoticeBinding } from './notices/hostCrashClient';
import { hostAgentAccess } from '../../shell/settings/agentAccessService';
import { type WebviewNoticeSource } from './notices/webviewNotice';
import { PluginStore } from '../loader/pluginStore';
import {
  askStop,
  markRead,
  stopRun,
  takeOpened,
} from '../../../packages/omniviewdev-runtime/src/activity/client';
import * as PageContextBinding from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/agentcontext/desktop/service';
import type { PageSharingHost } from './context/publisher';
import type { PortForwardNetwork } from './panel/portForward';
import { createRailLayout, hostRailClient, type RailControls } from './window/railLayout';
import { observedResourceTransport, startEstateInventory } from './palette/resourceSearch';
import { useHashLink } from './pages/route';
import { useInstalledPlugins } from './window/useInstalledPlugins';
import { windowViewFiles } from '../../shell/plugins-page/viewFiles';
import type { WindowService } from './window/windows';
import { createScopeValues, productionReader, productionWatcher } from './scopes';
import { loadScopesWithin, scopesStorage, type WindowScopes } from './window/windowScopes';
import { ServesGate } from './extensions/ServesGate';
import { followSources } from './extensions/followSources';
import type { SourceChanges } from './notices/sourceChangedNotice';
import type { LeftOpenApi } from './leftopen/model';
import { listedOf } from './leftopen/host';
import * as LeftOpenService from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/leftopen/desktop/service';

/**
 * Hands what the runtime's activity provider holds to the feed the Problems and Operations tools read (`shell/panel/activity.ts`): its records, and its `unavailable`, the sentence for why it cannot observe the host's activity service
 * right now (a subscription or a heartbeat that failed, and nothing since has made it good). A failed observation holds no record, as an observation of no activity does not, so a tool that was handed the records alone could not tell the
 * two apart (and this window draws no other surface for it). The provider's `error` is not handed over: it is the wider sentence its toast and notification center say, and it also holds a notice that could not be published and a record
 * that could not be opened, which say nothing of whether the service can be observed. The window has ONE subscription to the host's activity service, the provider's (each is a producer lease), and this leaf is how the two tools share it.
 * It renders nothing, and it is what renders when a record changes (a task's progress ticks many times a second): the host above it is not told, and each tool reads the feed itself.
 */
function ActivityTap({ control }: { readonly control: ActivityFeedControl }) {
  const { records, unavailable, readTexts } = useActivities();
  useEffect(() => {
    control.push(records, unavailable, readTexts);
  }, [control, records, unavailable, readTexts]);
  return null;
}

/**
 * Closes the app's window: the same request the window's close button makes. The main window hides instead of closing (`backend/window/wails.go`, `attachMainWindow`), so what comes of this
 * is a hidden window and a running app (on macOS the Dock icon brings it back; the shell asks for this on a Mac only, because on Windows and Linux nothing does yet: docs/ui-next/status/S2a.md, Backend catalog); any other window closes.
 */
function closeWindow(): void {
  Window.Close().catch((error: unknown) => {
    console.warn('[window] the window could not be closed', error);
  });
}

/** A quit of the person: the host asks about what it would cut off. */
function quitApp(): void {
  Application.Quit().catch((error: unknown) => {
    console.warn('[app] the app could not quit', error);
  });
}

/**
 * Where the app has native windows Settings is a window of its own, the original application's (owner's ruling, 2026-11-22): the host shows it, creates it the first time, and focuses the one that is open when it is asked again (`OpenSettings`
 * with no target keeps where it was). A target (`/settings?section=plugins&plugin=<id>`, `shell/settings/model/target.ts`) names the page it shows. A browser has none, and Settings is a sheet in the window.
 */
async function showSettingsWindow(target?: string): Promise<void> {
  await WindowClient.OpenSettings(target ?? '');
}

/** Where the app has native windows, Report a problem and Report slowness open the host's report window (`OpenReport`): one window, which is focused when it is open already. A browser has none. */
async function showReportWindow(category: ReportCategory): Promise<void> {
  await WindowClient.OpenReport({ requestId: 0, category, plugin: '', crashId: '' });
}

/** The id of the forward a closed event of the host is about: its payload is the session, and its `id` is the only thing of it read here. */
function closedId(data: unknown): string | undefined {
  return typeof data === 'object' &&
    data !== null &&
    'id' in data &&
    typeof data.id === 'string' &&
    data.id !== ''
    ? data.id
    : undefined;
}

/**
 * What the window's own readers of the graph are made over (`graphHost.ts`): the window's reads of the history (`createGraphReads`, with the authority that is current applied) and its resolution of the authority, and the setting that says which
 * connections the person records, which is the store the Graph page and the Settings list of connections read. The reads are called when something asks, not when this file is loaded.
 */
const graphSource: GraphSource = {
  reads: createGraphReads(),
  authority: {
    // oxlint-disable-next-line typescript/promise-function-async -- a Wails call answers a promise that has a `cancel` of its own, which an async function would wrap away
    resolve: (plugin, request) => ResourceClient.ResolveTarget(plugin, request),
  },
  // oxlint-disable-next-line typescript/promise-function-async -- a Wails call answers a promise that has a `cancel` of its own, which an async function would wrap away
  catalog: (plugin, route) => ResourceClient.Catalog(plugin, { route }),
  refreshLinks,
  recorded: recordedConnections(),
  offered: () => graphHistoryOffer.unavailable() === undefined,
};

/**
 * The host's networker as a page's forward reaches it (`ctx.panel.ports.forward`, and the `stop` of the forward it answers): the runtime's own calls, as they are, and nothing decided here. `start` is the typed start: the plugin and the
 * connection the page is read in are its routing, and the request is the typed one the host admits and hands to the plugin's forwarder. `stop` is the close of a forward by its id and when it was made, and the session the host answers is not read. What comes
 * of either is worded by the forward (`portForward.ts`), so the host's refusal is the call's rejection as it came. `onClosed` is the host's word that a forward was closed, by whoever closed it: its event, `core/networker/portforward/closed`,
 * whose payload is the session, heard through the runtime from the moment it is asked for until the function it answers is called. The window asks only while it counts a forward, so a window that forwards nothing listens to nothing.
 */
const networker: PortForwardNetwork = {
  start: async (plugin, connection, request) =>
    NetworkerClient.StartResourcePortForwardingSession(plugin, connection, request),
  stop: async (sessionId, created) => {
    await NetworkerClient.ClosePortForwardSession(sessionId, created);
  },
  ends: {
    onEnded: (listener) =>
      Events.On(ENDED_EVENT, ({ data }) => {
        if (data !== null) {
          listener(data);
        }
      }),
    onReconnect: onEventsReconnect,
    list: async () => NetworkerClient.ListAllPortForwardSessions(),
  },
  onClosed: (listener) =>
    Events.On(CLOSED_EVENT, ({ data }) => {
      const id = closedId(data);
      if (id !== undefined) {
        listener(id);
      }
    }),
};

/** The notifications of the system that a person presses (`backend/pkg/activity/notices`). The event names no run: the window that is meant asks. */
const pressedRuns: PressedRuns = {
  take: takeOpened,
  subscribe: (listener) =>
    Events.On('activity/opened', () => {
      listener();
    }),
};

/** The host's webview notices (`internal/telemetry/webview_health.go`) as the window hears them: the runtime's event. */
const webviewNoticeSource: WebviewNoticeSource = (handler) =>
  Events.On('webview/notice', ({ data }) => {
    handler(data);
  });

// Taking them is once for the installation: the host answers the main window alone, which keeps the history of notices.
const takeUnreadSetups = async () => (await PluginManager.TakeUnreadSetups()) ?? {};

/** What the person left open, as the host keeps it (`leftopen/desktop`), and its event, which carries a revision and nothing of an entry. */
const leftOpenHost: LeftOpenApi = {
  list: async () => listedOf(await LeftOpenService.List()),
  dismiss: async (id) => LeftOpenService.Dismiss(id),
  subscribe: (changed) => Events.On('leftopen:changed', changed),
};

const sourceChanges: SourceChanges = (heard) =>
  Events.On('signals/changed', ({ data }) => {
    heard(data);
  });

/**
 * The host's crash notice (`internal/telemetry/crashsend`, event `crash/notice`) as the window hears it. The host tells the main window only, and a page that loads later asks for the open notice, so the other windows ask for none. Review and Report a problem open the
 * host's report window on the crash tab with the report preselected.
 */
const crashNoticeHost: CrashNoticeHost = {
  pending: async () =>
    (await windowName()) === MAIN_WINDOW ? CrashNoticeBinding.Pending() : undefined,
  subscribe: (handler) =>
    Events.On('crash/notice', ({ data }) => {
      handler(data);
    }),
  send: async (ids) => CrashNoticeBinding.Send([...ids]),
  dismiss: async (ids) => CrashNoticeBinding.Dismiss([...ids]),
  acknowledge: async () => CrashNoticeBinding.Acknowledge(),
  startWithoutPlugins: async () => CrashNoticeBinding.StartWithoutPlugins(),
  openReport: async (crashId) => {
    await WindowClient.OpenReport({ requestId: 0, category: 'crash', plugin: '', crashId });
  },
};

/**
 * The host's page context service (`backend/pkg/agentcontext/desktop`) and its word that it wants another amount. The binding is imported here and not from the runtime package, which plugins import.
 */
const pageSharingHost: PageSharingHost = {
  wants: async (document) => PageContextBinding.Wants(document),
  publish: async (document, record) => PageContextBinding.Publish(document, record),
  onWants: (listener) =>
    Events.On('agentcontext:wants', () => {
      listener();
    }),
};

/** The live document identity, not the underlying persistence key. */
const windowName = async (): Promise<string> =>
  resolveWindowName({ name: async () => Window.Name(), list: async () => WindowClient.List() });

/** The host's window service over the runtime's calls: `WindowClient` and the runtime's events. */
const windowService: WindowService = {
  name: windowName,
  states: async () => WindowClient.ListStates(),
  save: async (name, slot, text) => WindowClient.SaveState(name, slot, text),
  open: async (session, at) =>
    WindowClient.Open({
      kind: windowModels.Kind.KindWorkspace,
      initialState: { session, [SUPPLIED_SLOT]: 'true' },
      anchorWindow: at?.window ?? '',
      clientX: at?.x ?? 0,
      clientY: at?.y ?? 0,
      hasPosition: at !== undefined,
      width: 0,
      height: 0,
    }),
  close: async (name) => WindowClient.Close(name),
  focus: async (name) => WindowClient.Focus(name),
  place: async (name, x, y) => WindowClient.MoveToPointer(name, x, y),
  viewport: async (name, width, height) => WindowClient.ReportViewport(name, width, height),
  unsaved: async (name, tabs) => WindowClient.SetUnsaved(name, [...tabs]),
  confirmDiscard: async (name, tabs) => WindowClient.ConfirmDiscard(name, [...tabs]),
  beginDrag: async (drag) => WindowClient.BeginDrag(drag),
  moveDrag: async (session, x, y) => WindowClient.MoveDrag(session, x, y),
  endDrag: async (session, x, y) => WindowClient.EndDrag(session, x, y),
  cancelDrag: async (session) => WindowClient.CancelDrag(session),
  respondDrop: async (session, accepted, tab) => WindowClient.RespondDrop(session, accepted, tab),
  list: async () => WindowClient.List(),
  emit: async (event, data) => Events.Emit(event, data),
  on: (event, listener) =>
    Events.On(event, ({ data }) => {
      listener(data);
    }),
};

/**
 * This window's saved session, read through the host's window service: the slots the Go side keeps for the window this page is in (`backend/window`, persisted to `windows.json` in the
 * instance's state root). It never rejects: a window that cannot name itself, or whose slots cannot be read, starts empty and saves nothing, with a note on the console (`shell/session`).
 */
const loadWindowSession = async (
  storage: WindowStorageOptions,
): Promise<{ readonly session: LoadedSession; readonly supplied: boolean }> => {
  // The person's "Reopen tabs on launch" is read beside the session, bounded and yes by default (`restoreSession.ts`). It decides what comes back from an earlier run, not the tabs a new window was opened with.
  const [session, reopen, supplied] = await Promise.all([
    loadSession(windowStorage(storage)),
    readRestoreSession(),
    takeSuppliedSession(storage),
  ]);
  return { session: reopen || supplied ? session : withoutTabs(session), supplied };
};

/** Where the document keeps that it has told the host of itself: a module that is loaded again (a hot update) is in the same page. */
const TOLD = Symbol.for('omniview.window.pageStarted');
const told = window as unknown as { [TOLD]?: Promise<void> };

/**
 * Tells the host, once in the life of the document, that the window has a new page, so that it ends the logs and the metric observations of the page before. A document in a frame is not the window's page and says nothing: the page
 * around it lives. It never rejects: a host that does not know the call keeps those of the page before until the window closes.
 */
const pageStarted = async (): Promise<void> => {
  if (window.parent !== window) {
    return;
  }

  told[TOLD] ??= WindowClient.PageStarted(performance.timeOrigin).catch((error: unknown) => {
    console.warn('[window] the host was not told of the new page', error);
  });
  return told[TOLD];
};

// GetState returns all slots together. Share one snapshot across the readers
// of this restore only; never retain it across a new mount or cache writes. The
// notice of the earlier version's tabs is one of them: it asks what was there at
// the start, before this window saved a session of its own.
function restoreStorage(): WindowStorageOptions {
  const name = windowName();
  let slots: ReturnType<WindowState['GetState']> | undefined;
  return {
    name: async () => name,
    client: {
      GetState: async (own) => {
        slots ??= WindowClient.GetState(own);
        return slots;
      },
      // A reconnect may replace a browser's socket name without remounting.
      SaveState: async (own, slot, json) =>
        WindowClient.SaveState(isNativeWindow() ? own : await Window.Name(), slot, json),
    },
  };
}

/** The person's notification duration, followed while the window is on screen: the settings client loads with the first attach. */
const toastDuration = appToastDuration();

/**
 * The screen of contributed pages as the window mounts it: the installed plugins, their interfaces loading in a bounded pool beside the first paint (the
 * shell never waits for a plugin), the address, and the providers a plugin's hooks read through the host: the QueryClient and the theme are mounted above
 * by the entry, the activity provider here. A plugin that has no interface, or whose interface fails, is a state of its own tab, not of this screen.
 * Closing the window is the app's own window's to do: a browser tab has none, so the host is told of none there and the close chord does nothing.
 *
 * The window's saved session is read beside all of that, and the host is drawn once it has: its tabs and the panel are the first frame, so nothing is drawn and then moved. The read
 * is bounded (`READ_DEADLINE_MS`) and never fails, so the window is never held back by it for longer than that, and never blank for good. The capabilities of the window's terminals are read from the tab's own storage (`loadAppTerminalChannels`: synchronous, never failing), so that the terminals the window left are found from the first frame.
 *
 * What a person turned off (`extensionSettings`: the host's settings `extensions.*`) is read beside the first paint and told to the authority, which places nothing of a plugin until it has been told (`awaitSwitches`): the window is drawn at once, and an extension turned off is never placed, not even for the moment the host takes to say so. The wait is bounded (`SETTLE_MS`) and never fails: a host that does not answer leaves everything on until it does.
 */
export function PluginHostScreen() {
  const [store] = useState(() => new PluginStore());
  const [onCloseWindow] = useState(() => (isNativeWindow() ? closeWindow : undefined));
  const [onQuit] = useState(() => (isNativeWindow() ? quitApp : undefined));
  const [windows] = useState(() => (isNativeWindow() ? windowService : undefined));
  const [openSettingsWindow] = useState(() => (isNativeWindow() ? showSettingsWindow : undefined));
  const [openReportWindow] = useState(() => (isNativeWindow() ? showReportWindow : undefined));
  // The host takes the page on screen from a window it made, and from no browser.
  const [pageSharing] = useState(() => (isNativeWindow() ? { host: pageSharingHost } : undefined));
  const [authority] = useState(() => new ExtensionAuthority({ awaitSwitches: true }));
  const [extensionWindow] = useState(() => new ExtensionWindow(authority, store));
  // What each person arranged (the columns of the lists, the tabs and sections of the detail pages, the bars' order): ONE store for the window, over the host's `layout` document, started with the window and before any page of any plugin
  // draws (a layout effect, which runs before the one that loads the plugins), and let go with it.
  const [layouts] = useState(createWindowLayouts);
  useLayoutEffect(() => {
    layouts.activate();
    return () => {
      layouts.dispose();
    };
  }, [layouts]);
  const [extensionSettings] = useState(() => createHostExtensionSettings());
  // What each dimension of a connection offers to be chosen, read from the plugin's backend (`ResourceClient.ScopeValues`) when a picker opens and again when the host says the values changed (`productionWatcher`): one store for the life of the window, which ends the reads still in flight and the watches when the screen goes.
  const [scopeValues] = useState(() => createScopeValues(productionReader, productionWatcher));
  useEffect(
    () => () => {
      scopeValues.dispose();
    },
    [scopeValues],
  );
  const inventory = useInstalledPlugins(extensionWindow);
  // The order of the rail is the host's (`railLayout.ts`): read once the host answers the inventory (it can answer then), kept in the window, and told to the store so that every list of plugins that takes its order from the rail
  // (the rail itself, the panel's tools, the palette's providers, Home) is in it. What the person does with the rail is said to the host through the same store. Until the host has answered, the window waits for it and draws no rail.
  const [railLayout] = useState(() =>
    createRailLayout(hostRailClient, (message, error) => {
      console.warn(`[rail] ${message}`, error);
    }),
  );
  const arranged = useSyncExternalStore(railLayout.subscribe, railLayout.getSnapshot);
  useEffect(
    () => (inventory.state === 'ready' ? railLayout.start() : undefined),
    [inventory.state, railLayout],
  );
  useLayoutEffect(() => {
    store.arrange(arranged.places.map((place) => place.id));
  }, [store, arranged.places]);
  const rail = useMemo(
    (): RailControls => ({
      // A window that has not been told the inventory is waiting for that already: the rail's own wait starts with the inventory's answer.
      status: inventory.state === 'ready' ? arranged.status : 'ready',
      hidden: new Set(arranged.places.filter((place) => place.hidden).map((place) => place.id)),
      onMove: railLayout.move,
      onHide: railLayout.setHidden,
    }),
    [arranged, inventory.state, railLayout],
  );
  const link = useHashLink();
  const [loaded, setLoaded] = useState<
    | {
        readonly session: LoadedSession;
        readonly connections: ConnectionsApi;
        readonly notices: LoadedNotices;
        readonly scopes: WindowScopes;
        readonly terminals: TerminalsOptions;
        readonly earlierTabs: () => Promise<boolean>;
        readonly supplied: boolean;
        readonly ranOldInterface: () => Promise<boolean>;
        readonly newsSlot: ReturnType<typeof newsSlot>;
      }
    | undefined
  >(undefined);
  // What the two panel tools ask of the activity service besides reading it: stop a task the producer can stop, and keep that a record was read. The window's calls, through the runtime's client.
  const [activity] = useState(() =>
    createActivityFeed({
      askStop: async (id) => askStop(id),
      cancel: async (id, question) => stopRun(id, question),
      markRead,
      clear: async (id) => activityClient.setPresentation({ id, toastDismissed: true }),
      restore: async (id) => activityClient.setPresentation({ id, toastDismissed: false }),
      showQuestion: async (id) => activityClient.showQuestion(id),
      readRun: async (id) => activityClient.readRun(id),
      takeNotices: async (ids, question, isVisible, isFocused) =>
        activityClient.takeNotices(ids, question, isVisible, isFocused),
    }),
  );

  // What the host says of a plugin that stops (`plugin/unloaded`: its process crashed, it is reloading, uninstalled or turned off) and of one that runs again (`plugin/state_change`): the store drops what the
  // window drew from the plugin and loads it again from its files, with no reload of the window (decision A21, P1b3c-01). The inventory above only ever adds.
  useEffect(() => listenForLifecycle(store, Events), [store]);
  // The views of the plugins are read at the start of the window, so that no page waits for one.
  useEffect(() => {
    windowViewFiles();
  }, []);
  useEffect(startEstateInventory, []);

  // What a person turned off is told to the authority as soon as the host has said it, or after a deadline with nothing off, and each time the host's settings change, in this window or in another. Until the first call the authority places nothing of a plugin, and the window is drawn all the same.
  useEffect(() => {
    let current = true;
    const apply = () => {
      authority.setSwitches(extensionSettings.getSnapshot());
    };

    const stop = extensionSettings.subscribe(apply);
    void extensionSettings.settled().then(() => {
      if (current) {
        apply();
      }
    });
    return () => {
      current = false;
      stop();
    };
  }, [authority, extensionSettings]);

  useEffect(() => {
    let current = true;
    const channels = loadAppTerminalChannels();
    // The offer of the Graph page is waited for beside them (bounded, and it never rejects): a saved tab of a page the build does not have is dropped as the tabs come back, which is when the answer is needed.
    const storage = restoreStorage();
    void Promise.all([
      // What the page before this one held ends first: no page of a plugin is drawn, and no log is opened, until the host has answered.
      pageStarted(),
      loadWindowSession(storage),
      loadNotices(noticesStorage(storage)),
      loadScopesWithin(scopesStorage(storage)),
      graphHistoryOffer.settle(),
    ]).then(([, { session, supplied }, notices, savedScopes]) => {
      if (current) {
        // When the window attaches, the Terminal tool asks the host for the terminals this window left (`restoreLocalTerminals`), and a terminal another tab took over is attached again (`attachLocalTerminal`) and an ended one is started again in its tab (`localRestartTarget`), all
        // through the page's channels, which hold the capabilities. A stream that drops is connected again by its own feed, so there is no signal to forward. A link a person follows in a terminal opens in the system browser (`openExternal`).
        setLoaded({
          earlierTabs: async () =>
            (await import('./notices/unreadSetupNotice')).takeEarlierTabs(storage),
          supplied,
          ranOldInterface: async () => ranOldInterface(storage),
          newsSlot: newsSlot(WindowClient, async () =>
            isNativeWindow() ? MAIN_WINDOW : Window.Name(),
          ),
          session,
          connections: { ...productionApi, seenMoves: windowSeenMoves(storage, supplied) },
          notices,
          scopes: { saved: savedScopes, values: scopeValues },
          terminals: {
            restore: async () => restoreLocalTerminals(channels),
            reattach: (id, lost) => {
              const launch = lost?.launch?.();
              return launch === undefined
                ? attachLocalTerminal(id, undefined, channels)
                : attachLocalTerminal(id, undefined, channels, { launch });
            },
            restart: (made, tab) => localRestartTarget(made, tab, channels),
            openExternal,
          },
        });
      }
    });
    return () => {
      current = false;
    };
  }, [scopeValues]);

  // The plugins are handed to the store before the screen is painted, in the commit the list arrives in: a tab restored from a session names a plugin that the host has not been told of until then,
  // and would be drawn for a frame as a plugin that is not installed. The plugins the host says have no page of their own are taken from it in the same commit: one that was asked for a page before the host knew so (a route-less
  // contributor linked to its source tree, while its dev server was down) is not one that did not load.
  const { plugins, withoutPage, names } = inventory;
  useLayoutEffect(() => {
    for (const id of withoutPage ?? []) {
      store.retract(id);
    }

    for (const plugin of plugins) {
      void store.load(plugin);
    }

    if (names !== undefined) {
      store.know(names);
    }
  }, [plugins, withoutPage, names, store]);

  return (
    <ExtensionAuthorityContext.Provider value={authority}>
      <ExtensionFactsContext.Provider value={authority}>
        <ServesGate authority={authority} />
        <ExtensionSettingsContext.Provider value={extensionSettings}>
          <ColumnLayoutsContext.Provider value={layouts}>
            <ActivityProvider>
              <ActivityTap control={activity} />
              {loaded === undefined ? (
                <CaptionBar />
              ) : (
                <PluginRoleProvider owners={inventory.roleOwners}>
                  <MountedDocument role="workspace" store={store} inventory={inventory.state} />
                  <PluginHost
                    plugins={store}
                    inventory={inventory.state}
                    installed={inventory.some}
                    pluginsOn={inventory.on}
                    link={link}
                    onRetry={(id) => {
                      const plugin = plugins.find((candidate) => candidate.id === id);
                      if (plugin !== undefined) {
                        void store.retry(plugin);
                      }
                    }}
                    onRetryInventory={inventory.retry}
                    onCloseWindow={onCloseWindow}
                    onQuit={onQuit}
                    windows={windows}
                    openSettingsWindow={openSettingsWindow}
                    openReportWindow={openReportWindow}
                    session={loaded.session}
                    savedNotices={loaded.notices}
                    toastDuration={toastDuration}
                    scopes={loaded.scopes}
                    connections={loaded.connections}
                    problemsService={productionProblemsApi}
                    resourceSearch={observedResourceTransport}
                    terminals={loaded.terminals}
                    activity={activity.feed}
                    networker={networker}
                    graph={graphSource}
                    webviewNotices={webviewNoticeSource}
                    pressedRuns={pressedRuns}
                    crashNotices={crashNoticeHost}
                    sourceChanges={sourceChanges}
                    leftOpen={leftOpenHost}
                    unreadSetups={takeUnreadSetups}
                    earlierTabs={loaded.earlierTabs}
                    supplied={loaded.supplied}
                    ranOldInterface={loaded.ranOldInterface}
                    newsSlot={loaded.newsSlot}
                    agentAccess={hostAgentAccess}
                    pageSharing={pageSharing}
                    rail={rail}
                    updates={hostUpdateClient}
                    sourceNeeds={followSources}
                  />
                </PluginRoleProvider>
              )}
            </ActivityProvider>
          </ColumnLayoutsContext.Provider>
        </ExtensionSettingsContext.Provider>
      </ExtensionFactsContext.Provider>
    </ExtensionAuthorityContext.Provider>
  );
}
