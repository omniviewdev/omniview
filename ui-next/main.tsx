// The startup marks first: evaluating this module takes `js.main.start` (ui-next/telemetry/startup.ts). It holds no stylesheet, so the kit's stylesheet below still comes first among them.
import { guardHeldKeys } from './shell/heldKey';
import { pageStartup } from './telemetry/startup';
// The kit's stylesheet first: it declares the cascade layer order that every later stylesheet sits in.
import '@omniviewdev/kit/styles.css';
import './global.css';
// Before every module that may call a binding: the binding tracer and the recorder, at `off` until the host gives the level.
import { windowTelemetry } from './telemetry/start';
import {
  ErrorBody,
  MenuHost,
  ThemeProvider,
  TooltipHost,
  VisualSourceProvider,
} from '@omniviewdev/kit';
import { WindowClient } from '@omniviewdev/runtime/api';
import { Events, onEventsReconnect, Window } from '@omniviewdev/runtime/runtime';
import { visualSource } from '@omniviewdev/runtime/ui/v2';
import { QueryClientProvider } from '@tanstack/react-query';
import { lazy, Suspense, useLayoutEffect } from 'react';
import { createRoot } from 'react-dom/client';
import { useThemeCatalog } from './themeCatalog';
import { prepareFirstPaint } from './themeBootstrap';
import { WindowAppearance } from './appearance';
import { followScrollbars } from './shell/scrollbars';
import { WindowLiveMetrics } from './shell/live-metrics/LiveMetrics';
import { PlacementReportContext, type PlacementReport } from './page';
import { TooltipStress } from './parts/TooltipStress';
import { ProfiledWindow } from './perf/perfMark';
import { attachWkPerf, WkPerfCommit, wkperfBarItem } from './perf/wkperf';
import { PluginHostScreen } from './plugins';
import { MountedDocument } from './MountedDocument';
import { ConsentPrompt } from './shell/consent/ConsentPrompt';
import { useInteractive, windowInteractive } from './shell/consent/windowInteractive';
import { providePageTelemetry } from './plugins/loader/pageTelemetry';
import { provideSlotFailureReporter } from './shell/settings/plugins/hostPluginViews';
import { ChromeItemsProvider } from './shell/chrome/hostItems';
import { createQueryClient } from './queryClient';
import { RegistryThemePreviewItem } from './registryThemePreviewItem';
import {
  CaptionBar,
  hostKnowsPage,
  isNativeWindow,
  resolveWindowKind,
  WindowKindScreen,
  WindowSettledContext,
} from './shell';
import { RootBoundary } from './telemetry/RootBoundary';
import { StartupCommit } from './telemetry/StartupCommit';
import { watchRegistryCache } from './shell/plugins-page/registry';

// Only a profiler-launched host has a probe in the page (docs/development-wkperf.md): `undefined` otherwise.
const wkperf = attachWkPerf();
// The window's sign that the build profiles, as an item of the status bar: `undefined` in every build but the profiling build.
const profilingItem = wkperfBarItem();

// What the window shows comes from the plugins: with no parameter and no hash it opens the first page a loaded plugin contributes, and a plugin names its own
// route (a native window cannot take a parameter; docs/ui-next/slices/n19-plugin-seam.md, 2.2). `?screen=` picks one of the host's own pages, which exist for
// development: `parts` (every kit part in every state it has an example for), `tooltip-stress`, and `settings-window` (the content of the app's own Settings window, in a browser page: the seam check and the probes
// open it as they open a window the host has no native window for).
const params = new URLSearchParams(window.location.search);
const screen = params.get('screen');
const container = document.getElementById('root')!;
const firstPaint = prepareFirstPaint(container);
const stopScrollbars = followScrollbars(document);
import.meta.hot?.dispose(stopScrollbars);

function CommitStandalonePaint() {
  useLayoutEffect(() => {
    firstPaint.handoff();
  }, []);
  return null;
}

// The content of the app's Settings window: a chunk of its own, fetched only by a window that is one.
const SettingsWindow = lazy(async () => import('./SettingsWindow'));
// The content of the Report a problem window: a chunk of its own that imports no plugin code (shell/report/window.imports.test.ts).
const ReportWindow = lazy(async () => import('./shell/report/window'));
// The parts page (`?screen=parts`) is a chunk of its own: it holds every kit example, and only a developer opens it.
const App = lazy(async () => import('./App').then(({ App: Frame }) => ({ default: Frame })));
const windowKind = async () =>
  resolveWindowKind({ name: async () => Window.Name(), list: async () => WindowClient.List() });

// The host owns the one QueryClient; no screen builds its own (docs/ui-next/optimisations.md RTM-14, MNR-D8).
const queryClient = createQueryClient({
  onQueryError: (error, queryKey) => {
    windowTelemetry.telemetry.queryFailure(error, queryKey);
  },
});
const stopRegistryCache = watchRegistryCache(queryClient, Events);
import.meta.hot?.dispose(stopRegistryCache);

// The main window's first page, or its state with no tab, has drawn something meaningful: the startup marks take the frame that paints it as `ui_interactive`.
const startupSettled = (): void => {
  pageStartup?.settled();
  windowInteractive.settle();
};

// The first-run consent sheet (plan 01 §2.2): the main window only, ten seconds after its first page settled.
function MainWindowConsent() {
  return <ConsentPrompt interactive={useInteractive()} />;
}

