import { Button, EmptyBody, Markdown, Text } from '@omniviewdev/kit';
import { useMemo, useState, type ReactNode } from 'react';
import { PluginRelease, toldHere } from '../whats-new/PluginRelease';
import { pluginRelease } from '../whats-new/core/wire';
import { dateLabel, releaseId, type Release } from './core/catalog';
import type { Installed } from './core/types';
import styles from './Detail.module.css';
import { ReleaseTags } from './ReleasePanels';

type OpenLink = ((url: string) => void) | undefined;

/** A release as its publisher sent it: drawn where it came as data that this Omniview can read whole, else as the Markdown that every release has. */
function Notes({
  release: { version, changelog, release },
  onOpenLink,
}: {
  readonly release: Release;
  readonly onOpenLink: OpenLink;
}) {
  const told = useMemo(() => {
    const read = pluginRelease(release, version);
    const changes = read && toldHere(read);
    return changes && { release: read, changes };
  }, [release, version]);
  return told !== undefined ? (
    <PluginRelease {...told} />
  ) : changelog.trim() === '' ? (
    <Text tone="muted">No release notes published.</Text>
  ) : (
    <Markdown source={changelog} label={`Release notes for ${version}`} onOpenLink={onOpenLink} />
  );
}

const RELEASE_PAGE_SIZE = 6;
export function Changelog({
  releases,
  installed,
  onOpenLink,
  more,
}: {
  readonly releases: readonly Release[];
  readonly installed: Installed | undefined;
  readonly onOpenLink: OpenLink;
  readonly more?: ReactNode;
}) {
  const [limit, setLimit] = useState(RELEASE_PAGE_SIZE);
  if (releases.length === 0) {
    return <EmptyBody title="No published changelog" />;
  }

  return (
    <div className={styles.document}>
      {releases.slice(0, limit).map((release) => (
        <article key={releaseId(release)} className={styles.entry}>
          <div className={styles.entryHeading}>
            <h3>
              <ReleaseTags release={release} installed={installed} recommended={undefined} />
            </h3>
            <Text tone="muted">{dateLabel(release.published_at ?? '')}</Text>
          </div>
          <Notes release={release} onOpenLink={onOpenLink} />
        </article>
      ))}
      {limit < releases.length ? (
        <Button
          onClick={() => {
            setLimit(limit + RELEASE_PAGE_SIZE);
          }}
        >
          Show older releases
        </Button>
      ) : (
        more
      )}
    </div>
  );
}
