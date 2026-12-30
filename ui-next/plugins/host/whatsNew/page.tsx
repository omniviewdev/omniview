import { ErrorBody, LoadingBody } from '@omniviewdev/kit';
import { lazy, Suspense, useMemo } from 'react';
import { useReportSettled } from '../../../shell/tabs/settle';
import type { HostPageDefinition, HostPageProps } from '../../../shell/hostPages';
import { openerOf } from './opener';

// What every start of the window holds of the page: its name in the palette. The page and the releases it tells of are a chunk that is read when it is opened.

function Failed() {
  useReportSettled(true);
  return <ErrorBody title="Couldn’t load What’s new" />;
}

const Loaded = lazy(async () =>
  import('../../../shell/whats-new/WhatsNewPage').catch(() => ({ default: Failed })),
);

function Page({ tabs, openSettings }: HostPageProps) {
  const opener = useMemo(() => openerOf({ tabs, openSettings }), [tabs, openSettings]);
  return (
    <Suspense fallback={<LoadingBody label="Loading What’s new" columns={1} />}>
      <Loaded opener={opener} />
    </Suspense>
  );
}

/** What changed in Omniview, since the version before the last update or in one release. */
export const whatsNewPage: HostPageDefinition = {
  id: 'whats-new',
  title: 'What’s new',
  icon: 'rocket',
  keywords: "what's new whats release notes changelog changes version",
  layout: 'document',
  settlesItself: true,
  Page,
};
