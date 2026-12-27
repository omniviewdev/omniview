import type { StartResourceActionRequest } from '../activity/types';
import { encodeActivityRequestJSON } from '../resource/v2/requestJSON';
import type { Approval, HostStartResourceActionRequest } from './hostTypes';
import { runRecordedAction, type ActionReceiptObserver } from './service';

function startTrackedAction(request: HostStartResourceActionRequest, resourceOnly: boolean, observe?: ActionReceiptObserver, approval?: Approval) {
  const { pluginID } = request;
  const encoded = encodeActivityRequestJSON(request, [pluginID, 'tracked'], resourceOnly);
  return runRecordedAction(pluginID, 'tracked', encoded, observe, approval);
}

export const startResourceAction = (request: HostStartResourceActionRequest, observe?: ActionReceiptObserver, approval?: Approval) =>
  startTrackedAction(request, false, observe, approval);

export const startResourceOnlyAction = (request: StartResourceActionRequest) =>
  startTrackedAction(request, true);
