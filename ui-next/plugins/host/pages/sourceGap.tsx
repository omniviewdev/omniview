import type { DetailChartSection } from '@omniviewdev/runtime/ui/pages/v1';
import { lazy, type ReactNode } from 'react';
import type { TabId, TabsStore } from '../../../shell';
import type * as Window from '../../../shell/data-sources-page/needs/window';
import type { HostConnections } from '../../../shell/connections/contracts';

// What a page read in a connection draws for a chart that needs a source (`DetailChartSection.needsSource`). Its code, and the signals calls it makes, are a chunk that only such a chart loads.

/** A chunk that cannot be read leaves the card as it is: the way in is not the page. */
const Gap = lazy(async (): Promise<typeof Window> =>
  import('../../../shell/data-sources-page/needs/window').catch(() => ({
    default: ({ drawn }) => <>{drawn}</>,
  })),
);

export function sourceGapOf(
  plugin: string,
  connection: string | undefined,
  connections: HostConnections | undefined,
  tabs: TabsStore,
  tabId: TabId,
): ((section: DetailChartSection, drawn: ReactNode, waited: boolean) => ReactNode) | undefined {
  return connection === undefined || connections === undefined
    ? undefined
    : (section, drawn, waited) => (
        <Gap
          about={{ plugin, connection }}
          connections={connections.store}
          tabs={tabs}
          tabId={tabId}
          section={section}
          drawn={drawn}
          waited={waited}
        />
      );
}
