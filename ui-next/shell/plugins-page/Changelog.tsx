import { Button, EmptyBody, Markdown, Text } from '@omniviewdev/kit';
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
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
  const shown = Math.min(limit, releases.length);
  const document = useRef<HTMLDivElement | null>(null);
  // How many were there when older ones were asked for. The button that asked can be gone when they come.
  const asked = useRef<number | undefined>(undefined);
  useEffect(() => {
    const { current: from } = asked;
    if (from === undefined || shown <= from) {
      return;
    }

    asked.current = undefined;
    // Somebody who went on meanwhile keeps the place they went to.
    if (window.document.activeElement !== window.document.body) {
      return;
    }

    document.current
      ?.querySelectorAll<HTMLElement>('article')
      [from]?.focus({ preventScroll: true });
  }, [shown]);
  if (releases.length === 0) {
    return <EmptyBody title="No published changelog" />;
  }

  return (
    <div ref={document} className={styles.document}>
      {releases.slice(0, limit).map((release) => (
        <article key={releaseId(release)} className={styles.entry} tabIndex={-1}>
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
            asked.current = shown;
            setLimit(limit + RELEASE_PAGE_SIZE);
          }}
        >
          Show older releases
        </Button>
      ) : (
        <div
          onClickCapture={() => {
            asked.current = shown;
          }}
        >
          {more}
        </div>
      )}
    </div>
  );
}
