import { oneAtATime } from '../oneAtATime';
import { datasourcesClient } from '../service';

// One client for the window: the page and the charts that need a source take turns at a connection, which the host gives one operation at a time.
export const sharedClient = oneAtATime(datasourcesClient);
