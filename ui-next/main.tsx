// The kit's stylesheet first: it declares the cascade layer order that every later stylesheet sits in.
import '@omniviewdev/kit/styles.css';
import './global.css';
import { MenuHost, ThemeProvider, TooltipHost, VisualSourceProvider } from '@omniviewdev/kit';
import { WindowClient } from '@omniviewdev/runtime/api';
import { Events, Window } from '@omniviewdev/runtime/runtime';
import { visualSource } from '@omniviewdev/runtime/ui/v2';
import { QueryClientProvider } from '@tanstack/react-query';
import { lazy, Suspense, useLayoutEffect } from 'react';
import { createRoot } from 'react-dom/client';
import { useThemeCatalog } from './themeCatalog';
import { prepareFirstPaint } from './themeBootstrap';
import { WindowAppearance } from './appearance';
import { TooltipStress } from './parts/TooltipStress';
import { ProfiledWindow } from './perf/perfMark';
import { attachWkPerf, WkPerfCommit, wkperfBarItem } from './perf/wkperf';
import { PluginHostScreen } from './plugins';
import { ChromeItemsProvider } from './plugins/host/placements/hostItems';
import { createQueryClient } from './queryClient';
import { RegistryThemePreviewItem } from './registryThemePreviewItem';
import { isNativeWindow, resolveWindowKind, WindowKindScreen } from './shell';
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

function CommitStandalonePaint() {
  useLayoutEffect(() => {
    firstPaint.handoff();
  }, []);
  return null;
}

// The content of the app's Settings window: a chunk of its own, fetched only by a window that is one.
const SettingsWindow = lazy(async () => import('./shell/settings/window'));
// The parts page (`?screen=parts`) is a chunk of its own: it holds every kit example, and only a developer opens it.
const App = lazy(async () => import('./App').then(({ App: Frame }) => ({ default: Frame })));
const windowKind = async () => resolveWindowKind({ name: async () => Window.Name(), list: async () => WindowClient.List() });

// The host owns the one QueryClient; no screen builds its own (docs/ui-next/optimisations.md RTM-14, MNR-D8).
const queryClient = createQueryClient();
const stopRegistryCache = watchRegistryCache(queryClient, Events);
import.meta.hot?.dispose(stopRegistryCache);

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
    // The tooltip's stress page (docs/ui-next/status/1a.4d.md): `n` triggers, with a tip each unless `mode=plain`.
    return (
      <ThemeProvider>
        <TooltipStress count={Number(params.get('n') ?? '1000')} withTips={params.get('mode') !== 'plain'} />
        <CommitStandalonePaint />
      </ThemeProvider>
    );
  }

  if (screen === 'settings-window') {
    return (
      <WindowAppearance boot={firstPaint}>
        <Suspense fallback={null}>
          <SettingsWindow />
        </Suspense>
      </WindowAppearance>
    );
  }

  return (
    <WindowAppearance boot={firstPaint}>
      <WindowKindScreen native={isNativeWindow()} resolve={windowKind} settings={<SettingsWindow />}>
        <ChromeItemsProvider>
          {profilingItem}
          <RegistryThemePreviewItem />
          <PluginHostScreen />
        </ChromeItemsProvider>
      </WindowKindScreen>
    </WindowAppearance>
  );
}

// One delegated action menu and one tooltip per window, shared by every screen, and the window's visuals for every `ResourceGlyph` (the shell's and the plugins'): the store the backend feeds.
wkperf?.mark('js.react.render.request');
createRoot(container).render(
  <ProfiledWindow>
    <QueryClientProvider client={queryClient}>
      <VisualSourceProvider source={visualSource}>
        <MenuHost>
          <Screen />
        </MenuHost>
      </VisualSourceProvider>
      <TooltipHost />
      {wkperf && <WkPerfCommit recorder={wkperf} />}
    </QueryClientProvider>
  </ProfiledWindow>,
);
