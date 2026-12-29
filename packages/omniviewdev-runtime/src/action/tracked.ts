import { encodeActivityRequestJSON } from '../resource/v2/requestJSON';
import type { Approval, HostStartResourceActionRequest } from './hostTypes';
import { runRecordedAction, type ActionReceiptObserver } from './service';

export function startResourceAction(
  request: HostStartResourceActionRequest,
  observe?: ActionReceiptObserver,
  approval?: Approval,
) {
  const { pluginID } = request;
  return runRecordedAction(
    pluginID,
    'tracked',
    encodeActivityRequestJSON(request, [pluginID, 'tracked']),
    observe,
    approval,
  );
}
