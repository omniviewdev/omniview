import type { AppError } from '@omniviewdev/runtime/ui/v2';

// What this window reads of the host's update service and plugin manager. The types are the window's own and every value off the wire is parsed: a missing member is its empty value.

export type UpdateStatus = {
  readonly state: string;
  /** `general.update_mode`: "automatic", "check_only" or "manual". */
  readonly mode: string;
  readonly version: string;
  readonly availableVersion: string;
  readonly error: string;
  readonly channel: string;
  readonly canceled: boolean;
  readonly releaseUrl: string;
  readonly lastCheckedAt: string;
  readonly unsupportedReason: string;
  /** The channel has no release published yet: nothing to offer, and nothing failed. */
  readonly unpublished: boolean;
  readonly size: number;
  readonly publishedAt: string;
  readonly changes: readonly Change[];
  readonly changesPartial: boolean;
  readonly compareUrl: string;
  readonly installerUrl: string;
  readonly installation: Installation;
  readonly installProblem: string;
};

export type Change = { readonly sha: string; readonly subject: string };
export type Installation = { readonly path: string; readonly manager: string; readonly package: string };
export type DownloadProgress = { readonly written: number; readonly total: number };
export type ActiveWork = { readonly kind: string; readonly description: string };

/** `release` is the host's selection of this update, handed back to it as it came. `artifactChecksum` is the package that it names. */
export type PluginUpdate = { readonly pluginID: string; readonly name: string; readonly installedVersion: string; readonly version: string; readonly channel: string; readonly registry: string; readonly artifactChecksum: string; readonly release: unknown; /** How many running operations its automatic update waits for. */ readonly waitsFor: number; /** And how many tabs with unsaved changes. */ readonly waitsForTabs: number };
export type PluginAutoUpdate = { readonly pluginID: string; readonly name: string; readonly fromVersion: string; readonly version: string };
export type PluginUpdateFailure = { readonly pluginID: string; readonly name: string; readonly message: string };
/** A plugin that a press on "Update all" could not update, and the host's error. */
export type PluginUpdateRefusal = { readonly pluginID: string; readonly name: string; readonly problem: AppError };
export type PluginUpdateBlocked = { readonly pluginID: string; readonly name: string; readonly version: string; readonly message: string };
export type PluginUpdates = { readonly available: readonly PluginUpdate[]; readonly applied: readonly PluginAutoUpdate[]; readonly failed: readonly PluginUpdateFailure[]; readonly blocked: readonly PluginUpdateBlocked[] };

export const NO_PLUGIN_UPDATES: PluginUpdates = Object.freeze({ available: [], applied: [], failed: [], blocked: [] });

/** What the window asks of the host (`hostUpdateClient.ts` is the real one). */
export type UpdateClient = {
  readonly status: () => Promise<unknown>;
  readonly check: () => Promise<unknown>;
  readonly download: () => Promise<unknown>;
  readonly cancel: () => Promise<unknown>;
  readonly activeWork: () => Promise<unknown>;
  readonly restart: (despiteActiveWork: boolean) => Promise<unknown>;
  /** Focuses the main window, which opens its update dialog. */
  readonly showUpdates: (check: boolean) => Promise<unknown>;
  readonly pluginUpdates: () => Promise<unknown>;
  readonly install: (pluginID: string, release: unknown) => Promise<unknown>;
  readonly on: (event: string, listener: (data: unknown) => void) => () => void;
  readonly openURL: (url: string) => Promise<unknown>;
};

type Wire = Readonly<Record<string, unknown>>;
const record = (value: unknown): Wire => (typeof value === 'object' && value !== null ? (value as Wire) : {});
const text = (value: unknown): string => (typeof value === 'string' ? value : '');
const count = (value: unknown): number => (typeof value === 'number' && Number.isFinite(value) && value > 0 ? value : 0);
const list = <T>(value: unknown, of: (item: Wire) => T): T[] => (Array.isArray(value) ? value.map((item) => of(record(item))) : []);

export function parseStatus(value: unknown): UpdateStatus {
  const wire = record(value);
  const installation = record(wire.installation);
  return {
    state: text(wire.state),
    mode: text(wire.mode),
    version: text(wire.version),
    availableVersion: text(wire.availableVersion),
    error: text(wire.error),
    channel: text(wire.channel),
    canceled: wire.canceled === true,
    releaseUrl: text(wire.releaseUrl),
    lastCheckedAt: text(wire.lastCheckedAt),
    unsupportedReason: text(wire.unsupportedReason),
    unpublished: wire.unpublished === true,
    size: count(wire.size),
    publishedAt: text(wire.publishedAt),
    changes: list(wire.changes, (change) => ({ sha: text(change.sha), subject: text(change.subject) })),
    changesPartial: wire.changesPartial === true,
    compareUrl: text(wire.compareUrl),
    installerUrl: text(wire.installerUrl),
    installation: { path: text(installation.path), manager: text(installation.manager), package: text(installation.package) },
    installProblem: text(wire.installProblem),
  };
}

export function parsePluginUpdates(value: unknown): PluginUpdates {
  const wire = record(value);
  return {
    available: list(wire.available, (item) => ({ pluginID: text(item.pluginID), name: text(item.name), installedVersion: text(item.installedVersion), version: text(item.version), channel: text(item.channel), registry: text(item.registry), artifactChecksum: text(record(item.release).artifactChecksum), release: item.release, waitsFor: count(item.waitsFor), waitsForTabs: count(item.waitsForTabs) })),
    applied: list(wire.applied, (item) => ({ pluginID: text(item.pluginID), name: text(item.name), fromVersion: text(item.fromVersion), version: text(item.version) })),
    failed: list(wire.failed, (item) => ({ pluginID: text(item.pluginID), name: text(item.name), message: text(item.message) })),
    blocked: list(wire.blocked, (item) => ({ pluginID: text(item.pluginID), name: text(item.name), version: text(item.version), message: text(item.message) })),
  };
}

export function parseProgress(value: unknown): DownloadProgress {
  const wire = record(value);
  return { written: count(wire.written), total: count(wire.total) };
}

export const parseActiveWork = (value: unknown): ActiveWork[] => list(value, (item) => ({ kind: text(item.kind), description: text(item.description) }));
