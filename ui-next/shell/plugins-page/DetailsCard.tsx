import { useCallback, useContext, useSyncExternalStore, type ReactNode } from 'react';
import { Button, KeyValue, SectionCard, Stack, tip } from '@omniviewdev/kit';
import { ExtensionAuthorityContext } from '../../plugins/host/extensions/extensionAuthorityContext';
import { capabilityList } from './capabilityWords';
import { channelOf, dateLabel, type CatalogPlugin, type Release } from './core/catalog';
import { pluginWebAddress } from './core/inventory';
import type { Installed } from './core/types';
import styles from './DetailsCard.module.css';
import { packageSize } from './ReleasePanels';

// Manifest and listing facts are descriptive. Only the host's install receipt establishes provenance.

type Fact = { readonly label: string; readonly value: ReactNode; readonly mono?: boolean };

function sourceOf(plugin: Installed): string {
  if (plugin.builtin) {
    return 'Built into Omniview';
  }

  if (plugin.devMode) {
    return 'Linked from a source folder';
  }

  const receipt = plugin.archiveProvenance;
  if (receipt?.kind === 'registry') {
    return [receipt.registryName, receipt.registryURL].filter(Boolean).join(' · ');
  }

  return receipt?.kind === 'local' ? 'Local archive' : 'Installed';
}

function signatureOf(plugin: Installed | undefined): string {
  if (plugin === undefined) {
    return 'Required at install';
  }

  if (plugin.builtin) {
    return '';
  }

  if (plugin.devMode || plugin.archiveProvenance?.kind === 'local') {
    return 'Unsigned (local)';
  }

  if (plugin.archiveProvenance?.kind === 'registry' && plugin.archiveProvenance.verifiedSHA256) {
    // The registry signs the archive, not the manifest author's identity.
    return 'Verified registry signature';
  }

  return 'Not recorded for this installation';
}

export function DetailsCard({
  plugin,
  release,
  update,
  onOpenSettings,
}: {
  readonly plugin: Installed | CatalogPlugin;
  readonly release?: Release | undefined;
  readonly update?: Release | undefined;
  readonly onOpenSettings?: (() => void) | undefined;
}) {
  const published = 'latest_version' in plugin ? plugin : undefined;
  const installed = 'versionIdentity' in plugin ? plugin : undefined;
  const version = installed?.version ?? release?.version ?? published?.latest_version ?? '';
  const date = dateLabel(
    release === undefined ? (published?.latest_release_at ?? '') : (release.published_at ?? ''),
  );
  const channel = installed?.releaseChannel ?? (release === undefined ? '' : channelOf(release));
  const minimum = release?.min_ide_version;
  const maximum = release?.max_ide_version;
  // What a plugin shares and reads of the facts of types is of its manifest, which the window holds; the rest of these rows is the host's inventory.
  const authority = useContext(ExtensionAuthorityContext);
  const subscribe = useCallback(
    (notify: () => void) => authority?.subscribeCatalogue(notify) ?? (() => undefined),
    [authority],
  );
  const sets = useSyncExternalStore(subscribe, () =>
    installed === undefined ? undefined : authority?.extensions(installed.id)?.facts,
  );
  const reads = [installed?.reads ?? '', sets?.read.length ? `Facts: ${sets.read.join('; ')}.` : '']
    .filter(Boolean)
    .join(' ');
  const shares = [
    installed?.shares ?? '',
    sets?.shared.length ? `With all plugins, facts: ${sets.shared.join('; ')}.` : '',
  ]
    .filter(Boolean)
    .join(' ');
  const worksWith = minimum
    ? maximum
      ? `Omniview ${minimum} to ${maximum}`
      : `Omniview ${minimum} or newer`
    : maximum
      ? `Omniview ${maximum} or older`
      : '';
  const facts: readonly Fact[] = [
    {
      label: 'Version',
      value:
        update === undefined ? (
          version
        ) : (
          <>
            {version}{' '}
            <span
              className={styles.update}
              role="img"
              aria-label={`Update available to ${update.version}`}
            >
              → {update.version}
            </span>
          </>
        ),
    },
    { label: 'Released', value: date },
    { label: 'Size', value: packageSize(release?.artifact_size ?? 0) },
    { label: 'Signature', value: signatureOf(installed) },
    // An installed package was judged by what it lists, or not: the registry's typed bounds are of a release on offer.
    {
      label: 'Works with',
      value:
        installed === undefined || installed.builtin
          ? worksWith
          : installed.fits
            ? '✓ This Omniview'
            : installed.incompatible === undefined
              ? 'Not known'
              : '',
    },
    { label: 'Requires', value: installed?.requires.join(', ') ?? '' },
    { label: 'Reads', value: reads },
    {
      label: 'Shares',
      value:
        installed?.sharesTypes === undefined ? (
          shares
        ) : (
          <span tabIndex={0} data-ov-tip-target="" {...tip(installed.sharesTypes)}>
            {shares}
          </span>
        ),
    },
    {
      label: 'Source',
      value:
        installed !== undefined
          ? sourceOf(installed)
          : published?.shared === true
            ? `Shared by ${published.publisher_name}`
            : 'Registry',
    },
    { label: 'Installed', value: dateLabel(installed?.installedAt ?? '') },
    // Shared builds have no channels, and a prerelease is not a stable release.
    { label: 'Channel', value: published?.shared === true ? '' : channel },
    {
      label: 'Provides',
      value: installed === undefined ? '' : capabilityList(installed.capabilities),
    },
    { label: 'Website', value: installed?.website ?? pluginWebAddress(published?.url), mono: true },
  ];

  return (
    <section aria-label="Details">
      <SectionCard title="Details" level={3} pad data-pl-part="card">
        <Stack gap={12}>
          <KeyValue rows={facts.filter(({ value }) => value !== '')} labelWidth={96} />
          {onOpenSettings === undefined ? null : (
            <Stack direction="row">
              <Button icon="settings" onClick={onOpenSettings}>
                Open plugin settings
              </Button>
            </Stack>
          )}
        </Stack>
      </SectionCard>
    </section>
  );
}
