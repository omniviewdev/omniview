import { THEME_FAMILY_CONTRACT } from '@omniviewdev/kit/theme';
import type { RowView } from './model';
import type { Installed, StateKind } from './types';
import { compareText } from '../../core/values';

export type ChannelBuild = {
  readonly channel: string;
  readonly version: string;
  readonly published_at?: string | null | undefined;
};

export type CatalogPlugin = {
  readonly id: string;
  readonly name: string;
  readonly description: string;
  readonly category: string;
  readonly tags: readonly string[] | null;
  readonly license: string;
  readonly official: boolean;
  readonly publisher_name: string;
  readonly author_name?: string | undefined;
  readonly repository: string;
  readonly url: string;
  readonly download_count: number;
  readonly average_rating: number;
  readonly review_count: number;
  readonly latest_version: string;
  readonly latest_release_at?: string | null | undefined;
  /** The newest build of each feature channel. Only for a plugin with no stable release, which has no `latest_version`, and only while the setting shows feature channels. */
  readonly channel_builds?: readonly ChannelBuild[] | null | undefined;
  /** Manifest declarations for the catalog release, if the registry recorded them. */
  readonly capabilities?: readonly string[] | null | undefined;
  readonly theme_summary?:
    | {
        readonly contracts: readonly number[] | null;
        readonly schemes: readonly string[] | null;
        readonly high_contrast: boolean;
      }
    | null
    | undefined;
  /** Set for a plugin that is shared with the person and not public. */
  readonly shared?: true | undefined;
  /** The person's tester groups. None for a member of the publisher. */
  readonly group_names?: readonly string[] | null | undefined;
  /** When testers stop being offered the latest build. */
  readonly offered_until?: string | undefined;
  /** Why no build is offered: `no_build`, `omniview_too_old` or `incompatible`. */
  readonly unavailable?: string | undefined;
};

export type RegistryThemeVariant = {
  readonly id: string;
  readonly name: string;
  readonly scheme: string;
  readonly contrast: string;
  readonly swatches: Readonly<Partial<Record<string, string>>> | null;
  readonly warnings: number;
  readonly preview_sha256: string;
};

export type RegistryThemePresentation = {
  readonly name?: string | undefined;
  readonly description?: string | undefined;
  readonly license?: string | undefined;
  readonly authors?: readonly string[] | null | undefined;
  readonly families: ReadonlyArray<{
    readonly id: string;
    readonly name: string;
    readonly description?: string | undefined;
    readonly author?: string | undefined;
    readonly contract: number;
    readonly variants: readonly RegistryThemeVariant[] | null;
  }> | null;
};

export function isPortableTheme(capabilities: readonly string[] | null | undefined): boolean {
  return (
    capabilities?.includes('themes') === true &&
    capabilities.every((capability) => capability === 'themes' || capability === 'visuals')
  );
}

export function ratingOf(plugin: CatalogPlugin): number | undefined {
  const { average_rating: value, review_count: count } = plugin;
  return count > 0 && value >= 1 && value <= 5 ? value : undefined;
}

export type Release = {
  readonly version: string;
  readonly channel: string;
  readonly changelog: string;
  readonly min_ide_version: string;
  readonly max_ide_version: string;
  readonly capabilities: readonly string[] | null;
  readonly published_at?: string | null | undefined;
  readonly compatible: boolean;
  readonly compatibility_reason: string;
  /** Set for a release of the plugin format before this Omniview's, so that no older one fits either: what the page says, where `compatibility_reason` says why. */
  readonly no_version_yet?: string | undefined;
  readonly artifact_size: number;
  readonly artifact_checksum: string;
  readonly registry_source: string;
  readonly platform_available?: boolean | null | undefined;
  /** What the testers of a shared build should try. */
  readonly test_notes?: string | undefined;
  /** The release as data, as its publisher sent it: `omniview.release/v1` as JSON. */
  readonly release?: string | undefined;
};

