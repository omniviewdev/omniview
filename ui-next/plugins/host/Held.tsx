import { EmptyState, PageHeader, ViewFrame, type IconName } from '@omniviewdev/kit';
import type { ScopeDimensionV1, ShellScopeFace } from '@omniviewdev/runtime/ui/pages/v1';
import { useLayoutEffect } from 'react';
import { useReportSettled, type Route, type TabsStore } from '../../shell';
import type { ConnectionsStore } from './connections/store';
import type { HostConnection } from './connections/types';
import { routeKey } from './contributions';
import type { PageFrames } from './frameLifetime';
import { SelectionCleared } from './pageSelection';
import { PlaceholderPage } from './PlaceholderPage';
import { useRouteGeneration } from './useRouteGeneration';

/** What the header of a held page is made of, where the page published none with its connection: it was held before it was drawn with it. */
export type HeldHeader = {
  readonly frames: PageFrames;
  readonly route: Route;
  readonly tabs: TabsStore;
  readonly tabId: string;
  readonly kind: string | undefined;
  /** The dimensions a custom page follows. */
  readonly dimensions: readonly string[] | undefined;
  /** The dimensions the plugin declared (SC1). */
  readonly scopes: readonly ScopeDimensionV1[] | undefined;
};

/** That header: the connection, as the control it is on every page, and the plugin's dimensions where the page would have them (a detail page reads one object and has none). It draws nothing. */
function Header({ name, header: { frames, route, tabs, tabId, kind, dimensions, scopes = [] } }: { readonly name: string; readonly header: HeldHeader }) {
  const generation = useRouteGeneration(frames, route);
  useLayoutEffect(() => {
    const face = tabs.getSnapshot().tabs[tabId]?.face;
    // The page's own header, with what was chosen in it, stays.
    if (face === undefined || frames.get(routeKey(route))?.scope?.some((one) => one.role === 'connection') === true) {
      return;
    }

    const followed = kind === 'detail' ? [] : kind === 'custom' ? scopes.filter(({ dimension }) => dimensions?.includes(dimension)) : scopes;
    const scope: ShellScopeFace[] = [{ label: 'Connection', icon: 'server', text: name, role: 'connection' }, ...followed.map((one) => ({ label: one.label, icon: one.icon, text: one.words.all, dimension: one.dimension }))];
    frames.publish(routeKey(route), { tab: { title: face.title, icon: face.icon as IconName }, path: face.path.map((crumb) => crumb.label), scope });
  }, [name, frames, route, tabs, tabId, kind, dimensions, scopes, generation]);
  return null;
}

/** What the host says in the place of a page of a held connection (`HeldPage`). A chunk of its own: most windows never draw it. */
export default function Held({ entry, store, header }: { readonly entry: HostConnection; readonly store: ConnectionsStore | undefined; readonly header: HeldHeader | undefined }) {
  useReportSettled(true);
  return (
    <>
      <SelectionCleared />
      {header === undefined ? null : <Header name={entry.name} header={header} />}
      {entry.state === 'connecting' ? <PlaceholderPage title={entry.name} state={{ kind: 'loading' }} /> : (
        <ViewFrame label={entry.name} header={<PageHeader title={entry.name} />}>
          <EmptyState icon="unplug" title="Disconnected" action={{ label: 'Connect', onSelect: () => {
            // A start never rejects: why it failed is what the connection then says, on the page.
            store?.connect(entry.plugin, entry.key).catch(() => undefined);
          } }} />
        </ViewFrame>
      )}
    </>
  );
}
