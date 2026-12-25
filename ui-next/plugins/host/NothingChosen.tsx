import { EmptyState, PageHeader, ViewFrame, type IconName } from '@omniviewdev/kit';
import { useLayoutEffect } from 'react';
import { useReportSettled, type Route } from '../../shell';
import type { PageFrames } from './frameLifetime';
import { SelectionCleared } from './pageSelection';
import { routeKey } from './contributions';
import { useRouteGeneration } from './useRouteGeneration';

type NothingChosenProps = {
  readonly frames: PageFrames;
  readonly route: Route;
  readonly pluginName: string;
  readonly title: string;
  readonly icon: IconName;
  /** The page names a connection that the plugin no longer lists. */
  readonly gone: boolean;
};

/**
 * What the host says in the place of a page that has no connection to be read in: none is chosen, or the one it names is gone. It publishes the lane with the connection face, so that
 * the picker is there, and its button opens it. A chunk of its own: most windows never draw it.
 */
export default function NothingChosen({ frames, route, pluginName, title, icon, gone }: NothingChosenProps) {
  useReportSettled(true);
  const generation = useRouteGeneration(frames, route);
  useLayoutEffect(() => {
    frames.publish(routeKey(route), { tab: { title, icon }, path: [pluginName, title], scope: [{ label: 'Connection', role: 'connection', icon: 'server', text: 'Choose connection' }] });
  }, [frames, route, pluginName, title, icon, generation]);
  return (
    <>
      <SelectionCleared />
      <ViewFrame label={title} header={<PageHeader title={title} />}>
        <EmptyState icon="server" title="Choose a connection" hint={gone ? 'This connection is not in the list any more.' : undefined} action={{ label: 'Choose connection', onSelect: () => {
          document.querySelector<HTMLElement>('[data-shell-part="scopeFace"][aria-haspopup="listbox"][data-scope-face="Connection"]')?.click();
        } }} />
      </ViewFrame>
    </>
  );
}
