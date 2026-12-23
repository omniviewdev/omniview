import { useId, type ReactNode } from 'react';
import { Button } from '@omniviewdev/kit';
import { capabilityWord } from './capabilityWords';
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

export function DetailsCard({ plugin, release, update, onOpenSettings }: {
  readonly plugin: Installed | CatalogPlugin;
  readonly release?: Release | undefined;
  readonly update?: Release | undefined;
  readonly onOpenSettings?: (() => void) | undefined;
}) {
  const heading = useId();
  const published = 'latest_version' in plugin ? plugin : undefined;
  const installed = 'versionIdentity' in plugin ? plugin : undefined;
  const version = installed?.version ?? release?.version ?? published?.latest_version ?? '';
  const date = dateLabel(release === undefined ? (published?.latest_release_at ?? '') : (release.published_at ?? ''));
  const channel = installed?.releaseChannel ?? (release === undefined ? '' : channelOf(release));
  const minimum = release?.min_ide_version;
  const maximum = release?.max_ide_version;
  const worksWith = minimum ? (maximum ? `Omniview ${minimum} to ${maximum}` : `Omniview ${minimum} or newer`) : maximum ? `Omniview ${maximum} or older` : '';
  const facts: readonly Fact[] = [
    { label: 'Version', value: update === undefined ? version : <>{version} <span className={styles.update} role="img" aria-label={`Update available to ${update.version}`}>→ {update.version}</span></> },
    { label: 'Released', value: date },
    { label: 'Size', value: packageSize(release?.artifact_size ?? 0) },
    { label: 'Signature', value: signatureOf(installed) },
    { label: 'Works with', value: worksWith },
    { label: 'Requires', value: installed?.requires.join(', ') ?? '' },
    { label: 'Reads', value: installed?.reads ?? '' },
    { label: 'Shares', value: installed?.shares ?? '' },
    { label: 'Source', value: installed === undefined ? 'Registry' : sourceOf(installed) },
    { label: 'Installed', value: dateLabel(installed?.installedAt ?? '') },
    { label: 'Channel', value: channel },
    { label: 'Provides', value: installed === undefined ? '' : [...new Set(installed.capabilities.map(capabilityWord))].join(', ') },
    { label: 'Website', value: installed?.website ?? pluginWebAddress(published?.url), mono: true },
  ];

  return (
    <section className={styles.card} aria-labelledby={heading} data-pl-part="card">
      <h3 id={heading} className={styles.title}>
        Details
      </h3>
      <dl className={styles.list}>
        {facts.filter(({ value }) => value !== '').map((fact) => (
          <div key={fact.label} className={styles.row} data-pl-part="card-row">
            <dt className={styles.term}>{fact.label}</dt>
            <dd className={fact.mono ? styles.code : styles.value} data-ov-selectable>{fact.value}</dd>
          </div>
        ))}
      </dl>
      {onOpenSettings === undefined ? null : <Button icon="settings" onClick={onOpenSettings}>Open plugin settings</Button>}
    </section>
  );
}
