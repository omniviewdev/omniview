// What the Dev plugins page knows of the plugins a developer links from a checkout, and where each fact comes from. The page draws what the host's development service says and decides nothing of it: which stages a plugin has, what can be done to it now and why not,
// what failed and which problems it left all arrive in one descriptor for each plugin (`backend/pkg/plugin/devtools`, the `plugin/devtools/changed` event and the service's `List`), and are the same facts the agent tools of the MCP relay read. The readers
// (`read.ts`) take the members they name and no others, so a member the host did not promise never reaches a screen.

/** The seven roles of a state's glyph: the kit's `StatusRole`, written here because the core imports nothing outside itself. */
export type Role = 'healthy' | 'running' | 'progress' | 'attention' | 'error' | 'stopped' | 'info';

/** A state as a person reads it: the glyph's role and the platform's word. A state is never a colour or a glyph alone. */
export type Face = { readonly role: Role; readonly word: string; readonly queued?: boolean };

// ---------------------------------------------------------------------------------------------------------------------------
// What the service answers (`devtools/servicewrapper.ts`, `models.ts`), as far as the page reads it. Structural, so the generated classes satisfy them as they are and a test builds them as objects.

export type WireStage = { readonly name: string; readonly state: string };
export type WireBuild = { readonly at: string; readonly durationMs: number };
export type WireProblem = {
  readonly source: string;
  readonly severity: string;
  readonly file?: string | undefined;
  readonly location?: string | undefined;
  readonly line?: number | undefined;
  readonly column?: number | undefined;
  readonly message: string;
};
export type WireActionState = { readonly action: string; readonly disabled?: string | undefined };
export type WirePlugin = {
  readonly id: string;
  readonly name: string;
  readonly version: string;
  readonly source: string;
  readonly phase: string;
  readonly busy?: string | undefined;
  readonly ui: boolean;
  readonly backend: boolean;
  readonly devServer?: string | undefined;
  readonly generation?: string | undefined;
  readonly stages: readonly WireStage[] | null;
  readonly lastBuild?: WireBuild | null | undefined;
  readonly error?: string | undefined;
  readonly problems: readonly WireProblem[] | null;
  readonly errors: number;
  readonly warnings: number;
  readonly actions: readonly WireActionState[] | null;
};
export type WireSnapshot = {
  readonly revision: number;
  readonly plugins: readonly WirePlugin[] | null;
  readonly worst?: string | undefined;
};

/** One line of a plugin's development output, as `plugin/devserver/log` carries it and `Logs` and `Tail` return it. */
export type WireLogEntry = {
  readonly seq: number;
  readonly timestamp: string;
  readonly source: string;
  readonly level: string;
  readonly message: string;
  readonly pluginID: string;
};
export type WireLogPage = {
  readonly entries: readonly WireLogEntry[] | null;
  readonly next: number;
  readonly more: boolean;
};

// ---------------------------------------------------------------------------------------------------------------------------
// What the page keeps.

/** What can be done to a development plugin, in the host's words. */
export type Action = 'start' | 'stop' | 'restart' | 'rebuild' | 'reload';

/** Where a development plugin stands, in the host's words; `unknown` is a word of a newer host that this page has no words for. */
export type Phase = 'ready' | 'starting' | 'building' | 'failed' | 'stopped' | 'unknown';

/** One part of a plugin's development lifecycle and how it stands: `name` and `state` as the host says them. */
export type Stage = { readonly name: string; readonly state: string };

/** The last build of a plugin's backend: when it ended, in epoch milliseconds, and how long it took. */
export type Build = { readonly at: number; readonly durationMs: number };

/** One fact that is wrong with a plugin's source, as the tool that found it said it. */
export type Problem = {
  /** The tool: `go-build` or `vite`. */
  readonly source: string;
  readonly severity: 'error' | 'warning';
  /** The file relative to the source, with its line and column; empty when the problem names none. */
  readonly location: string;
  readonly message: string;
};

/** An action and whether it can run now: `disabled` is the reason it cannot, in the host's words; absent when it can. */
export type ActionFact = { readonly action: Action; readonly disabled: string | undefined };

/** A plugin linked for development, as the host describes it now. */
export type Plugin = {
  readonly id: string;
  readonly name: string;
  readonly version: string;
  /** The checkout it is linked from. */
  readonly source: string;
  readonly phase: Phase;
  /** The action the host is running for it now. */
  readonly busy: Action | undefined;
  /** What its source builds: an interface served by a dev server, a backend. */
  readonly ui: boolean;
  readonly backend: boolean;
  /** The address of its dev server while it answers. */
  readonly devServer: string | undefined;
  /** Names its current development session: a rebuild keeps it, a restart replaces it, and a plugin that is not running has none. */
  readonly generation: string;
  readonly stages: readonly Stage[];
  readonly lastBuild: Build | undefined;
  /** Why it failed, in the host's words. */
  readonly error: string | undefined;
  readonly problems: readonly Problem[];
  readonly errors: number;
  readonly warnings: number;
  /** The actions it offers, the one to offer first first. */
  readonly actions: readonly ActionFact[];
};

export type Snapshot = {
  /** Goes up by one each time the host's snapshot changes: a reader that holds a later one keeps it. */
  readonly revision: number;
  readonly plugins: readonly Plugin[];
  /** The phase of the plugin that most needs attention; absent with no plugin. */
  readonly worst: Phase | undefined;
};

/** A line of a plugin's development output. */
export type LogLine = {
  /** Its number in the plugin's output, from 1: the cursor a reader continues after. */
  readonly seq: number;
  readonly timestamp: string;
  readonly level: 'debug' | 'info' | 'warn' | 'error' | undefined;
  readonly text: string;
};

/** A page of output: the lines, the cursor to continue after them, and whether the host holds more already. */
export type LogPage = {
  readonly lines: readonly LogLine[];
  readonly next: number;
  readonly more: boolean;
};

/**
 * The development service as the page needs it: a seam, so that a test and the probe's fixture answer from memory (`testing.ts`). The production one is `service.ts`.
 */
export type DevPluginsClient = {
  /** `List`: every development plugin as it is now. */
  readonly list: (signal: AbortSignal) => Promise<WireSnapshot>;
  /** `Start`, `Stop`, `Restart`, `Rebuild` and `Reload`: runs one action and answers when it has ended; a refusal or a failure rejects with the host's error. */
  readonly run: (action: Action, id: string) => Promise<unknown>;
  /** `Tail`: the last `limit` lines of a plugin's output. */
  readonly tail: (id: string, limit: number, signal: AbortSignal) => Promise<WireLogPage>;
  /** `Logs`: at most `limit` lines after the line numbered `after`; 0 reads from the oldest the host keeps. */
  readonly logs: (
    id: string,
    after: number,
    limit: number,
    signal: AbortSignal,
  ) => Promise<WireLogPage>;
  /** The host says its snapshot changed: `plugin/devtools/changed`. Answers what stops listening. */
  readonly onChanged: (listener: (snapshot: WireSnapshot) => void) => () => void;
  /** Output the host sent, batched, for every plugin: `plugin/devserver/log`. Answers what stops listening. */
  readonly onLog: (listener: (entries: readonly WireLogEntry[]) => void) => () => void;
  /** The events connection dropped and came back: what was told meanwhile is lost. Answers what stops listening. */
  readonly onReconnect: (listener: () => void) => () => void;
};
