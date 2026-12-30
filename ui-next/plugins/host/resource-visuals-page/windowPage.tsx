import type { HostPageProps } from '../../../shell/hostPages';
import { runtimeClient } from '../../../shell/settings/runtime';
import { useReportSettled } from '../../../shell/tabs/settle';
import { ResourceVisualsPage } from './ResourceVisualsPage';
import { visualEngine } from './service';

// The page over the real engine and settings. The generated binding of the engine's editing calls is imported by `service.ts` alone.

export default function WindowPage({ connections, plugins }: HostPageProps) {
  useReportSettled(true);
  return (
    <ResourceVisualsPage
      engine={visualEngine}
      settings={runtimeClient}
      connections={connections?.store}
      plugins={plugins}
    />
  );
}
