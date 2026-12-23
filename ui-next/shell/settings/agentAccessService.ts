// The host's policy for agents, for the Settings page and the notice at start. The binding is imported by its path and is exported through no runtime entry: plugin code shares this realm and imports those, so a binding exported there is one
// every plugin can call. It is not an access check: the host admits a change from the person's own window only, and tells no other caller of former ids.
import { Events } from '@omniviewdev/runtime/runtime';
import * as Relay from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/internal/mcprelay/servicewrapper';
import type { AgentAccessClient } from './model/agentAccess';

const CHANGED = ['mcp/config_changed', 'mcp/tools_changed'] as const;

export const hostAgentAccess: AgentAccessClient = {
  list: async () => (await Relay.ListConnectionPolicies()) ?? [],
  setAccess: async (row, access) => Relay.SetConnectionAccess(row.pluginID, row.ownerID, row.connectionID, access),
  remove: async (row) => Relay.RemoveConnectionRule(row.pluginID, row.connectionID),
  usePreset: async (row, preset) => Relay.ApplyPreset({ pluginID: row.pluginID, ownerID: row.ownerID, connectionID: row.connectionID }, preset),
  liftNone: async (row) => Relay.LiftInheritedNone(row.pluginID, row.connectionID),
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
