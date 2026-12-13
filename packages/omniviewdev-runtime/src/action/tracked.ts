import { projectActivityRecord } from '../activity/proposals';
import { encodeActivityRequestJSON } from '../resource/v2/requestJSON';
import type { HostStartResourceActionRequest } from './hostTypes';
import { runAction } from './service';

export const startResourceAction = (request: HostStartResourceActionRequest, resourceOnly = false) => {
  const { pluginID } = request;
  const encoded = encodeActivityRequestJSON(request, [pluginID, 'tracked'], resourceOnly);
  return runAction(pluginID, 'tracked', encoded).then(({ record }) => projectActivityRecord(record));
};