export type ReleaseHistory = {
  readonly versions: readonly Release[];
  readonly effectiveChannel: string;
  readonly showFeatureChannels?: boolean | undefined;
  readonly more?: boolean | undefined;
  /** Prereleases are recommended too: they are what a shared build is for. */ readonly prereleases?:
    | true
    | undefined;
};
export type InstalledRelease = {
  readonly version: string;
  readonly channel: string;
  readonly revision: string;
};
export type Review = {
  readonly id: string;
  readonly rating: number;
  readonly title: string;
  readonly body: string;
  readonly created_at: string;
};

export type RegistryRef = {
  readonly id: string;
  readonly name: string;
  readonly url: string;
  readonly source: string;
  readonly builtin: boolean;
};

export type RegistryClient = {
  readonly registry?: RegistryRef | undefined;
  readonly catalog: () => Promise<readonly CatalogPlugin[]>;
  readonly releases: (
    id: string,
    channel: string,
    page: number,
    signal: AbortSignal,
  ) => Promise<ReleaseHistory>;
  readonly channels: (id: string) => Promise<readonly string[]>;
  readonly readme: (id: string) => Promise<string>;
  readonly reviews: (id: string, page: number) => Promise<readonly Review[]>;
  readonly themePresentation?:
    | ((
        id: string,
        release: Release,
        signal: AbortSignal,
      ) => Promise<RegistryThemePresentation | null>)
    | undefined;
  readonly themeImage?:
    | ((
        id: string,
        release: Release,
        family: string,
        variant: RegistryThemeVariant,
        signal: AbortSignal,
      ) => Promise<string>)
    | undefined;
  readonly install: (
    id: string,
    release: Release,
    explicitChannel: boolean,
    previous: InstalledRelease | undefined,
  ) => Promise<unknown>;
};

export type Source = 'installed' | 'registry';
export type Sort = 'name' | 'status' | 'downloads' | 'rating' | 'updated';
export type Facet =
  | 'category'
  | 'status'
  | 'publisher'
  | 'origin'
  | 'themeScheme'
  | 'themeContrast'
  | 'themeContract';
export type Filters = Readonly<Partial<Record<Facet, readonly string[]>>>;
export type ReleaseVerb = 'Install' | 'Update' | 'Downgrade' | 'Reinstall' | 'Switch channel';

const SEMVER =
  /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$/;
const DIGITS = /^\d+$/;
const integerOrder = (a: string, b: string): number => a.length - b.length || compareText(a, b);

/** Compare SemVer precedence, not publication time or lexicographic version strings. */
function versionOrder(a: string, b: string): number | undefined {
  const x = SEMVER.exec(a);
  const y = SEMVER.exec(b);
  if (x === null || y === null) {
    return undefined;
  }

  for (let i = 1; i <= 3; i++) {
    const order = integerOrder(x[i] ?? '', y[i] ?? '');
    if (order !== 0) {
      return order;
    }
  }

  if (x[4] === y[4]) {
    return 0;
  }

  if (x[4] === undefined) {
    return 1;
  }

  if (y[4] === undefined) {
    return -1;
  }

  const left = x[4].split('.');
  const right = y[4].split('.');
  for (let i = 0; i < left.length; i++) {
    const l = left[i];
    const r = right[i];
    if (r === undefined) {
      return 1;
    }

    if (l === undefined || l === r) {
      continue;
    }

    const ln = DIGITS.test(l);
    const rn = DIGITS.test(r);
    if (ln && rn) {
      return integerOrder(l, r);
    }

    if (ln !== rn) {
      return ln ? -1 : 1;
    }

    return l < r ? -1 : 1;
  }

  return left.length - right.length;
}

/** The builds of a plugin with no stable release, the newest first. */
export const channelBuilds = (plugin: CatalogPlugin | undefined): readonly ChannelBuild[] =>
  [...(plugin?.channel_builds ?? [])].sort((a, b) => versionOrder(b.version, a.version) ?? 0);

export const channelOf = (release: Release): string => release.channel || 'stable';
export const releaseId = (release: Release): string => `${channelOf(release)}:${release.version}`;
// The host reports a release channel separately from install provenance.
export const originOf = (plugin: Installed): string =>
  plugin.builtin ? 'Built-in' : plugin.devMode ? 'Dev-linked' : 'External';
export const availableRelease = (release: Release): boolean =>
  release.compatible && release.platform_available === true && release.artifact_checksum !== '';

