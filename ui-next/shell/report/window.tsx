import { useEffect, useState } from 'react';
import { reportDrafts } from '../core/drafts';
import { browserCodec, type ImageCodec } from './images/codec';
import { runtimeCaptureClient, runtimeLaunchClient, runtimeReportClient } from './runtime';
import type { CaptureClient, LaunchClient, ReportClient } from './types';
import { useReport } from './useReport';
import { ReportView } from './view/ReportView';

// The Report a problem window's content: the lazy chunk the entry loads when the window it is in is of kind `report` (`WindowKindScreen`). It imports no plugin loader and no plugin host (`window.imports.test.ts`
// holds that): a plugin of the main window's realm could otherwise read the draft, which holds the logs a person is about to share. The host's window service gives the window its request (`report/launch`).

export type ReportWindowProps = {
  /** The host's report service. Absent: the runtime's. */
  readonly client?: ReportClient | undefined;
  /** The host's window service. Absent: the runtime's. */
  readonly launches?: LaunchClient | undefined;
  /** The host's slowness capture. Absent: the runtime's. */
  readonly capture?: CaptureClient | undefined;
  /** Decodes and re-encodes screenshots. Absent: the browser's. */
  readonly images?: ImageCodec | undefined;
};

export default function ReportWindow({ client, launches, capture, images }: ReportWindowProps) {
  const [report] = useState(() => client ?? runtimeReportClient());
  const [window] = useState(() => launches ?? runtimeLaunchClient());
  const [slowness] = useState(() => capture ?? runtimeCaptureClient());
  const [codec] = useState(() => images ?? browserCodec);
  // What is written and not sent, which the host asks about before this window closes or the app quits.
  const tell = window.unsaved;
  useEffect(() => (tell === undefined ? undefined : reportDrafts(tell).stop), [tell]);
  return <Window client={report} launches={window} capture={slowness} codec={codec} />;
}

function Window({
  client,
  launches,
  capture,
  codec,
}: {
  readonly client: ReportClient;
  readonly launches: LaunchClient;
  readonly capture: CaptureClient;
  readonly codec: ImageCodec;
}) {
  const report = useReport(client, launches, capture, codec);
  return <ReportView report={report} codec={codec} />;
}