// A plugin's page records under its own name, and only what its manifest declares (plugins/loader/pageTelemetry.ts).
const stopPageTelemetry = providePageTelemetry((pluginId, manifest) =>
  windowTelemetry.telemetry.forPlugin(pluginId, manifest),
);
import.meta.hot?.dispose(stopPageTelemetry);

// A view of a plugin in Settings that threw is a placement error of that plugin (the host's own record of whose view it was); a view that is only missing or slow is no error and is not reported.
const stopSlotFailures = provideSlotFailureReporter(({ pluginId, reason, error }) => {
  if (error !== undefined && reason !== 'timeout') {
    windowTelemetry.telemetry.boundary({ source: 'placement', pluginId })(error);
  }
});
import.meta.hot?.dispose(stopSlotFailures);

function InstalledParts() {
  const catalog = useThemeCatalog();
  return <App catalog={catalog} />;
}

function Screen() {
  if (screen === 'parts') {
    return (
      <Suspense fallback={null}>
        {params.has('installedThemes') ? <InstalledParts /> : <App />}
        <CommitStandalonePaint />
      </Suspense>
    );
  }

  if (screen === 'tooltip-stress') {
    // The tooltip's stress page: `n` triggers, with a tip each unless `mode=plain`.
    return (
      <ThemeProvider>
        <TooltipStress
          count={Number(params.get('n') ?? '1000')}
          withTips={params.get('mode') !== 'plain'}
        />
        <CommitStandalonePaint />
      </ThemeProvider>
    );
  }

  if (screen === 'settings-window') {
    return (
      <WindowAppearance boot={firstPaint}>
        <Suspense fallback={null}>
          <SettingsWindow />
          <MountedDocument role="settings" />
        </Suspense>
      </WindowAppearance>
    );
  }

  return (
    <WindowAppearance boot={firstPaint}>
      <WindowKindScreen
        native={isNativeWindow()}
        resolve={windowKind}
        settings={
          <>
            <SettingsWindow />
            <MountedDocument role="settings" />
          </>
        }
        report={
          <>
            <ReportWindow />
            <MountedDocument role="report" />
          </>
        }
      >
        <ChromeItemsProvider>
          {profilingItem}
          <RegistryThemePreviewItem />
          <WindowSettledContext value={startupSettled}>
            <WindowLiveMetrics>
              <PluginHostScreen />
            </WindowLiveMetrics>
          </WindowSettledContext>
          <MainWindowConsent />
        </ChromeItemsProvider>
      </WindowKindScreen>
    </WindowAppearance>
  );
}

// What a placement's boundary catches is counted under the plugin it names; what nothing else catches, the root boundary counts and answers with a way to reload.
const placementReport: PlacementReport = (error, info, plugin) => {
  windowTelemetry.telemetry.boundary({ source: 'placement', pluginId: plugin })(error, info);
};

// A known limit: the level is `off` until the host answers (telemetry/boot.ts), so a throw in a render before that answer is
// not reported, and the boundary, failed already, does not report that catch again once the answer comes.
const rootReport = windowTelemetry.telemetry.boundary({ source: 'root_boundary' });
const reload = (): void => {
  window.location.reload();
};

// The window stays hidden until its first paint is handed off, so the fallback hands it off too.
const rootFallback = (
  <>
    <CaptionBar />
    <ErrorBody
      title="This window failed to display."
      message="Reload the window to try again."
      action={{ label: 'Reload', onSelect: reload }}
    />
    <CommitStandalonePaint />
  </>
);

// The first reader has the store ask the host for the looks it knows, connections' among them. Asked here, and not with the first draw, the answer is there when the first page is: a tile does not change color under the eye.
visualSource.subscribe('type:', () => undefined);

// One delegated action menu and one tooltip per window, shared by every screen, and the window's visuals for every `ResourceGlyph` (the shell's and the plugins'): the store the backend feeds.
guardHeldKeys(window);
wkperf?.mark('js.react.render.request');
const mount = (): void => {
  createRoot(container).render(
    <ProfiledWindow>
      <StartupCommit startup={pageStartup} />
      <RootBoundary report={rootReport} fallback={rootFallback}>
        <PlacementReportContext value={placementReport}>
          <QueryClientProvider client={queryClient}>
            <VisualSourceProvider source={visualSource}>
              <MenuHost>
                <Screen />
              </MenuHost>
            </VisualSourceProvider>
            <TooltipHost />
            {wkperf && <WkPerfCommit recorder={wkperf} />}
          </QueryClientProvider>
        </PlacementReportContext>
      </RootBoundary>
    </ProfiledWindow>,
  );
};

// A page of a browser (server mode) mounts once the host knows it as a window: nothing it asks before that is answered as its own. The subscription is made here, before the runtime's
// script makes the events socket, and is kept: whoever asks for the socket's state later is told of this one.
if (isNativeWindow()) {
  mount();
} else {
  const awaiting = new Set<() => void>();
  onEventsReconnect(() => {
    for (const opened of awaiting) {
      opened();
    }

    awaiting.clear();
  });
  const nextOpening = async () =>
    new Promise<void>((resolve) => {
      awaiting.add(resolve);
    });
  void hostKnowsPage(async () => WindowClient.List(), nextOpening).then(mount);
}
