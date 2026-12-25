import { ErrorBody, LoadingBody } from '@omniviewdev/kit';
import { lazy, Suspense } from 'react';
import type { HostPageDefinition, HostPageProps } from '../../plugins/host/hostPages';
import { useReportSettled } from '../tabs/settle';
import { DATA_SOURCES_PAGE } from './route';

// What every start of the window holds of the Data sources page: its name in the rail of tabs and the palette. The page and the calls it makes are a chunk that is read when it is opened.

function Failed() {
  useReportSettled(true);
  return <ErrorBody title="Couldn't load Data sources" />;
}

const Loaded = lazy(async () => import('./windowPage').catch(() => ({ default: Failed })));

/** `ui-next/plugins/host/PluginHost.tsx` registers it (`registerHostPage`). */
export const dataSourcesPage: HostPageDefinition = {
  id: DATA_SOURCES_PAGE,
  title: 'Data sources',
  icon: 'cable',
  layout: 'frame',
  settlesItself: true,
  Page: (props: HostPageProps) => (
    <Suspense fallback={<LoadingBody label="Loading data sources" columns={1} />}>
      <Loaded {...props} />
    </Suspense>
  ),
};
