import type { FailureClass } from './failureClass';

/** A frontend-renderable action attached to a structured error. */
export interface AppErrorAction {
  type: 'navigate' | 'retry' | 'open-url' | 'copy';
  label: string;
  target?: string;
}

/** Where a shell that a terminal tried came from. A token this runtime does not know is 'other'. */
export type AppErrorShellSource = 'requested' | 'environment' | 'account' | 'fallback' | 'other';

/** Why a shell that a terminal tried did not start. A token this runtime does not know is 'other'. */
export type AppErrorShellReason = 'not-found' | 'not-executable' | 'not-a-shell' | 'other';

/** A shell the host tried to start for a terminal and why it did not (code SHELL_UNAVAILABLE), as tokens that the caller maps to words: where its path came from, the path, the reason, and for 'other' the system's own words. */
export interface AppErrorShellAttempt {
  source: AppErrorShellSource;
  path: string;
  reason: AppErrorShellReason;
  detail?: string;
}

/** Structured error matching the Go apperror.AppError JSON shape. */
export interface AppError {
  type: string;
  title: string;
  status: number;
  detail: string;
  instance?: string;
  suggestions?: string[];
  actions?: AppErrorAction[];
  code?: string;
  /** What the failure asks of whoever meets it. Set for every failure of the resource service, and for none of another. */
  class?: FailureClass;
  requestId?: string;
  /** Host evidence that the mutation never reached the provider. */
  notDispatched?: true;
  /** Host evidence that a failed run of a page's action changed nothing: it was not sent, or the plugin's answer settles it. Without it the run may have had an effect, whatever `code` says. */
  unchanged?: true;
  /** For how long the host answers the same call without asking the person, in seconds (code DECLINED): they refused it, or three like it, a moment ago. Absent when the person was asked and said no. */
  retryAfterSeconds?: number;
  recovery?: 'correctRequest' | 'refreshContract' | 'restartQuery' | 'reconnect' | 'none';
  location?: { start: number; end: number; unit: 'utf8-byte' };
  /** The shells a terminal tried before it refused, in the order tried (code SHELL_UNAVAILABLE): one path to a line, no sentence to read. */
  tried?: AppErrorShellAttempt[];
  /**
   * Set when a plugin said that the person's own credential does not allow the action (code FORBIDDEN, whose `detail` stays the host's
   * own words). `reason` is the plugin's sentence, cleaned and at most 200 characters: show it as quoted data under the plugin's
   * name, never as the host's prose. `denied` and `targets` are the host's counts: a run is 1 of 1, a batch N of M.
   */
  providerAccess?: AppErrorProviderAccess;
  /**
   * What a plugin said is wrong with the input of its action: a JSON Pointer into it (`/spec/replicas`), and one sentence the plugin wrote,
   * cleaned and at most 200 characters. At most 32 places. It is plugin text: show it at its place in a form, attributed to the plugin, as text. Only the refusal of
   * an action preview, a window's finite run or a page's `runAction` has it.
   */
  fields?: Readonly<Record<string, string>>;
}

export interface AppErrorProviderAccess {
  reason?: string;
  denied: number;
  targets: number;
}

/** Error type URI constants matching Go apperror/types.go. */
export const ErrorTypes = {
  // Plugin
  PLUGIN_NOT_FOUND: 'omniview:plugin/not-found',
  PLUGIN_NOT_LOADED: 'omniview:plugin/not-loaded',
  PLUGIN_ALREADY_LOADED: 'omniview:plugin/already-loaded',
  PLUGIN_INSTALL_FAILED: 'omniview:plugin/install-failed',
  PLUGIN_LOAD_FAILED: 'omniview:plugin/load-failed',
  PLUGIN_BUILD_FAILED: 'omniview:plugin/build-failed',
  PLUGIN_COMMITTED_CLEANUP_PENDING: 'omniview:plugin/committed-cleanup-pending',
  PLUGIN_COMMIT_UNCERTAIN: 'omniview:plugin/commit-uncertain',

  // Settings
  SETTINGS_MISSING_CONFIG: 'omniview:settings/missing-config',
  SETTINGS_INVALID_CONFIG: 'omniview:settings/invalid-config',

  // Resource
  RESOURCE_NOT_FOUND: 'omniview:resource/not-found',
  RESOURCE_FORBIDDEN: 'omniview:resource/forbidden',
  RESOURCE_UNAUTHORIZED: 'omniview:resource/unauthorized',
  RESOURCE_CONFLICT: 'omniview:resource/conflict',
  RESOURCE_TIMEOUT: 'omniview:resource/timeout',
  RESOURCE_LIMIT: 'omniview:resource/limit',
  RESOURCE_CONTINUATION_EXPIRED: 'omniview:resource/continuation-expired',
  RESOURCE_RESET_REQUIRED: 'omniview:resource/reset-required',
  RESOURCE_PARTIAL: 'omniview:resource/partial',
  RESOURCE_PROVIDER_ERROR: 'omniview:resource/provider-error',

  // Connection
  CONNECTION_NOT_FOUND: 'omniview:connection/not-found',
  CONNECTION_FAILED: 'omniview:connection/failed',

  // Session
  SESSION_NOT_FOUND: 'omniview:session/not-found',
  SESSION_FAILED: 'omniview:session/failed',

  // Credential
  CREDENTIAL_STORE_UNAVAILABLE: 'omniview:credential/store-unavailable',

  // Action
  ACTION_DECLINED: 'omniview:action/declined',

  // General
  CANCELLED: 'omniview:cancelled',
  INTERNAL: 'omniview:internal',
  VALIDATION: 'omniview:validation',
  NOT_IMPLEMENTED: 'omniview:not-implemented',
} as const;
