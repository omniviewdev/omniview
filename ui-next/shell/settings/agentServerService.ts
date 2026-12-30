// The agent server for the Settings page. As `agentAccessService.ts`: the binding is imported by its path and is exported through no runtime entry, because plugin code shares this realm. It is not an access check: the host admits these from the
// person's own window only and asks before anything opens more.
import { Events } from '@omniviewdev/runtime/runtime';
import type { AgentReach } from './model/agentAccess';
import type { AgentServerClient, ContextSharing } from './model/agentServer';

// The tools too: how many of them the default lets change something is counted over those that the plugins list now.
const CHANGED = ['mcp/config_changed', 'mcp/status', 'mcp/tools_changed'] as const;

// A dynamic import on purpose: the settings window's first code holds this module, and the calls are made only once the page is open.
const relay = async () =>
  import('../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/internal/mcprelay/servicewrapper');

export const hostAgentServer: AgentServerClient = {
  read: async () => {
    const Relay = await relay();
    const [config, status] = await Promise.all([Relay.GetConfig(), Relay.GetStatus()]);
    return {
      enabled: config.enabled,
      running: status.running,
      endpoint: config.endpoint,
      error: status.error,
      port: config.port,
      defaultReach: `${config.defaultReach}` as AgentReach,
      defaultChangingTools: config.defaultChangingTools,
      graphReads: config.graphReads,
      widerConnections: config.widerConnections,
      looserToolChoices: config.looserToolChoices,
      resetChangesPreset: config.resetChangesPreset,
      contextSharing: config.contextSharing as ContextSharing,
      contextUnanswered: config.contextSharingUnanswered,
    };
  },
  setEnabled: async (enabled) => (await relay()).SetEnabled(enabled),
  setPort: async (port) => (await relay()).SetPort(port),
  setDefaultReach: async (reach) =>
    (await relay()).SetAgentReach(
      { pluginID: '', ownerID: '', connectionID: '' },
      reach as Parameters<Awaited<ReturnType<typeof relay>>['SetAgentReach']>[1],
    ),
  copy: async (kind) => (await relay()).CopyClientSetup(kind),
  rotateToken: async () => (await relay()).RotateToken(),
  resetTools: async () => (await relay()).ResetAgentTools(),
  setGraphReadsOff: async () => (await relay()).SetGraphReads(false),
  // The generated type is a Go enum whose values are these words.
  setContextSharing: async (level) =>
    (await relay()).SetContextSharing(
      level as Parameters<Awaited<ReturnType<typeof relay>>['SetContextSharing']>[0],
    ),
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
