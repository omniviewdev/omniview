// The host's policy for agents, for the Settings page and the notice at start. The binding is imported by its path and is exported through no runtime entry: plugin code shares this realm and imports those, so a binding exported there is one
// every plugin can call. It is not an access check: the host admits a change from the person's own window only, and tells no other caller of former ids.
import { Events } from '@omniviewdev/runtime/runtime';
import type { AgentAccessClient } from './model/agentAccess';

const CHANGED = ['mcp/config_changed', 'mcp/tools_changed'] as const;

// A dynamic import on purpose: the window's first code holds this module for its notice, which reads the policy only once the window is up.
const relay = async () => import('../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/internal/mcprelay/servicewrapper');

export const hostAgentAccess: AgentAccessClient = {
  list: async () => (await (await relay()).ListConnectionPolicies()) ?? [],
  setAccess: async (row, access) => (await relay()).SetConnectionAccess(row.pluginID, row.ownerID, row.connectionID, access),
  remove: async (row) => (await relay()).RemoveConnectionRule(row.pluginID, row.connectionID),
  usePreset: async (row, preset) => (await relay()).ApplyPreset({ pluginID: row.pluginID, ownerID: row.ownerID, connectionID: row.connectionID }, preset),
  liftNone: async (row) => (await relay()).LiftInheritedNone(row.pluginID, row.connectionID),
  onChanged: (listener) => {
    const stops = CHANGED.map((name) => Events.On(name, () => {
      listener();
    }));
    return () => {
      for (const stop of stops) {
        stop();
      }
    };
  },
};
