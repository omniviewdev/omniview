import '@omniviewdev/kit/styles.css';
import '#host/global.css';
import { MenuHost, ThemeProvider } from '@omniviewdev/kit';
import { createRoot } from 'react-dom/client';
import type { ContextV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { HostRecord } from '@omniviewdev/runtime/ui/v2';
import { PluginHost } from '#host/plugins/host/PluginHost';
import type { ConnectionsApi } from '#host/plugins/host/connections/api';
import { listPage } from '#kube/kinds/list';
import { podDefinition } from '#kube/kinds/pods/definition';
import type { PodRow } from '#kube/kinds/pods/row';
import { measure } from './measure';
import { connection } from './source';

const page = listPage(podDefinition, () => undefined);
const calls = { target: 0, validTarget: 0, rowKey: 0 };
type Resolver = (row: PodRow) => HostRecord | undefined;
const instrumented = new WeakMap<Resolver, Resolver>();

function usePage(context: ContextV1) {
  const view = page.usePage(context);
  const resolver = view.record;
  if (resolver === undefined) return view;
  let counted = instrumented.get(resolver);
  if (counted === undefined) {
    counted = (row) => {
      calls.target += 1;
      const target = resolver(row);
      if (target !== undefined) calls.validTarget += 1;
      return target;
    };
    instrumented.set(resolver, counted);
  }
  return { ...view, record: counted };
}

const entries = [
  {
    id: 'kubernetes',
    name: 'Kubernetes',
    phase: 'ready' as const,
    contribution: {
      plugin: { name: 'Kubernetes' },
      rail: { icon: 'box' as const },
      sidebar: { label: 'Kubernetes', title: 'Kubernetes', nodes: [] },
      home: 'pods',
      pages: {
        pods: {
          ...page,
          usePage,
          definition: {
            ...page.definition,
            getRowKey: (row: PodRow) => {
              calls.rowKey += 1;
              return page.definition.getRowKey(row);
            },
          },
        },
      },
    },
  },
];
const none = () => {};
const subscribe = () => none;
const notAllowed = async () => {
  throw new Error('The isolated benchmark cannot change a connection');
};
const connections: ConnectionsApi = {
  states: async () => ({ kubernetes: [{ connection, readiness: 'CONNECTED' }] }),
  check: notAllowed,
  load: notAllowed,
  start: notAllowed,
  stop: notAllowed,
  remove: notAllowed,
  rename: notAllowed,
  onStatus: subscribe,
  onSync: subscribe,
};
const plugins = { getSnapshot: () => entries, subscribe };
const shells: readonly never[] = [];
const terminals = { shells: { getSnapshot: () => shells, subscribe } };
const link = { plugin: 'kubernetes', page: 'pods', connection: connection.id, params: {} };
const root = createRoot(document.getElementById('root')!);
function mount(key: string) {
  root.render(
    <ThemeProvider>
      <MenuHost>
        <PluginHost
          key={key}
          plugins={plugins}
          inventory="ready"
          link={link}
          terminals={terminals}
          connections={connections}
          onRetry={none}
          onRetryInventory={none}
        />
      </MenuHost>
    </ThemeProvider>,
  );
}

const report = (data: unknown) => {
  (
    window as Window & {
      webkit: { messageHandlers: { result: { postMessage: (json: string) => void } } };
    }
  ).webkit.messageHandlers.result.postMessage(JSON.stringify(data));
};
addEventListener('error', (event) => report({ error: String(event.error || event.message) }));
addEventListener('unhandledrejection', (event) =>
  report({ error: String(event.reason), stack: event.reason?.stack }),
);
measure(mount, () => ({ ...calls })).then(report, (error) =>
  report({
    error: String(error),
    stack: error.stack,
    text: document.body.textContent?.slice(0, 800),
  }),
);