export function otherRegistry(
  row: RowView | undefined,
  registry: RegistryRef | undefined,
): string | undefined {
  const receipt = row?.plugin.archiveProvenance;
  return registry === undefined ||
    receipt?.kind !== 'registry' ||
    (receipt.registryID === registry.id && receipt.registryURL === registry.url)
    ? undefined
    : (receipt.registryName ?? 'another registry');
}

/** Only an installed archive from this registry participates in its registry view. */
export function registryInstallation(
  row: RowView | undefined,
  registry?: RegistryRef,
): RowView | undefined {
  return row === undefined ||
    row.plugin.revision === '' ||
    row.plugin.builtin ||
    row.plugin.devMode ||
    otherRegistry(row, registry) !== undefined
    ? undefined
    : row;
}

/**
 * What a registry's view says of an installed archive that no receipt of the registry ties to its listing, or nothing where one does: any file may name any ID.
 * Such a package is still offered the registry's releases (`registryInstallation`), and is never shown as the listing's installed copy.
 */
export function unverifiedInstallation(installed: RowView | undefined): string | undefined {
  const kind = installed?.plugin.archiveProvenance?.kind;
  return installed === undefined || kind === 'registry'
    ? undefined
    : kind === 'local'
      ? 'Installed from a file, not from this registry.'
      : 'Installed. Where it came from is not recorded.';
}

export function releaseChangeBlocked(
  row: RowView | undefined,
  registry?: RegistryRef,
): string | undefined {
  if (row === undefined) {
    return undefined;
  }

  const origin = otherRegistry(row, registry);
  if (origin !== undefined) {
    return `This plugin is installed from ${origin}. Manage that installation in Installed.`;
  }

  if (registryInstallation(row) === undefined) {
    return row.plugin.revision === ''
      ? 'Wait for the host to report the installed package.'
      : 'This plugin is not managed as a registry package.';
  }

  if (row.op !== null || row.state.busy) {
    return 'Wait for the current plugin activity to finish.';
  }

  // An archive install loads the selected package. Never start a disabled plugin by replacing it.
  return row.plugin.enabled ? undefined : 'Enable the plugin before changing its release.';
}

export function releaseVerb(installed: Installed | undefined, release: Release): ReleaseVerb {
  if (installed === undefined) {
    return 'Install';
  }

  if (installed.versionIdentity === release.version) {
    return 'Reinstall';
  }

  const order = versionOrder(release.version, installed.versionIdentity);
  return order === undefined || order === 0 ? 'Switch channel' : order < 0 ? 'Downgrade' : 'Update';
}

const stablePackage = (release: Release): boolean =>
  channelOf(release) === 'stable' && !release.version.split('+', 1)[0]?.includes('-');

/** The registry orders versions within each channel. A plugin on a feature channel takes its newest build, or stable where that is newer or the channel has none. A `channel` that was asked for is the only one. */
export function recommendedRelease(
  history: ReleaseHistory | undefined,
  channel?: string,
): Release | undefined {
  if (history === undefined) {
    return undefined;
  }

  if (channel !== undefined) {
    return history.versions.find(
      (release) => channelOf(release) === channel && availableRelease(release),
    );
  }

  if (history.prereleases === true) {
    return history.versions.find(availableRelease);
  }

  const stable = history.versions.find(
    (release) => stablePackage(release) && availableRelease(release),
  );
  if (history.effectiveChannel === 'stable') {
    return stable;
  }

  const own = history.versions.find(
    (release) => channelOf(release) === history.effectiveChannel && availableRelease(release),
  );
  if (own === undefined) {
    // A build of the channel may be further back.
    return history.more === true ? undefined : stable;
  }

  return stable !== undefined && (versionOrder(stable.version, own.version) ?? 0) > 0
    ? stable
    : own;
}

export function blockedRelease(release: Release): string | undefined {
  if (!release.compatible) {
    return (
      release.compatibility_reason || 'This release is incompatible with this version of Omniview.'
    );
  }

  return availableRelease(release)
    ? undefined
    : release.platform_available === false
      ? 'No package for this platform.'
      : 'The registry did not report a reviewable package for this platform.';
}

