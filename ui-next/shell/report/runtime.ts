import { WindowClient } from '@omniviewdev/runtime/api';
import { Events, Window } from '@omniviewdev/runtime/runtime';
import { isNativeWindow } from '../core/native';
import { ReportBinding, TelemetryBinding } from './hostReportClient';
import type { CaptureClient, Launch, LaunchClient, ReportClient } from './types';

// The production clients over the generated bindings. This module and the ones it imports are all the Report window loads of the host: no plugin loader, no plugin host.

export function runtimeReportClient(): ReportClient {
  return {
    begin: async (launch) => ReportBinding.Begin(launch),
    rebuild: async (request) =>
      ReportBinding.Rebuild({ ...request, hideMore: [...request.hideMore] }),
    setItem: async (id, on) => ReportBinding.SetItem(id, on),
    preview: async (id) => ReportBinding.Preview(id),
    saveBundle: async (form, extra) =>
      ReportBinding.SaveBundle(form, { ...extra, images: [...extra.images] }),
    prepare: async (form, extra) =>
      ReportBinding.Prepare(form, { ...extra, images: [...extra.images] }),
    submit: async (revision) => ReportBinding.Submit(revision),
    cancel: async () => ReportBinding.Cancel(),
    discard: async () => ReportBinding.Discard(),
  };
}

export function runtimeCaptureClient(): CaptureClient {
  return {
    retro: async () => TelemetryBinding.TakeSlownessRetro(),
    start: async (plugin) => TelemetryBinding.StartSlownessRecording(plugin),
    stop: async () => TelemetryBinding.StopSlownessRecording(),
    status: async () => TelemetryBinding.SlownessStatus(),
  };
}

function isLaunch(value: unknown): value is Launch {
  return (
    typeof value === 'object' &&
    value !== null &&
    'requestId' in value &&
    typeof value.requestId === 'number' &&
    'category' in value &&
    typeof value.category === 'string'
  );
}

/** The window service as the Report window reads it: `GetReportLaunch` and the `report/launch` event (`backend/window/report.go`). */
export function runtimeLaunchClient(): LaunchClient {
  return {
    current: async () => WindowClient.GetReportLaunch(),
    unsaved: !isNativeWindow()
      ? undefined
      : async (drafts) => WindowClient.SetUnsaved(await Window.Name(), [...drafts]),
    onLaunch: (listener) =>
      Events.On('report/launch', (event) => {
        const data: unknown = event.data;
        if (isLaunch(data)) {
          listener(data);
        }
      }),
  };
}
