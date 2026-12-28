/**
 * In-page fake Wails backend of the archive smoke (bench/app/archive-smoke.mjs). Imported before
 * anything else in ui-next/main.tsx (see bench/app/vite.config.ts), so it is in place before the
 * first binding call. The page reads its starting state from `window.__OV_BENCH__`, which the
 * smoke sets with `addInitScript`. Calls are answered in the page: there is no native backend.
 */
import kubernetesPlugin from 'virtual:bench-kubernetes-plugin';
import { installFakeBackend, handleAll } from './backend';
import { installDefaultFixtures, BENCH_CONNECTION_ID } from './defaults';

export interface BenchConfig {
  /** Plugin ids reported as installed; their UI bundles are loaded from /_/plugins/<id>/assets. */
  plugins?: string[];
  /** Model a new profile with no kubeconfig contexts. */
  emptyConnections?: boolean;
}

const config: BenchConfig = window.__OV_BENCH__ ?? {};
const pluginMeta: Record<string, Record<string, unknown>> = { kubernetes: kubernetesPlugin };

installFakeBackend();
installDefaultFixtures();

const plugins = (config.plugins ?? []).map((id) => ({
  id,
  metadata: pluginMeta[id] ?? { id, name: id, version: '0.0.0-bench' },
  phase: 'Running',
  enabled: true,
  devMode: false,
  capabilities: pluginMeta[id]?.capabilities ?? ['ui'],
}));

const connection = {
  id: BENCH_CONNECTION_ID,
  uid: BENCH_CONNECTION_ID,
  name: 'bench',
  description: '',
  avatar: '',
  labels: {},
  data: {},
  last_refresh: new Date().toISOString(),
};

/** Resource type served by the Kubernetes fixture. */
const POD_KEY = 'k8s:/pods';

handleAll({
  'resource/servicewrapper.GetConnection': () => connection,
  'resource/servicewrapper.GetResourceGroups': () => [
    { id: 'workloads', name: 'Workloads', description: '', icon: '', resources: [POD_KEY] },
  ],
  'resource/servicewrapper.GetSourceStates': (_plugin: string, route: unknown) => ({
    route,
    types: { [POD_KEY]: { state: 'following', mode: 'snapshotAndUpdates', continuity: 'bestEffort',
      count: { kind: 'exact', value: String(config.pods ?? 0) } } },
  }),
  'resource/servicewrapper.GetAllConnectionStates': () => ({}),
  // Startup calls with nothing to report (empty state dir).
  'diagnostics/diagnosticsclient.Log': () => null,
  'devserver/servicewrapper.ListDevServerStates': () => [],
  'exec/servicewrapper.ListSessions': () => [],
  'networker/servicewrapper.ListAllPortForwardSessions': () => [],
  'networker/servicewrapper.RunningPortForwardSessions': () => [],
  // Generated Wails decoders mutate nested fields in place. Each IPC read must get fresh wire
  // data: decoding the previous ListPlugins result again in GetPlugin breaks optional arrays.
  'plugin/servicewrapper.ListPlugins': () => structuredClone(plugins),
  'plugin/servicewrapper.GetPlugin': (id: string) => structuredClone(plugins.find((p) => p.id === id) ?? null),
  'plugin/servicewrapper.GetPluginMeta': (id: string) => structuredClone(pluginMeta[id]) ?? { id, name: id, version: '0.0.0-bench' },
  'plugin/servicewrapper.GetRailLayout': () => ({ entries: plugins.map(({ id }) => ({ id, hidden: false })) }),
  'plugin/devtools/servicewrapper.List': () => ({ plugins: [] }),
  'settings/binding.GetSnapshot': (scope: unknown) => ({
    scope,
    categories: {
      layout: { settings: { document: { value: '{"version":1,"revision":0,"lists":{},"details":{},"chrome":{}}' } } },
    },
  }),
  'plugin/servicewrapper.ListAvailablePlugins': () => [],
  'resource/servicewrapper.ListConnections': () => config.emptyConnections ? [] : [{ id: BENCH_CONNECTION_ID, name: 'bench', labels: {} }],
  'resource/servicewrapper.ListAllConnections': () =>
    Object.fromEntries(plugins.map((p) => [p.id, config.emptyConnections ? [] : [{ id: BENCH_CONNECTION_ID, name: 'bench', labels: {} }]])),
  'resource/servicewrapper.StartConnection': () => ({ connection: { id: BENCH_CONNECTION_ID, name: 'bench', labels: {} }, status: 'CONNECTED' }),
});

window.__ovBench = {};
