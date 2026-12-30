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
  /** The channel the app is being switched to, or "": the update that is told of is then that channel's. */
  readonly switchTarget: string;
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

/** A release channel the app can follow. `stateExists` says that it has data on this computer already; `stateError` that this could not be told. */
export type ChannelOption = {
  readonly channel: string;
  readonly status: string;
  readonly desktopVersion: string;
  readonly stateExists: boolean;
  readonly stateError: string;
};
/** `error` says why the feature channels could not be read; Stable and Nightly are listed all the same. */
export type ChannelList = {
  readonly current: string;
  readonly options: readonly ChannelOption[];
  readonly error: string;
};

export type Change = { readonly sha: string; readonly subject: string };
export type Installation = {
  readonly path: string;
  readonly manager: string;
  readonly package: string;
};
export type DownloadProgress = { readonly written: number; readonly total: number };
export type ActiveWork = { readonly kind: string; readonly description: string };

/** `release` is the host's selection of this update, handed back to it as it came. `artifactChecksum` is the package that it names. */
export type PluginUpdate = {
  readonly pluginID: string;
  readonly name: string;
  readonly installedVersion: string;
  readonly version: string;
  readonly channel: string;
  readonly registry: string;
  readonly artifactChecksum: string;
  readonly release: unknown;
  /** The feature channel that the plugin is pinned to, where this is a stable release: it leaves a build of the channel for one that can lack what that had. Else "". */
  readonly staysOn: string;
  /** How many running operations its automatic update waits for. */ readonly waitsFor: number;
  /** And how many tabs with unsaved changes. */ readonly waitsForTabs: number;
  /** And what else, in the host's words: "1 terminal, 2 port forwards". */ readonly waitsForOthers: string;
};
export type PluginAutoUpdate = {
  readonly pluginID: string;
  readonly name: string;
  readonly fromVersion: string;
  readonly version: string;
};
export type PluginUpdateFailure = {
  readonly pluginID: string;
  readonly name: string;
  readonly message: string;
};
/** A plugin that a press on "Update all" could not update, and the host's error. */
export type PluginUpdateRefusal = {
  readonly pluginID: string;
  readonly name: string;
  readonly problem: AppError;
};
export type PluginUpdateBlocked = {
  readonly pluginID: string;
  readonly name: string;
  readonly version: string;
  readonly message: string;
};
export type PluginUpdates = {
  readonly available: readonly PluginUpdate[];
  readonly applied: readonly PluginAutoUpdate[];
  readonly failed: readonly PluginUpdateFailure[];
  readonly blocked: readonly PluginUpdateBlocked[];
};

/** The updates that one press takes together. A stable release for a plugin on a channel is taken by its own press only, in its review. */
export const updatedTogether = (available: readonly PluginUpdate[]): readonly PluginUpdate[] =>
  available.filter(({ staysOn }) => staysOn === '');

/** The feature channel that a plugin pinned to `pin` is on and keeps with a release of `channel`: only stable is taken without leaving one. A plugin that is pinned to stable is on none. Else "". */
export const channelKept = (pin: string, channel: string): string =>
  channel === 'stable' && pin.startsWith('feature-') ? pin : '';

/** What a person is told of a stable release for a plugin that keeps `kept`. Candidates are promised only of a channel that is known to be `active`. */
export const finishedVersion = (version: string, kept: string, active = false): string =>
  `${version} is a finished version; ${active ? 'later candidates still come to you' : `this plugin stays on ${kept}`}.`;

export const NO_PLUGIN_UPDATES: PluginUpdates = Object.freeze({
  available: [],
  applied: [],
  failed: [],
  blocked: [],
});

