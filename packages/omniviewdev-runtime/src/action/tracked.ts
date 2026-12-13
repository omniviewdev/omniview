import type { StartResourceActionRequest } from '../activity/types';
import { encodeActivityRequestJSON } from '../resource/v2/requestJSON';
import type { HostStartResourceActionRequest } from './hostTypes';
import { runRecordedAction, type ActionReceiptObserver } from './service';

function startTrackedAction(request: HostStartResourceActionRequest, resourceOnly: boolean, observe?: ActionReceiptObserver) {
  const { pluginID } = request;
  const encoded = encodeActivityRequestJSON(request, [pluginID, 'tracked'], resourceOnly);
  return runRecordedAction(pluginID, 'tracked', encoded, observe);
}

export const startResourceAction = (request: HostStartResourceActionRequest, observe?: ActionReceiptObserver) =>
  startTrackedAction(request, false, observe);

export const startResourceOnlyAction = (request: StartResourceActionRequest) =>
  startTrackedAction(request, true);
