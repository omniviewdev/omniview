import { ErrorBody, LoadingBody } from '@omniviewdev/kit';
import { lazy, Suspense } from 'react';
import type { HostPageDefinition, HostPageProps } from '../../../shell/hostPages';
import { useReportSettled } from '../../../shell/tabs/settle';
import { RESOURCE_VISUALS_PAGE } from './route';

// What every start of the window holds of the page: its name in the palette. The page and the calls it makes are a chunk that is read when it is opened.

function Failed() {
  useReportSettled(true);
  return <ErrorBody title="Couldn't load Resource Visuals" />;
}

const Loaded = lazy(async () => import('./windowPage').catch(() => ({ default: Failed })));

export const resourceVisualsPage: HostPageDefinition = {
  id: RESOURCE_VISUALS_PAGE,
  title: 'Resource Visuals',
  icon: 'paintbrush',
  keywords: 'icons glyphs colors rules packs appearance',
  layout: 'frame',
  settlesItself: true,
  Page: (props: HostPageProps) => (
    <Suspense fallback={<LoadingBody label="Loading Resource Visuals" columns={1} />}>
      <Loaded {...props} />
    </Suspense>
  ),
};
