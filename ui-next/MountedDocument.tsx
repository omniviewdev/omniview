import { ExtensionDiagnosticsClient } from '@omniviewdev/runtime/api';
import { Events } from '@omniviewdev/runtime/runtime';
import { useEffect, useEffectEvent } from 'react';
import {
  developmentDocument,
  observeDocument,
} from '../packages/omniviewdev-runtime/src/documentObservation';
import { sweepSessions } from '../packages/omniviewdev-runtime/src/signals/ids';
import type { PluginStore } from './plugins/loader/pluginStore';
import type { Inventory } from './plugins/host/window/useInstalledPlugins';

type Props =
  | { role: 'workspace'; store: PluginStore; inventory: Inventory['state'] }
  | { role: 'report' | 'settings' };

/** Sample the actual plugin store on demand, without subscribing or rotating the lease on each update. */
export function MountedDocument(props: Props) {
  const read = useEffectEvent(() => ({
    shell: 'next' as const,
    role: props.role,
    inventory: props.role === 'workspace' ? props.inventory : undefined,
    plugins:
      props.role === 'workspace'
        ? props.store
            .getSnapshot()
            .map((entry) => ({
              id: entry.id,
              phase: entry.phase === 'failed' ? 'error' : entry.phase,
              generation: entry.generation,
              failureKind: entry.phase === 'failed' ? entry.failure.kind : undefined,
            }))
        : [],
  }));
  useEffect(
    () =>
      developmentDocument
        ? observeDocument(ExtensionDiagnosticsClient, Events.On, () => read())
        : undefined,
    [],
  );
  // A page that was loaded again is the same window: the signal sessions that the last one held are closed at the start of this one.
  useEffect(() => {
    void sweepSessions();
  }, []);
  return null;
}