export function hasNewerPublication(
  row: RowView | undefined,
  plugin: CatalogPlugin | undefined,
): boolean {
  const installed = registryInstallation(row)?.plugin;
  if (installed === undefined || plugin === undefined) {
    return false;
  }

  return (
    (plugin.shared === true || !plugin.latest_version.split('+', 1)[0]?.includes('-')) &&
    (versionOrder(plugin.latest_version, installed.versionIdentity) ?? 0) > 0
  );
}

export const SORTS: Readonly<
  Record<Source, ReadonlyArray<{ readonly id: Sort; readonly label: string }>>
> = {
  installed: [
    { id: 'name', label: 'Name' },
    { id: 'status', label: 'Status' },
    { id: 'updated', label: 'Recently updated' },
  ],
  registry: [
    { id: 'name', label: 'Name' },
    { id: 'downloads', label: 'Most downloaded' },
    { id: 'rating', label: 'Highest rated' },
    { id: 'updated', label: 'Recently updated' },
  ],
};
const FACETS = [
  { id: 'category', label: 'Category' },
  { id: 'status', label: 'Status' },
  { id: 'publisher', label: 'Publisher' },
  { id: 'origin', label: 'Origin' },
  { id: 'themeScheme', label: 'Theme scheme' },
  { id: 'themeContrast', label: 'Theme contrast' },
  { id: 'themeContract', label: 'Theme contract' },
] as const;
const ATTENTION: Readonly<Partial<Record<StateKind, true>>> = {
  failed: true,
  incompatible: true,
  degraded: true,
  stopped: true,
  unknown: true,
};
const RANK: Readonly<Partial<Record<StateKind, number>>> = {
  failed: 0,
  incompatible: 1,
  degraded: 2,
  stopped: 3,
  starting: 5,
  stopping: 5,
  removing: 5,
  disabled: 6,
};
const BY_NAME = new Intl.Collator('en-US', { sensitivity: 'base' });
const DATE = new Intl.DateTimeFormat('en-US', { dateStyle: 'medium', timeZone: 'UTC' });
const COMPACT = new Intl.NumberFormat('en-US', { notation: 'compact', maximumFractionDigits: 1 });
export const compactCount = (count: number): string => COMPACT.format(count).replace(/K$/, 'k');
export const dateLabel = (value: string): string => {
  const timestamp = Date.parse(value);
  return Number.isFinite(timestamp) ? DATE.format(timestamp) : '';
};

export type ListEntry = {
  readonly id: string;
  readonly name: string;
  readonly description: string;
  readonly category: string;
  readonly publisher: string;
  readonly tags: readonly string[] | null;
  readonly installed: RowView | undefined;
  readonly catalog: CatalogPlugin | undefined;
};

export function listEntry(
  id: string,
  installed: RowView | undefined,
  catalog: CatalogPlugin | undefined,
  source: Source,
): ListEntry {
  const local = source === 'installed' ? installed?.plugin : undefined;
  return {
    id,
    name: local?.name ?? catalog?.name ?? id,
    description: local?.description ?? catalog?.description ?? '',
    category: local?.category ?? catalog?.category ?? '',
    publisher: local?.publisher ?? catalog?.publisher_name ?? '',
    tags: local?.tags ?? catalog?.tags ?? null,
    installed: source === 'registry' ? registryInstallation(installed) : installed,
    catalog,
  };
}

function statusValues(entry: ListEntry, source: Source): string[] {
  const result: string[] = [];
  const row = entry.installed;
  if (source === 'registry') {
    result.push(row === undefined ? 'Not installed' : 'Installed');
  } else if (row !== undefined) {
    if (row.state.kind === 'running') {
      result.push('Running');
    }

    if (ATTENTION[row.state.kind] === true) {
      result.push('Needs attention');
    }

    if (!row.plugin.enabled) {
      result.push('Disabled');
    }
  }

  if (hasNewerPublication(row, entry.catalog)) {
    result.push('Newer release published');
  }

  return result;
}

