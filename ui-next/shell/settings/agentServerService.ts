// The agent server for the Settings page. As `agentAccessService.ts`: the binding is imported by its path and is exported through no runtime entry, because plugin code shares this realm. It is not an access check: the host admits these from the
// person's own window only and asks before anything opens more.
import { Events } from '@omniviewdev/runtime/runtime';
import * as Relay from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/internal/mcprelay/servicewrapper';
import type { AgentServerClient } from './model/agentServer';

const CHANGED = ['mcp/config_changed', 'mcp/status'] as const;

export const hostAgentServer: AgentServerClient = {
  read: async () => {
    const [config, status] = await Promise.all([Relay.GetConfig(), Relay.GetStatus()]);
    return {
      enabled: config.enabled, running: status.running, endpoint: config.endpoint, error: status.error, port: config.port,
      blockByDefault: config.blockConnectionsByDefault, globalPreset: config.globalPreset, graphReads: config.graphReads,
    };
  },
  setEnabled: async (enabled) => Relay.SetEnabled(enabled),
  setPort: async (port) => Relay.SetPort(port),
  setBlockByDefault: async (block) => Relay.SetBlockConnectionsByDefault(block),
  copy: async (kind) => Relay.CopyClientSetup(kind),
  rotateToken: async () => Relay.RotateToken(),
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
