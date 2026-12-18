import { useState } from 'react';
import { runtimeLaunchClient, runtimeReportClient } from './runtime';
import type { LaunchClient, ReportClient } from './types';
import { useReport } from './useReport';
import { ReportView } from './view/ReportView';

// The Report a problem window's content: the lazy chunk the entry loads when the window it is in is of kind `report` (`WindowKindScreen`). It imports no plugin loader and no plugin host (`window.imports.test.ts`
// holds that): a plugin of the main window's realm could otherwise read the draft, which holds the logs a person is about to share. The host's window service gives the window its request (`report/launch`).

export type ReportWindowProps = {
  /** The host's report service. Absent: the runtime's. */
  readonly client?: ReportClient | undefined;
  /** The host's window service. Absent: the runtime's. */
  readonly launches?: LaunchClient | undefined;
};

export default function ReportWindow({ client, launches }: ReportWindowProps) {
  const [report] = useState(() => client ?? runtimeReportClient());
  const [window] = useState(() => launches ?? runtimeLaunchClient());
  return <Window client={report} launches={window} />;
}

function Window({ client, launches }: { readonly client: ReportClient; readonly launches: LaunchClient }) {
  const report = useReport(client, launches);
  return <ReportView report={report} />;
}
