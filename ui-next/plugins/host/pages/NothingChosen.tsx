import { EmptyState, PageHeader, ViewFrame, type IconName } from '@omniviewdev/kit';
import { useLayoutEffect } from 'react';
import { useReportSettled } from '../../../shell';
import { focusShownPage } from '../../../shell/tabs/pageFocus';
import type { TabRoute } from '../../../shell/core/tabs';
import { connectionNameOf, type ConnectionNames } from '../../../shell/connections/connectionName';
import type { ResolvedConnection } from '../context/connection';
import type { PageFrames } from './frameLifetime';
import { SelectionCleared } from './pageSelection';
import { askForConnectionPicker } from '../connections/picker';
import { routeKey } from '../context/contributions';
import { useRouteGeneration } from './useRouteGeneration';

type NothingChosenProps = {
  readonly frames: PageFrames;
  readonly route: TabRoute;
  /** The names the window holds: the connection that is gone is said by the one it had. */
  readonly names: ConnectionNames;
  readonly pluginName: string;
  readonly title: string;
  readonly icon: IconName;
  readonly without: Extract<ResolvedConnection, { kind: 'gone' | 'unchosen' | 'reading' }>;
  /** Opens the plugin's own page of its connections, for a plugin that has one. */
  readonly onConnections: (() => void) | undefined;
};

/**
 * What the host says in the place of a page that has no connection to be read in: none is chosen, the one it names is gone, or the host does not have the plugin's first list yet. It publishes the lane with the connection face, so that
 * the picker is there, and its button opens it. A chunk of its own: most windows never draw it.
 */
export default function NothingChosen({
  frames,
  route,
  names,
  pluginName,
  title,
  icon,
  without,
  onConnections,
}: NothingChosenProps) {
  useReportSettled(true);
  const generation = useRouteGeneration(frames, route);
  const none = without.kind === 'gone' && !without.others;
  const isReading = without.kind === 'reading';
  const hint =
    without.kind === 'gone'
      ? `${connectionNameOf(undefined, names, route.plugin, without.key) ?? 'This connection'} is not in the list any more.`
      : undefined;
  useLayoutEffect(() => {
    // With none listed, or none read yet, there is no picker to have, and so no face of one. The face has no text, which the window would take for the connection's name.
    frames.publish(routeKey(route), {
      tab: { title, icon },
      path: [pluginName, title],
      scope:
        none || isReading
          ? undefined
          : [{ label: 'Connection', role: 'connection', icon: 'server', text: '' }],
    });
  }, [frames, route, pluginName, title, icon, none, isReading, generation]);
  // The page that was here is hidden with the keyboard in it: it goes to what is in its place.
  useLayoutEffect(() => {
    const active = document.activeElement;
    if (active === document.body || active?.closest('[data-page-slot] [style*="display: none"]')) {
      focusShownPage();
    }
  }, []);
  return (
    <>
      <SelectionCleared />
      <ViewFrame label={title} header={<PageHeader title={title} />}>
        {isReading ? (
          <EmptyState icon="server" title="Reading connections…" />
        ) : none ? (
          <EmptyState
            icon="server"
            title="No connections"
            hint={hint}
            action={
              onConnections === undefined
                ? undefined
                : { label: 'Connections', onSelect: onConnections }
            }
          />
        ) : (
          <EmptyState
            icon="server"
            title="Choose a connection"
            hint={hint}
            action={{ label: 'Choose connection', onSelect: askForConnectionPicker }}
          />
        )}
      </ViewFrame>
    </>
  );
}