export function facetValues(entry: ListEntry, source: Source, facet: Facet): readonly string[] {
  switch (facet) {
    case 'category':
      return entry.category === '' ? [] : [entry.category];
    case 'publisher':
      return entry.publisher === '' ? [] : [entry.publisher];
    case 'origin':
      return source === 'installed' && entry.installed !== undefined
        ? [originOf(entry.installed.plugin)]
        : [];
    case 'status':
      return statusValues(entry, source);
    case 'themeScheme': {
      const schemes = source === 'registry' ? entry.catalog?.theme_summary?.schemes : undefined;
      return (
        schemes?.flatMap((scheme) =>
          scheme === 'dark' ? ['Dark'] : scheme === 'light' ? ['Light'] : [],
        ) ?? []
      );
    }

    case 'themeContrast':
      return source === 'registry' && entry.catalog?.theme_summary?.high_contrast === true
        ? ['High contrast']
        : [];
    case 'themeContract': {
      const contracts = source === 'registry' ? entry.catalog?.theme_summary?.contracts : undefined;
      if (contracts == null || contracts.length === 0) {
        return [];
      }

      return [
        contracts.every((contract) => contract === THEME_FAMILY_CONTRACT)
          ? 'Supported by this version'
          : 'Not supported by this version',
      ];
    }
  }
}

export function facetsOf(entries: readonly ListEntry[], source: Source, filters: Filters) {
  return FACETS.map(({ id, label }) => {
    const values = new Set(filters[id]);
    for (const entry of entries) {
      for (const value of facetValues(entry, source, id)) {
        values.add(value);
      }
    }

    return { id, label, values: [...values].sort(BY_NAME.compare) };
  }).filter(({ values }) => values.length !== 0);
}

export const filterCount = (filters: Filters): number =>
  Object.values(filters).reduce((count, values) => count + values.length, 0);

export function visibleIds(
  entries: readonly ListEntry[],
  source: Source,
  query: string,
  filters: Filters,
  sort: Sort,
): readonly string[] {
  const words = query.toLocaleLowerCase().trim().split(/\s+/).filter(Boolean);
  const active = FACETS.filter(({ id }) => (filters[id]?.length ?? 0) !== 0);
  const visible = entries.filter((entry) => {
    if (words.length !== 0) {
      const searchable = [
        entry.name,
        entry.id,
        entry.description,
        entry.category,
        entry.publisher,
        ...(entry.tags ?? []),
      ]
        .join(' ')
        .toLocaleLowerCase();
      if (words.some((word) => !searchable.includes(word))) {
        return false;
      }
    }

    return active.every(({ id }) =>
      facetValues(entry, source, id).some((value) => filters[id]?.includes(value)),
    );
  });
  const rank = (entry: ListEntry): number => {
    const kind = entry.installed?.state.kind;
    return (
      (kind === undefined ? undefined : RANK[kind]) ??
      (hasNewerPublication(entry.installed, entry.catalog) ? 4 : 9)
    );
  };

  const publishedAt = (entry: ListEntry): number => {
    const catalog = entry.catalog;
    if (
      catalog === undefined ||
      (source === 'installed' && entry.installed?.plugin.versionIdentity !== catalog.latest_version)
    ) {
      return Number.NEGATIVE_INFINITY;
    }

    const dates = [
      catalog.latest_release_at,
      ...(catalog.channel_builds ?? []).map((build) => build.published_at),
    ];
    return Math.max(...dates.map((date) => Date.parse(date ?? '') || Number.NEGATIVE_INFINITY));
  };

  const compare = (a: ListEntry, b: ListEntry): number => {
    switch (sort) {
      case 'status':
        return rank(a) - rank(b);
      case 'downloads':
        return (b.catalog?.download_count ?? -1) - (a.catalog?.download_count ?? -1);
      case 'rating':
        return (b.catalog?.average_rating ?? -1) - (a.catalog?.average_rating ?? -1);
      case 'updated':
        return publishedAt(b) - publishedAt(a);
      case 'name':
        return 0;
    }
  };

  visible.sort(
    (a, b) => compare(a, b) || BY_NAME.compare(a.name, b.name) || BY_NAME.compare(a.id, b.id),
  );
  return visible.map(({ id }) => id);
}
