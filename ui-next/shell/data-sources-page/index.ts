import { openHostPage } from '../../plugins/host/hostPages';
import { credentialsPage } from '../credentials-page';
import { credentialsClient } from '../credentials-page/service';
import { createDataSourcesPage } from './DataSourcesPage';
import { datasourcesClient } from './service';

// The Data sources page of the host, over the real signals and credential services. `ui-next/plugins/host/PluginHost.tsx` registers it (`registerHostPage`); a test registers `createDataSourcesPage(deps)` over services of its own instead.
// The generated binding of the signals service's datasource calls is imported by `service.ts` alone and is not exported from here or from any module a plugin imports.
export { createDataSourcesPage, DATA_SOURCES_PAGE, DATA_SOURCES_ROUTE } from './DataSourcesPage';
export type { DataSourcesPageDeps } from './DataSourcesPage';

export const dataSourcesPage = createDataSourcesPage({
  client: datasourcesClient,
  credentials: credentialsClient,
  openCredentials: (tabs) => {
    openHostPage(tabs, credentialsPage, 'data-sources');
  },
});
