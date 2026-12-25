// The agent server as the host answers for it, and the changes a person may ask of it. The host decides and asks in its consent window before anything that opens more; turning off and blocking are at once.

/** How much of what the person has open agents may be told. */
export type ContextSharing = 'off' | 'page' | 'selection';

export type AgentServerState = {
  readonly enabled: boolean;
  readonly running: boolean;
  readonly endpoint: string;
  /** Why the server is on and not listening; empty otherwise. */
  readonly error: string;
  readonly port: number;
  readonly blockByDefault: boolean;
  /** What decides the tools agents get: the global preset, whether agents may read the graph, and how many choices for single tools are saved. This shell edits none of them singly. */
  readonly globalPreset: string;
  readonly graphReads: boolean;
  readonly savedToolChoices: number;
  /** What a reset would do: change the connections with a preset of their own that gives more than read-only, remove the saved choices that give a tool more, and give the global policy another preset. */
  readonly widerConnections: number;
  readonly looserToolChoices: number;
  readonly resetChangesPreset: boolean;
  /** The level in force, and whether the host waits for the person to say it: it was on before they were shown what sharing shows. */
  readonly contextSharing: ContextSharing;
  readonly contextUnanswered: boolean;
};

/** What the host copies for a client. The host builds the text and puts it on the clipboard: it never reaches the window. */
export type AgentClientSetup = 'claude' | 'json' | 'token';

export type AgentServerClient = {
  readonly read: () => Promise<AgentServerState>;
  readonly setEnabled: (enabled: boolean) => Promise<void>;
  readonly setPort: (port: number) => Promise<void>;
  readonly setBlockByDefault: (block: boolean) => Promise<void>;
  readonly copy: (kind: AgentClientSetup) => Promise<void>;
  /** Replaces the token: every client must be set up again. */
  readonly rotateToken: () => Promise<void>;
  /** Removes every saved choice for a single tool and sets the preset to read-only. */
  readonly resetTools: () => Promise<void>;
  readonly setGraphReadsOff: () => Promise<void>;
  /** The host asks in its consent window before a level that shows more. */
  readonly setContextSharing: (level: ContextSharing) => Promise<void>;
  readonly onChanged: (listener: () => void) => () => void;
};

export const MIN_PORT = 1024;
export const MAX_PORT = 65535;

/** What a client is told to run or to hold, with a placeholder where the token goes. */
export const claudeCommand = (endpoint: string): string => `claude mcp add --transport http omniview ${endpoint} --header "Authorization: Bearer <token>"`;
export const clientConfig = (endpoint: string): string =>
  JSON.stringify({ mcpServers: { omniview: { type: 'http', url: endpoint, headers: { Authorization: 'Bearer <token>' } } } }, null, 2);
