import {
  Button,
  Chip,
  EmptyBody,
  ErrorBody,
  FormActions,
  LoadingBody,
  Markdown,
  Rating,
  Sheet,
  Text,
  menuTrigger,
  useMenu,
} from '@omniviewdev/kit';
import { skipToken, useInfiniteQuery, useQuery, type UseQueryResult } from '@tanstack/react-query';
import { memo, useId, useState, type ReactNode } from 'react';
import { capabilityWord } from './capabilityWords';
import {
  blockedRelease,
  channelOf,
  dateLabel,
  ratingOf,
  releaseId,
  releaseVerb,
  type CatalogPlugin,
  type RegistryClient,
  type Release,
} from './core/catalog';
import type { Installed } from './core/types';
import styles from './Detail.module.css';
import {
  registryReadOptions,
  registryQueryScope,
  usePluginReadme,
  useReleaseHistory,
} from './registry';

type OpenLink = ((url: string) => void) | undefined;

export const PackageReadme = memo(function PackageReadme({
  client,
  id,
  onOpenLink,
}: {
  readonly client: RegistryClient;
  readonly id: string;
  readonly onOpenLink: OpenLink;
}) {
  return (
    <ReadmeBody
      readme={usePluginReadme(client, id)}
      absent="No README published."
      onOpenLink={onOpenLink}
    />
  );
});

export const InstalledReadme = memo(function InstalledReadme({
  read,
  id,
  revision,
  linked,
  onOpenLink,
}: {
  readonly read: ((id: string, revision: string) => Promise<string>) | undefined;
  readonly id: string;
  readonly revision: string;
  readonly linked: boolean;
  readonly onOpenLink: OpenLink;
}) {
  const readme = useQuery({
    ...registryReadOptions,
    staleTime: linked ? 0 : Infinity,
    queryKey: ['installed-plugin-readme', id, revision],
    queryFn: read === undefined || revision === '' ? skipToken : async () => read(id, revision),
  });
  const absent = linked
    ? 'No README in this source folder.'
    : 'No README was included with this installation.';
  if (read === undefined) {
    return <Text tone="muted">{absent}</Text>;
  }

  return revision === '' ? (
    <Text tone="muted">README is unavailable until the host reports this installation.</Text>
  ) : (
    <ReadmeBody readme={readme} absent={absent} linked={linked} onOpenLink={onOpenLink} />
  );
});

function ReadmeBody({
  readme,
  absent,
  linked = false,
  onOpenLink,
}: {
  readonly readme: UseQueryResult<string>;
  readonly absent: string;
  readonly linked?: boolean;
  readonly onOpenLink: OpenLink;
}) {
  if (readme.isPending) {
    return <LoadingBody label="README" columns={1} />;
  }

  if (readme.isError && (linked || readme.data === undefined)) {
    return (
      <ErrorBody
        title="Couldn’t load the README"
        message={
          linked
            ? 'Make sure README.md in the linked folder is readable, uses UTF-8, and is at most 256 KiB.'
            : undefined
        }
        onRetry={() => {
          void readme.refetch();
        }}
      />
    );
  }

  if (!readme.data?.trim()) {
    return <Text tone="muted">{absent}</Text>;
  }

  return <Markdown source={readme.data} label="README" onOpenLink={onOpenLink} />;
}

const bytes = new Intl.NumberFormat('en-US', { maximumFractionDigits: 1 });
export function packageSize(size: number): string {
  if (size <= 0) {
    return '';
  }

  if (size < 1024) {
    return `${size} B`;
  }

  if (size < 1024 * 1024) {
    return `${bytes.format(size / 1024)} KiB`;
  }

  return `${bytes.format(size / (1024 * 1024))} MiB`;
}

function ReleaseTags({
  release,
  installed,
  recommended,
}: {
  readonly release: Release;
  readonly installed: Installed | undefined;
  readonly recommended: Release | undefined;
}) {
  return (
    <span className={styles.releaseTags}>
      <code>{release.version}</code>
      {release.version === installed?.versionIdentity &&
      installed.archiveProvenance?.kind === 'registry' ? (
        <Chip>Installed</Chip>
      ) : null}
      {recommended !== undefined && releaseId(recommended) === releaseId(release) ? (
        <Chip>Recommended</Chip>
      ) : null}
      {release.version.split('+', 1)[0]?.includes('-') ? <Chip>Prerelease</Chip> : null}
      {channelOf(release) === 'stable' ? null : <Chip>{channelOf(release)}</Chip>}
    </span>
  );
}

type VersionTableProps = {
  readonly releases: readonly Release[];
  readonly installed: Installed | undefined;
  readonly recommended: Release | undefined;
  readonly actionBlocked: string | undefined;
  readonly choose: (release: Release) => void;
  readonly more?: ReactNode;
};

