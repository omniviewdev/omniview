import type { GraphHistoryConnectionClear } from '@omniviewdev/runtime/models';

/**
 * Whether the removal of a connection offers to clear the history it recorded into: the host knows one, no clearing of it is under way, and no other connection has it too. A history that other connections share is cleared from
 * the settings, where every connection that has it is named: clearing it for the removal of one would delete what the others recorded.
 */
export function clearOffered(entries: readonly GraphHistoryConnectionClear[], plugin: string, key: string): boolean {
  const mine = entries.find((one) => one.pluginID === plugin && one.connection === key);
  return mine !== undefined && mine.clearable && mine.state !== 'clearing' && mine.also.length === 0;
}
