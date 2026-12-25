import { EmptyState, PageHeader, ViewFrame } from '@omniviewdev/kit';
import { Activity, useState, useSyncExternalStore, type ReactNode } from 'react';
import { useReportSettled } from '../../shell';
import type { HostConnections } from './connections';
import { SelectionCleared } from './pageSelection';
import { PlaceholderPage } from './PlaceholderPage';

// A connection a person disconnected is held by the host: no window starts it until they connect it again. The pages read in it are not run meanwhile, so that none asks for it (a plugin's page may connect a stopped connection by
// itself), and the host says Disconnected and offers the person's Connect in their place. A page that was on screen is hidden and not thrown away: what was typed in it stays.

const NEVER = (): (() => void) => () => undefined;

export function HeldPage({ connections, plugin, connection, title, children }: {
  readonly connections: HostConnections | undefined;
  readonly plugin: string;
  /** The connection the page is read in; `undefined`: none. */
  readonly connection: string | undefined;
  readonly title: string;
  readonly children: ReactNode;
}) {
  const standing = useSyncExternalStore(connections?.store.subscribe ?? NEVER, () => {
    const entry = connections?.store.getSnapshot().connections.find((candidate) => candidate.plugin === plugin && candidate.key === connection);
    if (entry?.held !== true || entry.state === 'connected') {
      return 'free';
    }

    return entry.state === 'connecting' ? 'connecting' : 'held';
  });
  // A page that was held from the start is not drawn at all.
  const [ran, setRan] = useState(false);
  if (standing === 'free' && !ran) {
    setRan(true);
  }

  return (
    <>
      {ran ? <Activity mode={standing === 'free' ? 'visible' : 'hidden'}>{children}</Activity> : null}
      {standing === 'free' ? null : (
        <Held title={title} connecting={standing === 'connecting'} connect={() => {
          // A start never rejects: why it failed is what the connection then says, on the page.
          connections?.store.connect(plugin, connection ?? '').catch(() => undefined);
        }} />
      )}
    </>
  );
}

function Held({ title, connecting, connect }: { readonly title: string; readonly connecting: boolean; readonly connect: () => void }) {
  useReportSettled(true);
  return (
    <>
      <SelectionCleared />
      {connecting ? <PlaceholderPage title={title} state={{ kind: 'loading' }} /> : (
        <ViewFrame label={`${title} content`} header={<PageHeader title={title} />}>
          <EmptyState icon="unplug" title="Disconnected" action={{ label: 'Connect', onSelect: connect }} />
        </ViewFrame>
      )}
    </>
  );
}