export function Versions({
  releases,
  installed,
  recommended,
  actionBlocked,
  choose,
  more,
}: VersionTableProps) {
  if (releases.length === 0) {
    return <EmptyBody title="No published versions" />;
  }

  return (
    <>
      <table className={styles.table} aria-label="Published versions">
        <thead>
          <tr>
            <th scope="col">Version</th>
            <th scope="col">Released</th>
            <th scope="col">IDE compatibility</th>
            <th scope="col">Capabilities</th>
            <th scope="col">Size</th>
            <th scope="col">Action</th>
          </tr>
        </thead>
        <tbody>
          {releases.map((release) => {
            const unavailable = blockedRelease(release);
            const verb = releaseVerb(installed, release);
            const reason = unavailable ?? actionBlocked;
            return (
              <tr key={releaseId(release)}>
                <th scope="row">
                  <ReleaseTags release={release} installed={installed} recommended={recommended} />
                </th>
                <td>{dateLabel(release.published_at ?? '') || 'Not reported'}</td>
                <td>{unavailable ?? (release.compatibility_reason || 'Compatible')}</td>
                <td>{release.capabilities?.length ?? 'Not recorded'}</td>
                <td>{packageSize(release.artifact_size) || 'Not reported'}</td>
                <td>
                  <Button
                    size="row"
                    tone={verb === 'Downgrade' ? 'danger' : undefined}
                    disabledReason={reason}
                    description={`Version ${release.version}`}
                    onClick={() => {
                      choose(release);
                    }}
                  >
                    {verb}
                  </Button>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
      {more}
    </>
  );
}

export function MoreReleases({
  history,
}: {
  readonly history: ReturnType<typeof useReleaseHistory>;
}) {
  return !history.hasNextPage ? null : (
    <div className={styles.entry}>
      <Button
        busy={history.isFetchingNextPage}
        onClick={() => {
          void history.fetchNextPage({ cancelRefetch: false });
        }}
      >
        {history.isFetchNextPageError ? 'Retry loading older releases' : 'Load older releases'}
      </Button>
    </div>
  );
}

/** Discover other channels only when the user opens Versions and has enabled the feature setting. */
export function ChannelVersions({
  client,
  id,
  installedChannel,
  ...versions
}: VersionTableProps & {
  readonly client: RegistryClient;
  readonly id: string;
  readonly installedChannel: string;
}) {
  const [channel, setChannel] = useState('');
  const channels = useQuery({
    ...registryReadOptions,
    queryKey: [...registryQueryScope(client.registry), 'channels', id],
    queryFn: async () => client.channels(id),
  });
  const history = useReleaseHistory(
    channel === '' ? undefined : client,
    id,
    installedChannel,
    channel,
  );
  const options = [
    { id: '', label: 'Current channel' },
    ...(channels.data ?? []).map((id) => ({ id, label: id })),
  ];
  const menu = useMenu(
    [{ id: 'channel', kind: 'radio', options, value: channel, onChange: setChannel }],
    channel,
  );
  return (
    <div className={styles.versionBrowse}>
      {options.length > 1 ? (
        <div>
          <Button
            variant="secondary"
            {...menuTrigger(menu)}
          >{`Release channel: ${channel || 'Current'}`}</Button>
        </div>
      ) : channels.isError ? (
        <div>
          <Button
            variant="ghost"
            onClick={() => {
              void channels.refetch();
            }}
          >
            Retry loading other channels
          </Button>
        </div>
      ) : null}
      {channel === '' ? (
        <Versions {...versions} />
      ) : history.isError && history.data === undefined ? (
        <ErrorBody
          title="Couldn’t load releases for this channel"
          onRetry={() => {
            void history.refetch();
          }}
        />
      ) : history.data === undefined ? (
        <LoadingBody label="channel releases" columns={3} />
      ) : (
        <Versions
          {...versions}
          releases={history.data.versions}
          more={<MoreReleases history={history} />}
        />
      )}
    </div>
  );
}

export function VersionChooser({
  name,
  releases,
  installed,
  recommended,
  actionBlocked,
  choose,
  close,
  loading,
  more,
}: {
  readonly name: string;
  readonly releases: readonly Release[];
  readonly installed: Installed | undefined;
  readonly recommended: Release | undefined;
  readonly actionBlocked: string | undefined;
  readonly choose: (release: Release) => void;
  readonly close: () => void;
  readonly loading?: ReactNode;
  readonly more?: ReactNode;
}) {
  const group = useId();
  const [wanted, setWanted] = useState(() =>
    recommended === undefined ? undefined : releaseId(recommended),
  );
  const picked = releases.find(
    (release) => releaseId(release) === wanted && blockedRelease(release) === undefined,
  );
  const verb = picked === undefined ? undefined : releaseVerb(installed, picked);
  return (
    <Sheet
      title={`Choose a version of ${name}`}
      icon="history"
      onClose={close}
      footer={
        <FormActions
          cancel={{ label: 'Cancel', onSelect: close }}
          primary={
            picked === undefined || verb === undefined
              ? undefined
              : {
                  label: `${verb} ${picked.version}`,
                  disabledReason: actionBlocked,
                  onSelect: () => {
                    choose(picked);
                  },
                }
          }
        />
      }
    >
      {loading ??
        (releases.length === 0 ? (
          <EmptyBody title="No published versions" />
        ) : (
          <fieldset className={styles.choices}>
            <legend>Published versions</legend>
            {releases.map((release) => {
              const id = releaseId(release);
              const reason = blockedRelease(release);
              return (
                <label className={styles.choice} key={id}>
                  <input
                    type="radio"
                    tabIndex={0}
                    name={group}
                    value={id}
                    checked={picked === release}
                    disabled={reason !== undefined}
                    onChange={() => {
                      setWanted(id);
                    }}
                  />
                  <span>
                    <ReleaseTags
                      release={release}
                      installed={installed}
                      recommended={recommended}
                    />
                    <Text as="p" tone="muted">
                      {reason ?? dateLabel(release.published_at ?? '')}
                    </Text>
                  </span>
                </label>
              );
            })}
          </fieldset>
        ))}
      {more}
    </Sheet>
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
          {release.changelog.trim() === '' ? (
            <Text tone="muted">No release notes published.</Text>
          ) : (
            <Markdown
              source={release.changelog}
              label={`Release notes for ${release.version}`}
              onOpenLink={onOpenLink}
            />
          )}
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

export function Permissions({
  installed,
  release,
}: {
  readonly installed: Installed | undefined;
  readonly release: Release | undefined;
}) {
  const declarations =
    release === undefined
      ? installed?.declarationsKnown === true
        ? installed.capabilities
        : null
      : release.capabilities;
  const recorded = declarations !== null;
  const entries = recorded ? [...new Set(declarations)] : [];
  return (
    <div className={styles.document}>
      <Text as="h3" variant="title">
        {release === undefined
          ? 'Declared capabilities'
          : `Capabilities declared by ${release.version}`}
      </Text>
      <Text tone="muted">
        {release === undefined
          ? 'These declarations are from the installed manifest.'
          : 'The registry reports declarations across this release’s platform packages.'}{' '}
        Omniview does not report permission grants or sandbox restrictions here.
      </Text>
      {entries.length === 0 ? (
        <Text>{recorded ? 'No capabilities declared.' : 'Capabilities not recorded.'}</Text>
      ) : (
        <ul className={styles.declarations}>
          {entries.map((entry) => (
            <li key={entry}>{capabilityWord(entry)}</li>
          ))}
        </ul>
      )}
    </div>
  );
}

export function Reviews({
  plugin,
  client,
}: {
  readonly plugin: CatalogPlugin;
  readonly client: RegistryClient;
}) {
  const reviews = useInfiniteQuery({
    ...registryReadOptions,
    queryKey: [...registryQueryScope(client.registry), 'reviews', plugin.id],
    queryFn: async ({ pageParam }) => client.reviews(plugin.id, pageParam),
    initialPageParam: 1,
    enabled: plugin.review_count > 0,
    getNextPageParam: (last, pages, page) =>
      last.length === 0 ||
      pages.reduce((count, items) => count + items.length, 0) >= plugin.review_count
        ? undefined
        : page + 1,
  });
  if (plugin.review_count === 0) {
    return <EmptyBody title="No registry reviews" />;
  }

  if (reviews.isPending) {
    return <LoadingBody label="reviews" columns={1} />;
  }

  if (reviews.isError && reviews.data === undefined) {
    return (
      <ErrorBody
        title="Couldn’t load reviews"
        onRetry={() => {
          void reviews.refetch();
        }}
      />
    );
  }

  const entries = reviews.data?.pages.flat() ?? [];
  const aggregate = ratingOf(plugin);
  return (
    <div className={styles.reviews}>
      <div className={styles.reviewSummary}>
        <Rating variant="summary" value={aggregate} count={plugin.review_count} />
        <Text tone="muted" variant="caption">
          {aggregate === undefined ? null : <span aria-hidden="true">· </span>}
          {`Showing ${entries.length.toLocaleString('en-US')} ${entries.length === 1 ? 'review' : 'reviews'}`}
        </Text>
      </div>
      {entries.length === 0 ? <Text tone="muted">No reviews returned by the registry.</Text> : null}
      {entries.map((review) => {
        const date = dateLabel(review.created_at);
        return (
          <article key={review.id} className={styles.review}>
            {review.title === '' ? null : (
              <Text as="h3" variant="title">
                {review.title}
              </Text>
            )}
            <div className={styles.reviewMeta}>
              <Rating variant="stars" value={review.rating} />
              {date === '' ? null : <time dateTime={review.created_at}>{date}</time>}
            </div>
            <Text as="p" data-ov-selectable="">
              {review.body}
            </Text>
          </article>
        );
      })}
      {reviews.isFetchNextPageError ? <Text tone="muted">Couldn’t load the next page.</Text> : null}
      {reviews.hasNextPage ? (
        <Button
          busy={reviews.isFetchingNextPage}
          onClick={() => {
            void reviews.fetchNextPage();
          }}
        >
          Show more reviews
        </Button>
      ) : null}
    </div>
  );
}
