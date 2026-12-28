// The host's window imports these. A plugin does not import this entry: it builds against `ui/v2`.
export { PluginContext } from './context/plugins/PluginContext';
export type { PluginContextType } from './context/plugins/PluginContext';
export { parseAppError } from './errors/parseAppError';
export { ResourcePrefetchScope } from './hooks/resource/prefetchScope';
export { ActivityProvider, activityClient, useActivities } from './activity';
export type { ActivityRecord } from './activity';
export { LiveSignalsScope } from './signals/live';
export type { LiveCadence, LiveSignalsScopeProps } from './signals/live';
export type { NotificationOptions } from './activity/types';
export { valueToJSONText } from './resource/v2/value';
