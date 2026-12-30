// The host's policy for agents, for the Settings page and the notice at start. The binding is imported by its path and is exported through no runtime entry: plugin code shares this realm and imports those, so a binding exported there is one
// every plugin can call. It is not an access check: the host admits a change from the person's own window only, and tells no other caller of former ids.
import { Events } from '@omniviewdev/runtime/runtime';
import type { AgentAccessClient, AgentAccessRow } from './model/agentAccess';

const CHANGED = ['mcp/config_changed', 'mcp/tools_changed'] as const;

// A dynamic import on purpose: the window's first code holds this module for its notice, which reads the policy only once the window is up.
const relay = async () =>
  import('../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/internal/mcprelay/servicewrapper');

export const hostAgentAccess: AgentAccessClient = {
  // What agents may do is a Go enum in the generated types, whose values are these words.
  list: async () =>
    ((await (await relay()).ListConnectionPolicies()) ?? []) as ReadonlyArray<
      Omit<AgentAccessRow, 'reach' | 'tools'>
    > as readonly AgentAccessRow[],
  setReach: async (row, reach) =>
    (await relay()).SetAgentReach(
      { pluginID: row.pluginID, ownerID: row.ownerID, connectionID: row.connectionID },
      reach as Parameters<Awaited<ReturnType<typeof relay>>['SetAgentReach']>[1],
    ),
  setPluginEnabled: async (pluginID, enabled) =>
    (await relay()).SetPluginEnabled(pluginID, enabled),
  remove: async (row) =>
    (await relay()).RemoveConnectionRule({
      pluginID: row.pluginID,
      ownerID: row.ownerID,
      connectionID: row.connectionID,
    }),
  onChanged: (listener) => {
    const stops = CHANGED.map((name) =>
      Events.On(name, () => {
        listener();
      }),
    );
    return () => {
      for (const stop of stops) {
        stop();
      }
    };
  },
};
