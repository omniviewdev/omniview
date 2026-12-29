import { EmptyState, PageHeader, ViewFrame, type IconName } from '@omniviewdev/kit';
import { useLayoutEffect } from 'react';
import { useReportSettled, type Route } from '../../../shell';
import type { PageFrames } from './frameLifetime';
import { SelectionCleared } from './pageSelection';
import { askForConnectionPicker } from '../connections/picker';
import { routeKey } from '../context/contributions';
import { useRouteGeneration } from './useRouteGeneration';

type NothingChosenProps = {
  readonly frames: PageFrames;
  readonly route: Route;
  readonly pluginName: string;
  readonly title: string;
  readonly icon: IconName;
  /** None of several is chosen, the page names one the plugin no longer lists, the plugin lists none at all, or the host does not have its first list yet. */
  readonly without: 'unchosen' | 'gone' | 'none' | 'reading';
  /** Opens the plugin's own page of its connections, for a plugin that has one. */
  readonly onConnections: (() => void) | undefined;
};

/**
 * What the host says in the place of a page that has no connection to be read in: none is chosen, or the one it names is gone. It publishes the lane with the connection face, so that
 * the picker is there, and its button opens it. A chunk of its own: most windows never draw it.
 */
export default function NothingChosen({
  frames,
  route,
  pluginName,
  title,
  icon,
  without,
  onConnections,
}: NothingChosenProps) {
  useReportSettled(true);
  const generation = useRouteGeneration(frames, route);
  useLayoutEffect(() => {
    // With none listed there is no picker to have, and so no face of one.
    frames.publish(routeKey(route), {
      tab: { title, icon },
      path: [pluginName, title],
      scope:
        without === 'none' || without === 'reading'
          ? undefined
          : [
              {
                label: 'Connection',
                role: 'connection',
                icon: 'server',
                text: 'Choose connection',
              },
            ],
    });
  }, [frames, route, pluginName, title, icon, without, generation]);
  return (
    <>
      <SelectionCleared />
      <ViewFrame label={title} header={<PageHeader title={title} />}>
        {without === 'reading' ? (
          <EmptyState icon="server" title="Reading connections…" />
        ) : without === 'none' ? (
          <EmptyState
            icon="server"
            title="No connections"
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
            hint={without === 'gone' ? 'This connection is not in the list any more.' : undefined}
            action={{ label: 'Choose connection', onSelect: askForConnectionPicker }}
          />
        )}
      </ViewFrame>
    </>
  );
}
