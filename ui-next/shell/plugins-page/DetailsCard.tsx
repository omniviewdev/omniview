import { useId } from 'react';
import { Button } from '@omniviewdev/kit';
import { capabilityWord } from './capabilityWords';
import { channelOf, dateLabel, type CatalogPlugin, type Release } from './core/catalog';
import type { Installed } from './core/types';
import styles from './DetailsCard.module.css';
import { packageSize } from './ReleasePanels';

// Display only facts supplied by the installed manifest or public listing.

type Fact = { readonly label: string; readonly value: string; readonly mono: boolean };

/** Where the plugin came from, as far as the host says: the product's own, a development link, or an installed one. */
function sourceOf(plugin: Installed): string {
  if (plugin.builtin) {
    return 'Built into Omniview';
  }

  return plugin.devMode ? 'Linked from a source folder' : 'Installed';
}

/** The rows of the card, in the order the person reads them. */
export function factsOf(plugin: Installed): readonly Fact[] {
  const provides = [...new Set(plugin.capabilities.map(capabilityWord))].join(', ');
  const all: readonly Fact[] = [
    { label: 'Version', value: plugin.version, mono: false },
    { label: 'Publisher', value: plugin.publisher, mono: false },
    { label: 'License', value: plugin.license, mono: false },
    { label: 'Category', value: plugin.category, mono: false },
    { label: 'Source', value: sourceOf(plugin), mono: false },
    { label: 'Provides', value: provides, mono: false },
    { label: 'Channel', value: plugin.releaseChannel, mono: false },
    { label: 'Repository', value: plugin.repository, mono: true },
    { label: 'Website', value: plugin.website, mono: true },
  ];
  return all.filter((fact) => fact.value !== '');
}

export function DetailsCard({ plugin, release, onOpenSettings }: {
  readonly plugin: Installed | CatalogPlugin;
  readonly release?: Release | undefined;
  readonly onOpenSettings?: (() => void) | undefined;
}) {
  const heading = useId();
  const facts: Fact[] = 'latest_version' in plugin ? [
    { label: 'Version', value: release?.version ?? plugin.latest_version, mono: false },
    { label: 'Publisher', value: plugin.publisher_name, mono: false },
    { label: 'License', value: plugin.license, mono: false },
    { label: 'Category', value: plugin.category, mono: false },
    { label: 'Source', value: 'Marketplace', mono: false },
    { label: 'Channel', value: release === undefined ? '' : channelOf(release), mono: false },
    { label: 'Repository', value: plugin.repository, mono: true },
    { label: 'Website', value: plugin.url, mono: true },
  ].filter(({ value }) => value !== '') : [...factsOf(plugin)];
  if (release !== undefined) {
    const date = dateLabel(release.published_at ?? '');
    const size = packageSize(release.artifact_size);
    if (date !== '') {
      facts.push({ label: 'Released', value: date, mono: false });
    }

    if (size !== '') {
      facts.push({ label: 'Package size', value: size, mono: false });
    }

    if (release.min_ide_version !== '' || release.max_ide_version !== '') {
      const bounds = [release.min_ide_version === '' ? '' : `${release.min_ide_version} or newer`, release.max_ide_version === '' ? '' : `${release.max_ide_version} or older`];
      facts.push({ label: 'Omniview', value: bounds.filter(Boolean).join(', '), mono: false });
    }
  }

  return (
    <section className={styles.card} aria-labelledby={heading} data-pl-part="card">
      <h3 id={heading} className={styles.title}>
        Details
      </h3>
      <dl className={styles.list}>
        {facts.map((fact) => (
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
