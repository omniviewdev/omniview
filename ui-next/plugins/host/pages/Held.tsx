import { EmptyState, PageHeader, ViewFrame, type IconName } from '@omniviewdev/kit';
import type { ContributionV1, PageV1, ShellScopeFace } from '@omniviewdev/runtime/ui/pages/v1';
import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { useLayoutEffect } from 'react';
import type { PageSignIn } from '../../../page/signIn';
import { useReportSettled, type Route, type TabsStore } from '../../../shell';
import { labelOf } from '../../../shell/connections/labels';
import type { ConnectionsStore } from '../../../shell/connections/contracts';
import type { HostConnection } from '../../../shell/connections/types';
import { routeKey } from '../context/contributions';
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
  readonly found: PageV1 | undefined;
  readonly contribution: ContributionV1;
};

/** That header: the connection, as the control it is on every page, and the plugin's dimensions where the page would have them (a detail page reads one object and has none). It draws nothing. */
function Header({
  name,
  header: { frames, route, tabs, tabId, found, contribution },
}: {
  readonly name: string;
  readonly header: HeldHeader;
}) {
  const generation = useRouteGeneration(frames, route);
  useLayoutEffect(() => {
    const face = tabs.getSnapshot().tabs[tabId]?.face;
    // The page's own header, with what was chosen in it, stays.
    if (
      face === undefined ||
      frames.get(routeKey(route))?.scope?.some((one) => one.role === 'connection') === true
    ) {
      return;
    }

    const scopes = contribution.scopes ?? [];
    const followed =
      found?.kind === 'detail'
        ? []
        : found?.kind === 'custom'
          ? scopes.filter(({ dimension }) => found.dimensions?.includes(dimension))
          : scopes;
    const scope: ShellScopeFace[] = [
      { label: 'Connection', icon: 'server', text: name, role: 'connection' },
      ...followed.map((one) => ({
        label: one.label,
        icon: one.icon,
        text: one.words.all,
        dimension: one.dimension,
      })),
    ];
    frames.publish(routeKey(route), {
      tab: { title: face.title, icon: face.icon as IconName },
      path: face.path.map((crumb) => crumb.label),
      scope,
    });
  }, [name, frames, route, tabs, tabId, found, contribution, generation]);
  return null;
}

/** What the host says in the place of a page of a held connection (`HeldPage`). A chunk of its own: most windows never draw it. */
export default function Held({
  entry,
  store,
  header,
  signIn,
}: {
  readonly entry: HostConnection;
  readonly store: ConnectionsStore | undefined;
  readonly header: HeldHeader | undefined;
  /** What a connection whose login was refused, or is not done, offers in the place of Connect. */
  readonly signIn: PageSignIn | undefined;
}) {
  useReportSettled(true);
  // The host holds it itself, and no person disconnected it: its plugin keeps stopping.
  const stopped = entry.held && entry.state === 'failed' ? entry.reason : undefined;
  return (
    <>
      <SelectionCleared />
      {header === undefined ? null : <Header name={labelOf(entry)} header={header} />}
      {entry.state === 'connecting' ? (
        <PlaceholderPage
          title={labelOf(entry)}
          identity={connectionIdentity(entry)}
          state={{ kind: 'loading' }}
        />
      ) : (
        <ViewFrame
          label={labelOf(entry)}
          header={<PageHeader title={labelOf(entry)} identity={connectionIdentity(entry)} />}
        >
          <EmptyState
            busy={signIn?.title !== undefined}
            icon="unplug"
            title={signIn?.title ?? stopped ?? 'Disconnected'}
            hint={entry.reason === '' || entry.reason === stopped ? undefined : entry.reason}
            action={
              signIn === undefined
                ? {
                    label: 'Connect',
                    onSelect: () => {
                      // A start never rejects: why it failed is what the connection then says, on the page.
                      store?.connect(entry.plugin, entry.key).catch(() => undefined);
                    },
                  }
                : { label: signIn.label, onSelect: signIn.onSelect }
            }
          />
        </ViewFrame>
      )}
    </>
  );
}
