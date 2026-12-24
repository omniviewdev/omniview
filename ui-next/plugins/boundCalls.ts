import type * as Runtime from '@omniviewdev/runtime/ui/v2';
import { boundTo } from '../../packages/omniviewdev-runtime/src/hooks/boundPlugin';

// The functions of the curated entry (`@omniviewdev/runtime/ui/v2`) that read or open something of a plugin, each made for one plugin whatever its caller passes or omits. A plugin's own page (`loader/importBundle.ts`) and a contributor
// (`host/extensionRuntime.ts`) are both given these. It closes what the host links, not what a script can reach on `globalThis`: a plugin is trusted code in the host's realm (R10).
//
// Options are built anew with the plugin's id last, so the caller's own object, which may hold a getter or another id, is read once here and never handed on. A hook also runs bound (`boundTo`), so that no plugin context it renders under says another.

/** The member of the caller's value, when it is the value's own data: no getter is run. */
function ownData(value: unknown, name: string): unknown {
  if (typeof value !== 'object' || value === null) {
    return undefined;
  }

  try {
    return Object.getOwnPropertyDescriptor(value, name)?.value;
  } catch {
    // A proxy that throws as it is described names nothing; what reads it next says what is wrong with it.
    return undefined;
  }
}

/** `named` hears the plugin id that each call said of itself, when it said one. */
export function boundCalls(plugin: string, runtime: typeof Runtime, named: (said: unknown) => void = () => undefined) {
  const hearing = <Held>(options: Held, member: string): Held => {
    named(ownData(options, member));
    return options;
  };

  const readiness = boundTo(plugin, runtime.useConnectionReadiness);
  const metadata = boundTo(plugin, runtime.useConnectionMetadata);
  const connections = boundTo(plugin, runtime.useConnections);
  const resourceTypes = boundTo(plugin, runtime.useResourceTypes);
  const target = boundTo(plugin, runtime.useResolvedResourceTarget);
  const binding = boundTo(plugin, runtime.useBinding);
  const signalCatalog = boundTo(plugin, runtime.useSignalCatalog);
  const signalQuery = boundTo(plugin, runtime.useSignalQuery);
  const signalDemand = boundTo(plugin, runtime.useTableSignalDemand);
  const signalEvents = boundTo(plugin, runtime.useSignalEvents);
  return {
    // Bound hooks read the bound plugin's subjects whatever a subject says (`useSignalQuery`), so the caller's values are handed on as they are and read once, without their getters.
    useSignalCatalog: subject => {
      named(ownData(subject, 'pluginId'));
      return signalCatalog(subject);
    },
    useSignalQuery: options => {
      named(ownData(ownData(ownData(options, 'subjects'), '0'), 'pluginId'));
      return signalQuery(options);
    },
    useConnectionReadiness: options => readiness({ ...hearing(options, 'pluginID'), pluginID: plugin }),
    useConnectionMetadata: options => metadata({ ...hearing(options, 'pluginID'), pluginID: plugin }),
    useConnections: options => connections({ ...hearing(options, 'plugin'), plugin }),
    useResourceTypes: options => resourceTypes({ ...hearing(options, 'pluginID'), pluginID: plugin }),
    useResolvedResourceTarget: options => target({ ...hearing(options, 'pluginID'), pluginID: plugin }),
    // The plugin of a binding is the bound one, whatever the binding names: `useBinding` writes it.
    useBinding: ((asked, projection) => binding(hearing(asked, 'plugin'), projection)) as typeof Runtime.useBinding,
    // The measurements of the plugin's own resources: the owner a metric hook names is the plugin whose resources are measured.
    useMetricCatalog: options => runtime.useMetricCatalog({ ...hearing(options, 'ownerPluginID'), ownerPluginID: plugin }),
    useMetricObservation: options => runtime.useMetricObservation({ ...hearing(options, 'ownerPluginID'), ownerPluginID: plugin }),
    useTableMetricObservation: options => runtime.useTableMetricObservation({ ...hearing(options, 'ownerPluginID'), ownerPluginID: plugin }),
    useTableSignalDemand: options => signalDemand({ ...hearing(options, 'ownerPluginID'), ownerPluginID: plugin }),
    useSignalEvents: options => {
      named(ownData(ownData(options, 'subject'), 'pluginId'));
      return signalEvents(options);
    },
    // oxlint-disable-next-line typescript/promise-function-async -- the entry's own promise is the answer, and a call that throws throws
    listConnections: options => runtime.listConnections({ ...hearing(options, 'plugin'), plugin }),
    openLogSession: (request, options) => runtime.openLogSession({ ...hearing(request, 'plugin'), plugin }, options),
    openSignalLogs: (request, options) => runtime.openSignalLogs({ ...hearing(request, 'plugin'), plugin }, options),
  } satisfies Partial<typeof Runtime>;
}
