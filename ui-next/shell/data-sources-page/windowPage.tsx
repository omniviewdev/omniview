import { openHostPage, type HostPageProps } from '../../plugins/host/hostPages';
import { credentialsPage } from '../credentials-page';
import { credentialsClient } from '../credentials-page/service';
import { pluginsPage } from '../plugins-page';
import { useReportSettled } from '../tabs/settle';
import { createDataSourcesPage } from './DataSourcesPage';
import { datasourcesClient } from './service';

// The page over the real signals and credential services. The generated binding of the signals service's datasource calls is imported by `service.ts` alone and is not exported from here or from any module a plugin imports.

const page = createDataSourcesPage({
  client: datasourcesClient,
  credentials: credentialsClient,
  openCredentials: (tabs) => {
    openHostPage(tabs, credentialsPage, 'data-sources');
  },
  openPlugins: (tabs) => {
    openHostPage(tabs, pluginsPage, 'data-sources');
  },
});

export default function WindowPage(props: HostPageProps) {
  useReportSettled(true);
  return <page.Page {...props} />;
}