/** What the window asks of the host (`hostUpdateClient.ts` is the real one). */
export type UpdateClient = {
  readonly status: () => Promise<unknown>;
  readonly check: () => Promise<unknown>;
  readonly download: () => Promise<unknown>;
  readonly cancel: () => Promise<unknown>;
  readonly activeWork: () => Promise<unknown>;
  readonly restart: (despiteActiveWork: boolean) => Promise<unknown>;
  readonly listChannels: () => Promise<unknown>;
  /** Downloads the newest release of another channel, which a restart then puts in this app's place. Ends when the download does. */
  readonly switchChannel: (target: string, copyCurrentData: boolean) => Promise<unknown>;
  /** Focuses the main window, which opens its update dialog. */
  readonly showUpdates: (check: boolean) => Promise<unknown>;
  /** The documents of the newest releases, as JSON. It fails where there are none. */
  readonly releaseNotes: () => Promise<string>;
  readonly pluginUpdates: () => Promise<unknown>;
  readonly install: (pluginID: string, release: unknown) => Promise<unknown>;
  readonly on: (event: string, listener: (data: unknown) => void) => () => void;
  readonly openURL: (url: string) => Promise<unknown>;
};

type Wire = Readonly<Record<string, unknown>>;
const record = (value: unknown): Wire =>
  typeof value === 'object' && value !== null ? (value as Wire) : {};
const text = (value: unknown): string => (typeof value === 'string' ? value : '');
const count = (value: unknown): number =>
  typeof value === 'number' && Number.isFinite(value) && value > 0 ? value : 0;
const list = <T>(value: unknown, of: (item: Wire) => T): T[] =>
  Array.isArray(value) ? value.map((item) => of(record(item))) : [];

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
    switchTarget: text(wire.switchTarget),
    canceled: wire.canceled === true,
    releaseUrl: text(wire.releaseUrl),
    lastCheckedAt: text(wire.lastCheckedAt),
    unsupportedReason: text(wire.unsupportedReason),
    unpublished: wire.unpublished === true,
    size: count(wire.size),
    publishedAt: text(wire.publishedAt),
    changes: list(wire.changes, (change) => ({
      sha: text(change.sha),
      subject: text(change.subject),
    })),
    changesPartial: wire.changesPartial === true,
    compareUrl: text(wire.compareUrl),
    installerUrl: text(wire.installerUrl),
    installation: {
      path: text(installation.path),
      manager: text(installation.manager),
      package: text(installation.package),
    },
    installProblem: text(wire.installProblem),
  };
}

export function parsePluginUpdates(value: unknown): PluginUpdates {
  const wire = record(value);
  return {
    available: list(wire.available, (item) => ({
      pluginID: text(item.pluginID),
      name: text(item.name),
      installedVersion: text(item.installedVersion),
      version: text(item.version),
      channel: text(item.channel),
      registry: text(item.registry),
      artifactChecksum: text(record(item.release).artifactChecksum),
      release: item.release,
      staysOn: channelKept(text(record(item.release).previousChannel), text(item.channel)),
      waitsFor: count(item.waitsFor),
      waitsForTabs: count(item.waitsForTabs),
      waitsForOthers: text(item.waitsForOthers),
    })),
    applied: list(wire.applied, (item) => ({
      pluginID: text(item.pluginID),
      name: text(item.name),
      fromVersion: text(item.fromVersion),
      version: text(item.version),
    })),
    failed: list(wire.failed, (item) => ({
      pluginID: text(item.pluginID),
      name: text(item.name),
      message: text(item.message),
    })),
    blocked: list(wire.blocked, (item) => ({
      pluginID: text(item.pluginID),
      name: text(item.name),
      version: text(item.version),
      message: text(item.message),
    })),
  };
}

export function parseChannels(value: unknown): ChannelList {
  const wire = record(value);
  return {
    current: text(wire.current),
    options: list(wire.options, (item) => ({
      channel: text(item.channel),
      status: text(item.status),
      desktopVersion: text(item.desktopVersion),
      stateExists: item.stateExists === true,
      stateError: text(item.stateError),
    })),
    error: text(wire.error),
  };
}

export function parseProgress(value: unknown): DownloadProgress {
  const wire = record(value);
  return { written: count(wire.written), total: count(wire.total) };
}

export const parseActiveWork = (value: unknown): ActiveWork[] =>
  list(value, (item) => ({ kind: text(item.kind), description: text(item.description) }));

/** Whether a person reads what an update brings from its notes. Nightlies and feature builds are told by their commits. */
export const toldByNotes = ({ availableVersion, channel, switchTarget }: UpdateStatus): boolean =>
  availableVersion !== '' && channel === 'stable' && switchTarget === '';
